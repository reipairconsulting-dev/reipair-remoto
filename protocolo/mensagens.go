// Package protocolo define a Published Language do E0: mensagens do DataChannel
// "entrada" e da sinalizacao. Regras puras, sem rede, sem Windows, sem cgo.
package protocolo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Versao e a versao do envelope do protocolo (sinalizacao e DataChannel). Toda
// mensagem carrega "v"; versao desconhecida e recusada (ErrVersao) para que
// agente e tecnico de geracoes diferentes nao interpretem campos de forma
// diferente (A1).
const Versao = 1

// Tipos de mensagem do DataChannel "entrada".
const (
	MouseMover   = "mm" // x, y
	MouseBaixo   = "md" // b, x, y
	MouseCima    = "mu" // b, x, y
	Rolagem      = "wh" // dx, dy, dm
	TeclaBaixo   = "kd" // c
	TeclaCima    = "ku" // c
	Ping         = "ping"
	Pong         = "pong"
	SASRevelar   = "sas"      // agente -> tecnico, ja sobre o DTLS: n = nonce do compromisso (A1)
	Liberado     = "liberado" // agente -> tecnico: o dono confirmou o codigo; video e entrada liberados (A2)
	TamanhoMax   = 512        // bytes por mensagem de entrada
	CanalEntrada = "entrada"
)

// Mensagem e o formato unico do DataChannel. Campos nao usados ficam zerados.
type Mensagem struct {
	V  int     `json:"v"` // versao do envelope (Versao)
	T  string  `json:"t"`
	X  float64 `json:"x,omitempty"`  // 0..1 relativo ao monitor capturado
	Y  float64 `json:"y,omitempty"`  // 0..1
	B  int     `json:"b,omitempty"`  // botao (padrao JS: 0 esq, 1 meio, 2 dir, 3 voltar, 4 avancar)
	DX float64 `json:"dx,omitempty"` // rolagem horizontal (valor bruto do navegador)
	DY float64 `json:"dy,omitempty"` // rolagem vertical (valor bruto do navegador)
	DM int     `json:"dm,omitempty"` // deltaMode do navegador: 0 pixel, 1 linha, 2 pagina
	C  string  `json:"c,omitempty"`  // KeyboardEvent.code
	TS float64 `json:"ts,omitempty"` // marca de tempo do ping, devolvida no pong
	N  string  `json:"n,omitempty"`  // nonce (hex) revelado pelo agente na mensagem "sas"
}

var (
	ErrTamanho = errors.New("mensagem maior que o limite")
	ErrTipo    = errors.New("tipo de mensagem desconhecido")
	ErrNumero  = errors.New("numero invalido (NaN ou infinito)")
	ErrBotao   = errors.New("botao de mouse invalido")
	ErrTecla   = errors.New("tecla desconhecida")
	ErrVersao  = errors.New("versao do protocolo desconhecida")
)

// Decodificar le e valida uma mensagem do DataChannel. Coordenadas fora de 0..1
// sao limitadas (clamp); valores nao finitos sao recusados.
func Decodificar(dados []byte) (Mensagem, error) {
	var m Mensagem
	if len(dados) > TamanhoMax {
		return m, ErrTamanho
	}
	if err := json.Unmarshal(dados, &m); err != nil {
		return m, fmt.Errorf("json invalido: %w", err)
	}
	if m.V != Versao {
		return m, ErrVersao
	}
	for _, v := range []float64{m.X, m.Y, m.DX, m.DY, m.TS} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return m, ErrNumero
		}
	}
	switch m.T {
	case MouseMover:
		m.X, m.Y = Limitar01(m.X), Limitar01(m.Y)
	case MouseBaixo, MouseCima:
		if m.B < 0 || m.B > 4 {
			return m, ErrBotao
		}
		m.X, m.Y = Limitar01(m.X), Limitar01(m.Y)
	case Rolagem:
		if m.DM < 0 || m.DM > 2 {
			m.DM = 0
		}
	case TeclaBaixo, TeclaCima:
		if _, ok := BuscarTecla(m.C); !ok {
			return m, ErrTecla
		}
	case Ping:
	default:
		return m, ErrTipo
	}
	return m, nil
}

// --- Sinalizacao (WebSocket) ---

// Tipos de mensagem de sinalizacao. O servidor so repassa oferta, resposta e
// candidato; "par" e "erro" sao gerados pelo proprio servidor e "entrar" e a
// primeira mensagem de todo cliente (o codigo da sala viaja ali, nunca na URL,
// para nao cair em log de proxy ou de servidor).
const (
	SinalEntrar     = "entrar" // {"v":1,"tipo":"entrar","sala":"CODIGO"}
	SinalOferta     = "oferta"
	SinalResposta   = "resposta"
	SinalCandidato  = "candidato"
	SinalPar        = "par"  // {"v":1,"tipo":"par","presente":true|false}
	SinalErro       = "erro" // {"v":1,"tipo":"erro","motivo":"..."}; motivo sempre generico
	SinalTamanhoMax = 64 * 1024

	// MotivoRecusa e a unica mensagem de recusa: igual para codigo invalido,
	// papel ocupado e excesso de tentativas, para nao revelar se a sala existe.
	MotivoRecusa = "entrada recusada"

	// SalaMinimaPadrao e o tamanho minimo do codigo de sala que os servidores
	// aceitam por padrao (codigo aleatorio de 24 caracteres do agente).
	SalaMinimaPadrao = 16
)

// Sinal e o envelope minimo; o conteudo (SDP, candidato ICE) segue opaco.
type Sinal struct {
	V           int             `json:"v"`
	Tipo        string          `json:"tipo"`
	Sala        string          `json:"sala,omitempty"`   // so no sinal Go de laboratorio
	Ticket      string          `json:"ticket,omitempty"` // ticket rr1 (Worker de sinalizacao); nunca vai na URL
	SDP         string          `json:"sdp,omitempty"`
	Candidato   json.RawMessage `json:"candidato,omitempty"`
	Presente    *bool           `json:"presente,omitempty"`
	Motivo      string          `json:"motivo,omitempty"`
	Compromisso string          `json:"compromisso,omitempty"` // na resposta do agente: H(nonce) (A1)
}

// NovoSinal cria um envelope ja na versao atual.
func NovoSinal(tipo string) Sinal { return Sinal{V: Versao, Tipo: tipo} }

// DecodificarSinal le um envelope de sinalizacao e recusa tamanho excessivo,
// JSON invalido e versao desconhecida.
func DecodificarSinal(dados []byte) (Sinal, error) {
	var s Sinal
	if len(dados) > SinalTamanhoMax {
		return s, ErrTamanho
	}
	if err := json.Unmarshal(dados, &s); err != nil {
		return s, fmt.Errorf("json invalido: %w", err)
	}
	if s.V != Versao {
		return s, ErrVersao
	}
	return s, nil
}

// TipoRepassavel diz se o servidor de sinalizacao pode repassar este tipo.
func TipoRepassavel(tipo string) bool {
	switch tipo {
	case SinalOferta, SinalResposta, SinalCandidato:
		return true
	}
	return false
}

// CodigoSalaValido aceita 4 a 32 caracteres de [A-Za-z0-9-].
func CodigoSalaValido(s string) bool {
	if len(s) < 4 || len(s) > 32 {
		return false
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// CodigoSalaForte aceita o codigo valido com pelo menos minimo caracteres.
func CodigoSalaForte(s string, minimo int) bool {
	return CodigoSalaValido(s) && len(s) >= minimo
}
