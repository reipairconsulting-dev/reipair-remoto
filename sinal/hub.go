// Package main (sinal): servidor de sinalizacao minimo do E0. So repassa
// oferta, resposta e candidatos ICE entre "agente" e "tecnico" numa sala com
// codigo. Nunca ve video nem entrada (isso viaja P2P, cifrado por DTLS).
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/protocolo"
)

const (
	papelAgente  = "agente"
	papelTecnico = "tecnico"
)

type participante struct {
	conn *websocket.Conn
	mu   sync.Mutex // gorilla permite um unico escritor por vez
}

func (p *participante) enviar(v any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = p.conn.WriteJSON(v)
}

type sala struct {
	agente  *participante
	tecnico *participante
}

// Hub guarda as salas em memoria (E0: sem persistencia).
type Hub struct {
	mu    sync.Mutex
	salas map[string]*sala
	// SalaMinima: tamanho minimo do codigo de sala (teste fora da rede local:
	// use 16 ou mais, com codigo aleatorio). 0 = so o minimo do protocolo.
	SalaMinima int
}

func NovoHub() *Hub { return &Hub{salas: map[string]*sala{}} }

func (h *Hub) entrar(codigo, papel string, p *participante) (outro *participante, anterior *participante) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.salas[codigo]
	if s == nil {
		s = &sala{}
		h.salas[codigo] = s
	}
	if papel == papelAgente {
		anterior, s.agente = s.agente, p
		outro = s.tecnico
	} else {
		anterior, s.tecnico = s.tecnico, p
		outro = s.agente
	}
	return outro, anterior
}

func (h *Hub) sair(codigo, papel string, p *participante) (outro *participante) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.salas[codigo]
	if s == nil {
		return nil
	}
	if papel == papelAgente {
		if s.agente == p {
			s.agente = nil
		}
		outro = s.tecnico
	} else {
		if s.tecnico == p {
			s.tecnico = nil
		}
		outro = s.agente
	}
	if s.agente == nil && s.tecnico == nil {
		delete(h.salas, codigo)
	}
	return outro
}

func (h *Hub) par(codigo, papel string) *participante {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.salas[codigo]
	if s == nil {
		return nil
	}
	if papel == papelAgente {
		return s.tecnico
	}
	return s.agente
}

func (h *Hub) QuantidadeSalas() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.salas)
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096}

// ServeWS atende GET /ws?sala=CODIGO&papel=agente|tecnico.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	codigo := r.URL.Query().Get("sala")
	papel := r.URL.Query().Get("papel")
	if !protocolo.CodigoSalaValido(codigo) || len(codigo) < h.SalaMinima || (papel != papelAgente && papel != papelTecnico) {
		http.Error(w, "sala ou papel invalido", http.StatusBadRequest)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(protocolo.SinalTamanhoMax)
	p := &participante{conn: conn}

	outro, anterior := h.entrar(codigo, papel, p)
	if anterior != nil { // reconexao: o antigo perde o lugar
		_ = anterior.conn.Close()
	}
	presente := outro != nil
	p.enviar(protocolo.Sinal{Tipo: protocolo.SinalPar, Presente: &presente})
	if outro != nil {
		sim := true
		outro.enviar(protocolo.Sinal{Tipo: protocolo.SinalPar, Presente: &sim})
	}
	log.Printf("sala=%s papel=%s entrou (par presente=%v)", codigo, papel, presente)

	defer func() {
		_ = conn.Close()
		if o := h.sair(codigo, papel, p); o != nil {
			nao := false
			o.enviar(protocolo.Sinal{Tipo: protocolo.SinalPar, Presente: &nao})
		}
		log.Printf("sala=%s papel=%s saiu", codigo, papel)
	}()

	for {
		tipoMsg, dados, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if tipoMsg != websocket.TextMessage {
			continue
		}
		var s protocolo.Sinal
		if json.Unmarshal(dados, &s) != nil || !protocolo.TipoRepassavel(s.Tipo) {
			continue // descarta o que nao for oferta, resposta ou candidato
		}
		if dest := h.par(codigo, papel); dest != nil {
			dest.mu.Lock()
			_ = dest.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = dest.conn.WriteMessage(websocket.TextMessage, dados)
			dest.mu.Unlock()
		}
	}
}
