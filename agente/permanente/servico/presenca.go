package servico

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Conexao e o canal de presenca ja aberto (WebSocket no servico real).
type Conexao interface {
	// Ler bloqueia ate chegar uma mensagem; devolve erro se a conexao cair ou ctx acabar.
	Ler(ctx context.Context) ([]byte, error)
	Enviar(b []byte) error
	Fechar()
}

// Canal abre conexoes de presenca.
type Canal interface {
	Conectar(ctx context.Context) (Conexao, error)
}

// Assinador e a chave do dispositivo.
type Assinador interface {
	Assinar(contexto, dispositivoID, host string, carimbo int64, desafio []byte) ([]byte, error)
}

// Presenca mantem a conexao com a sinalizacao enquanto o servico roda.
type Presenca struct {
	Canal Canal
	// Host e o host da presenca (destinos.HostPresencaV()); entra na assinatura (B6).
	Host          string
	Agora         func() time.Time
	Chave         Assinador
	DispositivoID string
	Gerente       *Gerente
	// AoRevogar e chamado quando o servidor manda revogar o dispositivo (a
	// chave e o estado locais devem ser apagados por quem implementa isto).
	AoRevogar func()
	// AoPedido recebe o pedido de conexao por ID (modelo AnyDesk). Roda em goroutine propria; quem implementa confere a assinatura do servidor.
	AoPedido func(servidor.Pedido)
	// AoConectar e AoDesconectar acompanham a presenca (a janela do programa mostra "Pronto" ou "Sem conexao").
	AoConectar    func()
	AoDesconectar func(error)
	Log           func(formato string, args ...any)

	EsperaMin, EsperaMax time.Duration // reconexao: padrao 1 s a 30 s
	PrazoHandshake       time.Duration // padrao 10 s
}

func (p *Presenca) log(f string, a ...any) {
	if p.Log != nil {
		p.Log(f, a...)
	}
}

func (p *Presenca) espera() (min, max time.Duration) {
	min, max = p.EsperaMin, p.EsperaMax
	if min <= 0 {
		min = time.Second
	}
	if max <= 0 {
		max = 30 * time.Second
	}
	return
}

// Rodar reconecta com espera crescente ate ctx acabar. Ao sair, derruba a
// sessao em andamento (parar o servico nunca deixa captura orfa).
func (p *Presenca) Rodar(ctx context.Context) error {
	min, max := p.espera()
	espera := min
	if p.Gerente != nil {
		defer p.Gerente.EncerrarTudo("agente_fechado")
	}
	for ctx.Err() == nil {
		inicio := time.Now()
		err := p.uma(ctx)
		if p.AoDesconectar != nil && ctx.Err() == nil {
			p.AoDesconectar(err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(inicio) > 30*time.Second {
			espera = min // a conexao durou: recomeca devagar
		}
		p.log("presenca: %v (nova tentativa em %s)", err, espera)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(espera):
		}
		if espera *= 2; espera > max {
			espera = max
		}
	}
	return ctx.Err()
}

func enviarMsg(c Conexao, m Msg) error {
	m.V = VersaoMsg
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.Enviar(b)
}

// uma faz uma conexao: handshake com prova de posse e laco de mensagens.
func (p *Presenca) uma(ctx context.Context) error {
	c, err := p.Canal.Conectar(ctx)
	if err != nil {
		return err
	}
	defer c.Fechar()
	if err := p.handshake(ctx, c); err != nil {
		return err
	}
	p.log("presenca: conectada como dispositivo %s", p.DispositivoID)
	if p.AoConectar != nil {
		p.AoConectar()
	}
	if p.Gerente != nil {
		p.Gerente.DefinirNotificar(func(m Msg) { _ = enviarMsg(c, m) })
		defer p.Gerente.DefinirNotificar(nil)
	}

	for {
		b, err := c.Ler(ctx)
		if err != nil {
			return err
		}
		m, err := Decodificar(b)
		if err != nil {
			continue // lixo ou versao desconhecida: ignora
		}
		switch m.Tipo {
		case TipoPedidoConexao:
			if m.Pedido != nil && p.AoPedido != nil {
				go p.AoPedido(*m.Pedido)
			}
		case TipoPedidoSessao:
			if p.Gerente == nil {
				continue
			}
			r := p.Gerente.Iniciar(m)
			_ = enviarMsg(c, Msg{Tipo: TipoRespostaPedido, Sessao: m.Sessao, Aceito: r.Aceito, Erro: r.Erro})
		case TipoEncerrarSessao:
			if p.Gerente == nil {
				continue
			}
			p.Gerente.Encerrar(m.Sessao, motivoOu(m.Motivo, "agente_fechado"))
		case TipoRevogar:
			p.log("presenca: dispositivo revogado pelo servidor")
			if p.Gerente != nil {
				p.Gerente.EncerrarTudo("revogado")
			}
			if p.AoRevogar != nil {
				p.AoRevogar()
			}
			return errors.New("dispositivo revogado")
		}
	}
}

func motivoOu(m, padrao string) string {
	if m == "" {
		return padrao
	}
	return m
}

// handshake: o servidor manda um nonce, o agente assina (contexto `presenca`)
// e so depois disso a conexao conta como presente. Quem nao tem a chave
// privada nao consegue se passar por este dispositivo.
func (p *Presenca) handshake(ctx context.Context, c Conexao) error {
	prazo := p.PrazoHandshake
	if prazo <= 0 {
		prazo = 10 * time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, prazo)
	defer cancel()
	if err := enviarMsg(c, Msg{Tipo: TipoPresenca, Dispositivo: p.DispositivoID}); err != nil {
		return err
	}
	b, err := c.Ler(hctx)
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	m, err := Decodificar(b)
	if err != nil || m.Tipo != TipoDesafio {
		return errors.New("handshake: esperava o desafio do servidor")
	}
	nonce, err := base64.RawURLEncoding.DecodeString(m.Nonce)
	if err != nil {
		return errors.New("handshake: desafio invalido")
	}
	agora := time.Now
	if p.Agora != nil {
		agora = p.Agora
	}
	carimbo := agora().Unix()
	sig, err := p.Chave.Assinar(dispositivo.ContextoPresenca, p.DispositivoID, p.Host, carimbo, nonce)
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	if err := enviarMsg(c, Msg{Tipo: TipoPresenca, Dispositivo: p.DispositivoID, Host: p.Host, Carimbo: carimbo,
		Assinatura: base64.RawURLEncoding.EncodeToString(sig)}); err != nil {
		return err
	}
	b, err = c.Ler(hctx)
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	if m, err := Decodificar(b); err != nil || m.Tipo != TipoPresencaOK {
		return errors.New("handshake: o servidor recusou a presenca")
	}
	return nil
}
