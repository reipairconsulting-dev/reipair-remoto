package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kardianos/service"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
	"github.com/reipair/reipair-remoto/agente/permanente/seguro"
	"github.com/reipair/reipair-remoto/agente/permanente/servico"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Servico do AJUDANTE DA TELA SEGURA (0.6.0): "ReiPairRemotoAjudante", automatico, conta LocalSystem. Ele so mantem, na sessao do console, o processo
// "ReiPairRemoto.exe -ajudante-seguro" rodando como SYSTEM (UAC, "Seguranca do Windows", Ctrl+Alt+Del e bloqueio ficam na area de trabalho segura, que o
// programa do usuario nao alcanca). Nao abre porta, nao acessa a rede e nao autoriza sessao: o ajudante so atende o programa instalado, na mesma sessao,
// e so depois de reconferir o pedido assinado pelo servidor. Independente do acesso permanente antigo (servico "ReiPairRemoto", E5).
const nomeServicoAjudante = "ReiPairRemotoAjudante"

func configServicoAjudante() *service.Config {
	exe, _ := os.Executable()
	return &service.Config{
		Name:        nomeServicoAjudante,
		DisplayName: "ReiPair Remoto (ajudante da tela segura)",
		Description: "Porteiro do ReiPair Remoto: so quando o programa do usuario apresenta um pedido assinado e aceito, inicia o acesso remoto de UMA conexao (que pode acompanhar as telas de permissao do Windows, como o UAC). Sem sessao aceita nao faz nada.",
		Executable:  exe,
		Arguments:   []string{"executar-ajudante"},
		Option: service.KeyValue{
			"StartType":              "automatic",
			"OnFailure":              "restart",
			"OnFailureDelayDuration": "5s",
			"OnFailureResetPeriod":   3600,
		},
	}
}

// computadorDoUsuario devolve o id de computador VINCULADO ao usuario (ajudante.json, gravado por comando elevado; leitura estrita de dono e ACL). Sem vinculo, erro.
func computadorDoUsuario(sid string) (string, error) {
	pasta, err := seguro.PastaDeDados()
	if err != nil {
		return "", err
	}
	if err := seguro.VerificarPasta(pasta); err != nil {
		return "", fmt.Errorf("pasta de dados nao confiavel: %w", err)
	}
	dados, err := (seguro.Arquivos{Estrito: true}).Ler(filepath.Join(pasta, ajudante.NomeArquivoVinculos))
	if err != nil {
		return "", fmt.Errorf("vinculo do ajudante ausente ou nao confiavel (rode: reipair-servico vincular-ajudante): %w", err)
	}
	v, err := ajudante.LerVinculos(dados)
	if err != nil {
		return "", err
	}
	return v.Computador(sid)
}

// integridadeAjudante: pasta de instalacao, este exe e o programa que sera lancado como SYSTEM (dono SY/BA/TrustedInstaller, ninguem mais escreve).
func integridadeAjudante() (dir, programa string, conferir func() error, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", nil, err
	}
	dir = filepath.Dir(exe)
	programa = servico.ExeDoAjudante(dir)
	conferir = func() error {
		if err := seguro.VerificarExecutavel(exe, dir); err != nil {
			return fmt.Errorf("servico: %w", err)
		}
		if err := seguro.VerificarExecutavel(programa, dir); err != nil {
			return fmt.Errorf("programa: %w", err)
		}
		return nil
	}
	return dir, programa, conferir, nil
}

type programaAjudante struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	feito  chan struct{}
}

