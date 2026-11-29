package servico

import (
	"context"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
)

// CanalWS e o Canal real, sobre WebSocket (gorilla/websocket, ja usada pelo
// agente). O endereco NAO e configuravel: vem de destinos (host fixo no binario, B1).
type CanalWS struct {
	D destinos.Destinos
	// Subprotocolos, se nao nulo, e consultado a CADA conexao: o programa manda a credencial de presenca rc1 no cabecalho
	// Sec-WebSocket-Protocol ("reipair.pres.v1, rc1..."), nunca na URL (2.3.65.25.5).
	Subprotocolos func() []string
}

const (
	pongEspera    = 45 * time.Second
	pingIntervalo = 15 * time.Second
	escritaPrazo  = 5 * time.Second
)

// Conectar abre o WebSocket e liga ping/pong para detectar conexao morta.
func (c CanalWS) Conectar(ctx context.Context) (Conexao, error) {
	u, err := c.D.Validar(c.D.PresencaURL)
	if err != nil {
		return nil, err
	}
	dialer := *websocket.DefaultDialer
	if c.Subprotocolos != nil {
		dialer.Subprotocols = c.Subprotocolos()
	}
	ws, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(TamanhoMaxMsg)
	_ = ws.SetReadDeadline(time.Now().Add(pongEspera))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(pongEspera)) })
	cx := &conexaoWS{ws: ws, fim: make(chan struct{})}
	go cx.pingar()
	return cx, nil
}

type conexaoWS struct {
	ws   *websocket.Conn
	wmu  sync.Mutex
	fim  chan struct{}
	once sync.Once
}

func (c *conexaoWS) pingar() {
	t := time.NewTicker(pingIntervalo)
	defer t.Stop()
	for {
		select {
		case <-c.fim:
			return
		case <-t.C:
			c.wmu.Lock()
			err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(escritaPrazo))
			c.wmu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (c *conexaoWS) Ler(ctx context.Context) ([]byte, error) {
	// Fecha a conexao se o contexto acabar enquanto lemos.
	feito := make(chan struct{})
	defer close(feito)
	go func() {
		select {
		case <-ctx.Done():
			c.Fechar()
		case <-feito:
		}
	}()
	for {
		tipo, dados, err := c.ws.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(pongEspera))
		if tipo == websocket.TextMessage {
			return dados, nil
		}
	}
}

func (c *conexaoWS) Enviar(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(escritaPrazo))
	return c.ws.WriteMessage(websocket.TextMessage, b)
}

func (c *conexaoWS) Fechar() {
	c.once.Do(func() {
		close(c.fim)
		_ = c.ws.Close()
	})
}
