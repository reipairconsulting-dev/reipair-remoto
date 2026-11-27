"use strict";
// ReiPair Remoto E0 - pagina do tecnico. Conecta na sala, recebe o video do
// agente e envia mouse/teclado pelo DataChannel "entrada" (coordenadas 0..1).
// O codigo da sala vai na primeira mensagem do WebSocket, nunca na URL do /ws.

const { normalizarNoVideo, codigoSalaValido, codigoDaUrl, interpretar, envelope } = window.RegrasRemoto;
const STUN = [{ urls: "stun:stun.l.google.com:19302" }];
const $ = (id) => document.getElementById(id);
const el = { sala: $("sala"), conectar: $("conectar"), desconectar: $("desconectar"), estado: $("estado"),
  video: $("video"), tela: $("tela"), enviar: $("enviarEntrada") };

let ws = null, pc = null, canal = null, timerStats = null, timerPing = null;
let tConectar = 0, ultimaStats = null, rttCanal = null;
const teclasBaixas = new Set();
const botoesBaixos = new Map(); // botao -> pointerId
let ultimoPonto = { x: 0.5, y: 0.5 };
const metricas = { kbps: null, fps: null, rttIce: null, rttCanal: null, perda: null, primeiraImagemMs: null, rota: null, largura: null, altura: null, codec: null };
window.__e0 = { metricas, estado: () => el.estado.textContent };

function mostrarEstado(t) { el.estado.textContent = t; }

// --- Conexao ---
function enviarWS(obj) {
  if (ws && ws.readyState === 1) ws.send(envelope(obj));
}

function conectar() {
  const sala = el.sala.value.trim();
  if (!codigoSalaValido(sala)) { mostrarEstado("digite o codigo da sala mostrado no console do agente"); return; }
  desconectar(true);
  tConectar = performance.now();
  metricas.primeiraImagemMs = null;
  $("s-primeira").textContent = "-";
  el.conectar.disabled = true; el.desconectar.disabled = false;
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const este = new WebSocket(`${proto}//${location.host}/ws?papel=tecnico`);
  ws = este;
  este.onopen = () => {
    if (ws !== este) return;
    este.send(envelope({ tipo: "entrar", sala })); // o codigo viaja aqui, fora da URL
    mostrarEstado("sinalizacao conectada, aguardando agente...");
  };
  este.onclose = () => { if (ws === este) { mostrarEstado("sinalizacao encerrada"); el.conectar.disabled = false; } };
  este.onmessage = async (ev) => {
    if (ws !== este) return;
    const m = interpretar(ev.data); // JSON invalido ou versao desconhecida: ignora
    if (!m) return;
    try {
      if (m.tipo === "erro") {
        mostrarEstado("entrada recusada: confira o codigo (ou ja ha um tecnico nesta sala)");
        desconectar(true);
      } else if (m.tipo === "par") {
        if (m.presente) await iniciarOferta(); else mostrarEstado("aguardando agente...");
      } else if (m.tipo === "resposta" && pc) {
        await pc.setRemoteDescription({ type: "answer", sdp: m.sdp });
      } else if (m.tipo === "candidato" && pc && m.candidato) {
        await pc.addIceCandidate(m.candidato);
      }
    } catch (e) { mostrarEstado("erro: " + e.message); console.error(e); }
  };
}

async function iniciarOferta() {
  if (pc) { pc.close(); pc = null; }
  mostrarEstado("negociando...");
  pc = new RTCPeerConnection({ iceServers: STUN });
  pc.addTransceiver("video", { direction: "recvonly" });
  canal = pc.createDataChannel("entrada", { ordered: true });
  canal.onopen = () => { mostrarEstado("conectado"); iniciarPing(); };
  canal.onclose = () => { pararPing(); };
  canal.onmessage = (ev) => {
    const m = interpretar(ev.data);
    if (m && m.t === "pong") { rttCanal = performance.now() - m.ts; metricas.rttCanal = rttCanal; }
  };
  pc.onicecandidate = (ev) => {
    if (ev.candidate) enviarWS({ tipo: "candidato", candidato: ev.candidate.toJSON() });
  };
  pc.ontrack = (ev) => {
    el.video.srcObject = ev.streams[0] || new MediaStream([ev.track]);
  };
  pc.onconnectionstatechange = () => { if (pc) mostrarEstado("conexao: " + pc.connectionState); };
  el.video.onplaying = () => {
    if (metricas.primeiraImagemMs === null) {
      metricas.primeiraImagemMs = Math.round(performance.now() - tConectar);
      $("s-primeira").textContent = metricas.primeiraImagemMs + " ms";
    }
  };
  const oferta = await pc.createOffer();
  await pc.setLocalDescription(oferta);
  enviarWS({ tipo: "oferta", sdp: oferta.sdp });
  iniciarStats();
}

