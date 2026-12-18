package servico

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
)

type procAjudFalso struct {
	pid       uint32
	morto     bool
	encerrado bool
}

func (p *procAjudFalso) PID() uint32 { return p.pid }
func (p *procAjudFalso) Esperar(<-chan struct{}) (uint32, bool) {
	return 0, p.morto
}
func (p *procAjudFalso) Encerrar() error { p.encerrado = true; return nil }
func (p *procAjudFalso) Fechar()         {}

type lancAjudFalso struct {
	sessao  uint32
	temSess bool
	sid     string
	lancou  []lancador.Pedido
	procs   []*procAjudFalso
	falha   error
}

func (l *lancAjudFalso) SessaoAtiva() (uint32, bool) { return l.sessao, l.temSess }
func (l *lancAjudFalso) SidDoAlvo(m lancador.Modo) (string, error) {
	if m != lancador.ModoUsuario {
		return "", errors.New("o supervisor so consulta o usuario")
	}
	if l.sid == "" {
		return "", lancador.ErrSemSessao
	}
	return l.sid, nil
}
func (l *lancAjudFalso) Iniciar(p lancador.Pedido) (lancador.Processo, error) {
	if l.falha != nil {
		return nil, l.falha
	}
	l.lancou = append(l.lancou, p)
	pr := &procAjudFalso{pid: uint32(100 + len(l.procs))}
	l.procs = append(l.procs, pr)
	return pr, nil
}

func novoSup(l *lancAjudFalso) *SupervisorAjudante {
	dir := filepath.Join(`C:\`, "Program Files", "ReiPair Remoto")
	if filepath.Separator == '/' {
		dir = "/opt/rp"
	}
	return &SupervisorAjudante{Lancador: l, DirInstalacao: dir, Exe: ExeDoAjudante(dir)}
}

func TestSupervisorLancaComoSistemaSoComArgumentoFixo(t *testing.T) {
	l := &lancAjudFalso{sessao: 2, temSess: true, sid: "S-1-5-21-1"}
	s := novoSup(l)
	s.Passo()
	if len(l.lancou) != 1 {
		t.Fatal("deveria lancar")
	}
	p := l.lancou[0]
	if p.Modo != lancador.ModoSistema || len(p.Args) != 1 || p.Args[0] != ArgAjudante {
		t.Fatalf("pedido: %+v", p)
	}
	s.Passo() // estavel: nao lanca de novo
	if len(l.lancou) != 1 {
		t.Fatal("lancou duplicado")
	}
}

func TestSupervisorTelaDeLoginNaoLanca(t *testing.T) {
	l := &lancAjudFalso{sessao: 1, temSess: true} // sem usuario
	s := novoSup(l)
	s.Passo()
	if len(l.lancou) != 0 {
		t.Fatal("nao ha usuario a quem dar acesso")
	}
}

func TestSupervisorReiniciaNaTrocaDeSessaoEDerrubaNoLogoff(t *testing.T) {
	l := &lancAjudFalso{sessao: 2, temSess: true, sid: "S-1-5-21-1"}
	s := novoSup(l)
	s.Passo()
	l.sessao, l.sid = 3, "S-1-5-21-2" // troca rapida de usuario
	s.Passo()
	if len(l.lancou) != 2 || !l.procs[0].encerrado {
		t.Fatalf("lancou=%d antigo encerrado=%v", len(l.lancou), l.procs[0].encerrado)
	}
	l.sid = "" // logoff
	s.Passo()
	if !l.procs[1].encerrado {
		t.Fatal("logoff deve derrubar o ajudante")
	}
}

func TestSupervisorRelancaSeMorreu(t *testing.T) {
	l := &lancAjudFalso{sessao: 2, temSess: true, sid: "S-1-5-21-1"}
	s := novoSup(l)
	s.Passo()
	l.procs[0].morto = true
	s.Passo()
	if len(l.lancou) != 2 {
		t.Fatal("deveria relancar")
	}
}

func TestSupervisorNaoLancaSeIntegridadeFalha(t *testing.T) {
	l := &lancAjudFalso{sessao: 2, temSess: true, sid: "S-1-5-21-1"}
	s := novoSup(l)
	s.ConferirIntegridade = func() error { return errors.New("pasta com ACL frouxa") }
	s.Passo()
	if len(l.lancou) != 0 {
		t.Fatal("lancou com a instalacao nao confiavel")
	}
}

func TestSupervisorRecusaExeForaDaPasta(t *testing.T) {
	l := &lancAjudFalso{sessao: 2, temSess: true, sid: "S-1-5-21-1"}
	s := novoSup(l)
	s.Exe = filepath.Join(filepath.Dir(s.DirInstalacao), "outro", "ReiPairRemoto.exe")
	s.Passo()
	if len(l.lancou) != 0 {
		t.Fatal("lancou exe fora da pasta de instalacao")
	}
}
