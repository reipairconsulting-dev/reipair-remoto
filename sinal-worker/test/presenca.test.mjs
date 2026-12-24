// R2 (2.3.65.25): presenca por computador. Credencial rc1 assinada pelo servidor, prova de posse Ed25519 v2, rotas internas com HMAC.
// A assinatura e feita aqui com node:crypto, de forma independente do verificador (Web Crypto), para provar que o formato bate.
import test from "node:test";
import assert from "node:assert/strict";
import { createPrivateKey, createPublicKey, sign, createHmac, randomUUID } from "node:crypto";
import { WsFalso } from "./apoio.mjs";

const { default: worker, Presenca } = await import("../src/index.js");
const { verificarCredencial, chavesDoServidor, mensagemProva, credencialDoCabecalho, assinarInterno } = await import("../src/dominio/servidor.js");

const PKCS8 = Buffer.from("302e020100300506032b657004220420", "hex");
const chavePriv = (seed) => createPrivateKey({ key: Buffer.concat([PKCS8, seed]), format: "der", type: "pkcs8" });
const pubB64 = (priv) => createPublicKey(priv).export({ format: "der", type: "spki" }).subarray(12).toString("base64url");
const b64u = (b) => Buffer.from(b).toString("base64url");

const SEED_SERVIDOR = Buffer.from("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8", "base64url"); // so teste (a mesma do vetor do Go)
const SERVIDOR = chavePriv(SEED_SERVIDOR);
const SEED_PC = Buffer.alloc(32, 7);
const PC = chavePriv(SEED_PC);
const CID = "11111111-2222-4333-8444-555555555555";
const HOST = "remoto.test";
const AGORA = Math.floor(Date.now() / 1000);
const PUBS = `s1:${pubB64(SERVIDOR)}`;
const SEGREDO_INTERNO = "segredo-interno-falso-de-teste-com-mais-de-32-chars";

function credencial({ kid = "s1", cid = CID, pub = pubB64(PC), iat = AGORA, exp = AGORA + 7 * 86400, chave = SERVIDOR, v = 1 } = {}) {
  const p = b64u(Buffer.from(JSON.stringify({ v, kid, cid, pub, iat, exp })));
  const s = b64u(sign(null, Buffer.from(`reipair-remoto/v1/credencial\n${kid}\n${p}`), chave));
  return `rc1.${p}.${s}`;
}

test("vetor fixo da credencial: o mesmo texto e conferido pelo lado da Edge (TS) no ReiPairSyS", async () => {
  const c = credencial({ iat: 1800000000, exp: 1800000000 + 7 * 86400, pub: "A".repeat(43) });
  assert.equal(c, VETOR_CREDENCIAL);
  const v = await verificarCredencial(c, chavesDoServidor(PUBS), 1800000100);
  assert.equal(v.ok, true);
  assert.equal(v.payload.cid, CID);
});
const VETOR_CREDENCIAL = "rc1.eyJ2IjoxLCJraWQiOiJzMSIsImNpZCI6IjExMTExMTExLTIyMjItNDMzMy04NDQ0LTU1NTU1NTU1NTU1NSIsInB1YiI6IkFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUEiLCJpYXQiOjE4MDAwMDAwMDAsImV4cCI6MTgwMDYwNDgwMH0.MCU7_vVTChJe32En7kZHFaXfglllLbYOGNQOjFBLhIHOAlUxtUSVG6tDhhXfOaHiDaryS-8CYCyQKzS1clh4Dw";

test("credencial: valida passa; adulterada, vencida, outra chave, kid desconhecido e campos ruins recusam", async () => {
  const chaves = chavesDoServidor(PUBS);
  assert.equal((await verificarCredencial(credencial(), chaves, AGORA)).ok, true);
  const c = credencial();
  const ruim = c.slice(0, -3) + (c.endsWith("AAA") ? "BBB" : "AAA");
  assert.equal((await verificarCredencial(ruim, chaves, AGORA)).ok, false);
  assert.equal((await verificarCredencial(credencial({ exp: AGORA - 1, iat: AGORA - 100 }), chaves, AGORA)).erro, "vencida");
  assert.equal((await verificarCredencial(credencial({ chave: chavePriv(Buffer.alloc(32, 9)) }), chaves, AGORA)).erro, "assinatura");
  assert.equal((await verificarCredencial(credencial({ kid: "s9" }), chaves, AGORA)).erro, "kid");
  assert.equal((await verificarCredencial(credencial({ cid: "nao-e-uuid" }), chaves, AGORA)).erro, "campos");
  assert.equal((await verificarCredencial(credencial({ iat: AGORA + 3600, exp: AGORA + 7200 }), chaves, AGORA)).erro, "emitida_no_futuro");
  assert.equal((await verificarCredencial("rc1.x", chaves, AGORA)).ok, false);
  assert.equal(credencialDoCabecalho("reipair.pres.v1, " + c), c);
  assert.equal(credencialDoCabecalho(c), null);
});

