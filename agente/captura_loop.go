package main

import (
	"errors"
	"log"
	"runtime"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/reipair/reipair-remoto/agente/imagem"
	"github.com/reipair/reipair-remoto/agente/taxa"
	"github.com/reipair/reipair-remoto/agente/vp8"
	"github.com/reipair/reipair-remoto/agente/yuv"
)

// capturar roda enquanto a conexao estiver de pe:
// captura -> I420 (so se a tela mudou) -> ponteiro -> VP8 -> RTP.
func (s *Sessao) capturar() {
	runtime.LockOSThread() // DXGI/COM exige a mesma thread do inicio ao fim
	defer runtime.UnlockOSThread()
	cfg := s.cfg
	sw, sh := s.bounds.Dx(), s.bounds.Dy()
	dw, dh := imagem.DimensoesDestino(sw, sh, cfg.maxLargura)
	enc, err := vp8.Novo(vp8.Opcoes{Largura: dw, Altura: dh, FPS: cfg.fps, Kbps: cfg.kbps, Threads: cfg.threads,
		CpuUsed: cfg.cpuUsed, Resiliente: cfg.resiliente, DropFrame: cfg.dropFrame, MaxQ: cfg.maxQ})
	if err != nil {
		log.Printf("encoder: %v", err)
		return
	}
	defer enc.Fechar()
	cap, err := novaCaptura(cfg.captura, s.bounds, cfg.monitor)
	if err != nil {
		log.Printf("captura: %v", err)
		return
	}
	defer cap.Fechar()
	quadro := imagem.NovoI420(dw, dh)
	log.Printf("captura %dx%d -> codificacao %dx%d VP8 | cpu-used=%d threads=%d adaptativo=%v cursor=%v", sw, sh, dw, dh, cfg.cpuUsed, cfg.threads, cfg.adaptativo, cfg.cursor)

	var ctrl *taxa.Controlador
	if cfg.adaptativo {
		ctrl = taxa.Novo(taxa.Config{MaxKbps: cfg.kbps})
		_ = enc.DefinirKbps(cfg.kbps)
	}
	var leitor *leitorCursor
	if cfg.cursor {
		leitor = novoLeitorCursor()
	}

	intervalo := time.Second / time.Duration(cfg.fps)
	t0 := time.Now()
	ultimoProc := t0.Add(-time.Hour)
	ultimoEnvio := t0
	ultimoCodificado := t0
	var estAnt estadoCursor
	primeira, yuvValido := true, false
	ociosos := 0

	// Contadores da janela de log (5 s) e da janela do controle de taxa (1 s).
	var nCap, nPul, nEnc, nChave, bytesEnc int
	var tCap, tConv, tEnc time.Duration
	janela, janelaTaxa := time.Now(), time.Now()
	nMud := 0
	cpuAntes := cpuProcesso()

	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}
		// Ritmo: no maximo fps quadros por segundo.
		if d := intervalo - time.Since(ultimoProc); d > 0 {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(d):
			}
		}
		// Tela parada ha um tempo: espera mais por um quadro novo (o DXGI acorda
		// na hora se algo mudar ou o ponteiro se mexer).
		espera := 2
		if ociosos >= 5 {
			restante := max(time.Millisecond, cfg.keepalive-time.Since(ultimoCodificado))
			espera = int(min(100*time.Millisecond, restante) / time.Millisecond)
		}
		ultimoProc = time.Now()
		a := ultimoProc
		pix, stride, bgra, mudou, err := cap.Capturar(espera)
		if err != nil {
			if !errors.Is(err, errSemQuadro) {
				log.Printf("captura: %v", err)
				time.Sleep(100 * time.Millisecond)
			}
			continue
		}
		b := time.Now()
		nCap++
		tCap += b.Sub(a)

		var est estadoCursor
		var spr *imagem.Sprite
		if leitor != nil {
			est, spr = leitor.Ler()
		}
		chave := s.forcarChave.Swap(false) || primeira
		// Nada a enviar: tela igual, ponteiro igual, sem pedido de quadro-chave e
		// sem vencer o quadro de manutencao (mantem o fluxo vivo).
		if !chave && !mudou && est == estAnt && time.Since(ultimoCodificado) < cfg.keepalive {
			nPul++
			ociosos++
			continue
		}
		if mudou {
			ociosos = 0
			nMud++
		} else {
			ociosos++
		}
		if mudou || !yuvValido {
			converter(quadro, pix, stride, sw, sh, bgra)
			yuvValido = true
		}
		estAnt = est
		desfazer := func() {}
		if spr != nil && est.Visivel {
			x := (est.X - s.bounds.Min.X) * dw / sw
			y := (est.Y - s.bounds.Min.Y) * dh / sh
			desfazer = imagem.Sobrepor(quadro, spr, x, y)
		}
		c := time.Now()
		tConv += c.Sub(b)

		pts := c.Sub(t0).Milliseconds()
		dur := int(c.Sub(ultimoEnvio).Milliseconds())
		dados, ehChave, err := enc.Codificar(quadro.Buf, pts, dur, chave)
		desfazer()
		d := time.Now()
		tEnc += d.Sub(c)
		if err != nil {
			log.Printf("codificacao: %v", err)
			return
		}
		if dados == nil {
			continue
		}
		primeira = false
		ultimoCodificado = d
		nEnc++
		bytesEnc += len(dados)
		if ehChave {
			nChave++
		}
		dur2 := d.Sub(ultimoEnvio)
		if dur2 < time.Millisecond {
			dur2 = time.Millisecond
		}
		ultimoEnvio = d
		if err := s.track.WriteSample(media.Sample{Data: append([]byte(nil), dados...), Duration: dur2}); err != nil {
			log.Printf("envio RTP: %v", err)
		}

		if ctrl != nil {
			if dt := time.Since(janelaTaxa); dt >= time.Second {
				atividade := min(1, float64(nMud)/(dt.Seconds()*float64(cfg.fps)))
				perda := float64(s.perda.Load()) / 255
				if kbps, mudouTaxa := ctrl.Atualizar(taxa.Amostra{Atividade: atividade, Perda: perda}); mudouTaxa {
					if err := enc.DefinirKbps(kbps); err != nil {
						log.Printf("taxa: %v", err)
					} else {
						log.Printf("taxa alvo: %d kbps (perfil %s, atividade %.0f%%, perda %.1f%%)", kbps, ctrl.Perfil(), atividade*100, perda*100)
					}
				}
				nMud, janelaTaxa = 0, time.Now()
			}
		}

		if dt := time.Since(janela); dt >= 5*time.Second {
			sec := dt.Seconds()
			cpuAgora := cpuProcesso()
			cpuPct := 100 * (cpuAgora - cpuAntes).Seconds() / sec
			ms := func(t time.Duration, n int) float64 {
				if n == 0 {
					return 0
				}
				return float64(t.Microseconds()) / 1000 / float64(n)
			}
			log.Printf("[5s] capturas=%.1f/s puladas=%d codificados=%.1f/s chaves=%d saida=%.0f kbps | ms/quadro: captura=%.1f conv+cursor=%.1f vp8=%.1f | CPU do processo=%.1f%% (de 1 nucleo)",
				float64(nCap)/sec, nPul, float64(nEnc)/sec, nChave, float64(bytesEnc)*8/sec/1000,
				ms(tCap, nCap), ms(tConv, nEnc), ms(tEnc, nEnc), cpuPct)
			nCap, nPul, nEnc, nChave, bytesEnc = 0, 0, 0, 0, 0
			tCap, tConv, tEnc = 0, 0, 0
			janela = time.Now()
			cpuAntes = cpuAgora
		}
	}
}

// converter usa a conversao em C quando nao ha reducao de escala (caso comum)
// e a versao em Go (com escala por vizinho mais proximo) nos demais casos.
func converter(dst *imagem.I420, pix []byte, stride, sw, sh int, bgra bool) {
	if bgra && dst.W == sw && dst.H == sh {
		yuv.BGRAParaI420(dst.Buf, pix, stride, sw, sh)
		return
	}
	imagem.ConverterPixels(dst, pix, stride, sw, sh, bgra)
}
