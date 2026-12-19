package ajudante

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// DuracaoMaxima e o teto de uma conexao autorizada com o ajudante: 2 h (uma sessao de suporte). Depois disso o ajudante derruba a conexao e a sessao segue
// sem tela segura ("seguro_sem_acesso"); o programa nao pede de novo porque o pedido assinado ja foi usado. Quando o servidor passar a emitir o ticket
// pos-aceite (proposta A3), o teto passa a ser min(validade do ticket, 2 h).
const DuracaoMaxima = 2 * time.Hour

// Backend SYSTEM por conexao (0.7): o programa entrega o pedido ao porteiro logo depois do Aceitar (nao ha mais a espera da confirmacao do codigo antes), entao a
// folga e menor, e o teto da conexao e o de uma sessao de suporte longa (a sessao so acaba quando o dono ou o tecnico encerram).
const (
	// FolgaLancamento: quanto o pedido assinado pode ja ter vencido quando o porteiro e o backend o conferem.
	FolgaLancamento = 60 * time.Second
	// DuracaoMaximaBackend: teto de um backend (o porteiro o derruba ao chegar nele).
	DuracaoMaximaBackend = 8 * time.Hour
)

// FolgaPosAceite e quanto o pedido assinado pode ja ter vencido quando o programa o entrega ao ajudante. O programa SO conecta ao ajudante depois que o dono
// confirmou o codigo (ou a senha foi aceita), isto e, ate prazoConfirmacao (2 min) depois do aceite, e o aceite ocorre antes de o pedido vencer (o servidor assina
// 60 s). 3 min cobrem os 2 min mais a margem. A assinatura, o computador e o nonce de uso unico continuam valendo; o ticket pos-aceite (A3) elimina a folga.
const FolgaPosAceite = 3 * time.Minute

// Ola e a primeira mensagem do programa ao ajudante: o PEDIDO assinado pelo servidor que o programa ja conferiu e aceitou.
// O ajudante roda como SYSTEM e NAO confia no programa (que e um processo de usuario): ele reconfere a assinatura com a chave FIXA do binario.
//
// O programa NAO informa o id do computador: o ajudante usa o id VINCULADO ao usuario da sessao do console (ajudante.json, gravado por comando elevado). Se o
// JSON trouxer um campo "computador", ele e ignorado.
type Ola struct {
	Pedido servidor.Pedido `json:"pedido"`
	// Avisos: o programa entende TAviso (mensagem espontanea do ajudante). Ajudante antigo ignora o campo; programa antigo nao o envia e nunca recebe TAviso.
	Avisos bool `json:"avisos,omitempty"`
}

// Autorizacao e o resultado de uma conferencia bem-sucedida.
type Autorizacao struct {
	Sessao   string
	Loja     string // nome da loja, do PEDIDO ASSINADO (o backend o usa na faixa do acesso sem supervisao, nao o que o programa disser)
	Controle bool   // so e verdade se o PEDIDO ASSINADO pede controle (nao se o programa disser)
	SemSup   bool   // o pedido assinado e de acesso sem supervisao (loja ja autorizada pelo dono); em com_aceite a injecao pausa no bloqueio (Win+L)
	Expira   time.Time
	Avisos   bool // o programa aceita TAviso
}

// Autorizador confere o Ola. Guarda nonces usados em memoria: o mesmo pedido assinado nao abre duas conexoes.
type Autorizador struct {
	Publicas map[string]string // chaves publicas do servidor (servidor.Publicas)
	Agora    func() time.Time
	// Folga e Duracao sao opcionais (zero = FolgaPosAceite e DuracaoMaxima, o comportamento do ajudante da tela segura). O porteiro e o backend usam
	// FolgaLancamento e DuracaoMaximaBackend.
	Folga   time.Duration
	Duracao time.Duration

	mu     sync.Mutex
	vistos map[string]int64
}

var (
	ErrOla       = errors.New("mensagem de abertura do ajudante invalida")
	ErrRepetido  = errors.New("pedido ja usado")
	ErrSemChaves = errors.New("sem chaves do servidor")
	ErrSemComp   = errors.New("computador vinculado ao usuario desconhecido")
)

// Conferir decodifica e valida o Ola: assinatura do servidor (chave fixa), validade (com a folga pos-aceite), computador e nonce nao usado.
// computador e o id VINCULADO ao usuario da sessao do console (fonte confiavel: ajudante.json); o pedido tem de ser desse computador.
// Qualquer falha recusa; o ajudante nao captura nem injeta nada antes disto.
func (a *Autorizador) Conferir(carga []byte, computador string) (Autorizacao, error) {
	if len(a.Publicas) == 0 {
		return Autorizacao{}, ErrSemChaves
	}
	if !ComputadorIDValido(computador) {
		return Autorizacao{}, ErrSemComp
	}
	var o Ola
	if err := json.Unmarshal(carga, &o); err != nil {
		return Autorizacao{}, ErrOla
	}
	agora := time.Now()
	if a.Agora != nil {
		agora = a.Agora()
	}
	folga, duracao := a.Folga, a.Duracao
	if folga <= 0 {
		folga = FolgaPosAceite
	}
	if duracao <= 0 {
		duracao = DuracaoMaxima
	}
	if err := o.Pedido.VerificarComFolga(a.Publicas, computador, agora, folga); err != nil {
		return Autorizacao{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vistos == nil {
		a.vistos = map[string]int64{}
	}
	t := agora.Unix()
	for n, e := range a.vistos {
		if e <= t {
			delete(a.vistos, n)
		}
	}
	if _, ja := a.vistos[o.Pedido.Nonce]; ja {
		return Autorizacao{}, ErrRepetido
	}
	a.vistos[o.Pedido.Nonce] = o.Pedido.Expira + int64(folga/time.Second) // lembra o nonce ate o pedido nao poder mais passar na conferencia
	return Autorizacao{Sessao: o.Pedido.Sessao, Loja: o.Pedido.Loja, Controle: o.Pedido.PerfilControle(), SemSup: o.Pedido.Modo == "sem_supervisao", Expira: agora.Add(duracao), Avisos: o.Avisos}, nil
}