function envBorda() {
  const chamadas = [];
  return {
    chamadas, REMOTO_SERVIDOR_PUB: PUBS, REMOTO_INTERNO_SECRET: SEGREDO_INTERNO,
    PRES: { idFromName: (n) => n, get: (id) => ({ fetch: async (r) => { chamadas.push([id, r.url ?? null]); return { status: 101 }; } }) },
  };
}
const pedidoWS = (protocolo) => ({
  url: `https://${HOST}/presenca`, method: "GET",
  headers: { get: (k) => ({ upgrade: "websocket", "sec-websocket-protocol": protocolo }[k.toLowerCase()] ?? null) },
});

test("borda: credencial invalida recebe 403 e NAO cria objeto; valida roteia para pres:<uuid> (nunca o ID de 9 digitos)", async () => {
  const env = envBorda();
  for (const p of [undefined, "reipair.pres.v1", credencial(), `reipair.pres.v1, ${credencial({ exp: AGORA - 1, iat: AGORA - 9 })}`,
    `reipair.pres.v1, ${credencial({ chave: chavePriv(Buffer.alloc(32, 9)) })}`]) {
    assert.equal((await worker.fetch(pedidoWS(p), env)).status, 403, String(p));
  }
  assert.equal(env.chamadas.length, 0);
  const r = await worker.fetch(pedidoWS(`reipair.pres.v1, ${credencial()}`), env);
  assert.equal(r.status, 101);
  assert.deepEqual(env.chamadas.map((c) => c[0]), [`pres:${CID}`]);
});

function criarPresenca(env = {}) {
  const sockets = [];
  const estado = { acceptWebSocket: (ws) => sockets.push(ws), getWebSockets: () => sockets.filter((s) => !s.fechado), storage: {} };
  const p = new Presenca(estado, { REMOTO_SERVIDOR_PUB: PUBS, ...env });
  return { p, sockets };
}
const reqUpgrade = (cred) => ({
  url: `https://${HOST}/presenca`,
  headers: { get: (k) => ({ upgrade: "websocket", "sec-websocket-protocol": `reipair.pres.v1, ${cred}` }[k.toLowerCase()] ?? null) },
});

async function conectar(p, sockets, { chave = PC, carimbo = AGORA, host = HOST } = {}) {
  const resp = await p.fetch(reqUpgrade(credencial()));
  assert.equal(resp.status, 101);
  const ws = sockets[sockets.length - 1];
  await p.webSocketMessage(ws, JSON.stringify({ v: 1, tipo: "presenca", dispositivo: CID }));
  const desafio = ws.enviadas.find((m) => m.tipo === "desafio");
  assert.ok(desafio, "o objeto manda o desafio");
  const msg = mensagemProva("presenca", CID, host, carimbo, desafio.nonce);
  const assinatura = b64u(sign(null, Buffer.from(msg), chave));
  await p.webSocketMessage(ws, JSON.stringify({ v: 1, tipo: "presenca", dispositivo: CID, host, carimbo, assinatura }));
  return ws;
}

test("objeto: handshake assinado conclui a presenca; estado so no anexo (sem escrita em storage)", async () => {
  const { p, sockets } = criarPresenca();
  const ws = await conectar(p, sockets);
  assert.ok(ws.enviadas.some((m) => m.tipo === "presenca_ok"));
  assert.equal(ws.anexo.estado, "presente");
  assert.equal(ws.anexo.nonce, null);
});

test("objeto: assinatura de outra chave, host trocado e carimbo velho fecham sem presenca", async () => {
  for (const o of [{ chave: chavePriv(Buffer.alloc(32, 3)) }, { host: "outro.test" }, { carimbo: AGORA - 600 }]) {
    const { p, sockets } = criarPresenca();
    const ws = await conectar(p, sockets, o);
    assert.equal(ws.fechado, true, JSON.stringify(Object.keys(o)));
    assert.ok(!ws.enviadas.some((m) => m.tipo === "presenca_ok"));
  }
});

