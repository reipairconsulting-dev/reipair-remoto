//go:build windows

package main

import (
	"errors"
	"fmt"
	"image"
	"syscall"
	"unsafe"

	"github.com/kirides/go-d3d"
	"github.com/kirides/go-d3d/d3d11"
	"github.com/kirides/go-d3d/dxgi"
	"github.com/kirides/go-d3d/outputduplication"
	"golang.org/x/sys/windows"
)

// capturaDXGI usa DXGI Desktop Duplication (github.com/kirides/go-d3d, MIT):
// a GPU entrega so quadros que mudaram e a copia para a CPU e uma so. Sem
// quadro novo, devolve o buffer anterior sem erro.
type capturaDXGI struct {
	disp *d3d11.ID3D11Device
	ctx  *d3d11.ID3D11DeviceContext
	dup  *outputduplication.OutputDuplicator
	w, h int
	buf  []byte
	temQ bool
}

var (
	pD3D11CreateDevice      = windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")
	pGetThreadDpiAwareCtx   = u32.NewProc("GetThreadDpiAwarenessContext")
	pAwarenessDoContexto    = u32.NewProc("GetAwarenessFromDpiAwarenessContext")
	niveisDeFuncionalidades = [...]uint32{0xc100, 0xc000, 0xb100, 0xb000, 0xa100, 0xa000}
)

// dpiPermiteBGRA: o go-d3d pede a duplicacao em R8G8B8A8 com DuplicateOutput1,
// que SO funciona em processo com DPI "por monitor" (valor 2). Nesse caso os
// bytes viriam em RGBA e as cores sairiam trocadas (R6). O agente roda com DPI de
// sistema (valor 1, ConfigurarDPI), onde DuplicateOutput1 falha e a biblioteca
// cai em DuplicateOutput, que entrega B8G8R8A8: o formato que o resto do agente
// assume. Se algum dia o processo virar "por monitor", recusamos o DXGI (e o
// agente usa o GDI) em vez de entregar cores erradas.
func dpiPermiteBGRA(consciencia int) bool { return consciencia != 2 }

func conscienciaDPIAtual() int {
	if pGetThreadDpiAwareCtx.Find() != nil || pAwarenessDoContexto.Find() != nil {
		return 0 // Windows antigo: sem DPI por monitor
	}
	ctx, _, _ := pGetThreadDpiAwareCtx.Call()
	r, _, _ := pAwarenessDoContexto.Call(ctx)
	return int(int32(r))
}

// localizarSaida procura, em TODOS os adaptadores, a saida DXGI cujo
// DesktopCoordinates e igual ao retangulo do monitor escolhido (R5). O indice
// do monitor no GDI/kbinani nao e o da saida DXGI (que e por adaptador); com
// duas placas ou monitor ligado na placa secundaria o indice daria o monitor
// errado. Devolve o adaptador (com uma referencia que o chamador libera).
func localizarSaida(alvo image.Rectangle) (*dxgi.IDXGIAdapter1, uint, error) {
	var fabrica *dxgi.IDXGIFactory1
	if err := dxgi.CreateDXGIFactory1(&fabrica); err != nil {
		return nil, 0, fmt.Errorf("CreateDXGIFactory1: %w", err)
	}
	defer fabrica.Release()
	for ai := uint32(0); ; ai++ {
		var ad *dxgi.IDXGIAdapter1
		if d3d.HRESULT(fabrica.EnumAdapters1(ai, &ad)).Failed() {
			break
		}
		for oi := uint32(0); ; oi++ {
			var saida *dxgi.IDXGIOutput
			if d3d.HRESULT(ad.EnumOutputs(oi, &saida)).Failed() {
				break
			}
			achou := false
			var o5 *dxgi.IDXGIOutput5
			if !d3d.HRESULT(saida.QueryInterface(dxgi.IID_IDXGIOutput5, &o5)).Failed() {
				var desc dxgi.DXGI_OUTPUT_DESC
				if !d3d.HRESULT(o5.GetDesc(&desc)).Failed() {
					c := desc.DesktopCoordinates
					achou = int(c.Left) == alvo.Min.X && int(c.Top) == alvo.Min.Y && int(c.Right) == alvo.Max.X && int(c.Bottom) == alvo.Max.Y
				}
				o5.Release()
			}
			saida.Release()
			if achou {
				return ad, uint(oi), nil
			}
		}
		ad.Release()
	}
	return nil, 0, fmt.Errorf("nenhuma saida DXGI com as coordenadas %v", alvo)
}

