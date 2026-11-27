package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/reipair/reipair-remoto/pagina"
)

func main() {
	endereco := flag.String("endereco", "127.0.0.1:8787", "endereco de escuta (use 0.0.0.0:8787 para testar na rede local)")
	salaMin := flag.Int("sala-minima", 0, "tamanho minimo do codigo de sala (use 16 ou mais ao expor a sinalizacao na internet)")
	flag.Parse()

	hub := NovoHub()
	hub.SalaMinima = *salaMin
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	mux.Handle("/", http.FileServer(http.FS(pagina.Arquivos)))

	log.Printf("sinalizacao E0 em http://%s (WebSocket em /ws, pagina em /)", *endereco)
	log.Fatal(http.ListenAndServe(*endereco, mux))
}
