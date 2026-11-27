"use strict";
// Regras puras da pagina do tecnico (sem DOM, sem rede), testaveis no Node:
// node --test sinal-worker/test. A conversao para o SendInput fica no agente
// (agente/entrada); aqui so o que depende do video na tela do tecnico (A2).
(function (raiz) {
  const VERSAO = 1; // protocolo.Versao

  // Converte um ponto do cliente (px, relativo ao elemento) em 0..1 relativo ao
  // conteudo do video, descontando as faixas pretas de object-fit: contain.
  // null quando o ponto cai na faixa.
  function normalizarNoVideo(cx, cy, elemW, elemH, videoW, videoH) {
    if (!(elemW > 0 && elemH > 0 && videoW > 0 && videoH > 0)) return null;
    const escala = Math.min(elemW / videoW, elemH / videoH);
    const cw = videoW * escala, ch = videoH * escala;
    const ox = (elemW - cw) / 2, oy = (elemH - ch) / 2;
    const x = (cx - ox) / cw, y = (cy - oy) / ch;
    if (x < 0 || x > 1 || y < 0 || y > 1) return null;
    return { x, y };
  }

  function codigoSalaValido(s) {
    return typeof s === "string" && /^[A-Za-z0-9-]{4,32}$/.test(s);
  }

  // Le o codigo da sala do fragmento (#sala=...) ou, por compatibilidade, da
  // query (?sala=...). O fragmento nunca vai ao servidor nem a log de proxy.
  function codigoDaUrl(hash, search) {
    const dohash = new URLSearchParams(String(hash || "").replace(/^#/, "")).get("sala");
    if (dohash) return dohash;
    return new URLSearchParams(String(search || "")).get("sala") || "";
  }

  // Mensagem de sinalizacao ou do canal so vale na versao atual.
  function versaoValida(m) {
    return m !== null && typeof m === "object" && m.v === VERSAO;
  }

  // Interpreta uma mensagem recebida; null se nao for JSON ou for de outra versao.
  function interpretar(texto) {
    let m;
    try { m = JSON.parse(texto); } catch (_) { return null; }
    return versaoValida(m) ? m : null;
  }

  // Monta o envelope ja na versao atual.
  function envelope(obj) { return JSON.stringify(Object.assign({ v: VERSAO }, obj)); }

  const api = { VERSAO, normalizarNoVideo, codigoSalaValido, codigoDaUrl, versaoValida, interpretar, envelope };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  else raiz.RegrasRemoto = api;
})(typeof window !== "undefined" ? window : globalThis);
