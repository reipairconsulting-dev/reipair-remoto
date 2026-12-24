// Sinalizacao do ReiPair Remoto em Cloudflare Workers + Durable Object (E2: ticket rr1).
// Um Durable Object por SESSAO (sala = sid). So repassa oferta, resposta e candidato entre o "agente" e o
// "tecnico" da mesma sessao. Nunca ve video nem entrada (P2P cifrado). Usa a API de hibernacao de WebSocket.
//
// ENTRADA (secao 2.3.65.19/21 do documento mestre):
//  - URL: /ws?papel=agente|tecnico&sid=<uuid da sessao>. O sid NAO e segredo (identifica o objeto).
//  - O TICKET rr1 vai no cabecalho Sec-WebSocket-Protocol (A5), nunca na URL: o cliente oferece
//    "reipair.v1, rr1.<payload>.<assinatura>"; a resposta escolhe so "reipair.v1".
//  - O WORKER confere o ticket SEM ESTADO (HMAC-SHA256 com REMOTO_TICKET_SECRET, v, aud, exp/iat, papel e
//    sid da URL) ANTES de tocar no Durable Object: sid sem ticket valido nunca cria objeto.
//  - O DURABLE OBJECT confere de novo e garante o USO UNICO do jti (A4): guarda o jti no storage ate o exp.
//    O Worker NAO tem chave do banco. A checagem de revogacao POR CONEXAO (sessao ainda autorizada, tecnico
//    ainda membro da loja) fica para uma Edge Function intermediaria FUTURA; hoje a janela e a validade do
//    ticket (120 s), porque so a Edge Function emite o ticket e so depois do aceite.
//  - Um tecnico e um agente por sessao; loja (lid) e dispositivo (did) dos dois tickets precisam bater.
//  - Toda recusa responde igual: HTTP 403 "entrada recusada", sem dizer o motivo.
//
// IMPRESSAO DTLS (S2/A1/A3): cada lado manda o SDP; o Worker extrai o a=fingerprint (sha-256, formato
// estrito) e a FIXA para aquela conexao autenticada pelo ticket; troca no meio e recusada. O certificado
// DTLS e estavel por WebSocket (A3), entao renegociar nao muda a impressao. Quando o par sai, a impressao
// fixada do que ficou e zerada. A resposta do agente leva o compromisso H(nonce) (A1); o codigo de
// verificacao e calculado nas pontas (protocolo/sas.go, pagina/regras.js).

import { ehUuid, verificarTicket, TICKET_TOLERANCIA_RELOGIO_SEGUNDOS } from "./dominio/ticket.js";
import { SUBPROTOCOLO_ESTADO, abrirPasse, passeDoCabecalho } from "./dominio/passe-estado.js";
import { impressaoDoSdp } from "./dominio/sdp.js";
import { LimiteTaxa } from "./dominio/limite.js";
import { SUBPROTOCOLO, ticketDoCabecalho } from "./dominio/subprotocolo.js";
import {
  SUBPROTOCOLO_PRESENCA, chavesDoServidor, credencialDoCabecalho, verificarCredencial, verificarProvaPresenca, verificarInterno, paraB64u,
} from "./dominio/servidor.js";

const PAPEIS = ["agente", "tecnico"];
const REPASSAVEIS = new Set(["oferta", "resposta", "candidato"]);
const VERSAO = 1; // protocolo.Versao
const ROTA_AO_VIVO = "/estado-ao-vivo";
const OBSERVADORES_MAX = 20; // telas acompanhando o mesmo computador
const OBSERVACAO_MAX_MS = 2 * 60 * 60_000; // depois disso a tela pede passe novo, e o banco confere o acesso de novo
const TAMANHO_MAX = 64 * 1024; // igual a protocolo.SinalTamanhoMax
const MOTIVO_RECUSA = "entrada recusada"; // igual a protocolo.MotivoRecusa
const TENTATIVAS_POR_MINUTO = 10; // por IP, por sessao
const ORIGENS_PADRAO = ["https://reipairsys.reipair.com.br"];
const DURACAO_MAX_MIN_PADRAO = 120; // teto da conexao de sinalizacao; o prazo exato da sessao virá da Edge Function futura
// 2.3.65.26 (07/12/2026): teto POR SESSAO vindo do banco no claim opcional "dmx" do ticket (assinado pela Edge, entao so o banco o define).
// dmx = 0: sessao sem limite de duracao (excecao por conta em remoto.duracao_sem_limite): a sinalizacao nao tem prazo e o alarme nao a fecha.
// dmx inteiro de 5 a 10080: teto em minutos. Ausente ou fora disso: DURACAO_MAX_MIN (padrao 120), como antes.
const DMX_MIN = 5;
const DMX_MAX = 10080;
const MARGEM_META_MS = 10 * 60_000;
const COMPROMISSO_RE = /^[0-9a-f]{64}$/;

