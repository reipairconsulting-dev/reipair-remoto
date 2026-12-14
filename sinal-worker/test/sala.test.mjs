// Teste do Durable Object da sessao com ticket rr1 no Sec-WebSocket-Protocol (WebSocket falso, sem rede, sem banco).
// Rodar: node --test sinal-worker/test
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  SEGREDO, SID, DID, AGORA_S, IMP, fazerTicket, sdpCom, criarSalaFalsa, reiniciarSala, tentar, entrar, reqWs,
} from "./apoio.mjs";

const { Sala } = await import("../src/index.js");
const REAL = JSON.parse(readFileSync(new URL("./sdp-real.json", import.meta.url), "utf8"));

const tk = (o = {}) => fazerTicket(o).ticket;
const COMPROMISSO = "5584e1992937e0ba46764819f1181df7ac209a6173c34f9b3169ddb5787b18d4";
const ofertaMsg = (hex) => JSON.stringify({ v: 1, tipo: "oferta", sdp: sdpCom(hex) });
const respostaMsg = (hex, compromisso = COMPROMISSO) => JSON.stringify({ v: 1, tipo: "resposta", sdp: sdpCom(hex), compromisso });
const par = (presente) => ({ v: 1, tipo: "par", presente });

test("ticket valido: tecnico e agente entram, se avisam e repassam oferta, resposta (com compromisso) e candidato", async () => {
  const sala = criarSalaFalsa(Sala);
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  assert.deepEqual(ag.enviadas[0], par(false));
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  assert.deepEqual(tec.enviadas[0], par(true));
  assert.deepEqual(ag.enviadas[1], par(true));
  await sala.webSocketMessage(tec, ofertaMsg(IMP.tecnico));
  assert.equal(ag.enviadas[2].tipo, "oferta");
  await sala.webSocketMessage(ag, respostaMsg(IMP.agente));
  assert.equal(tec.enviadas[1].tipo, "resposta");
  assert.equal(tec.enviadas[1].compromisso, COMPROMISSO);
  await sala.webSocketMessage(ag, JSON.stringify({ v: 1, tipo: "candidato", candidato: { candidate: "c" } }));
  assert.equal(tec.enviadas[2].tipo, "candidato");
});

test("sem ticket, com ticket so na URL ou em outro cabecalho: recusa neutra 403, sem socket", async () => {
  const sala = criarSalaFalsa(Sala);
  const bom = tk();
  for (const protocolo of [undefined, "", "reipair.v1", bom, `${bom}, reipair.v1x`, `reipair.v1, ${bom}, ${bom}`, "reipair.v1, lixo"]) {
    const r = await sala.fetch(reqWs("tecnico", protocolo === undefined ? {} : { protocolo, ip: `198.51.100.${Math.floor(Math.random() * 200)}` }));
    assert.equal(r.status, 403, String(protocolo));
    assert.equal(sala.sockets.length, 0);
  }
});

