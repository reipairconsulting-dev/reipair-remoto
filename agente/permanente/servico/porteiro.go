package servico

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
)

// Porteiro (0.7, modelo AnyDesk) e o servico no papel de PORTEIRO do backend SYSTEM por conexao. Ele NAO captura, NAO fala com a rede e NAO decide a sessao:
//
//  1. escuta o pipe "reipair-remoto-backend" (ACL SYSTEM + usuario do console) enquanto houver usuario logado no console;
//  2. confere o cliente (PID, sessao do console, executavel instalado), o pedido assinado (Autorizador, com o computador VINCULADO ao usuario) e a integridade
//     da instalacao;
//  3. lanca UM backend por vez ("ReiPairRemoto.exe -backend -canal=<nome>", SYSTEM, sessao do console, em Job) e o apresenta ao programa;
//  4. derruba o backend na troca de sessao ou usuario, na parada do servico, na queda do programa (pipe fechou), na queda do backend e ao fim do teto de duracao.

// Argumentos que o porteiro passa ao backend (lista branca do lancador). O ticket e o pedido NUNCA vao na linha de comando.
const (
	ArgBackend = "-backend"
	// ArgCanal ja existe (gerente.go): "-canal=<nome do pipe de controle>".
	NomePipePorteiro = "reipair-remoto-backend"
)

// Prazos do porteiro.
const (
	// FolgaLancamento e quanto o pedido assinado pode ja ter vencido quando o porteiro e o backend o conferem (ver ajudante.FolgaLancamento).
	FolgaLancamento = ajudante.FolgaLancamento
	// DuracaoMaximaBackend: o porteiro derruba o backend ao chegar aqui.
	DuracaoMaximaBackend = ajudante.DuracaoMaximaBackend
	// prazoPronto: tempo para o backend conectar ao pipe de controle e dizer "pronto".
	prazoPronto  = 30 * time.Second
	prazoOla     = 5 * time.Second
	esperaAceite = 24 * time.Hour
)

// PipeLocal e o pipe do porteiro (canal.Pipe reutilizavel no Windows): uma conexao por vez.
type PipeLocal interface {
	AceitarSe(ctx context.Context, prazo time.Duration, valida func(pid uint32) error) (io.ReadWriteCloser, error)
	Fechar()
}

// Conferidor confere o Ola (*ajudante.Autorizador).
type Conferidor interface {
	Conferir(carga []byte, computador string) (ajudante.Autorizacao, error)
}

type Porteiro struct {
	Lancador      lancador.Lancador
	DirInstalacao string
	Exe           string // caminho absoluto do ReiPairRemoto.exe, dentro de DirInstalacao
	// ConferirIntegridade roda ANTES de cada lancamento (dono e ACL da pasta e do exe). Erro = nao lanca.
	ConferirIntegridade func() error
	// AbrirPorteiro cria o pipe do porteiro para o usuario do console (SID).
	AbrirPorteiro func(sidUsuario string) (PipeLocal, error)
	// AbrirControle cria o pipe de controle de UM backend (so SYSTEM; nome sorteado) antes de lancar o filho.
	AbrirControle func() (CanalLocal, error)
	// NomePipePrograma sorteia o nome do pipe que o backend cria para o programa.
	NomePipePrograma func() (string, error)
	// ConferirCliente confere quem conectou ao pipe do porteiro: sessao do console e executavel instalado.
	ConferirCliente func(pid, sessaoConsole uint32) error
	Autorizador     Conferidor
	// Computador devolve o id de computador VINCULADO ao usuario (ajudante.json), nunca o que o programa disser.
	Computador func(sid string) (string, error)
	Log        func(string, ...any)
	// Prazos (zero = padrao); so os testes mudam.
	PrazoPronto   time.Duration
	DuracaoMaxima time.Duration

	mu         sync.Mutex
	pipe       PipeLocal
	pipeAlvo   ajudante.Alvo
	cancelPipe context.CancelFunc
	ativo      *backendAtivo
}

type backendAtivo struct {
	alvo    ajudante.Alvo
	derruba chan string // pedido de queda (troca de alvo, parada)
	uma     sync.Once
}

func (b *backendAtivo) derrubar(motivo string) { b.uma.Do(func() { b.derruba <- motivo }) }

// abortarSeMudou confere, sem bloquear, se esta conexao ainda vale: nenhum pedido de queda chegou (b.derruba), o contexto nao acabou e o alvo atual
// (sessao do console e usuario) ainda e o alvo recebido. Devolve o motivo ("" = pode seguir). Chamado logo antes de lancar o backend e antes de
// entregar o "pronto": o alvo pode mudar durante as conferencias (Win+L, troca de usuario) e um backend lancado para o alvo antigo nao pode seguir.
func (p *Porteiro) abortarSeMudou(ctx context.Context, b *backendAtivo, alvo ajudante.Alvo) string {
	select {
	case m := <-b.derruba:
		return m
	default:
	}
	if ctx.Err() != nil {
		return "porteiro parando"
	}
	if p.alvo() != alvo {
		return "sessao ou usuario do console mudou"
	}
	return ""
}

