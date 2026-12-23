// Package backend reune a parte PURA do backend SYSTEM por conexao (0.7, modelo AnyDesk): o formato das mensagens que o programa do usuario, o porteiro
// (servico) e o backend trocam por pipes locais, e os dois lados da conversa programa <-> backend. Nada aqui chama o Windows: os pipes entram como
// io.ReadWriteCloser, para tudo ser testado em qualquer computador.
//
// Quem fala com quem:
//
//	programa -> porteiro  (pipe "reipair-remoto-backend", ACL SYSTEM + usuario do console): ola{carga}  ->  pronto{pid_backend,pipe} | recusado{erro}
//	porteiro -> backend   (pipe de controle sorteado, so SYSTEM):                            config{...}  ->  pronto | erro{erro}
//	programa <-> backend  (pipe do programa, SYSTEM + usuario): iniciar, aviso, confirmar_codigo, ... (cliente.go e servidor.go)
//
// Formato: uma mensagem JSON por linha, no maximo TamanhoMaxLinha bytes (com o \n). Pedidos que esperam resposta levam um "id"; a resposta
// (tipo "resp") repete o id. Nada de pixel, senha em log, ticket em log: este pacote nem registra nada.
package backend

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
)

// Versao do protocolo.
const Versao = 1

// TamanhoMaxLinha limita uma mensagem inteira, com o \n final (mesmo limite do canal do acesso permanente).
const TamanhoMaxLinha = 8 << 10

// Tipos de mensagem.
const (
	// Abertura com o porteiro e com o backend.
	TOla      = "ola"      // programa -> porteiro: carga = ajudante.Ola (pedido assinado)
	TPronto   = "pronto"   // porteiro -> programa {pid_backend, pipe}; backend -> porteiro (sem campos)
	TRecusado = "recusado" // porteiro -> programa {erro}
	TConfig   = "config"   // porteiro -> backend {carga, pid_programa, sid, pipe}
	TErro     = "erro"     // backend -> porteiro {erro}
	TIniciar  = "iniciar"  // programa -> backend {sessao, ticket, controle, sem_sup, loja, totp}

	// Backend -> programa.
	TAviso             = "aviso"              // {ativo, controle} -> resp{ok} (ok so depois de a janela existir)
	TConfirmarCodigo   = "confirmar_codigo"   // {codigo} -> resp{ok}
	TConfirmarControle = "confirmar_controle" // -> resp{ok}
	TFaixaSem          = "faixa_sem"          // {loja} -> resp{ok} (ok so depois de a faixa existir)
	TFaixaFechar       = "faixa_fechar"       //
	TVerificarSenha    = "verificar_senha"    // {s, ct} -> resp{res: ok|errada|bloqueado|falha, r, bloqueou, ate}
	TResultadoSenha    = "resultado_senha"    // {correta}
	TAssinarImpressao  = "assinar_impressao"  // {sessao, imp, car} -> resp{sig}
	TTicket            = "ticket"             // -> resp{ticket}
	TEstado            = "estado"             // {texto}
	TFim               = "fim"                //
	TDadosAbrir        = "dados_abrir"        // o tecnico ganhou o controle: o programa liga copiar, colar e arquivos
	TDadosFechar       = "dados_fechar"       //

	// Nos dois sentidos: um quadro do canal "dados" (agente/dados), repassado sem o backend olhar o conteudo.
	TDados = "dados" // {bin, d: base64}

	// Programa -> backend.
	TEncerrar       = "encerrar"
	TEncerrarEspera = "encerrar_espera" // -> resp{ok}: chegou outro pedido; encerra a sessao SO se ela espera a volta do tecnico
	TVivo           = "vivo"            // a cada 2 s, enviado a partir da thread da interface: sem "vivo" por 6 s o backend encerra a sessao

	// Resposta a um pedido com id (os dois sentidos).
	TResp = "resp"
)