test("assinatura errada ou adulterada, formato ruim, vencido, futuro, validade longa, aud e versao: 403 neutro", async () => {
  const sala = criarSalaFalsa(Sala);
  const adulterado = (() => { const t = tk(); const i = t.lastIndexOf(".") + 10; return t.slice(0, i) + (t[i] === "A" ? "B" : "A") + t.slice(i + 1); })();
  const casos = [
    fazerTicket({ segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" }).ticket,
    adulterado, "rr1.abc", "x".repeat(2000),
    tk({ iat: AGORA_S - 200, exp: AGORA_S - 80 }),
    tk({ iat: AGORA_S + 100, exp: AGORA_S + 220 }),
    tk({ iat: AGORA_S, exp: AGORA_S + 300 }),
    tk({ extra: { aud: "outro-servico" } }),
    tk({ extra: { v: 2 } }),
  ];
  let n = 0;
  for (const c of casos) {
    const { r } = await tentar(sala, "tecnico", c, { ip: `198.51.100.${++n}` });
    assert.equal(r.status, 403);
  }
  assert.equal(sala.sockets.length, 0);
  assert.ok(!sala.estado.guardado.has("jtis") || Object.keys(sala.estado.guardado.get("jtis")).length === 0, "ticket invalido nao gasta jti");
});

test("tolerancia de relogio: emitido 20 s no futuro e aceito; ticket com 119 s de idade ainda vale", async () => {
  const sala = criarSalaFalsa(Sala);
  assert.equal((await entrar(sala, "tecnico", tk({ iat: AGORA_S + 20, exp: AGORA_S + 140 }))).fechado, false);
  assert.equal((await entrar(sala, "agente", tk({ papel: "agente", iat: AGORA_S - 119, exp: AGORA_S + 1 }))).fechado, false);
});

test("papel errado e sessao errada (sid do ticket diferente do da URL) sao recusados", async () => {
  const sala = criarSalaFalsa(Sala);
  assert.equal((await tentar(sala, "tecnico", tk({ papel: "agente" }))).r.status, 403);
  assert.equal((await tentar(sala, "agente", tk({ papel: "tecnico" }))).r.status, 403);
  assert.equal((await tentar(sala, "tecnico", tk({ sid: "999e4567-e89b-42d3-a456-426614174000" }))).r.status, 403);
});

test("A4: jti reutilizado e recusado pelo proprio objeto (uso unico), mesmo depois de o ocupante sair", async () => {
  const sala = criarSalaFalsa(Sala);
  const ticket = tk({ papel: "tecnico" });
  const primeiro = await entrar(sala, "tecnico", ticket);
  assert.equal((await tentar(sala, "tecnico", ticket)).r.status, 403, "papel ocupado e jti usado");
  await sala.webSocketClose(primeiro, 1000, "");
  assert.equal((await tentar(sala, "tecnico", ticket)).r.status, 403, "o jti continua gasto com o papel livre");
  assert.equal((await entrar(sala, "tecnico", tk({ papel: "tecnico" }))).fechado, false, "ticket novo entra");
});

test("A4/A10: o uso unico, o limite e o meta sobrevivem a hibernacao (objeto recriado sobre o mesmo storage)", async () => {
  const sala = criarSalaFalsa(Sala);
  const ticket = tk({ papel: "tecnico", did: DID });
  const tec = await entrar(sala, "tecnico", ticket);
  await sala.webSocketClose(tec, 1000, "");
  const nova = reiniciarSala(Sala, sala);
  assert.equal((await tentar(nova, "tecnico", ticket)).r.status, 403, "jti lembrado depois do descarte");
  assert.equal((await tentar(nova, "tecnico", tk({ papel: "tecnico", did: null }))).r.status, 403, "meta (loja e did) lembrado");
  assert.equal((await entrar(nova, "tecnico", tk({ papel: "tecnico", did: DID }))).fechado, false);
  // limite por IP persistido: 10 tentativas por minuto, contando as de antes do descarte
  let obj = criarSalaFalsa(Sala);
  for (let i = 0; i < 6; i++) await obj.fetch(reqWs("tecnico", { ip: "203.0.113.90" }));
  obj = reiniciarSala(Sala, obj);
  const rs = [];
  for (let i = 0; i < 6; i++) rs.push((await obj.fetch(reqWs("tecnico", { ip: "203.0.113.90" }))).status);
  assert.deepEqual(rs, [403, 403, 403, 403, 403, 403]); // 7a a 10a: sem ticket (403 igual); a partir da 11a: limite; tudo neutro
  assert.ok(Object.keys(obj.estado.guardado.get("limite")).length >= 1);
});

test("A10: meta e jtis expiram (nao ficam no storage para sempre)", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico", did: DID }));
  await sala.webSocketClose(tec, 1000, "");
  assert.ok(sala.estado.guardado.get("meta").ate > AGORA_S * 1000);
  const muitoDepois = AGORA_S * 1000 + 3 * 60 * 60_000; // 3 h: acima de DURACAO_MAX_MIN (120) + margem
  const depois = criarSalaFalsa(Sala, { agoraMs: muitoDepois, state: sala.estado });
  // meta vencido: um ticket de outro dispositivo ja pode abrir (iat novo)
  const novo = fazerTicket({ papel: "tecnico", did: null, iat: Math.floor(muitoDepois / 1000), exp: Math.floor(muitoDepois / 1000) + 120 }).ticket;
  assert.equal((await entrar(depois, "tecnico", novo)).fechado, false);
  assert.equal(Object.keys(depois.estado.guardado.get("jtis")).length, 1, "jti antigo foi limpo");
});

test("falha fechada: storage que nao le ou nao grava recusa a entrada", async () => {
  const sala = criarSalaFalsa(Sala);
  sala.estado.storage.get = async () => { throw new Error("storage fora"); };
  assert.equal((await tentar(sala, "tecnico", tk())).r.status, 403);
  const sala2 = criarSalaFalsa(Sala);
  sala2.estado.storage.put = async () => { throw new Error("sem escrita"); };
  const { r } = await tentar(sala2, "tecnico", tk());
  assert.equal(r.status, 403);
  assert.equal(sala2.sockets.at(-1)?.fechado ?? true, true, "o socket aceito e fechado quando nao ha como guardar o jti");
});

test("segundo ocupante do mesmo papel e recusado, nao substitui e nao avisa o par", async () => {
  const sala = criarSalaFalsa(Sala);
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const antes = tec.enviadas.length;
  assert.equal((await tentar(sala, "agente", tk({ papel: "agente" }))).r.status, 403);
  assert.equal(ag.fechado, false);
  assert.equal(tec.enviadas.length, antes);
  await sala.webSocketMessage(tec, ofertaMsg(IMP.tecnico));
  assert.equal(ag.enviadas.at(-1).tipo, "oferta");
});

test("disputa simultanea pelo mesmo papel: so um entra", async () => {
  const sala = criarSalaFalsa(Sala);
  const rs = await Promise.all(Array.from({ length: 8 }, (_, i) => sala.fetch(reqWs("agente", { ip: `203.0.113.${i + 1}`, ticket: tk({ papel: "agente" }) }))));
  assert.equal(rs.filter((r) => r.status === 101).length, 1);
  assert.equal(rs.filter((r) => r.status === 403).length, 7);
  assert.equal(sala.sockets.length, 1);
});

test("dispositivo (did) diferente entre agente e tecnico e recusado; mesmo did passa", async () => {
  const sala = criarSalaFalsa(Sala);
  assert.equal((await entrar(sala, "tecnico", tk({ papel: "tecnico", did: DID }))).fechado, false);
  assert.equal((await tentar(sala, "agente", tk({ papel: "agente", did: "423e4567-e89b-42d3-a456-426614174000" }))).r.status, 403);
  assert.equal((await tentar(sala, "agente", tk({ papel: "agente", did: null }))).r.status, 403, "did nulo nao casa com did definido");
  const ag = await entrar(sala, "agente", tk({ papel: "agente", did: DID }));
  assert.deepEqual(ag.enviadas[0], par(true));
});

test("loja (lid) diferente entre os dois lados e recusada", async () => {
  const sala = criarSalaFalsa(Sala);
  await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  assert.equal((await tentar(sala, "agente", tk({ papel: "agente", lid: "523e4567-e89b-42d3-a456-426614174000" }))).r.status, 403);
});

test("a sessao fixa loja e did: com o par ausente, um novo ocupante divergente e recusado", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico", did: DID }));
  await sala.webSocketClose(tec, 1000, "");
  assert.equal((await tentar(sala, "tecnico", tk({ papel: "tecnico", did: null }))).r.status, 403);
  assert.equal((await entrar(sala, "tecnico", tk({ papel: "tecnico", did: DID }))).fechado, false);
});

