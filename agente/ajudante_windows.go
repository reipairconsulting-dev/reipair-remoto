//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/seguro"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

// nomeCanalAjudante e o nome FIXO do pipe (um por maquina; o ajudante roda so na sessao do console). Fixo para o programa achar sem consultar ninguem;
// o ajudante o cria com FILE_FLAG_FIRST_PIPE_INSTANCE (ninguem ocupa o nome antes) e com ACL so de SYSTEM e do usuario logado.
const nomeCanalAjudante = "reipair-remoto-ajudante"

// abrirCanalAjudante e o lado do PROGRAMA: abre o pipe do ajudante e SO devolve se quem o criou e mesmo o ajudante (veja abrirCanalAjudanteCom).
func abrirCanalAjudante() (io.ReadWriteCloser, error) {
	return abrirCanalAjudanteCom(nomeCanalAjudante, true)
}

// abrirCanalAjudanteCom abre o pipe com SECURITY_SQOS_PRESENT|SECURITY_IDENTIFICATION (o servidor do pipe so consegue IDENTIFICAR o cliente, nunca se passar
// por ele) e, ANTES de mandar qualquer byte (o Ola leva o pedido assinado), confere o servidor: mesmo sessao, mesmo executavel instalado e, com exigirSystem,
// pipe cujo DONO e SYSTEM (o ajudante cria o pipe com "O:SY"; um processo comum nao consegue atribuir esse dono) e, se o token do processo puder ser lido,
// token SYSTEM. Sem servico, o erro e rapido (5 tentativas de 200 ms).
func abrirCanalAjudanteCom(nome string, exigirSystem bool) (io.ReadWriteCloser, error) {
	pn, err := windows.UTF16PtrFromString(`\\.\pipe\` + nome)
	if err != nil {
		return nil, err
	}
	var h windows.Handle
	for i := 0; i < 5; i++ {
		h, err = windows.CreateFile(pn, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			if e := conferirServidorAjudante(h, exigirSystem); e != nil {
				_ = windows.CloseHandle(h)
				return nil, fmt.Errorf("o dono do pipe do ajudante nao e confiavel: %w", e)
			}
			return canal.EmbrulharCliente(h), nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, fmt.Errorf("ajudante do servico nao encontrado: %w", err)
}

// conferirServidorAjudante confere quem esta do outro lado do pipe antes de o programa mandar o pedido assinado.
func conferirServidorAjudante(h windows.Handle, exigirSystem bool) error {
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(h, &pid); err != nil {
		return fmt.Errorf("GetNamedPipeServerProcessId: %w", err)
	}
	minha, err := sessaoDoProcesso(windows.GetCurrentProcessId())
	if err != nil {
		return err
	}
	if s, err := sessaoDoProcesso(pid); err != nil || s != minha {
		return fmt.Errorf("servidor %d em outra sessao", pid)
	}
	meuExe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err := caminhoDoProcesso(pid); err != nil || !strings.EqualFold(filepath.Clean(exe), filepath.Clean(meuExe)) {
		return fmt.Errorf("servidor %d nao e o programa instalado", pid)
	}
	if !exigirSystem {
		return nil
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("ler o dono do pipe: %w", err)
	}
	dono, _, err := sd.Owner()
	if err != nil || dono == nil || dono.String() != sidSystemTexto {
		return errors.New("o dono do pipe nao e SYSTEM")
	}
	// Melhor esforco: o token do processo servidor so e legivel para quem tem direito; se for legivel, TEM de ser SYSTEM.
	if ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
		defer windows.CloseHandle(ph)
		var t windows.Token
		if err := windows.OpenProcessToken(ph, windows.TOKEN_QUERY, &t); err == nil {
			defer t.Close()
			if u, err := t.GetTokenUser(); err != nil || u.User.Sid.String() != sidSystemTexto {
				return errors.New("o processo servidor nao roda como SYSTEM")
			}
		}
	}
	return nil
}

const sidSystemTexto = "S-1-5-18"

// ---- lado do AJUDANTE ----

func ehSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.String() == "S-1-5-18"
}

func sessaoDoProcesso(pid uint32) (uint32, error) {
	var s uint32
	if err := windows.ProcessIdToSessionId(pid, &s); err != nil {
		return 0, err
	}
	return s, nil
}

func caminhoDoProcesso(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// sidDoUsuarioDaSessao devolve o SID do usuario logado na sessao dada (o ajudante e SYSTEM e tem SeTcbPrivilege).
func sidDoUsuarioDaSessao(sessao uint32) (string, error) {
	var t windows.Token
	if err := windows.WTSQueryUserToken(sessao, &t); err != nil {
		return "", fmt.Errorf("WTSQueryUserToken(%d): %w", sessao, err)
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// conferirCliente: so aceita quem roda na MINHA sessao e e o MESMO executavel que o meu (o ReiPairRemoto.exe instalado, protegido por ACL).
func conferirCliente(minhaSessao uint32, meuExe string) func(pid uint32) error {
	return func(pid uint32) error {
		s, err := sessaoDoProcesso(pid)
		if err != nil || s != minhaSessao {
			return fmt.Errorf("cliente %d em outra sessao: recusado", pid)
		}
		exe, err := caminhoDoProcesso(pid)
		if err != nil || !strings.EqualFold(filepath.Clean(exe), filepath.Clean(meuExe)) {
			return fmt.Errorf("cliente %d nao e o programa instalado: recusado", pid)
		}
		return nil
	}
}

// hwWindows e a implementacao real de ferramentasAjudante.
type hwWindows struct {
	anexo  anexadorDesktop
	sas    *windows.LazyProc
	sessao uint32 // sessao do console onde este ajudante roda
}

var pWTSQuerySessionInformationW = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")

// SessaoBloqueada le o estado de bloqueio da sessao (WTSSessionInfoEx, SessionFlags: 0 = WTS_SESSIONSTATE_LOCK, 1 = UNLOCK, -1 = desconhecido). Se a consulta
// FALHAR, devolve true (pausa a injecao): na duvida o tecnico nao digita no bloqueio. Os valores acima seguem a documentacao da Microsoft para Windows 8 em
// diante; o comportamento real (Win+L, UAC, Windows Hello) e A CONFIRMAR no roteiro de teste.
func (h *hwWindows) SessaoBloqueada() bool {
	var buf uintptr
	var n uint32
	const wtsSessionInfoEx = 25
	r, _, _ := pWTSQuerySessionInformationW.Call(0, uintptr(h.sessao), wtsSessionInfoEx, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n)))
	if r == 0 || buf == 0 {
		return true
	}
	defer windows.WTSFreeMemory(buf)
	// WTSINFOEXW = Level (4 bytes) + alinhamento (4) + WTSINFOEX_LEVEL1_W {SessionId, SessionState, SessionFlags, ...}.
	type cab struct {
		Level, _ uint32
		SessaoID uint32
		Estado   int32
		Flags    int32
	}
	if n < uint32(unsafe.Sizeof(cab{})) {
		return true
	}
	c := (*cab)(*(*unsafe.Pointer)(unsafe.Pointer(&buf))) // buf e memoria do WTS (liberada por WTSFreeMemory), nao do Go
	if c.Level != 1 {
		return true
	}
	return c.Flags == 0
}

func (h *hwWindows) Desktop() ajudante.Desktop { return observarDesktopEntrada() }
func (h *hwWindows) Nome() string              { return h.anexo.Nome() }
func (h *hwWindows) Anexar() error             { return h.anexo.Anexar() }
func (h *hwWindows) NovaCaptura(b image.Rectangle) (Capturador, error) {
	return novaCaptura("dxgi", b, -1) // DXGI; cai sozinho para GDI (BitBlt) se a duplicacao falhar
}

func (h *hwWindows) Injetar(i ajudante.Injecao) {
	s := entrada.NovoSendInput()
	switch i.Op {
	case ajudante.OpMover:
		s.MoverAbsoluto(i.AX, i.AY)
	case ajudante.OpBotao:
		s.BotaoMouse(i.Botao, i.Baixo)
	case ajudante.OpRolar:
		s.Rolar(i.Horizontal, i.Delta)
	case ajudante.OpTecla:
		s.Tecla(protocolo.Tecla{Scan: i.Scan, Estendida: i.Estendida}, i.Baixo)
	}
}

// SAS pede o Ctrl+Alt+Del por software (sas.dll!SendSAS). So funciona se a politica SoftwareSASGeneration permitir servicos: A CONFIRMAR, e
// este programa NAO altera essa politica (decisao do dono do computador).
func (h *hwWindows) SAS() error {
	if err := h.sas.Find(); err != nil {
		return err
	}
	h.sas.Call(0) // AsUser = FALSE (chamado por servico/SYSTEM)
	return nil
}

// rodarAjudanteSeguro e o "main" do ajudante. Devolve o codigo de saida.
func rodarAjudanteSeguro() int {
	if !ehSystem() {
		return 2 // so faz sentido (e so e seguro) como SYSTEM lancado pelo servico
	}
	// A9: a partir daqui nenhuma DLL carrega da pasta do programa nem do diretorio atual (DXGI, COM, wtsapi32, sas.dll: so System32).
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return 3
	}
	if arq := abrirLogAjudante(); arq != nil {
		defer arq.Close()
	}
	entrada.ConfigurarDPI()
	runtime.LockOSThread() // a thread NUNCA e devolvida: ela fica presa a areas de trabalho diferentes; o processo termina com ela
	exe, err := os.Executable()
	if err != nil {
		return 3
	}
	sessao, err := sessaoDoProcesso(windows.GetCurrentProcessId())
	if err != nil {
		return 3
	}
	aut := &ajudante.Autorizador{Publicas: servidor.Publicas}
	hw := &hwWindows{sas: windows.NewLazySystemDLL("sas.dll").NewProc("SendSAS"), sessao: sessao}
	sid, err := sidDoUsuarioDaSessao(sessao)
	if err != nil {
		log.Printf("ajudante: sem usuario na sessao %d (%v); saindo (o servico decide se lanca de novo)", sessao, err)
		return 0
	}
	// O pipe e criado UMA vez e reutilizado (A4): entre uma conexao e outra o nome nao fica livre para ninguem ocupar. Dono SYSTEM, ACL: SYSTEM GA + usuario GRGW.
	var pipe *canal.Pipe
	for pipe == nil {
		if pipe, err = canal.NovoPipeReutilizavel(nomeCanalAjudante, sid); err != nil {
			log.Printf("ajudante: pipe: %v", err)
			time.Sleep(2 * time.Second)
		}
	}
	defer pipe.Fechar()
	for {
		// O usuario do console mudou (ou saiu)? Este pipe so serve o SID para o qual foi criado: sai e o servico lanca outro.
		if atual, err := sidDoUsuarioDaSessao(sessao); err != nil || atual != sid {
			log.Printf("ajudante: o usuario do console mudou ou saiu; saindo")
			return 0
		}
		rw, err := pipe.AceitarSe(context.Background(), 24*time.Hour, conferirCliente(sessao, exe))
		if err != nil {
			log.Printf("ajudante: conexao recusada: %v", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		pasta, _ := seguro.PastaDeDados()
		computador, err := computadorVinculado(seguro.Arquivos{Estrito: true}, pasta, sid)
		if err != nil {
			log.Printf("ajudante: %v", err) // computador "" recusa tudo: o programa recebe "nao autorizado"
		}
		if err := servirAjudante(rw, aut, hw, time.Now, computador); err != nil && !errors.Is(err, io.EOF) {
			log.Printf("ajudante: conexao encerrada: %v", err)
		}
		rw.Close() // desconecta o cliente e deixa o MESMO pipe pronto para o proximo
	}
}

// computadorVinculado le o id de computador que o administrador VINCULOU a este usuario (ajudante.json). So vale com a pasta e o arquivo de dono e ACL
// confiaveis (a leitura Estrita recusa dono/ACL frouxos, reparse e hardlink). Sem vinculo devolve erro e "".
func computadorVinculado(arq seguro.Arquivos, pasta, sid string) (string, error) {
	if pasta == "" {
		return "", errors.New("pasta de dados indisponivel")
	}
	if arq.Estrito {
		if err := seguro.VerificarPasta(pasta); err != nil {
			return "", fmt.Errorf("pasta de dados nao confiavel: %w", err)
		}
	}
	dados, err := arq.Ler(filepath.Join(pasta, ajudante.NomeArquivoVinculos))
	if err != nil {
		return "", fmt.Errorf("vinculo do ajudante ausente ou nao confiavel (rode: reipair-servico vincular-ajudante): %w", err)
	}
	v, err := ajudante.LerVinculos(dados)
	if err != nil {
		return "", err
	}
	return v.Computador(sid)
}

// abrirLogAjudante grava ajudante.log na pasta de dados de maquina (so se a pasta tiver dono e ACL corretos; nunca registra pixel, senha ou ticket).
func abrirLogAjudante() *os.File {
	pasta, err := seguro.PastaDeDados()
	if err != nil || seguro.GarantirPasta(pasta) != nil {
		return nil
	}
	nome := filepath.Join(pasta, "ajudante.log")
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
