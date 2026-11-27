// Package main (sinal): servidor de sinalizacao minimo do E0. So repassa
// oferta, resposta e candidatos ICE entre "agente" e "tecnico" numa sala com
// codigo. Nunca ve video nem entrada (isso viaja P2P, cifrado por DTLS).
//
// O codigo da sala NAO vai na URL (URLs caem em log de proxy e de tunel): o
// cliente abre /ws?papel=agente|tecnico e manda {"v":1,"tipo":"entrar","sala":...}
// como primeira mensagem. Cada papel tem um unico ocupante: um segundo cliente
// com o mesmo papel e RECUSADO, nunca substitui o primeiro (S1).
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/protocolo"
)

const (
	papelAgente  = "agente"
	papelTecnico = "tecnico"

	tempoParaEntrar     = 10 * time.Second // prazo da primeira mensagem ("entrar")
	pongEsperaPadrao    = 45 * time.Second // sem pong nem mensagem por isso: conexao morta
	pingIntervaloPadrao = 15 * time.Second
	escritaPrazo        = 5 * time.Second

	maxMensagensJanela = 400 // por conexao
	janelaMensagens    = 10 * time.Second

	// Tentativas por IP: cada conexao custa 1, cada recusa custa mais 4.
	tentativasPorIP    = 30
	janelaTentativas   = time.Minute
	custoExtraDeRecusa = 4
)

type participante struct {
	conn *websocket.Conn
	mu   sync.Mutex // gorilla permite um unico escritor por vez
}

func (p *participante) enviarBruto(dados []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(escritaPrazo))
	_ = p.conn.WriteMessage(websocket.TextMessage, dados)
}

func (p *participante) enviar(v any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(escritaPrazo))
	_ = p.conn.WriteJSON(v)
}

// recusar responde com a mensagem generica e fecha. Nunca diz o motivo real.
func (p *participante) recusar() {
	e := protocolo.NovoSinal(protocolo.SinalErro)
	e.Motivo = protocolo.MotivoRecusa
	p.enviar(e)
	_ = p.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, protocolo.MotivoRecusa), time.Now().Add(escritaPrazo))
	_ = p.conn.Close()
}

type sala struct {
	agente  *participante
	tecnico *participante
}

// Hub guarda as salas em memoria (E0: sem persistencia).
type Hub struct {
	mu    sync.Mutex
	salas map[string]*sala
	// SalaMinima: tamanho minimo do codigo de sala. O padrao (16) vale para
	// qualquer exposicao; so baixe numa bancada isolada.
	SalaMinima int
	limite     *limitador

	// Prazos (os testes encurtam).
	prazoEntrar   time.Duration
	pongEspera    time.Duration
	pingIntervalo time.Duration
}

func NovoHub() *Hub {
	return &Hub{
		salas:      map[string]*sala{},
		SalaMinima: protocolo.SalaMinimaPadrao,
		limite:     novoLimitador(tentativasPorIP, janelaTentativas, time.Now),

		prazoEntrar:   tempoParaEntrar,
		pongEspera:    pongEsperaPadrao,
		pingIntervalo: pingIntervaloPadrao,
	}
}

// entrar ocupa o papel na sala. Devolve ok=false se o papel ja tem ocupante
// (nao substitui) e, se ok, o ocupante do outro papel.
func (h *Hub) entrar(codigo, papel string, p *participante) (outro *participante, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.salas[codigo]
	if s == nil {
		s = &sala{}
		h.salas[codigo] = s
	}
	if papel == papelAgente {
		if s.agente != nil {
			return nil, false
		}
		s.agente = p
		return s.tecnico, true
	}
	if s.tecnico != nil {
		return nil, false
	}
	s.tecnico = p
	return s.agente, true
}