test("impressao DTLS: SDP sem impressao, mal formada, de outro algoritmo ou ambigua fecha a conexao e avisa o par", async () => {
  const hex = IMP.tecnico;
  const sdps = [
    "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\n",
    `v=0\r\na=fingerprint:sha-1 ${hex.slice(0, 59)}\r\n`,
    `${sdpCom(hex)}a=fingerprint:sha-256 ${IMP.outra}\r\n`,
    `${sdpCom(hex)}a=fingerprint:sha-256 ${hex} \r\n`, // A7: espaco no fim
    `${sdpCom(hex)}a=fingerprint:sha-256  ${hex}\r\n`, // espaco duplo
    `${sdpCom(hex)}a=fingerprint:sha-256\r\n`, // sem valor
    `${sdpCom(hex)}a=fingerprint:sha-256 ${hex} extra\r\n`,
  ];
  for (const sdp of sdps) {
    const sala = criarSalaFalsa(Sala);
    const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
    const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
    const antes = ag.enviadas.length;
    await sala.webSocketMessage(tec, JSON.stringify({ v: 1, tipo: "oferta", sdp }));
    assert.equal(tec.fechado, true, sdp);
    assert.equal(ag.enviadas.length, antes + 1);
    assert.deepEqual(ag.enviadas.at(-1), par(false));
  }
});

