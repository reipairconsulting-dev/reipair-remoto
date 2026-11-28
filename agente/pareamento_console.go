package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

// lerLinha le uma linha (a colagem dos dados de conexao). Linha muito longa e cortada: o conteudo certo tem 101 caracteres.
func lerLinha(r *bufio.Reader) (string, error) {
	l, err := r.ReadString('\n')
	if err != nil && (err != io.EOF || l == "") {
		return "", err
	}
	if len(l) > 512 {
		l = l[:512]
	}
	return strings.TrimSpace(l), nil
}

// interacaoConsole: a colagem e as mensagens no console (o duplo clique abre uma janela de console);
// a pergunta de consentimento e uma caixa do Windows (pareamento_windows.go).
func interacaoConsole() interacao {
	leitor := bufio.NewReader(os.Stdin)
	return interacao{
		LerDados: func() (string, error) {
			fmt.Println()
			fmt.Println("==============================================================")
			fmt.Println("  ReiPair Remoto - suporte assistido")
			fmt.Println("  1. Na página do técnico, digite o código de acesso.")
			fmt.Println("  2. Copie os DADOS DE CONEXÃO que a página mostrar.")
			fmt.Println("  3. Cole aqui (botão direito do mouse) e aperte Enter.")
			fmt.Println("==============================================================")
			fmt.Print("Dados de conexão: ")
			return lerLinha(leitor)
		},
		Consentir: confirmarPareamentoLocal,
		Avisar:    func(m string) { fmt.Println(m) },
	}
}

// esperarEnter segura a janela aberta para o cliente ler a mensagem final antes de ela fechar.
func esperarEnter() {
	fmt.Print("\nAperte Enter para fechar.")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
