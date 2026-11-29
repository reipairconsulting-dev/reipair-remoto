//go:build !windows

package main

import "time"

// confirmarPedidoLocal so existe no Windows; fora dele recusa (nada e liberado).
func confirmarPedidoLocal(string, time.Duration) respostaPedido { return respRecusou }