const outroPapel = (papel) => (papel === "agente" ? "tecnico" : "agente");

// Cabecalhos da pagina de teste do tecnico (S10/A8): CSP sem inline, sem moldura, sem sniffing.
export function cabecalhosSeguros(host) {
  return {
    "Content-Security-Policy":
      "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
      `media-src 'self' blob: mediastream:; connect-src 'self' ws://${host} wss://${host}; ` +
      "base-uri 'none'; form-action 'none'; object-src 'none'; frame-ancestors 'none'",
    "X-Frame-Options": "DENY",
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "no-referrer",
  };
}

// S8: o navegador do tecnico so abre a sinalizacao a partir de uma origem conhecida: o ReiPairSyS de
// producao, as de ORIGENS_PERMITIDAS (virgula) e, SO com MODO_DEV=1, localhost, 127.0.0.1 e a propria
// pagina do Worker. Cliente sem Origin (agente, ferramentas) nao e navegador: so passa com ticket valido.
export function origemPermitida(origem, env, propria) {
  if (!origem) return true;
  if (ORIGENS_PADRAO.includes(origem)) return true;
  const extras = String((env && env.ORIGENS_PERMITIDAS) || "").split(",").map((s) => s.trim()).filter(Boolean);
  if (extras.includes(origem)) return true;
  if (env && env.MODO_DEV === "1") {
    if (origem === propria) return true;
    return /^https?:\/\/(localhost|127\.0\.0\.1)(:\d{1,5})?$/.test(origem);
  }
  return false;
}

function registrar(evento, campos) {
  console.log(JSON.stringify({ evento, ...campos })); // nunca ticket, segredo, SDP nem IP
}

const recusa = () => new Response(MOTIVO_RECUSA, { status: 403 });
const jsonResp = (obj) => new Response(JSON.stringify(obj), { status: 200, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" } });

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/presenca") return presenca(request, env, url);
    if (url.pathname === ROTA_AO_VIVO) return estadoAoVivo(request, env, url);
    if (url.pathname.startsWith("/interno/")) return interno(request, env, url);
    if (url.pathname !== "/ws") {
      // A8: a pagina de teste so existe em modo dev; em producao nao e servida.
      if (env.MODO_DEV !== "1") return new Response("nao encontrado", { status: 404, headers: { "X-Content-Type-Options": "nosniff" } });
      const resp = await env.ASSETS.fetch(request);
      const h = new Headers(resp.headers);
      for (const [k, v] of Object.entries(cabecalhosSeguros(url.host))) h.set(k, v);
      return new Response(resp.body, { status: resp.status, statusText: resp.statusText, headers: h });
    }
    if (request.headers.get("Upgrade") !== "websocket") {
      return new Response("esperava WebSocket", { status: 426 });
    }
    const papel = url.searchParams.get("papel") || "";
    const sid = (url.searchParams.get("sid") || "").toLowerCase();
    if (!PAPEIS.includes(papel) || !ehUuid(sid)) {
      return new Response("pedido invalido", { status: 400 });
    }
    if (papel === "tecnico" && !origemPermitida(request.headers.get("Origin"), env, url.origin)) {
      return new Response("origem nao permitida", { status: 403 });
    }
    // A5: confere o ticket SEM ESTADO antes de qualquer Durable Object. Sem ticket valido nao ha objeto.
    const ticket = ticketDoCabecalho(request.headers.get("Sec-WebSocket-Protocol"));
    const v = ticket
      ? await verificarTicket(ticket, env.REMOTO_TICKET_SECRET, Math.floor(Date.now() / 1000), { sessaoId: sid, papel })
      : { ok: false, erro: "sem_ticket" };
    if (!v.ok) {
      registrar("recusa", { motivo: v.erro, papel, etapa: "worker" });
      return recusa();
    }
    // Limite de taxa opcional (binding ratelimits, ver wrangler.jsonc): por regiao, aproximado.
    if (env.LIMITE_ENTRADA) {
      try {
        const { success } = await env.LIMITE_ENTRADA.limit({ key: `${papel}:${request.headers.get("CF-Connecting-IP") || "?"}` });
        if (!success) { registrar("recusa", { motivo: "limite_de_taxa_worker", papel }); return recusa(); }
      } catch (_) { /* binding indisponivel: o limite do objeto continua valendo */ }
    }
    return env.SALA.get(env.SALA.idFromName(sid)).fetch(request);
  },
};

