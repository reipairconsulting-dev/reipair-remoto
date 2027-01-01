package main

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/dados"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Sessao e uma conexao WebRTC com um tecnico: uma trilha de video e o
// DataChannel "entrada".
//
// Entrada (mouse e teclado) so liga depois que o dono do computador responde
// "Sim" a uma pergunta local (S3) e a flag -entrada foi usada; enquanto houver
// sessao ha um aviso visivel na tela.
type Sessao struct {
	cfg      config
	amb      ambiente
	pc       *webrtc.PeerConnection
	track    *webrtc.TrackLocalStaticSample
	enviarWS func(any)

	ctx      context.Context
	cancelar context.CancelFunc

	dcTela      atomic.Pointer[webrtc.DataChannel]  // canal "entrada" aberto: leva o aviso "tela_segura" ao tecnico
	desp        atomic.Pointer[entrada.Despachante] // nil ate o dono autorizar
	fechada     atomic.Bool
	pausada     atomic.Bool // Disconnected: so pausa a captura, nao cancela (R2)
	retido      atomic.Bool // A2: true ate o dono confirmar o codigo de verificacao (video e entrada retidos)
	forcarChave atomic.Bool
	perda       atomic.Int64 // ultima fracao de perda informada pelo navegador (0 a 255)

	remotoOk  bool
	pendentes []webrtc.ICECandidateInit

	logEntrada *logLimitado
	senhaCh    chan senhaRecebida      // acesso sem supervisao: tentativas de senha vindas do DataChannel
	atestadoCh chan protocolo.Mensagem // acesso sem supervisao: atestado do tecnico (impressao DTLS assinada pelo servidor)
	dadosMu    sync.Mutex              // protege dcDados e dados
	dcDados    *webrtc.DataChannel     // canal "dados" do tecnico, ja aberto
	dados      canalDados              // copiar, colar e arquivos; so existe com o controle liberado
	fechaFaixa func()                  // acesso sem supervisao: fecha a faixa "Loja X esta acessando este computador"

	avisoMu    sync.Mutex // serializa o aviso visivel contra Fechar
	mu         sync.Mutex // protege capRodando e limites
	capRodando bool
	limites    image.Rectangle
	wg         sync.WaitGroup // goroutine de captura (Fechar espera)

	// Pontos de troca para teste.
	ciclo    func() error    // uma rodada de captura; padrao cicloCaptura
	fecharPC func()          // padrao: pc.Close
	espera   func() *backoff // espera entre rodadas com erro
	pedirOk  func() bool     // pergunta local; padrao amb.confirmar
}

func novaSessaoBase(cfg config, amb ambiente, enviarWS func(any)) *Sessao {
	ctx, cancelar := context.WithCancel(context.Background())
	if amb.aviso == nil {
		amb.aviso = semAviso{}
	}
	s := &Sessao{cfg: cfg, amb: amb, enviarWS: enviarWS, ctx: ctx, cancelar: cancelar,
		logEntrada: novoLogLimitado(2 * time.Second), senhaCh: make(chan senhaRecebida, 1), atestadoCh: make(chan protocolo.Mensagem, 1)}
	s.retido.Store(cfg.verif != nil)
	s.ciclo = s.cicloCaptura
	s.espera = func() *backoff { return novoBackoff(200*time.Millisecond, 10*time.Second) }
	s.pedirOk = amb.confirmar
	s.fecharPC = func() {
		if s.pc != nil {
			_ = s.pc.Close()
		}
	}
	return s
}

// ajusteICE e nulo em producao. Os testes o definem (TestMain) para o ICE usar so 127.0.0.1.
var ajusteICE func(*webrtc.SettingEngine)

