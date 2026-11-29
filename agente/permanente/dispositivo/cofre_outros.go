//go:build !windows

package dispositivo

import "errors"

// CofreDPAPI so existe no Windows; nas outras plataformas devolve erro (o
// acesso permanente e so Windows ate o E11/E12).
type CofreDPAPI struct{}

var errSoWindows = errors.New("a DPAPI so existe no Windows")

// Proteger sempre falha fora do Windows.
func (CofreDPAPI) Proteger([]byte) ([]byte, error) { return nil, errSoWindows }

// Desproteger sempre falha fora do Windows.
func (CofreDPAPI) Desproteger([]byte) ([]byte, error) { return nil, errSoWindows }

// RestringirACL nao faz nada fora do Windows.
func RestringirACL(string) error { return nil }

// RestringirPasta nao faz nada fora do Windows.
func RestringirPasta(string) error { return nil }

// CofreDPAPIUsuario so existe no Windows.
type CofreDPAPIUsuario struct{}

// Proteger sempre falha fora do Windows.
func (CofreDPAPIUsuario) Proteger([]byte) ([]byte, error) { return nil, errSoWindows }

// Desproteger sempre falha fora do Windows.
func (CofreDPAPIUsuario) Desproteger([]byte) ([]byte, error) { return nil, errSoWindows }
