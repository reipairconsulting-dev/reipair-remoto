// Espectador: cliente de teste que faz o papel do navegador do tecnico (sem
// janela). Conecta na sinalizacao, negocia WebRTC, recebe o video e imprime
// taxa de bits e quadros por segundo. Serve para medir o CPU do agente sem
// depender de um navegador e para teste de fumaca. Nao decodifica o video.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/url"
	"os"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/protocolo"
)

func main() {
	sinal := flag.String("sinal", "ws://127.0.0.1:8787/ws", "URL WebSocket da sinalizacao")
	sala := flag.String("sala", "", "codigo da sala (o mesmo que o agente mostrou no console)")
	stun := flag.String("stun", "", "servidor STUN (vazio = so rede local)")
	duracao := flag.Duration("duracao", 0, "encerra depois deste tempo (0 = ate Ctrl+C)")
	flag.Parse()
	if !protocolo.CodigoSalaValido(*sala) {
		log.Fatal("informe -sala com o codigo que o agente mostrou no console")
	}

	u, err := url.Parse(*sinal)
	if err != nil {
		log.Fatal(err)
	}
	q := u.Query()
	q.Set("papel", "tecnico") // o codigo da sala vai na primeira mensagem, nunca na URL
	u.RawQuery = q.Encode()
	ws, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer ws.Close()
	entrar := protocolo.NovoSinal(protocolo.SinalEntrar)
	entrar.Sala = *sala
	if err := ws.WriteJSON(entrar); err != nil {
		log.Fatal(err)
	}

	conf := webrtc.Configuration{}
	if *stun != "" {
		conf.ICEServers = []webrtc.ICEServer{{URLs: []string{*stun}}}
	}
	pc, err := webrtc.NewPeerConnection(conf)
	if err != nil {
		log.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		log.Fatal(err)
	}
	if _, err := pc.CreateDataChannel(protocolo.CanalEntrada, nil); err != nil {
		log.Fatal(err)
	}

	var bytes, quadros atomic.Int64
	inicio := time.Now()
	var primeira atomic.Bool
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			p, _, err := t.ReadRTP()
			if err != nil {
				return
			}
			if primeira.CompareAndSwap(false, true) {
				log.Printf("primeiro pacote de video em %d ms", time.Since(inicio).Milliseconds())
			}
			bytes.Add(int64(len(p.Payload)))
			if p.Marker {
				quadros.Add(1)
			}
		}
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) { log.Printf("conexao: %s", s) })
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		j, _ := json.Marshal(c.ToJSON())
		sig := protocolo.NovoSinal(protocolo.SinalCandidato)
		sig.Candidato = j
		_ = ws.WriteJSON(sig)
	})

	go func() {
		for {
			_, dados, err := ws.ReadMessage()
			if err != nil {
				return
			}
			s, err := protocolo.DecodificarSinal(dados)
			if err != nil {
				continue
			}
			switch s.Tipo {
			case protocolo.SinalErro:
				log.Fatal("entrada recusada pela sinalizacao")
			case protocolo.SinalPar:
				if s.Presente != nil && *s.Presente {
					of, err := pc.CreateOffer(nil)
					if err != nil {
						log.Fatal(err)
					}
					if err := pc.SetLocalDescription(of); err != nil {
						log.Fatal(err)
					}
					oferta := protocolo.NovoSinal(protocolo.SinalOferta)
					oferta.SDP = of.SDP
					_ = ws.WriteJSON(oferta)
				}
			case protocolo.SinalResposta:
				_ = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: s.SDP})
			case protocolo.SinalCandidato:
				var c webrtc.ICECandidateInit
				if json.Unmarshal(s.Candidato, &c) == nil {
					_ = pc.AddICECandidate(c)
				}
			}
		}
	}()

	sair := make(chan os.Signal, 1)
	signal.Notify(sair, os.Interrupt)
	var fim <-chan time.Time
	if *duracao > 0 {
		fim = time.After(*duracao)
	}
	tick := time.NewTicker(5 * time.Second)
	for {
		select {
		case <-tick.C:
			b, f := bytes.Swap(0), quadros.Swap(0)
			log.Printf("recebido: %.0f kbps, %.1f quadros/s", float64(b)*8/5/1000, float64(f)/5)
		case <-sair:
			return
		case <-fim:
			return
		}
	}
}
