// Package protocolo define a Published Language do E0: mensagens do DataChannel
// "entrada" e da sinalizacao. Regras puras, sem rede, sem Windows, sem cgo.
package protocolo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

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
	TamanhoMax   = 512 // bytes por mensagem de entrada
	CanalEntrada = "entrada"
)

// Mensagem e o formato unico do DataChannel. Campos nao usados ficam zerados.
type Mensagem struct {
	T  string  `json:"t"`
	X  float64 `json:"x,omitempty"`  // 0..1 relativo ao monitor capturado
	Y  float64 `json:"y,omitempty"`  // 0..1
	B  int     `json:"b,omitempty"`  // botao (padrao JS: 0 esq, 1 meio, 2 dir, 3 voltar, 4 avancar)
	DX float64 `json:"dx,omitempty"` // rolagem horizontal (valor bruto do navegador)
	DY float64 `json:"dy,omitempty"` // rolagem vertical (valor bruto do navegador)
	DM int     `json:"dm,omitempty"` // deltaMode do navegador: 0 pixel, 1 linha, 2 pagina
	C  string  `json:"c,omitempty"`  // KeyboardEvent.code
	TS float64 `json:"ts,omitempty"` // marca de tempo do ping, devolvida no pong
}

var (
	ErrTamanho = errors.New("mensagem maior que o limite")
	ErrTipo    = errors.New("tipo de mensagem desconhecido")
	ErrNumero  = errors.New("numero invalido (NaN ou infinito)")
	ErrBotao   = errors.New("botao de mouse invalido")
	ErrTecla   = errors.New("tecla desconhecida")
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

// Limitar01 restringe v ao intervalo [0, 1].
func Limitar01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// --- Sinalizacao (WebSocket) ---

// Tipos de mensagem de sinalizacao. O servidor so repassa oferta, resposta e
// candidato; "par" e gerado pelo proprio servidor.
const (
	SinalOferta     = "oferta"
	SinalResposta   = "resposta"
	SinalCandidato  = "candidato"
	SinalPar        = "par" // {"tipo":"par","presente":true|false}
	SinalTamanhoMax = 64 * 1024
)

// Sinal e o envelope minimo; o conteudo (SDP, candidato ICE) segue opaco.
type Sinal struct {
	Tipo      string          `json:"tipo"`
	SDP       string          `json:"sdp,omitempty"`
	Candidato json.RawMessage `json:"candidato,omitempty"`
	Presente  *bool           `json:"presente,omitempty"`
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
