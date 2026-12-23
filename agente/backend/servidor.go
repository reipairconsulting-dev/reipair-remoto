package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// IntervaloVivo e de quanto em quanto tempo o programa manda o "vivo" (variavel so para os testes).
var IntervaloVivo = 2 * time.Second

// Ui e o que o PROGRAMA faz a pedido do backend: tudo o que mostra algo ao dono do computador ou usa uma chave do usuario. No Windows e a janela de
// verdade; nos testes e uma interface falsa (nenhum teste abre janela).
type Ui interface {
	// Aviso: indicador visivel de sessao ativa (ativo) e se mouse e teclado do tecnico estao liberados (controle). Devolve true so quando a janela
	// EXISTE (ativo) ou ja saiu (inativo); o backend nao libera nada antes desse "ok".
	Aviso(ativo, controle bool) bool
	// ConfirmarCodigo mostra o codigo de verificacao e bloqueia ate a resposta; so "Sim" libera.
	ConfirmarCodigo(codigo string) bool
	// ConfirmarControle e a segunda pergunta (liberar mouse e teclado); so "Sim" libera.
	ConfirmarControle() bool
	// FaixaSem mostra a faixa fixa do acesso sem supervisao; encerrar roda quando o dono clica em Encerrar. Devolve a funcao que fecha a faixa e se a
	// faixa existe de fato (ok).
	FaixaSem(loja string, encerrar func()) (fechar func(), ok bool)
	// Vivo roda algo na thread da interface e devolve true se ela respondeu agora (false = interface travada). O Servidor so manda o "vivo" quando
	// isto devolve true.
	Vivo() bool
	// VerificarSenha confere senha e codigo do autenticador do tecnico (Argon2id local; 5 erros = 15 minutos de bloqueio).
	VerificarSenha(senha, totp string) ResSenha
	// Resultado avisa o servidor, assinado com a chave do computador, se a senha foi certa ou errada (melhor esforco).
	Resultado(correta bool)
	// AssinarImpressao assina a impressao DTLS do agente com a chave do computador.
	AssinarImpressao(sessao, imp string, car int64) ([]byte, error)
	// Ticket devolve um ticket rr1 novo da sessao (reconexao da sinalizacao).
	Ticket(ctx context.Context) (string, error)
	// Estado e um texto curto de acompanhamento.
	Estado(texto string)
	// Dados liga copiar, colar e arquivos do usuario; enviar manda um quadro ao tecnico. Nulo = sem o recurso.
	Dados(enviar func(binario bool, quadro []byte) error) Dados
}

// Dados recebe os quadros do canal "dados" do tecnico.
type Dados interface {
	Receber(binario bool, quadro []byte)
	Fechar()
}

func msgDados(binario bool, q []byte) Msg {
	return Msg{T: TDados, Bin: binario, D: base64.StdEncoding.EncodeToString(q)}
}

// ErrFimSemAviso: o pipe do backend acabou sem o aviso "fim" (o backend caiu). Quem serve tira a faixa e encerra a sessao.
var ErrFimSemAviso = errors.New("o backend terminou sem avisar")

// Servidor e o lado do PROGRAMA da conversa com o backend: recebe os pedidos, despacha para a Ui e responde. Pedidos que bloqueiam (as perguntas ao dono)
// rodam em goroutine propria, para o resto da conversa (por exemplo "faixa_fechar") nao esperar a resposta do dono.
type Servidor struct {
	rw     io.ReadWriteCloser
	leitor *Leitor
	ui     Ui

	wmu     sync.Mutex
	uma     sync.Once
	fechado atomic.Bool   // Fechar ja rodou: erro de escrita depois disso e esperado, nao e falha
	fim     chan struct{} // fecha junto com o pipe
	pend    Pendentes     // pedidos do programa ao backend (encerrar_espera)
	vivo    time.Duration // IntervaloVivo na criacao: o batimento nunca le a variavel global

	mu         sync.Mutex
	fechaFaixa func()
}

