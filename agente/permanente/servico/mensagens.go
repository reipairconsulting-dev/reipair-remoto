package servico

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Mensagens da conexao de PRESENCA entre o servico e a sinalizacao. Sao a
// PROPOSTA do E5 (pacote proprio, sem tocar em `protocolo`, que e o protocolo
// de entrada na sala); a forma final e **A CONFIRMAR** com o Worker de
// sinalizacao. Todas levam `v`: versao desconhecida e recusada.
const VersaoMsg = 1

// Tipos de mensagem.
const (
	TipoDesafio         = "desafio"          // servidor -> agente: nonce a assinar
	TipoPresenca        = "presenca"         // agente -> servidor: dispositivo + assinatura do nonce
	TipoPresencaOK      = "presenca_ok"      // servidor -> agente
	TipoPedidoSessao    = "pedido_sessao"    // servidor -> agente: sessao permanente autorizada
	TipoRespostaPedido  = "resposta_pedido"  // agente -> servidor
	TipoEncerrarSessao  = "encerrar_sessao"  // servidor -> agente (tecnico saiu, duracao maxima, revogacao)
	TipoSessaoEncerrada = "sessao_encerrada" // agente -> servidor
	TipoRevogar         = "revogar"          // servidor -> agente: dispositivo revogado (administrador/staff/kill switch)
	TipoPedidoConexao   = "pedido_conexao"   // servidor -> programa: pedido de conexao por ID, ASSINADO pelo servidor (2.3.65.25)
)

// Perfil do que o tecnico pediu para esta sessao.
type Perfil struct {
	Controle    bool `json:"controle,omitempty"`
	Clipboard   bool `json:"clipboard,omitempty"`
	Arquivos    bool `json:"arquivos,omitempty"`
	Privacidade bool `json:"privacidade,omitempty"`
}

// Msg e a mensagem unica (campos opcionais por tipo).
type Msg struct {
	V    int    `json:"v"`
	Tipo string `json:"tipo"`

	Nonce       string `json:"nonce,omitempty"`       // desafio (base64url)
	Dispositivo string `json:"dispositivo,omitempty"` // presenca
	Assinatura  string `json:"assinatura,omitempty"`  // presenca (base64url)
	Host        string `json:"host,omitempty"`        // presenca: host assinado (B6)
	Carimbo     int64  `json:"carimbo,omitempty"`     // presenca: segundos Unix assinados (B6)

	Sessao                 string  `json:"sessao,omitempty"`
	Ticket                 string  `json:"ticket,omitempty"`
	Perfil                 *Perfil `json:"perfil,omitempty"`
	LojaPermitePrivacidade bool    `json:"loja_permite_privacidade,omitempty"`

	// Pedido so e confiavel depois de Pedido.Verificar (assinatura do servidor, chave fixa no binario).
	Pedido *servidor.Pedido `json:"pedido,omitempty"`

	Aceito bool   `json:"aceito,omitempty"`
	Erro   string `json:"erro,omitempty"`
	Motivo string `json:"motivo,omitempty"`
}

// TamanhoMaxMsg limita a leitura (uma mensagem de presenca e pequena).
const TamanhoMaxMsg = 16 << 10

// Decodificar valida versao e tipo.
func Decodificar(b []byte) (Msg, error) {
	var m Msg
	if len(b) > TamanhoMaxMsg {
		return m, errors.New("mensagem grande demais")
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if m.V != VersaoMsg {
		return m, errors.New("versao de mensagem desconhecida")
	}
	if m.Tipo == "" {
		return m, errors.New("mensagem sem tipo")
	}
	return m, nil
}

// charsetSeguro: so letras, numeros e os separadores abaixo (nada de espaco,
// aspas ou barras: o ticket vai numa linha de comando).
func charsetSeguro(s string, min, max int, extras string) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(extras, r)
		if !ok {
			return false
		}
	}
	return true
}

// ValidarPedido confere o formato do pedido (o ticket em si e verificado pelo
// Worker e pelo processo de captura; aqui so o formato seguro para uma linha
// de comando).
func ValidarPedido(m Msg) error {
	if !charsetSeguro(m.Sessao, 8, 64, "-") {
		return errors.New("id de sessao invalido")
	}
	if !charsetSeguro(m.Ticket, 16, 2048, "._~-") {
		return errors.New("ticket em formato invalido")
	}
	return nil
}
