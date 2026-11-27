package main

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// backoff devolve esperas crescentes (dobra a cada falha ate o teto) e volta ao
// minimo com zerar. Usado na sinalizacao e na recriacao da captura.
type backoff struct {
	min, max, atual time.Duration
}

func novoBackoff(min, max time.Duration) *backoff { return &backoff{min: min, max: max, atual: min} }

func (b *backoff) proxima() time.Duration {
	d := b.atual
	b.atual = min(b.atual*2, b.max)
	return d
}

func (b *backoff) zerar() { b.atual = b.min }

// logLimitado imprime no maximo uma linha por intervalo e conta as suprimidas,
// para que um tecnico (ou atacante) mandando lixo em laco nao encha o console.
type logLimitado struct {
	mu         sync.Mutex
	intervalo  time.Duration
	agora      func() time.Time
	ultimo     time.Time
	suprimidas int
	saida      func(string)
}

func novoLogLimitado(intervalo time.Duration) *logLimitado {
	return &logLimitado{intervalo: intervalo, agora: time.Now, saida: func(s string) { log.Print(s) }}
}

func (l *logLimitado) Printf(formato string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	agora := l.agora()
	if !l.ultimo.IsZero() && agora.Sub(l.ultimo) < l.intervalo {
		l.suprimidas++
		return
	}
	msg := fmt.Sprintf(formato, args...)
	if l.suprimidas > 0 {
		msg += fmt.Sprintf(" (+%d iguais suprimidas)", l.suprimidas)
		l.suprimidas = 0
	}
	l.ultimo = agora
	l.saida(msg)
}
