//go:build reipair_teste

package main

import (
	"flag"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
)

// Build de TESTE (tag reipair_teste; gerado fora de dist/, em bin-teste/, e nunca vai para o cliente nem para o
// instalador): mantem o modo de laboratorio (sala local, ticket por argumento) e permite apontar o sinal e a Edge.
const construcaoDeTeste = true

func registrarFlagsLab(c *config) {
	flag.StringVar(&c.sinal, "sinal", destinos.Producao().SinalURL, "URL WebSocket da sinalizacao (ws:// so na rede local; fora dela use wss://)")
	flag.StringVar(&c.sala, "sala", "", "codigo da sala de laboratorio (16 a 32: letras, numeros, hifen); vazio = o agente gera um aleatorio")
	flag.StringVar(&c.ticket, "ticket", "", "ticket rr1 colado (so teste; vale 120 s e e de uso unico)")
	flag.BoolVar(&c.computador, "computador", false, "modo AnyDesk (ID de 9 digitos, presenca, Aceitar/Recusar); use com -edge e -presenca")
	flag.StringVar(&c.presenca, "presenca", "", "URL WebSocket da presenca (so teste; vazio = a de producao)")
	flag.BoolVar(&c.parear, "parear", false, "usa o pareamento (cola os dados de conexao) em vez do laboratorio")
	flag.StringVar(&c.edge, "edge", baseEdgeProducao, "base das Edge Functions (so teste)")
}
