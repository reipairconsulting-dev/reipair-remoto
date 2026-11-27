// Teste da logica da sala com um WebSocket falso (sem Cloudflare, sem rede).
// Rodar: node --test sinal-worker/test
import test from "node:test";
import assert from "node:assert/strict";

class WsFalso {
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

const { Sala, cabecalhosSeguros, origemPermitida, default: worker } = await import("../src/index.js");

const SALA_A = "sala-teste-0123456789";
const SALA_B = "sala-outra-9876543210";

function criarSala(env = {}) {
  const sockets = [];
  let alarme = null;
  const state = {
    acceptWebSocket(ws) { sockets.push(ws); },
    getWebSockets() { return sockets.filter((s) => !s.fechado); },
    storage: { getAlarm: async () => alarme, setAlarm: async (t) => { alarme = t; } },
  };
  const sala = new Sala(state, env);
  sala.sockets = sockets;
  sala.alarme = () => alarme;
  return sala;
}

const req = (papel) => ({ url: `https://x/ws?papel=${papel}` });
const entrarMsg = (sala, extra = {}) => JSON.stringify({ v: 1, tipo: "entrar", sala, ...extra });

// Abre um socket do papel e (opcionalmente) entra na sala. Devolve o lado do servidor.
async function conectar(sala, papel, codigo = SALA_A) {
  const r = await sala.fetch(req(papel));
  assert.equal(r.status, 101);
  const ws = sala.sockets.at(-1);
  if (codigo) await sala.webSocketMessage(ws, entrarMsg(codigo));
  return ws;
}

test("entrar avisa o par e repassa oferta, resposta e candidato", async () => {
  const sala = criarSala();
  const ag = await conectar(sala, "agente");
  assert.deepEqual(ag.enviadas[0], { v: 1, tipo: "par", presente: false });
  const tec = await conectar(sala, "tecnico");
  assert.deepEqual(tec.enviadas[0], { v: 1, tipo: "par", presente: true });
  assert.deepEqual(ag.enviadas[1], { v: 1, tipo: "par", presente: true });

  await sala.webSocketMessage(tec, JSON.stringify({ v: 1, tipo: "oferta", sdp: "x" }));
  assert.deepEqual(ag.enviadas[2], { v: 1, tipo: "oferta", sdp: "x" });
  await sala.webSocketMessage(ag, JSON.stringify({ v: 1, tipo: "resposta", sdp: "y" }));
  assert.deepEqual(tec.enviadas[1], { v: 1, tipo: "resposta", sdp: "y" });
  await sala.webSocketMessage(ag, JSON.stringify({ v: 1, tipo: "candidato", candidato: { candidate: "c" } }));
  assert.equal(tec.enviadas[2].tipo, "candidato");
});

test("salas diferentes nao se enxergam", async () => {
  const sala = criarSala();
  const ag = await conectar(sala, "agente", SALA_A);
  const tecOutra = await conectar(sala, "tecnico", SALA_B);
  assert.deepEqual(tecOutra.enviadas[0], { v: 1, tipo: "par", presente: false });
  await sala.webSocketMessage(tecOutra, JSON.stringify({ v: 1, tipo: "oferta", sdp: "x" }));
  assert.equal(ag.enviadas.length, 1); // so o proprio "par"
});

test("descarta tipo desconhecido, versao errada, JSON invalido e mensagem grande", async () => {
  const sala = criarSala();
  const ag = await conectar(sala, "agente");
  const tec = await conectar(sala, "tecnico");
  const antes = ag.enviadas.length;
  await sala.webSocketMessage(tec, JSON.stringify({ v: 1, tipo: "midia", dados: "x" }));
  await sala.webSocketMessage(tec, JSON.stringify({ tipo: "oferta", sdp: "sem versao" }));
  await sala.webSocketMessage(tec, JSON.stringify({ v: 2, tipo: "oferta", sdp: "futura" }));
  await sala.webSocketMessage(tec, JSON.stringify({ v: 1, tipo: "par", presente: false })); // cliente nao fabrica "par"
  await sala.webSocketMessage(tec, entrarMsg(SALA_B)); // "entrar" de novo nao e repassavel
  await sala.webSocketMessage(tec, "nao e json");
  await sala.webSocketMessage(tec, "x".repeat(70 * 1024));
  assert.equal(ag.enviadas.length, antes);
  assert.equal(tec.fechado, false); // quem ja entrou nao e derrubado por lixo
});

test("recusa generica e identica para entrada invalida, sem revelar a sala", async () => {
  const sala = criarSala();
  await conectar(sala, "agente"); // a sala existe e esta ocupada
  const casos = [
    entrarMsg("abcdefgh"), // curto
    entrarMsg("sala/../x-0123456789"), // simbolo
    JSON.stringify({ tipo: "entrar", sala: SALA_B }), // sem versao
    JSON.stringify({ v: 1, tipo: "oferta", sdp: "x" }), // nao e "entrar"
    "nao e json",
    "x".repeat(70 * 1024),
    entrarMsg(SALA_A), // papel ocupado (agente), sala existente
  ];
  const respostas = [];
  for (const c of casos) {
    await sala.fetch(req("agente"));
    const ws = sala.sockets.at(-1);
    await sala.webSocketMessage(ws, c);
    assert.equal(ws.fechado, true, "deveria fechar");
    assert.equal(ws.codigoFechamento, 1008);
    assert.equal(ws.enviadas.length, 1);
    assert.deepEqual(ws.enviadas[0], { v: 1, tipo: "erro", motivo: "entrada recusada" });
    respostas.push(JSON.stringify(ws.enviadas[0]));
  }
  assert.equal(new Set(respostas).size, 1);
});

test("segundo ocupante do mesmo papel e recusado, nao substitui e nao avisa o par", async () => {
  const sala = criarSala();
  const ag = await conectar(sala, "agente");
  const tec = await conectar(sala, "tecnico");
  const intruso = await conectar(sala, "agente");
  assert.deepEqual(intruso.enviadas[0], { v: 1, tipo: "erro", motivo: "entrada recusada" });
  assert.equal(intruso.fechado, true);
  assert.equal(ag.fechado, false);
  // a saida do intruso (fechado por nos) nao gera "par: false" para o tecnico (R1)
  const antes = tec.enviadas.length;
  await sala.webSocketClose(intruso, 1008, "entrada recusada");
  assert.equal(tec.enviadas.length, antes);
  // o tecnico segue falando com o agente original
  await sala.webSocketMessage(tec, JSON.stringify({ v: 1, tipo: "oferta", sdp: "x" }));
  assert.equal(ag.enviadas.at(-1).tipo, "oferta");
});

test("disputa simultanea pelo mesmo papel: so um entra", async () => {
  const sala = criarSala();
  const ws = [];
  for (let i = 0; i < 25; i++) { await sala.fetch(req("agente")); ws.push(sala.sockets.at(-1)); }
  await Promise.all(ws.map((s) => sala.webSocketMessage(s, entrarMsg(SALA_A))));
  const aceitos = ws.filter((s) => s.enviadas[0] && s.enviadas[0].tipo === "par");
  const recusados = ws.filter((s) => s.enviadas[0] && s.enviadas[0].tipo === "erro");
  assert.equal(aceitos.length, 1);
  assert.equal(recusados.length, 24);
});

test("saida do ocupante avisa o par e libera o papel", async () => {
  const sala = criarSala();
  const ag = await conectar(sala, "agente");
  const tec = await conectar(sala, "tecnico");
  await sala.webSocketClose(tec, 1000, "");
  assert.deepEqual(ag.enviadas.at(-1), { v: 1, tipo: "par", presente: false });
  const tec2 = await conectar(sala, "tecnico"); // o papel liberado pode ser ocupado
  assert.deepEqual(tec2.enviadas[0], { v: 1, tipo: "par", presente: true });
});

test("R1: socket velho que saiu depois de ser substituido nao avisa o par", async () => {
  const sala = criarSala();
  await conectar(sala, "agente");
  const tec = await conectar(sala, "tecnico");
  // simula um socket antigo e um atual no mesmo papel (estado que a recusa evita,
  // mas que a regra de saida tambem precisa tolerar)
  const velho = sala.sockets[0];
  await sala.fetch(req("agente"));
  const novo = sala.sockets.at(-1);
  novo.serializeAttachment({ papel: "agente", sala: SALA_A });
  const antes = tec.enviadas.length;
  await sala.webSocketClose(velho, 1000, "");
  assert.equal(tec.enviadas.length, antes, "o velho nao era o ocupante: sem aviso");
  await sala.webSocketError(novo);
  assert.deepEqual(tec.enviadas.at(-1), { v: 1, tipo: "par", presente: false });
  await sala.webSocketError(novo); // erro repetido nao avisa duas vezes
  assert.equal(tec.enviadas.filter((m) => m.presente === false).length, 1);
});

test("quem abre o WebSocket e nao manda entrar e fechado pelo alarme", async () => {
  const sala = criarSala();
  await sala.fetch(req("agente"));
  const mudo = sala.sockets.at(-1);
  assert.ok(sala.alarme(), "deveria agendar o alarme");
  const t0 = mudo.deserializeAttachment().t;
  sala.agora = () => t0 + 5_000;
  await sala.alarm();
  assert.equal(mudo.fechado, false); // ainda no prazo
  assert.ok(sala.alarme());
  sala.agora = () => t0 + 11_000;
  await sala.alarm();
  assert.equal(mudo.fechado, true);
  assert.deepEqual(mudo.enviadas[0], { v: 1, tipo: "erro", motivo: "entrada recusada" });
});

test("SALA_MIN do ambiente vale (padrao 16)", async () => {
  const sala = criarSala({ SALA_MIN: "20" });
  const ws = await conectar(sala, "agente", "abcdefghijklmnopqr"); // 18 < 20
  assert.equal(ws.fechado, true);
  const sala2 = criarSala();
  const ok = await conectar(sala2, "agente", "abcdefghijklmnop"); // 16
  assert.equal(ok.fechado, false);
});

test("origem permitida (S8)", () => {
  assert.equal(origemPermitida(null, "https://a.dev", ""), true); // nao e navegador
  assert.equal(origemPermitida("https://a.dev", "https://a.dev", ""), true);
  assert.equal(origemPermitida("https://evil.example", "https://a.dev", ""), false);
  assert.equal(origemPermitida("https://b.dev", "https://a.dev", "https://b.dev, https://c.dev"), true);
  assert.equal(origemPermitida("https://b.dev.evil.example", "https://a.dev", "https://b.dev"), false);
});

function envFalso() {
  const chamadas = [];
  return {
    chamadas,
    ASSETS: { fetch: async () => new Response("<html>", { status: 200, headers: { "Content-Type": "text/html" } }) },
    SALA: { idFromName: (n) => n, get: (id) => ({ fetch: async (r) => { chamadas.push(id); return { status: 101 }; } }) },
  };
}
const pedidoWS = (query, origem) => ({
  url: `https://remoto.test/ws${query}`,
  headers: { get: (k) => ({ Upgrade: "websocket", Origin: origem }[k] ?? null) },
});

test("fetch: tecnico de origem estranha leva 403; mesma origem e agente sem Origin passam", async () => {
  const env = envFalso();
  assert.equal((await worker.fetch(pedidoWS("?papel=tecnico", "https://evil.example"), env)).status, 403);
  assert.equal(env.chamadas.length, 0);
  assert.equal((await worker.fetch(pedidoWS("?papel=tecnico", "https://remoto.test"), env)).status, 101);
  assert.equal((await worker.fetch(pedidoWS("?papel=agente", undefined), env)).status, 101);
  env.ORIGENS_PERMITIDAS = "https://painel.test";
  assert.equal((await worker.fetch(pedidoWS("?papel=tecnico", "https://painel.test"), env)).status, 101);
  assert.equal((await worker.fetch(pedidoWS("?papel=admin", undefined), env)).status, 400);
  // o codigo na URL nao e usado: a conexao vai para o hub unico de qualquer jeito
  assert.deepEqual([...new Set(env.chamadas)], ["hub"]);
});

test("pagina do tecnico sai com CSP e frame-ancestors", async () => {
  const env = envFalso();
  const r = await worker.fetch({ url: "https://remoto.test/", headers: { get: () => null } }, env);
  const csp = r.headers.get("Content-Security-Policy");
  for (const quer of ["default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "wss://remoto.test", "object-src 'none'"]) {
    assert.ok(csp.includes(quer), quer);
  }
  assert.ok(!csp.includes("unsafe-inline") && !csp.includes("unsafe-eval"));
  assert.equal(r.headers.get("X-Frame-Options"), "DENY");
  assert.equal(r.headers.get("X-Content-Type-Options"), "nosniff");
  assert.equal(r.headers.get("Content-Type"), "text/html");
  assert.ok(cabecalhosSeguros("h")["Referrer-Policy"]);
});
