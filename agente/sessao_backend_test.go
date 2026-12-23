package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

const (
	pipeBackendTeste = "reipair-remoto-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sessaoBackendTst = "aaaaaaaa-0000-4000-8000-000000000001"
)

func paramsTeste() paramsBackend {
	return paramsBackend{Pedido: servidor.Pedido{Sessao: sessaoBackendTst, Loja: "Loja X"}, Sessao: sessaoBackendTst, Ticket: "rr1.inicial.assinatura", Controle: true}
}

// porteiroFalso responde ao Ola (uma vez) com o que o teste mandar e devolve a carga do Ola; fechou avisa quando o programa fecha o pipe do porteiro.
func porteiroFalso(t *testing.T, resposta backend.Msg) (abrir func() (io.ReadWriteCloser, error), ola <-chan backend.Msg, fechou <-chan struct{}) {
	t.Helper()
	cOla, cFechou := make(chan backend.Msg, 1), make(chan struct{})
	abrir = func() (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() {
			l := backend.NovoLeitor(b)
			m, err := l.Ler()
			if err != nil {
				return
			}
			cOla <- m
			_ = backend.Escrever(b, resposta)
			for { // segura o pipe aberto ate o programa fechar
				if _, err := l.Ler(); err != nil {
					close(cFechou)
					return
				}
			}
		}()
		return a, nil
	}
	return abrir, cOla, cFechou
}

func TestSessaoComBackendCaminhoFelizEntregaOTicketPeloPipeEUsaAUiDoPrograma(t *testing.T) {
	porteiro, ola, fechouPorteiro := porteiroFalso(t, backend.Msg{T: backend.TPronto, PidBackend: 4242, Pipe: pipeBackendTeste})
	ui := &uiProgramaFalsa{}
	iniciou := make(chan backend.Msg, 1)
	var pidVisto atomic.Uint32
	ab := abridorBackend{Porteiro: porteiro, Backend: func(nome string, pid uint32) (io.ReadWriteCloser, error) {
		if nome != pipeBackendTeste {
			t.Errorf("nome do pipe: %q", nome)
		}
		pidVisto.Store(pid)
		a, b := net.Pipe()
		go func() { // o "backend"
			cli := backend.NovoCliente(b)
			ini, err := cli.LerIniciar(2 * time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			iniciou <- ini
			cli.Atualizar(true, false)
			if !cli.ConfirmarCodigo("123456") {
				t.Error("o dono disse sim")
			}
			cli.Fim()
			cli.Fechar()
		}()
		return a, nil
	}}
	if !iniciarSessaoComBackend(context.Background(), ab, paramsTeste(), ui) {
		t.Fatal("o backend rodou: deveria devolver true")
	}
	m := <-ola
	var o ajudante.Ola
	if m.T != backend.TOla || json.Unmarshal(m.Carga, &o) != nil || o.Pedido.Sessao != sessaoBackendTst || !o.Avisos {
		t.Fatalf("o porteiro deveria receber o pedido assinado: %+v / %+v", m, o)
	}
	ini := <-iniciou
	if ini.Ticket != "rr1.inicial.assinatura" || ini.Sessao != sessaoBackendTst || !ini.Controle || pidVisto.Load() != 4242 {
		t.Fatalf("iniciar: %+v pid=%d", ini, pidVisto.Load())
	}
	if !ui.tem("aviso:ativo") || !ui.tem("confirmou-codigo") || !ui.tem("aviso:fora") {
		t.Fatalf("eventos da Ui: %v", ui.eventos)
	}
	select {
	case <-fechouPorteiro: // fechar o pipe do porteiro e o que derruba o backend
	case <-time.After(2 * time.Second):
		t.Fatal("o programa deveria fechar o pipe do porteiro ao fim")
	}
}

func TestSessaoComBackendFalhaAntesDoProntoCaiParaLocal(t *testing.T) {
	ui := &uiProgramaFalsa{}
	backendNaoDeveAbrir := func(string, uint32) (io.ReadWriteCloser, error) {
		t.Error("o pipe do backend nao deveria ser aberto")
		return nil, errors.New("x")
	}
	casos := []struct {
		nome string
		ab   func() abridorBackend
	}{
		{"porteiro ausente (copia portatil)", func() abridorBackend {
			return abridorBackend{Porteiro: func() (io.ReadWriteCloser, error) { return nil, errors.New("porteiro indisponivel") }, Backend: backendNaoDeveAbrir}
		}},
		{"porteiro recusa (integridade)", func() abridorBackend {
			p, _, _ := porteiroFalso(t, backend.Msg{T: backend.TRecusado, Erro: "instalacao_nao_confiavel"})
			return abridorBackend{Porteiro: p, Backend: backendNaoDeveAbrir}
		}},
		{"porteiro nao responde no prazo", func() abridorBackend {
			return abridorBackend{Prazo: 50 * time.Millisecond, Backend: backendNaoDeveAbrir, Porteiro: func() (io.ReadWriteCloser, error) {
				a, b := net.Pipe()
				go func() { _, _ = io.Copy(io.Discard, b) }()
				return a, nil
			}}
		}},
		{"pipe do backend nao confere", func() abridorBackend {
			p, _, _ := porteiroFalso(t, backend.Msg{T: backend.TPronto, PidBackend: 1, Pipe: pipeBackendTeste})
			return abridorBackend{Porteiro: p, Backend: func(string, uint32) (io.ReadWriteCloser, error) {
				return nil, errors.New("o dono do pipe nao e SYSTEM")
			}}
		}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if iniciarSessaoComBackend(context.Background(), c.ab(), paramsTeste(), ui) {
				t.Fatal("falha antes do pronto: deveria devolver false (sessao local)")
			}
		})
	}
	if len(ui.eventos) != 0 {
		t.Fatalf("a Ui nao pode ser tocada no plano B: %v", ui.eventos)
	}
}

