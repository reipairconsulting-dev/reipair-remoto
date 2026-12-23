package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Backend SYSTEM por conexao (0.7, modelo AnyDesk). Este arquivo e a parte PURA (regras e adaptadores testados em qualquer computador); o que chama o
// Windows (pipes, token, area de trabalho, log) fica em backend_windows.go.
//
// O backend e o MESMO executavel ("ReiPairRemoto.exe -backend -canal=<nome>"), lancado pelo porteiro (o servico) como SYSTEM na sessao do console, UMA vez
// por conexao, e morre com ela. Tem a sua propria conexao WebRTC (sinalizacao, pion, captura DXGI da area de entrada, VP8, entrada, SendSAS). O que depende do
// usuario fica no programa: identidade (chaves em DPAPI do usuario), janelas, Aceitar/Recusar, senha sem supervisao, assinatura da impressao DTLS, ticket.

// Nomes e prazos do backend.
const (
	nomePipePorteiro      = "reipair-remoto-backend" // pipe do porteiro (fixo: o programa acha sem consultar ninguem)
	exeServicoNome        = "reipair-servico.exe"    // o porteiro: ao lado do programa, na pasta instalada
	prazoProgramaConectar = 30 * time.Second         // depois do "pronto", o programa tem este tempo para abrir o pipe do backend
	prazoIniciarPrograma  = 10 * time.Second         // e este para mandar o "iniciar"
)

// Codigos de saida do backend (o porteiro e o log registram).
const (
	saidaBackendOk          = 0
	saidaBackendSemSystem   = 2 // nao e SYSTEM: recusa rodar
	saidaBackendInicio      = 3 // falha ao preparar o processo (DLLs, sessao)
	saidaBackendRecusado    = 4 // configuracao ou autorizacao recusada
	saidaBackendSemPrograma = 5 // o programa nao conectou
)

// planoBackend e o que o backend decide fazer, a partir do pedido ASSINADO (conferido por ele mesmo) e do "iniciar" do programa. O programa so pode
// REDUZIR o que o pedido assinado concede, nunca ampliar.
type planoBackend struct {
	Sessao   string
	Loja     string // do pedido assinado
	Controle bool
	SemSup   bool
	TOTP     bool
}

// planejarBackend confere o "iniciar" contra a autorizacao assinada. Recusa se a sessao for outra ou se o programa disser um modo diferente do assinado
// (um programa adulterado nao pode trocar "com aceite" por "sem supervisao": pularia a confirmacao do codigo pelo dono).
func planejarBackend(au ajudante.Autorizacao, ini backend.Msg) (planoBackend, error) {
	if ini.Sessao != au.Sessao {
		return planoBackend{}, errors.New("o iniciar do programa e de outra sessao que a do pedido assinado")
	}
	if ini.SemSup != au.SemSup {
		return planoBackend{}, errors.New("o modo (com aceite / sem supervisao) do programa nao confere com o do pedido assinado")
	}
	if au.SemSup && au.Loja == "" {
		return planoBackend{}, errors.New("pedido sem supervisao sem loja")
	}
	return planoBackend{Sessao: au.Sessao, Loja: au.Loja, Controle: au.Controle && ini.Controle, SemSup: au.SemSup, TOTP: au.SemSup && ini.TOTP}, nil
}

// validarConfigBackend confere a configuracao do porteiro contra a realidade do processo: o usuario da sessao do console e o SID informado, e o programa
// (pid) tem de passar na conferencia de cliente (mesma sessao, mesmo executavel).
func validarConfigBackend(m backend.Msg, sidSessao string, conferirPrograma func(pid uint32) error) error {
	if m.T != backend.TConfig {
		return errors.New("a primeira mensagem do porteiro nao foi a configuracao")
	}
	if m.Sid != sidSessao {
		return errors.New("o SID da configuracao nao e o do usuario da sessao do console")
	}
	if err := conferirPrograma(m.PidPrograma); err != nil {
		return fmt.Errorf("programa recusado: %w", err)
	}
	return nil
}

// decidirFim diz o que o backend faz quando algo termina primeiro: o fim do pipe com o programa (ou do pipe de controle, ou o teto de duracao) fecha a
// sessao WebRTC NA HORA; o fim da sessao so encerra o processo. O codigo de saida e sempre 0 (fim normal): um backend nunca "falha" por acabar.
func decidirFim(sessaoAcabou, pipeProgramaFechou, controleFechou, cancelado bool) (fecharSessaoJa bool, codigo int) {
	switch {
	case pipeProgramaFechou, controleFechou, cancelado:
		return true, saidaBackendOk
	case sessaoAcabou:
		return false, saidaBackendOk
	}
	return false, saidaBackendOk
}

