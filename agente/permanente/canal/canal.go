// Package canal e o canal LOCAL entre o servico e o processo de captura (B5 e
// B7 da revisao Opus). Dois fins:
//
//  1. B5: o ticket de sessao (segredo de curta vida) e a configuracao chegam ao
//     processo filho por este canal, nunca por argv (a linha de comando de um
//     processo e legivel por qualquer usuario do computador). Heranca de handle
//     nao serve: a doc do CreateProcessAsUser diz que nao se herda handle entre
//     sessoes, e o servico esta na sessao 0.
//  2. B7: a senha e o segundo fator digitados pelo tecnico chegam ao processo de
//     captura pelo DataChannel (nunca ao servidor); o processo de captura as
//     repassa AQUI ao servico, que e o unico que guarda o hash. O processo de
//     captura NAO envia video nem aceita entrada antes de receber `ok:true`
//     (regra que o agente deve cumprir; o servico encerra o filho se a conferencia
//     nao acontecer no prazo, ver servico.Gerente).
//
// O transporte no Windows e um pipe nomeado com ACL (SYSTEM + o usuario alvo) e
// o servico confere que quem conectou e o PID do filho que ele lancou
// (GetNamedPipeClientProcessId). O protocolo abaixo e independente do transporte.
package canal

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// Versao do protocolo do canal.
const Versao = 1

// TamanhoMaxLinha limita uma mensagem (senha + codigo cabem folgados).
const TamanhoMaxLinha = 8 << 10

// MaxTentativasPorCanal: depois disso sem autenticar o servico fecha o canal
// (alem do bloqueio de 5 erros do conta.Autenticador).
const MaxTentativasPorCanal = 10

// Tipos de mensagem.
const (
	TipoConfig    = "config"    // servico -> filho
	TipoConferir  = "conferir"  // filho -> servico
	TipoResultado = "resultado" // servico -> filho
)

// Msg e a mensagem unica (uma por linha JSON).
type Msg struct {
	V    int    `json:"v"`
	Tipo string `json:"tipo"`

	// config
	Sessao        string `json:"sessao,omitempty"`
	Ticket        string `json:"ticket,omitempty"`
	Sinal         string `json:"sinal,omitempty"` // URL fixa do Worker (destinos), nunca da mensagem de presenca
	DispositivoID string `json:"dispositivo_id,omitempty"`
	Entrada       bool   `json:"entrada,omitempty"`
	TelaPreta     bool   `json:"tela_preta,omitempty"`
	ExigeTOTP     bool   `json:"exige_totp,omitempty"`

	// conferir
	Senha string `json:"senha,omitempty"`
	TOTP  string `json:"totp,omitempty"`

	// resultado
	OK           bool  `json:"ok,omitempty"`
	Restantes    int   `json:"restantes,omitempty"`
	Bloqueado    bool  `json:"bloqueado,omitempty"`
	BloqueadoAte int64 `json:"bloqueado_ate,omitempty"` // segundos Unix
}

// Config e o que o servico entrega ao filho.
type Config struct {
	Sessao, Ticket, Sinal, DispositivoID string
	Entrada, TelaPreta, ExigeTOTP        bool
}

// Resultado de uma conferencia de senha.
type Resultado struct {
	OK           bool
	Restantes    int
	Bloqueado    bool
	BloqueadoAte time.Time
}

// Verificador confere senha e codigo (servico: conta.Autenticador, via adaptador).
type Verificador interface {
	Conferir(senha, totp string) Resultado
}

// Relator avisa o servidor (assinando, M10) de cada erro e do acerto.
type Relator interface {
	SenhaErrada()
	SenhaCerta()
}

// NovoNome sorteia o nome do pipe (128 bits). O nome nao e segredo (a protecao e
// a ACL e a conferencia de PID); ser imprevisivel evita colisao e "squatting".
func NovoNome() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "reipair-remoto-" + hex.EncodeToString(b), nil
}

