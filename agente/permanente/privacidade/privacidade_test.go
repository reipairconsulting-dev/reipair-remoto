package privacidade

import (
	"errors"
	"testing"
)

type telaFalsa struct {
	liga, desliga int
	erro          error
}

func (t *telaFalsa) Ligar() error {
	if t.erro != nil {
		return t.erro
	}
	t.liga++
	return nil
}
func (t *telaFalsa) Desligar() { t.desliga++ }

var tudo = Politica{LancadaPeloServico: true, SessaoPermanente: true, PerfilPediu: true, LojaPermite: true, DonoPermitiu: true}

func TestDecidirExigeAsQuatroCondicoes(t *testing.T) {
	if err := Decidir(tudo); err != nil {
		t.Fatalf("todas as condicoes valendo deveria permitir: %v", err)
	}
	casos := []struct {
		nome string
		mut  func(*Politica)
		erro error
	}{
		{"agente aberto na mao (B9)", func(p *Politica) { p.LancadaPeloServico = false }, ErrNaoLancada},
		{"assistida", func(p *Politica) { p.SessaoPermanente = false }, ErrNaoPermanente},
		{"perfil nao pediu", func(p *Politica) { p.PerfilPediu = false }, ErrNaoPediu},
		{"loja nega", func(p *Politica) { p.LojaPermite = false }, ErrLojaNegou},
		{"dono nega", func(p *Politica) { p.DonoPermitiu = false }, ErrDonoNegou},
	}
	for _, c := range casos {
		p := tudo
		c.mut(&p)
		if err := Decidir(p); !errors.Is(err, c.erro) {
			t.Errorf("%s: esperava %v, veio %v", c.nome, c.erro, err)
		}
	}
	// Tudo falso: a primeira negativa (assistida) e a que aparece.
	if err := Decidir(Politica{}); !errors.Is(err, ErrNaoLancada) {
		t.Errorf("politica vazia: %v", err)
	}
}

func TestControleNaoLigaSemPolitica(t *testing.T) {
	tela := &telaFalsa{}
	var eventos []string
	c := &Controle{Tela: tela, Evento: func(n string) { eventos = append(eventos, n) }}
	p := tudo
	p.SessaoPermanente = false
	if err := c.Ligar(p); !errors.Is(err, ErrNaoPermanente) {
		t.Fatalf("assistida deveria negar: %v", err)
	}
	if tela.liga != 0 || c.Ligada() || len(eventos) != 0 {
		t.Fatal("a tela nao pode ser tocada quando a politica nega")
	}
}

func TestControleLigaDesligaEEventos(t *testing.T) {
	tela := &telaFalsa{}
	var eventos []string
	c := &Controle{Tela: tela, Evento: func(n string) { eventos = append(eventos, n) }}
	if err := c.Ligar(tudo); err != nil || !c.Ligada() {
		t.Fatalf("ligar: %v", err)
	}
	if err := c.Ligar(tudo); !errors.Is(err, ErrJaLigada) {
		t.Fatalf("ligar duas vezes: %v", err)
	}
	c.Desligar()
	c.Desligar() // idempotente
	if tela.liga != 1 || tela.desliga != 1 || c.Ligada() {
		t.Fatalf("liga=%d desliga=%d", tela.liga, tela.desliga)
	}
	if len(eventos) != 2 || eventos[0] != "ModoPrivacidadeAtivado" || eventos[1] != "ModoPrivacidadeEncerrado" {
		t.Fatalf("eventos: %v", eventos)
	}
}

func TestFalhaAoLigarNaoMarcaLigada(t *testing.T) {
	c := &Controle{Tela: &telaFalsa{erro: errors.New("sem suporte")}}
	if err := c.Ligar(tudo); err == nil || c.Ligada() {
		t.Fatalf("falha deveria propagar e nao marcar ligada: %v", err)
	}
	c.Desligar() // nao pode chamar Desligar da tela
}