// NovoServidor envolve o pipe ja conectado e conferido (o programa confere quem criou o pipe antes de mandar qualquer byte).
func NovoServidor(rw io.ReadWriteCloser, ui Ui) *Servidor {
	return &Servidor{rw: rw, leitor: NovoLeitor(rw), ui: ui, fim: make(chan struct{}), vivo: IntervaloVivo}
}

func (s *Servidor) enviar(m Msg) error {
	b, err := Codificar(m)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	_, err = s.rw.Write(b)
	s.wmu.Unlock()
	return err
}

// Iniciar manda a primeira mensagem: a sessao e o ticket inicial (por aqui, nunca na linha de comando) e o que o pedido assinado e o aceite concederam.
func (s *Servidor) Iniciar(m Msg) error {
	m.T = TIniciar
	return s.enviar(m)
}

// Encerrar pede ao backend que feche a sessao (botao Encerrar da faixa ou janela do programa fechada).
func (s *Servidor) Encerrar() error { return s.enviar(Msg{T: TEncerrar}) }

// Fechar derruba o pipe (o backend ve o fim e fecha a sessao na hora). Idempotente.
func (s *Servidor) Fechar() {
	s.uma.Do(func() {
		s.fechado.Store(true)
		_ = s.rw.Close()
		close(s.fim)
	})
}

// prazoEncerrarEspera: quanto o programa espera a decisao do backend (variavel so para os testes).
var prazoEncerrarEspera = 3 * time.Second

// EncerrarEspera pede ao backend que encerre a sessao se ela so estiver esperando a volta do tecnico. Quem decide e o backend, que sabe se ha tecnico
// conectado. Devolve true se a sessao acabou (ou a conversa ja tinha acabado) e false se ela continua ou se nao houve resposta.
func (s *Servidor) EncerrarEspera() bool {
	id, resp, _ := s.pend.Novo()
	defer s.pend.Cancelar(id)
	if err := s.enviar(Msg{T: TEncerrarEspera, ID: id}); err != nil {
		return s.fechado.Load()
	}
	t := time.NewTimer(prazoEncerrarEspera)
	defer t.Stop()
	select {
	case r := <-resp:
		return r.Ok
	case <-s.fim:
		return true
	case <-t.C:
		return false
	}
}

// responder envia a resposta; erro de envio nao e ignorado: o pipe esta quebrado, entao registra e derruba a conversa (o backend ve o fim e fecha a sessao).
func (s *Servidor) responder(m Msg) {
	if err := s.enviar(m); err != nil && !s.fechado.Load() {
		log.Printf("backend (programa): falha ao responder ao backend (%v); fechando a conversa", err)
		s.Fechar()
	}
}

// batimento manda o "vivo" a cada IntervaloVivo enquanto a interface responder. Sem resposta da interface nada e enviado (o backend decide).
func (s *Servidor) batimento(pare <-chan struct{}) {
	t := time.NewTicker(s.vivo)
	defer t.Stop()
	for {
		if s.ui.Vivo() {
			if err := s.enviar(Msg{T: TVivo}); err != nil {
				if !s.fechado.Load() {
					log.Printf("backend (programa): falha ao enviar o vivo (%v); fechando a conversa", err)
					s.Fechar()
				}
				return
			}
		}
		select {
		case <-pare:
			return
		case <-t.C:
		}
	}
}

