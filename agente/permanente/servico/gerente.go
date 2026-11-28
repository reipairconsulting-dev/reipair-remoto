// Package servico e o servico Windows do acesso permanente: mantem a conexao
// de presenca com a sinalizacao e, quando chega um pedido de sessao permanente
// autorizado, inicia o processo de captura na sessao do console. A regra (o
// que conferir antes de lancar, uma sessao por vez, privacidade so se a
// politica permitir, derrubar tudo ao revogar) fica em Gerente e Presenca,
// atras de interfaces; so o que chama o Windows de verdade (SCM, sessao,
// token, pipe) fica em arquivos *_windows.go ou no executavel.
package servico

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
	"github.com/reipair/reipair-remoto/agente/permanente/privacidade"
)

// Argumentos que o servico aceita passar ao processo de captura. Os nomes sao
// a PROPOSTA do E5 para o modo permanente do agente (**A CONFIRMAR** com quem
// mexe no agente): o servico nunca repassa texto livre e NUNCA poe segredo na
// linha de comando (B5): ticket, URL do sinal e senha vao pelo canal local.
const (
	ArgPermanente = "-sessao-permanente"
	ArgCanal      = "-canal"
	ArgEntrada    = "-entrada"
	ArgTelaPreta  = "-tela-preta"
)

// ArgsPermitidos e a lista branca da validacao do lancador.
var ArgsPermitidos = map[string]bool{ArgPermanente: true, ArgCanal: true, ArgEntrada: true, ArgTelaPreta: true}

// Motivos de recusa devolvidos ao servidor.
const (
	ErroOcupado       = "dispositivo_ocupado"
	ErroBloqueado     = "dispositivo_bloqueado_localmente"
	ErroSemConta      = "acesso_permanente_nao_configurado"
	ErroPedidoInvalid = "pedido_invalido"
	ErroPrivacidade   = "privacidade_proibida"
	ErroSemSessao     = "sem_sessao_no_console"
	ErroLancamento    = "falha_ao_lancar"
	ErroIntegridade   = "instalacao_nao_confiavel"
)

// Resposta ao pedido de sessao.
type Resposta struct {
	Aceito bool
	Erro   string
}

// CanalLocal e o lado servidor do canal com o filho (canal.Pipe no Windows).
type CanalLocal interface {
	Nome() string
	Aceitar(ctx context.Context, pidEsperado uint32, prazo time.Duration) (io.ReadWriteCloser, error)
	Fechar()
}

// Gerente decide e lanca.
type Gerente struct {
	Lancador      lancador.Lancador
	DirInstalacao string
	ExeCaptura    string // caminho absoluto, dentro de DirInstalacao
	// Modo: o padrao (valor zero) e ModoUsuario (B3). ModoSistema so por opcao explicita de teste.
	Modo    lancador.Modo
	Desktop string // vazio = padrao
	// SinalURL e a URL FIXA do Worker (destinos.Efetivos().SinalURL); nunca vem da mensagem de presenca (B5).
	SinalURL string
	Info     func() (conta.Info, error)
	// ConferirIntegridade roda ANTES de cada lancamento: pasta de dados, pasta de
	// instalacao e executavel (B2/B4). Erro = recusa o pedido.
	ConferirIntegridade func() error
	// AbrirCanal cria o pipe (antes de lancar o filho) com ACL para o SID alvo.
	AbrirCanal func(sidAlvo string) (CanalLocal, error)
	// Verificador e Relator atendem a conferencia de senha vinda do filho.
	Verificador canal.Verificador
	Relator     canal.Relator
	// PrazoAutenticacao: se o tecnico nao confirmar senha (e TOTP) nesse tempo, o filho e derrubado (B7). Padrao 2 min.
	PrazoAutenticacao time.Duration
	PrazoConexao      time.Duration // quanto o filho tem para conectar ao canal; padrao 30 s
	Agora             func() time.Time
	Log               func(formato string, args ...any)

	mu        sync.Mutex
	atual     *sessaoAtiva
	notificar func(Msg) // avisa o servidor (pela presenca) que uma sessao terminou
}

// DefinirNotificar troca o destino dos avisos de fim de sessao (a presenca
// liga ao conectar e desliga ao cair).
func (g *Gerente) DefinirNotificar(f func(Msg)) {
	g.mu.Lock()
	g.notificar = f
	g.mu.Unlock()
}

