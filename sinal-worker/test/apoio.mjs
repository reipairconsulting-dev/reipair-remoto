// Apoio dos testes do Worker de sinalizacao (sem Cloudflare, sem rede, sem segredo real).
// Os valores abaixo sao FALSOS, so para teste. O ticket e assinado aqui com node:crypto, de forma
// independente do verificador (que usa Web Crypto), para provar que o formato bate.
import { createHmac, randomUUID } from "node:crypto";
import assert from "node:assert/strict";

export class WsFalso {
  constructor() { this.enviadas = []; this.fechado = false; this.codigoFechamento = null; this.anexo = null; }
  send(m) { this.enviadas.push(JSON.parse(m)); }
  close(codigo) { this.fechado = true; this.codigoFechamento = codigo ?? 1000; }
  serializeAttachment(v) { this.anexo = structuredClone(v); }
  deserializeAttachment() { return this.anexo === null ? null : structuredClone(this.anexo); }
}

globalThis.WebSocketPair = function () { return { 0: new WsFalso(), 1: new WsFalso() }; };
// Response com status 101 nao existe no Node; basta devolver um objeto.
globalThis.Response = class {
  constructor(corpo, init) { this.corpo = corpo; Object.assign(this, init); this.headers = new Headers((init && init.headers) || {}); }
};

export const SEGREDO = "segredo-falso-de-teste-com-mais-de-32-caracteres";
export const ENV_BASE = {
  REMOTO_TICKET_SECRET: SEGREDO,
  REMOTO_SUPABASE_URL: "https://projeto-falso.supabase.co",
  REMOTO_SUPABASE_SERVICE_KEY: "chave-falsa-de-teste-123456789",
};
export const SID = "123e4567-e89b-42d3-a456-426614174000";
export const LID = "223e4567-e89b-42d3-a456-426614174000";
export const DID = "323e4567-e89b-42d3-a456-426614174000";
export const AGORA_S = 1_800_000_000;

const b64u = (buf) => Buffer.from(buf).toString("base64url");

export function fazerTicket({ papel = "tecnico", sid = SID, lid = LID, did = null, jti = randomUUID(), iat = AGORA_S, exp = iat + 120, segredo = SEGREDO, extra = {} } = {}) {
  const payload = { v: 1, aud: "reipair-remoto-sinal", jti, sid, lid, did, pap: papel, iat, exp, ...extra };
  const p = b64u(Buffer.from(JSON.stringify(payload)));
  const s = b64u(createHmac("sha256", segredo).update(`rr1.${p}`).digest());
  return { ticket: `rr1.${p}.${s}`, payload };
}

const HEX_A = Array.from({ length: 32 }, (_, i) => (i * 7 % 256).toString(16).padStart(2, "0").toUpperCase()).join(":");
const HEX_B = Array.from({ length: 32 }, (_, i) => (255 - i * 5).toString(16).padStart(2, "0").toUpperCase()).join(":");
const HEX_C = Array.from({ length: 32 }, (_, i) => (i * 11 % 256).toString(16).padStart(2, "0").toUpperCase()).join(":");
export const IMP = { tecnico: HEX_A, agente: HEX_B, outra: HEX_C };
export const sdpCom = (hex) => `v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=fingerprint:sha-256 ${hex}\r\n`;

export function criarSalaFalsa(Sala, { env = {}, agoraMs = AGORA_S * 1000, state } = {}) {
  const sockets = state ? state.sockets : [];
  let alarme = state ? state.alarme : null;
  const guardado = state ? state.guardado : new Map();
  const estado = {
    sockets, guardado,
    get alarme() { return alarme; },
    acceptWebSocket(ws) { sockets.push(ws); },
    getWebSockets() { return sockets.filter((s) => !s.fechado); },
    storage: {
      getAlarm: async () => alarme, setAlarm: async (t) => { alarme = t; },
      get: async (k) => guardado.get(k), put: async (k, v) => { guardado.set(k, structuredClone(v)); },
      delete: async (k) => { guardado.delete(k); },
    },
  };
  const sala = new Sala(estado, { ...ENV_BASE, ...env });
  sala.agora = () => agoraMs;
  sala.estado = estado;
  sala.sockets = sockets;
  sala.alarme = () => alarme;
  return sala;
}

/** Simula a hibernacao/descarte do objeto: instancia nova sobre o mesmo storage e os mesmos sockets. */
export function reiniciarSala(Sala, sala, env = {}) {
  const nova = criarSalaFalsa(Sala, { env, agoraMs: sala.agora(), state: sala.estado });
  return nova;
}

/** Pedido de upgrade como o Worker o repassa ao objeto: ticket no Sec-WebSocket-Protocol. */
export const reqWs = (papel, { sid = SID, ip = "203.0.113.7", ticket = null, protocolo } = {}) => {
  const cab = { "cf-connecting-ip": ip };
  if (protocolo !== undefined) cab["sec-websocket-protocol"] = protocolo;
  else if (ticket) cab["sec-websocket-protocol"] = `reipair.v1, ${ticket}`;
  return { url: `https://x/ws?papel=${papel}&sid=${sid}`, headers: { get: (k) => cab[k.toLowerCase()] ?? null } };
};
export const RECUSA_HTTP = 403;

/**
 * Tenta entrar. Devolve {r, ws}: ws e o socket do servidor quando a resposta foi 101; null quando o objeto recusou
 * (HTTP 403 neutro, sem socket).
 */
export async function tentar(sala, papel, ticket, opcoes = {}) {
  const antes = sala.sockets.length;
  const r = await sala.fetch(reqWs(papel, { ...opcoes, ticket }));
  const ws = r.status === 101 ? sala.sockets.at(-1) : null;
  if (r.status !== 101) assert.equal(sala.sockets.length, antes, "recusa nao pode aceitar socket");
  return { r, ws };
}

/** Atalho: entra e exige sucesso. */
export async function entrar(sala, papel, ticket, opcoes) {
  const { r, ws } = await tentar(sala, papel, ticket, opcoes);
  assert.equal(r.status, 101, `esperava 101, veio ${r.status}`);
  assert.equal(r.headers.get("Sec-WebSocket-Protocol"), "reipair.v1", "so o subprotocolo, nunca o ticket");
  return ws;
}