// ---------------------------------------------------------------------------------------------------------------------
// PRESENCA (2.3.65.25, R2): um Durable Object por COMPUTADOR ("pres:<computador uuid>"). O programa abre um WebSocket de saida e a credencial rc1
// (assinada pelo servidor, 7 dias) vai no Sec-WebSocket-Protocol ("reipair.pres.v1, rc1.<P>.<S>"). O Worker de borda confere a credencial SEM ESTADO
// antes de tocar no objeto (HTTP 403 neutro, sem criar objeto). O objeto sorteia um nonce e confere a prova de posse (Ed25519 v2, contexto presenca).
// SEM setTimeout, setInterval nem alarme: nada impede a hibernacao. O ping de protocolo do programa e respondido pelo runtime sem acordar o objeto.
// O ID de 9 digitos NUNCA e nome de objeto: so a Edge (ja autenticada) traduz ID em uuid e chama /interno/*.
// ---------------------------------------------------------------------------------------------------------------------
async function presenca(request, env, _url) {
  if (request.headers.get("Upgrade") !== "websocket") return new Response("esperava WebSocket", { status: 426 });
  const cred = credencialDoCabecalho(request.headers.get("Sec-WebSocket-Protocol"));
  const v = cred ? await verificarCredencial(cred, chavesDoServidor(env.REMOTO_SERVIDOR_PUB), Math.floor(Date.now() / 1000)) : { ok: false, erro: "sem_credencial" };
  if (!v.ok) {
    registrar("recusa", { motivo: v.erro, etapa: "presenca_worker" });
    return recusa();
  }
  return env.PRES.get(env.PRES.idFromName("pres:" + v.payload.cid)).fetch(request);
}

// ESTADO AO VIVO (24/12/2026): a lista do ReiPairSyS deixa de perguntar de tempos em tempos. A tela abre um WebSocket por computador, com o passe cifrado
// emitido pela Edge, e o objeto de presenca avisa quando o computador liga ou desliga. O passe e conferido aqui SEM ESTADO, antes de tocar no objeto.
async function estadoAoVivo(request, env, url) {
  if (request.headers.get("Upgrade") !== "websocket") return new Response("esperava WebSocket", { status: 426 });
  if (!origemPermitida(request.headers.get("Origin"), env, url.origin)) return new Response("origem nao permitida", { status: 403 });
  const v = await abrirPasse(passeDoCabecalho(request.headers.get("Sec-WebSocket-Protocol")), env.REMOTO_TICKET_SECRET, Math.floor(Date.now() / 1000));
  if (!v.ok) { registrar("recusa", { motivo: v.erro, etapa: "estado_ao_vivo" }); return recusa(); }
  return env.PRES.get(env.PRES.idFromName("pres:" + v.cid)).fetch(request);
}

