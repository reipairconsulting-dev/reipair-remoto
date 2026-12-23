//go:build windows

package main

import (
	"context"
	"image"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/seguro"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// rodarBackend e o "main" do backend SYSTEM por conexao ("ReiPairRemoto.exe -backend -canal=<nome>"). Devolve o codigo de saida.
//
// Roteiro (a regra de cada passo esta em backend.go):
//  1. so roda como SYSTEM; DLLs so de System32; log em %ProgramData% (nunca pixel, senha ou ticket); nenhuma janela e nada do perfil do usuario;
//  2. conecta ao pipe de controle do porteiro, conferindo o servidor, e le a configuracao;
//  3. RECONFERE a autorizacao (assinatura do servidor, computador vinculado, nonce) e o programa (mesma sessao, mesmo executavel);
//  4. cria o pipe do programa (dono SYSTEM, ACL so SYSTEM e o usuario, primeira instancia), diz "pronto" ao porteiro e aceita SO o PID do programa;
//  5. le o "iniciar", monta a sessao e a executa; pipe do programa fechou => a sessao WebRTC fecha na hora.
func rodarBackend(c config) int {
	if !ehSystem() {
		return saidaBackendSemSystem
	}
	// A partir daqui nenhuma DLL carrega da pasta do programa nem do diretorio atual (DXGI, COM, wtsapi32, sas.dll: so System32).
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return saidaBackendInicio
	}
	if arq := abrirLogBackend(); arq != nil {
		defer arq.Close()
	}
	entrada.ConfigurarDPI()
	log.Printf("backend: iniciando (pid %d)", os.Getpid())

	exe, err := os.Executable()
	if err != nil {
		return saidaBackendInicio
	}
	sessaoWin, err := sessaoDoProcesso(windows.GetCurrentProcessId())
	if err != nil {
		return saidaBackendInicio
	}
	sidSessao, err := sidDoUsuarioDaSessao(sessaoWin)
	if err != nil {
		log.Printf("backend: sem usuario na sessao %d (%v); saindo", sessaoWin, err)
		return saidaBackendRecusado
	}
	ctx, cancelar := context.WithTimeout(context.Background(), ajudante.DuracaoMaximaBackend)
	defer cancelar()

	// 2. pipe de controle do porteiro.
	ctrl, err := abrirCanalControleBackend(c.canalBackend)
	if err != nil {
		log.Printf("backend: pipe de controle: %v", err)
		return saidaBackendInicio
	}
	defer ctrl.Close()
	ctrlLeitor := backend.NovoLeitor(ctrl) // um so leitor: o que ele ja trouxe para o buffer nao se perde
	cfgMsg, err := lerConfigDoPorteiro(ctrl, ctrlLeitor)
	if err != nil {
		log.Printf("backend: configuracao do porteiro: %v", err)
		return saidaBackendRecusado
	}
	recusar := func(motivo string) int {
		log.Printf("backend: recusado: %s", motivo)
		_ = backend.Escrever(ctrl, backend.Msg{T: backend.TErro, Erro: "recusado"})
		return saidaBackendRecusado
	}
	if err := validarConfigBackend(cfgMsg, sidSessao, conferirCliente(sessaoWin, exe)); err != nil {
		return recusar(err.Error())
	}

	// 3. reconferencia da autorizacao (defesa em profundidade: o porteiro ja conferiu, mas o backend nao confia em quem o lancou alem do necessario).
	pasta, _ := seguro.PastaDeDados()
	computador, err := computadorVinculado(seguro.Arquivos{Estrito: true}, pasta, sidSessao)
	if err != nil {
		return recusar(err.Error())
	}
	aut := &ajudante.Autorizador{Publicas: servidor.Publicas, Folga: ajudante.FolgaLancamento, Duracao: ajudante.DuracaoMaximaBackend}
	au, err := aut.Conferir(cfgMsg.Carga, computador)
	if err != nil {
		return recusar("autorizacao: " + err.Error())
	}
	idx, err := escolherMonitor(&c)
	if err != nil {
		return recusar(err.Error())
	}

	// 4. pipe do programa: criado ANTES do "pronto" (o programa so conecta depois), aceita so o PID do programa.
	pipe, err := canal.NovoPipe(cfgMsg.Pipe, cfgMsg.Sid)
	if err != nil {
		return recusar("pipe do programa: " + err.Error())
	}
	defer pipe.Fechar()
	if err := backend.Escrever(ctrl, backend.Msg{T: backend.TPronto}); err != nil {
		log.Printf("backend: pronto: %v", err)
		return saidaBackendInicio
	}
	rw, err := pipe.Aceitar(ctx, cfgMsg.PidPrograma, prazoProgramaConectar)
	if err != nil {
		log.Printf("backend: o programa nao conectou: %v", err)
		return saidaBackendSemPrograma
	}
	cli := backend.NovoCliente(rw)
	defer cli.Fechar()
	ini, err := cli.LerIniciar(prazoIniciarPrograma)
	if err != nil {
		log.Printf("backend: iniciar: %v", err)
		return saidaBackendSemPrograma
	}
	plano, err := planejarBackend(au, ini)
	if err != nil {
		log.Printf("backend: %v", err)
		return saidaBackendRecusado
	}
	log.Printf("backend: sessao %s autorizada (controle=%v, sem supervisao=%v)", plano.Sessao, plano.Controle, plano.SemSup)

	// Fim do pipe de controle (porteiro derrubou ou parou): a sessao fecha. Uma mensagem qualquer do porteiro depois do pronto nao muda nada.
	ctlFechou := make(chan struct{})
	go func() {
		defer close(ctlFechou)
		for {
			if _, err := ctrlLeitor.Ler(); err != nil {
				return
			}
		}
	}()

	hw := hardwareBackend{
		Sistema:  hwSistema{&hwWindows{sas: windows.NewLazySystemDLL("sas.dll").NewProc("SendSAS"), sessao: sessaoWin}},
		Observar: observarDesktopEntrada,
		Limites:  func() (image.Rectangle, error) { return limitesDoMonitor(idx) },
		Captura:  novaCapturaSistema,
	}
	cfg, amb, inj := montarSessaoBackend(c, cli, plano, ini, hw)
	var atual atomic.Pointer[Sessao]
	amb.aoCriarSessao = func(s *Sessao) { atual.Store(s) }
	cli.AoEncerrar(func() {
		if s := atual.Load(); s != nil {
			s.Fechar()
		}
	})
	cli.AoEncerrarEspera(cfg.espera.Interromper)
	codigo := executarBackend(ctx, cfg, amb, cli.Fechado(), ctlFechou, atual.Load, executarSessao)
	if inj != nil {
		inj.Fechar() // solta o que ficou apertado
	}
	cli.Fim()
	log.Printf("backend: encerrado (codigo %d)", codigo)
	return codigo
}

// lerConfigDoPorteiro le a primeira mensagem do pipe de controle (a configuracao) em ate prazoProgramaConectar.
func lerConfigDoPorteiro(ctrl io.Closer, l *backend.Leitor) (backend.Msg, error) {
	t := time.AfterFunc(prazoProgramaConectar, func() { _ = ctrl.Close() })
	defer t.Stop()
	return l.Ler()
}

// abrirLogBackend grava backend.log na pasta de dados de maquina (so se a pasta tiver dono e ACL corretos; nunca registra pixel, senha ou ticket).
func abrirLogBackend() *os.File {
	pasta, err := seguro.PastaDeDados()
	if err != nil || seguro.GarantirPasta(pasta) != nil {
		return nil
	}
	nome := filepath.Join(pasta, "backend.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(nome); err == nil && st.Size() > 2<<20 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(nome, flags, 0o600)
	if err != nil {
		return nil
	}
	log.SetOutput(f)
	return f
}
