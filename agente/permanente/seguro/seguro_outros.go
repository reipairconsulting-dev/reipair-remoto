//go:build !windows

// Package seguro: fora do Windows nao ha acesso permanente; estes stubs so
// deixam o modulo compilar em Linux e macOS (gate de licencas e CI).
package seguro

import (
	"errors"
	"os"
	"path/filepath"
)

var errSoWindows = errors.New("o acesso permanente so existe no Windows")

// ErrNaoElevado existe so para compilar fora do Windows.
var ErrNaoElevado = errors.New("execute como administrador (token elevado)")

// Elevado: sem significado fora do Windows.
func Elevado() bool { return false }

// PastaDeDados fora do Windows.
func PastaDeDados() (string, error) { return filepath.Join("/var/lib", "reipair-remoto"), nil }

// GarantirPasta fora do Windows.
func GarantirPasta(string) error { return errSoWindows }

// VerificarPasta fora do Windows.
func VerificarPasta(string) error { return errSoWindows }

// VerificarExecutavel fora do Windows.
func VerificarExecutavel(string, string) error { return errSoWindows }

// Arquivos fora do Windows (so para compilar).
type Arquivos struct{ Estrito bool }

// Ler le o arquivo.
func (Arquivos) Ler(c string) ([]byte, error) { return os.ReadFile(c) }

// Gravar escreve.
func (Arquivos) Gravar(c string, d []byte) error { return os.WriteFile(c, d, 0o600) }

// Remover apaga.
func (Arquivos) Remover(c string) error {
	if err := os.Remove(c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
