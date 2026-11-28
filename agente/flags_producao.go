//go:build !reipair_teste

package main

import "github.com/reipair/reipair-remoto/agente/permanente/destinos"

// Build de PRODUCAO (o unico que vai para o cliente): o endereco do sinal e fixo e vem de destinos; nao ha
// -sinal, -sala, -ticket nem -edge. O unico caminho e o pareamento (pareamento.go).
const construcaoDeTeste = false

// registrarFlagsLab nao registra nada em producao.
func registrarFlagsLab(c *config) {
	c.sinal = destinos.Producao().SinalURL
	c.parear = true
	c.edge = baseEdgeProducao
}
