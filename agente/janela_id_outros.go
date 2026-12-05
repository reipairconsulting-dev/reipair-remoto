//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/signal"
)

type janelaConsole struct{ fim chan struct{} }

func abrirJanelaPrincipal(bool) telaPrincipal {
	j := &janelaConsole{fim: make(chan struct{})}
	go func() {
		s := make(chan os.Signal, 1)
		signal.Notify(s, os.Interrupt)
		<-s
		close(j.fim)
	}()
	return j
}

func (j *janelaConsole) Mostrar(id, estado string) {
	fmt.Printf("ID deste computador: %s\n%s\n", id, estado)
}
func (j *janelaConsole) Aceitos(linhas []string) {
	for _, l := range linhas {
		fmt.Println("Ja acessou este computador:", l)
	}
}
func (j *janelaConsole) Estado(estado string) { fmt.Println(estado) }
func (j *janelaConsole) SemSupervisao(comandosSemSup, estadoSemSup) {}
func (j *janelaConsole) AtualizarSemSup(estadoSemSup)               {}
func (j *janelaConsole) LiberarFirewall(func())                       {}
func (j *janelaConsole) Fim() <-chan struct{} { return j.fim }
func (j *janelaConsole) Fechar()              {}

// enviarPedidoSair: sem janela fora do Windows; nada a pedir.
func enviarPedidoSair() int { return 1 }
