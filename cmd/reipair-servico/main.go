// reipair-servico e o executavel do acesso permanente (E5): o servico Windows
// "ReiPairRemoto" e os comandos que o instalador e o dono usam.
//
//	reipair-servico executar                  roda como servico (o SCM chama com este argumento) ou em console, para depurar
//	reipair-servico configurar [opcoes]       passo interativo do instalador (senha, 2FA, tela preta, vinculo)
//	reipair-servico instalar-servico          registra o servico no Windows (admin; so o instalador chama)
//	reipair-servico desinstalar-servico       para e remove o servico
//	reipair-servico iniciar | parar           controla o servico
//	reipair-servico status                    mostra o estado local (sem segredos)
//	reipair-servico remover-acesso            revoga neste computador: apaga chave e senha e para o servico
//
// NADA aqui roda sozinho: instalar e iniciar o servico sao passos do instalador
// e do roteiro de teste manual (LEIAME-acesso-permanente.txt).
package main

import (
	"fmt"
	"os"
)

func main() {
	if err := executarComando(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}
