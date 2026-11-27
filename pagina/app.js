"use strict";
// ReiPair Remoto E0 - pagina do tecnico. Conecta na sala, recebe o video do
// agente e envia mouse/teclado pelo DataChannel "entrada" (coordenadas 0..1).

const STUN = [{ urls: "stun:stun.l.google.com:19302" }];
const $ = (id) => document.getElementById(id);
const el = { sala: $("sala"), conectar: $("conectar"), desconectar: $("desconectar"), estado: $("estado"),
  video: $("video"), tela: $("tela"), enviar: $("enviarEntrada") };

let ws = null, pc = null, canal = null, timerStats = null, timerPing = null;
let tConectar = 0, ultimaStats = null, rttCanal = null;
const teclasBaixas = new Set();
const metricas = { kbps: null, fps: null, rttIce: null, rttCanal: null, perda: null, primeiraImagemMs: null, rota: null, largura: null, altura: null, codec: null };
window.__e0 = { metricas, enviarMsg: (m) => enviar(m), estado: () => el.estado.textContent };

function mostrarEstado(t) { el.estado.textContent = t; }

// --- Regras puras (paridade com protocolo/coordenadas.go) ---
function normalizarNoVideo(cx, cy, elemW, elemH, videoW, videoH) {
  if (!(elemW > 0 && elemH > 0 && videoW > 0 && videoH > 0)) return null;
  const escala = Math.min(elemW / videoW, elemH / videoH);
  const cw = videoW * escala, ch = videoH * escala;
  const ox = (elemW - cw) / 2, oy = (elemH - ch) / 2;
  const x = (cx - ox) / cw, y = (cy - oy) / ch;
  if (x < 0 || x > 1 || y < 0 || y > 1) return null;
  return { x, y };
}

// --- Conexao ---
function conectar() {
  const sala = el.sala.value.trim();
  if (!/^[A-Za-z0-9-]{4,32}$/.test(sala)) { mostrarEstado("codigo de sala invalido (4 a 32: letras, numeros, hifen)"); return; }
  desconectar(true);
  tConectar = performance.now();
  metricas.primeiraImagemMs = null;
  $("s-primeira").textContent = "-";
  el.conectar.disabled = true; el.desconectar.disabled = false;
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  ws = new WebSocket(`${proto}//${location.host}/ws?sala=${encodeURIComponent(sala)}&papel=tecnico`);
  ws.onopen = () => mostrarEstado("sinalizacao conectada, aguardando agente...");
  ws.onclose = () => { if (ws) mostrarEstado("sinalizacao encerrada"); };
  ws.onmessage = async (ev) => {
    const m = JSON.parse(ev.data);
    try {
      if (m.tipo === "par") {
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
    try { const m = JSON.parse(ev.data); if (m.t === "pong") { rttCanal = performance.now() - m.ts; metricas.rttCanal = rttCanal; } } catch (_) {}
  };
  pc.onicecandidate = (ev) => {
    if (ev.candidate && ws && ws.readyState === 1) ws.send(JSON.stringify({ tipo: "candidato", candidato: ev.candidate.toJSON() }));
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
  ws.send(JSON.stringify({ tipo: "oferta", sdp: oferta.sdp }));
  iniciarStats();
}

function desconectar(silencioso) {
  pararPing(); pararStats();
  const w = ws; ws = null; if (w) w.close();
  if (pc) { pc.close(); pc = null; }
  canal = null; el.video.srcObject = null; teclasBaixas.clear();
  el.conectar.disabled = false; el.desconectar.disabled = true;
  if (!silencioso) mostrarEstado("desconectado");
}

// --- Entrada ---
function enviar(m) {
  if (canal && canal.readyState === "open") canal.send(JSON.stringify(m));
}
function entradaAtiva() { return el.enviar.checked && canal && canal.readyState === "open"; }

function pontoNoVideo(ev) {
  const r = el.video.getBoundingClientRect();
  return normalizarNoVideo(ev.clientX - r.left, ev.clientY - r.top, r.width, r.height, el.video.videoWidth, el.video.videoHeight);
}

let movPendente = null, rafAgendado = false;
el.tela.addEventListener("pointermove", (ev) => {
  if (!entradaAtiva()) return;
  const p = pontoNoVideo(ev); if (!p) return;
  movPendente = p;
  if (!rafAgendado) { rafAgendado = true; requestAnimationFrame(() => { rafAgendado = false; if (movPendente) { enviar({ t: "mm", x: movPendente.x, y: movPendente.y }); movPendente = null; } }); }
});
el.tela.addEventListener("pointerdown", (ev) => {
  el.tela.focus();
  if (!entradaAtiva()) return;
  const p = pontoNoVideo(ev); if (!p) return;
  ev.preventDefault();
  enviar({ t: "md", b: ev.button, x: p.x, y: p.y });
});
el.tela.addEventListener("pointerup", (ev) => {
  if (!entradaAtiva()) return;
  const p = pontoNoVideo(ev) || { x: 0.5, y: 0.5 };
  ev.preventDefault();
  enviar({ t: "mu", b: ev.button, x: p.x, y: p.y });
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
  if (!entradaAtiva()) return;
  ev.preventDefault();
  teclasBaixas.delete(ev.code);
  enviar({ t: "ku", c: ev.code });
});
el.tela.addEventListener("blur", () => {
  for (const c of teclasBaixas) enviar({ t: "ku", c });
  teclasBaixas.clear();
});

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
const q = new URLSearchParams(location.search);
if (q.get("sala")) { el.sala.value = q.get("sala"); }
if (q.get("auto") === "1") conectar();