test("A1: resposta sem compromisso valido (64 hex minusculos) e recusada", async () => {
  for (const comp of [undefined, "", "XYZ", COMPROMISSO.toUpperCase(), COMPROMISSO.slice(1)]) {
    const sala = criarSalaFalsa(Sala);
    const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
    const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
    await sala.webSocketMessage(ag, JSON.stringify({ v: 1, tipo: "resposta", sdp: sdpCom(IMP.agente), compromisso: comp }));
    assert.equal(ag.fechado, true, String(comp));
    assert.equal(tec.enviadas.filter((m) => m.tipo === "resposta").length, 0);
  }
});

test("impressao DTLS fixada: a mesma passa (renegociacao), outra no meio da conexao e recusada", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  await sala.webSocketMessage(tec, ofertaMsg(IMP.tecnico));
  await sala.webSocketMessage(tec, ofertaMsg(IMP.tecnico));
  assert.equal(ag.enviadas.filter((m) => m.tipo === "oferta").length, 2);
  await sala.webSocketMessage(tec, ofertaMsg(IMP.outra));
  assert.equal(tec.fechado, true);
  assert.equal(ag.enviadas.filter((m) => m.tipo === "oferta").length, 2);
});

test("A3 com SDP REAL do pion: renegociacao com certificado estavel passa; outro certificado e barrado; par que sai zera o pin", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  const oferta = (sdp) => JSON.stringify({ v: 1, tipo: "oferta", sdp });
  const resposta = (sdp) => JSON.stringify({ v: 1, tipo: "resposta", sdp, compromisso: COMPROMISSO });
  await sala.webSocketMessage(tec, oferta(REAL.oferta1));
  await sala.webSocketMessage(ag, resposta(REAL.resposta1));
  await sala.webSocketMessage(tec, oferta(REAL.oferta2)); // renegociacao real: mesma impressao
  await sala.webSocketMessage(ag, resposta(REAL.resposta2));
  assert.equal(tec.fechado || ag.fechado, false);
  assert.equal(ag.enviadas.filter((m) => m.tipo === "oferta").length, 2);
  assert.equal(tec.enviadas.filter((m) => m.tipo === "resposta").length, 2);
  // o agente sai (par some): o pin do tecnico e zerado e ele pode usar outro certificado com o novo agente
  await sala.webSocketClose(ag, 1000, "");
  assert.deepEqual(tec.enviadas.at(-1), par(false));
  assert.equal(tec.deserializeAttachment().imp, null);
  const ag2 = await entrar(sala, "agente", tk({ papel: "agente" }));
  await sala.webSocketMessage(tec, oferta(REAL.ofertaOutroCertificado));
  assert.equal(tec.fechado, false, "pin zerado: outro certificado passa depois que o par saiu");
  assert.equal(ag2.enviadas.at(-1).tipo, "oferta");
  // mas trocar de novo sem o par sair e recusado
  await sala.webSocketMessage(tec, oferta(REAL.oferta1));
  assert.equal(tec.fechado, true);
});

test("cada papel so manda o seu: agente nao oferece e tecnico nao responde", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  const nT = tec.enviadas.length, nA = ag.enviadas.length;
  await sala.webSocketMessage(ag, ofertaMsg(IMP.agente));
  await sala.webSocketMessage(tec, respostaMsg(IMP.tecnico));
  assert.equal(tec.enviadas.length, nT);
  assert.equal(ag.enviadas.length, nA);
});

test("depois de entrar: descarta tipo desconhecido, versao errada, 'par' forjado e lixo, sem derrubar ninguem", async () => {
  const sala = criarSalaFalsa(Sala);
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const antes = ag.enviadas.length;
  for (const m of [
    JSON.stringify({ v: 1, tipo: "midia", dados: "x" }),
    JSON.stringify({ tipo: "oferta", sdp: sdpCom(IMP.tecnico) }),
    JSON.stringify({ v: 2, tipo: "oferta", sdp: sdpCom(IMP.tecnico) }),
    JSON.stringify({ v: 1, tipo: "par", presente: false }),
    JSON.stringify({ v: 1, tipo: "entrar", ticket: tk({}) }),
    "nao e json", "x".repeat(70 * 1024),
  ]) await sala.webSocketMessage(tec, m);
  assert.equal(ag.enviadas.length, antes);
  assert.equal(tec.fechado, false);
});