func NovaSessao(cfg config, amb ambiente, enviarWS func(any)) (*Sessao, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	ir := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(me, ir); err != nil {
		return nil, err
	}
	opcoes := []func(*webrtc.API){webrtc.WithMediaEngine(me), webrtc.WithInterceptorRegistry(ir)}
	// I1: o mDNS do pion faz bind em 0.0.0.0:5353 (e aciona o Firewall); aqui nao e usado, entao fica desligado em producao e nos testes.
	var se webrtc.SettingEngine
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	if ajusteICE != nil { // so os testes definem: ICE restrito ao loopback, sem abrir socket em todas as interfaces
		ajusteICE(&se)
	}
	opcoes = append(opcoes, webrtc.WithSettingEngine(se))
	api := webrtc.NewAPI(opcoes...)
	conf := webrtc.Configuration{}
	if cfg.certificado != nil { // A3: certificado estavel por conexao de sinalizacao
		conf.Certificates = []webrtc.Certificate{*cfg.certificado}
	}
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
	s := novaSessaoBase(cfg, amb, enviarWS)
	s.pc, s.track = pc, track

	// Pedidos de quadro-chave do navegador (PLI/FIR).
	go func() {
		for {
			pkts, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range pkts {
				switch r := p.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					s.forcarChave.Store(true)
				case *rtcp.ReceiverReport:
					for _, rep := range r.Reports {
						s.perda.Store(int64(rep.FractionLost))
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
		sig := protocolo.NovoSinal(protocolo.SinalCandidato)
		sig.Candidato = j
		s.enviarWS(sig)
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("conexao: %s", st)
		s.estadoMudou(st)
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == dados.Canal {
			s.aoAbrirDados(dc)
			return
		}
		if dc.Label() != protocolo.CanalEntrada {
			return
		}
		log.Printf("DataChannel %q aberto", dc.Label())
		s.dcTela.Store(dc)
		if seg := s.amb.seguidor; seg != nil {
			seg.DefinirAviso(s.enviarTelaSegura)
			defer seg.Reenviar() // um tecnico que entrou agora ainda nao conhece o estado atual
		}
		if s.cfg.semSup != nil && s.cfg.verif != nil {
			s.semSupAoAbrirCanal(dc) // sem supervisao: revela o nonce e pede a SENHA ao tecnico (nao ha dono para confirmar o codigo)
		} else if s.cfg.verif != nil {
			s.aoAbrirCanal(dc) // A1/A2: revela o nonce e pede ao dono que confirme o codigo
		}
		if d := s.desp.Load(); d != nil {
			d.Reabrir() // canal novo depois de uma queda
		}
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if !msg.IsString {
				return
			}
			if s.aoMensagemSenha(msg.Data) || s.aoMensagemAtestado(msg.Data) {
				return
			}
			s.tratarMensagem(msg.Data, func(texto string) { _ = dc.SendText(texto) })
		})
		dc.OnClose(func() {
			if d := s.desp.Load(); d != nil {
				d.LiberarTudo()
			}
		})
	})

	s.iniciar()
	return s, nil
}

// iniciar mostra o aviso de sessao ativa e, se a entrada foi pedida, pergunta
// ao dono do computador (sem bloquear a sinalizacao).
func (s *Sessao) iniciar() {
	if a, ok := s.amb.aviso.(interface{ AoEncerrar(func()) }); ok {
		a.AoEncerrar(func() { s.Fechar() })
	}
	s.amb.aviso.Atualizar(true, false)
	if s.cfg.semSup != nil && s.amb.faixaSem != nil {
		// Em TODA sessao sem supervisao o icone ao lado do relogio diz o nome da loja e tem "Encerrar acesso", que fecha a sessao.
		s.fechaFaixa = s.amb.faixaSem(s.cfg.semSup.Loja, func() { go s.Fechar() })
	}
	if s.cfg.verif != nil {
		log.Print("aguardando o dono confirmar o codigo de verificacao (video e entrada retidos)")
		s.vigiarConfirmacao()
		return
	}
	s.aoLiberarVideo() // sem verificacao nada fica retido
	if s.amb.injetor != nil && s.pedirOk != nil {
		go s.pedirEntrada()
	} else {
		log.Print("entrada desligada (sem -entrada): o tecnico so ve a tela")
	}
}

// aoLiberarVideo avisa o ambiente que video e entrada deixaram de ser retidos (chamado logo depois de retido virar false).
func (s *Sessao) aoLiberarVideo() {
	if f := s.amb.aoLiberar; f != nil && !s.fechada.Load() {
		f()
	}
}

// pedirEntrada faz a pergunta local e, so com "Sim", liga o despachante.
func (s *Sessao) pedirEntrada() {
	if !s.pedirOk() {
		log.Print("dono do computador NAO liberou o controle: o tecnico so ve a tela")
		return
	}
	s.ligarEntrada()
}

