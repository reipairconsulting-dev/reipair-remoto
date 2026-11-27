// Sinalizacao do ReiPair Remoto em Cloudflare Workers + Durable Object (E1: versao
// de TESTE, sem autenticacao; o E2 troca o codigo de sala pelo ticket assinado).
// Paridade com sinal/hub.go: so repassa oferta, resposta e candidato entre o
// "agente" e o "tecnico" da mesma sala. Nunca ve video nem entrada (P2P cifrado).
// Usa a API de hibernacao de WebSocket: sala ociosa nao gasta duracao.
//
// O codigo da sala NAO vai na URL (URL cai em log da Cloudflare e de proxy): o
// cliente abre /ws?papel=agente|tecnico e manda {"v":1,"tipo":"entrar","sala":...}
// como primeira mensagem. Como o destino so e conhecido depois dessa mensagem,
// todas as salas moram num unico Durable Object ("hub"), com o par (sala, papel)
// guardado como anexo de cada WebSocket. E1 de teste: o E2 volta a um objeto por
// sala quando o ticket assinado trouxer a sala no pedido.
// Cada papel tem um unico ocupante: um segundo com o mesmo papel e RECUSADO, com
// uma resposta generica que nao revela se a sala existe.

const PAPEIS = ["agente", "tecnico"];
const REPASSAVEIS = new Set(["oferta", "resposta", "candidato"]);
const VERSAO = 1; // protocolo.Versao
const TAMANHO_MAX = 64 * 1024; // igual a protocolo.SinalTamanhoMax
const SALA_RE = /^[A-Za-z0-9-]{4,32}$/;
const SALA_MIN_PADRAO = 16; // protocolo.SalaMinimaPadrao
const PRAZO_ENTRAR_MS = 10_000;
const MOTIVO_RECUSA = "entrada recusada"; // igual a protocolo.MotivoRecusa

const outroPapel = (papel) => (papel === "agente" ? "tecnico" : "agente");

// Cabecalhos da pagina do tecnico (S10): CSP sem inline, sem moldura, sem sniffing.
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

// S8: o navegador do tecnico so pode abrir a sinalizacao a partir de uma pagina
// de origem conhecida: a propria do Worker ou as listadas em ORIGENS_PERMITIDAS
// (separadas por virgula). Cliente sem Origin (agente, ferramentas) nao e navegador.
export function origemPermitida(origem, propria, lista) {
  if (!origem) return true;
  if (origem === propria) return true;
  return String(lista || "").split(",").map((s) => s.trim()).filter(Boolean).includes(origem);
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname !== "/ws") {
      const resp = await env.ASSETS.fetch(request); // pagina do tecnico (index.html, app.js)
      const h = new Headers(resp.headers);
      for (const [k, v] of Object.entries(cabecalhosSeguros(url.host))) h.set(k, v);
      return new Response(resp.body, { status: resp.status, statusText: resp.statusText, headers: h });
    }
    if (request.headers.get("Upgrade") !== "websocket") {
      return new Response("esperava WebSocket", { status: 426 });
    }
    const papel = url.searchParams.get("papel") || "";
    if (!PAPEIS.includes(papel)) {
      return new Response("pedido invalido", { status: 400 });
    }
    if (papel === "tecnico" && !origemPermitida(request.headers.get("Origin"), url.origin, env.ORIGENS_PERMITIDAS)) {
      return new Response("origem nao permitida", { status: 403 });
    }
    return env.SALA.get(env.SALA.idFromName("hub")).fetch(request);
  },
};

export class Sala {
  constructor(state, env) {
    this.state = state;
    this.minimo = Number((env && env.SALA_MIN) || SALA_MIN_PADRAO);
    this.agora = () => Date.now();
  }

  anexo(ws) {
    return ws.deserializeAttachment() || {};
  }

  // Ocupante atual (ja entrou, ainda aberto) de um papel numa sala, sem contar "exceto".
  ocupante(sala, papel, exceto = null) {
    for (const ws of this.state.getWebSockets()) {
      if (ws === exceto) continue;
      const a = this.anexo(ws);
      if (a.sala === sala && a.papel === papel && !a.fechando) return ws;
    }
    return null;
  }