// conversaBackend e o que o backend usa do programa (satisfeita por *backend.Cliente; os testes trocam por outra).
type conversaBackend interface {
	Atualizar(ativo, controle bool)
	ConfirmarCodigo(codigo string) bool
	Confirmar() bool
	FaixaSem(loja string, encerrar func()) (fechar func())
	Ticket(ctx context.Context) (string, error)
	VerificarSenha(senha, totp string) (backend.ResSenha, error)
	Resultado(correta bool)
	AssinarImpressao(sessao, imp string, car int64) ([]byte, error)
	Dados(enviar func(binario bool, quadro []byte) error) backend.Dados
}

// fonteBackend entrega o ticket inicial (que o programa mandou pelo pipe) na primeira conexao e, nas seguintes, pede ticket novo ao programa.
// I4: o ticket rr1 carrega o id da sessao (campo "sid"); antes de usar qualquer ticket (o inicial e os novos) o backend confere que o "sid" e o da sessao
// ASSINADA no pedido. Um programa adulterado nao consegue levar o backend para a sala de outra sessao. A assinatura do ticket quem confere e o Worker.
type fonteBackend struct {
	conv     conversaBackend
	sessao   string // id da sessao assinada no pedido (planoBackend.Sessao)
	mu       sync.Mutex
	primeiro string
}

func (f *fonteBackend) Proximo(ctx context.Context) (string, error) {
	f.mu.Lock()
	t := f.primeiro
	f.primeiro = ""
	f.mu.Unlock()
	if t == "" {
		var err error
		if t, err = f.conv.Ticket(ctx); err != nil {
			return "", err
		}
	}
	if err := conferirTicketDaSessao(t, f.sessao); err != nil {
		return "", err
	}
	return t, nil
}

// conferirTicketDaSessao recusa o ticket cujo "sid" nao e o da sessao assinada (ou cuja forma nao permite ler o "sid").
func conferirTicketDaSessao(ticket, sessao string) error {
	if sessao == "" {
		return errors.New("ticket recusado: o backend nao tem a sessao assinada para comparar")
	}
	sid, err := protocolo.SidDoTicket(ticket)
	if err != nil {
		return fmt.Errorf("ticket recusado: %w", err)
	}
	if !strings.EqualFold(sid, sessao) {
		return errors.New("ticket recusado: e de outra sessao que a do pedido assinado")
	}
	return nil
}

// verificarSenhaRemota liga semSupSessao.Verificar ao programa: a conferencia (Argon2id, contador de erros, bloqueio de 15 min) e do programa; aqui o
// resultado volta a ser o erro que a sessao ja sabe tratar (conta.ErroTentativa / conta.ErroBloqueado).
func verificarSenhaRemota(conv conversaBackend) func(senha, totp string) error {
	return func(senha, totp string) error {
		r, err := conv.VerificarSenha(senha, totp)
		if err != nil {
			return err // pipe caido ou prazo: a sessao cai sem liberar nada
		}
		switch r.Res {
		case backend.ResOk:
			return nil
		case backend.ResErrada:
			return &conta.ErroTentativa{Restantes: r.Restantes, Bloqueou: r.Bloqueou}
		case backend.ResBloqueado:
			return &conta.ErroBloqueado{Ate: r.Ate}
		}
		return errors.New("o programa nao conseguiu conferir a senha")
	}
}

// resultadoDeVerificar e o inverso, no PROGRAMA: transforma o erro de SemSupervisao.Verificar no que vai pelo pipe.
func resultadoDeVerificar(err error) backend.ResSenha {
	var te *conta.ErroTentativa
	var eb *conta.ErroBloqueado
	switch {
	case err == nil:
		return backend.ResSenha{Res: backend.ResOk}
	case errors.As(err, &te):
		return backend.ResSenha{Res: backend.ResErrada, Restantes: te.Restantes, Bloqueou: te.Bloqueou}
	case errors.As(err, &eb):
		return backend.ResSenha{Res: backend.ResBloqueado, Ate: eb.Ate}
	}
	return backend.ResSenha{Res: backend.ResFalha}
}

// hardwareBackend e o que o backend pede ao Windows para montar a sessao (trocado por falsos nos testes).
type hardwareBackend struct {
	Sistema  ferramentasSistema      // entrada, SendSAS, bloqueio e area de trabalho de entrada
	Observar func() ajudante.Desktop // classe da area de entrada (para o aviso tela_segura)
	Limites  func() (image.Rectangle, error)
	Captura  funcaoCapturaSistema
}

