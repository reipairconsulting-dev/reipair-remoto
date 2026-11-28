// Package api e o cliente HTTPS do agente permanente para as Edge Functions
// PUBLICAS do ReiPairSyS (item 7 do "O que falta" da 2.3.65.19). Os endereços
// vem de `destinos` (lista fixa compilada no binario, B1); nenhum parametro,
// arquivo ou resposta do servidor muda o host. Os nomes das funcoes e dos
// campos seguem o CONTRATO FECHADO da 2.3.65.23: uma unica Edge Function
// (destinos.FuncAgente), a acao no campo "acao" do corpo e os nomes de campo do
// banco (dispositivo_id, token, privacidade_permitida).
//
// M10 (2.3.65.19) e B6 (revisao Opus): o agente so pode avisar "senha errada"
// depois de provar que e o dono da chave: busca um desafio, assina
// (contexto + dispositivo + HOST + CARIMBO + desafio) e envia a assinatura. O
// servidor confere nonce fresco e de uso unico e carimbo dentro de
// dispositivo.JanelaCarimbo (ver dispositivo.Mensagem).
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

// Assinador e a chave do dispositivo (satisfeito por *dispositivo.Chave).
type Assinador interface {
	Assinar(contexto, dispositivoID, host string, carimbo int64, desafio []byte) ([]byte, error)
}

const tamanhoRespostaMax = 64 << 10

// Cliente fala com a API. Destinos vem de destinos.Efetivos() (fixo em producao).
type Cliente struct {
	D     destinos.Destinos
	HTTP  *http.Client
	Agora func() time.Time
}

// ErroAPI e uma resposta de erro do servidor.
type ErroAPI struct {
	Status int
	Codigo string
}

func (e *ErroAPI) Error() string { return fmt.Sprintf("a API respondeu %d (%s)", e.Status, e.Codigo) }

func (c *Cliente) agora() time.Time {
	if c.Agora != nil {
		return c.Agora()
	}
	return time.Now()
}

// http devolve o cliente HTTP. B12: NENHUM redirecionamento e seguido (uma
// resposta 3xx nao pode levar o agente, nem os dados do vinculo, a outro
// esquema ou host); tempo limite curto.
func (c *Cliente) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: recusarRedirecionamento,
	}
}

func recusarRedirecionamento(*http.Request, []*http.Request) error {
	return errors.New("redirecionamento recusado: a API nunca redireciona")
}

// Host devolve o host da API (entra na assinatura, B6).
func (c *Cliente) Host() string { return c.D.HostAPIv() }

func (c *Cliente) postar(ctx context.Context, corpo, saida any) error {
	u, err := c.D.Validar(c.D.APIBase + "/" + destinos.FuncAgente)
	if err != nil {
		return err
	}
	b, err := json.Marshal(corpo)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	cli := c.http()
	// Mesmo com um http.Client injetado, redirecionamento continua proibido.
	cli2 := *cli
	cli2.CheckRedirect = recusarRedirecionamento
	resp, err := cli2.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dados, err := io.ReadAll(io.LimitReader(resp.Body, tamanhoRespostaMax))
	if err != nil {
		return err
	}
	var generico struct {
		OK   *bool  `json:"ok"`
		Erro string `json:"erro"`
	}
	_ = json.Unmarshal(dados, &generico)
	if resp.StatusCode/100 != 2 || (generico.OK != nil && !*generico.OK) {
		return &ErroAPI{Status: resp.StatusCode, Codigo: generico.Erro}
	}
	if saida != nil {
		return json.Unmarshal(dados, saida)
	}
	return nil
}

// ---- convite (o nome da loja vem do SERVIDOR, B1; CNPJ nao e exibido nem exigido) ----

// ConviteInfo e o que o servidor diz sobre o convite DEPOIS de validar o
// token do instalador. O instalador nunca recebe o nome por parametro.
type ConviteInfo struct {
	LojaNome string `json:"loja_nome"`
	Apelido  string `json:"apelido"`
}

type pedidoConvite struct {
	Acao            string `json:"acao"`
	Dispositivo     string `json:"dispositivo_id"`
	TokenInstalador string `json:"token"`
}

// InfoConvite valida o token e devolve loja e apelido do dispositivo.
func (c *Cliente) InfoConvite(ctx context.Context, dispositivoID, tokenInstalador string) (ConviteInfo, error) {
	var r ConviteInfo
	if err := c.postar(ctx, pedidoConvite{destinos.AcaoInfoConvite, dispositivoID, tokenInstalador}, &r); err != nil {
		return r, err
	}
	if r.LojaNome == "" {
		return r, errors.New("a API nao devolveu o nome da loja")
	}
	return r, nil
}