// Servir atende o backend ate o aviso "fim" (devolve nil), o fim do pipe sem aviso (ErrFimSemAviso) ou ctx acabar (ctx.Err()). Ao sair fecha a faixa
// que ficou aberta e o pipe.
func (s *Servidor) Servir(ctx context.Context) error {
	pare := make(chan struct{})
	defer close(pare)
	go func() {
		select {
		case <-ctx.Done():
			s.Fechar() // solta a leitura pendente
		case <-pare:
		}
	}()
	rctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	go s.batimento(pare)
	// So a goroutine da leitura mexe em dados. Fecha DEPOIS do pipe (defer anterior ao dele): um envio preso na escrita ja se soltou.
	var dados Dados
	fecharDados := func() {
		if dados != nil {
			dados.Fechar()
			dados = nil
		}
	}
	defer fecharDados()
	defer s.Fechar()
	defer s.fecharFaixa()
	for {
		m, err := s.leitor.Ler()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrFimSemAviso
		}
		switch m.T {
		case TAviso:
			// Em linha (a ordem dos avisos importa); a resposta "ok" so sai depois de a janela existir. Interface travada: o backend nao recebe o ok
			// e encerra a sessao pelo prazo.
			s.responder(Msg{T: TResp, ID: m.ID, Ok: s.ui.Aviso(m.Ativo, m.Controle)})
		case TEstado:
			s.ui.Estado(m.Texto)
		case TFaixaSem:
			s.fecharFaixa()
			f, ok := s.ui.FaixaSem(m.Loja, func() { _ = s.Encerrar() })
			s.mu.Lock()
			s.fechaFaixa = f
			s.mu.Unlock()
			s.responder(Msg{T: TResp, ID: m.ID, Ok: ok})
		case TFaixaFechar:
			s.fecharFaixa()
		case TResultadoSenha:
			go s.ui.Resultado(m.Correta)
		case TConfirmarCodigo:
			go func(id uint64, codigo string) {
				s.responder(Msg{T: TResp, ID: id, Ok: s.ui.ConfirmarCodigo(codigo)})
			}(m.ID, m.Codigo)
		case TConfirmarControle:
			go func(id uint64) { s.responder(Msg{T: TResp, ID: id, Ok: s.ui.ConfirmarControle()}) }(m.ID)
		case TVerificarSenha:
			go func(id uint64, senha, totp string) {
				r := s.ui.VerificarSenha(senha, totp)
				out := Msg{T: TResp, ID: id, Res: r.Res, R: r.Restantes, Bloqueou: r.Bloqueou}
				if !r.Ate.IsZero() {
					out.Ate = r.Ate.Unix()
				}
				s.responder(out)
			}(m.ID, m.S, m.CT)
		case TAssinarImpressao:
			go func(id uint64, m Msg) {
				sig, err := s.ui.AssinarImpressao(m.Sessao, m.Imp, m.Car)
				if err != nil || len(sig) == 0 {
					s.responder(Msg{T: TResp, ID: id, Erro: "sem assinatura"})
					return
				}
				s.responder(Msg{T: TResp, ID: id, Sig: base64.RawURLEncoding.EncodeToString(sig)})
			}(m.ID, m)
		case TTicket:
			go func(id uint64) {
				t, err := s.ui.Ticket(rctx)
				if err != nil || t == "" {
					s.responder(Msg{T: TResp, ID: id, Erro: "sem ticket"})
					return
				}
				s.responder(Msg{T: TResp, ID: id, Ticket: t})
			}(m.ID)
		case TDadosAbrir:
			fecharDados()
			dados = s.ui.Dados(func(binario bool, q []byte) error { return s.enviar(msgDados(binario, q)) })
		case TDadosFechar:
			fecharDados()
		case TDados:
			if q, err := base64.StdEncoding.DecodeString(m.D); err == nil && dados != nil {
				dados.Receber(m.Bin, q)
			}
		case TResp:
			_ = s.pend.Entregar(m) // resposta atrasada: descartada
		case TFim:
			return nil
		default:
			// O resto nao e do backend para o programa: ignorados.
		}
	}
}

func (s *Servidor) fecharFaixa() {
	s.mu.Lock()
	f := s.fechaFaixa
	s.fechaFaixa = nil
	s.mu.Unlock()
	if f != nil {
		f()
	}
}
