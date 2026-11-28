// Impressao digital DTLS (a=fingerprint) do SDP. DOMINIO PURO.
// A7: QUALQUER linha a=fingerprint fora do formato exato "a=fingerprint:sha-256 XX:...:XX" (32 pares) faz o
// parser recusar (null). Todas as linhas validas precisam ser iguais e ao menos uma tem de existir.
// Igual a protocolo.ImpressaoDoSDP (Go) e a impressaoDoSdp de pagina/regras.js.

const LINHA = /^a=fingerprint:sha-256 (([0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2})$/i;

/** Devolve "sha-256 AA:BB:..." (algoritmo em minusculas, hex em maiusculas) ou null. */
export function impressaoDoSdp(sdp) {
  if (typeof sdp !== "string") return null;
  let achada = null;
  for (const bruta of sdp.split("\n")) {
    const linha = bruta.endsWith("\r") ? bruta.slice(0, -1) : bruta;
    if (!linha.trimStart().startsWith("a=fingerprint:")) continue;
    const m = LINHA.exec(linha);
    if (!m) return null; // fora do formato: recusa o SDP inteiro
    const v = `sha-256 ${m[1].toUpperCase()}`;
    if (achada !== null && achada !== v) return null;
    achada = v;
  }
  return achada;
}
