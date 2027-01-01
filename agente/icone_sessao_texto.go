package main

// textoIconeSessao e a dica do icone ao lado do relogio (ate 127 letras no Windows; o nome da loja e cortado para caber).
func textoIconeSessao(loja string, controle bool) string {
	o := "vendo a sua tela"
	if controle {
		o = "vendo e controlando este computador"
	}
	if loja == "" {
		return "ReiPair Remoto: técnico " + o
	}
	if r := []rune(loja); len(r) > 50 {
		loja = string(r[:50]) + "..."
	}
	return "ReiPair Remoto: a loja " + loja + " está " + o
}
