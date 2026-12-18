package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Sessao SEM SUPERVISAO (2.3.65.25.8 itens 3 e 4): o pedido foi assinado pelo servidor para uma loja que o dono ja autorizou, entao nao ha Aceitar. Depois do
// DTLS, o tecnico digita a senha no navegador e ela vai SO pelo DataChannel (nunca pela sinalizacao, Edge ou Worker). O programa a confere localmente
// (Argon2id; 5 erros = 15 minutos de bloqueio) e so entao libera video E mouse/teclado, sem a segunda pergunta. Sem senha certa em 2 minutos a sessao cai.
//
// ANTES de pedir a senha (2.3.65.25.7 passo 7), as duas conferencias das impressoes DTLS, para quem controla a sinalizacao nao poder se colocar no meio do
// DTLS e capturar a senha: (1) o programa manda a SUA impressao DTLS assinada com a chave do computador (o navegador a confere com a chave publica lida do
// banco); (2) o tecnico manda o ATESTADO assinado pelo servidor da impressao DTLS dele, e o programa o confere contra o DTLS real. Falta de qualquer
// peca (chave do servidor, assinatura do computador, atestado) derruba a sessao: a senha nunca e pedida.

// semSupSessao e o que a sessao precisa do acesso sem supervisao.
type semSupSessao struct {
	Loja string
	// Verificar confere senha e codigo (conta.Autenticador via SemSupervisao).
	Verificar func(senha, totp string) error
	TOTP      bool
	// Resultado avisa o servidor (assinado, melhor esforco) se a senha foi certa ou errada; roda em goroutine.
	Resultado func(correta bool)
	// Publicas: chaves publicas do servidor (fixas no binario) que conferem o atestado do tecnico.
	Publicas map[string]string
	// AssinarImpressao assina a impressao DTLS do programa com a chave do computador (sessao, impressao AA:BB:..., carimbo em segundos Unix).
	AssinarImpressao func(sessaoID, impressao string, carimbo int64) ([]byte, error)
	// Agora e o relogio (nulo = time.Now); so os testes o trocam.
	Agora func() time.Time
}

func (ss *semSupSessao) agora() time.Time {
	if ss.Agora != nil {
		return ss.Agora()
	}
	return time.Now()
}

// senhaRecebida e a mensagem "senha" do tecnico ja decodificada.
type senhaRecebida struct{ senha, totp string }

// aoMensagemSenha entrega a mensagem "senha" a quem espera por ela; a senha nunca e registrada em log. Devolve true se a mensagem era de senha.
func (s *Sessao) aoMensagemSenha(dados []byte) bool {
	if s.cfg.semSup == nil {
		return false
	}
	m, err := protocolo.DecodificarSenha(dados)
	if err != nil {
		return false
	}
	select {
	case s.senhaCh <- senhaRecebida{senha: m.S, totp: m.CT}:
	default: // ja ha uma tentativa na fila: descarta (o tecnico espera a resposta antes de tentar de novo)
	}
	return true
}

// aoMensagemAtestado entrega o atestado do tecnico a quem espera por ele. Devolve true se a mensagem era um atestado bem formado.
func (s *Sessao) aoMensagemAtestado(dados []byte) bool {
	if s.cfg.semSup == nil {
		return false
	}
	m, err := protocolo.DecodificarAtestado(dados)
	if err != nil {
		return false
	}
	select {
	case s.atestadoCh <- m:
	default: // ja ha um atestado na fila: so o primeiro vale
	}
	return true
}

// conferirAtestado confere o atestado contra a chave fixa do servidor, esta sessao e a impressao DTLS REAL do tecnico (a do SDP que o Pion conferiu).
func (s *Sessao) conferirAtestado(m protocolo.Mensagem) error {
	ss, v := s.cfg.semSup, s.cfg.verif
	impT, _, err := v.impressoes()
	if err != nil {
		return err
	}
	a := servidor.Atestado{Kid: m.Kid, Sessao: m.Sess, Impressao: m.Imp, Exp: m.Exp, Assinatura: m.Sig}
	return a.Verificar(ss.Publicas, v.sid, impT, ss.agora())
}

// mensagemImpressaoAgente monta a mensagem "imp_agente": a impressao DTLS do programa assinada com a chave do computador.
func (s *Sessao) mensagemImpressaoAgente() (protocolo.Mensagem, error) {
	ss, v := s.cfg.semSup, s.cfg.verif
	if ss.AssinarImpressao == nil {
		return protocolo.Mensagem{}, errors.New("sem chave do computador para assinar a impressao")
	}
	_, impA, err := v.impressoes()
	if err != nil {
		return protocolo.Mensagem{}, err
	}
	car := ss.agora().Unix()
	sig, err := ss.AssinarImpressao(v.sid, impA, car)
	if err != nil {
		return protocolo.Mensagem{}, err
	}
	return protocolo.Mensagem{T: protocolo.ImpressaoAgente, Sess: v.sid, Imp: impA, Car: car, Sig: base64.RawURLEncoding.EncodeToString(sig)}, nil
}