// Rotas internas (so a Edge): HMAC com REMOTO_INTERNO_SECRET e carimbo. Resposta sempre neutra em caso de recusa.
async function interno(request, env, url) {
  if (request.method !== "POST") return new Response("nao encontrado", { status: 404 });
  const corpo = await request.text();
  if (corpo.length > 8192) return recusa();
  const ok = await verificarInterno(env.REMOTO_INTERNO_SECRET, request.headers, "POST", url.pathname, corpo, Math.floor(Date.now() / 1000));
  if (!ok) { registrar("recusa", { motivo: "hmac_interno" }); return recusa(); }
  let obj;
  try { obj = JSON.parse(corpo); } catch (_) { return new Response("pedido invalido", { status: 400 }); }
  if (url.pathname === "/interno/estados") return estadosEmLote(obj, env);
  const cid = obj && typeof obj.computador === "string" ? obj.computador.toLowerCase() : "";
  if (!ehUuid(cid) || (url.pathname !== "/interno/pedido" && url.pathname !== "/interno/estado")) return new Response("pedido invalido", { status: 400 });
  const resp = await env.PRES.get(env.PRES.idFromName("pres:" + cid)).fetch(new Request("https://presenca.interno" + url.pathname, { method: "POST", body: corpo }));
  return new Response(resp.body, { status: resp.status, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" } });
}

// R3b: estado (online ou nao) de VARIOS computadores numa chamada so (a lista Recentes/Favoritos do ReiPairSyS). Nao grava nada: cada objeto de
// presenca so olha os sockets abertos. A Edge manda so uuid que ela mesma leu do banco para aquela loja e tecnico (nunca ID digitado). Maximo de 30
// por chamada (cabe no limite de subrequisicoes do plano gratuito) e uuid repetido conta uma vez.
export const MAX_ESTADOS_LOTE = 30;
export async function estadosEmLote(obj, env) {
  const lista = obj && Array.isArray(obj.computadores) ? obj.computadores : null;
  if (!lista || lista.length === 0 || lista.length > MAX_ESTADOS_LOTE) return new Response("pedido invalido", { status: 400 });
  const ids = [];
  for (const c of lista) {
    const cid = typeof c === "string" ? c.toLowerCase() : "";
    if (!ehUuid(cid)) return new Response("pedido invalido", { status: 400 });
    if (!ids.includes(cid)) ids.push(cid);
  }
  const estados = {};
  await Promise.all(ids.map(async (cid) => {
    try {
      const r = await env.PRES.get(env.PRES.idFromName("pres:" + cid)).fetch(new Request("https://presenca.interno/interno/estado", { method: "POST", body: "{}" }));
      const j = await r.json();
      estados[cid] = j && j.online === true;
    } catch (_) { estados[cid] = false; }
  }));
  return new Response(JSON.stringify({ estados }), { status: 200, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" } });
}

export class Presenca {
  constructor(state, env) {
    this.state = state;
    this.env = env || {};
    this.agora = () => Date.now();
    // "ping" da tela que acompanha o estado: respondido pelo runtime sem acordar o objeto (o programa usa ping de protocolo, nao este texto).
    try {
      if (state && typeof state.setWebSocketAutoResponse === "function" && typeof WebSocketRequestResponsePair === "function") {
        state.setWebSocketAutoResponse(new WebSocketRequestResponsePair(PING_PEDIDO, PING_RESPOSTA));
      }
    } catch (_) { /* sem auto-resposta: o ping cai em webSocketMessage e e descartado */ }
  }

  anexo(ws) { try { return ws.deserializeAttachment() || {}; } catch (_) { return {}; } }
  gravar(ws, m) { try { ws.serializeAttachment({ ...this.anexo(ws), ...m }); } catch (_) { /* fechado */ } }
  enviar(ws, obj) { try { ws.send(JSON.stringify(obj)); return true; } catch (_) { return false; } }
  presentes() { return this.state.getWebSockets().filter((w) => this.anexo(w).estado === "presente"); }
  observadores() { return this.state.getWebSockets().filter((w) => this.anexo(w).estado === "observador"); }

  // Avisa as telas so quando o estado MUDOU para elas. `saindo` = socket que esta fechando (nao conta, mesmo que o anexo dele nao possa mais ser gravado).
  avisarObservadores(saindo = null) {
    const online = this.presentes().some((w) => w !== saindo);
    for (const ws of this.observadores()) {
      const a = this.anexo(ws);
      if (a.ate <= this.agora()) { this.gravar(ws, { estado: "fechando" }); try { ws.close(1000, "prazo"); } catch (_) { /* fechado */ } continue; }
      if (a.online !== online && this.enviar(ws, { v: 1, tipo: "estado", online })) this.gravar(ws, { online });
    }
  }

  async aceitarObservador(request) {
    const v = await abrirPasse(passeDoCabecalho(request.headers.get("Sec-WebSocket-Protocol")), this.env.REMOTO_TICKET_SECRET, Math.floor(this.agora() / 1000));
    if (!v.ok || this.observadores().filter((w) => this.anexo(w).ate > this.agora()).length >= OBSERVADORES_MAX) return recusa();
    const [cliente, servidor] = Object.values(new WebSocketPair());
    this.state.acceptWebSocket(servidor);
    const online = this.presentes().length > 0;
    servidor.serializeAttachment({ estado: "observador", online, ate: this.agora() + OBSERVACAO_MAX_MS });
    this.enviar(servidor, { v: 1, tipo: "estado", online });
    return new Response(null, { status: 101, webSocket: cliente, headers: { "Sec-WebSocket-Protocol": SUBPROTOCOLO_ESTADO } });
  }

  async fetch(request) {
    const url = new URL(request.url);
    if (url.pathname === "/interno/pedido" || url.pathname === "/interno/estado") {
      const alvos = this.presentes();
      if (url.pathname === "/interno/estado") return jsonResp({ online: alvos.length > 0 });
      let obj;
      try { obj = JSON.parse(await request.text()); } catch (_) { obj = null; }
      let entregue = false;
      if (obj && obj.pedido && typeof obj.pedido === "object") {
        for (const ws of alvos) entregue = this.enviar(ws, { v: 1, tipo: "pedido_conexao", pedido: obj.pedido }) || entregue;
      }
      return jsonResp({ entregue });
    }
    if (request.headers.get("Upgrade") !== "websocket") return new Response("esperava WebSocket", { status: 426 });
    if (url.pathname === ROTA_AO_VIVO) return this.aceitarObservador(request);
    // defesa em profundidade: o objeto confere a credencial de novo (quem chega aqui pode nao ter vindo do Worker de borda)
    const cred = credencialDoCabecalho(request.headers.get("Sec-WebSocket-Protocol"));
    const v = cred ? await verificarCredencial(cred, chavesDoServidor(this.env.REMOTO_SERVIDOR_PUB), Math.floor(Date.now() / 1000)) : { ok: false };
    if (!v.ok) return recusa();
    const par = new WebSocketPair();
    const [cliente, servidor] = Object.values(par);
    this.state.acceptWebSocket(servidor);
    // O estado fica SO no anexo (ate 16 KB): nenhuma escrita em storage por conexao.
    servidor.serializeAttachment({ estado: "novo", cid: v.payload.cid, pub: v.payload.pub, host: url.host.toLowerCase() });
    return new Response(null, { status: 101, webSocket: cliente, headers: { "Sec-WebSocket-Protocol": SUBPROTOCOLO_PRESENCA } });
  }

  async webSocketMessage(ws, mensagem) {
    if (typeof mensagem !== "string" || mensagem.length > 16 * 1024) return;
    const a = this.anexo(ws);
    if (a.estado === "observador") return; // a tela so escuta: nada que ela mande tem efeito
    let m;
    try { m = JSON.parse(mensagem); } catch (_) { return; }
    if (!m || m.v !== 1 || m.tipo !== "presenca" || m.dispositivo !== a.cid) {
      if (a.estado !== "presente") { try { ws.close(1008, MOTIVO_RECUSA); } catch (_) { /* fechado */ } }
      return;
    }
    if (a.estado === "novo") {
      const nonce = paraB64u(crypto.getRandomValues(new Uint8Array(32)));
      this.gravar(ws, { estado: "desafiado", nonce });
      this.enviar(ws, { v: 1, tipo: "desafio", nonce });
      return;
    }
    if (a.estado === "desafiado") {
      const ok = await verificarProvaPresenca(
        { pub: a.pub, cid: a.cid, host: a.host, nonce: a.nonce, carimbo: m.carimbo, assinatura: m.assinatura },
        Math.floor(Date.now() / 1000));
      if (m.host !== a.host || !ok) {
        registrar("recusa", { motivo: "prova_presenca" });
        try { ws.close(1008, MOTIVO_RECUSA); } catch (_) { /* fechado */ }
        return;
      }
      // uma presenca por computador: a conexao nova derruba a antiga (a antiga pode ser um TCP morto)
      for (const outro of this.presentes()) {
        if (outro !== ws) {
          this.gravar(outro, { estado: "fechando" });
          try { outro.close(1000, "substituida"); } catch (_) { /* fechado */ }
          registrar("presenca_duplicada", {});
        }
      }
      this.gravar(ws, { estado: "presente", nonce: null });
      this.enviar(ws, { v: 1, tipo: "presenca_ok" });
      this.avisarObservadores();
    }
    // estado "presente": mensagens do programa (resposta_pedido etc.) nao tem efeito no Worker
  }

  async webSocketClose(ws, codigo, motivo) {
    const eraPresente = this.anexo(ws).estado === "presente";
    this.gravar(ws, { estado: "fechando" });
    try { ws.close(codigo === 1005 || codigo === 1006 ? 1000 : codigo, motivo); } catch (_) { /* fechado */ }
    if (eraPresente) this.avisarObservadores(ws);
  }

  async webSocketError(ws) {
    const eraPresente = this.anexo(ws).estado === "presente";
    this.gravar(ws, { estado: "fechando" });
    if (eraPresente) this.avisarObservadores(ws);
  }
}

// Par pedido/resposta do keepalive da sinalizacao (a pagina do tecnico manda PING_PEDIDO a cada 25 s).
export const PING_PEDIDO = "ping";
export const PING_RESPOSTA = "pong";

export class Sala {
  constructor(state, env) {
    this.state = state;
    this.env = env || {};
    this.agora = () => Date.now();
    this.limite = new LimiteTaxa(TENTATIVAS_POR_MINUTO, 60_000);
    this.meta = null; // {lid, did, ate}: fixado pelo primeiro ticket aceito, com expiracao (A10)
    this.jtis = new Map(); // jti -> ate (ms): uso unico garantido pelo proprio objeto da sessao (A4)
    this.carregando = null;
    // Keepalive da pagina do tecnico: o texto "ping" e respondido pelo runtime com "pong" SEM acordar o objeto (nem custo de execucao).
    try {
      if (state && typeof state.setWebSocketAutoResponse === "function" && typeof WebSocketRequestResponsePair === "function") {
        state.setWebSocketAutoResponse(new WebSocketRequestResponsePair(PING_PEDIDO, PING_RESPOSTA));
      }
    } catch (_) { /* sem auto-resposta: o ping cai em webSocketMessage e e descartado */ }
  }

  duracaoMs() {
    const n = Number(this.env.DURACAO_MAX_MIN);
    return (Number.isFinite(n) && n > 0 ? n : DURACAO_MAX_MIN_PADRAO) * 60_000;
  }

  // Prazo da conexao (ms) ou null = sem prazo (dmx 0 do ticket). O claim so vale dentro da faixa; fora dela cai no teto do ambiente.
  prazoDoTicket(payload, agora) {
    const dmx = payload ? payload.dmx : undefined;
    if (dmx === 0) return null;
    if (Number.isInteger(dmx) && dmx >= DMX_MIN && dmx <= DMX_MAX) return agora + dmx * 60_000;
    return agora + this.duracaoMs();
  }

  // Carrega meta, jtis e limite do storage (sobrevivem a hibernacao). FALHA FECHADA: se nao der para ler, recusa.
  async pronto() {
    if (!this.carregando) {
      this.carregando = (async () => {
        const st = this.state.storage;
        const [meta, jtis, limite] = await Promise.all([st.get("meta"), st.get("jtis"), st.get("limite")]);
        const agora = this.agora();
        this.meta = meta && meta.ate > agora ? meta : null;
        this.jtis = new Map(Object.entries(jtis || {}).filter(([, ate]) => ate > agora));
        this.limite.importar(limite, agora);
        return true;
      })().catch(() => { this.carregando = null; return false; });
    }
    return this.carregando;
  }

  purgar(agora) {
    for (const [j, ate] of this.jtis) if (ate <= agora) this.jtis.delete(j);
    if (this.meta && this.meta.ate <= agora && this.state.getWebSockets().length === 0) this.meta = null;
  }

  anexo(ws) {
    try { return ws.deserializeAttachment() || {}; } catch (_) { return {}; }
  }

  gravar(ws, mudancas) {
    try { ws.serializeAttachment({ ...this.anexo(ws), ...mudancas }); } catch (_) { /* socket ja fechado */ }
  }

  // A6: todo send passa por aqui.
  enviar(ws, obj) {
    try { ws.send(typeof obj === "string" ? obj : JSON.stringify(obj)); return true; } catch (_) { return false; }
  }

  ocupante(papel, exceto = null) {
    for (const ws of this.state.getWebSockets()) {
      if (ws === exceto) continue;
      const a = this.anexo(ws);
      if (a.papel === papel && a.estado === "dentro") return ws;
    }
    return null;
  }

  async persistir(agora) {
    const st = this.state.storage;
    this.purgar(agora);
    await Promise.all([
      st.put("jtis", Object.fromEntries(this.jtis)),
      this.meta ? st.put("meta", this.meta) : st.delete("meta"),
      st.put("limite", this.limite.exportar(agora)),
    ]);
  }

  async fetch(request) {
    const url = new URL(request.url);
    const papel = url.searchParams.get("papel");
    const sid = (url.searchParams.get("sid") || "").toLowerCase();
    const ip = request.headers.get("CF-Connecting-IP") || "desconhecido";
    if (!PAPEIS.includes(papel) || !ehUuid(sid)) return recusa();
    if (!(await this.pronto())) { registrar("recusa", { motivo: "storage_indisponivel", papel }); return recusa(); }
    const agora = this.agora();
    this.purgar(agora);

    // Limite por IP dentro da sessao (persistido: sobrevive a hibernacao).
    const dentroDoLimite = this.limite.permitir(ip, agora);
    try { await this.state.storage.put("limite", this.limite.exportar(agora)); } catch (_) { return recusa(); }
    if (!dentroDoLimite) { registrar("recusa", { motivo: "limite_de_taxa", papel }); return recusa(); }

    // O objeto confere o ticket de novo (defesa em profundidade): quem chega aqui pode nao ter vindo do Worker de borda.
    const ticket = ticketDoCabecalho(request.headers.get("Sec-WebSocket-Protocol"));
    const v = ticket
      ? await verificarTicket(ticket, this.env.REMOTO_TICKET_SECRET, Math.floor(this.agora() / 1000), { sessaoId: sid, papel })
      : { ok: false, erro: "sem_ticket" };
    if (!v.ok) { registrar("recusa", { motivo: v.erro, papel }); return recusa(); }
    const { jti, lid, did, exp } = v.payload;

    // ---- Trecho SINCRONO (sem await): confere e reserva tudo antes de aceitar o socket. ----
    const agora2 = this.agora();
    if (this.jtis.has(jti)) { registrar("recusa", { motivo: "ticket_ja_usado", papel }); return recusa(); }
    if (this.ocupante(papel)) { registrar("recusa", { motivo: "papel_ocupado", papel }); return recusa(); }
    if (this.meta && this.meta.ate > agora2 && (this.meta.lid !== lid || this.meta.did !== did)) {
      registrar("recusa", { motivo: "dispositivo_ou_loja_divergente", papel });
      return recusa();
    }
    const outro = this.ocupante(outroPapel(papel));
    if (outro) {
      const ao = this.anexo(outro);
      if (ao.lid !== lid || ao.did !== did) {
        registrar("recusa", { motivo: "dispositivo_ou_loja_divergente", papel });
        return recusa();
      }
    }
    const prazo = this.prazoDoTicket(v.payload, agora2); // null = sessao sem limite (alarme ignora)
    this.jtis.set(jti, exp * 1000 + TICKET_TOLERANCIA_RELOGIO_SEGUNDOS * 1000);
    if (!this.meta || this.meta.ate <= agora2) this.meta = { lid, did, ate: (prazo ?? agora2 + this.duracaoMs()) + MARGEM_META_MS };
    const par = new WebSocketPair();
    const [cliente, servidor] = Object.values(par);
    this.state.acceptWebSocket(servidor);
    servidor.serializeAttachment({ papel, sid, estado: "dentro", lid, did, prazo });
    // ------------------------------------------------------------------------------------

    try {
      await this.persistir(agora2);
      await this.agendarAlarme();
    } catch (_) {
      // Sem como guardar o jti, nao ha uso unico garantido: falha fechada.
      this.jtis.delete(jti);
      this.gravar(servidor, { estado: "fechando" });
      try { servidor.close(1008, MOTIVO_RECUSA); } catch (_e) { /* ja fechado */ }
      return recusa();
    }
    registrar("entrada", { papel });
    const presente = this.ocupante(outroPapel(papel), servidor);
    this.enviar(servidor, { v: VERSAO, tipo: "par", presente: presente !== null });
    if (presente) this.enviar(presente, { v: VERSAO, tipo: "par", presente: true });
    return new Response(null, { status: 101, webSocket: cliente, headers: { "Sec-WebSocket-Protocol": SUBPROTOCOLO } });
  }

  // Recusa uma conexao ja aceita (viola o protocolo): avisa o par, responde generico e fecha.
  recusar(ws) {
    this.saiu(ws);
    this.enviar(ws, { v: VERSAO, tipo: "erro", motivo: MOTIVO_RECUSA });
    try { ws.close(1008, MOTIVO_RECUSA); } catch (_) { /* ja fechado */ }
  }

  async webSocketMessage(ws, mensagem) {
    const a = this.anexo(ws);
    if (a.estado !== "dentro") return;
    if (typeof mensagem !== "string" || mensagem.length > TAMANHO_MAX) return;
    let obj;
    try { obj = JSON.parse(mensagem); } catch (_) { obj = null; }
    if (!obj || obj.v !== VERSAO || !REPASSAVEIS.has(obj.tipo)) return; // descarta o resto

    if (obj.tipo === "oferta" || obj.tipo === "resposta") {
      // O tecnico oferece e o agente responde; cada um so manda o que e seu.
      if ((obj.tipo === "oferta") !== (a.papel === "tecnico")) return;
      const imp = impressaoDoSdp(obj.sdp);
      // sem impressao, mal formada, ambigua ou trocada no meio da conexao (A3: o certificado e estavel por WebSocket)
      if (imp === null || (a.imp && a.imp !== imp)) {
        registrar("recusa", { motivo: "impressao_dtls", papel: a.papel });
        this.recusar(ws);
        return;
      }
      // A1: a resposta do agente tem de carregar o compromisso H(nonce).
      if (obj.tipo === "resposta" && !(typeof obj.compromisso === "string" && COMPROMISSO_RE.test(obj.compromisso))) {
        registrar("recusa", { motivo: "sem_compromisso", papel: a.papel });
        this.recusar(ws);
        return;
      }
      if (!a.imp) this.gravar(ws, { imp });
    }
    const destino = this.ocupante(outroPapel(a.papel), ws);
    if (destino) this.enviar(destino, mensagem);
  }

  // A6: grava "fechando" em QUALQUER estado; so avisa o par se quem saiu estava dentro (R1).
  // A3: quando o par sai, a impressao fixada do que ficou e zerada.
  // Queda ANORMAL (1006 ou erro) do tecnico ja dentro: a sinalizacao so negocia a sessao; video e entrada seguem pelo WebRTC. NAO avisa o agente
  // (ele encerraria uma sessao saudavel). Fechamento limpo (1000 etc.) e o alarme de prazo continuam avisando; a queda do agente avisa o tecnico.
  saiu(ws, anormal = false) {
    const a = this.anexo(ws);
    this.gravar(ws, { estado: "fechando" });
    if (a.estado !== "dentro") return;
    if (anormal && a.papel === "tecnico") return;
    const outro = this.ocupante(outroPapel(a.papel), ws);
    if (outro) {
      this.gravar(outro, { imp: null });
      this.enviar(outro, { v: VERSAO, tipo: "par", presente: false });
    }
  }

  async webSocketClose(ws, codigo, motivo) {
    this.saiu(ws, codigo === 1006);
    try { ws.close(codigo === 1005 || codigo === 1006 ? 1000 : codigo, motivo); } catch (_) { /* ja fechado */ }
  }

  async webSocketError(ws) {
    this.saiu(ws, true);
  }

  // A9: agenda o alarme para o menor prazo entre as conexoes abertas.
  async agendarAlarme() {
    const st = this.state.storage;
    if (!st || !st.setAlarm) return;
    let menor = null;
    for (const ws of this.state.getWebSockets()) {
      const a = this.anexo(ws);
      if (a.estado === "dentro" && Number.isFinite(a.prazo) && (menor === null || a.prazo < menor)) menor = a.prazo;
    }
    if (menor !== null) await st.setAlarm(menor);
  }

  // A9: fecha a sinalizacao de quem passou do prazo; limpa o que venceu.
  async alarm() {
    const agora = this.agora();
    for (const ws of this.state.getWebSockets()) {
      const a = this.anexo(ws);
      if (a.estado === "dentro" && Number.isFinite(a.prazo) && a.prazo <= agora) {
        this.saiu(ws);
        try { ws.close(1000, "prazo da sessao"); } catch (_) { /* ja fechado */ }
      }
    }
    await this.pronto();
    try { await this.persistir(agora); } catch (_) { /* tenta no proximo alarme */ }
    await this.agendarAlarme();
  }
}
