// Passe para ACOMPANHAR o estado (ligado ou nao) de UM computador. DOMINIO PURO: so Web Crypto e btoa/atob.
// Quem emite: a Edge reipairsys-remoto (rota estado), depois de o banco conferir loja, modulo e papel do tecnico. O passe e CIFRADO (AES-256-GCM), nao so
// assinado, porque o uuid interno do computador nao pode aparecer no navegador.
//   passe = "re1." + base64url sem padding de (IV de 12 bytes + texto cifrado + marca de 16 bytes)
//   texto = JSON {"v":1,"c":"<uuid do computador>","e":<segundos unix em que o passe vence>}
//   chave = HKDF-SHA256(REMOTO_TICKET_SECRET, sal vazio, info "reipair-remoto/estado/v1"): derivada, entao um ticket nunca serve de passe nem o contrario.
// Copia do formato: ReiPairSYS/reipairsys-app/supabase/functions/_shared/remoto-passe-estado.ts (os dois lados conferem o mesmo vetor fixo).
import { deB64u, ehUuid, segredoValido } from "./ticket.js";

export const SUBPROTOCOLO_ESTADO = "reipair.estado.v1";
export const PASSE_PREFIXO = "re1";
export const PASSE_VALIDADE_SEGUNDOS = 120;
const PASSE_TAMANHO_MAX = 400;
const enc = new TextEncoder();
const dec = new TextDecoder();

export async function chaveDoPasse(segredo, uso) {
  const base = await crypto.subtle.importKey("raw", enc.encode(segredo), "HKDF", false, ["deriveKey"]);
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: enc.encode("reipair-remoto/estado/v1") },
    base, { name: "AES-GCM", length: 256 }, false, [uso]);
}

/** Passe do cabecalho Sec-WebSocket-Protocol ("reipair.estado.v1, re1.<...>") ou null. Nunca vai na URL. */
export function passeDoCabecalho(valor) {
  if (typeof valor !== "string" || valor.length > 600) return null;
  const itens = valor.split(",").map((s) => s.trim()).filter(Boolean);
  if (!itens.includes(SUBPROTOCOLO_ESTADO)) return null;
  const passes = itens.filter((i) => i.startsWith(PASSE_PREFIXO + "."));
  return passes.length === 1 ? passes[0] : null;
}

/** Devolve {ok:true, cid} ou {ok:false, erro}. O erro e so para o registro interno. */
export async function abrirPasse(passe, segredo, agoraSeg) {
  if (!segredoValido(segredo)) return { ok: false, erro: "segredo_ausente_ou_curto" };
  if (typeof passe !== "string" || passe.length > PASSE_TAMANHO_MAX || !passe.startsWith(PASSE_PREFIXO + ".")) return { ok: false, erro: "formato" };
  const bytes = deB64u(passe.slice(PASSE_PREFIXO.length + 1));
  if (!bytes || bytes.length < 12 + 16 + 1) return { ok: false, erro: "formato" };
  let obj;
  try {
    const claro = await crypto.subtle.decrypt({ name: "AES-GCM", iv: bytes.slice(0, 12) }, await chaveDoPasse(segredo, "decrypt"), bytes.slice(12));
    obj = JSON.parse(dec.decode(claro));
  } catch (_) {
    return { ok: false, erro: "cifra" };
  }
  if (!obj || obj.v !== 1 || !ehUuid(obj.c) || !Number.isInteger(obj.e)) return { ok: false, erro: "campos" };
  if (agoraSeg >= obj.e) return { ok: false, erro: "vencido" };
  if (obj.e - agoraSeg > PASSE_VALIDADE_SEGUNDOS + 30) return { ok: false, erro: "campos" };
  return { ok: true, cid: obj.c.toLowerCase() };
}
