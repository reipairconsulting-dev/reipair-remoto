package main

import (
	"context"
	"encoding/json"
	"image"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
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
	perda       atomic.Int64 // ultima fracao de perda informada pelo navegador (0 a 255)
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
				case *rtcp.ReceiverReport:
					for _, r := range p.(*rtcp.ReceiverReport).Reports {
						s.perda.Store(int64(r.FractionLost))
					}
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
