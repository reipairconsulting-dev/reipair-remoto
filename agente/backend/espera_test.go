package backend

import (
	"testing"
	"time"
)

func TestEncerrarEsperaQuemDecideEOBackend(t *testing.T) {
	c := novaConversa(t)
	if c.srv.EncerrarEspera() {
		t.Fatal("backend sem decisor: a sessao continua")
	}
	acaba := false
	c.cli.AoEncerrarEspera(func() bool { return acaba })
	if c.srv.EncerrarEspera() {
		t.Fatal("tecnico conectado: o backend responde que nao")
	}
	if !c.cli.ConfirmarCodigo("123456") {
		t.Fatal("a conversa tem de continuar de pe depois do nao")
	}
	acaba = true
	if !c.srv.EncerrarEspera() {
		t.Fatal("so esperando: o backend encerra")
	}
}

func TestEncerrarEsperaComOPipeFechandoOuSemResposta(t *testing.T) {
	c := novaConversa(t)
	c.cli.AoEncerrarEspera(func() bool { c.cli.Fim(); c.cli.Fechar(); return true }) // acabou antes de a resposta sair
	if !c.srv.EncerrarEspera() {
		t.Fatal("a conversa acabou: a sessao tambem")
	}
	antes := prazoEncerrarEspera
	prazoEncerrarEspera = 50 * time.Millisecond
	defer func() { prazoEncerrarEspera = antes }()
	c2 := novaConversa(t)
	solta := make(chan struct{})
	defer close(solta)
	c2.cli.AoEncerrarEspera(func() bool { <-solta; return true })
	if c2.srv.EncerrarEspera() {
		t.Fatal("sem resposta nao se supoe que acabou")
	}
}