  async fetch(request) {
    const url = new URL(request.url);
    const papel = url.searchParams.get("papel");
    const par = new WebSocketPair();
    const [cliente, servidor] = Object.values(par);
    this.state.acceptWebSocket(servidor);
    servidor.serializeAttachment({ papel, sala: null, t: this.agora() });
    // Quem nao mandar "entrar" no prazo e fechado (alarm).
    if (this.state.storage && this.state.storage.setAlarm) {
      const atual = this.state.storage.getAlarm ? await this.state.storage.getAlarm() : null;
      if (!atual) await this.state.storage.setAlarm(this.agora() + PRAZO_ENTRAR_MS);
    }
    return new Response(null, { status: 101, webSocket: cliente });
  }

  recusar(ws) {
    const a = this.anexo(ws);
    ws.serializeAttachment({ ...a, sala: null, fechando: true });
    try { ws.send(JSON.stringify({ v: VERSAO, tipo: "erro", motivo: MOTIVO_RECUSA })); } catch (_) { /* ja fechado */ }
    try { ws.close(1008, MOTIVO_RECUSA); } catch (_) { /* ja fechado */ }
  }

  entrar(ws, obj) {
    const a = this.anexo(ws);
    const ok = obj && obj.v === VERSAO && obj.tipo === "entrar" && typeof obj.sala === "string" &&
      SALA_RE.test(obj.sala) && obj.sala.length >= this.minimo && PAPEIS.includes(a.papel);
    if (!ok || this.ocupante(obj.sala, a.papel, ws)) { this.recusar(ws); return; }
    ws.serializeAttachment({ papel: a.papel, sala: obj.sala });
    const outro = this.ocupante(obj.sala, outroPapel(a.papel), ws);
    ws.send(JSON.stringify({ v: VERSAO, tipo: "par", presente: outro !== null }));
    if (outro) outro.send(JSON.stringify({ v: VERSAO, tipo: "par", presente: true }));
  }

  async webSocketMessage(ws, mensagem) {
    if (typeof mensagem !== "string" || mensagem.length > TAMANHO_MAX) {
      if (!this.anexo(ws).sala) this.recusar(ws);
      return;
    }
    let obj;
    try { obj = JSON.parse(mensagem); } catch (_) { obj = null; }
    const a = this.anexo(ws);
    if (!a.sala) { // primeira mensagem tem que ser "entrar"
      if (!a.fechando) this.entrar(ws, obj);
      return;
    }
    if (!obj || obj.v !== VERSAO || !REPASSAVEIS.has(obj.tipo)) return; // descarta o resto
    const destino = this.ocupante(a.sala, outroPapel(a.papel), ws);
    if (destino) destino.send(mensagem);
  }

  // R1: so avisa o par quando quem saiu era o ocupante atual do papel. Socket
  // que nunca entrou (recusado, mudo), que estamos fechando de proposito ou que
  // foi substituido por outro no mesmo papel nao gera aviso.
  saiu(ws) {
    const a = this.anexo(ws);
    if (!a.sala || a.fechando) return;
    if (this.ocupante(a.sala, a.papel, ws)) return; // ha outro no lugar: este era velho
    const outro = this.ocupante(a.sala, outroPapel(a.papel), ws);
    ws.serializeAttachment({ ...a, fechando: true });
    if (outro) outro.send(JSON.stringify({ v: VERSAO, tipo: "par", presente: false }));
  }

  async webSocketClose(ws, codigo, motivo) {
    this.saiu(ws);
    try { ws.close(codigo === 1005 || codigo === 1006 ? 1000 : codigo, motivo); } catch (_) { /* ja fechado */ }
  }

  async webSocketError(ws) {
    this.saiu(ws);
  }

  // Fecha quem abriu o WebSocket e nao mandou "entrar" a tempo.
  async alarm() {
    const agora = this.agora();
    let restam = false;
    for (const ws of this.state.getWebSockets()) {
      const a = this.anexo(ws);
      if (a.sala || a.fechando) continue;
      if (agora - (a.t || 0) >= PRAZO_ENTRAR_MS) this.recusar(ws);
      else restam = true;
    }
    if (restam && this.state.storage && this.state.storage.setAlarm) {
      await this.state.storage.setAlarm(agora + PRAZO_ENTRAR_MS);
    }
  }
}
