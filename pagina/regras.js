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

  // --- Ticket rr1 (E2) e codigo de verificacao DTLS (item S2) ---

  const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

  // Forma do ticket (rr1.<payload>.<assinatura>); quem verifica a assinatura e o Worker.
  function ticketValido(s) {
    return typeof s === "string" && s.length <= 1024 && /^rr1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/.test(s);
  }

  // sid (sessao) do payload do ticket, sem verificar a assinatura; "" se nao for um ticket legivel.
  function sidDoTicket(ticket) {
    if (!ticketValido(ticket)) return "";
    try {
      const b64 = ticket.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
      const bin = atob(b64 + "=".repeat((4 - (b64.length % 4)) % 4));
      const bytes = Uint8Array.from(bin, (c) => c.charCodeAt(0));
      const sid = JSON.parse(new TextDecoder().decode(bytes)).sid;
      return typeof sid === "string" && UUID.test(sid) ? sid.toLowerCase() : "";
    } catch (_) { return ""; }
  }

  // "sha-256 AA:BB:..." do SDP, ou null. A7: QUALQUER linha a=fingerprint fora do formato exato
  // "a=fingerprint:sha-256 XX:...:XX" (32 pares) faz o parser recusar; todas as validas precisam ser iguais.
  // Igual a protocolo.ImpressaoDoSDP (Go) e a impressaoDoSdp do Worker.
  const LINHA_IMP = /^a=fingerprint:sha-256 (([0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2})$/i;
  function impressaoDoSdp(sdp) {
    if (typeof sdp !== "string") return null;
    let achada = null;
    for (const bruta of sdp.split("\n")) {
      const linha = bruta.endsWith("\r") ? bruta.slice(0, -1) : bruta;
      if (!linha.trimStart().startsWith("a=fingerprint:")) continue;
      const m = LINHA_IMP.exec(linha);
      if (!m) return null;
      const v = "sha-256 " + m[1].toUpperCase();
      if (achada !== null && achada !== v) return null;
      achada = v;
    }
    return achada;
  }

  async function sha256Hex(texto) {
    const h = new Uint8Array(await globalThis.crypto.subtle.digest("SHA-256", new TextEncoder().encode(texto)));
    return Array.from(h, (b) => b.toString(16).padStart(2, "0")).join("");
  }

  // A1: H(nonce) = SHA-256("reipair-remoto-nonce-v1|<nonce em hex>") em hex minusculo (protocolo.Compromisso).
  async function compromisso(nonceHex) { return sha256Hex("reipair-remoto-nonce-v1|" + nonceHex); }
  const nonceValido = (s) => typeof s === "string" && /^[0-9a-f]{32}$/.test(s);
  const compromissoValido = (s) => typeof s === "string" && /^[0-9a-f]{64}$/.test(s);

  // 6 digitos: SHA-256("reipair-remoto-sas-v2|sid|impTecnico|impAgente|nonce"), 4 primeiros bytes big-endian mod 1e6.
  // Mesma conta de protocolo.CodigoVerificacao (Go) e mesmo vetor de teste. O ReiPairSyS (TypeScript) tem de
  // reproduzir este vetor quando a tela do tecnico sair daqui.
  async function codigoVerificacao(sid, impTecnico, impAgente, nonceHex) {
    const dados = new TextEncoder().encode("reipair-remoto-sas-v2|" + String(sid).toLowerCase() + "|" + impTecnico + "|" + impAgente + "|" + nonceHex);
    const h = new DataView(await globalThis.crypto.subtle.digest("SHA-256", dados));
    return String(h.getUint32(0, false) % 1000000).padStart(6, "0");
  }

  // Confere o nonce revelado contra o compromisso da resposta e devolve o codigo; null se nao bater.
  async function codigoConfirmado(sid, impTecnico, impAgente, nonceHex, compromissoDaResposta) {
    if (!nonceValido(nonceHex) || !compromissoValido(compromissoDaResposta)) return null;
    if ((await compromisso(nonceHex)) !== compromissoDaResposta) return null;
    return codigoVerificacao(sid, impTecnico, impAgente, nonceHex);
  }

  // Subprotocolos do WebSocket (A5): o ticket vai no cabecalho Sec-WebSocket-Protocol, nunca na URL.
  const SUBPROTOCOLO = "reipair.v1";
  const subprotocolos = (ticket) => [SUBPROTOCOLO, ticket];

  const api = { VERSAO, normalizarNoVideo, codigoSalaValido, codigoDaUrl, versaoValida, interpretar, envelope,
    ticketValido, sidDoTicket, impressaoDoSdp, codigoVerificacao, compromisso, nonceValido, compromissoValido,
    codigoConfirmado, SUBPROTOCOLO, subprotocolos };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  else raiz.RegrasRemoto = api;
})(typeof window !== "undefined" ? window : globalThis);