func (s *Sessao) enviarMsg(enviar func(string), m protocolo.Mensagem) {
	m.V = protocolo.Versao
	b, _ := json.Marshal(m)
	enviar(string(b))
}

// autenticarSemSupervisao roda no lugar de confirmarCodigo: revela o nonce (o navegador confere o compromisso e calcula o codigo), pede a senha, confere e libera.
// Bloqueia ate o fim da autenticacao; qualquer falha derruba a sessao sem liberar nada.
func (s *Sessao) autenticarSemSupervisao(enviar func(string)) {
	ss := s.cfg.semSup
	v := s.cfg.verif
	if ss == nil || v == nil || v.Codigo() == "" {
		log.Print("sem supervisao: falta o codigo de verificacao; encerrando a sessao")
		s.Fechar()
		return
	}
	imp, err := s.mensagemImpressaoAgente()
	if err != nil || len(ss.Publicas) == 0 {
		log.Print("sem supervisao: nao foi possivel assinar a impressao do DTLS; encerrando a sessao")
		s.Fechar()
		return
	}
	prazo := time.NewTimer(prazoConfirmacao)
	defer prazo.Stop()
	s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.SASRevelar, N: v.nonce})
	s.enviarMsg(enviar, imp)
	// A senha so e pedida depois do atestado do tecnico conferido (impressao DTLS dele assinada pelo servidor).
	select {
	case <-s.ctx.Done():
		return
	case <-prazo.C:
		log.Print("sem supervisao: o atestado do tecnico nao chegou a tempo; sessao encerrada")
		s.Fechar()
		return
	case a := <-s.atestadoCh:
		if err := s.conferirAtestado(a); err != nil {
			log.Printf("sem supervisao: atestado do tecnico recusado (%v); sessao encerrada", err)
			s.Fechar()
			return
		}
	}
	s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.SenhaPedir, Totp: ss.TOTP})
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-prazo.C:
			log.Print("sem supervisao: a senha nao foi digitada a tempo; sessao encerrada")
			s.Fechar()
			return
		case t := <-s.senhaCh:
			err := ss.Verificar(t.senha, t.totp)
			t.senha, t.totp = "", ""
			if err == nil {
				if ss.Resultado != nil {
					go ss.Resultado(true)
				}
				s.liberarSemSupervisao(enviar)
				return
			}
			var te *conta.ErroTentativa
			var eb *conta.ErroBloqueado
			errou := errors.As(err, &te)
			if errou && ss.Resultado != nil {
				go ss.Resultado(false)
			}
			switch {
			case errou && !te.Bloqueou:
				log.Printf("sem supervisao: senha errada (%d tentativas restantes)", te.Restantes)
				s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.SenhaErrada, R: te.Restantes})
				continue
			case errou: // errou a quinta vez
				s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.Bloqueado, Ate: time.Now().Add(conta.TempoBloqueio).Unix()})
			case errors.As(err, &eb):
				s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.Bloqueado, Ate: eb.Ate.Unix()})
			default:
				log.Print("sem supervisao: nao foi possivel conferir a senha; sessao encerrada")
			}
			time.Sleep(200 * time.Millisecond) // deixa a mensagem sair antes de fechar o canal
			s.Fechar()
			return
		}
	}
}

// liberarSemSupervisao e o "sim" da senha: libera video e, se o controle foi concedido, mouse e teclado sem a segunda pergunta local.
func (s *Sessao) liberarSemSupervisao(enviar func(string)) {
	if s.fechada.Load() {
		return
	}
	s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.SenhaOk})
	s.retido.Store(false)
	s.aoLiberarVideo()
	s.forcarChave.Store(true)
	s.enviarMsg(enviar, protocolo.Mensagem{T: protocolo.Liberado})
	log.Print("sem supervisao: senha conferida, video liberado")
	s.iniciarCaptura()
	if s.amb.injetor != nil {
		s.ligarEntrada()
	}
}

// semSupAoAbrirCanal liga a autenticacao ao abrir do DataChannel (uma unica vez).
func (s *Sessao) semSupAoAbrirCanal(dc *webrtc.DataChannel) {
	var uma sync.Once
	rodar := func() {
		uma.Do(func() { go s.autenticarSemSupervisao(func(texto string) { _ = dc.SendText(texto) }) })
	}
	dc.OnOpen(rodar)
	if dc.ReadyState() == webrtc.DataChannelStateOpen {
		rodar()
	}
}
