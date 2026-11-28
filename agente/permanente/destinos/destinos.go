// Package destinos fixa, DENTRO do binario, para onde o acesso permanente pode
// falar (B1 da revisao Opus). Nenhum endereco vem de parametro do instalador,
// de arquivo de configuracao, da rede ou de mensagem do servidor: quem
// controlasse esse texto poderia mandar o agente assinar provas e entregar
// vinculos a um servidor falso. A unica excecao e o loopback em build de TESTE
// (tag `reipair_teste`), que nunca vai para o instalador.
package destinos

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// Hosts de producao. O Worker de sinalizacao fica no workers.dev da conta
// (dominio proprio em reipair.com.br fica para depois: **A CONFIRMAR** o
// subdominio exato da conta ao publicar).
const (
	HostAPI     = "zfnfqcbnxzguforojabq.supabase.co"                   // Edge Functions do projeto "SaaS ReiPair"
	HostSinal   = "reipair-remoto-sinal.reipairconsulting.workers.dev" // Worker reipair-remoto-sinal
	HostSite    = "reipairsys.reipair.com.br"                          // pagina de aprovacao do dono
	CaminhoAPI  = "/functions/v1"
	CaminhoPres = "/presenca"
	CaminhoSala = "/ws"
)

// FuncAgente e a UNICA Edge Function publica que o agente chama (contrato na
// 2.3.65.23): reipairsys-remoto-agente. A acao vai no corpo JSON (campo "acao").
const FuncAgente = "reipairsys-remoto-agente"

// Acoes aceitas por FuncAgente (mesmos nomes da Edge Function).
const (
	AcaoInfoConvite    = "info_convite"
	AcaoIniciarVinculo = "iniciar_vinculo"
	AcaoDesafio        = "desafio_presenca"
	AcaoSenhaErrada    = "senha_errada"
	AcaoSenhaCorreta   = "senha_correta"
	AcaoRevogado       = "revogado"
)

// Destinos e o conjunto de enderecos validos neste binario.
type Destinos struct {
	APIBase     string // https://<HostAPI>/functions/v1
	PresencaURL string // wss://<HostSinal>/presenca
	SinalURL    string // wss://<HostSinal>/ws
}

// Producao devolve os enderecos fixos.
func Producao() Destinos {
	return Destinos{
		APIBase:     "https://" + HostAPI + CaminhoAPI,
		PresencaURL: "wss://" + HostSinal + CaminhoPres,
		SinalURL:    "wss://" + HostSinal + CaminhoSala,
	}
}

// Hosts devolve host:porta de cada endereco (sem repeticao); a assinatura de
// presenca inclui o host da presenca (B6).
func (d Destinos) host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// HostAPI e o host (com porta, se houver) da API.
func (d Destinos) HostAPIv() string { return d.host(d.APIBase) }

// HostPresenca e o host da presenca.
func (d Destinos) HostPresencaV() string { return d.host(d.PresencaURL) }

// Validar confere que `raw` aponta para um dos destinos deste binario: mesmo
// esquema seguro (https/wss), mesmo host EXATO, sem usuario@ e sem porta
// diferente. Em build de teste, loopback tambem passa (ver loopback_*.go).
func (d Destinos) Validar(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("endereco invalido")
	}
	h := strings.ToLower(u.Host)
	// A lista vem das CONSTANTES do binario, nunca do valor Destinos recebido:
	// um Destinos montado com outro host nao ganha permissao so por existir.
	permitido := h == HostAPI || h == HostSinal
	if !permitido && LoopbackPermitido() && ehLoopback(u.Hostname()) {
		permitido = h == d.HostAPIv() || h == d.HostPresencaV() || h == d.host(d.SinalURL)
	}
	if !permitido {
		return nil, errors.New("endereco fora da lista fixa de destinos do ReiPair")
	}
	switch u.Scheme {
	case "https", "wss":
		return u, nil
	case "http", "ws":
		if LoopbackPermitido() && ehLoopback(u.Hostname()) {
			return u, nil
		}
	}
	return nil, errors.New("esquema nao permitido (so https/wss)")
}

func ehLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