function desconectar(silencioso) {
  soltarTudo();
  pararPing(); pararStats();
  const w = ws; ws = null; if (w) w.close();
  if (pc) { pc.close(); pc = null; }
  canal = null; el.video.srcObject = null;
  el.conectar.disabled = false; el.desconectar.disabled = true;
  if (!silencioso) mostrarEstado("desconectado");
}

// --- Entrada ---
function enviar(m) {
  if (canal && canal.readyState === "open") canal.send(envelope(m));
}
function entradaAtiva() { return el.enviar.checked && canal && canal.readyState === "open"; }

// Solta teclas e botoes que a pagina ainda considera pressionados. Vale ao
// desmarcar a caixa, perder o foco, esconder a aba ou desconectar: o computador
// remoto nunca fica com Shift ou botao do mouse preso (S6).
function soltarTudo() {
  for (const c of teclasBaixas) enviar({ t: "ku", c });
  teclasBaixas.clear();
  for (const b of botoesBaixos.keys()) enviar({ t: "mu", b, x: ultimoPonto.x, y: ultimoPonto.y });
  botoesBaixos.clear();
}

function pontoNoVideo(ev) {
  const r = el.video.getBoundingClientRect();
  return normalizarNoVideo(ev.clientX - r.left, ev.clientY - r.top, r.width, r.height, el.video.videoWidth, el.video.videoHeight);
}

let movPendente = null, rafAgendado = false;
el.tela.addEventListener("pointermove", (ev) => {
  if (!entradaAtiva()) return;
  const p = pontoNoVideo(ev); if (!p) return;
  ultimoPonto = p;
  movPendente = p;
  if (!rafAgendado) { rafAgendado = true; requestAnimationFrame(() => { rafAgendado = false; if (movPendente) { enviar({ t: "mm", x: movPendente.x, y: movPendente.y }); movPendente = null; } }); }
});
el.tela.addEventListener("pointerdown", (ev) => {
  el.tela.focus();
  if (!entradaAtiva()) return;
  const p = pontoNoVideo(ev); if (!p) return;
  ev.preventDefault();
  // Captura o ponteiro: o "soltar" chega mesmo se o mouse sair da area do video.
  try { el.tela.setPointerCapture(ev.pointerId); } catch (_) { /* ponteiro sintetico */ }
  ultimoPonto = p;
  botoesBaixos.set(ev.button, ev.pointerId);
  enviar({ t: "md", b: ev.button, x: p.x, y: p.y });
});
function soltarBotao(ev) {
  if (!botoesBaixos.has(ev.button)) return;
  botoesBaixos.delete(ev.button);
  const p = pontoNoVideo(ev) || ultimoPonto;
  ultimoPonto = p;
  ev.preventDefault();
  enviar({ t: "mu", b: ev.button, x: p.x, y: p.y });
}
el.tela.addEventListener("pointerup", soltarBotao);
el.tela.addEventListener("pointercancel", () => {
  for (const b of botoesBaixos.keys()) enviar({ t: "mu", b, x: ultimoPonto.x, y: ultimoPonto.y });
  botoesBaixos.clear();
});
el.tela.addEventListener("lostpointercapture", () => {
  for (const b of botoesBaixos.keys()) enviar({ t: "mu", b, x: ultimoPonto.x, y: ultimoPonto.y });
  botoesBaixos.clear();
});
el.tela.addEventListener("contextmenu", (ev) => { if (entradaAtiva()) ev.preventDefault(); });
el.tela.addEventListener("wheel", (ev) => {
  if (!entradaAtiva()) return;
  ev.preventDefault();
  enviar({ t: "wh", dx: ev.deltaX, dy: ev.deltaY, dm: ev.deltaMode });
}, { passive: false });
el.tela.addEventListener("keydown", (ev) => {
  if (!entradaAtiva()) return;
  ev.preventDefault();
  teclasBaixas.add(ev.code);
  enviar({ t: "kd", c: ev.code });
});
el.tela.addEventListener("keyup", (ev) => {
  if (!entradaAtiva() && !teclasBaixas.has(ev.code)) return;
  ev.preventDefault();
  teclasBaixas.delete(ev.code);
  enviar({ t: "ku", c: ev.code });
});
el.tela.addEventListener("blur", soltarTudo);
window.addEventListener("blur", soltarTudo);
document.addEventListener("visibilitychange", () => { if (document.hidden) soltarTudo(); });
el.enviar.addEventListener("change", () => { if (!el.enviar.checked) soltarTudo(); });