// sair libera o papel SE p ainda for o ocupante atual. Devolve o outro lado so
// nesse caso: quem nao e (ou deixou de ser) o ocupante nao gera aviso (R1).
func (h *Hub) sair(codigo, papel string, p *participante) (outro *participante) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.salas[codigo]
	if s == nil {
		return nil
	}
	if papel == papelAgente {
		if s.agente != p {
			return nil
		}
		s.agente = nil
		outro = s.tecnico
	} else {
		if s.tecnico != p {
			return nil
		}
		s.tecnico = nil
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

// idSala e um identificador curto para log (hash do codigo): o codigo em si
// nunca vai para log (S9).
func idSala(codigo string) string {
	h := sha256.Sum256([]byte(codigo))
	return hex.EncodeToString(h[:3])
}

func ipDe(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// ServeWS atende GET /ws?papel=agente|tecnico. O codigo da sala chega na
// primeira mensagem.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	papel := r.URL.Query().Get("papel")
	if papel != papelAgente && papel != papelTecnico {
		http.Error(w, "pedido invalido", http.StatusBadRequest)
		return
	}
	ip := ipDe(r)
	if !h.limite.consumir(ip, 1) {
		http.Error(w, "muitas tentativas", http.StatusTooManyRequests)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(protocolo.SinalTamanhoMax)
	p := &participante{conn: conn}

	// Primeira mensagem: entrar na sala, em ate tempoParaEntrar.
	_ = conn.SetReadDeadline(time.Now().Add(h.prazoEntrar))
	tipoMsg, dados, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return
	}
	s, err := protocolo.DecodificarSinal(dados)
	if tipoMsg != websocket.TextMessage || err != nil || s.Tipo != protocolo.SinalEntrar || !protocolo.CodigoSalaForte(s.Sala, h.SalaMinima) {
		h.limite.consumir(ip, custoExtraDeRecusa)
		p.recusar()
		return
	}
	codigo := s.Sala
	outro, ok := h.entrar(codigo, papel, p)
	if !ok {
		h.limite.consumir(ip, custoExtraDeRecusa)
		p.recusar()
		return
	}
	fim := make(chan struct{})
	defer func() {
		close(fim)
		_ = conn.Close()
		if o := h.sair(codigo, papel, p); o != nil {
			nao := false
			par := protocolo.NovoSinal(protocolo.SinalPar)
			par.Presente = &nao
			o.enviar(par)
		}
		log.Printf("sala=%s papel=%s saiu", idSala(codigo), papel)
	}()

	presente := outro != nil
	par := protocolo.NovoSinal(protocolo.SinalPar)
	par.Presente = &presente
	p.enviar(par)
	if outro != nil {
		sim := true
		aviso := protocolo.NovoSinal(protocolo.SinalPar)
		aviso.Presente = &sim
		outro.enviar(aviso)
	}
	log.Printf("sala=%s papel=%s entrou (par presente=%v)", idSala(codigo), papel, presente)

	// Conexao morta (rede caiu sem fechar) e detectada por ping/pong: sem isso o
	// papel ficaria ocupado para sempre e o agente nao conseguiria voltar.
	_ = conn.SetReadDeadline(time.Now().Add(h.pongEspera))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(h.pongEspera))
	})
	go func() {
		t := time.NewTicker(h.pingIntervalo)
		defer t.Stop()
		for {
			select {
			case <-fim:
				return
			case <-t.C:
				if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(escritaPrazo)) != nil {
					return
				}
			}
		}
	}()

	janelaIni, n := time.Now(), 0
	for {
		tipoMsg, dados, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(h.pongEspera))
		if now := time.Now(); now.Sub(janelaIni) > janelaMensagens {
			janelaIni, n = now, 0
		}
		if n++; n > maxMensagensJanela {
			log.Printf("sala=%s papel=%s: excesso de mensagens, encerrando", idSala(codigo), papel)
			return
		}
		if tipoMsg != websocket.TextMessage {
			continue
		}
		s, err := protocolo.DecodificarSinal(dados)
		if err != nil || !protocolo.TipoRepassavel(s.Tipo) {
			continue // descarta o que nao for oferta, resposta ou candidato na versao atual
		}
		if dest := h.par(codigo, papel); dest != nil {
			dest.enviarBruto(dados)
		}
	}
}