test("limite de taxa por IP: a 11a tentativa no minuto e recusada; outro IP nao e afetado; a janela reabre", async () => {
  const sala = criarSalaFalsa(Sala);
  const statuses = [];
  for (let i = 0; i < 11; i++) statuses.push((await sala.fetch(reqWs("tecnico", { ip: "203.0.113.50", ticket: tk({ papel: "tecnico" }) }))).status);
  assert.equal(statuses[0], 101);
  assert.equal(statuses[10], 403);
  assert.equal((await sala.fetch(reqWs("agente", { ip: "203.0.113.51", ticket: tk({ papel: "agente" }) }))).status, 101);
  sala.agora = () => AGORA_S * 1000 + 61_000;
  const tarde = fazerTicket({ papel: "agente", iat: AGORA_S + 61, exp: AGORA_S + 181 }).ticket;
  assert.equal((await tentar(sala, "agente", tarde, { ip: "203.0.113.50" })).r.status, 403, "agente ja ocupado, mas a janela reabriu (nao e mais limite)");
});

test("A6: webSocketClose e webSocketError gravam fechando em qualquer estado; send com erro nao derruba", async () => {
  const sala = criarSalaFalsa(Sala);
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  ag.send = () => { throw new Error("socket morto"); }; // qualquer send ao agente estoura
  await sala.webSocketClose(tec, 1000, ""); // tenta avisar o agente: nao pode lancar
  assert.equal(tec.deserializeAttachment().estado, "fechando");
  // estado qualquer (aqui "novo", sem ter entrado) tambem vira fechando
  const solto = { anexo: { papel: "agente", estado: "novo" }, deserializeAttachment() { return this.anexo; }, serializeAttachment(v) { this.anexo = v; }, close() { throw new Error("ja fechado"); }, send() { throw new Error("morto"); } };
  await sala.webSocketError(solto);
  assert.equal(solto.anexo.estado, "fechando");
  await sala.webSocketClose(solto, 1005, "");
  assert.equal(solto.anexo.estado, "fechando");
  const sem = { deserializeAttachment() { throw new Error("sem anexo"); }, serializeAttachment() { throw new Error("fechado"); }, close() {}, send() {} };
  await sala.webSocketError(sem); // nao lanca
});

test("saida do ocupante avisa o par e libera o papel (com ticket novo); erro repetido nao avisa duas vezes", async () => {
  const sala = criarSalaFalsa(Sala);
  const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  await sala.webSocketClose(tec, 1000, "");
  assert.deepEqual(ag.enviadas.at(-1), par(false));
  const tec2 = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  assert.deepEqual(tec2.enviadas[0], par(true));
  // (ajustado: webSocketError do tecnico dentro e queda anormal e nao avisa mais o agente; aqui a repeticao usa fechamento limpo)
  await sala.webSocketClose(tec2, 1000, "");
  await sala.webSocketClose(tec2, 1000, "");
  assert.equal(ag.enviadas.filter((m) => m.presente === false).length, 3); // primeiro par do agente + saida de tec + saida de tec2
});

test("A9: o alarme fecha a sinalizacao no prazo guardado no anexo e reagenda o seguinte", async () => {
  const sala = criarSalaFalsa(Sala, { env: { DURACAO_MAX_MIN: "10" } });
  const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
  const prazoTec = tec.deserializeAttachment().prazo;
  assert.equal(prazoTec, AGORA_S * 1000 + 10 * 60_000);
  assert.equal(sala.alarme(), prazoTec, "alarme agendado para o menor prazo");
  sala.agora = () => AGORA_S * 1000 + 5 * 60_000;
  const ag = await entrar(sala, "agente", fazerTicket({ papel: "agente", iat: AGORA_S + 300, exp: AGORA_S + 420 }).ticket);
  assert.equal(sala.alarme(), prazoTec, "o menor prazo continua sendo o do tecnico");
  await sala.alarm();
  assert.equal(tec.fechado, false, "ainda no prazo");
  sala.agora = () => prazoTec + 1;
  await sala.alarm();
  assert.equal(tec.fechado, true);
  assert.equal(tec.codigoFechamento, 1000);
  assert.deepEqual(ag.enviadas.at(-1), par(false));
  assert.equal(ag.fechado, false);
  assert.equal(sala.alarme(), ag.deserializeAttachment().prazo, "reagendou para o agente");
});