function iniciarPing() { pararPing(); timerPing = setInterval(() => enviar({ t: "ping", ts: performance.now() }), 1000); }
function pararPing() { if (timerPing) { clearInterval(timerPing); timerPing = null; } }

// --- Painel de medicao ---
function iniciarStats() { pararStats(); ultimaStats = null; timerStats = setInterval(coletarStats, 1000); }
function pararStats() { if (timerStats) { clearInterval(timerStats); timerStats = null; } }

async function coletarStats() {
  if (!pc) return;
  const rel = await pc.getStats();
  let inbound = null, par = null; const codecs = {}, locais = {}, remotos = {};
  rel.forEach((s) => {
    if (s.type === "inbound-rtp" && s.kind === "video") inbound = s;
    else if (s.type === "candidate-pair" && (s.nominated || s.state === "succeeded") && s.currentRoundTripTime !== undefined) par = s;
    else if (s.type === "codec") codecs[s.id] = s;
    else if (s.type === "local-candidate") locais[s.id] = s;
    else if (s.type === "remote-candidate") remotos[s.id] = s;
  });
  const agora = performance.now();
  if (inbound) {
    if (ultimaStats) {
      const dt = (agora - ultimaStats.t) / 1000;
      metricas.kbps = Math.round(((inbound.bytesReceived - ultimaStats.bytes) * 8) / dt / 1000);
      metricas.fps = inbound.framesPerSecond !== undefined ? Math.round(inbound.framesPerSecond) : Math.round((inbound.framesDecoded - ultimaStats.frames) / dt);
      const dr = inbound.packetsReceived - ultimaStats.recv, dl = inbound.packetsLost - ultimaStats.lost;
      metricas.perda = dr + dl > 0 ? (dl / (dr + dl)) * 100 : 0;
    }
    ultimaStats = { t: agora, bytes: inbound.bytesReceived, frames: inbound.framesDecoded, recv: inbound.packetsReceived, lost: inbound.packetsLost };
    metricas.largura = inbound.frameWidth; metricas.altura = inbound.frameHeight;
    $("s-jitter").textContent = inbound.jitter !== undefined ? (inbound.jitter * 1000).toFixed(1) + " ms" : "-";
    if (inbound.jitterBufferDelay && inbound.jitterBufferEmittedCount)
      $("s-buf").textContent = ((inbound.jitterBufferDelay / inbound.jitterBufferEmittedCount) * 1000).toFixed(0) + " ms";
    const cod = codecs[inbound.codecId]; if (cod) { metricas.codec = cod.mimeType; $("s-codec").textContent = cod.mimeType; }
  }
  if (par) {
    metricas.rttIce = Math.round(par.currentRoundTripTime * 1000);
    const l = locais[par.localCandidateId], r = remotos[par.remoteCandidateId];
    if (l && r) { metricas.rota = `${l.candidateType}/${r.candidateType}`; $("s-rota").textContent = metricas.rota; }
  }
  $("s-kbps").textContent = metricas.kbps === null ? "-" : metricas.kbps + " kbps";
  $("s-fps").textContent = metricas.fps === null ? "-" : metricas.fps + " fps";
  $("s-rtt").textContent = metricas.rttIce === null ? "-" : metricas.rttIce + " ms";
  $("s-rtt-dc").textContent = metricas.rttCanal === null ? "-" : metricas.rttCanal.toFixed(1) + " ms";
  $("s-perda").textContent = metricas.perda === null ? "-" : metricas.perda.toFixed(2) + " %";
  $("s-res").textContent = metricas.largura ? `${metricas.largura}x${metricas.altura}` : "-";
}

el.conectar.addEventListener("click", conectar);
el.desconectar.addEventListener("click", () => desconectar(false));
const salaDaUrl = codigoDaUrl(location.hash, location.search);
if (salaDaUrl) el.sala.value = salaDaUrl;
if (new URLSearchParams(location.search).get("auto") === "1" && salaDaUrl) conectar();
