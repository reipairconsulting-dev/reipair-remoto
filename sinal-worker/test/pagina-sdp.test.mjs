// A7 na pagina: impressaoDoSdp recusa qualquer linha a=fingerprint fora do formato exato (igual ao Worker e ao Go).
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";

const regras = createRequire(import.meta.url)("../../pagina/regras.js");
const HEX = "00:07:0E:15:1C:23:2A:31:38:3F:46:4D:54:5B:62:69:70:77:7E:85:8C:93:9A:A1:A8:AF:B6:BD:C4:CB:D2:D9";
const sdp = (...linhas) => `v=0\r\n${linhas.map((l) => `${l}\r\n`).join("")}`;

test("impressaoDoSdp da pagina: formato exato passa, normaliza a caixa", () => {
  assert.equal(regras.impressaoDoSdp(sdp(`a=fingerprint:SHA-256 ${HEX.toLowerCase()}`, `a=fingerprint:sha-256 ${HEX}`)), `sha-256 ${HEX}`);
});

test("impressaoDoSdp da pagina: qualquer linha fora do formato recusa o SDP inteiro", () => {
  const ruins = [
    sdp(),
    sdp(`a=fingerprint:sha-1 ${HEX.slice(0, 59)}`),
    sdp(`a=fingerprint:sha-256 ${HEX} `),
    sdp(`a=fingerprint:sha-256  ${HEX}`),
    sdp("a=fingerprint:sha-256"),
    sdp(`a=fingerprint:sha-256 ${HEX}`, "a=fingerprint:"),
    sdp(` a=fingerprint:sha-256 ${HEX}`),
    sdp(`a=fingerprint:sha-256 ${HEX} extra`),
    sdp(`a=fingerprint:sha-256 ${HEX.replace("00", "ZZ")}`),
    sdp(`a=fingerprint:sha-256 ${HEX}`, `a=fingerprint:sha-256 ${HEX.replace("D9", "D8")}`),
    7,
  ];
  for (const r of ruins) assert.equal(regras.impressaoDoSdp(r), null, String(r).slice(0, 60));
});

test("SDP real do pion (agente) passa no parser da pagina", () => {
  const real = JSON.parse(readFileSync(new URL("./sdp-real.json", import.meta.url), "utf8"));
  assert.ok(regras.impressaoDoSdp(real.oferta1));
  assert.equal(regras.impressaoDoSdp(real.oferta1), regras.impressaoDoSdp(real.oferta2));
});