test("2.3.65.26: dmx 0 no ticket = sessao sem limite (sem prazo, o alarme nunca fecha); dmx na faixa vira o teto; fora da faixa usa o ambiente", async () => {
  const sala = criarSalaFalsa(Sala, { env: { DURACAO_MAX_MIN: "10" } });
  const tec = await entrar(sala, "tecnico", fazerTicket({ papel: "tecnico", extra: { dmx: 0 } }).ticket);
  const ag = await entrar(sala, "agente", fazerTicket({ papel: "agente", extra: { dmx: 0 } }).ticket);
  assert.equal(tec.deserializeAttachment().prazo, null);
  assert.equal(ag.deserializeAttachment().prazo, null);
  sala.agora = () => AGORA_S * 1000 + 30 * 24 * 60 * 60_000; // 30 dias depois
  await sala.alarm();
  assert.equal(tec.fechado, false, "sem limite: a sinalizacao continua aberta");
  assert.equal(ag.fechado, false);
  assert.equal(ag.enviadas.filter((m) => m.presente === false).length, 0, "o programa nunca recebe 'tecnico saiu' por prazo");

  const s2 = criarSalaFalsa(Sala, { env: { DURACAO_MAX_MIN: "10" } });
  const t2 = await entrar(s2, "tecnico", fazerTicket({ papel: "tecnico", extra: { dmx: 300 } }).ticket);
  assert.equal(t2.deserializeAttachment().prazo, AGORA_S * 1000 + 300 * 60_000);
  for (const ruim of [-1, 1, 4, 10081, 2.5, "0", null]) {
    const s3 = criarSalaFalsa(Sala, { env: { DURACAO_MAX_MIN: "10" } });
    const t3 = await entrar(s3, "tecnico", fazerTicket({ papel: "tecnico", extra: { dmx: ruim } }).ticket);
    assert.equal(t3.deserializeAttachment().prazo, AGORA_S * 1000 + 10 * 60_000, `dmx ${JSON.stringify(ruim)} cai no teto do ambiente`);
  }
});

test("o segredo e o ticket nunca aparecem em log nem na resposta ao cliente", async () => {
  const linhas = [];
  const original = console.log;
  console.log = (...a) => linhas.push(a.join(" "));
  try {
    const sala = criarSalaFalsa(Sala);
    const t = tk({ papel: "tecnico" });
    const { r } = await tentar(sala, "tecnico", t);
    await tentar(sala, "tecnico", fazerTicket({ segredo: "outro-segredo-falso-tambem-com-mais-de-32-chars" }).ticket, { ip: "198.51.100.9" });
    assert.notEqual(r.corpo, t);
    assert.ok(linhas.length >= 2);
    for (const l of linhas) assert.ok(!l.includes(SEGREDO) && !l.includes(t) && !l.includes("203.0.113"), l);
  } finally { console.log = original; }
  void SID;
});

test("queda anormal do tecnico dentro (1006 ou erro) NAO avisa o agente; fechamento limpo (1000) avisa; queda do agente avisa o tecnico", async () => {
  for (const modo of ["1006", "erro"]) {
    const sala = criarSalaFalsa(Sala);
    const tec = await entrar(sala, "tecnico", tk({ papel: "tecnico" }));
    const ag = await entrar(sala, "agente", tk({ papel: "agente" }));
    const antes = ag.enviadas.length;
    if (modo === "1006") await sala.webSocketClose(tec, 1006, ""); else await sala.webSocketError(tec);
    assert.equal(ag.enviadas.length, antes, `${modo}: o agente nao recebe aviso`);
    assert.equal(tec.deserializeAttachment().estado, "fechando", `${modo}: estado de fechamento gravado`);
  }
  const s2 = criarSalaFalsa(Sala);
  const t2 = await entrar(s2, "tecnico", tk({ papel: "tecnico" }));
  const a2 = await entrar(s2, "agente", tk({ papel: "agente" }));
  await s2.webSocketClose(t2, 1000, "");
  assert.deepEqual(a2.enviadas.at(-1), par(false), "1000: o agente recebe 'tecnico saiu'");
  const s3 = criarSalaFalsa(Sala);
  const t3 = await entrar(s3, "tecnico", tk({ papel: "tecnico" }));
  const a3 = await entrar(s3, "agente", tk({ papel: "agente" }));
  await s3.webSocketClose(a3, 1006, "");
  assert.deepEqual(t3.enviadas.at(-1), par(false), "agente que cai (mesmo 1006) continua avisando o tecnico");
});
