// Package entrada traduz mensagens do DataChannel em chamadas a um Injetor.
// A regra (coordenadas, teclas presas, liberar tudo ao fechar) e pura e
// testada com um Injetor falso; o Injetor real (SendInput) fica na borda.
package entrada

import (
	"sync"

	"github.com/reipair/reipair-remoto/e0/protocolo"
)

// Injetor e a porta para o sistema operacional.
type Injetor interface {
	// MoverAbsoluto recebe coordenadas 0..65535 sobre a area de trabalho virtual.
	MoverAbsoluto(ax, ay int32)
	// BotaoMouse: b segue o padrao JS (0 esq, 1 meio, 2 dir, 3 voltar, 4 avancar).
	BotaoMouse(b int, baixo bool)
	// Rolar em unidades WHEEL_DELTA (120 por clique).
	Rolar(horizontal bool, delta int32)
	Tecla(t protocolo.Tecla, baixo bool)
}

// Geometria descreve o monitor capturado e a area de trabalho virtual.
type Geometria struct {
	Monitor protocolo.Retangulo
	Virtual protocolo.Retangulo
}

// Despachante aplica mensagens validadas no Injetor e lembra o que esta
// pressionado para poder soltar tudo se o canal cair.
type Despachante struct {
	mu     sync.Mutex
	inj    Injetor
	geo    Geometria
	teclas map[string]protocolo.Tecla
	botoes map[int]bool
}

func NovoDespachante(inj Injetor, geo Geometria) *Despachante {
	return &Despachante{inj: inj, geo: geo, teclas: map[string]protocolo.Tecla{}, botoes: map[int]bool{}}
}

func (d *Despachante) mover(x, y float64) {
	px, py := protocolo.PixelNaTela(x, y, d.geo.Monitor)
	ax, ay := protocolo.AbsolutoVirtual(px, py, d.geo.Virtual)
	d.inj.MoverAbsoluto(ax, ay)
}

// Tratar executa uma mensagem ja validada por protocolo.Decodificar.
func (d *Despachante) Tratar(m protocolo.Mensagem) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch m.T {
	case protocolo.MouseMover:
		d.mover(m.X, m.Y)
	case protocolo.MouseBaixo:
		d.mover(m.X, m.Y)
		d.botoes[m.B] = true
		d.inj.BotaoMouse(m.B, true)
	case protocolo.MouseCima:
		d.mover(m.X, m.Y)
		delete(d.botoes, m.B)
		d.inj.BotaoMouse(m.B, false)
	case protocolo.Rolagem:
		if v := protocolo.RolagemWindows(m.DY, m.DM, true); v != 0 {
			d.inj.Rolar(false, v)
		}
		if h := protocolo.RolagemWindows(m.DX, m.DM, false); h != 0 {
			d.inj.Rolar(true, h)
		}
	case protocolo.TeclaBaixo:
		if t, ok := protocolo.BuscarTecla(m.C); ok {
			d.teclas[m.C] = t
			d.inj.Tecla(t, true)
		}
	case protocolo.TeclaCima:
		if t, ok := protocolo.BuscarTecla(m.C); ok {
			delete(d.teclas, m.C)
			d.inj.Tecla(t, false)
		}
	}
}

// LiberarTudo solta teclas e botoes ainda pressionados (canal fechado, queda de
// rede). Evita Shift ou botao do mouse "presos" no computador remoto.
func (d *Despachante) LiberarTudo() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for code, t := range d.teclas {
		d.inj.Tecla(t, false)
		delete(d.teclas, code)
	}
	for b := range d.botoes {
		d.inj.BotaoMouse(b, false)
		delete(d.botoes, b)
	}
}
