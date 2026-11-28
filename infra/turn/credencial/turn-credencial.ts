// ReiPair Remoto: credencial TURN temporaria (REST API do coturn, `use-auth-secret`). Secao 2.3.65.24.
// CODIGO DE REFERENCIA, nao publicado. Destino: supabase/functions/_shared/remoto-turn.ts do ReiPairSyS,
// chamado pelas Edge Functions `reipairsys-remoto-ticket` e `reipairsys-remoto-agente-ticket` depois que o banco
// autorizou a sessao (a funcao SO ASSINA; quem pode pedir e' decidido por remoto.fn_emitir_ticket).
//
// Formato (README.turnserver do coturn, "TURN REST API"):
//   usuario = <expiracao em segundos Unix> ":" <sid>
//   senha   = base64( HMAC-SHA1( segredo_compartilhado, usuario ) )
// O coturn recusa o usuario depois da expiracao e confere o HMAC com `static-auth-secret`.
// HMAC-SHA1 e' o que o coturn implementa neste modo; nao e' usado como hash de colisao.
//
// TypeScript puro: usa so Web Crypto (crypto.subtle), igual no Deno (Edge) e no Node 20+.
// Segredo: variavel REMOTO_TURN_SECRET (so o NOME aqui; o valor mora nos secrets das Edge Functions e em /etc/reipair-turn/segredo na VM).
// Logs: nunca imprimir segredo, senha nem o usuario completo (o sid identifica a sessao).

export const VALIDADE_PADRAO_S = 600; // 10 min: cobre a negociacao e renovacao; a sessao longa renova a credencial.
export const VALIDADE_MIN_S = 60;
export const VALIDADE_MAX_S = 3600;
export const SEGREDO_MIN = 32;

export type CredencialTurn = {
  username: string;
  credential: string;
  /** Instante de expiracao, segundos Unix. */
  expira_em: number;
  ttl: number;
  /** Pronto para `new RTCPeerConnection({ iceServers })` (e para o agente Pion). */
  iceServers: { urls: string[]; username: string; credential: string }[];
};

export type OpcoesTurn = {
  /** Dominio do coturn, ex.: turn.reipair.com.br (sem esquema). */
  dominio: string;
  /** Relogio injetavel para teste, em ms. Padrao Date.now(). */
  agoraMs?: number;
  validadeS?: number;
  /** Incluir turns: (TLS 5349). Padrao true. */
  tls?: boolean;
};

const SID = /^[A-Za-z0-9_-]{8,64}$/; // uuid sem restricao de hifen, ou id curto; nunca ':' (separador).
const DOMINIO = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$/i;

export function segredoValido(s: string | undefined | null): s is string {
  return typeof s === "string" && s.length >= SEGREDO_MIN;
}

export function sidValido(sid: unknown): sid is string {
  return typeof sid === "string" && SID.test(sid);
}

function paraBase64(bytes: Uint8Array): string {
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin);
}

async function hmacSha1Base64(segredo: string, mensagem: string): Promise<string> {
  const enc = new TextEncoder();
  const chave = await crypto.subtle.importKey("raw", enc.encode(segredo), { name: "HMAC", hash: "SHA-1" }, false, ["sign"]);
  const assinatura = await crypto.subtle.sign("HMAC", chave, enc.encode(mensagem));
  return paraBase64(new Uint8Array(assinatura));
}

/**
 * Emite a credencial temporaria. `sid` e' o id da sessao remota (remoto.sessoes.id): amarra o uso ao log do banco
 * sem expor dado pessoal ao coturn. Lanca Error com codigo curto (sem dado sensivel) em entrada invalida.
 */
export async function emitirCredencialTurn(segredo: string | undefined | null, sid: string, op: OpcoesTurn): Promise<CredencialTurn> {
  if (!segredoValido(segredo)) throw new Error("turn_nao_configurado");
  if (!sidValido(sid)) throw new Error("sid_invalido");
  if (typeof op.dominio !== "string" || !DOMINIO.test(op.dominio)) throw new Error("dominio_invalido");
  const ttl = op.validadeS ?? VALIDADE_PADRAO_S;
  if (!Number.isInteger(ttl) || ttl < VALIDADE_MIN_S || ttl > VALIDADE_MAX_S) throw new Error("validade_invalida");

  const agora = Math.floor((op.agoraMs ?? Date.now()) / 1000);
  const expira_em = agora + ttl;
  const username = `${expira_em}:${sid}`;
  const credential = await hmacSha1Base64(segredo, username);

  const urls = [
    `stun:${op.dominio}:3478`,
    `turn:${op.dominio}:3478?transport=udp`,
    `turn:${op.dominio}:3478?transport=tcp`,
  ];
  if (op.tls !== false) urls.push(`turns:${op.dominio}:5349?transport=tcp`);
  return { username, credential, expira_em, ttl, iceServers: [{ urls, username, credential }] };
}

/** Confere uma credencial como o coturn faz (util para teste e diagnostico, nao para producao). */
export async function conferirCredencialTurn(segredo: string, username: string, credential: string, agoraMs = Date.now()): Promise<boolean> {
  const i = username.indexOf(":");
  if (i < 1) return false;
  const exp = Number(username.slice(0, i));
  if (!Number.isInteger(exp) || exp <= Math.floor(agoraMs / 1000)) return false;
  const esperado = await hmacSha1Base64(segredo, username);
  if (esperado.length !== credential.length) return false;
  let dif = 0;
  for (let k = 0; k < esperado.length; k++) dif |= esperado.charCodeAt(k) ^ credential.charCodeAt(k);
  return dif === 0;
}

/*
 * Como encaixar na Edge do ticket (reipairsys-remoto-ticket), depois de `payloadDaRpc` e antes de responder:
 *
 *   import { emitirCredencialTurn } from "../_shared/remoto-turn.ts";
 *   const turn = await emitirCredencialTurn(Deno.env.get("REMOTO_TURN_SECRET"), payload.sid, {
 *     dominio: Deno.env.get("REMOTO_TURN_DOMINIO") ?? "turn.reipair.com.br",
 *   });
 *   return resposta(200, { ok: true, ticket, expira_em, iceServers: turn.iceServers, turn_expira_em: turn.expira_em }, origem);
 *
 * Se REMOTO_TURN_SECRET faltar, responder sem iceServers de TURN (so STUN publico nao e' usado: ver 2.3.65.24) e logar
 * apenas "[remoto-ticket] turn_nao_configurado". Resposta com Cache-Control: no-store (a funcao `resposta` ja faz).
 * Renovacao: o navegador/agente pede nova credencial pelo mesmo endpoint antes de `turn_expira_em` (iceRestart).
 */