// criarDispositivo cria o dispositivo D3D11 no adaptador dado.
func criarDispositivo(ad *dxgi.IDXGIAdapter1) (*d3d11.ID3D11Device, *d3d11.ID3D11DeviceContext, error) {
	var dev *d3d11.ID3D11Device
	var ctx *d3d11.ID3D11DeviceContext
	nivel := uint32(0x9100)
	const driverDesconhecido, versaoSDK = 0, 7
	r, _, _ := syscall.SyscallN(pD3D11CreateDevice.Addr(),
		uintptr(unsafe.Pointer(ad)), driverDesconhecido, 0, 0,
		uintptr(unsafe.Pointer(&niveisDeFuncionalidades[0])), uintptr(len(niveisDeFuncionalidades)), versaoSDK,
		uintptr(unsafe.Pointer(&dev)), uintptr(unsafe.Pointer(&nivel)), uintptr(unsafe.Pointer(&ctx)))
	if r != 0 || dev == nil || ctx == nil {
		if ctx != nil {
			ctx.Release()
		}
		if dev != nil {
			dev.Release()
		}
		return nil, nil, fmt.Errorf("D3D11CreateDevice: %w", d3d.HRESULT(uint32(r)))
	}
	return dev, ctx, nil
}

func novaCapturaDXGI(b image.Rectangle, _ int) (Capturador, error) {
	if !dpiPermiteBGRA(conscienciaDPIAtual()) {
		return nil, errors.New("processo com DPI por monitor: o DXGI entregaria RGBA")
	}
	ad, saida, err := localizarSaida(b)
	if err != nil {
		return nil, err
	}
	defer ad.Release()
	dev, ctx, err := criarDispositivo(ad)
	if err != nil {
		return nil, err
	}
	dup, err := outputduplication.NewIDXGIOutputDuplication(dev, ctx, saida)
	if err != nil {
		ctx.Release() // sem isto o dispositivo vazava a cada tentativa
		dev.Release()
		return nil, err
	}
	return &capturaDXGI{disp: dev, ctx: ctx, dup: dup, w: b.Dx(), h: b.Dy(), buf: make([]byte, b.Dx()*b.Dy()*4)}, nil
}

// perdaDeAcesso: erros do DXGI que pedem recriar a duplicacao (troca de
// resolucao, bloqueio da sessao, UAC, driver resetado, monitor desligado).
func perdaDeAcesso(err error) bool {
	for _, h := range []d3d.HRESULT{
		d3d.DXGI_ERROR_ACCESS_LOST, d3d.DXGI_ERROR_DEVICE_REMOVED, d3d.DXGI_ERROR_DEVICE_RESET,
		d3d.DXGI_ERROR_SESSION_DISCONNECTED, d3d.DXGI_ERROR_INVALID_CALL, d3d.DXGI_ERROR_ACCESS_DENIED,
		d3d.DXGI_ERROR_MODE_CHANGE_IN_PROGRESS,
	} {
		if errors.Is(err, h) {
			return true
		}
	}
	return false
}

func (c *capturaDXGI) Capturar(espera int) ([]byte, int, bool, bool, error) {
	unmap, rect, size, err := c.dup.Snapshot(uint(espera))
	if err != nil {
		if errors.Is(err, outputduplication.ErrNoImageYet) {
			if c.temQ {
				return c.buf, c.w * 4, true, false, nil // sem quadro novo: tela igual
			}
			return nil, 0, false, false, errSemQuadro
		}
		if perdaDeAcesso(err) {
			return nil, 0, false, false, fmt.Errorf("%w: %v", errRecriarCaptura, err)
		}
		return nil, 0, false, false, err
	}
	defer unmap()
	if int(size.X) != c.w || int(size.Y) != c.h {
		return nil, 0, false, false, fmt.Errorf("%w: resolucao do monitor mudou", errRecriarCaptura)
	}
	linha := c.w * 4
	if int(rect.Pitch) < linha {
		return nil, 0, false, false, fmt.Errorf("pitch %d menor que a linha %d", rect.Pitch, linha)
	}
	origem := unsafe.Slice((*byte)(rect.PBits), int(rect.Pitch)*c.h)
	if int(rect.Pitch) == linha {
		copy(c.buf, origem)
	} else {
		for y := 0; y < c.h; y++ {
			copy(c.buf[y*linha:(y+1)*linha], origem[y*int(rect.Pitch):y*int(rect.Pitch)+linha])
		}
	}
	c.temQ = true
	return c.buf, linha, true, true, nil
}

// Fechar libera a duplicacao, o contexto e o dispositivo D3D (R3). Idempotente.
func (c *capturaDXGI) Fechar() {
	if c.dup != nil {
		c.dup.Release()
		c.dup = nil
	}
	if c.ctx != nil {
		c.ctx.Release()
		c.ctx = nil
	}
	if c.disp != nil {
		c.disp.Release()
		c.disp = nil
	}
}
