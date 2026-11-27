package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/reipair/reipair-remoto/e0/pagina"
)

func main() {
	endereco := flag.String("endereco", "127.0.0.1:8787", "endereco de escuta (use 0.0.0.0:8787 para testar na rede local)")
	flag.Parse()

	hub := NovoHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	mux.Handle("/", http.FileServer(http.FS(pagina.Arquivos)))

	log.Printf("sinalizacao E0 em http://%s (WebSocket em /ws, pagina em /)", *endereco)
	log.Fatal(http.ListenAndServe(*endereco, mux))
}