func (p *Porteiro) log(f string, a ...any) {
	if p.Log != nil {
		p.Log(f, a...)
	}
}

func (p *Porteiro) alvo() ajudante.Alvo {
	id, ok := p.Lancador.SessaoAtiva()
	if !ok {
		return ajudante.Alvo{}
	}
	sid, err := p.Lancador.SidDoAlvo(lancador.ModoUsuario)
	if err != nil {
		return ajudante.Alvo{Sessao: id, Ok: true} // sessao do console sem usuario (tela de login)
	}
	return ajudante.Alvo{Sessao: id, SID: sid, Ok: true}
}

// Passo faz UMA rodada: mantem o pipe do porteiro para o alvo atual e derruba o backend se o alvo mudou (outra sessao ou outro usuario) ou acabou.
func (p *Porteiro) Passo() {
	agora := p.alvo()
	temAlvo := agora.Ok && agora.SID != ""
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pipe != nil && (!temAlvo || agora != p.pipeAlvo) {
		p.log("porteiro: sessao ou usuario do console mudou; derrubando o backend e trocando o pipe")
		p.fecharPipeLocked("sessao ou usuario do console mudou")
	}
	if p.pipe == nil && temAlvo {
		pipe, err := p.AbrirPorteiro(agora.SID)
		if err != nil {
			p.log("porteiro: nao abriu o pipe: %v", err)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		p.pipe, p.pipeAlvo, p.cancelPipe = pipe, agora, cancel
		go p.aceitar(ctx, pipe, agora)
	}
}

func (p *Porteiro) fecharPipeLocked(motivo string) {
	if p.ativo != nil {
		p.ativo.derrubar(motivo)
	}
	if p.cancelPipe != nil {
		p.cancelPipe()
	}
	if p.pipe != nil {
		p.pipe.Fechar()
	}
	p.pipe, p.cancelPipe = nil, nil
}

// aceitar atende o pipe, UMA conexao por vez, ate o contexto acabar.
func (p *Porteiro) aceitar(ctx context.Context, pipe PipeLocal, alvo ajudante.Alvo) {
	for ctx.Err() == nil {
		var pid uint32
		rw, err := pipe.AceitarSe(ctx, esperaAceite, func(c uint32) error {
			pid = c
			return p.ConferirCliente(c, alvo.Sessao)
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.log("porteiro: conexao recusada: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		p.atender(ctx, rw, pid, alvo)
	}
}

func (p *Porteiro) recusar(rw io.Writer, motivo string) {
	p.log("porteiro: pedido recusado: %s", motivo)
	_ = backend.Escrever(rw, backend.Msg{T: backend.TRecusado, Erro: motivo})
}

func (p *Porteiro) reservar(alvo ajudante.Alvo) *backendAtivo {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ativo != nil {
		return nil
	}
	p.ativo = &backendAtivo{alvo: alvo, derruba: make(chan string, 1)}
	return p.ativo
}

func (p *Porteiro) liberar(b *backendAtivo) {
	p.mu.Lock()
	if p.ativo == b {
		p.ativo = nil
	}
	p.mu.Unlock()
}

// atender trata UMA conexao do programa de ponta a ponta: ola, conferencias, lancamento, "pronto" e acompanhamento ate o backend ou o programa acabar.
func (p *Porteiro) atender(ctx context.Context, rw io.ReadWriteCloser, pidPrograma uint32, alvo ajudante.Alvo) {
	defer rw.Close()
	b := p.reservar(alvo)
	if b == nil { // um backend por vez
		p.recusar(rw, "ocupado")
		return
	}
	defer p.liberar(b)
	leitor := backend.NovoLeitor(rw)
	t := time.AfterFunc(prazoOla, func() { _ = rw.Close() })
	ola, err := leitor.Ler()
	t.Stop()
	if err != nil || ola.T != backend.TOla {
		p.log("porteiro: abertura invalida do programa")
		return
	}
	if p.ConferirIntegridade != nil {
		if err := p.ConferirIntegridade(); err != nil {
			p.recusar(rw, "instalacao_nao_confiavel")
			p.log("porteiro: %v: %v", errIntegridade, err)
			return
		}
	}
	computador, err := p.Computador(alvo.SID)
	if err != nil {
		p.recusar(rw, "sem_vinculo")
		return
	}
	if _, err := p.Autorizador.Conferir(ola.Carga, computador); err != nil {
		p.recusar(rw, "nao_autorizado")
		p.log("porteiro: autorizacao recusada: %v", err)
		return
	}
	ctrl, err := p.AbrirControle()
	if err != nil {
		p.recusar(rw, "falha_ao_lancar")
		p.log("porteiro: pipe de controle: %v", err)
		return
	}
	defer ctrl.Fechar()
	nomePrograma, err := p.NomePipePrograma()
	if err != nil {
		p.recusar(rw, "falha_ao_lancar")
		return
	}
	ped := lancador.Pedido{Exe: p.Exe, Args: []string{ArgBackend, ArgCanal + "=" + ctrl.Nome()}, Modo: lancador.ModoSistema}
	if err := lancador.ValidarPedido(ped, p.DirInstalacao, map[string]bool{ArgBackend: true, ArgCanal: true}); err != nil {
		p.recusar(rw, "falha_ao_lancar")
		p.log("porteiro: validacao: %v", err)
		return
	}
	if motivo := p.abortarSeMudou(ctx, b, alvo); motivo != "" {
		p.recusar(rw, "sessao_mudou")
		p.log("porteiro: backend nao lancado: %s", motivo)
		return
	}
	proc, err := p.Lancador.Iniciar(ped)
	if err != nil {
		p.recusar(rw, "falha_ao_lancar")
		p.log("porteiro: falha ao lancar o backend: %v", err)
		return
	}
	defer proc.Fechar() // derruba o processo (Job) e solta o handle
	defer proc.Encerrar()
	p.log("porteiro: backend lancado (pid %d, sessao %d)", proc.PID(), alvo.Sessao)

	prazo := p.PrazoPronto
	if prazo <= 0 {
		prazo = prazoPronto
	}
	crw, err := ctrl.Aceitar(ctx, proc.PID(), prazo)
	if err != nil {
		p.recusar(rw, "falha_ao_lancar")
		p.log("porteiro: o backend nao conectou ao pipe de controle: %v", err)
		return
	}
	defer crw.Close()
	if err := backend.Escrever(crw, backend.Msg{T: backend.TConfig, Carga: ola.Carga, PidPrograma: pidPrograma, Sid: alvo.SID, Pipe: nomePrograma}); err != nil {
		p.recusar(rw, "falha_ao_lancar")
		return
	}
	cl := backend.NovoLeitor(crw)
	tp := time.AfterFunc(prazo, func() { _ = crw.Close() })
	resp, err := cl.Ler()
	tp.Stop()
	if err != nil || resp.T != backend.TPronto {
		p.recusar(rw, "falha_ao_lancar")
		p.log("porteiro: o backend nao ficou pronto (%v)", err)
		return
	}
	if motivo := p.abortarSeMudou(ctx, b, alvo); motivo != "" {
		p.recusar(rw, "sessao_mudou")
		p.log("porteiro: backend (pid %d) derrubado antes do pronto: %s", proc.PID(), motivo)
		return // os defer derrubam o processo
	}
	if err := backend.Escrever(rw, backend.Msg{T: backend.TPronto, PidBackend: proc.PID(), Pipe: nomePrograma}); err != nil {
		return
	}

	// Acompanhamento: o primeiro que acontecer derruba o backend.
	parar := make(chan struct{})
	defer close(parar)
	progFechou, ctlFechou, procMorreu := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { // programa: qualquer coisa alem do fim do pipe e ignorada
		defer close(progFechou)
		for {
			if _, err := leitor.Ler(); err != nil {
				return
			}
		}
	}()
	go func() {
		defer close(ctlFechou)
		for {
			if _, err := cl.Ler(); err != nil {
				return
			}
		}
	}()
	go func() {
		if _, terminou := proc.Esperar(parar); terminou {
			close(procMorreu)
		}
	}()
	max := p.DuracaoMaxima
	if max <= 0 {
		max = DuracaoMaximaBackend
	}
	teto := time.NewTimer(max)
	defer teto.Stop()
	var motivo string
	select {
	case m := <-b.derruba:
		motivo = m
	case <-progFechou:
		motivo = "o programa fechou o pipe"
	case <-ctlFechou:
		motivo = "o backend fechou o pipe de controle"
	case <-procMorreu:
		motivo = "o backend terminou"
	case <-teto.C:
		motivo = "teto de duracao do backend"
	case <-ctx.Done():
		motivo = "porteiro parando"
	}
	p.log("porteiro: encerrando o backend (pid %d): %s", proc.PID(), motivo)
}

// Parar derruba o backend e fecha o pipe (parada do servico).
func (p *Porteiro) Parar() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fecharPipeLocked("servico parando")
}

// Rodar repete Passo a cada intervalo ate ctx acabar; ao sair derruba tudo.
func (p *Porteiro) Rodar(ctx context.Context, intervalo time.Duration) {
	defer p.Parar()
	if intervalo <= 0 {
		intervalo = 2 * time.Second
	}
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		p.Passo()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
