//go:build windows

package main

import (
	"time"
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

// O icone fica ao lado do relogio; nenhuma janela aparece na tela (decisao do Davi, 28/12/2026).
func TestIconeDaSessaoExisteSemJanelaVisivelEEncerra(t *testing.T) {
	a := novoAviso().(*avisoWindows)
	if a.Visivel() || a.Responde() {
		t.Fatal("sem sessao nao ha icone: o backend nao pode receber ok")
	}
	a.Atualizar(true, false)
	if !a.Visivel() {
		a.Atualizar(false, false)
		t.Skip("sem barra de tarefas nesta maquina para criar o icone")
	}
	ic := a.vista.Load()
	visivel := u32.NewProc("IsWindowVisible")
	if v, _, _ := visivel.Call(ic.hwnd); v != 0 {
		t.Fatal("nenhuma janela pode aparecer na tela")
	}
	if !a.Responde() {
		t.Fatal("a thread do icone deve responder")
	}
	encerrou := make(chan struct{}, 2)
	a.AoEncerrar(func() { encerrou <- struct{}{} })
	// O acesso sem supervisao usa o MESMO icone.
	fechar, ok := faixaSemSupervisaoOk("Loja Teste", func() { encerrou <- struct{}{} })
	if !ok || iconeDonos != 2 || iconeAtual != ic {
		t.Fatalf("um icone so: ok=%v donos=%d", ok, iconeDonos)
	}
	a.Atualizar(true, true)
	if ic.loja != "Loja Teste" || !ic.controle {
		t.Fatal("o icone diz a loja e se ha controle")
	}
	pSendMessage.Call(ic.hwnd, wmEncerrarTestes, 0, 0)
	select {
	case <-encerrou:
	case <-time.After(2 * time.Second):
		t.Fatal("Encerrar acesso deve chamar a funcao da sessao")
	}
	a.Atualizar(false, false)
	if a.Visivel() || !ic.existe() {
		t.Fatal("o icone fica enquanto o outro dono o usa")
	}
	fechar()
	fechar() // idempotente
	if ic.existe() || ic.responde(time.Second) || iconeAtual != nil {
		t.Fatal("no fim o icone some")
	}
}
