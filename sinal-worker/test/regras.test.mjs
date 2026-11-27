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

test("versao do protocolo: recusa ausente, futura e JSON invalido", () => {
  assert.equal(regras.VERSAO, 1);
  assert.deepEqual(regras.interpretar('{"v":1,"tipo":"par","presente":true}'), { v: 1, tipo: "par", presente: true });
  assert.equal(regras.interpretar('{"tipo":"par"}'), null);
  assert.equal(regras.interpretar('{"v":2,"tipo":"par"}'), null);
  assert.equal(regras.interpretar("nao e json"), null);
  assert.equal(regras.interpretar("null"), null);
  assert.deepEqual(JSON.parse(regras.envelope({ t: "mm", x: 0.5 })), { v: 1, t: "mm", x: 0.5 });
});