// Resultados possiveis de verificar_senha.
const (
	ResOk        = "ok"
	ResErrada    = "errada"
	ResBloqueado = "bloqueado"
	ResFalha     = "falha"
)

// Msg e a mensagem unica (uma por linha JSON); cada tipo usa so os seus campos.
type Msg struct {
	V  int    `json:"v"`
	T  string `json:"t"`
	ID uint64 `json:"id,omitempty"`

	// ola / config
	Carga       json.RawMessage `json:"carga,omitempty"`
	PidPrograma uint32          `json:"pid_programa,omitempty"`
	Sid         string          `json:"sid,omitempty"`
	// pronto / config: nome do pipe (do programa, em config e em pronto)
	Pipe       string `json:"pipe,omitempty"`
	PidBackend uint32 `json:"pid_backend,omitempty"`

	// iniciar
	Sessao   string `json:"sessao,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
	SemSup   bool   `json:"sem_sup,omitempty"`
	Loja     string `json:"loja,omitempty"`
	TOTP     bool   `json:"totp,omitempty"`
	Controle bool   `json:"controle,omitempty"`

	// aviso
	Ativo bool `json:"ativo,omitempty"`

	// confirmar_codigo
	Codigo string `json:"codigo,omitempty"`

	// verificar_senha (S e CT sao a senha e o codigo do autenticador do tecnico: nunca vao a log)
	S  string `json:"s,omitempty"`
	CT string `json:"ct,omitempty"`

	// resultado_senha
	Correta bool `json:"correta,omitempty"`

	// assinar_impressao
	Imp string `json:"imp,omitempty"`
	Car int64  `json:"car,omitempty"`

	// estado
	Texto string `json:"texto,omitempty"`

	// resp
	Ok       bool   `json:"ok,omitempty"`
	Res      string `json:"res,omitempty"`
	R        int    `json:"r,omitempty"`
	Bloqueou bool   `json:"bloqueou,omitempty"`
	Ate      int64  `json:"ate,omitempty"`
	Sig      string `json:"sig,omitempty"`

	// dados
	Bin bool   `json:"bin,omitempty"`
	D   string `json:"d,omitempty"`

	// recusado / erro / resp com falha
	Erro string `json:"erro,omitempty"`
}

var (
	ErrLinhaGrande   = errors.New("mensagem do canal do backend grande demais")
	ErrVersao        = errors.New("versao do canal do backend desconhecida")
	ErrTipo          = errors.New("tipo de mensagem do backend desconhecido")
	ErrCampo         = errors.New("mensagem do backend com campo invalido")
	ErrIDInexistente = errors.New("resposta a um pedido que nao existe")
)

var (
	reNomePipe = regexp.MustCompile(`^reipair-remoto-[0-9a-f]{32}$`)
	reSID      = regexp.MustCompile(`^S-1-[0-9]{1,2}(-[0-9]{1,10}){1,8}$`)
)

const (
	maxTicket = 4 << 10
	maxCarga  = 6 << 10
	maxTexto  = 400
	maxDados  = 6 << 10 // base64 do maior quadro (4 KiB e o id)
)

// tiposConhecidos: o que Decodificar aceita. Quem usa decide a direcao (por exemplo, o servidor do programa ignora "ola").
var tiposConhecidos = map[string]bool{
	TOla: true, TPronto: true, TRecusado: true, TConfig: true, TErro: true, TIniciar: true,
	TAviso: true, TConfirmarCodigo: true, TConfirmarControle: true, TFaixaSem: true, TFaixaFechar: true,
	TVerificarSenha: true, TResultadoSenha: true, TAssinarImpressao: true, TTicket: true, TEstado: true, TFim: true,
	TEncerrar: true, TEncerrarEspera: true, TVivo: true, TResp: true, TDadosAbrir: true, TDadosFechar: true, TDados: true,
}

// EhPedido diz se o tipo e um pedido que espera resposta (leva id).
func EhPedido(t string) bool {
	switch t {
	case TConfirmarCodigo, TConfirmarControle, TVerificarSenha, TAssinarImpressao, TTicket, TAviso, TFaixaSem, TEncerrarEspera:
		return true
	}
	return false
}

func temControle(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// Validar confere a forma da mensagem (tipo, tamanhos, caracteres de controle, nomes de pipe e SID). Nao confere permissao: isso e de quem recebe.
func (m Msg) Validar() error {
	if m.V != Versao {
		return ErrVersao
	}
	if !tiposConhecidos[m.T] {
		return fmt.Errorf("%w: %q", ErrTipo, limitar(m.T))
	}
	// Texto livre nunca leva caractere de controle. S e CT (senha e codigo do tecnico) so nao podem ter NUL: e a senha de uma pessoa.
	for _, s := range []string{m.Sessao, m.Loja, m.Codigo, m.Imp, m.Texto, m.Erro, m.Res, m.Sig, m.Ticket, m.Sid, m.Pipe} {
		if temControle(s) {
			return fmt.Errorf("%w: caractere de controle", ErrCampo)
		}
	}
	if strings.ContainsRune(m.S, 0) || strings.ContainsRune(m.CT, 0) {
		return fmt.Errorf("%w: NUL na senha", ErrCampo)
	}
	switch {
	case len(m.Ticket) > maxTicket, len(m.Carga) > maxCarga, len(m.Sessao) > 64, len(m.Loja) > 120, len(m.Codigo) > 32,
		len(m.Imp) > 200, len(m.Texto) > maxTexto, len(m.Erro) > maxTexto, len(m.Sig) > 512, len(m.S) > 512, len(m.CT) > 64, len(m.Res) > 16, len(m.D) > maxDados:
		return fmt.Errorf("%w: tamanho", ErrCampo)
	case m.Pipe != "" && !reNomePipe.MatchString(m.Pipe):
		return fmt.Errorf("%w: nome de pipe", ErrCampo)
	case m.Sid != "" && !reSID.MatchString(m.Sid):
		return fmt.Errorf("%w: SID", ErrCampo)
	}
	switch m.T {
	case TOla:
		if len(m.Carga) == 0 {
			return fmt.Errorf("%w: ola sem pedido", ErrCampo)
		}
	case TConfig:
		if len(m.Carga) == 0 || m.PidPrograma == 0 || m.Sid == "" || m.Pipe == "" {
			return fmt.Errorf("%w: config incompleta", ErrCampo)
		}
	case TRecusado, TErro:
		if m.Erro == "" {
			return fmt.Errorf("%w: sem motivo", ErrCampo)
		}
	case TIniciar:
		if m.Sessao == "" || m.Ticket == "" {
			return fmt.Errorf("%w: iniciar sem sessao ou ticket", ErrCampo)
		}
	case TConfirmarCodigo:
		if m.Codigo == "" || m.ID == 0 {
			return fmt.Errorf("%w: confirmar_codigo", ErrCampo)
		}
	case TConfirmarControle, TVerificarSenha, TAssinarImpressao, TTicket, TAviso, TEncerrarEspera:
		if m.ID == 0 {
			return fmt.Errorf("%w: pedido sem id", ErrCampo)
		}
		if m.T == TAssinarImpressao && (m.Sessao == "" || m.Imp == "" || m.Car <= 0) {
			return fmt.Errorf("%w: assinar_impressao", ErrCampo)
		}
	case TFaixaSem:
		if m.Loja == "" || m.ID == 0 {
			return fmt.Errorf("%w: faixa_sem sem loja ou sem id", ErrCampo)
		}
	case TDados:
		if m.D == "" {
			return fmt.Errorf("%w: dados vazio", ErrCampo)
		}
	case TResp:
		if m.ID == 0 {
			return fmt.Errorf("%w: resposta sem id", ErrCampo)
		}
	}
	return nil
}

func limitar(s string) string {
	if len(s) > 24 {
		return s[:24] + "..."
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, s)
}

// Codificar valida e serializa uma mensagem (com o \n final). Recusa o que passaria do limite: quem envia nunca gera linha que o outro lado recusaria.
func Codificar(m Msg) ([]byte, error) {
	m.V = Versao
	if err := m.Validar(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(b)+1 > TamanhoMaxLinha {
		return nil, ErrLinhaGrande
	}
	return append(b, '\n'), nil
}

// Escrever codifica e escreve UMA linha (uma unica chamada Write, para nao misturar com outra escrita; quem escreve de varias goroutines serializa).
func Escrever(w io.Writer, m Msg) error {
	b, err := Codificar(m)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Decodificar le uma linha ja separada e valida.
func Decodificar(linha []byte) (Msg, error) {
	var m Msg
	if len(linha) > TamanhoMaxLinha {
		return m, ErrLinhaGrande
	}
	if err := json.Unmarshal(linha, &m); err != nil {
		return Msg{}, fmt.Errorf("mensagem do backend ilegivel: %w", err)
	}
	if err := m.Validar(); err != nil {
		return Msg{}, err
	}
	return m, nil
}

// Leitor le linhas de um io.Reader com o limite do protocolo (uma linha maior que o limite derruba a leitura: nao ha como se ressincronizar).
type Leitor struct{ r *bufio.Reader }

// NovoLeitor cria o leitor.
func NovoLeitor(r io.Reader) *Leitor { return &Leitor{r: bufio.NewReaderSize(r, TamanhoMaxLinha)} }

// Ler devolve a proxima mensagem. io.EOF so quando o outro lado fechou sem deixar linha pela metade.
func (l *Leitor) Ler() (Msg, error) {
	linha, err := l.r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return Msg{}, ErrLinhaGrande
	}
	if err != nil {
		if errors.Is(err, io.EOF) && len(linha) > 0 {
			return Msg{}, io.ErrUnexpectedEOF
		}
		return Msg{}, err
	}
	return Decodificar(linha)
}

// Ids sorteia ids crescentes (1, 2, 3...) para os pedidos de um lado da conversa.
type Ids struct {
	mu sync.Mutex
	n  uint64
}

// Proximo devolve o id seguinte (nunca 0).
func (i *Ids) Proximo() uint64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	return i.n
}

// Pendentes guarda os pedidos que esperam resposta. Cada id so recebe UMA resposta; resposta a id que nao existe (ou ja respondido) e erro.
type Pendentes struct {
	mu      sync.Mutex
	ids     Ids
	espera  map[uint64]chan Msg
	fechado bool
}

// Novo registra um pedido e devolve o id e o canal onde a resposta chega. Com os pedidos ja encerrados (Encerrar) devolve ok=false.
func (p *Pendentes) Novo() (id uint64, resp <-chan Msg, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fechado {
		return 0, nil, false
	}
	if p.espera == nil {
		p.espera = map[uint64]chan Msg{}
	}
	id = p.ids.Proximo()
	c := make(chan Msg, 1)
	p.espera[id] = c
	return id, c, true
}

// Entregar leva a resposta a quem espera. ErrIDInexistente se ninguem espera esse id.
func (p *Pendentes) Entregar(m Msg) error {
	p.mu.Lock()
	c, ok := p.espera[m.ID]
	delete(p.espera, m.ID)
	p.mu.Unlock()
	if !ok {
		return ErrIDInexistente
	}
	c <- m // buffer 1 e uma unica entrega por id: nunca bloqueia
	return nil
}

// Cancelar desiste de um pedido (prazo estourado): a resposta que chegar depois vira ErrIDInexistente.
func (p *Pendentes) Cancelar(id uint64) {
	p.mu.Lock()
	delete(p.espera, id)
	p.mu.Unlock()
}

// Encerrar recusa pedidos novos e solta todos os que esperam (os canais ficam sem resposta: quem espera tambem olha o fim da conexao).
func (p *Pendentes) Encerrar() {
	p.mu.Lock()
	p.fechado = true
	p.espera = nil
	p.mu.Unlock()
}