func (p *programaAjudante) Start(service.Service) error {
	dir, programa, conferir, err := integridadeAjudante()
	if err != nil {
		return err
	}
	if err := conferir(); err != nil {
		return fmt.Errorf("instalacao nao confiavel, o ajudante nao inicia: %w", err)
	}
	// 0.7: o servico e o PORTEIRO do backend SYSTEM por conexao (o supervisor do ajudante antigo continua no codigo, mas nao e mais usado aqui).
	porteiro := &servico.Porteiro{
		Lancador: lancador.Windows{}, DirInstalacao: dir, Exe: programa, ConferirIntegridade: conferir, Log: log.Printf,
		AbrirPorteiro: func(sid string) (servico.PipeLocal, error) {
			return canal.NovoPipeReutilizavel(servico.NomePipePorteiro, sid)
		},
		AbrirControle: func() (servico.CanalLocal, error) {
			nome, err := canal.NovoNome()
			if err != nil {
				return nil, err
			}
			return canal.NovoPipe(nome, "") // so SYSTEM: o backend e SYSTEM
		},
		NomePipePrograma: canal.NovoNome,
		ConferirCliente:  conferirClientePorteiro(programa),
		Autorizador:      &ajudante.Autorizador{Publicas: servidor.Publicas, Folga: ajudante.FolgaLancamento, Duracao: ajudante.DuracaoMaximaBackend},
		Computador:       computadorDoUsuario,
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.cancel, p.feito = cancel, make(chan struct{})
	feito := p.feito
	p.mu.Unlock()
	go func() { defer close(feito); porteiro.Rodar(ctx, 2*time.Second) }()
	return nil
}

func (p *programaAjudante) Stop(service.Service) error {
	p.mu.Lock()
	cancel, feito := p.cancel, p.feito
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-feito:
		case <-time.After(10 * time.Second):
		}
	}
	return nil
}

