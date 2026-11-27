package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/reipair/reipair-remoto/e0/agente/entrada"
	"github.com/reipair/reipair-remoto/e0/agente/imagem"
	"github.com/reipair/reipair-remoto/e0/agente/vp8"
	"github.com/reipair/reipair-remoto/e0/protocolo"
)

// Sessao e uma conexao WebRTC com um tecnico: uma trilha de video e o
// DataChannel "entrada".
type Sessao struct {
	cfg      config
	bounds   image.Rectangle
	pc       *webrtc.PeerConnection
	track    *webrtc.TrackLocalStaticSample
	enviarWS func(any)
	desp     *entrada.Despachante

	cancelar    context.CancelFunc
	ctx         context.Context
	forcarChave atomic.Bool
	remotoOk    bool
	pendentes   []webrtc.ICECandidateInit
	iniciouCap  sync.Once
	inicio      time.Time
}

func NovaSessao(cfg config, bounds image.Rectangle, geo entrada.Geometria, inj entrada.Injetor, enviarWS func(any)) (*Sessao, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	ir := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(me, ir); err != nil {
		return nil, err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithInterceptorRegistry(ir))
	conf := webrtc.Configuration{}
	if cfg.stun != "" {
		conf.ICEServers = []webrtc.ICEServer{{URLs: []string{cfg.stun}}}
	}
	pc, err := api.NewPeerConnection(conf)
	if err != nil {
		return nil, err
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "video", "reipair-remoto")
	if err != nil {
		pc.Close()
		return nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		pc.Close()
		return nil, err
	}
	ctx, cancelar := context.WithCancel(context.Background())
	s := &Sessao{cfg: cfg, bounds: bounds, pc: pc, track: track, enviarWS: enviarWS, ctx: ctx, cancelar: cancelar, inicio: time.Now()}
	if inj != nil {
		s.desp = entrada.NovoDespachante(inj, geo)
	}

	// Pedidos de quadro-chave do navegador (PLI/FIR).
	go func() {
		for {
			pkts, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range pkts {
				switch p.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					s.forcarChave.Store(true)
				}
			}
		}
	}()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		j, _ := json.Marshal(c.ToJSON())
		s.enviarWS(protocolo.Sinal{Tipo: protocolo.SinalCandidato, Candidato: j})
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("conexao: %s", st)
		switch st {
		case webrtc.PeerConnectionStateConnected:
			s.iniciouCap.Do(func() { go s.capturar() })
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed, webrtc.PeerConnectionStateDisconnected:
			s.cancelar()
		}
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != protocolo.CanalEntrada {
			return
		}
		log.Printf("DataChannel %q aberto", dc.Label())
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if !msg.IsString {
				return
			}
			m, err := protocolo.Decodificar(msg.Data)
			if err != nil {
				log.Printf("entrada recusada: %v", err)
				return
			}
			if m.T == protocolo.Ping {
				resp, _ := json.Marshal(protocolo.Mensagem{T: protocolo.Pong, TS: m.TS})
				_ = dc.SendText(string(resp))
				return
			}
			if s.desp != nil {
				s.desp.Tratar(m)
			}
		})
		dc.OnClose(func() {
			if s.desp != nil {
				s.desp.LiberarTudo()
			}
		})
	})
	return s, nil
}

func (s *Sessao) TratarOferta(sdp string) error {
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		return err
	}
	s.remotoOk = true
	for _, c := range s.pendentes {
		_ = s.pc.AddICECandidate(c)
	}
	s.pendentes = nil
	resp, err := s.pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	if err := s.pc.SetLocalDescription(resp); err != nil {
		return err
	}
	s.enviarWS(protocolo.Sinal{Tipo: protocolo.SinalResposta, SDP: resp.SDP})
	return nil
}

func (s *Sessao) AdicionarCandidato(raw json.RawMessage) {
	var c webrtc.ICECandidateInit
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	if !s.remotoOk {
		s.pendentes = append(s.pendentes, c)
		return
	}
	if err := s.pc.AddICECandidate(c); err != nil {
		log.Printf("candidato recusado: %v", err)
	}
}

func (s *Sessao) Fechar() {
	s.cancelar()
	if s.desp != nil {
		s.desp.LiberarTudo()
	}
	_ = s.pc.Close()
}

// capturar roda enquanto a conexao estiver de pe: captura -> I420 -> VP8 -> RTP.
func (s *Sessao) capturar() {
	runtime.LockOSThread() // DXGI/COM exige a mesma thread do inicio ao fim
	defer runtime.UnlockOSThread()
	cfg := s.cfg
	sw, sh := s.bounds.Dx(), s.bounds.Dy()
	dw, dh := imagem.DimensoesDestino(sw, sh, cfg.maxLargura)
	enc, err := vp8.Novo(dw, dh, cfg.fps, cfg.kbps, cfg.threads, cfg.cpuUsed)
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
	log.Printf("captura %dx%d -> codificacao %dx%d VP8", sw, sh, dw, dh)

	intervalo := time.Second / time.Duration(cfg.fps)
	tick := time.NewTicker(intervalo)
	defer tick.Stop()

	var anterior []byte
	var ultimoEnvio, t0 time.Time
	t0 = time.Now()
	ultimoEnvio = t0
	var ultimoCodificado = t0.Add(-time.Hour)
	var primeira = true

	// Contadores da janela de log.
	var nCap, nPul, nEnc, nChave int
	var bytesEnc int
	var tCap, tConv, tEnc time.Duration
	janela := time.Now()
	cpuAntes := cpuProcesso()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		a := time.Now()
		pix, stride, bgra, err := cap.Capturar()
		if err != nil {
			log.Printf("captura: %v", err)
			continue
		}
		b := time.Now()
		nCap++
		tCap += b.Sub(a)

		chave := s.forcarChave.Swap(false) || primeira
		// Tela parada: nao converte nem codifica; reenvia um quadro a cada 500 ms
		// para manter o fluxo vivo e o decodificador do navegador atualizado.
		if !chave && anterior != nil && bytes.Equal(anterior, pix) && time.Since(ultimoCodificado) < 500*time.Millisecond {
			nPul++
			continue
		}
		anterior = append(anterior[:0], pix...)

		imagem.ConverterPixels(quadro, pix, stride, sw, sh, bgra)
		c := time.Now()
		tConv += c.Sub(b)

		pts := c.Sub(t0).Milliseconds()
		dur := int(c.Sub(ultimoEnvio).Milliseconds())
		dados, ehChave, err := enc.Codificar(quadro.Buf, pts, dur, chave)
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
			log.Printf("[5s] capturas=%.1f/s puladas=%d codificados=%.1f/s chaves=%d saida=%.0f kbps | ms/quadro: captura=%.1f conv=%.1f vp8=%.1f | CPU do processo=%.1f%% (de 1 nucleo)",
				float64(nCap)/sec, nPul, float64(nEnc)/sec, nChave, float64(bytesEnc)*8/sec/1000,
				ms(tCap, nCap), ms(tConv, nEnc), ms(tEnc, nEnc), cpuPct)
			nCap, nPul, nEnc, nChave, bytesEnc = 0, 0, 0, 0, 0
			tCap, tConv, tEnc = 0, 0, 0
			janela = time.Now()
			cpuAntes = cpuAgora
		}
	}
}
