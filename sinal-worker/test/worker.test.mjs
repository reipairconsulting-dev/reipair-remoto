// Rota do Worker de borda (ticket sem estado, origem, sid, pagina de teste) e unidades puras.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { SID, IMP, SEGREDO, fazerTicket, sdpCom, AGORA_S } from "./apoio.mjs";

const { default: worker, cabecalhosSeguros, origemPermitida } = await import("../src/index.js");
const { impressaoDoSdp } = await import("../src/dominio/sdp.js");
const { LimiteTaxa } = await import("../src/dominio/limite.js");
const { ticketDoCabecalho } = await import("../src/dominio/subprotocolo.js");

const agoraReal = Math.floor(Date.now() / 1000); // o Worker de borda usa o relogio real
const tk = (o = {}) => fazerTicket({ iat: agoraReal, exp: agoraReal + 120, ...o }).ticket;

function envFalso(extra = {}) {
  const chamadas = [];
  return {
    chamadas,
    REMOTO_TICKET_SECRET: SEGREDO,
    ASSETS: { fetch: async () => new Response("<html>", { status: 200, headers: { "Content-Type": "text/html" } }) },
    SALA: { idFromName: (n) => { chamadas.push(["id", n]); return n; }, get: (id) => ({ fetch: async (r) => { chamadas.push(["fetch", id, r.headers.get("Sec-WebSocket-Protocol")]); return { status: 101 }; } }) },
    ...extra,
  };
}
const pedidoWS = (query, { origem, ticket, protocolo } = {}) => {
  const cab = { upgrade: "websocket" };
  if (origem) cab.origin = origem;
  if (protocolo !== undefined) cab["sec-websocket-protocol"] = protocolo;
  else if (ticket) cab["sec-websocket-protocol"] = `reipair.v1, ${ticket}`;
  return { url: `https://remoto.test/ws${query}`, headers: { get: (k) => cab[k.toLowerCase()] ?? null } };
};

test("A5: sem ticket valido no cabecalho o Worker recusa e NAO cria Durable Object; com ticket valido roteia pelo sid", async () => {
  const env = envFalso();
  const q = `?papel=tecnico&sid=${SID}`;
  const o = "https://reipairsys.reipair.com.br";
  const ruins = [
    undefined, "reipair.v1", tk({ papel: "tecnico" }), // ticket sem o subprotocolo
    `reipair.v1, ${tk({ segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" })}`,
    `reipair.v1, ${tk({ papel: "agente" })}`, // papel errado
    `reipair.v1, ${tk({ sid: "999e4567-e89b-42d3-a456-426614174000" })}`, // sessao errada
    `reipair.v1, ${tk({ iat: agoraReal - 300, exp: agoraReal - 180 })}`, // vencido
  ];
  for (const protocolo of ruins) {
    const r = await worker.fetch(pedidoWS(q, { origem: o, protocolo }), env);
    assert.equal(r.status, 403, String(protocolo));
  }
  assert.equal(env.chamadas.length, 0, "nenhum objeto foi criado nem consultado");
  const ticket = tk({ papel: "tecnico" });
  assert.equal((await worker.fetch(pedidoWS(q, { origem: o, ticket }), env)).status, 101);
  assert.deepEqual(env.chamadas, [["id", SID], ["fetch", SID, `reipair.v1, ${ticket}`]]);
});

test("a URL nunca e o lugar do ticket: ticket na query nao vale", async () => {
  const env = envFalso();
  const r = await worker.fetch(pedidoWS(`?papel=agente&sid=${SID}&ticket=${tk({ papel: "agente" })}`, {}), env);
  assert.equal(r.status, 403);
  assert.equal(env.chamadas.length, 0);
});

test("origem proibida: tecnico de origem estranha leva 403; agente sem Origin passa; so o ReiPairSyS vale em producao", async () => {
  const env = envFalso();
  const q = `?papel=tecnico&sid=${SID}`;
  const ticket = tk({ papel: "tecnico" });
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "https://evil.example", ticket }), env)).status, 403);
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "https://remoto.test", ticket }), env)).status, 403, "a propria pagina so em modo dev");
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "http://localhost:5173", ticket }), env)).status, 403, "localhost so em modo dev");
  assert.equal(env.chamadas.length, 0);
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "https://reipairsys.reipair.com.br", ticket }), env)).status, 101);
  assert.equal((await worker.fetch(pedidoWS(`?papel=agente&sid=${SID}`, { ticket: tk({ papel: "agente" }) }), env)).status, 101);
  env.ORIGENS_PERMITIDAS = "https://painel.test";
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "https://painel.test", ticket }), env)).status, 101);
  assert.equal((await worker.fetch(pedidoWS(q, { origem: "https://reipairsys.reipair.com.br.evil.example", ticket }), env)).status, 403);
});

