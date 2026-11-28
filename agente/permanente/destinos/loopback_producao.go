//go:build !reipair_teste

package destinos

// LoopbackPermitido e SEMPRE falso no build de producao.
func LoopbackPermitido() bool { return false }

// Efetivos devolve os destinos de producao (nenhuma variavel de ambiente muda isso).
func Efetivos() Destinos { return Producao() }
