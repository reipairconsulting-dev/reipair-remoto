"use strict";
// ReiPair Remoto E0 - pagina do tecnico. Conecta na sala, recebe o video do
// agente e envia mouse/teclado pelo DataChannel "entrada" (coordenadas 0..1).
// O ticket rr1 vai no cabecalho Sec-WebSocket-Protocol (A5), nunca na URL. O sid (que nao e segredo) vai na URL
// para escolher a sala. So no laboratorio com o sinal Go vale o codigo de sala (primeira mensagem "entrar").
// A1/A2: o codigo de verificacao so aparece depois que o agente revela o nonce pelo DataChannel e o compromisso
// da resposta confere; a entrada so e enviada depois do "liberado" do agente (o dono confirmou o codigo).

const { normalizarNoVideo, codigoSalaValido, codigoDaUrl, interpretar, envelope, ticketValido, sidDoTicket, impressaoDoSdp, codigoConfirmado, subprotocolos } = window.RegrasRemoto;
const STUN = [{ urls: "stun:stun.l.google.com:19302" }];
const $ = (id) => document.getElementById(id);
const el = { sala: $("sala"), conectar: $("conectar"), desconectar: $("desconectar"), estado: $("estado"),
  video: $("video"), tela: $("tela"), enviar: $("enviarEntrada"), telaSegura: $("telaSegura") };

let sidAtual = "", modoTicket = false, impTecnico = null, impAgente = null, compromissoAtual = null, liberado = false, certAtual = null;
let ws = null, pc = null, canal = null, timerStats = null, timerPing = null;
let tConectar = 0, ultimaStats = null, rttCanal = null;
const teclasBaixas = new Set();
const botoesBaixos = new Map(); // botao -> pointerId
let ultimoPonto = { x: 0.5, y: 0.5 };
const metricas = { kbps: null, fps: null, rttIce: null, rttCanal: null, perda: null, primeiraImagemMs: null, rota: null, largura: null, altura: null, codec: null };
window.__e0 = { metricas, estado: () => el.estado.textContent };

function mostrarEstado(t) { el.estado.textContent = t; }
// Tela segura do Windows (programa 0.6.0): UAC, "Seguranca do Windows" (Windows Hello/senha salva), Ctrl+Alt+Del e bloqueio.
const TEXTO_TELA_SEGURA = {
  seguro_ajudante: "Janela de seguranca do Windows aberta: o ajudante do servico esta mostrando e controlando esta tela.",
  seguro_sem_acesso: "Janela de seguranca do Windows aberta no computador (permissao de administrador, senha salva ou bloqueio). Sem o ajudante do servico o video fica parado ate alguem resolver la.",
  seguro_bloqueado: "O computador esta BLOQUEADO (Win+L). Seu mouse e teclado ficam pausados ate o dono desbloquear; o video continua.",
  captura_falhando: "A captura da tela esta falhando agora (janela protegida ou troca de tela). O video volta sozinho.",
};
function mostrarTelaSegura(est) {
  const t = TEXTO_TELA_SEGURA[est] || "";
  el.telaSegura.textContent = t;
  el.telaSegura.hidden = t === "";
}

// --- Conexao ---
function enviarWS(obj) {
  if (ws && ws.readyState === 1) ws.send(envelope(obj));
}

