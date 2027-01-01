package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Lado do PROGRAMA do backend SYSTEM por conexao (0.7). Depois do Aceitar, o programa pede ao porteiro (servico) um backend para ESTA sessao, conversa com ele
// por um pipe local e faz o que depende do usuario: janelas (codigo, segunda pergunta, aviso, faixa sem supervisao), senha sem supervisao, assinatura da
// impressao DTLS, ticket novo e aviso de senha ao servidor. Se o porteiro ou o backend falharem ANTES do "pronto", a sessao roda local, como na 0.6 (plano B).

// abridorBackend reune o que abre os pipes (trocado por falsos nos testes).
type abridorBackend struct {
	Porteiro func() (io.ReadWriteCloser, error)                        // pipe do porteiro (servico), ja conferido
	Backend  func(nome string, pid uint32) (io.ReadWriteCloser, error) // pipe do backend, ja conferido (PID, SYSTEM, sessao, exe)
	Prazo    time.Duration                                             // espera pelo "pronto" (zero = prazoPortao)
}

// prazoPortao e quanto o programa espera o porteiro devolver o "pronto" (o porteiro espera o backend por ate 30 s).
const prazoPortao = 45 * time.Second

func abridorBackendReal() abridorBackend {
	return abridorBackend{Porteiro: abrirCanalPorteiro, Backend: abrirCanalDoBackend}
}

// paramsBackend e o que o aceite entregou ao programa.
type paramsBackend struct {
	Pedido   servidor.Pedido // o pedido ja conferido (o backend o reconfere)
	Sessao   string
	Ticket   string // ticket inicial de uso unico: vai ao backend pelo pipe, nunca na linha de comando
	Controle bool
	SemSup   bool
	Loja     string
	TOTP     bool
	// DefinirEspera recebe, com a sessao ja no backend, como encerra-la se ela so estiver esperando a volta do tecnico (quem decide e o backend). Nulo = nao usa.
	DefinirEspera func(interromper func() bool)
}

// iniciarSessaoComBackend roda a sessao pelo backend e so volta quando ela acaba. Devolve false SE nem chegou a usar o backend (falha antes do "pronto" ou
// antes de o iniciar sair): quem chamou roda a sessao local. Devolve true se o backend rodou (mesmo que tenha caido depois: nesse caso a faixa sai, o aviso
// some e a sessao termina; o ticket inicial ja pode ter sido usado, entao nao ha segunda tentativa local).
func iniciarSessaoComBackend(ctx context.Context, ab abridorBackend, p paramsBackend, ui backend.Ui) bool {
	prw, err := ab.Porteiro()
	if err != nil {
		log.Printf("backend: porteiro indisponivel (%v); a sessao roda local", err)
		return false
	}
	defer prw.Close() // fechar o pipe do porteiro derruba o backend
	carga, err := json.Marshal(ajudante.Ola{Pedido: p.Pedido, Avisos: true})
	if err == nil {
		err = backend.Escrever(prw, backend.Msg{T: backend.TOla, Carga: carga})
	}
	if err != nil {
		log.Printf("backend: ola: %v; a sessao roda local", err)
		return false
	}
	prazo := ab.Prazo
	if prazo <= 0 {
		prazo = prazoPortao
	}
	t := time.AfterFunc(prazo, func() { _ = prw.Close() })
	resp, err := backend.NovoLeitor(prw).Ler()
	t.Stop()
	if err != nil || resp.T != backend.TPronto {
		motivo := resp.Erro
		if err != nil {
			motivo = err.Error()
		}
		log.Printf("backend: o porteiro nao entregou o backend (%s); a sessao roda local", motivo)
		return false
	}
	brw, err := ab.Backend(resp.Pipe, resp.PidBackend)
	if err != nil {
		log.Printf("backend: pipe do backend: %v; a sessao roda local", err)
		return false
	}
	srv := backend.NovoServidor(brw, ui)
	if err := srv.Iniciar(backend.Msg{Sessao: p.Sessao, Ticket: p.Ticket, Controle: p.Controle, SemSup: p.SemSup, Loja: p.Loja, TOTP: p.TOTP}); err != nil {
		srv.Fechar()
		log.Printf("backend: iniciar: %v; a sessao roda local", err)
		return false
	}
	if u, ok := ui.(interface{ AoEncerrar(func()) }); ok {
		u.AoEncerrar(func() { _ = srv.Encerrar() })
	}
	log.Print("backend: sessao em andamento pelo backend SYSTEM")
	if p.DefinirEspera != nil {
		p.DefinirEspera(srv.EncerrarEspera)
	}
	switch err := srv.Servir(ctx); err {
	case nil:
		log.Print("backend: sessao encerrada")
	default:
		log.Printf("backend: a conversa com o backend acabou (%v); faixa e aviso saem", err)
	}
	ui.Aviso(false, false) // aviso visivel nunca fica para tras
	return true
}

