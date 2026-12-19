//go:build !windows

package canal

import (
	"context"
	"errors"
	"io"
	"time"
)

var errSoWindows = errors.New("o canal local so existe no Windows")

// Pipe so existe no Windows.
type Pipe struct{}

// NovoPipe fora do Windows.
func NovoPipe(string, string) (*Pipe, error) { return nil, errSoWindows }

// Nome fora do Windows.
func (*Pipe) Nome() string { return "" }

// Aceitar fora do Windows.
func (*Pipe) Aceitar(context.Context, uint32, time.Duration) (io.ReadWriteCloser, error) {
	return nil, errSoWindows
}

// Fechar fora do Windows.
func (*Pipe) Fechar() {}

// Conectar fora do Windows.
func Conectar(string) (io.ReadWriteCloser, error) { return nil, errSoWindows }

// NovoPipeReutilizavel fora do Windows.
func NovoPipeReutilizavel(string, string) (*Pipe, error) { return nil, errSoWindows }

// AceitarSe fora do Windows.
func (*Pipe) AceitarSe(context.Context, time.Duration, func(uint32) error) (io.ReadWriteCloser, error) {
	return nil, errSoWindows
}
