// Package entrada traduz mensagens do DataChannel em chamadas a um Injetor.
// A regra (coordenadas, teclas presas, liberar tudo ao fechar) e pura e
// testada com um Injetor falso; o Injetor real (SendInput) fica na borda.
package entrada

import (
	"sync"

	"github.com/reipair/reipair-remoto/protocolo"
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
	Monitor Retangulo
	Virtual Retangulo
}

// Despachante aplica mensagens validadas no Injetor e lembra o que esta
// pressionado para poder soltar tudo se o canal cair.
//
// Depois de LiberarTudo o despachante fica "fechado": Tratar ignora tudo (um
// evento que chegue atrasado do DataChannel nao pode apertar tecla de novo
// depois de soltarmos tudo). Reabrir volta a aceitar (a conexao se recuperou);
// Encerrar e definitivo (a sessao acabou).
type Despachante struct {
	mu        sync.Mutex
	inj       Injetor
	geo       Geometria
	teclas    map[string]protocolo.Tecla
	botoes    map[int]bool
	fechado   bool
	encerrado bool
}

func NovoDespachante(inj Injetor, geo Geometria) *Despachante {
	return &Despachante{inj: inj, geo: geo, teclas: map[string]protocolo.Tecla{}, botoes: map[int]bool{}}
}

// AtualizarGeometria troca o monitor e a area virtual (mudanca de resolucao ou
// de monitores durante a sessao). Seguro para chamar de outra goroutine.
func (d *Despachante) AtualizarGeometria(g Geometria) {
	d.mu.Lock()
	d.geo = g
	d.mu.Unlock()
}

func (d *Despachante) mover(x, y float64) {
	px, py := PixelNaTela(x, y, d.geo.Monitor)
	ax, ay := AbsolutoVirtual(px, py, d.geo.Virtual)
	d.inj.MoverAbsoluto(ax, ay)
}

// Tratar executa uma mensagem ja validada por protocolo.Decodificar.
func (d *Despachante) Tratar(m protocolo.Mensagem) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fechado {
		return
	}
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
		if v := RolagemWindows(m.DY, m.DM, true); v != 0 {
			d.inj.Rolar(false, v)
		}
		if h := RolagemWindows(m.DX, m.DM, false); h != 0 {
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
// rede) e passa a ignorar mensagens ate Reabrir. Evita Shift ou botao do mouse
// "presos" no computador remoto.
func (d *Despachante) LiberarTudo() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fechado = true
	d.soltar()
}

// Reabrir volta a aceitar mensagens depois de uma queda recuperada. Nao tem
// efeito depois de Encerrar.
func (d *Despachante) Reabrir() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.encerrado {
		d.fechado = false
	}
}

// Encerrar solta tudo e nunca mais aceita mensagens (fim da sessao).
func (d *Despachante) Encerrar() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fechado, d.encerrado = true, true
	d.soltar()
}

func (d *Despachante) soltar() {
	for code, t := range d.teclas {
		d.inj.Tecla(t, false)
		delete(d.teclas, code)
	}
	for b := range d.botoes {
		d.inj.BotaoMouse(b, false)
		delete(d.botoes, b)
	}
}
