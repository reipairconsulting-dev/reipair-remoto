//go:build !windows

package entrada

import "github.com/reipair/reipair-remoto/e0/protocolo"

// Fora do Windows o E0 nao injeta entrada (so Windows no E0).
type SendInput struct{}

func NovoSendInput() *SendInput                   { return &SendInput{} }
func (SendInput) MoverAbsoluto(ax, ay int32)      {}
func (SendInput) BotaoMouse(b int, baixo bool)    {}
func (SendInput) Rolar(h bool, d int32)           {}
func (SendInput) Tecla(t protocolo.Tecla, b bool) {}
func ConfigurarDPI()                              {}
func AreaVirtual() protocolo.Retangulo            { return protocolo.Retangulo{} }