// uiPrograma e a Ui real do programa: as janelas de sempre e as chaves do usuario. Nenhum teste a usa (as janelas abririam na tela).
type uiPrograma struct {
	novoAviso func() indicador
	tela      telaPrincipal
	ss        *SemSupervisao
	comp      *Computador
	chave     *dispositivo.Chave
	sessao    string
	ctx       context.Context

	mu       sync.Mutex
	av       indicador
	encerrar func()
}

var _ backend.Ui = (*uiPrograma)(nil)

// Aviso mostra o indicador e so devolve true (o "ok" ao backend) se a janela existe de fato. Fechar o aviso (ativo=false) sempre devolve true.
func (u *uiPrograma) Aviso(ativo, controle bool) bool {
	u.mu.Lock()
	if u.av == nil {
		u.av = u.novoAviso()
		if a, ok := u.av.(interface{ AoEncerrar(func()) }); ok && u.encerrar != nil {
			a.AoEncerrar(u.encerrar)
		}
	}
	av := u.av
	u.mu.Unlock()
	av.Atualizar(ativo, controle)
	if !ativo {
		return true
	}
	if v, ok := av.(interface{ Visivel() bool }); ok {
		return v.Visivel()
	}
	return true
}

// AoEncerrar guarda o que o "Encerrar acesso" do icone faz; vale antes e depois de o aviso existir.
func (u *uiPrograma) AoEncerrar(f func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.encerrar = f
	if a, ok := u.av.(interface{ AoEncerrar(func()) }); ok {
		a.AoEncerrar(f)
	}
}

// Vivo: a thread da interface atende mensagens agora? Sem indicador nativo (testes, fora do Windows) nao ha thread a vigiar.
func (u *uiPrograma) Vivo() bool {
	u.mu.Lock()
	av := u.av
	u.mu.Unlock()
	if r, ok := av.(interface{ Responde() bool }); ok {
		return r.Responde()
	}
	return true
}

func (u *uiPrograma) ConfirmarCodigo(codigo string) bool { return confirmarCodigoLocal(codigo) }
func (u *uiPrograma) ConfirmarControle() bool            { return confirmarControleLocal() }
func (u *uiPrograma) FaixaSem(loja string, encerrar func()) (func(), bool) {
	return faixaSemSupervisaoOk(loja, encerrar)
}
func (u *uiPrograma) VerificarSenha(senha, totp string) backend.ResSenha {
	return resultadoDeVerificar(u.ss.Verificar(senha, totp))
}
func (u *uiPrograma) Resultado(correta bool) {
	cctx, cancel := context.WithTimeout(u.ctx, edgePrazo)
	defer cancel()
	if err := u.comp.SenhaResultado(cctx, u.sessao, correta); err != nil {
		log.Printf("aviso de senha ao servidor: %v", err)
	}
}
func (u *uiPrograma) AssinarImpressao(sessaoID, impressao string, carimbo int64) ([]byte, error) {
	return u.chave.AssinarImpressaoDTLS(u.comp.ComputadorID(), sessaoID, impressao, carimbo)
}
func (u *uiPrograma) Ticket(ctx context.Context) (string, error) {
	return u.comp.TicketSessao(ctx, u.sessao)
}
func (u *uiPrograma) Estado(texto string) { u.tela.Estado(texto) }

// Dados: copiar, colar e arquivos rodam aqui, como o usuario; o backend SYSTEM so repassa os quadros.
func (u *uiPrograma) Dados(enviar func(binario bool, quadro []byte) error) backend.Dados {
	if d := novoCanalDados(enviar); d != nil {
		return d
	}
	return nil
}
