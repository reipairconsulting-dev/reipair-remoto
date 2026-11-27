//go:build windows

package main

import (
	"errors"
	"fmt"
	"image"
	"testing"

	"github.com/kirides/go-d3d"
)

func TestDPIPermiteBGRA(t *testing.T) {
	if !dpiPermiteBGRA(0) || !dpiPermiteBGRA(1) {
		t.Error("sem DPI ou DPI de sistema: DuplicateOutput1 falha e o formato fica BGRA")
	}
	if dpiPermiteBGRA(2) {
		t.Error("DPI por monitor entregaria RGBA: deve recusar o DXGI")
	}
}

func TestPerdaDeAcessoReconhecida(t *testing.T) {
	if !perdaDeAcesso(fmt.Errorf("failed to AcquireNextFrame. %w", d3d.DXGI_ERROR_ACCESS_LOST)) {
		t.Error("ACCESS_LOST deve pedir recriar")
	}
	if perdaDeAcesso(errors.New("outro erro")) || perdaDeAcesso(d3d.DXGI_ERROR_WAIT_TIMEOUT) {
		t.Error("erro comum nao pede recriar")
	}
}

// monitorPrincipal usa GetSystemMetrics (e nao o kbinani/screenshot, que nao passa
// no checkptr do -race): o principal sempre comeca em 0,0.
func monitorPrincipal(t *testing.T) image.Rectangle {
	cx, _, _ := pGetSystemMetricsAvis.Call(0)
	cy, _, _ := pGetSystemMetricsAvis.Call(1)
	if cx == 0 || cy == 0 {
		t.Skip("sem monitor ativo")
	}
	return image.Rect(0, 0, int(cx), int(cy))
}

// Abre e fecha o GDI muitas vezes: nao pode vazar DCs/bitmaps (R-GDI).
func TestGDIAbreEFechaSemVazar(t *testing.T) {
	b := monitorPrincipal(t)
	for i := 0; i < 50; i++ {
		c, err := novaCapturaGDI(b)
		if err != nil {
			t.Skipf("GDI indisponivel neste ambiente: %v", err)
		}
		pix, stride, bgra, _, err := c.Capturar(0)
		if err != nil || !bgra || stride != b.Dx()*4 || len(pix) != b.Dx()*b.Dy()*4 {
			t.Fatalf("captura GDI: err=%v bgra=%v stride=%d", err, bgra, stride)
		}
		c.Fechar()
		c.Fechar() // idempotente
	}
	// objeto parcial: Fechar nao quebra
	(&capturaGDI{}).Fechar()
}

func TestDXGILocalizaSaidaPeloRetanguloEFecha(t *testing.T) {
	b := monitorPrincipal(t)
	for i := 0; i < 5; i++ { // repetir expoe vazamento de dispositivo
		c, err := novaCapturaDXGI(b, 0)
		if err != nil {
			t.Skipf("DXGI indisponivel neste ambiente: %v", err)
		}
		if _, _, bgra, _, err := c.Capturar(100); err != nil && !errors.Is(err, errSemQuadro) {
			t.Fatalf("captura DXGI: %v", err)
		} else if err == nil && !bgra {
			t.Fatal("formato precisa ser BGRA")
		}
		c.Fechar()
		c.Fechar()
	}
	if _, _, err := localizarSaida(image.Rect(-99999, -99999, -99000, -99000)); err == nil {
		t.Fatal("retangulo inexistente deve dar erro (e o agente cai para GDI)")
	}
}

func TestNovaCapturaCaiParaGDIQuandoDXGIFalha(t *testing.T) {
	b := monitorPrincipal(t)
	// retangulo que nenhuma saida DXGI tem: forca o fallback
	falso := image.Rect(b.Min.X, b.Min.Y, b.Max.X-2, b.Max.Y-2)
	c, err := novaCaptura("dxgi", falso, 0)
	if err != nil {
		t.Skipf("GDI indisponivel: %v", err)
	}
	defer c.Fechar()
	if _, ok := c.(*comComparacao); !ok {
		t.Fatalf("esperava o GDI (com comparacao) como alternativa, veio %T", c)
	}
}

func TestAvisoDeSessaoAtivaCriaEFechaAJanela(t *testing.T) {
	j := novaJanelaAviso("teste")
	if j.hwnd == 0 {
		t.Skip("sem estacao de janelas para criar a faixa")
	}
	if !j.existe() {
		t.Fatal("a janela deveria existir")
	}
	j.definirTexto("outro texto")
	j.fechar()
	if j.existe() {
		t.Fatal("a janela deveria ter sido destruida")
	}

	a := novoAviso()
	a.Atualizar(true, false)
	a.Atualizar(true, true)
	a.Atualizar(false, false)
	a.Atualizar(false, false)
}
