// Dominio PURO da presenca (2.3.65.25, R2): credencial rc1 assinada pelo servidor, prova de posse do computador e HMAC das rotas internas.
// So Web Crypto, btoa e atob. Espelho de ReiPairSYS/reipairsys-app/supabase/functions/_shared/remoto-servidor.ts (emitirCredencial) e de
// reipair-remoto/agente/permanente/dispositivo/assinatura.go (Mensagem, contexto "presenca"); os testes conferem com vetores fixos.
import { deB64u, ehUuid } from "./ticket.js";

export const PREFIXO_CREDENCIAL = "reipair-remoto/v1/credencial";
export const PREFIXO_MENSAGEM = "reipair-remoto/v2/";
export const JANELA_CARIMBO_S = 60;
export const TOLERANCIA_RELOGIO_S = 60;
export const SUBPROTOCOLO_PRESENCA = "reipair.pres.v1";
export const CREDENCIAL_TAMANHO_MAX = 1024;

const enc = new TextEncoder();
const dec = new TextDecoder();

export function paraB64u(bytes) {
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** "s1:<chave>,s2:<chave>" -> Map(kid -> chave publica base64url). Entradas invalidas sao ignoradas. */
export function chavesDoServidor(texto) {
  const m = new Map();
  for (const item of String(texto || "").split(",")) {
    const i = item.indexOf(":");
    if (i <= 0) continue;
    const kid = item.slice(0, i).trim();
    const pub = item.slice(i + 1).trim();
    if (/^[A-Za-z0-9_-]{1,16}$/.test(kid) && /^[A-Za-z0-9_-]{43}$/.test(pub)) m.set(kid, pub);
  }
  return m;
}

async function verificarEd25519(pubB64, mensagem, sigBytes) {
  try {
    const pub = deB64u(pubB64);
    if (!pub || pub.length !== 32 || !sigBytes || sigBytes.length !== 64) return false;
    const chave = await crypto.subtle.importKey("raw", pub, { name: "Ed25519" }, false, ["verify"]);
    return await crypto.subtle.verify({ name: "Ed25519" }, chave, sigBytes, mensagem);
  } catch (_) {
    return false;
  }
}

/** Cabecalho Sec-WebSocket-Protocol da presenca: "reipair.pres.v1, rc1.<P>.<S>". Devolve a credencial ou null. */
export function credencialDoCabecalho(valor) {
  if (typeof valor !== "string" || valor.length > CREDENCIAL_TAMANHO_MAX + 40) return null;
  const itens = valor.split(",").map((s) => s.trim()).filter(Boolean);
  if (!itens.includes(SUBPROTOCOLO_PRESENCA)) return null;
  const c = itens.filter((i) => i.startsWith("rc1."));
  return c.length === 1 ? c[0] : null;
}

/** Confere a credencial SEM ESTADO. {ok:true,payload:{kid,cid,pub,iat,exp}} ou {ok:false,erro}. */
export async function verificarCredencial(credencial, chaves, agoraS) {
  if (typeof credencial !== "string" || credencial.length > CREDENCIAL_TAMANHO_MAX) return { ok: false, erro: "formato" };
  const partes = credencial.split(".");
  if (partes.length !== 3 || partes[0] !== "rc1") return { ok: false, erro: "formato" };
  const [, p, s] = partes;
  const pBytes = deB64u(p);
  const sig = deB64u(s);
  if (!pBytes || !sig) return { ok: false, erro: "formato" };
  let obj;
  try { obj = JSON.parse(dec.decode(pBytes)); } catch (_) { return { ok: false, erro: "formato" }; }
  if (obj === null || typeof obj !== "object") return { ok: false, erro: "formato" };
  const { v, kid, cid, pub, iat, exp } = obj;
  const pubServidor = typeof kid === "string" ? chaves.get(kid) : undefined;
  if (!pubServidor) return { ok: false, erro: "kid" };
  if (!(await verificarEd25519(pubServidor, enc.encode(`${PREFIXO_CREDENCIAL}\n${kid}\n${p}`), sig))) return { ok: false, erro: "assinatura" };
  const campos = v === 1 && ehUuid(cid) && typeof pub === "string" && /^[A-Za-z0-9_-]{43}$/.test(pub) && Number.isInteger(iat) && Number.isInteger(exp) && exp > iat;
  if (!campos) return { ok: false, erro: "campos" };
  if (agoraS >= exp) return { ok: false, erro: "vencida" };
  if (iat - agoraS > TOLERANCIA_RELOGIO_S) return { ok: false, erro: "emitida_no_futuro" };
  return { ok: true, payload: { kid, cid, pub, iat, exp } };
}

/** Bytes assinados pelo programa (igual a dispositivo.Mensagem do Go): reipair-remoto/v2/<contexto>\n<id>\n<host>\n<carimbo>\n<desafio base64url>. */
export function mensagemProva(contexto, id, host, carimbo, desafioB64) {
  const d = deB64u(desafioB64);
  const semQuebra = (x) => typeof x === "string" && x !== "" && !/[\n\r]/.test(x);
  if (!semQuebra(contexto) || !semQuebra(id) || !semQuebra(host) || !Number.isSafeInteger(carimbo) || carimbo <= 0 || !d || d.length < 16) return null;
  return enc.encode(`${PREFIXO_MENSAGEM}${contexto}\n${id}\n${host.toLowerCase()}\n${carimbo}\n${paraB64u(d)}`);
}

/** Prova de posse da presenca: host do PROPRIO Worker, carimbo +-60 s, assinatura do computador sobre o nonce do objeto. */
export async function verificarProvaPresenca({ pub, cid, host, nonce, carimbo, assinatura }, agoraS) {
  if (!Number.isSafeInteger(carimbo) || Math.abs(agoraS - carimbo) > JANELA_CARIMBO_S) return false;
  const m = mensagemProva("presenca", cid, host, carimbo, nonce);
  const sig = typeof assinatura === "string" ? deB64u(assinatura) : null;
  return !!m && !!sig && (await verificarEd25519(pub, m, sig));
}

const hex = (buf) => [...new Uint8Array(buf)].map((x) => x.toString(16).padStart(2, "0")).join("");

/** HMAC das rotas /interno/*: HMAC-SHA256(segredo, "<carimbo>\n<metodo>\n<caminho>\n<corpo>") em hexadecimal (a Edge reipairsys-remoto-conectar assina igual). */
export async function assinarInterno(segredo, carimbo, metodo, caminho, corpo) {
  const k = await crypto.subtle.importKey("raw", enc.encode(segredo), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return hex(await crypto.subtle.sign("HMAC", k, enc.encode(`${carimbo}\n${metodo}\n${caminho}\n${corpo}`)));
}

/** Confere o HMAC em tempo constante (verify do WebCrypto) e o carimbo (+-60 s). */
export async function verificarInterno(segredo, cabecalhos, metodo, caminho, corpo, agoraS) {
  if (typeof segredo !== "string" || segredo.length < 32) return false;
  const carimbo = Number(cabecalhos.get("X-Remoto-Carimbo"));
  const assinatura = cabecalhos.get("X-Remoto-Assinatura") || "";
  if (!Number.isSafeInteger(carimbo) || Math.abs(agoraS - carimbo) > JANELA_CARIMBO_S || !/^[0-9a-f]{64}$/.test(assinatura)) return false;
  const sigBytes = new Uint8Array(assinatura.match(/../g).map((h) => parseInt(h, 16)));
  const k = await crypto.subtle.importKey("raw", enc.encode(segredo), { name: "HMAC", hash: "SHA-256" }, false, ["verify"]);
  return crypto.subtle.verify("HMAC", k, sigBytes, enc.encode(`${carimbo}\n${metodo}\n${caminho}\n${corpo}`));
}