// ---- vinculo ----

// VinculoPedido espelha `remoto.fn_iniciar_vinculo`.
type VinculoPedido struct {
	Acao                     string `json:"acao"`
	Dispositivo              string `json:"dispositivo_id"`
	TokenInstalador          string `json:"token"`
	ChavePublica             string `json:"chave_publica"`
	SenhaDefinida            bool   `json:"senha_definida"`
	PrivacidadePermitidaDono bool   `json:"privacidade_permitida"`
}

// VinculoResposta traz o codigo de aprovacao (uma vez so) e a impressao digital calculada pelo banco.
type VinculoResposta struct {
	CodigoAprovacao  string `json:"codigo_aprovacao"`
	ImpressaoDigital string `json:"impressao_digital"`
}

// IniciarVinculo registra a chave publica e recebe o codigo de aprovacao. Confere que a
// impressao digital do servidor e a mesma que o agente calculou (se nao for,
// algo adulterou a chave no caminho).
func (c *Cliente) IniciarVinculo(ctx context.Context, p VinculoPedido) (VinculoResposta, error) {
	var r VinculoResposta
	p.Acao = destinos.AcaoIniciarVinculo
	if err := c.postar(ctx, p, &r); err != nil {
		return r, err
	}
	if r.CodigoAprovacao == "" {
		return r, errors.New("a API nao devolveu o codigo de aprovacao")
	}
	if esperada := dispositivo.ImpressaoDoTexto(p.ChavePublica); r.ImpressaoDigital != esperada {
		return r, errors.New("a impressao digital devolvida pelo servidor difere da calculada neste computador; nao aprove o vinculo")
	}
	return r, nil
}

// ---- avisos com prova de posse ----

type pedidoDesafio struct {
	Acao        string `json:"acao"`
	Dispositivo string `json:"dispositivo_id"`
	Contexto    string `json:"contexto"`
}
type respostaDesafio struct {
	Desafio string `json:"desafio"` // base64url, 32 bytes, de uso unico, validade de 2 min
}
type provaPosse struct {
	Acao        string `json:"acao"`
	Dispositivo string `json:"dispositivo_id"`
	Contexto    string `json:"contexto"`
	Desafio     string `json:"desafio"`
	Host        string `json:"host"`       // host da API a quem a prova se destina
	Carimbo     int64  `json:"carimbo"`    // segundos Unix, assinado junto
	Assinatura  string `json:"assinatura"` // base64url da assinatura Ed25519
}

func (c *Cliente) avisar(ctx context.Context, acao, contexto, dispositivoID string, ass Assinador) error {
	var d respostaDesafio
	if err := c.postar(ctx, pedidoDesafio{Acao: destinos.AcaoDesafio, Dispositivo: dispositivoID, Contexto: contexto}, &d); err != nil {
		return fmt.Errorf("pedir desafio: %w", err)
	}
	desafio, err := base64.RawURLEncoding.DecodeString(d.Desafio)
	if err != nil {
		return errors.New("desafio invalido")
	}
	carimbo := c.agora().Unix()
	host := c.Host()
	sig, err := ass.Assinar(contexto, dispositivoID, host, carimbo, desafio)
	if err != nil {
		return err
	}
	return c.postar(ctx, provaPosse{
		Acao: acao, Dispositivo: dispositivoID, Contexto: contexto, Desafio: d.Desafio, Host: host, Carimbo: carimbo,
		Assinatura: base64.RawURLEncoding.EncodeToString(sig),
	}, nil)
}

// ReportarSenhaErrada avisa o servidor (conta no limite de 5 erros) com prova de posse da chave (M10).
func (c *Cliente) ReportarSenhaErrada(ctx context.Context, dispositivoID string, ass Assinador) error {
	return c.avisar(ctx, destinos.AcaoSenhaErrada, dispositivo.ContextoSenhaErrada, dispositivoID, ass)
}

// ReportarSenhaCorreta zera o contador de erros no servidor, tambem com prova de posse.
func (c *Cliente) ReportarSenhaCorreta(ctx context.Context, dispositivoID string, ass Assinador) error {
	return c.avisar(ctx, destinos.AcaoSenhaCorreta, dispositivo.ContextoSenhaCerta, dispositivoID, ass)
}

// ReportarRevogado avisa que o dono removeu o acesso NESTE computador (B12):
// o servidor marca o dispositivo como revogado e para de aceitar sessoes.
func (c *Cliente) ReportarRevogado(ctx context.Context, dispositivoID string, ass Assinador) error {
	return c.avisar(ctx, destinos.AcaoRevogado, dispositivo.ContextoRevogado, dispositivoID, ass)
}