// ligarEntrada liga o despachante de mouse e teclado. Na sessao assistida so roda depois do "Sim" local (S3); na sessao sem supervisao, depois da senha certa.
func (s *Sessao) ligarEntrada() {
	if s.fechada.Load() {
		return
	}
	s.mu.Lock()
	b := s.limites
	s.mu.Unlock()
	if b.Empty() && s.amb.limites != nil {
		if lb, err := s.amb.limites(); err == nil {
			b = lb
		}
	}
	d := entrada.NovoDespachante(s.amb.injetor, s.amb.geometria(b))
	s.desp.Store(d)
	if s.fechada.Load() { // a sessao acabou enquanto a caixa estava aberta
		d.Encerrar()
		return
	}
	if seg := s.amb.seguidor; seg != nil {
		seg.LiberarEntrada() // so agora a entrada pode ir ao ajudante da tela segura
	}
	s.avisoMu.Lock()
	if !s.fechada.Load() {
		s.amb.aviso.Atualizar(true, true)
	}
	s.avisoMu.Unlock()
	log.Print("dono do computador LIBEROU o controle de mouse e teclado")
	s.ligarDados()
}

// aoAbrirDados guarda o canal "dados". Ele so passa a valer quando o controle for liberado (ligarDados); antes disso tudo o que chega e descartado.
func (s *Sessao) aoAbrirDados(dc *webrtc.DataChannel) {
	dc.OnOpen(func() {
		s.dadosMu.Lock()
		if s.dcDados == nil {
			s.dcDados = dc
		}
		s.dadosMu.Unlock()
		s.ligarDados()
	})
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		s.dadosMu.Lock()
		d := s.dados
		if s.dcDados != dc {
			d = nil
		}
		s.dadosMu.Unlock()
		if d != nil {
			d.Receber(!m.IsString, m.Data)
		}
	})
	dc.OnClose(func() {
		s.dadosMu.Lock()
		meu := s.dcDados == dc
		s.dadosMu.Unlock()
		if meu {
			go s.fecharDados()
		}
	})
}

// ligarDados abre copiar, colar e arquivos quando as duas coisas ja aconteceram: canal aberto e controle liberado pelo dono (ou senha aceita).
func (s *Sessao) ligarDados() {
	s.dadosMu.Lock()
	defer s.dadosMu.Unlock()
	dc := s.dcDados
	if s.amb.dados == nil || dc == nil || s.dados != nil || s.desp.Load() == nil || s.retido.Load() || s.fechada.Load() {
		return
	}
	s.dados = s.amb.dados(func(binario bool, q []byte) error {
		if binario {
			return dc.Send(q)
		}
		return dc.SendText(string(q))
	})
}

func (s *Sessao) fecharDados() {
	s.dadosMu.Lock()
	d := s.dados
	s.dados, s.dcDados = nil, nil
	s.dadosMu.Unlock()
	if d != nil {
		d.Fechar()
	}
}

// tratarMensagem valida e aplica uma mensagem do DataChannel. responder envia
// texto de volta pelo mesmo canal (pong).
func (s *Sessao) tratarMensagem(dados []byte, responder func(string)) {
	m, err := protocolo.Decodificar(dados)
	if err != nil {
		s.logEntrada.Printf("entrada recusada: %v", err)
		return
	}
	if m.T == protocolo.Ping {
		resp, _ := json.Marshal(protocolo.Mensagem{V: protocolo.Versao, T: protocolo.Pong, TS: m.TS})
		responder(string(resp))
		return
	}
	d := s.desp.Load()
	if d == nil {
		s.logEntrada.Printf("entrada ignorada: o dono do computador nao liberou o controle")
		return
	}
	if m.T == protocolo.CtrlAltDel {
		// Mesma regra da entrada: so com o controle liberado. No backend SYSTEM (0.7) quem executa e o proprio backend (SendSAS, via amb.ctrlAltDel); no
		// programa, o ajudante do servico; sem nenhum dos dois, nada acontece (registrado).
		if f := s.amb.ctrlAltDel; f != nil {
			f()
			return
		}
		if seg := s.amb.seguidor; seg == nil || !seg.conexao.Load().CtrlAltDel() {
			s.logEntrada.Printf("Ctrl+Alt+Del pedido, mas o ajudante do servico nao esta disponivel")
		}
		return
	}
	d.Tratar(m)
}

// estadoMudou reage ao estado da conexao WebRTC (R2, S5):
//   - Connected: retoma (ou inicia) a captura e volta a aceitar entrada;
//   - Disconnected: so PAUSA a captura (a conexao pode voltar sozinha) e solta
//     teclas e botoes; nao cancela nada;
//   - Failed/Closed: fim da sessao.
func (s *Sessao) estadoMudou(st webrtc.PeerConnectionState) {
	switch st {
	case webrtc.PeerConnectionStateConnected:
		s.pausada.Store(false)
		s.forcarChave.Store(true)
		if d := s.desp.Load(); d != nil {
			d.Reabrir()
		}
		s.iniciarCaptura()
	case webrtc.PeerConnectionStateDisconnected:
		s.pausada.Store(true)
		if d := s.desp.Load(); d != nil {
			d.LiberarTudo()
		}
	case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
		if d := s.desp.Load(); d != nil {
			d.LiberarTudo()
		}
		go s.Fechar() // fora do callback do pion, para nao travar o Close
	}
}

