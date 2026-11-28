package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/protocolo"
)

// E2: com -ticket o agente entra no Worker de sinalizacao com o ticket rr1 (cabecalho
// Sec-WebSocket-Protocol, nunca na URL) em vez do codigo de sala do laboratorio. O ticket vale 120 s e e de uso unico: por isso
// nao ha reconexao automatica com o mesmo ticket (o laco principal para quando a fonte se esgota).

// errTicketEsgotado: a fonte nao tem outro ticket; o agente encerra em vez de insistir.
var errTicketEsgotado = errors.New("o ticket e de uso unico e ja foi usado; peca outro ticket e abra o agente de novo")

// FonteTicket e a PORTA por onde o agente obtem um ticket novo a cada conexao.
// Hoje: ticketFixo (flag -ticket, para teste). Depois (E5): uma implementacao que chama a Edge Function
// reipairsys-remoto-agente-ticket com o segredo da sessao assistida e devolve um ticket novo a cada
// reconexao, o que permite voltar o laco de reconexao automatica.
type FonteTicket interface {
	Proximo(ctx context.Context) (string, error)
}

type ticketFixo struct {
	mu     sync.Mutex
	ticket string
	usado  bool
}

// NovoTicketFixo valida a forma do ticket informado e o entrega uma unica vez.
func NovoTicketFixo(ticket string) (FonteTicket, error) {
	if _, err := protocolo.SidDoTicket(ticket); err != nil {
		return nil, fmt.Errorf("-ticket invalido: %w (esperado rr1.<payload>.<assinatura>)", err)
	}
	return &ticketFixo{ticket: ticket}, nil
}

func (f *ticketFixo) Proximo(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if f.usado {
		return "", errTicketEsgotado
	}
	f.usado = true
	return f.ticket, nil
}

// subprotocoloSinal e o subprotocolo que acompanha o ticket no cabecalho Sec-WebSocket-Protocol (A5): o
// Worker escolhe so este na resposta, entao o ticket nao volta ao cliente.
const subprotocoloSinal = "reipair.v1"

// NovoCertificadoDTLS gera o certificado DTLS (ECDSA P-256) que o agente reaproveita em todas as sessoes de
// UMA conexao de sinalizacao (A3): a impressao no SDP fica estavel numa renegociacao e o Worker pode fixa-la.
func NovoCertificadoDTLS() (*webrtc.Certificate, error) {
	chave, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("certificado DTLS: %w", err)
	}
	return webrtc.GenerateCertificate(chave)
}