// abrirLogAjudante manda o log do servico para servico-ajudante.log (so se a pasta de dados tem dono e ACL corretos).
func abrirLogAjudante() func() {
	pasta, err := seguro.PastaDeDados()
	if err != nil || seguro.VerificarPasta(pasta) != nil {
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(pasta, "servico-ajudante.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return func() {}
	}
	log.SetOutput(f)
	return func() { _ = f.Close() }
}

func cmdExecutarAjudante() error {
	if !service.Interactive() {
		defer abrirLogAjudante()()
	}
	s, err := service.New(&programaAjudante{}, configServicoAjudante())
	if err != nil {
		return err
	}
	return s.Run()
}

func cmdInstalarAjudante() error {
	if !seguro.Elevado() {
		return seguro.ErrNaoElevado
	}
	_, _, conferir, err := integridadeAjudante()
	if err != nil {
		return err
	}
	if err := conferir(); err != nil {
		return fmt.Errorf("nao vou instalar o servico: %w", err)
	}
	if pasta, err := seguro.PastaDeDados(); err == nil {
		_ = seguro.GarantirPasta(pasta) // so para os logs; se falhar, o servico funciona sem log
	}
	s, err := service.New(&programaAjudante{}, configServicoAjudante())
	if err != nil {
		return err
	}
	if _, err := s.Status(); err == nil {
		fmt.Println("O servico do ajudante ja esta registrado; mantido.")
		return nil
	}
	return service.Control(s, "install")
}

func cmdControleAjudante(cmd string) error {
	s, err := service.New(&programaAjudante{}, configServicoAjudante())
	if err != nil {
		return err
	}
	switch cmd {
	case "desinstalar-ajudante":
		_ = service.Control(s, "stop") // nao estar rodando nao e erro
		if _, err := s.Status(); errors.Is(err, service.ErrNotInstalled) {
			return nil
		}
		return service.Control(s, "uninstall")
	case "iniciar-ajudante":
		return service.Control(s, "start")
	case "parar-ajudante":
		return service.Control(s, "stop")
	}
	return fmt.Errorf("comando desconhecido: %s", cmd)
}

// Codigos de saida do vincular-ajudante (alem de 0 = ok e 1 = erro comum). O instalador distingue "ja vinculado" de falha.
const codigoJaVinculado = 3

// erroJaVinculado e a recusa de trocar um vinculo existente sem --trocar. Sai com codigoJaVinculado.
type erroJaVinculado struct{ SID, Atual, Novo string }

func (e *erroJaVinculado) Error() string {
	msg := fmt.Sprintf("AVISO: o usuario %s ja esta vinculado ao computador %s; nada foi alterado.", e.SID, e.Atual)
	if e.Novo != "" && e.Novo != e.Atual {
		msg += fmt.Sprintf(" O registro.json deste usuario diz %s, que e DIFERENTE: se o computador mudou de verdade, rode de novo com --trocar; se voce nao esperava isso, investigue o perfil do usuario antes.", e.Novo)
	} else {
		msg += " Para trocar de proposito use --trocar."
	}
	return msg
}

func (e *erroJaVinculado) CodigoSaida() int { return codigoJaVinculado }

// opcoesVinculo: Trocar permite substituir um vinculo existente; Consultar nao grava (so diz o que seria vinculado); IDEsperado, se nao vazio, exige que o
// computador_id lido do registro seja exatamente esse (o instalador mostra o id ao administrador, que confirma, e so entao vincula esse id).
type opcoesVinculo struct {
	Trocar     bool
	Consultar  bool
	IDEsperado string
}

// cmdVincularAjudante (ELEVADO) liga o usuario que esta rodando o comando ao id de computador que o programa dele registrou, em ajudante.json.
// O ajudante (SYSTEM) so aceita pedidos do computador vinculado ao usuario da sessao do console, nunca o id que o programa informar.
//
// Uso: vincular-ajudante [--trocar] [--consultar [--saida ARQ]] [--id UUID]
//   - sem opcoes: vincula SOMENTE se o usuario ainda nao tem vinculo; se ja tem, avisa e sai com codigo 3 sem alterar nada.
//   - --trocar: substitui o vinculo existente (decisao explicita do administrador).
//   - --consultar: nao grava; imprime (e com --saida grava no arquivo) o computador_id que seria vinculado. Sai com 3 se ja ha vinculo.
//   - --id UUID: vincula somente se o registro.json do usuario ainda tiver exatamente esse id (evita trocar o id entre a confirmacao e a gravacao).
//
// Como o id e obtido: o programa 0.5.x/0.6.x guarda a identidade em %LOCALAPPDATA%\ReiPair\Remoto\registro.json do usuario (modo_computador.go, pastaDados). Este
// comando le esse arquivo da pasta do PROPRIO usuario do token (nao de variavel de ambiente) e grava SID -> computador_id numa pasta so de SYSTEM e
// Administradores. RISCO (documentado): registro.json e gravavel pelo usuario; quem o altera ANTES de um administrador rodar este comando escolhe o id vinculado.
// Por isso o comando nunca troca um vinculo ja existente sem --trocar (um registro.json adulterado depois do primeiro vinculo nao ganha nada) e o instalador
// mostra o id ao administrador antes de vincular pela primeira vez. Se o administrador que elevou for OUTRA conta que nao a do usuario, o vinculo vale para a
// conta do administrador (SID e perfil sao da mesma conta): o usuario real fica sem vinculo e o ajudante recusa (falha segura); rode o comando elevado na
// conta do usuario ou use a mesma conta no instalador.
func cmdVincularAjudante(args []string) error {
	fl := flag.NewFlagSet("vincular-ajudante", flag.ContinueOnError)
	var op opcoesVinculo
	var saida string
	fl.BoolVar(&op.Trocar, "trocar", false, "substitui um vinculo ja existente")
	fl.BoolVar(&op.Consultar, "consultar", false, "nao grava: mostra o computador_id que seria vinculado")
	fl.StringVar(&op.IDEsperado, "id", "", "so vincula se o registro.json tiver exatamente este computador_id")
	fl.StringVar(&saida, "saida", "", "com --consultar: grava o computador_id neste arquivo")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() != 0 {
		return fmt.Errorf("argumento inesperado: %s", fl.Arg(0))
	}
	if op.IDEsperado != "" && !ajudante.ComputadorIDValido(op.IDEsperado) {
		return errors.New("--id nao e um computador_id valido")
	}
	if !seguro.Elevado() {
		return seguro.ErrNaoElevado
	}
	sid, err := sidDoProcessoAtual()
	if err != nil {
		return fmt.Errorf("nao consegui ler o usuario atual: %w", err)
	}
	registro, err := caminhoRegistroDoUsuario()
	if err != nil {
		return fmt.Errorf("nao consegui achar o perfil do usuario: %w", err)
	}
	pasta, err := seguro.PastaDeDados()
	if err != nil {
		return err
	}
	if err := seguro.GarantirPasta(pasta); err != nil {
		return fmt.Errorf("pasta de dados: %w", err)
	}
	arq := seguro.Arquivos{Estrito: true}
	res, err := vincularAjudante(arq.Ler, arq.Gravar, lerArquivoDoUsuario, pasta, registro, sid, op)
	if err != nil {
		return err
	}
	if op.Consultar && saida != "" {
		if err := os.WriteFile(saida, []byte(res.ComputadorID), 0o600); err != nil {
			return fmt.Errorf("gravar %s: %w", saida, err)
		}
	}
	fmt.Println(res.Msg)
	return nil
}

// registroDoUsuario e so o necessario de registro.json (agente/computador.go: registroLocal).
type registroDoUsuario struct {
	ComputadorID string `json:"computador_id"`
}

// lerArquivoDoUsuario le um arquivo pequeno do perfil do usuario (nao e confiavel: so o id, validado, e usado).
func lerArquivoDoUsuario(caminho string) ([]byte, error) {
	st, err := os.Stat(caminho)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return nil, errors.New("arquivo de registro inesperado")
	}
	return os.ReadFile(caminho)
}

