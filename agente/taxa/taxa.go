// Package taxa decide a taxa de bits alvo do codificador conforme o uso da tela
// e a perda de rede. Regra pura (sem relogio, sem rede): quem chama entrega uma
// amostra por janela (1 s) e aplica o valor devolvido.
package taxa

// Perfil descreve o tipo de uso detectado.
type Perfil int

const (
	Ocioso     Perfil = iota // tela praticamente parada
	Escritorio               // janelas, texto, rolagem
	Video                    // tela inteira mudando (video, jogo, animacao)
)

func (p Perfil) String() string {
	switch p {
	case Ocioso:
		return "ocioso"
	case Escritorio:
		return "escritorio"
	}
	return "video"
}

// Amostra resume uma janela de medicao.
type Amostra struct {
	Atividade float64 // fracao dos quadros possiveis em que a tela mudou (0 a 1)
	Perda     float64 // fracao de pacotes perdidos informada pelo navegador (0 a 1)
}

// Config define os tetos. MaxKbps e o teto escolhido pelo operador.
type Config struct {
	MaxKbps        int
	OciosoKbps     int // teto no perfil ocioso (padrao 400)
	EscritorioKbps int // teto no perfil escritorio (padrao 1200)
	MinKbps        int // piso mesmo com perda (padrao 250)
}

// Controlador mantem histerese: sobe rapido, desce devagar.
type Controlador struct {
	cfg       Config
	perfil    Perfil
	candidato Perfil
	contagem  int
	teto      float64 // teto por perda (cresce de volta ate MaxKbps)
	limpas    int     // janelas seguidas sem perda
	alvoAtual int
}

func Novo(cfg Config) *Controlador {
	if cfg.OciosoKbps <= 0 {
		cfg.OciosoKbps = 400
	}
	if cfg.EscritorioKbps <= 0 {
		cfg.EscritorioKbps = 1200
	}
	if cfg.MinKbps <= 0 {
		cfg.MinKbps = 250
	}
	c := &Controlador{cfg: cfg, perfil: Escritorio, candidato: Escritorio, teto: float64(cfg.MaxKbps)}
	c.alvoAtual = c.calcular()
	return c
}

func classificar(atividade float64) Perfil {
	switch {
	case atividade < 0.10:
		return Ocioso
	case atividade < 0.70:
		return Escritorio
	}
	return Video
}

func (c *Controlador) calcular() int {
	alvo := c.cfg.MaxKbps
	switch c.perfil {
	case Ocioso:
		alvo = min(alvo, c.cfg.OciosoKbps)
	case Escritorio:
		alvo = min(alvo, c.cfg.EscritorioKbps)
	}
	alvo = min(alvo, int(c.teto))
	return max(alvo, min(c.cfg.MinKbps, c.cfg.MaxKbps))
}

// Atualizar recebe a amostra da janela e devolve o alvo e se ele mudou.
func (c *Controlador) Atualizar(a Amostra) (kbps int, mudou bool) {
	// Perfil: subir (mais atividade) vale na hora; descer exige 3 janelas.
	novo := classificar(a.Atividade)
	switch {
	case novo > c.perfil:
		c.perfil, c.candidato, c.contagem = novo, novo, 0
	case novo < c.perfil:
		if c.candidato == novo {
			c.contagem++
		} else {
			c.candidato, c.contagem = novo, 1
		}
		if c.contagem >= 3 {
			c.perfil, c.contagem = novo, 0
		}
	default:
		c.candidato, c.contagem = c.perfil, 0
	}
	// Perda: acima de 5% corta 25% do teto; 5 janelas limpas devolvem 10%.
	if a.Perda > 0.05 {
		c.teto = max(c.teto*0.75, float64(c.cfg.MinKbps))
		c.limpas = 0
	} else if a.Perda < 0.01 {
		c.limpas++
		if c.limpas >= 5 && c.teto < float64(c.cfg.MaxKbps) {
			c.teto = min(c.teto*1.10, float64(c.cfg.MaxKbps))
			c.limpas = 0
		}
	}
	n := c.calcular()
	mudou = n != c.alvoAtual
	c.alvoAtual = n
	return n, mudou
}

func (c *Controlador) Perfil() Perfil { return c.perfil }
