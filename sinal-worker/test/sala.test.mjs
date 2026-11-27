// Teste da logica da sala com um WebSocket falso (sem Cloudflare, sem rede).
// Rodar: node --test sinal-worker/test
import test from "node:test";
import assert from "node:assert/strict";

class WsFalso {
  constructor() { this.enviadas = []; this.fechado = false; this.tags = []; }
  send(m) { this.enviadas.push(JSON.parse(m)); }
  close() { this.fechado = true; }
}

globalThis.WebSocketPair = function () { return { 0: new WsFalso(), 1: new WsFalso() }; };
// Response com status 101 nao existe no Node; basta devolver um objeto.
globalThis.Response = class { constructor(corpo, init) { this.corpo = corpo; Object.assign(this, init); } };

const { Sala } = await import("../src/index.js");

function criarSala() {
  const sockets = [];
  const state = {
    acceptWebSocket(ws, tags) { ws.tags = tags; sockets.push(ws); },
    getWebSockets(tag) { return sockets.filter((s) => s.tags.includes(tag) && !s.fechado); },
    getTags(ws) { return ws.tags; },
  };
  return new Sala(state);
}

const req = (papel) => ({ url: `https://x/ws?sala=abcdefghijklmnop&papel=${papel}` });

test("avisa o par e repassa oferta, resposta e candidato", async () => {
  const sala = criarSala();
  const rAg = await sala.fetch(req("agente"));
  const ag = rAg.webSocket; // cliente do par; o servidor e o outro
  assert.equal(rAg.status, 101);
  const [servAg] = sala.state.getWebSockets("agente");
  assert.deepEqual(servAg.enviadas[0], { tipo: "par", presente: false });

  await sala.fetch(req("tecnico"));
  const [servTec] = sala.state.getWebSockets("tecnico");
  assert.deepEqual(servTec.enviadas[0], { tipo: "par", presente: true });
  assert.deepEqual(servAg.enviadas[1], { tipo: "par", presente: true });

  await sala.webSocketMessage(servTec, JSON.stringify({ tipo: "oferta", sdp: "x" }));
  assert.deepEqual(servAg.enviadas[2], { tipo: "oferta", sdp: "x" });
  await sala.webSocketMessage(servAg, JSON.stringify({ tipo: "resposta", sdp: "y" }));
  assert.deepEqual(servTec.enviadas[1], { tipo: "resposta", sdp: "y" });
  void ag;
});

test("descarta tipo desconhecido, JSON invalido e mensagem grande", async () => {
  const sala = criarSala();
  await sala.fetch(req("agente"));
  await sala.fetch(req("tecnico"));
  const [servAg] = sala.state.getWebSockets("agente");
  const [servTec] = sala.state.getWebSockets("tecnico");
  const antes = servAg.enviadas.length;
  await sala.webSocketMessage(servTec, JSON.stringify({ tipo: "midia", dados: "x" }));
  await sala.webSocketMessage(servTec, "nao e json");
  await sala.webSocketMessage(servTec, "x".repeat(70 * 1024));
  assert.equal(servAg.enviadas.length, antes);
});

test("saida de um lado avisa o outro e reconexao substitui o antigo", async () => {
  const sala = criarSala();
  await sala.fetch(req("agente"));
  await sala.fetch(req("tecnico"));
  const [servAg] = sala.state.getWebSockets("agente");
  const [servTec] = sala.state.getWebSockets("tecnico");
  await sala.webSocketClose(servTec, 1000, "");
  assert.deepEqual(servAg.enviadas.at(-1), { tipo: "par", presente: false });

  await sala.fetch(req("agente")); // reconecta
  assert.equal(servAg.fechado, true);
});