test("modo dev libera localhost, 127.0.0.1 e a propria pagina; nada alem disso", () => {
  const dev = { MODO_DEV: "1" };
  for (const o of ["http://localhost:5173", "http://127.0.0.1:8787", "https://localhost", "https://remoto.test"]) {
    assert.equal(origemPermitida(o, dev, "https://remoto.test"), true, o);
  }
  for (const o of ["http://localhost.evil.example", "https://evil.example", "http://localhost:99999x"]) {
    assert.equal(origemPermitida(o, dev, "https://remoto.test"), false, o);
  }
  assert.equal(origemPermitida(null, {}, "x"), true);
});

test("pedido sem sid valido ou papel invalido leva 400 e nunca cria objeto", async () => {
  const env = envFalso();
  for (const q of ["?papel=tecnico", "?papel=tecnico&sid=hub", `?papel=admin&sid=${SID}`, "?papel=agente&sid=../x"]) {
    assert.equal((await worker.fetch(pedidoWS(q, { ticket: tk() }), env)).status, 400, q);
  }
  assert.equal(env.chamadas.length, 0);
  assert.equal((await worker.fetch({ url: `https://remoto.test/ws?papel=agente&sid=${SID}`, headers: { get: () => null } }, env)).status, 426);
});

test("A5: o binding de rate limit, se existir, e usado antes do objeto; sem o binding o Worker segue", async () => {
  const chaves = [];
  let libera = false;
  const env = envFalso({ LIMITE_ENTRADA: { limit: async ({ key }) => { chaves.push(key); return { success: libera }; } } });
  const q = `?papel=agente&sid=${SID}`;
  assert.equal((await worker.fetch(pedidoWS(q, { ticket: tk({ papel: "agente" }) }), env)).status, 403);
  assert.equal(env.chamadas.length, 0);
  libera = true;
  assert.equal((await worker.fetch(pedidoWS(q, { ticket: tk({ papel: "agente" }) }), env)).status, 101);
  assert.ok(chaves[0].startsWith("agente:"));
  env.LIMITE_ENTRADA = { limit: async () => { throw new Error("indisponivel"); } };
  assert.equal((await worker.fetch(pedidoWS(q, { ticket: tk({ papel: "agente" }) }), env)).status, 101);
});