async function conectar() {
  const segredo = el.sala.value.trim();
  const comTicket = ticketValido(segredo);
  const sid = comTicket ? sidDoTicket(segredo) : "";
  if (comTicket && !sid) { mostrarEstado("ticket ilegivel: gere outro"); return; }
  if (!comTicket && !codigoSalaValido(segredo)) { mostrarEstado("cole o ticket rr1 (ou o codigo de sala do laboratorio)"); return; }
  desconectar(true);
  modoTicket = comTicket; sidAtual = sid; impTecnico = null;
  $("verificacao").hidden = true;
  if (comTicket) el.sala.value = ""; // o ticket e de uso unico: nao fica na tela nem no campo
  tConectar = performance.now();
  metricas.primeiraImagemMs = null;
  $("s-primeira").textContent = "-";
  el.conectar.disabled = true; el.desconectar.disabled = false;
  // A3: UM certificado DTLS por conexao de sinalizacao, reaproveitado em todo RTCPeerConnection dela: a impressao
  // no SDP nao muda numa renegociacao e o Worker pode fixa-la.
  const aguardaCert = RTCPeerConnection.generateCertificate({ name: "ECDSA", namedCurve: "P-256" });
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const endereco = `${proto}//${location.host}/ws?papel=tecnico${comTicket ? "&sid=" + sid : ""}`;
  let abriu = false;
  const este = comTicket ? new WebSocket(endereco, subprotocolos(segredo)) : new WebSocket(endereco);
  ws = este;
  este.onopen = async () => {
    if (ws !== este) return;
    abriu = true;
    certAtual = await aguardaCert;
    if (!comTicket) este.send(envelope({ tipo: "entrar", sala: segredo })); // laboratorio: o codigo viaja aqui, fora da URL
    mostrarEstado("sinalizacao conectada, aguardando agente...");
  };
  este.onclose = () => {
    if (ws !== este) return;
    mostrarEstado(abriu ? "sinalizacao encerrada" : "entrada recusada: ticket invalido, vencido ou ja usado (gere outro), ou ja ha um tecnico nesta sessao");
    el.conectar.disabled = false;
  };
  este.onmessage = async (ev) => {
    if (ws !== este) return;
    const m = interpretar(ev.data); // JSON invalido ou versao desconhecida: ignora
    if (!m) return;
    try {
      if (m.tipo === "erro") {
        mostrarEstado("entrada recusada: ticket invalido, vencido ou ja usado (gere outro), ou ja ha um tecnico nesta sessao");
        desconectar(true);
      } else if (m.tipo === "par") {
        if (m.presente) await iniciarOferta(); else mostrarEstado("aguardando agente...");
      } else if (m.tipo === "resposta" && pc) {
        if (modoTicket) { // S2/A1: impressao DTLS valida e compromisso H(nonce) na resposta; o codigo so sai depois do nonce
          impAgente = impressaoDoSdp(m.sdp);
          compromissoAtual = m.compromisso;
          if (!impAgente || !impTecnico || !/^[0-9a-f]{64}$/.test(compromissoAtual || "")) {
            mostrarEstado("resposta sem impressao DTLS ou compromisso valido: conexao recusada"); desconectar(true); return;
          }
        }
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
  liberado = false; impAgente = null; compromissoAtual = null;
  $("verificacao").hidden = true;
  pc = new RTCPeerConnection(certAtual ? { iceServers: STUN, certificates: [certAtual] } : { iceServers: STUN });
  pc.addTransceiver("video", { direction: "recvonly" });
  canal = pc.createDataChannel("entrada", { ordered: true });
  canal.onopen = () => { mostrarEstado("conectado"); iniciarPing(); };
  canal.onclose = () => { pararPing(); };
  canal.onmessage = (ev) => {
    const m = interpretar(ev.data);
    if (!m) return;
    if (m.t === "pong") { rttCanal = performance.now() - m.ts; metricas.rttCanal = rttCanal; }
    else if (m.t === "tela_segura") mostrarTelaSegura(m.est);
    else if (modoTicket && m.t === "sas") tratarNonce(m.n);
    else if (modoTicket && m.t === "liberado" && $("verificacao").hidden === false) { liberado = true; mostrarEstado("conectado: liberado pelo cliente"); }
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
  impTecnico = impressaoDoSdp(oferta.sdp);
  enviarWS({ tipo: "oferta", sdp: oferta.sdp });
  iniciarStats();
}

// A1: so mostra o codigo se H(nonce) confere com o compromisso que veio na resposta (antes do DTLS).
async function tratarNonce(nonce) {
  const codigo = await codigoConfirmado(sidAtual, impTecnico, impAgente, nonce, compromissoAtual);
  if (codigo === null) { mostrarEstado("o nonce nao confere com o compromisso: sessao encerrada (possivel interceptacao)"); desconectar(true); return; }
  $("codigo-verificacao").textContent = codigo;
  $("verificacao").hidden = false;
  mostrarEstado("leia o codigo ao cliente; a entrada so libera depois que ele confirmar");
}

function desconectar(silencioso) {
  liberado = false;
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
// A2: no modo ticket a entrada so sai depois do "liberado" do agente (o dono confirmou o codigo).
function entradaAtiva() { return el.enviar.checked && canal && canal.readyState === "open" && (!modoTicket || liberado); }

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
// Codigo de sala do laboratorio pode vir no fragmento (#sala=); o ticket so e colado a mao.
const salaDaUrl = codigoDaUrl(location.hash, location.search);
if (salaDaUrl) el.sala.value = salaDaUrl;
if (new URLSearchParams(location.search).get("auto") === "1" && salaDaUrl) conectar();
