package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kardianos/service"

	"github.com/reipair/reipair-remoto/agente/permanente/api"
	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/instalacao"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
	"github.com/reipair/reipair-remoto/agente/permanente/seguro"
	"github.com/reipair/reipair-remoto/agente/permanente/servico"
)

const (
	nomeServico = "ReiPairRemoto"
	flagSistema = "-modo-sistema-teste"
)

func executarComando(args []string) error {
	if len(args) == 0 {
		return errors.New("uso: reipair-servico executar-ajudante | instalar-ajudante | vincular-ajudante | desinstalar-ajudante | iniciar-ajudante | parar-ajudante | executar | configurar | instalar-servico | desinstalar-servico | iniciar | parar | status | remover-acesso")
	}
	cmd, resto := args[0], args[1:]
	switch cmd {
	case "executar":
		return cmdExecutar(resto)
	case "configurar":
		return cmdConfigurar(resto)
	case "instalar-servico":
		return cmdInstalarServico(resto)
	case "executar-ajudante":
		return cmdExecutarAjudante()
	case "instalar-ajudante":
		return cmdInstalarAjudante()
	case "vincular-ajudante":
		return cmdVincularAjudante(resto)
	case "desinstalar-ajudante", "iniciar-ajudante", "parar-ajudante":
		return cmdControleAjudante(cmd)
	case "desinstalar-servico", "iniciar", "parar":
		return cmdControle(cmd)
	case "status":
		return cmdStatus(resto)
	case "remover-acesso":
		return cmdRemoverAcesso(resto)
	}
	return fmt.Errorf("comando desconhecido: %s", cmd)
}

// ---- caminhos ----

type caminhos struct{ Pasta, Chave, Conta, Instalacao, Exe, Captura string }

func resolverCaminhos() (caminhos, error) {
	exe, err := os.Executable()
	if err != nil {
		return caminhos{}, err
	}
	pasta, err := seguro.PastaDeDados() // B14: SHGetKnownFolderPath, nao variavel de ambiente
	if err != nil {
		return caminhos{}, err
	}
	dir := filepath.Dir(exe)
	return caminhos{
		Pasta: pasta, Chave: filepath.Join(pasta, "chave.bin"), Conta: filepath.Join(pasta, "conta.json"),
		Instalacao: dir, Exe: exe, Captura: filepath.Join(dir, "agente.exe"),
	}, nil
}

// arquivos: producao usa seguro.Arquivos estrito (dono e ACL conferidos, sem seguir link).
func (c caminhos) arquivos() dispositivo.Arquivos { return seguro.Arquivos{Estrito: true} }

func (c caminhos) repositorio() *dispositivo.Repositorio {
	return &dispositivo.Repositorio{Caminho: c.Chave, Cofre: dispositivo.CofreDPAPI{}, Arq: c.arquivos()}
}

func (c caminhos) autenticador() *conta.Autenticador {
	return &conta.Autenticador{
		Armazem: &conta.ArmazemArquivo{Caminho: c.Conta, Arq: c.arquivos()},
		Cofre:   dispositivo.CofreDPAPI{},
	}
}

// conferirIntegridade (B2/B3/B4): pasta de dados, pasta de instalacao, o exe do
// servico e o exe de captura. Chamada na partida, antes de instalar o servico e
// antes de CADA lancamento.
func (c caminhos) conferirIntegridade() error {
	if err := seguro.VerificarPasta(c.Pasta); err != nil {
		return fmt.Errorf("pasta de dados: %w", err)
	}
	if err := seguro.VerificarExecutavel(c.Exe, c.Instalacao); err != nil {
		return fmt.Errorf("servico: %w", err)
	}
	if err := seguro.VerificarExecutavel(c.Captura, c.Instalacao); err != nil {
		return fmt.Errorf("captura: %w", err)
	}
	return nil
}

// ---- configurar ----