type resultadoVinculo struct {
	Msg          string
	ComputadorID string // o id do registro do usuario (o que foi, ou seria, vinculado)
}

// vincularAjudante e a regra do comando, sem tocar no Windows: le o registro do usuario, valida o id, junta ao ajudante.json existente (que precisa ser valido) e grava.
// Um vinculo ja existente para o SID NAO e trocado sem op.Trocar (devolve *erroJaVinculado, e nada e gravado).
func vincularAjudante(ler func(string) ([]byte, error), gravar func(string, []byte) error, lerUsuario func(string) ([]byte, error), pasta, registro, sid string, op opcoesVinculo) (resultadoVinculo, error) {
	if !ajudante.SIDValido(sid) {
		return resultadoVinculo{}, fmt.Errorf("o usuario atual (%s) nao e um usuario comum do Windows; rode como o usuario do computador", sid)
	}
	b, err := lerUsuario(registro)
	if err != nil {
		return resultadoVinculo{}, fmt.Errorf("este usuario ainda nao tem identidade (%s): abra o ReiPairRemoto.exe uma vez, espere o ID de 9 digitos aparecer e rode este comando de novo: %w", registro, err)
	}
	var r registroDoUsuario
	if json.Unmarshal(b, &r) != nil || !ajudante.ComputadorIDValido(r.ComputadorID) {
		return resultadoVinculo{}, errors.New("registro.json sem um computador_id valido: abra o ReiPairRemoto.exe e espere o ID aparecer")
	}
	if op.IDEsperado != "" && op.IDEsperado != r.ComputadorID {
		return resultadoVinculo{}, errors.New("o computador_id do registro.json mudou desde a confirmacao; nada foi vinculado")
	}
	caminho := filepath.Join(pasta, ajudante.NomeArquivoVinculos)
	atual := ajudante.ArquivoVinculos{Versao: 1}
	if dados, err := ler(caminho); err == nil {
		if atual, err = ajudante.LerVinculos(dados); err != nil {
			return resultadoVinculo{}, fmt.Errorf("%s existe mas e invalido; confira e apague-o se for o caso: %w", caminho, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return resultadoVinculo{}, fmt.Errorf("%s existe mas nao e confiavel (dono ou permissao): %w", caminho, err)
	}
	if existente, err := atual.Computador(sid); err == nil && !op.Trocar {
		return resultadoVinculo{}, &erroJaVinculado{SID: sid, Atual: existente, Novo: r.ComputadorID}
	}
	if op.Consultar {
		return resultadoVinculo{Msg: fmt.Sprintf("Sem vinculo: o usuario %s seria vinculado ao computador %s.", sid, r.ComputadorID), ComputadorID: r.ComputadorID}, nil
	}
	novo, err := atual.Vincular(sid, r.ComputadorID)
	if err != nil {
		return resultadoVinculo{}, err
	}
	out, err := novo.Codificar()
	if err != nil {
		return resultadoVinculo{}, err
	}
	if err := gravar(caminho, out); err != nil {
		return resultadoVinculo{}, fmt.Errorf("gravar %s: %w", caminho, err)
	}
	return resultadoVinculo{Msg: fmt.Sprintf("Ajudante vinculado: usuario %s -> computador %s (%s).", sid, r.ComputadorID, caminho), ComputadorID: r.ComputadorID}, nil
}
