//go:build !windows

package lancador

import "errors"

// Windows so existe no Windows; aqui todos os metodos falham (o acesso
// permanente e so Windows ate o E11/E12).
type Windows struct{}

var _ Lancador = Windows{}

var errSoWindows = errors.New("o lancamento em sessao de usuario so existe no Windows")

// SessaoAtiva nunca encontra sessao fora do Windows.
func (Windows) SessaoAtiva() (uint32, bool) { return 0, false }

// SidDoAlvo fora do Windows.
func (Windows) SidDoAlvo(Modo) (string, error) { return "", errSoWindows }

// Iniciar sempre falha fora do Windows.
func (Windows) Iniciar(Pedido) (Processo, error) { return nil, errSoWindows }
