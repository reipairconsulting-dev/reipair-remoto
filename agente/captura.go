package main

import (
	"bytes"
	"errors"
	"image"
	"log"
	"time"

	"github.com/kbinani/screenshot"
)

// errSemQuadro: ainda nao chegou o primeiro quadro (nao e falha).
var errSemQuadro = errors.New("sem quadro ainda")

// errRecriarCaptura: o capturador perdeu a tela (troca de resolucao, bloqueio,
// driver resetado, monitor desligado). Quem captura deve fechar tudo, esperar,
// reler os limites do monitor e recriar capturador e codificador.
var errRecriarCaptura = errors.New("recriar a captura")

// errTrocouDesktop: a area de trabalho de entrada mudou (UAC abriu ou fechou, bloqueio, Ctrl+Alt+Del). A rodada acaba e o supervisor recomeca NA HORA
// (sem a espera crescente dos outros erros) com a fonte certa: captura local ou ajudante do servico.
var errTrocouDesktop = errors.New("a area de trabalho de entrada mudou")

// capturaParada e o "capturador" da tela segura sem ajudante: nao ha o que capturar; espera o tempo pedido e diz "sem quadro" (nao martela BitBlt/DXGI).
type capturaParada struct{}

func (capturaParada) Capturar(espera int) ([]byte, int, bool, bool, error) {
	time.Sleep(time.Duration(min(max(espera, 10), 100)) * time.Millisecond)
	return nil, 0, false, false, errSemQuadro
}
func (capturaParada) Fechar() {}

// Capturador entrega os pixels do monitor. O slice devolvido so vale ate a
// proxima chamada. espera e o tempo maximo (ms) para aguardar um quadro novo;
// mudou diz se a tela mudou desde a chamada anterior (quem sabe dizer sem
// comparar, como o DXGI, evita a comparacao de 8 MB por quadro).
type Capturador interface {
	Capturar(espera int) (pix []byte, stride int, bgra bool, mudou bool, err error)
	Fechar()
}

// comComparacao adapta capturadores que nao sabem se a tela mudou (GDI,
// kbinani): compara com o quadro anterior.
type comComparacao struct {
	Capturador
	anterior []byte
}

func (c *comComparacao) Capturar(espera int) ([]byte, int, bool, bool, error) {
	pix, stride, bgra, _, err := c.Capturador.Capturar(espera)
	if err != nil {
		return nil, 0, false, false, err
	}
	mudou := !bytes.Equal(c.anterior, pix)
	if mudou {
		c.anterior = append(c.anterior[:0], pix...)
	}
	return pix, stride, bgra, mudou, nil
}

// capturaKbinani usa github.com/kbinani/screenshot (MIT): simples e portavel,
// mas aloca a cada quadro e passa por GetDIBits.
type capturaKbinani struct{ bounds image.Rectangle }

func (c capturaKbinani) Capturar(int) ([]byte, int, bool, bool, error) {
	img, err := screenshot.CaptureRect(c.bounds)
	if err != nil {
		return nil, 0, false, false, err
	}
	return img.Pix, img.Stride, false, true, nil
}
func (capturaKbinani) Fechar() {}

func novaCaptura(modo string, bounds image.Rectangle, monitor int) (Capturador, error) {
	switch modo {
	case "dxgi":
		c, err := novaCapturaDXGI(bounds, monitor)
		if err == nil {
			return c, nil
		}
		// R5: sem saida DXGI para este monitor (ou sem DXGI no ambiente, como em
		// sessao remota), o GDI assume sozinho.
		log.Printf("captura DXGI indisponivel (%v); usando GDI", err)
		g, err2 := novaCapturaGDI(bounds)
		if err2 != nil {
			return nil, err2
		}
		return &comComparacao{Capturador: g}, nil
	case "kbinani":
		return &comComparacao{Capturador: capturaKbinani{bounds}}, nil
	case "gdi":
		g, err := novaCapturaGDI(bounds)
		if err != nil {
			return nil, err
		}
		return &comComparacao{Capturador: g}, nil
	}
	return nil, errors.New("modo de captura desconhecido: " + modo)
}
