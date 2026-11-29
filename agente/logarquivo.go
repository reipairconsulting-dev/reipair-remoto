package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// Registro (log) em arquivo. O programa de producao abre SEM janela de console (-H=windowsgui), entao o log.Printf nao tem para onde ir: vai para
// remoto.log na pasta de dados do usuario (a mesma de registro.json), com tamanho LIMITADO: ao passar de logMaximo o arquivo vira remoto.log.antigo
// (substituindo o anterior) e um novo comeca. No maximo ~2 MiB em disco. O log nunca leva segredo, ticket nem nonce (regra do programa inteiro).

const logMaximo = 1 << 20 // 1 MiB por arquivo

type logRotativo struct {
	mu      sync.Mutex
	caminho string
	f       *os.File
	tam     int64
	max     int64
}

func abrirLogRotativo(caminho string, max int64) (*logRotativo, error) {
	l := &logRotativo{caminho: caminho, max: max}
	if err := l.abrir(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *logRotativo) abrir() error {
	if err := os.MkdirAll(filepath.Dir(l.caminho), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.caminho, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.tam = f, st.Size()
	return nil
}

func (l *logRotativo) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return len(p), nil // log nunca derruba o programa
	}
	if l.tam+int64(len(p)) > l.max {
		l.f.Close()
		l.f = nil
		_ = os.Remove(l.caminho + ".antigo")
		_ = os.Rename(l.caminho, l.caminho+".antigo")
		if l.abrir() != nil {
			return len(p), nil
		}
	}
	n, err := l.f.Write(p)
	l.tam += int64(n)
	if err != nil {
		return len(p), nil
	}
	return n, nil
}

// Close fecha o arquivo (usado nos testes; o programa fecha ao sair).
func (l *logRotativo) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// configurarLog manda o log padrao para o arquivo; se nao der, descarta (melhor sem log que o programa parado).
func configurarLog(pasta string) {
	l, err := abrirLogRotativo(filepath.Join(pasta, "remoto.log"), logMaximo)
	if err != nil {
		log.SetOutput(io.Discard)
		return
	}
	log.SetOutput(l)
}
