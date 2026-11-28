// Ticket de sessao rr1 (secao 2.3.65.19 do documento mestre). DOMINIO PURO: so Web Crypto, btoa e atob.
// Copia fiel de ReiPairSYS/reipairsys-app/supabase/functions/_shared/remoto-ticket.ts (verificarTicket);
// o formato e o mesmo e o teste confere com HMAC feito de forma independente (node:crypto).
//   ticket = "rr1." + P + "." + S
//   P = base64url sem padding do JSON {"v","aud","jti","sid","lid","did","pap","iat","exp"}
//   S = base64url sem padding de HMAC-SHA256(segredo UTF-8, "rr1." + P)
// O verificador NAO reserializa o JSON: confere a assinatura sobre a string P recebida.

export const TICKET_VERSAO = 1;
export const TICKET_PREFIXO = "rr1";
export const TICKET_AUDIENCIA = "reipair-remoto-sinal";
export const TICKET_VALIDADE_SEGUNDOS = 120;
export const TICKET_TOLERANCIA_RELOGIO_SEGUNDOS = 30;
export const TICKET_SEGREDO_MIN_CARACTERES = 32;
export const TICKET_TAMANHO_MAX = 1024;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const enc = new TextEncoder();
const dec = new TextDecoder();

export function deB64u(s) {
  if (typeof s !== "string" || !/^[A-Za-z0-9_-]*$/.test(s)) return null;
  try {
    const pad = s.length % 4 === 0 ? "" : "=".repeat(4 - (s.length % 4));
    const bin = atob(s.replace(/-/g, "+").replace(/_/g, "/") + pad);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch (_) {
    return null;
  }
}

export function segredoValido(segredo) {
  return typeof segredo === "string" && segredo.length >= TICKET_SEGREDO_MIN_CARACTERES;
}

export const ehUuid = (s) => typeof s === "string" && UUID.test(s);

/**
 * Confere o ticket. `esperado` pode ter sessaoId, lojaId, papel e dispositivoId (so confere o que vier).
 * Devolve {ok:true,payload} ou {ok:false,erro}. O erro e so para log interno: ao cliente vai a recusa generica.
 */
export async function verificarTicket(ticket, segredo, agoraSeg, esperado = {}) {
  if (!segredoValido(segredo)) return { ok: false, erro: "segredo_ausente_ou_curto" };
  if (typeof ticket !== "string" || ticket.length > TICKET_TAMANHO_MAX) return { ok: false, erro: "formato" };
  const partes = ticket.split(".");
  if (partes.length !== 3 || partes[0] !== TICKET_PREFIXO) return { ok: false, erro: "formato" };
  const [, p, s] = partes;
  const sigBytes = deB64u(s);
  const pBytes = deB64u(p);
  if (!sigBytes || !pBytes) return { ok: false, erro: "formato" };
  const chave = await crypto.subtle.importKey("raw", enc.encode(segredo), { name: "HMAC", hash: "SHA-256" }, false, ["verify"]);
  // crypto.subtle.verify compara em tempo constante
  const ok = await crypto.subtle.verify("HMAC", chave, sigBytes, enc.encode(`${TICKET_PREFIXO}.${p}`));
  if (!ok) return { ok: false, erro: "assinatura" };
  let obj;
  try {
    obj = JSON.parse(dec.decode(pBytes));
  } catch (_) {
    return { ok: false, erro: "formato" };
  }
  if (obj === null || typeof obj !== "object") return { ok: false, erro: "formato" };
  if (obj.v !== TICKET_VERSAO) return { ok: false, erro: "versao" };
  if (obj.aud !== TICKET_AUDIENCIA) return { ok: false, erro: "audiencia" };
  const { jti, sid, lid, did, pap, iat, exp } = obj;
  const camposOk =
    ehUuid(jti) && ehUuid(sid) && ehUuid(lid) && (did === null || ehUuid(did)) && (pap === "tecnico" || pap === "agente") &&
    Number.isInteger(iat) && Number.isInteger(exp) && exp > iat && exp - iat <= TICKET_VALIDADE_SEGUNDOS;
  if (!camposOk) return { ok: false, erro: "campos" };
  if (agoraSeg >= exp) return { ok: false, erro: "vencido" };
  if (iat - agoraSeg > TICKET_TOLERANCIA_RELOGIO_SEGUNDOS) return { ok: false, erro: "emitido_no_futuro" };
  if (esperado.sessaoId !== undefined && esperado.sessaoId !== sid) return { ok: false, erro: "sessao_diferente" };
  if (esperado.lojaId !== undefined && esperado.lojaId !== lid) return { ok: false, erro: "loja_diferente" };
  if (esperado.papel !== undefined && esperado.papel !== pap) return { ok: false, erro: "papel_diferente" };
  if (esperado.dispositivoId !== undefined && esperado.dispositivoId !== did) return { ok: false, erro: "dispositivo_diferente" };
  return { ok: true, payload: obj };
}