// montarSessaoBackend monta a config e o ambiente da sessao do backend. Nenhuma janela e criada aqui (o backend nao tem janela): tudo o que e visivel
// passa pelo programa. Devolve tambem o injetor (o chamador o fecha ao fim) ou nil se a sessao nao tem controle.
func montarSessaoBackend(base config, conv conversaBackend, plano planoBackend, ini backend.Msg, hw hardwareBackend) (config, ambiente, *injetorSistema) {
	cfg := base
	cfg.computador = true
	cfg.sessaoUnica = true
	cfg.espera = novaEspera(prazoVolta)
	cfg.entrada = plano.Controle
	cfg.fonte = &fonteBackend{conv: conv, sessao: plano.Sessao, primeiro: ini.Ticket}
	// "Pausada": sessao com aceite do dono e tela bloqueada (Win+L). Sem supervisao nao pausa (a loja ja foi autorizada e a senha conferida).
	pausada := func() bool { return !plano.SemSup && hw.Sistema.SessaoBloqueada() }
	if plano.SemSup {
		cfg.semSup = &semSupSessao{
			Loja: plano.Loja, TOTP: plano.TOTP, Publicas: servidor.Publicas,
			Verificar:        verificarSenhaRemota(conv),
			AssinarImpressao: conv.AssinarImpressao,
			Resultado:        conv.Resultado,
		}
	}
	amb := ambiente{
		aviso:           conv,
		confirmarCodigo: conv.ConfirmarCodigo,
		limites:         hw.Limites,
		geometria:       geometriaDe,
		capturaSistema:  hw.Captura,
		seguidor:        novoSeguidorSistema(hw.Observar, pausada),
	}
	if plano.SemSup {
		amb.faixaSem = conv.FaixaSem
	}
	var inj *injetorSistema
	if plano.Controle {
		inj = novoInjetorSistema(hw.Sistema, pausada)
		amb.injetor = inj
		amb.ctrlAltDel = inj.CtrlAltDel
		amb.dados = func(enviar func(bool, []byte) error) canalDados { return conv.Dados(enviar) }
		if !plano.SemSup {
			amb.confirmar = conv.Confirmar // o controle continua sendo uma segunda pergunta (S3)
		}
	}
	return cfg, amb, inj
}

// executarBackend roda a sessao ate o fim e aplica a invariante: o pipe do programa fechou => a sessao WebRTC fecha NA HORA. Devolve o codigo de saida.
// fechados reune os sinais de fim (pipe do programa, pipe de controle do porteiro); atual devolve a sessao WebRTC corrente (nil se ainda nao ha).
func executarBackend(ctx context.Context, cfg config, amb ambiente, programaFechou, controleFechou <-chan struct{}, sessaoAtual func() *Sessao, executar func(context.Context, config, ambiente)) int {
	ctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	// M7: sessao criada DEPOIS do cancelamento (a oferta chegou no meio do fechamento) e fechada na hora: nao fica nenhuma sessao viva no processo.
	aoCriar := amb.aoCriarSessao
	amb.aoCriarSessao = func(s *Sessao) {
		if aoCriar != nil {
			aoCriar(s)
		}
		if ctx.Err() != nil {
			s.Fechar()
		}
	}
	feito := make(chan struct{})
	go func() {
		defer close(feito)
		executar(ctx, cfg, amb)
	}()
	var pipe, ctl, canc, ses bool
	select {
	case <-feito:
		ses = true
	case <-programaFechou:
		pipe = true
	case <-controleFechou:
		ctl = true
	case <-ctx.Done():
		canc = true
	}
	fechar, codigo := decidirFim(ses, pipe, ctl, canc)
	if fechar {
		log.Print("backend: fim da conexao com o programa ou com o porteiro; fechando a sessao")
		// Cancela ANTES de ler a sessao corrente: quem a criar depois ve ctx.Err() (aoCriarSessao acima) e quem criou antes aparece em sessaoAtual().
		cancelar()
		if s := sessaoAtual(); s != nil {
			s.Fechar()
		}
	}
	select {
	case <-feito:
	case <-time.After(3 * time.Second): // a sinalizacao pode estar presa num ReadMessage; o processo sai de qualquer jeito
	}
	return codigo
}

var _ entrada.Injetor = (*injetorSistema)(nil)