func cmdConfigurar(args []string) error {
	fs := flag.NewFlagSet("configurar", flag.ContinueOnError)
	disp := fs.String("dispositivo", "", "id do dispositivo (do convite)")
	tokenArquivo := fs.String("token-arquivo", "", "caminho ABSOLUTO de um arquivo com o token do instalador (do convite; nao e a senha); o programa le e APAGA o arquivo na hora. NAO existe -token: argumento e visivel a outros processos")
	doisFatores := fs.Bool("2fa", false, "o dono quer segundo fator (aplicativo autenticador)")
	telaPreta := fs.Bool("tela-preta", false, "o dono PERMITE o modo privacidade (so vale se a loja tambem permitir)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// B2: so um administrador de verdade configura (cria a pasta com dono Administradores).
	if !seguro.Elevado() {
		return seguro.ErrNaoElevado
	}
	token := ""
	if *tokenArquivo != "" { // lido e apagado ANTES de abrir o terminal
		var errTok error
		if token, errTok = lerTokenArquivo(*tokenArquivo); errTok != nil {
			return errTok
		}
	}
	c, err := resolverCaminhos()
	if err != nil {
		return err
	}
	if err := seguro.GarantirPasta(c.Pasta); err != nil { // cria com descritor completo ou RECUSA a existente
		return err
	}
	if err := c.conferirIntegridade(); err != nil {
		return err
	}
	t, fechar, err := novoTerminal()
	if err != nil {
		return err
	}
	defer fechar()
	if token == "" { // uso manual no console, sem -token-arquivo
		if token, err = t.LerLinha("Token do convite: "); err != nil {
			return err
		}
		token = strings.TrimSpace(token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	// Os enderecos sao os FIXOS do binario (B1): nenhum parametro os troca.
	_, err = instalacao.Configurar(ctx, instalacao.Deps{
		Chaves: c.repositorio(), Conta: c.autenticador(), API: &api.Cliente{D: destinos.Efetivos()}, T: t,
	}, instalacao.Opcoes{DispositivoID: *disp, TokenInstalador: token, DoisFatores: *doisFatores, TelaPreta: *telaPreta})
	if err != nil {
		return err
	}
	t.Escrever("\nPronto. Quando a aprovação na página for concluída, o serviço mantém o acesso ativo.\n")
	return nil
}

// ---- servico ----

func configServico(modoSistema bool) *service.Config {
	exe, _ := os.Executable()
	args := []string{"executar"}
	if modoSistema {
		args = append(args, flagSistema)
	}
	return &service.Config{
		Name:        nomeServico,
		DisplayName: "ReiPair Remoto (acesso permanente)",
		Description: "Mantem o acesso remoto permanente autorizado pelo dono deste computador. Sem a senha do dono nenhuma sessao e aberta.",
		Executable:  exe,
		Arguments:   args,
		Option: service.KeyValue{
			"StartType":              "automatic",
			"OnFailure":              "restart",
			"OnFailureDelayDuration": "5s",
			"OnFailureResetPeriod":   3600,
		},
	}
}

type programa struct {
	modoSistema bool
	mu          sync.Mutex
	cancel      context.CancelFunc
	feito       chan struct{}
}

// relatorAPI avisa o servidor, com prova de posse (M10), de cada erro e acerto de senha.
type relatorAPI struct {
	cli   *api.Cliente
	chave *dispositivo.Chave
	id    string
}

func (r relatorAPI) enviar(f func(context.Context, string, api.Assinador) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := f(ctx, r.id, r.chave); err != nil {
			log.Printf("aviso ao servidor falhou: %v", err)
		}
	}()
}
func (r relatorAPI) SenhaErrada() { r.enviar(r.cli.ReportarSenhaErrada) }
func (r relatorAPI) SenhaCerta()  { r.enviar(r.cli.ReportarSenhaCorreta) }

// pipeCanal liga canal.Pipe a servico.CanalLocal.
func abrirCanal(sid string) (servico.CanalLocal, error) {
	nome, err := canal.NovoNome()
	if err != nil {
		return nil, err
	}
	return canal.NovoPipe(nome, sid)
}

func (p *programa) Start(service.Service) error {
	c, err := resolverCaminhos()
	if err != nil {
		return err
	}
	// B2/B4: na partida o servico confere dono e ACL de tudo antes de abrir a chave.
	if err := c.conferirIntegridade(); err != nil {
		return fmt.Errorf("instalacao nao confiavel, o servico nao inicia: %w", err)
	}
	chave, err := c.repositorio().Carregar()
	if err != nil {
		return err
	}
	aut := c.autenticador()
	info, err := aut.Info()
	if err != nil {
		return err
	}
	d := destinos.Efetivos()
	cli := &api.Cliente{D: d}
	modo := lancador.ModoUsuario // B3: padrao
	if p.modoSistema {
		modo = lancador.ModoSistema
		log.Printf("ATENCAO: modo SISTEMA (so para teste): a captura roda como SYSTEM na sessao do usuario")
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &servico.Gerente{
		Lancador: lancador.Windows{}, DirInstalacao: c.Instalacao, ExeCaptura: c.Captura, Modo: modo,
		SinalURL: d.SinalURL, Info: aut.Info, Log: log.Printf,
		ConferirIntegridade: c.conferirIntegridade,
		AbrirCanal:          abrirCanal,
		Verificador:         servico.VerificadorConta{A: aut},
		Relator:             relatorAPI{cli: cli, chave: chave, id: info.DispositivoID},
	}
	pres := &servico.Presenca{
		Canal: servico.CanalWS{D: d}, Host: d.HostPresencaV(), Chave: chave, DispositivoID: info.DispositivoID, Gerente: g, Log: log.Printf,
		AoRevogar: func() {
			// Revogado pelo servidor: apaga chave e senha, desregistra o servico e para.
			_ = c.repositorio().Remover()
			_ = aut.Revogar()
			if s, err := service.New(&programa{}, configServico(p.modoSistema)); err == nil {
				_ = service.Control(s, "uninstall")
			}
			cancel()
		},
	}
	p.mu.Lock()
	p.cancel, p.feito = cancel, make(chan struct{})
	feito := p.feito
	p.mu.Unlock()
	go func() {
		defer close(feito)
		_ = pres.Rodar(ctx)
	}()
	return nil
}

func (p *programa) Stop(service.Service) error {
	p.mu.Lock()
	cancel, feito := p.cancel, p.feito
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-feito:
		case <-time.After(15 * time.Second):
		}
	}
	return nil
}

// abrirLog manda o log do servico para servico.log (o stdout de um servico some).
// Passou de 5 MB, recomeca o arquivo. Nunca registra senha, ticket ou segredo.
func abrirLog(c caminhos) func() {
	if seguro.VerificarPasta(c.Pasta) != nil {
		return func() {}
	}
	nome := filepath.Join(c.Pasta, "servico.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(nome); err == nil && st.Size() > 5<<20 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(nome, flags, 0o600)
	if err != nil {
		return func() {}
	}
	log.SetOutput(f)
	return func() { _ = f.Close() }
}

func cmdExecutar(args []string) error {
	modoSistema := len(args) == 1 && args[0] == flagSistema
	if c, err := resolverCaminhos(); err == nil && !service.Interactive() {
		defer abrirLog(c)()
	}
	s, err := service.New(&programa{modoSistema: modoSistema}, configServico(modoSistema))
	if err != nil {
		return err
	}
	return s.Run()
}

func cmdInstalarServico(args []string) error {
	modoSistema := len(args) == 1 && args[0] == flagSistema
	if !seguro.Elevado() {
		return seguro.ErrNaoElevado
	}
	c, err := resolverCaminhos()
	if err != nil {
		return err
	}
	// B4: antes de registrar o servico (que roda como SYSTEM), confere pasta e executaveis.
	if err := c.conferirIntegridade(); err != nil {
		return fmt.Errorf("nao vou instalar o servico: %w", err)
	}
	s, err := service.New(&programa{modoSistema: modoSistema}, configServico(modoSistema))
	if err != nil {
		return err
	}
	// B8: reinstalar/atualizar nao e erro; o servico existente e mantido.
	if _, err := s.Status(); err == nil {
		fmt.Println("O servico ja esta registrado; mantido.")
		return nil
	}
	return service.Control(s, "install")
}

func cmdControle(cmd string) error {
	s, err := service.New(&programa{}, configServico(false))
	if err != nil {
		return err
	}
	acao := map[string]string{"desinstalar-servico": "uninstall", "iniciar": "start", "parar": "stop"}[cmd]
	if cmd == "desinstalar-servico" {
		_ = service.Control(s, "stop") // se nao estiver rodando, tudo bem
	}
	return service.Control(s, acao)
}

// ---- status e remocao ----

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	soConfigurado := fs.Bool("configurado", false, "silencioso: sai com erro se o acesso permanente NAO estiver configurado (usado pelo instalador, B8)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := resolverCaminhos()
	if err != nil {
		return err
	}
	rep := c.repositorio()
	_, errConta := c.autenticador().Info()
	if *soConfigurado {
		if !rep.Existe() || errConta != nil {
			return errors.New("nao configurado")
		}
		return nil
	}
	fmt.Println("Pasta de dados:", c.Pasta)
	if !rep.Existe() {
		fmt.Println("Chave do dispositivo: nao existe (acesso permanente nao configurado)")
		return nil
	}
	if k, err := rep.Carregar(); err != nil {
		fmt.Println("Chave do dispositivo: existe, mas nao abriu:", err)
	} else {
		fmt.Println("Impressao digital:", dispositivo.ImpressaoLegivel(k.Impressao()))
	}
	if info, err := c.autenticador().Info(); err != nil {
		fmt.Println("Senha: nao configurada")
	} else {
		fmt.Printf("Dispositivo: %s | segundo fator: %v | tela preta permitida pelo dono: %v\n", info.DispositivoID, info.TOTPAtivo, info.TelaPretaPermitida)
		if time.Now().Before(info.BloqueadoAte) {
			fmt.Println("BLOQUEADO por tentativas erradas ate", info.BloqueadoAte.Format("15:04:05"))
		}
	}
	return nil
}

// cmdRemoverAcesso revoga neste computador (B12): avisa o servidor (assinado),
// desregistra o servico e apaga chave e senha. Se o aviso falhar (sem internet),
// a remocao local continua e o dono e avisado de que a loja deve revogar no sistema.
func cmdRemoverAcesso(args []string) error {
	fs := flag.NewFlagSet("remover-acesso", flag.ContinueOnError)
	sim := fs.Bool("sim", false, "confirma sem perguntar (usado pelo desinstalador)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*sim {
		t, fechar, err := novoTerminal()
		if err != nil {
			return err
		}
		defer fechar()
		r, err := t.LerLinha("Isto apaga a chave e a senha e o acesso remoto deixa de funcionar. Digite REMOVER para continuar: ")
		if err != nil || !strings.EqualFold(strings.TrimSpace(r), "REMOVER") {
			return errors.New("cancelado")
		}
	}
	c, err := resolverCaminhos()
	if err != nil {
		return err
	}
	avisado := false
	if chave, err := c.repositorio().Carregar(); err == nil {
		if info, err := c.autenticador().Info(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := (&api.Cliente{D: destinos.Efetivos()}).ReportarRevogado(ctx, info.DispositivoID, chave); err == nil {
				avisado = true
			} else {
				fmt.Println("Aviso: nao consegui avisar o servidor:", err)
			}
			cancel()
		}
	}
	if s, err := service.New(&programa{}, configServico(false)); err == nil {
		_ = service.Control(s, "stop")
		_ = service.Control(s, "uninstall") // B12: revogar tambem desregistra o servico
	}
	var primeiro error
	for _, f := range []func() error{c.repositorio().Remover, c.autenticador().Revogar} {
		if err := f(); err != nil && !errors.Is(err, os.ErrNotExist) && primeiro == nil {
			primeiro = err
		}
	}
	if primeiro == nil {
		if avisado {
			fmt.Println("Acesso removido deste computador e a loja foi avisada.")
		} else {
			fmt.Println("Acesso removido deste computador. Avise a loja para revogar tambem no sistema.")
		}
	}
	return primeiro
}