func TestSessaoComBackendQueCaiDepoisTiraAFaixaEEncerra(t *testing.T) {
	porteiro, _, fechouPorteiro := porteiroFalso(t, backend.Msg{T: backend.TPronto, PidBackend: 4242, Pipe: pipeBackendTeste})
	ui := &uiProgramaFalsa{}
	ab := abridorBackend{Porteiro: porteiro, Backend: func(string, uint32) (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() {
			cli := backend.NovoCliente(b)
			if _, err := cli.LerIniciar(2 * time.Second); err != nil {
				return
			}
			cli.Atualizar(true, true)
			cli.FaixaSem("Loja X", func() {})
			time.Sleep(50 * time.Millisecond)
			cli.Fechar() // o backend morreu sem avisar
		}()
		return a, nil
	}}
	p := paramsTeste()
	p.SemSup, p.Loja = true, "Loja X"
	feito := make(chan bool, 1)
	go func() { feito <- iniciarSessaoComBackend(context.Background(), ab, p, ui) }()
	select {
	case usou := <-feito:
		if !usou {
			t.Fatal("o backend rodou: nao ha segunda tentativa local")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a sessao nao terminou quando o backend caiu")
	}
	if !ui.tem("faixa:Loja X") || !ui.tem("faixa-fechada") || !ui.tem("aviso:fora") {
		t.Fatalf("a faixa e o aviso tem de sair: %v", ui.eventos)
	}
	select {
	case <-fechouPorteiro:
	case <-time.After(2 * time.Second):
		t.Fatal("o pipe do porteiro tem de fechar")
	}
}

func TestSessaoComBackendFechaQuandoAJanelaDoProgramaFecha(t *testing.T) {
	porteiro, _, _ := porteiroFalso(t, backend.Msg{T: backend.TPronto, PidBackend: 4242, Pipe: pipeBackendTeste})
	ctx, cancelar := context.WithCancel(context.Background())
	pipeFechou := make(chan struct{})
	ab := abridorBackend{Porteiro: porteiro, Backend: func(string, uint32) (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() {
			cli := backend.NovoCliente(b)
			_, _ = cli.LerIniciar(2 * time.Second)
			<-cli.Fechado()
			close(pipeFechou)
		}()
		return a, nil
	}}
	feito := make(chan bool, 1)
	go func() { feito <- iniciarSessaoComBackend(ctx, ab, paramsTeste(), &uiProgramaFalsa{}) }()
	time.Sleep(100 * time.Millisecond)
	cancelar() // o dono fechou a janela do programa
	select {
	case <-pipeFechou: // o backend ve o fim do pipe e fecha a sessao WebRTC
	case <-time.After(3 * time.Second):
		t.Fatal("o backend nao viu o fim do pipe")
	}
	if !<-feito {
		t.Fatal("true")
	}
}

// Pelo backend SYSTEM: o pedido novo chega ao Atendedor do programa, a decisao e da espera que vive no backend.
func TestPedidoNovoEncerraAEsperaPeloBackend(t *testing.T) {
	porteiro, _, _ := porteiroFalso(t, backend.Msg{T: backend.TPronto, PidBackend: 4242, Pipe: pipeBackendTeste})
	esp := novaEspera(time.Hour)
	esp.Presente()
	ab := abridorBackend{Porteiro: porteiro, Backend: func(string, uint32) (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() {
			cli := backend.NovoCliente(b)
			cli.AoEncerrarEspera(esp.Interromper)
			if _, err := cli.LerIniciar(2 * time.Second); err != nil {
				return
			}
			<-esp.fim
			cli.Fim()
			cli.Fechar()
		}()
		return a, nil
	}}
	interromper := make(chan func() bool, 1)
	p := paramsTeste()
	p.DefinirEspera = func(f func() bool) { interromper <- f }
	feito := make(chan struct{})
	go func() { defer close(feito); iniciarSessaoComBackend(context.Background(), ab, p, &uiProgramaFalsa{}) }()
	f := <-interromper
	if f() || fechou(feito, 100*time.Millisecond) {
		t.Fatal("tecnico conectado: a sessao do backend nao pode cair")
	}
	esp.Ausente()
	if !f() || !fechou(feito, 2*time.Second) {
		t.Fatal("so esperando: a sessao do backend tem de acabar")
	}
}
