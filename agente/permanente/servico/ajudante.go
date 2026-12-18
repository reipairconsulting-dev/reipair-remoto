package servico

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
)

// ArgAjudante e o UNICO argumento que o servico passa ao programa para lanca-lo como ajudante da tela segura.
const ArgAjudante = "-ajudante-seguro"

// SupervisorAjudante mantem, na sessao do console, UM processo ajudante (o proprio ReiPairRemoto.exe com "-ajudante-seguro") rodando como SYSTEM
// enquanto houver usuario logado nela; troca de sessao/usuario o reinicia, logoff o derruba. O servico NAO abre porta, NAO fala com a rede e NAO
// decide nada sobre sessao remota: quem autoriza e o proprio ajudante, que reconfere o pedido assinado pelo servidor (ajudante/autorizacao.go).
type SupervisorAjudante struct {
	Lancador      lancador.Lancador
	DirInstalacao string
	Exe           string // caminho absoluto do ReiPairRemoto.exe, dentro de DirInstalacao
	// ConferirIntegridade roda ANTES de cada lancamento (dono e ACL da pasta e do exe). Erro = nao lanca.
	ConferirIntegridade func() error
	Log                 func(string, ...any)

	mu       sync.Mutex
	proc     lancador.Processo
	lancadoE ajudante.Alvo
	fechado  chan struct{}
}

func (s *SupervisorAjudante) log(f string, a ...any) {
	if s.Log != nil {
		s.Log(f, a...)
	}
}

func (s *SupervisorAjudante) alvo() ajudante.Alvo {
	id, ok := s.Lancador.SessaoAtiva()
	if !ok {
		return ajudante.Alvo{}
	}
	sid, err := s.Lancador.SidDoAlvo(lancador.ModoUsuario)
	if err != nil {
		return ajudante.Alvo{Sessao: id, Ok: true} // sessao do console sem usuario (tela de login)
	}
	return ajudante.Alvo{Sessao: id, SID: sid, Ok: true}
}

// vivo confere se o processo ainda existe (espera zero: canal ja fechado).
func (s *SupervisorAjudante) vivo() bool {
	if s.proc == nil {
		return false
	}
	if s.fechado == nil {
		s.fechado = make(chan struct{})
		close(s.fechado)
	}
	if _, terminou := s.proc.Esperar(s.fechado); terminou {
		s.proc.Fechar()
		s.proc = nil
		s.log("ajudante terminou sozinho")
		return false
	}
	return true
}

// Passo executa UMA rodada de decisao (chamado a cada poucos segundos).
func (s *SupervisorAjudante) Passo() {
	s.mu.Lock()
	defer s.mu.Unlock()
	agora := s.alvo()
	switch ajudante.Decidir(s.vivo(), s.lancadoE, agora) {
	case ajudante.Derrubar:
		s.derrubar("sem usuario na sessao do console")
	case ajudante.Reiniciar:
		s.derrubar("sessao ou usuario do console mudou")
		s.lancar(agora)
	case ajudante.Lancar:
		s.lancar(agora)
	}
}

func (s *SupervisorAjudante) derrubar(motivo string) {
	if s.proc != nil {
		s.log("derrubando o ajudante: %s", motivo)
		_ = s.proc.Encerrar()
		s.proc.Fechar()
		s.proc = nil
	}
}

var errIntegridade = errors.New("instalacao nao confiavel")

func (s *SupervisorAjudante) lancar(alvo ajudante.Alvo) {
	if s.ConferirIntegridade != nil {
		if err := s.ConferirIntegridade(); err != nil {
			s.log("ajudante NAO lancado: %v: %v", errIntegridade, err)
			return
		}
	}
	ped := lancador.Pedido{Exe: s.Exe, Args: []string{ArgAjudante}, Modo: lancador.ModoSistema}
	if err := lancador.ValidarPedido(ped, s.DirInstalacao, map[string]bool{ArgAjudante: true}); err != nil {
		s.log("ajudante NAO lancado (validacao): %v", err)
		return
	}
	p, err := s.Lancador.Iniciar(ped)
	if err != nil {
		s.log("falha ao lancar o ajudante: %v", err)
		return
	}
	s.proc, s.lancadoE = p, alvo
	s.log("ajudante lancado (pid %d, sessao %d)", p.PID(), alvo.Sessao)
}

// Parar derruba o ajudante (parada do servico).
func (s *SupervisorAjudante) Parar() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.derrubar("servico parando")
}

// Rodar repete Passo a cada intervalo ate ctx acabar; ao sair derruba o ajudante.
func (s *SupervisorAjudante) Rodar(ctx context.Context, intervalo time.Duration) {
	defer s.Parar()
	if intervalo <= 0 {
		intervalo = 2 * time.Second
	}
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		s.Passo()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ExeDoAjudante monta o caminho do programa dentro da pasta de instalacao.
func ExeDoAjudante(dir string) string { return filepath.Join(dir, "ReiPairRemoto.exe") }
