//go:build windows

package main

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Fumaca dos controles Win32 do acesso sem supervisao (caixa "Criar senha" e faixa com Encerrar), sem abrir o programa nem falar com o servidor.
// Precisam de uma area de trabalho interativa; sem ela os testes pulam.

const bmClick = 0x00F5

var (
	pFindWindowEx  = u32.NewProc("FindWindowExW")
	pGetClientRect = u32.NewProc("GetClientRect")
)

func atomicLer(p *uintptr) uintptr { return atomic.LoadUintptr(p) }

func acharJanela(t *testing.T, titulo string) uintptr {
	t.Helper()
	tt, _ := windows.UTF16PtrFromString(titulo)
	for i := 0; i < 200; i++ {
		if h, _, _ := pFindWindow.Call(0, uintptr(unsafe.Pointer(tt))); h != 0 {
			return h
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Skip("sem area de trabalho interativa: janela nao apareceu")
	return 0
}

func TestCaixaCriarSenhaEnviaOsDoisCamposEOInicioMarcado(t *testing.T) {
	var recebida atomic.Value
	resp := make(chan error, 2)
	resp <- errors.New("as duas senhas não são iguais") // primeira tentativa falha: a caixa continua aberta
	resp <- nil
	res := make(chan bool, 1)
	go func() {
		res <- dialogoCriarSenha(0, func(s, c string, inicio bool) error {
			recebida.Store([3]any{s, c, inicio})
			return <-resp
		})
	}()
	h := acharJanela(t, "ReiPair Remoto: acesso sem supervisão")
	var d *dialogoSenha
	for i := 0; i < 100 && d == nil; i++ {
		dialogosMu.Lock()
		d = dialogoPorWnd[h]
		dialogosMu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	if d == nil {
		t.Fatal("caixa nao registrada")
	}
	for i := 0; i < 200 && atomicLer(&d.hCancel) == 0; i++ {
		time.Sleep(10 * time.Millisecond) // a caixa ainda esta criando os controles
	}
	pSetWindowTextTo(d.hS1, "Chave-do-Cliente-2026!")
	pSetWindowTextTo(d.hS2, "Chave-do-Cliente-2026!")
	pSendMessage.Call(d.hOK, bmClick, 0, 0)
	for i := 0; i < 200 && recebida.Load() == nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	r, ok := recebida.Load().([3]any)
	if !ok || r[0] != "Chave-do-Cliente-2026!" || r[1] != "Chave-do-Cliente-2026!" || r[2] != true {
		t.Fatalf("a caixa devia enviar as duas digitacoes e o inicio marcado: %v", r)
	}
	// com erro, a caixa NAO fecha
	time.Sleep(200 * time.Millisecond)
	select {
	case <-res:
		t.Fatal("com erro a caixa deveria continuar aberta")
	default:
	}
	if v, _, _ := pIsWindow.Call(h); v == 0 {
		t.Fatal("a janela deveria continuar aberta depois do erro")
	}
	if txt := textoDoControle(d.hMsg); txt == "" {
		t.Fatal("o erro deve aparecer na caixa")
	}
	pSendMessage.Call(d.hOK, bmClick, 0, 0) // segunda tentativa: sucesso
	select {
	case ok := <-res:
		if !ok {
			t.Fatal("senha criada: a caixa devolve true")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a caixa nao fechou depois do sucesso")
	}
}

func TestCaixaCriarSenhaCancelarDevolveFalso(t *testing.T) {
	res := make(chan bool, 1)
	go func() {
		res <- dialogoCriarSenha(0, func(string, string, bool) error { t.Error("cancelar nao cria"); return nil })
	}()
	h := acharJanela(t, "ReiPair Remoto: acesso sem supervisão")
	pPostMsg.Call(h, wmCommand, idCancel, 0)
	select {
	case ok := <-res:
		if ok {
			t.Fatal("cancelar devolve false")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a caixa nao fechou")
	}
}

func TestFaixaSemSupervisaoTemEncerrarEFechaSozinha(t *testing.T) {
	var encerrou atomic.Bool
	fechar := faixaSemSupervisao("Loja Teste", func() { encerrou.Store(true) })
	h := acharJanela(t, "ReiPair Remoto: acesso sem supervisão")
	cls, _ := windows.UTF16PtrFromString("BUTTON")
	txt, _ := windows.UTF16PtrFromString("Encerrar")
	b, _, _ := pFindWindowEx.Call(h, 0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(txt)))
	if b == 0 {
		t.Fatal("a faixa precisa do botao Encerrar")
	}
	pSendMessage.Call(b, bmClick, 0, 0)
	for i := 0; i < 100 && !encerrou.Load(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !encerrou.Load() {
		t.Fatal("Encerrar deve chamar a funcao da sessao")
	}
	fechar()
	fechar() // idempotente
	if v, _, _ := pIsWindow.Call(h); v != 0 {
		t.Fatal("a faixa deve sumir ao fechar")
	}
}

type cmdFalso struct {
	inicio chan bool
}

func (c cmdFalso) Criar(string, string, bool) error { return nil }
func (c cmdFalso) Remover() error                   { return nil }
func (c cmdFalso) TirarLoja(string) error           { return nil }
func (c cmdFalso) DefinirInicio(l bool) error       { c.inicio <- l; return nil }

// A janela principal abre (minimizada, como no inicio com o Windows) e mostra a lista de lojas e a caixa de inicio ligadas aos comandos.
func TestJanelaPrincipalMostraLojasEAlternaOInicio(t *testing.T) {
	j := novaJanelaID(true)
	if j.hwnd == 0 {
		t.Skip("sem area de trabalho interativa")
	}
	defer func() { j.Fechar(); <-j.fim; janelaAtual = nil }()
	var rc [4]int32                           // RECT do cliente: todos os controles precisam caber (a mensagem termina em y=628)
	pShowWindow.Call(j.hwnd, 9)               // SW_RESTORE: sai do estado minimizado para medir
	for i := 0; i < 100 && rc[3] < 630; i++ { // a janela e criada em outra thread: espera o tamanho valer
		if i%10 == 5 { // ainda minimizada: pede de novo (o estado inicial pode ser aplicado depois do primeiro pedido)
			pShowWindow.Call(j.hwnd, 9)
			pSendMessage.Call(j.hwnd, 0x0112, 0xF120, 0) // WM_SYSCOMMAND, SC_RESTORE
		}
		pGetClientRect.Call(j.hwnd, uintptr(unsafe.Pointer(&rc)))
		time.Sleep(20 * time.Millisecond)
	}
	if rc[3] < 630 {
		t.Fatalf("a area do cliente (%d) nao comporta os controles do acesso sem supervisao", rc[3])
	}
	cmd := cmdFalso{inicio: make(chan bool, 4)}
	j.SemSupervisao(cmd, estadoSemSup{TemSenha: true, Lojas: []string{"Loja A", "Loja B"}, Inicio: true})
	const lbGetCount = 0x018B
	if n, _, _ := pSendMessage.Call(j.hSSLista, lbGetCount, 0, 0); n != 2 {
		t.Fatalf("a lista mostra as 2 lojas autorizadas: %d", n)
	}
	if r, _, _ := pSendMessage.Call(j.hSSInicio, bmGetCheck, 0, 0); r != 1 {
		t.Fatal("a caixa de inicio reflete o estado")
	}
	pSendMessage.Call(j.hSSInicio, bmClick, 0, 0) // desmarca
	select {
	case l := <-cmd.inicio:
		if l {
			t.Fatal("desmarcou: deve pedir para desligar")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("o clique na caixa nao chegou ao comando")
	}
	j.AtualizarSemSup(estadoSemSup{})
	if n, _, _ := pSendMessage.Call(j.hSSLista, lbGetCount, 0, 0); n != 0 {
		t.Fatal("sem senha a lista fica vazia")
	}
}
