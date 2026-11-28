// Limite de taxa simples por chave (IP) em janela fixa. DOMINIO PURO (o relogio vem de fora).
// A10: o estado e exportavel/importavel para o Durable Object guarda-lo no storage e o limite sobreviver a
// hibernacao e a descarte do objeto. Entradas vencidas somem em exportar().

export class LimiteTaxa {
  constructor(max, janelaMs, tetoChaves = 256) {
    this.max = max;
    this.janelaMs = janelaMs;
    this.tetoChaves = tetoChaves;
    this.mapa = new Map();
  }

  /** true = pode seguir; false = estourou. Cada chamada conta uma tentativa. */
  permitir(chave, agoraMs) {
    if (this.mapa.size >= this.tetoChaves) this.limpar(agoraMs);
    const e = this.mapa.get(chave);
    if (!e || agoraMs - e.inicio >= this.janelaMs) {
      this.mapa.set(chave, { inicio: agoraMs, n: 1 });
      return true;
    }
    e.n += 1;
    return e.n <= this.max;
  }

  limpar(agoraMs) {
    for (const [k, e] of this.mapa) if (agoraMs - e.inicio >= this.janelaMs) this.mapa.delete(k);
    if (this.mapa.size >= this.tetoChaves) this.mapa.clear(); // sob ataque amplo: recomeca (so o limite relaxa, nunca a checagem do ticket)
  }

  /** Objeto simples {chave: [inicio, n]} so com janelas ainda abertas. */
  exportar(agoraMs) {
    this.limpar(agoraMs);
    const o = {};
    for (const [k, e] of this.mapa) o[k] = [e.inicio, e.n];
    return o;
  }

  importar(o, agoraMs) {
    this.mapa.clear();
    if (!o || typeof o !== "object") return;
    for (const [k, v] of Object.entries(o)) {
      if (Array.isArray(v) && Number.isFinite(v[0]) && Number.isFinite(v[1]) && agoraMs - v[0] < this.janelaMs) {
        this.mapa.set(k, { inicio: v[0], n: v[1] });
      }
    }
  }
}
