package main

// estadoCursor e o que basta comparar para saber se o ponteiro mudou
// (posicao, forma ou visibilidade) e o quadro precisa ser reenviado.
type estadoCursor struct {
	X, Y    int
	Handle  uintptr
	Visivel bool
}
