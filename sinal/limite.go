package main

import (
	"sync"
	"time"
)

// limitador conta tentativas por chave (IP) numa janela fixa. Simples de
// proposito: segura adivinhacao de codigo de sala e reconexao em laco.
type limitador struct {
	mu      sync.Mutex
	max     int
	janela  time.Duration
	agora   func() time.Time
	porChav map[string]*contagem
}

type contagem struct {
	inicio time.Time
	usados int
}

func novoLimitador(max int, janela time.Duration, agora func() time.Time) *limitador {
	return &limitador{max: max, janela: janela, agora: agora, porChav: map[string]*contagem{}}
}

// consumir soma custo a chave e diz se ainda esta dentro do limite.
func (l *limitador) consumir(chave string, custo int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	agora := l.agora()
	if len(l.porChav) > 4096 { // faxina oportunista: tira janelas vencidas
		for k, c := range l.porChav {
			if agora.Sub(c.inicio) >= l.janela {
				delete(l.porChav, k)
			}
		}
	}
	c := l.porChav[chave]
	if c == nil || agora.Sub(c.inicio) >= l.janela {
		c = &contagem{inicio: agora}
		l.porChav[chave] = c
	}
	c.usados += custo
	return c.usados <= l.max
}
