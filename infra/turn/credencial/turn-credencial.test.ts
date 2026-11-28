// Testes da credencial TURN. Rodar (Node 22.18+ ou 24): node --test infra/turn/credencial/
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { conferirCredencialTurn, emitirCredencialTurn, sidValido } from "./turn-credencial.ts";

const SEGREDO = "x".repeat(40);
const DOM = "turn.reipair.com.br";
const SID = "3f2a9c1e-7b64-4d0a-9a1e-0c5d2b7e8f10";
const T0 = 1_800_000_000_000; // ms fixo

test("formato: usuario = expiracao:sid e senha = base64(HMAC-SHA1) (confere com node:crypto)", async () => {
  const c = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0, validadeS: 600 });
  assert.equal(c.username, `${1_800_000_000 + 600}:${SID}`);
  assert.equal(c.credential, createHmac("sha1", SEGREDO).update(c.username).digest("base64"));
  assert.equal(c.expira_em, 1_800_000_600);
});

test("urls: stun, turn udp/tcp e turns 5349; sem TLS quando pedido", async () => {
  const c = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0 });
  assert.deepEqual(c.iceServers[0].urls, [
    `stun:${DOM}:3478`, `turn:${DOM}:3478?transport=udp`, `turn:${DOM}:3478?transport=tcp`, `turns:${DOM}:5349?transport=tcp`,
  ]);
  const s = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0, tls: false });
  assert.ok(!s.iceServers[0].urls.some((u) => u.startsWith("turns:")));
});

test("sem segredo ou segredo curto: recusa", async () => {
  await assert.rejects(emitirCredencialTurn(undefined, SID, { dominio: DOM }), /turn_nao_configurado/);
  await assert.rejects(emitirCredencialTurn("curto", SID, { dominio: DOM }), /turn_nao_configurado/);
});

test("sid invalido (com ':', vazio, longo, espaco): recusa", async () => {
  for (const ruim of ["", "a:b", "ab", "x".repeat(65), "com espaco 12345", "../../etc/passwd"]) {
    assert.equal(sidValido(ruim), false, ruim);
    await assert.rejects(emitirCredencialTurn(SEGREDO, ruim, { dominio: DOM }), /sid_invalido/);
  }
});

test("dominio invalido (esquema, porta, vazio): recusa", async () => {
  for (const ruim of ["", "https://turn.reipair.com.br", "turn.reipair.com.br:3478", "localhost", "a b.com"]) {
    await assert.rejects(emitirCredencialTurn(SEGREDO, SID, { dominio: ruim }), /dominio_invalido/, ruim);
  }
});

test("validade fora de 60 s a 3600 s ou nao inteira: recusa", async () => {
  for (const v of [0, 59, 3601, 10.5, -1, Number.NaN]) {
    await assert.rejects(emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, validadeS: v }), /validade_invalida/, String(v));
  }
  await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, validadeS: 60 });
  await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, validadeS: 3600 });
});

test("padrao de validade: 600 s", async () => {
  const c = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0 });
  assert.equal(c.ttl, 600);
});

test("conferir: aceita dentro do prazo, recusa vencida, adulterada e com outro segredo", async () => {
  const c = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0 });
  assert.equal(await conferirCredencialTurn(SEGREDO, c.username, c.credential, T0 + 1000), true);
  assert.equal(await conferirCredencialTurn(SEGREDO, c.username, c.credential, T0 + 601_000), false, "vencida");
  assert.equal(await conferirCredencialTurn(SEGREDO, c.username.replace(SID, "outra-sessao-1234"), c.credential, T0), false, "usuario trocado");
  assert.equal(await conferirCredencialTurn(SEGREDO, `${1_900_000_000}:${SID}`, c.credential, T0), false, "expiracao esticada");
  assert.equal(await conferirCredencialTurn("y".repeat(40), c.username, c.credential, T0), false, "outro segredo");
});

test("credenciais de sessoes diferentes diferem; mesma entrada e deterministica", async () => {
  const a = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0 });
  const b = await emitirCredencialTurn(SEGREDO, SID, { dominio: DOM, agoraMs: T0 });
  const c = await emitirCredencialTurn(SEGREDO, "outra-sessao-1234", { dominio: DOM, agoraMs: T0 });
  assert.equal(a.credential, b.credential);
  assert.notEqual(a.credential, c.credential);
});
