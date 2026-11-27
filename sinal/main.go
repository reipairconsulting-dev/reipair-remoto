package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/reipair/reipair-remoto/pagina"
	"github.com/reipair/reipair-remoto/protocolo"
)

func main() {
	endereco := flag.String("endereco", "127.0.0.1:8787", "endereco de escuta (use 0.0.0.0:8787 para testar na rede local)")
	salaMin := flag.Int("sala-minima", protocolo.SalaMinimaPadrao, "tamanho minimo do codigo de sala (o agente gera 24 caracteres; nao baixe de 16 fora de bancada isolada)")
	flag.Parse()

	hub := NovoHub()
	hub.SalaMinima = *salaMin
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	mux.Handle("/", cabecalhosSeguros(http.FileServer(http.FS(pagina.Arquivos))))

	log.Printf("sinalizacao E0 em http://%s (WebSocket em /ws, pagina em /)", *endereco)
	log.Fatal(http.ListenAndServe(*endereco, mux))
}