// iniciarCaptura liga a captura se nao houver uma rodando (substitui o antigo
// sync.Once: depois de um erro ela pode recomecar, ver supervisionar).
func (s *Sessao) iniciarCaptura() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fechada.Load() || s.capRodando || s.ctx.Err() != nil || s.retido.Load() {
		return
	}
	s.capRodando = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.supervisionar()
		s.mu.Lock()
		s.capRodando = false
		s.mu.Unlock()
	}()
}

// supervisionar repete a captura enquanto a sessao viver: se uma rodada acaba
// com erro (encoder, monitor que sumiu, DXGI perdido), espera um tempo
// crescente e recomeca; a espera volta ao minimo depois de uma rodada longa.
func (s *Sessao) supervisionar() {
	bo := s.espera()
	for s.ctx.Err() == nil {
		inicio := time.Now()
		err := s.ciclo()
		if s.ctx.Err() != nil || err == nil {
			return
		}
		if errors.Is(err, errTrocouDesktop) {
			// Troca de area de trabalho nao e falha: recomeca ja, sem a espera crescente.
			bo.zerar()
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(30 * time.Millisecond):
			}
			continue
		}
		if time.Since(inicio) > 15*time.Second {
			bo.zerar()
		}
		d := bo.proxima()
		log.Printf("captura: %v (recomecando em %s)", err, d)
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

func (s *Sessao) definirLimites(b image.Rectangle) {
	s.mu.Lock()
	s.limites = b
	s.mu.Unlock()
	if d := s.desp.Load(); d != nil && s.amb.geometria != nil {
		d.AtualizarGeometria(s.amb.geometria(b)) // monitor mudou: o mapeamento do mouse acompanha
	}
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
	sig := protocolo.NovoSinal(protocolo.SinalResposta)
	sig.SDP = resp.SDP
	if v := s.cfg.verif; v != nil { // A1: so o compromisso H(nonce) vai na resposta; o nonce so depois do DTLS
		if err := v.Responder(resp.SDP); err != nil {
			return err
		}
		sig.Compromisso = v.Compromisso()
	}
	s.enviarWS(sig)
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

// Fechar encerra a sessao (idempotente). Ordem (S4): cancela a captura, fecha o
// PeerConnection PRIMEIRO (nenhuma mensagem nova chega) e so entao solta tudo e
// encerra o despachante (nenhum evento atrasado reaperta uma tecla). Espera a
// goroutine de captura terminar e tira o aviso da tela.
func (s *Sessao) Fechar() {
	if s.fechada.Swap(true) {
		return
	}
	s.cancelar()
	s.fecharPC()
	s.fecharDados()
	if seg := s.amb.seguidor; seg != nil { // o ajudante nunca sobrevive a sessao: conexao fechada, nada continua capturando
		seg.DefinirAviso(nil)
		seg.Encerrar()
	}
	if d := s.desp.Load(); d != nil {
		d.Encerrar()
	}
	s.mu.Lock() // garante que um iniciarCaptura em curso ja fez o wg.Add
	s.mu.Unlock()
	s.wg.Wait()
	if d := s.desp.Load(); d != nil { // pedirEntrada pode ter guardado o despachante agora
		d.Encerrar()
	}
	s.avisoMu.Lock()
	s.amb.aviso.Atualizar(false, false)
	s.avisoMu.Unlock()
	if f := s.fechaFaixa; f != nil {
		s.fechaFaixa = nil
		f()
	}
}

// enviarTelaSegura avisa o tecnico do estado da area de trabalho (protocolo.TelaSegura). So depois de o dono liberar a sessao e com o canal aberto;
// o aviso nao tem segredo nem pixel.
func (s *Sessao) enviarTelaSegura(est string) {
	dc := s.dcTela.Load()
	if dc == nil || s.retido.Load() || s.fechada.Load() || !protocolo.EstadoTelaSeguraValido(est) {
		return
	}
	b, err := json.Marshal(protocolo.Mensagem{V: protocolo.Versao, T: protocolo.TelaSegura, Est: est})
	if err == nil {
		_ = dc.SendText(string(b))
	}
}
