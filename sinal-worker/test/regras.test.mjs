// Regras puras da pagina do tecnico (pagina/regras.js). Rodar: node --test sinal-worker/test
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const regras = createRequire(import.meta.url)("../../pagina/regras.js");

test("normalizarNoVideo desconta as faixas pretas (paridade com o antigo protocolo.NormalizarNoVideo)", () => {
  assert.equal(regras.normalizarNoVideo(500, 10, 1000, 1000, 1920, 1080), null); // faixa preta
  const c = regras.normalizarNoVideo(500, 500, 1000, 1000, 1920, 1080);
  assert.ok(c && Math.abs(c.x - 0.5) < 0.001 && Math.abs(c.y - 0.5) < 0.001);
  assert.equal(regras.normalizarNoVideo(1, 1, 0, 100, 1920, 1080), null);
  assert.equal(regras.normalizarNoVideo(1, 1, 100, 100, 0, 1080), null);
  // canto do video, sem faixa na horizontal
  const k = regras.normalizarNoVideo(0, 281.25, 1920, 1080 + 562.5, 1920, 1080);
  assert.ok(k && k.x === 0);
});

test("codigoSalaValido e codigoDaUrl (fragmento tem prioridade)", () => {
  assert.equal(regras.codigoSalaValido("abcd"), true);
  assert.equal(regras.codigoSalaValido("abc"), false);
  assert.equal(regras.codigoSalaValido("sala com espaco"), false);
  assert.equal(regras.codigoSalaValido("a".repeat(33)), false);
  assert.equal(regras.codigoDaUrl("#sala=do-hash-1234567890", "?sala=da-query"), "do-hash-1234567890");
  assert.equal(regras.codigoDaUrl("", "?auto=1&sala=da-query-123456"), "da-query-123456");
  assert.equal(regras.codigoDaUrl("", ""), "");
});

// Mesmo vetor de protocolo/sas_test.go e de agente/ticket_test.go (calculado de forma independente com node:crypto).
// Anotacao para o ReiPairSyS: a tela do tecnico em TypeScript tem de reproduzir ESTE vetor.
test("ticket rr1 na pagina, compromisso H(nonce) e codigo de verificacao v2 (paridade com o Go)", async () => {
  const sid = "123e4567-e89b-42d3-a456-426614174000";
  const tec = "sha-256 00:07:0E:15:1C:23:2A:31:38:3F:46:4D:54:5B:62:69:70:77:7E:85:8C:93:9A:A1:A8:AF:B6:BD:C4:CB:D2:D9";
  const ag = "sha-256 FF:FA:F5:F0:EB:E6:E1:DC:D7:D2:CD:C8:C3:BE:B9:B4:AF:AA:A5:A0:9B:96:91:8C:87:82:7D:78:73:6E:69:64";
  const nonce = "00112233445566778899aabbccddeeff";
  const comp = "5584e1992937e0ba46764819f1181df7ac209a6173c34f9b3169ddb5787b18d4";
  assert.equal(await regras.compromisso(nonce), comp);
  assert.equal(await regras.codigoVerificacao(sid, tec, ag, nonce), "054085");
  assert.notEqual(await regras.codigoVerificacao(sid, ag, tec, nonce), "054085");
  assert.notEqual(await regras.codigoVerificacao(sid, tec, ag, "ffeeddccbbaa99887766554433221100"), "054085");
  // A1: so confirma (e so devolve o codigo) se H(nonce) bater com o compromisso da resposta
  assert.equal(await regras.codigoConfirmado(sid, tec, ag, nonce, comp), "054085");
  assert.equal(await regras.codigoConfirmado(sid, tec, ag, "ffeeddccbbaa99887766554433221100", comp), null);
  assert.equal(await regras.codigoConfirmado(sid, tec, ag, nonce, comp.replace("5", "6")), null);
  assert.equal(await regras.codigoConfirmado(sid, tec, ag, "curto", comp), null);
  assert.equal(await regras.codigoConfirmado(sid, tec, ag, nonce, undefined), null);
  assert.equal(regras.nonceValido(nonce) && !regras.nonceValido(nonce.toUpperCase()), true);
  assert.equal(regras.compromissoValido(comp) && !regras.compromissoValido(comp.slice(1)), true);
  const p = Buffer.from(JSON.stringify({ v: 1, sid: sid.toUpperCase() })).toString("base64url");
  assert.equal(regras.ticketValido(`rr1.${p}.abc`), true);
  assert.equal(regras.ticketValido("sala-do-laboratorio-123"), false);
  assert.equal(regras.sidDoTicket(`rr1.${p}.abc`), sid);
  assert.equal(regras.sidDoTicket("rr1.@@.x"), "");
  assert.equal(regras.sidDoTicket(`rr1.${Buffer.from('{"sid":"x"}').toString("base64url")}.abc`), "");
  assert.deepEqual(regras.subprotocolos(`rr1.${p}.abc`), ["reipair.v1", `rr1.${p}.abc`]);
});

test("versao do protocolo: recusa ausente, futura e JSON invalido", () => {
  assert.equal(regras.VERSAO, 1);
  assert.deepEqual(regras.interpretar('{"v":1,"tipo":"par","presente":true}'), { v: 1, tipo: "par", presente: true });
  assert.equal(regras.interpretar('{"tipo":"par"}'), null);
  assert.equal(regras.interpretar('{"v":2,"tipo":"par"}'), null);
  assert.equal(regras.interpretar("nao e json"), null);
  assert.equal(regras.interpretar("null"), null);
  assert.deepEqual(JSON.parse(regras.envelope({ t: "mm", x: 0.5 })), { v: 1, t: "mm", x: 0.5 });
});
