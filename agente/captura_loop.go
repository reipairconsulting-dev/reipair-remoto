package main

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/imagem"
	"github.com/reipair/reipair-remoto/agente/taxa"
	"github.com/reipair/reipair-remoto/agente/vp8"
	"github.com/reipair/reipair-remoto/agente/yuv"
)

const (
	falhasParaRecriar = 50 // ~5 s de erros seguidos: recria em vez de insistir
	checagemLimites   = 2 * time.Second
)

// cicloCaptura e UMA rodada: le os limites atuais do monitor, cria codificador e
// capturador do tamanho certo e roda
//
//	captura -> I420 (so se a tela mudou) -> ponteiro -> VP8 -> RTP
//
// ate a sessao acabar (devolve nil) ou algo exigir recomecar (devolve erro; o
// supervisor espera um tempo crescente e chama de novo). Tudo o que a rodada
// abriu (capturador com o dispositivo D3D, codificador) e fechado na saida, em
// qualquer caminho. Mudanca de resolucao ou perda do DXGI chega aqui como
// errRecriarCaptura: na rodada seguinte os limites sao relidos, o codificador e
// recriado no novo tamanho e a geometria do mouse e atualizada (R3, R4).
func (s *Sessao) cicloCaptura() error {
	runtime.LockOSThread() // DXGI/COM exige a mesma thread do inicio ao fim
	if s.amb.capturaSistema == nil {
		defer runtime.UnlockOSThread()
	}
	// Com capturaSistema (backend SYSTEM) a thread fica presa a area de trabalho de entrada que o capturador anexou: ela NAO e devolvida ao Go (uma thread
	// ainda ligada a Winlogon nao pode voltar ao conjunto). Quando a goroutine de captura acaba, o Go encerra a thread.
	cfg := s.cfg
	bounds, err := s.amb.limites()
	if err != nil {
		return fmt.Errorf("%w: %v", errRecriarCaptura, err)
	}
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw < 2 || sh < 2 {
		return fmt.Errorf("%w: monitor com tamanho invalido %v", errRecriarCaptura, bounds)
	}
	s.definirLimites(bounds)
	dw, dh := imagem.DimensoesDestino(sw, sh, cfg.maxLargura)
	enc, err := vp8.Novo(vp8.Opcoes{Largura: dw, Altura: dh, FPS: cfg.fps, Kbps: cfg.kbps, Threads: cfg.threads,
		CpuUsed: cfg.cpuUsed, Resiliente: cfg.resiliente, DropFrame: cfg.dropFrame, MaxQ: cfg.maxQ})
	if err != nil {
		return fmt.Errorf("encoder: %w", err)
	}
	defer enc.Fechar()
	// Tela segura (0.6.0): a fonte vem da maquina de estados. Area comum = captura local; tela segura com ajudante = captura pelo ajudante do servico;
	// tela segura sem ajudante = nada a capturar (o tecnico e avisado em vez de ver um video travado).
	seg := s.amb.seguidor
	fonte := ajudante.FonteLocal
	if seg != nil {
		fonte = seg.Passo().Fonte
	}
	var cap Capturador
	switch {
	case s.amb.capturaSistema != nil:
		fonte = ajudante.FonteLocal // o backend captura a area de entrada sozinho, qualquer que seja ela
		cap, err = s.amb.capturaSistema(bounds, cfg.monitor)
		if err != nil {
			return fmt.Errorf("captura: %w", err)
		}
	case fonte == ajudante.FonteAjudante:
		cap = seg.CapturadorAjudante(bounds)
	case fonte == ajudante.FonteNenhuma:
		cap = capturaParada{}
	default:
		cap, err = novaCaptura(cfg.captura, bounds, cfg.monitor)
		if err != nil {
			if seg != nil {
				seg.RegistrarFalhaLocal()
			}
			return fmt.Errorf("captura: %w", err)
		}
	}
	defer cap.Fechar()
	ultimaObservacao := time.Now()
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
	ultimaChecagem := t0
	var estAnt estadoCursor
	primeira, yuvValido := true, false
	ociosos, falhas := 0, 0

	// Contadores da janela de log (5 s) e da janela do controle de taxa (1 s).
	var nCap, nPul, nEnc, nChave, bytesEnc int
	var tCap, tConv, tEnc time.Duration
	janela, janelaTaxa := time.Now(), time.Now()
	nMud := 0
	cpuAntes := cpuProcesso()

	for {
		select {
		case <-s.ctx.Done():
			return nil
		default:
		}
		// Conexao caida (Disconnected): nao gasta CPU codificando para ninguem; ao
		// voltar, o estado Connected forca um quadro-chave.
		if s.pausada.Load() {
			select {
			case <-s.ctx.Done():
				return nil
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		// Ritmo: no maximo fps quadros por segundo.
		if d := intervalo - time.Since(ultimoProc); d > 0 {
			select {
			case <-s.ctx.Done():
				return nil
			case <-time.After(d):
			}
		}
		// A area de trabalho de entrada mudou (UAC, Seguranca do Windows, Ctrl+Alt+Del, bloqueio)? Recomeca NA HORA com a fonte certa.
		if seg != nil && time.Since(ultimaObservacao) >= intervaloObservacao {
			ultimaObservacao = time.Now()
			if d := seg.Passo(); d.Recriar {
				return errTrocouDesktop
			}
		}
		// O monitor mudou de tamanho ou posicao? (vale para DXGI e GDI)
		if time.Since(ultimaChecagem) >= checagemLimites {
			ultimaChecagem = time.Now()
			if b2, err := s.amb.limites(); err != nil || b2 != bounds {
				return fmt.Errorf("%w: o monitor mudou (%v -> %v)", errRecriarCaptura, bounds, b2)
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
			if errors.Is(err, errSemQuadro) {
				continue
			}
			if errors.Is(err, errRecriarCaptura) || errors.Is(err, errTrocouDesktop) {
				return err
			}
			log.Printf("captura: %v", err)
			if seg != nil && fonte == ajudante.FonteLocal {
				seg.RegistrarFalhaLocal()
			}
			if falhas++; falhas >= falhasParaRecriar {
				return fmt.Errorf("%w: %d falhas seguidas, ultima: %v", errRecriarCaptura, falhas, err)
			}
			select {
			case <-s.ctx.Done():
				return nil
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		falhas = 0
		if seg != nil && fonte == ajudante.FonteLocal {
			seg.RegistrarSucessoLocal()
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
			if err := converter(quadro, pix, stride, sw, sh, bgra); err != nil {
				log.Printf("conversao: %v (quadro descartado)", err)
				continue
			}
			yuvValido = true
		}
		estAnt = est
		desfazer := func() {}
		if spr != nil && est.Visivel {
			x := (est.X - bounds.Min.X) * dw / sw
			y := (est.Y - bounds.Min.Y) * dh / sh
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
			return fmt.Errorf("codificacao: %w", err)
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
		if s.retido.Load() { // A2: sem o "Sim" ao codigo de verificacao nenhum quadro sai da maquina
			continue
		}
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
// Recusa buffers incompativeis (stride menor que a linha, buffer curto) em vez
// de ler fora da memoria.
func converter(dst *imagem.I420, pix []byte, stride, sw, sh int, bgra bool) error {
	if sw <= 0 || sh <= 0 || stride < sw*4 || len(pix) < stride*(sh-1)+sw*4 {
		return yuv.ErrDimensoes
	}
	if bgra && dst.W == sw && dst.H == sh {
		return yuv.BGRAParaI420(dst.Buf, pix, stride, sw, sh)
	}
	imagem.ConverterPixels(dst, pix, stride, sw, sh, bgra)
	return nil
}