test("A8: a pagina de teste so e servida em modo dev; em producao tudo fora de /ws e 404", async () => {
  const prod = envFalso();
  const r404 = await worker.fetch({ url: "https://remoto.test/", headers: { get: () => null } }, prod);
  assert.equal(r404.status, 404);
  assert.equal((await worker.fetch({ url: "https://remoto.test/app.js", headers: { get: () => null } }, prod)).status, 404);
  const dev = envFalso({ MODO_DEV: "1" });
  const r = await worker.fetch({ url: "https://remoto.test/", headers: { get: () => null } }, dev);
  const csp = r.headers.get("Content-Security-Policy");
  for (const quer of ["default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "wss://remoto.test", "object-src 'none'"]) {
    assert.ok(csp.includes(quer), quer);
  }
  assert.ok(!csp.includes("unsafe-inline") && !csp.includes("unsafe-eval"));
  assert.equal(r.headers.get("X-Frame-Options"), "DENY");
  assert.ok(cabecalhosSeguros("h")["Referrer-Policy"]);
});

test("A8: o wrangler.jsonc tem run_worker_first e nenhum segredo do banco", () => {
  const cfg = readFileSync(new URL("../wrangler.jsonc", import.meta.url), "utf8");
  const ativo = cfg.split("\n").filter((l) => !l.trim().startsWith("//")).join("\n");
  assert.match(ativo, /"run_worker_first":\s*true/);
  assert.match(ativo, /"new_sqlite_classes":\s*\["Sala"\]/);
  assert.doesNotMatch(ativo, /SUPABASE|SERVICE_KEY/i, "A4: o Worker nao tem URL nem chave do banco");
  const fontes = readdirSync(new URL("../src", import.meta.url), { recursive: true }).filter((f) => f.endsWith(".js"));
  for (const f of fontes) assert.doesNotMatch(readFileSync(new URL(`../src/${f}`, import.meta.url), "utf8"), /REMOTO_SUPABASE|SERVICE_KEY|service_role|rest\/v1/i, f);
});

test("ticketDoCabecalho: precisa do subprotocolo e de exatamente um ticket", () => {
  assert.equal(ticketDoCabecalho("reipair.v1, rr1.a.b"), "rr1.a.b");
  assert.equal(ticketDoCabecalho("rr1.a.b,reipair.v1"), "rr1.a.b");
  for (const ruim of [null, undefined, "", "rr1.a.b", "reipair.v1", "reipair.v1, rr1.a.b, rr1.c.d", "reipair.v2, rr1.a.b", "x".repeat(1300)]) {
    assert.equal(ticketDoCabecalho(ruim), null, String(ruim).slice(0, 30));
  }
});

test("A7: impressaoDoSdp aceita so o formato exato; qualquer linha a=fingerprint fora dele recusa o SDP", () => {
  assert.equal(impressaoDoSdp(`${sdpCom(IMP.tecnico)}a=fingerprint:SHA-256 ${IMP.tecnico.toLowerCase()}\r\n`), `sha-256 ${IMP.tecnico}`);
  const ruins = [
    "v=0\r\n", `v=0\r\na=fingerprint:sha-512 ${IMP.tecnico}\r\n`, `${sdpCom(IMP.tecnico)}${sdpCom(IMP.agente)}`,
    "a=fingerprint:sha-256 AA:BB\r\n", 42,
    `${sdpCom(IMP.tecnico)}a=fingerprint:sha-256 ${IMP.tecnico} \r\n`, // espaco no fim
    `${sdpCom(IMP.tecnico)}a=fingerprint:sha-256  ${IMP.tecnico}\r\n`, // espaco duplo
    `${sdpCom(IMP.tecnico)}a=fingerprint:sha-256\r\n`,
    `${sdpCom(IMP.tecnico)}a=fingerprint:\r\n`,
    `${sdpCom(IMP.tecnico)} a=fingerprint:sha-256 ${IMP.tecnico}\r\n`, // recuo
    `${sdpCom(IMP.tecnico)}a=fingerprint:sha-256 ${IMP.tecnico} extra\r\n`,
    `${sdpCom(IMP.tecnico)}a=fingerprint:sha-256 ${IMP.tecnico.replace("00", "ZZ")}\r\n`,
  ];
  for (const s of ruins) assert.equal(impressaoDoSdp(s), null, String(s).slice(-60));
});

test("SDP real do pion passa no parser estrito", () => {
  const real = JSON.parse(readFileSync(new URL("./sdp-real.json", import.meta.url), "utf8"));
  for (const k of ["oferta1", "oferta2", "resposta1", "resposta2", "ofertaOutroCertificado"]) assert.ok(impressaoDoSdp(real[k]), k);
  assert.equal(impressaoDoSdp(real.oferta1), impressaoDoSdp(real.oferta2));
  assert.notEqual(impressaoDoSdp(real.oferta1), impressaoDoSdp(real.ofertaOutroCertificado));
});

test("LimiteTaxa: janela fixa, limpeza, teto, e exportar/importar (A10)", () => {
  const l = new LimiteTaxa(3, 1000, 4);
  assert.deepEqual([1, 2, 3, 4].map(() => l.permitir("a", 0)), [true, true, true, false]);
  assert.equal(l.permitir("b", 0), true);
  assert.equal(l.permitir("a", 1000), true);
  for (const k of ["c", "d", "e", "f"]) l.permitir(k, 1500);
  assert.ok(l.mapa.size <= 5);
  const x = new LimiteTaxa(3, 1000);
  x.permitir("ip", 0); x.permitir("ip", 10); x.permitir("velho", -5000);
  const salvo = JSON.parse(JSON.stringify(x.exportar(20)));
  assert.deepEqual(Object.keys(salvo), ["ip"], "janela vencida some do export");
  const y = new LimiteTaxa(3, 1000);
  y.importar(salvo, 30);
  assert.equal(y.permitir("ip", 30), true); // 3a
  assert.equal(y.permitir("ip", 31), false); // 4a
  y.importar({ ip: "lixo", x: [1], z: [NaN, 1] }, 30);
  assert.equal(y.mapa.size, 0);
});

void AGORA_S;