func escrever(w io.Writer, m Msg) error {
	m.V = Versao
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func ler(r *bufio.Reader) (Msg, error) {
	var m Msg
	linha, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return m, errors.New("mensagem do canal grande demais")
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(linha, &m); err != nil {
		return m, err
	}
	if m.V != Versao {
		return m, errors.New("versao do canal desconhecida")
	}
	return m, nil
}

// Atender e o lado do SERVICO: manda a configuracao e atende conferencias de
// senha ate o filho fechar, o contexto acabar ou o limite de tentativas estourar.
// aoAutenticar e chamado uma vez, na primeira conferencia que dá ok.
func Atender(ctx context.Context, rw io.ReadWriter, cfg Config, v Verificador, rel Relator, aoAutenticar func()) error {
	if err := escrever(rw, Msg{Tipo: TipoConfig, Sessao: cfg.Sessao, Ticket: cfg.Ticket, Sinal: cfg.Sinal,
		DispositivoID: cfg.DispositivoID, Entrada: cfg.Entrada, TelaPreta: cfg.TelaPreta, ExigeTOTP: cfg.ExigeTOTP}); err != nil {
		return err
	}
	r := bufio.NewReaderSize(rw, TamanhoMaxLinha)
	autenticado := false
	for tent := 0; ; {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m, err := ler(r)
		if err != nil {
			return err
		}
		if m.Tipo != TipoConferir {
			continue
		}
		if autenticado {
			if err := escrever(rw, Msg{Tipo: TipoResultado, OK: true}); err != nil {
				return err
			}
			continue
		}
		if tent++; tent > MaxTentativasPorCanal {
			return errors.New("tentativas demais neste canal")
		}
		res := v.Conferir(m.Senha, m.TOTP)
		out := Msg{Tipo: TipoResultado, OK: res.OK, Restantes: res.Restantes, Bloqueado: res.Bloqueado}
		if !res.BloqueadoAte.IsZero() {
			out.BloqueadoAte = res.BloqueadoAte.Unix()
		}
		if res.OK {
			autenticado = true
			rel.SenhaCerta()
			if aoAutenticar != nil {
				aoAutenticar()
			}
		} else {
			rel.SenhaErrada()
		}
		if err := escrever(rw, out); err != nil {
			return err
		}
		if res.Bloqueado {
			return errors.New("dispositivo bloqueado por tentativas erradas")
		}
	}
}

// Cliente e o lado do PROCESSO DE CAPTURA (o agente usa em E5b).
type Cliente struct {
	rw io.ReadWriter
	r  *bufio.Reader
}

// NovoCliente envolve o transporte ja conectado.
func NovoCliente(rw io.ReadWriter) *Cliente {
	return &Cliente{rw: rw, r: bufio.NewReaderSize(rw, TamanhoMaxLinha)}
}

// LerConfig espera a primeira mensagem do servico.
func (c *Cliente) LerConfig() (Config, error) {
	m, err := ler(c.r)
	if err != nil {
		return Config{}, err
	}
	if m.Tipo != TipoConfig || m.Ticket == "" {
		return Config{}, errors.New("o servico nao mandou a configuracao")
	}
	return Config{Sessao: m.Sessao, Ticket: m.Ticket, Sinal: m.Sinal, DispositivoID: m.DispositivoID,
		Entrada: m.Entrada, TelaPreta: m.TelaPreta, ExigeTOTP: m.ExigeTOTP}, nil
}

// Conferir envia a senha (e o TOTP) que o tecnico digitou e devolve a decisao do servico.
// Ate OK=true o agente NAO pode enviar video nem aceitar entrada.
func (c *Cliente) Conferir(senha, totp string) (Resultado, error) {
	if err := escrever(c.rw, Msg{Tipo: TipoConferir, Senha: senha, TOTP: totp}); err != nil {
		return Resultado{}, err
	}
	m, err := ler(c.r)
	if err != nil {
		return Resultado{}, err
	}
	if m.Tipo != TipoResultado {
		return Resultado{}, errors.New("resposta inesperada do servico")
	}
	res := Resultado{OK: m.OK, Restantes: m.Restantes, Bloqueado: m.Bloqueado}
	if m.BloqueadoAte > 0 {
		res.BloqueadoAte = time.Unix(m.BloqueadoAte, 0)
	}
	return res, nil
}
