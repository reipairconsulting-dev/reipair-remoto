// Sinalizacao do ReiPair Remoto em Cloudflare Workers + Durable Object (E1: versao
// de TESTE, sem autenticacao; o E2 troca o codigo de sala pelo ticket assinado).
// Paridade com sinal/hub.go: so repassa oferta, resposta e candidato entre o
// "agente" e o "tecnico" da mesma sala. Nunca ve video nem entrada (P2P cifrado).
// Usa a API de hibernacao de WebSocket: sala ociosa nao gasta duracao.

const PAPEIS = ["agente", "tecnico"];
const REPASSAVEIS = new Set(["oferta", "resposta", "candidato"]);
const TAMANHO_MAX = 64 * 1024; // igual a protocolo.SinalTamanhoMax
const SALA_RE = /^[A-Za-z0-9-]{4,32}$/;

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname !== "/ws") {
      return env.ASSETS.fetch(request); // pagina do tecnico (index.html, app.js)
    }
    if (request.headers.get("Upgrade") !== "websocket") {
      return new Response("esperava WebSocket", { status: 426 });
    }
    const sala = url.searchParams.get("sala") || "";
    const papel = url.searchParams.get("papel") || "";
    // Teste fora da rede local: exige codigo longo e aleatorio (ex.: 24 letras).
    const minimo = Number(env.SALA_MIN || 16);
    if (!SALA_RE.test(sala) || sala.length < minimo || !PAPEIS.includes(papel)) {
      return new Response("sala ou papel invalido", { status: 400 });
    }
    const id = env.SALA.idFromName(sala);
    return env.SALA.get(id).fetch(request);
  },
};

export class Sala {
  constructor(state) {
    this.state = state;
  }

  outro(papel) {
    const alvo = papel === "agente" ? "tecnico" : "agente";
    return this.state.getWebSockets(alvo)[0] || null;
  }

  async fetch(request) {
    const url = new URL(request.url);
    const papel = url.searchParams.get("papel");
    // Reconexao: quem estava no lugar perde o lugar (igual ao hub em Go).
    for (const antigo of this.state.getWebSockets(papel)) {
      try { antigo.close(1000, "substituido"); } catch (_) { /* ja fechado */ }
    }
    const par = new WebSocketPair();
    const [cliente, servidor] = Object.values(par);
    this.state.acceptWebSocket(servidor, [papel]);
    const outro = this.outro(papel);
    servidor.send(JSON.stringify({ tipo: "par", presente: outro !== null }));
    if (outro) outro.send(JSON.stringify({ tipo: "par", presente: true }));
    return new Response(null, { status: 101, webSocket: cliente });
  }

  papelDe(ws) {
    return this.state.getTags(ws)[0];
  }

  async webSocketMessage(ws, mensagem) {
    if (typeof mensagem !== "string" || mensagem.length > TAMANHO_MAX) return;
    let obj;
    try { obj = JSON.parse(mensagem); } catch (_) { return; }
    if (!obj || !REPASSAVEIS.has(obj.tipo)) return; // descarta o que nao for oferta, resposta ou candidato
    const destino = this.outro(this.papelDe(ws));
    if (destino) destino.send(mensagem);
  }

  saiu(ws) {
    const papel = this.papelDe(ws);
    const outro = papel ? this.outro(papel) : null;
    if (outro) outro.send(JSON.stringify({ tipo: "par", presente: false }));
  }

  async webSocketClose(ws, codigo, motivo) {
    this.saiu(ws);
    try { ws.close(codigo, motivo); } catch (_) { /* ja fechado */ }
  }

  async webSocketError(ws) {
    this.saiu(ws);
  }
}