type sessaoAtiva struct {
	id     string
	proc   lancador.Processo
	parar  chan struct{}
	once   sync.Once // B9: fecha `parar` uma unica vez
	cancel context.CancelFunc
	motivo string
}

func (s *sessaoAtiva) pararJa() { s.once.Do(func() { close(s.parar) }) }

func (g *Gerente) agora() time.Time {
	if g.Agora != nil {
		return g.Agora()
	}
	return time.Now()
}

func (g *Gerente) log(f string, a ...any) {
	if g.Log != nil {
		g.Log(f, a...)
	}
}

// Ocupado diz se ha sessao em andamento.
func (g *Gerente) Ocupado() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.atual != nil
}

// Iniciar confere tudo e lanca o processo de captura. Nunca lanca se qualquer
// conferencia falhar. O ticket NAO vai na linha de comando: vai pelo canal
// local, depois de o servico conferir que quem conectou e o PID do filho.
func (g *Gerente) Iniciar(m Msg) Resposta {
	if err := ValidarPedido(m); err != nil {
		g.log("pedido recusado: %v", err)
		return Resposta{Erro: ErroPedidoInvalid}
	}
	info, err := g.Info()
	if err != nil {
		return Resposta{Erro: ErroSemConta}
	}
	if g.agora().Before(info.BloqueadoAte) {
		return Resposta{Erro: ErroBloqueado}
	}
	if g.ConferirIntegridade != nil {
		if err := g.ConferirIntegridade(); err != nil {
			g.log("integridade da instalacao falhou, pedido recusado: %v", err)
			return Resposta{Erro: ErroIntegridade}
		}
	}
	perfil := Perfil{}
	if m.Perfil != nil {
		perfil = *m.Perfil
	}
	// Confere a privacidade AQUI tambem, sem confiar so no servidor: o dono
	// marcou? a loja permite? e permanente? pediu?
	if perfil.Privacidade {
		if err := privacidade.Decidir(privacidade.Politica{
			LancadaPeloServico: true, SessaoPermanente: true, PerfilPediu: true,
			LojaPermite: m.LojaPermitePrivacidade, DonoPermitiu: info.TelaPretaPermitida,
		}); err != nil {
			g.log("privacidade negada: %v", err)
			return Resposta{Erro: ErroPrivacidade}
		}
	}

	g.mu.Lock()
	if g.atual != nil {
		g.mu.Unlock()
		return Resposta{Erro: ErroOcupado} // uma sessao por dispositivo
	}
	// Reserva o lugar antes de lancar, para dois pedidos simultaneos nao passarem.
	ctx, cancel := context.WithCancel(context.Background())
	reserva := &sessaoAtiva{id: m.Sessao, parar: make(chan struct{}), cancel: cancel}
	g.atual = reserva
	g.mu.Unlock()
	liberar := func() {
		cancel()
		g.mu.Lock()
		if g.atual == reserva {
			g.atual = nil
		}
		g.mu.Unlock()
	}

	sid, err := g.Lancador.SidDoAlvo(g.Modo)
	if err != nil {
		liberar()
		if err == lancador.ErrSemSessao {
			return Resposta{Erro: ErroSemSessao}
		}
		g.log("SID do alvo: %v", err)
		return Resposta{Erro: ErroLancamento}
	}
	pipe, err := g.AbrirCanal(sid)
	if err != nil {
		liberar()
		g.log("abrir o canal local: %v", err)
		return Resposta{Erro: ErroLancamento}
	}

	args := []string{ArgPermanente, ArgCanal + "=" + pipe.Nome()}
	if perfil.Controle {
		args = append(args, ArgEntrada)
	}
	if perfil.Privacidade {
		args = append(args, ArgTelaPreta)
	}
	ped := lancador.Pedido{Exe: g.ExeCaptura, Args: args, Modo: g.Modo, Desktop: g.Desktop}
	if err := lancador.ValidarPedido(ped, g.DirInstalacao, ArgsPermitidos); err != nil {
		pipe.Fechar()
		liberar()
		g.log("pedido de lancamento recusado pela validacao: %v", err)
		return Resposta{Erro: ErroLancamento}
	}

	proc, err := g.Lancador.Iniciar(ped)
	if err != nil {
		pipe.Fechar()
		liberar()
		g.log("falha ao lancar a captura: %v", err)
		if err == lancador.ErrSemSessao {
			return Resposta{Erro: ErroSemSessao}
		}
		return Resposta{Erro: ErroLancamento}
	}
	g.mu.Lock()
	reserva.proc = proc
	g.mu.Unlock()

	cfg := canal.Config{Sessao: m.Sessao, Ticket: m.Ticket, Sinal: g.SinalURL, DispositivoID: info.DispositivoID,
		Entrada: perfil.Controle, TelaPreta: perfil.Privacidade, ExigeTOTP: info.TOTPAtivo}
	go g.atenderCanal(ctx, reserva, pipe, proc.PID(), cfg)
	go g.vigiar(reserva)
	g.log("sessao %s: captura iniciada (pid %d, modo %s)", m.Sessao, proc.PID(), g.Modo)
	return Resposta{Aceito: true}
}