test("objeto: dispositivo diferente da credencial fecha; segunda conexao derruba a primeira (uma presenca por computador)", async () => {
  const { p, sockets } = criarPresenca();
  await p.fetch(reqUpgrade(credencial()));
  await p.webSocketMessage(sockets[0], JSON.stringify({ v: 1, tipo: "presenca", dispositivo: randomUUID() }));
  assert.equal(sockets[0].fechado, true);
  const a = await conectar(p, sockets);
  const b = await conectar(p, sockets);
  assert.equal(a.fechado, true);
  assert.equal(b.fechado, false);
  assert.equal(b.anexo.estado, "presente");
});

test("objeto: nao usa timer nem alarme (hiberna) e o ID nao e nome de objeto", async () => {
  const { readFileSync } = await import("node:fs");
  const fonte = readFileSync(new URL("../src/index.js", import.meta.url), "utf8");
  const corpo = fonte.slice(fonte.indexOf("export class Presenca"), fonte.indexOf("export class Sala"));
  assert.doesNotMatch(corpo, /setTimeout|setInterval|setAlarm|alarm\(/);
  assert.doesNotMatch(corpo, /storage\.put|storage\.get/);
  assert.doesNotMatch(fonte, /idFromName\(\s*(?:id_publico|idPublico)/);
});

async function internoReq(caminho, corpoObj, { segredo = SEGREDO_INTERNO, carimbo = AGORA } = {}) {
  const corpo = JSON.stringify(corpoObj);
  const sig = await assinarInterno(segredo, carimbo, "POST", caminho, corpo);
  const cab = { "x-remoto-carimbo": String(carimbo), "x-remoto-assinatura": sig };
  return { url: `https://${HOST}${caminho}`, method: "POST", text: async () => corpo, headers: new Headers(cab) };
}

test("interno: sem HMAC valido (segredo errado, carimbo velho, sem cabecalho) recebe 403; com HMAC chega ao objeto", async () => {
  const env = envBorda();
  const corpo = { computador: CID, pedido: { x: 1 } };
  assert.equal((await worker.fetch(await internoReq("/interno/pedido", corpo, { segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" }), env)).status, 403);
  assert.equal((await worker.fetch(await internoReq("/interno/pedido", corpo, { carimbo: AGORA - 600 }), env)).status, 403);
  const semCab = await internoReq("/interno/pedido", corpo);
  semCab.headers = new Headers();
  assert.equal((await worker.fetch(semCab, env)).status, 403);
  assert.equal(env.chamadas.length, 0);
  // o HMAC cobre o caminho: uma assinatura de /interno/estado nao vale em /interno/pedido
  const trocada = await internoReq("/interno/estado", corpo);
  trocada.url = `https://${HOST}/interno/pedido`;
  assert.equal((await worker.fetch(trocada, env)).status, 403);
  await worker.fetch(await internoReq("/interno/pedido", corpo), env);
  assert.deepEqual(env.chamadas.map((c) => c[0]), [`pres:${CID}`]);
});

test("interno: pedido e entregue a quem esta presente; sem socket presente nao e entregue; estado diz online", async () => {
  const { p, sockets } = criarPresenca();
  const req = (caminho, obj) => ({ url: `https://presenca.interno${caminho}`, method: "POST", headers: new Headers(), text: async () => JSON.stringify(obj) });
  const ler = async (r) => JSON.parse(r.corpo);
  assert.deepEqual(await ler(await p.fetch(req("/interno/pedido", { computador: CID, pedido: { a: 1 } }))), { entregue: false });
  assert.deepEqual(await ler(await p.fetch(req("/interno/estado", { computador: CID }))), { online: false });
  const ws = await conectar(p, sockets);
  assert.deepEqual(await ler(await p.fetch(req("/interno/estado", { computador: CID }))), { online: true });
  assert.deepEqual(await ler(await p.fetch(req("/interno/pedido", { computador: CID, pedido: { a: 1 } }))), { entregue: true });
  const m = ws.enviadas.find((x) => x.tipo === "pedido_conexao");
  assert.deepEqual(m, { v: 1, tipo: "pedido_conexao", pedido: { a: 1 } });
});

test("hmac interno: formato igual ao da Edge (carimbo, metodo, caminho e corpo separados por quebra de linha)", async () => {
  const esperado = createHmac("sha256", SEGREDO_INTERNO).update(`1800000000\nPOST\n/interno/pedido\n{"a":1}`).digest("hex");
  assert.equal(await assinarInterno(SEGREDO_INTERNO, 1800000000, "POST", "/interno/pedido", `{"a":1}`), esperado);
});

test("interno/estados (R3b): lote devolve online por uuid, aceita no maximo 30, recusa uuid invalido e HMAC errado", async () => {
  const A = "aaaaaaaa-2222-4333-8444-555555555555";
  const B = "bbbbbbbb-2222-4333-8444-555555555555";
  const chamadas = [];
  const env = envBorda();
  env.PRES = { idFromName: (n) => n, get: (id) => ({ fetch: async (r) => { chamadas.push([id, r.url]); return { json: async () => ({ online: id === `pres:${A}` }) }; } }) };
  const r = await worker.fetch(await internoReq("/interno/estados", { computadores: [A, B, A.toUpperCase()] }), env);
  assert.equal(r.status, 200);
  assert.deepEqual(JSON.parse(r.corpo), { estados: { [A]: true, [B]: false } });
  assert.equal(chamadas.length, 2); // uuid repetido conta uma vez
  assert.ok(chamadas.every((c) => c[1].endsWith("/interno/estado")));
  const muitos = Array.from({ length: 31 }, () => randomUUID());
  assert.equal((await worker.fetch(await internoReq("/interno/estados", { computadores: muitos }), env)).status, 400);
  assert.equal((await worker.fetch(await internoReq("/interno/estados", { computadores: ["482915303"] }), env)).status, 400);
  assert.equal((await worker.fetch(await internoReq("/interno/estados", { computadores: [] }), env)).status, 400);
  assert.equal((await worker.fetch(await internoReq("/interno/estados", { computadores: [A] }, { segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" }), env)).status, 403);
});

// ---- Estado ao vivo (24/12/2026): a tela do tecnico escuta o objeto de presenca com um passe cifrado, sem perguntar de tempos em tempos ----
const { abrirPasse, passeDoCabecalho } = await import("../src/dominio/passe-estado.js");
const { createCipheriv, hkdfSync, randomBytes } = await import("node:crypto");
const SEGREDO_TICKET = "segredo-falso-de-teste-com-mais-de-32-caracteres";
const APP = "https://reipairsys.reipair.com.br";

// Cifrado aqui com node:crypto, de forma independente do verificador (Web Crypto).
function passe({ cid = CID, exp = AGORA + 120, segredo = SEGREDO_TICKET, iv = randomBytes(12), v = 1 } = {}) {
  const chave = Buffer.from(hkdfSync("sha256", segredo, Buffer.alloc(0), "reipair-remoto/estado/v1", 32));
  const c = createCipheriv("aes-256-gcm", chave, iv);
  const corpo = Buffer.concat([c.update(JSON.stringify({ v, c: cid, e: exp })), c.final()]);
  return `re1.${b64u(Buffer.concat([iv, corpo, c.getAuthTag()]))}`;
}
const VETOR_PASSE = "re1.BwcHBwcHBwcHBwcHAt4Q0UL27KcfzZo5hH2ItCZKLFW24Q765ujQhtbjVbKAHIRDXMQ00x19MgFMJ1aJaURyJYdKU5X4Xyhq6xrQXMlXBD8wRpFVgeyeVmKYeXt2";
const reqAoVivo = (p, { origem = APP, upgrade = "websocket" } = {}) => ({
  url: `https://${HOST}/estado-ao-vivo`, method: "GET",
  headers: { get: (k) => ({ upgrade, origin: origem, "sec-websocket-protocol": p === undefined ? null : `reipair.estado.v1, ${p}` }[k.toLowerCase()] ?? null) },
});
const estadosDe = (ws) => ws.enviadas.filter((m) => m.tipo === "estado").map((m) => m.online);

test("passe: vetor fixo igual ao da Edge; o uuid nao aparece; adulterado, vencido, longo demais e outro segredo recusam", async () => {
  const fixo = passe({ iv: Buffer.alloc(12, 7), exp: 1800000120 });
  assert.equal(fixo, VETOR_PASSE);
  assert.deepEqual(await abrirPasse(fixo, SEGREDO_TICKET, 1800000000), { ok: true, cid: CID });
  assert.ok(!Buffer.from(fixo.slice(4), "base64url").toString("latin1").includes(CID));
  assert.equal((await abrirPasse(fixo, SEGREDO_TICKET, 1800000120)).erro, "vencido");
  assert.equal((await abrirPasse(passe({ exp: AGORA + 86400 }), SEGREDO_TICKET, AGORA)).erro, "campos");
  assert.equal((await abrirPasse(passe({ segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" }), SEGREDO_TICKET, AGORA)).erro, "cifra");
  assert.equal((await abrirPasse(fixo.slice(0, 20) + (fixo[20] === "A" ? "B" : "A") + fixo.slice(21), SEGREDO_TICKET, 1800000000)).erro, "cifra");
  assert.equal((await abrirPasse(passe({ cid: "482915303" }), SEGREDO_TICKET, AGORA)).erro, "campos");
  assert.equal((await abrirPasse(passe(), "curto", AGORA)).ok, false);
  for (const ruim of [null, "", "re1.", "rr1.a.b", "re1.@@@"]) assert.equal((await abrirPasse(ruim, SEGREDO_TICKET, AGORA)).ok, false);
  assert.equal(passeDoCabecalho(fixo), null);
  assert.equal(passeDoCabecalho(`reipair.estado.v1, ${fixo}, ${fixo}`), null);
});

test("ao vivo na borda: sem passe valido ou de outra origem recebe 403 e NAO cria objeto; valido chega so no computador do passe", async () => {
  const env = { ...envBorda(), REMOTO_TICKET_SECRET: SEGREDO_TICKET };
  for (const [p, o] of [[undefined], [passe({ exp: AGORA - 1 })], [passe({ segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" })], [passe(), { origem: "https://invasor.exemplo" }]])
    assert.equal((await worker.fetch(reqAoVivo(p, o), env)).status, 403);
  assert.equal((await worker.fetch(reqAoVivo(passe(), { upgrade: null }), env)).status, 426);
  assert.equal(env.chamadas.length, 0);
  assert.equal((await worker.fetch(reqAoVivo(passe()), env)).status, 101);
  assert.deepEqual(env.chamadas.map((c) => c[0]), [`pres:${CID}`]);
});

test("ao vivo: a tela recebe o estado ao entrar e so quando muda; troca de conexao do programa nao pisca", async () => {
  const { p, sockets } = criarPresenca({ REMOTO_TICKET_SECRET: SEGREDO_TICKET });
  const r = await p.fetch(reqAoVivo(passe()));
  assert.equal(r.status, 101);
  assert.equal(r.headers.get("Sec-WebSocket-Protocol"), "reipair.estado.v1");
  const tela = sockets[0];
  assert.deepEqual(estadosDe(tela), [false]);
  const antiga = await conectar(p, sockets);
  assert.deepEqual(estadosDe(tela), [false, true]);
  const nova = await conectar(p, sockets); // o programa reconectou: a antiga cai, a nova assume
  await p.webSocketClose(antiga, 1000, "substituida");
  assert.deepEqual(estadosDe(tela), [false, true]);
  await p.webSocketClose(nova, 1006, "");
  assert.deepEqual(estadosDe(tela), [false, true, false]);
  const outra = await conectar(p, sockets);
  await p.webSocketError(outra);
  assert.deepEqual(estadosDe(tela), [false, true, false, true, false]);
});

test("ao vivo: a tela so escuta (nao vira presenca, nao recebe pedido de conexao) e some ao fechar", async () => {
  const { p, sockets } = criarPresenca({ REMOTO_TICKET_SECRET: SEGREDO_TICKET });
  await p.fetch(reqAoVivo(passe()));
  const tela = sockets[0];
  await p.webSocketMessage(tela, JSON.stringify({ v: 1, tipo: "presenca", dispositivo: CID }));
  await p.webSocketMessage(tela, "ping");
  assert.equal(tela.anexo.estado, "observador");
  assert.equal(p.presentes().length, 0);
  const pc = await conectar(p, sockets);
  await p.fetch({ url: "https://presenca.interno/interno/pedido", method: "POST", headers: new Headers(), text: async () => JSON.stringify({ computador: CID, pedido: { a: 1 } }) });
  assert.ok(!tela.enviadas.some((m) => m.tipo === "pedido_conexao"));
  await p.webSocketClose(tela, 1001, "");
  await p.webSocketClose(pc, 1006, "");
  assert.deepEqual(estadosDe(tela), [false, true]);
});

test("ao vivo: limite de 20 telas por computador, prazo de 2 h e passe conferido de novo no objeto", async () => {
  const { p, sockets } = criarPresenca({ REMOTO_TICKET_SECRET: SEGREDO_TICKET });
  assert.equal((await p.fetch(reqAoVivo(passe({ exp: AGORA - 1 })))).status, 403);
  for (let i = 0; i < 20; i++) assert.equal((await p.fetch(reqAoVivo(passe()))).status, 101);
  assert.equal((await p.fetch(reqAoVivo(passe()))).status, 403);
  assert.equal(sockets.length, 20);
  const depois = Date.now() + 2 * 3600_000 + 1000;
  p.agora = () => depois;
  await conectar(p, sockets);
  assert.ok(sockets.slice(0, 20).every((s) => s.fechado && estadosDe(s).length === 1));
});