// atenderCanal entrega a configuracao ao filho e confere a senha dele; sem
// autenticar no prazo, derruba a sessao (B7).
func (g *Gerente) atenderCanal(ctx context.Context, s *sessaoAtiva, pipe CanalLocal, pid uint32, cfg canal.Config) {
	defer pipe.Fechar()
	prazoCon := g.PrazoConexao
	if prazoCon <= 0 {
		prazoCon = 30 * time.Second
	}
	prazoAut := g.PrazoAutenticacao
	if prazoAut <= 0 {
		prazoAut = 2 * time.Minute
	}
	rw, err := pipe.Aceitar(ctx, pid, prazoCon)
	if err != nil {
		if ctx.Err() == nil {
			g.log("sessao %s: canal local: %v", s.id, err)
			g.Encerrar(s.id, "canal_local_falhou")
		}
		return
	}
	defer rw.Close()
	autenticada := make(chan struct{})
	var uma sync.Once
	espera := time.AfterFunc(prazoAut, func() {
		select {
		case <-autenticada:
		default:
			g.log("sessao %s: senha nao confirmada em %s, derrubando", s.id, prazoAut)
			g.Encerrar(s.id, "senha_nao_confirmada")
		}
	})
	defer espera.Stop()
	err = canal.Atender(ctx, rw, cfg, g.Verificador, g.Relator, func() { uma.Do(func() { close(autenticada) }) })
	select {
	case <-autenticada:
	default:
		if ctx.Err() == nil {
			g.log("sessao %s: canal terminou sem autenticar: %v", s.id, err)
			g.Encerrar(s.id, "senha_nao_confirmada")
		}
	}
}

// vigiar espera o processo acabar (ou ser mandado parar) e avisa o servidor.
func (g *Gerente) vigiar(s *sessaoAtiva) {
	codigo, terminou := s.proc.Esperar(s.parar)
	s.proc.Fechar()
	s.cancel()
	g.mu.Lock()
	motivo := s.motivo
	notificar := g.notificar
	if g.atual == s {
		g.atual = nil
	}
	g.mu.Unlock()
	if motivo == "" {
		motivo = "agente_fechado"
		if terminou && codigo != 0 {
			motivo = "queda_de_conexao"
		}
	}
	g.log("sessao %s encerrada (%s, codigo %d)", s.id, motivo, codigo)
	if notificar != nil {
		notificar(Msg{V: VersaoMsg, Tipo: TipoSessaoEncerrada, Sessao: s.id, Motivo: motivo})
	}
}

// Encerrar derruba a sessao dada (ou a atual, se id vazio) com o motivo.
// Pode ser chamado de varias goroutines ao mesmo tempo (B9: sync.Once).
func (g *Gerente) Encerrar(id, motivo string) bool {
	g.mu.Lock()
	s := g.atual
	if s == nil || (id != "" && !strings.EqualFold(s.id, id)) {
		g.mu.Unlock()
		return false
	}
	if s.motivo == "" {
		s.motivo = motivo // o primeiro motivo vale
	}
	proc := s.proc
	g.mu.Unlock()
	if proc != nil {
		_ = proc.Encerrar()
	}
	s.pararJa()
	return true
}

// EncerrarTudo e chamado ao parar o servico ou ao revogar o dispositivo.
func (g *Gerente) EncerrarTudo(motivo string) { g.Encerrar("", motivo) }

// Descricao e util para o log de partida.
func (g *Gerente) Descricao() string {
	return fmt.Sprintf("captura=%s modo=%s", g.ExeCaptura, g.Modo)
}
