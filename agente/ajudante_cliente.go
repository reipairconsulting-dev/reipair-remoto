package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Lado do PROGRAMA (sessao do usuario) da conversa com o ajudante do servico. O programa continua dono da identidade, da presenca, do consentimento
// e da sessao WebRTC; o ajudante so entrega pixels da tela segura e injeta a entrada nela, e so depois de reconferir o pedido assinado (ajudante/autorizacao.go).

var errAjudanteIndisponivel = errors.New("ajudante da tela segura indisponivel")

// clienteAjudante e a conexao autorizada com o ajudante. Escritas serializadas por wmu; leituras so pelo laco de captura (uma por vez).
type clienteAjudante struct {
	rw       io.ReadWriteCloser
	wmu      sync.Mutex
	ok       atomic.Bool
	pausada  atomic.Bool // o ajudante diz que a injecao esta pausada (sessao bloqueada em sessao com aceite do dono)
	fim      sync.Once
}

// prazoOlaOk e quanto o programa espera pela resposta do ajudante ao pedido (variavel so para os testes).
var prazoOlaOk = 5 * time.Second

// conectarAjudante abre a conexao e apresenta o pedido assinado. Qualquer falha devolve erro (o programa segue sem ajudante: "seguro_sem_acesso").
// O programa NAO informa o id do computador: o ajudante usa o que o administrador vinculou ao usuario (ajudante.json).
func conectarAjudante(abrir func() (io.ReadWriteCloser, error), ped servidor.Pedido) (*clienteAjudante, error) {
	rw, err := abrir()
	if err != nil {
		return nil, err
	}
	c := &clienteAjudante{rw: rw}
	carga, err := json.Marshal(ajudante.Ola{Pedido: ped})
	if err == nil {
		err = ajudante.Escrever(rw, ajudante.TOla, carga)
	}
	if err != nil {
		rw.Close()
		return nil, err
	}
	// Prazo para o OlaOk: um ajudante travado nao pode prender o programa para sempre. Fechar o canal solta a leitura pendente.
	prazo := time.AfterFunc(prazoOlaOk, func() { rw.Close() })
	tipo, resp, err := ajudante.LerDoAjudante(rw)
	expirou := !prazo.Stop()
	if err != nil {
		rw.Close()
		if expirou {
			return nil, errors.New("ajudante nao respondeu no prazo")
		}
		return nil, err
	}
	if tipo != ajudante.TOlaOk {
		rw.Close()
		return nil, fmt.Errorf("ajudante recusou: %s", string(resp))
	}
	c.ok.Store(true)
	return c, nil
}

func (c *clienteAjudante) Vivo() bool { return c != nil && c.ok.Load() }

// Pausada diz se o ajudante pausou a injecao (bloqueio da sessao em sessao com aceite do dono).
func (c *clienteAjudante) Pausada() bool { return c.Vivo() && c.pausada.Load() }

// Fechar derruba a conexao (o ajudante volta a esperar; nada continua capturando).
func (c *clienteAjudante) Fechar() {
	if c == nil {
		return
	}
	c.fim.Do(func() {
		c.ok.Store(false)
		_ = c.rw.Close()
	})
}

func (c *clienteAjudante) escrever(tipo byte, carga []byte) error {
	if !c.Vivo() {
		return errAjudanteIndisponivel
	}
	c.wmu.Lock()
	err := ajudante.Escrever(c.rw, tipo, carga)
	c.wmu.Unlock()
	if err != nil {
		c.Fechar()
	}
	return err
}

func (c *clienteAjudante) injetar(i ajudante.Injecao) bool {
	return c.escrever(ajudante.TInjetar, ajudante.CodificarInjecao(i)) == nil
}

// CtrlAltDel pede ao ajudante o SendSAS (depende da politica SoftwareSASGeneration do Windows: A CONFIRMAR). Sem retorno: o ajudante so registra.
func (c *clienteAjudante) CtrlAltDel() bool { return c.escrever(ajudante.TSAS, nil) == nil }

// capturaAjudante e o Capturador da tela segura: cada Capturar pede UM quadro ao ajudante (que anexa a thread dele ao desktop certo e captura).
type capturaAjudante struct {
	c      *clienteAjudante
	b      image.Rectangle
	ultimo []byte
	temQ   bool
}

func novaCapturaAjudante(c *clienteAjudante, b image.Rectangle) Capturador {
	return &capturaAjudante{c: c, b: b}
}

func (a *capturaAjudante) Capturar(espera int) ([]byte, int, bool, bool, error) {
	// Espera curta: o canal e de uma so via de captura e a entrada nao pode esperar muito pelo quadro.
	e := int32(min(max(espera, 0), 40))
	pq := ajudante.PedidoQuadro{X: int32(a.b.Min.X), Y: int32(a.b.Min.Y), L: int32(a.b.Dx()), A: int32(a.b.Dy()), EsperaMs: e}
	if err := a.c.escrever(ajudante.TCapturar, pq.Bytes()); err != nil {
		return nil, 0, false, false, fmt.Errorf("%w: %v", errRecriarCaptura, err)
	}
	tipo, carga, err := ajudante.LerDoAjudante(a.c.rw)
	if err != nil {
		a.c.Fechar()
		return nil, 0, false, false, fmt.Errorf("%w: ajudante caiu: %v", errRecriarCaptura, err)
	}
	switch tipo {
	case ajudante.TSemQuadro:
		a.c.pausada.Store(len(carga) > 0 && carga[0]&ajudante.FlagInjecaoPausada != 0)
		if a.temQ {
			return a.ultimo, a.b.Dx() * 4, true, false, nil
		}
		return nil, 0, false, false, errSemQuadro
	case ajudante.TQuadro:
		h, pix, err := ajudante.DecodificarQuadro(carga)
		if err != nil {
			a.c.Fechar()
			return nil, 0, false, false, fmt.Errorf("%w: %v", errRecriarCaptura, err)
		}
		if int(h.L) != a.b.Dx() || int(h.A) != a.b.Dy() {
			return nil, 0, false, false, fmt.Errorf("%w: tamanho do quadro do ajudante mudou", errRecriarCaptura)
		}
		a.c.pausada.Store(h.Flags&ajudante.FlagInjecaoPausada != 0)
		a.ultimo, a.temQ = pix, true
		return pix, a.b.Dx() * 4, true, h.Mudou, nil
	case ajudante.TErro:
		// Falha pontual de captura no ajudante (ex.: area em transicao): o laco repete; muitas seguidas recriam.
		return nil, 0, false, false, errors.New("ajudante: " + string(carga))
	}
	a.c.Fechar()
	return nil, 0, false, false, fmt.Errorf("%w: resposta inesperada do ajudante", errRecriarCaptura)
}

func (a *capturaAjudante) Fechar() {} // a conexao e da sessao, nao do capturador

// injetorRoteado manda a entrada ao ajudante enquanto a tela segura e a fonte, e ao SendInput local no resto do tempo. Teclas e botoes apertados
// seguem para o MESMO destino ate serem soltos (senao uma tecla apertada na tela segura ficaria presa quando a tela voltasse ao normal).
type injetorRoteado struct {
	local entrada.Injetor
	seg   *seguidorDesktop

	mu     sync.Mutex
	teclas map[uint32]*clienteAjudante // chave: scan | estendida<<16 ; valor: o ajudante que recebeu o "apertou" (nulo = SendInput local)
	botoes map[int]*clienteAjudante
}

func novoInjetorRoteado(local entrada.Injetor, seg *seguidorDesktop) *injetorRoteado {
	return &injetorRoteado{local: local, seg: seg, teclas: map[uint32]*clienteAjudante{}, botoes: map[int]*clienteAjudante{}}
}

// destino so devolve o ajudante com o despachante LIBERADO (o dono ja respondeu Sim ao controle, ou a senha foi aceita): ate la nenhuma entrada vai a ele.
func (r *injetorRoteado) destino() *clienteAjudante {
	if !r.seg.entradaLiberada.Load() {
		return nil
	}
	if c := r.seg.clienteAtivo(); c.Vivo() {
		return c
	}
	return nil
}

func (r *injetorRoteado) MoverAbsoluto(ax, ay int32) {
	if c := r.destino(); c != nil {
		c.injetar(ajudante.Injecao{Op: ajudante.OpMover, AX: ax, AY: ay})
		return
	}
	r.local.MoverAbsoluto(ax, ay)
}

func (r *injetorRoteado) BotaoMouse(b int, baixo bool) {
	r.mu.Lock()
	var c *clienteAjudante
	if baixo {
		c = r.destino()
		r.botoes[b] = c
	} else {
		c = r.botoes[b] // o "soltar" vai para onde o "apertar" foi (se esse ajudante morreu, o soltar e descartado: nada fica preso)
		delete(r.botoes, b)
	}
	r.mu.Unlock()
	if c != nil {
		c.injetar(ajudante.Injecao{Op: ajudante.OpBotao, Botao: b, Baixo: baixo})
		return
	}
	r.local.BotaoMouse(b, baixo)
}

func (r *injetorRoteado) Rolar(horizontal bool, delta int32) {
	if c := r.destino(); c != nil {
		c.injetar(ajudante.Injecao{Op: ajudante.OpRolar, Horizontal: horizontal, Delta: delta})
		return
	}
	r.local.Rolar(horizontal, delta)
}

func (r *injetorRoteado) Tecla(t protocolo.Tecla, baixo bool) {
	k := uint32(t.Scan)
	if t.Estendida {
		k |= 1 << 16
	}
	r.mu.Lock()
	var c *clienteAjudante
	if baixo {
		c = r.destino()
		r.teclas[k] = c
	} else {
		c = r.teclas[k]
		delete(r.teclas, k)
	}
	r.mu.Unlock()
	if c != nil {
		c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: t.Scan, Estendida: t.Estendida, Baixo: baixo})
		return
	}
	r.local.Tecla(t, baixo)
}

var _ entrada.Injetor = (*injetorRoteado)(nil)

// seguidorDesktop liga a maquina de estados (ajudante.Maquina) ao laco de captura: observa o desktop de entrada, decide a fonte e avisa o tecnico.
type seguidorDesktop struct {
	observar func() ajudante.Desktop // desktop de entrada agora (Windows: OpenInputDesktop)
	conexao  atomic.Pointer[clienteAjudante]
	// entradaLiberada: o despachante da sessao foi ligado. Antes disso nada da entrada vai ao ajudante.
	entradaLiberada atomic.Bool
	encerrado       atomic.Bool // a sessao acabou: conexao nova com o ajudante e fechada na hora (sem conexao orfa)
	aviso    func(est string) // manda "tela_segura" ao tecnico (protegido por mu); nulo = ninguem a avisar
	log      func(string, ...any)

	mu        sync.Mutex
	m         ajudante.Maquina
	fonteAtiv atomic.Int32
	ultimoEst string
	falhas    int
}

func novoSeguidor(observar func() ajudante.Desktop, aviso func(string)) *seguidorDesktop {
	return &seguidorDesktop{observar: observar, aviso: aviso, log: log.Printf}
}

// DefinirAviso troca o destino dos avisos ao tecnico (a sessao liga quando o DataChannel abre).
func (s *seguidorDesktop) DefinirAviso(f func(string)) {
	s.mu.Lock()
	s.aviso = f
	s.mu.Unlock()
}

// DefinirAjudante liga (ou, com nil, desliga) a conexao com o ajudante desta sessao. Depois de Encerrar, uma conexao nova e FECHADA e nao e guardada:
// o ajudante nunca sobrevive a sessao. Devolve se a conexao ficou ativa.
func (s *seguidorDesktop) DefinirAjudante(c *clienteAjudante) bool {
	if c != nil && s.encerrado.Load() {
		c.Fechar()
		return false
	}
	if old := s.conexao.Swap(c); old != nil && old != c {
		old.Fechar()
	}
	if c != nil && s.encerrado.Load() { // Encerrar rodou entre o teste e o Swap
		s.conexao.CompareAndSwap(c, nil)
		c.Fechar()
		return false
	}
	return true
}

// Encerrar marca o fim da sessao: fecha a conexao atual e recusa qualquer outra daqui em diante (A5).
func (s *seguidorDesktop) Encerrar() {
	s.encerrado.Store(true)
	s.entradaLiberada.Store(false)
	s.DefinirAjudante(nil)
}

// LiberarEntrada e chamado quando o despachante de mouse e teclado foi ligado.
func (s *seguidorDesktop) LiberarEntrada() { s.entradaLiberada.Store(true) }

// clienteAtivo devolve a conexao SO enquanto a tela segura e a fonte (senao a entrada vai ao SendInput local).
func (s *seguidorDesktop) clienteAtivo() *clienteAjudante {
	if s == nil || ajudante.Fonte(s.fonteAtiv.Load()) != ajudante.FonteAjudante {
		return nil
	}
	return s.conexao.Load()
}

// Passo faz uma observacao e devolve a decisao; avisa o tecnico quando o estado muda.
func (s *seguidorDesktop) Passo() ajudante.Decisao {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.m.Passo(ajudante.Observacao{Desktop: s.observar(), AjudanteOK: s.conexao.Load().Vivo(), FalhasLocal: s.falhas})
	s.fonteAtiv.Store(int32(d.Fonte))
	if d.Fonte == ajudante.FonteAjudante && s.conexao.Load().Pausada() {
		d.Aviso = protocolo.EstSeguroBloqueado // injecao pausada pelo bloqueio da sessao: o tecnico precisa saber por que o mouse nao responde
	}
	if d.Aviso != s.ultimoEst {
		primeiroNormal := s.ultimoEst == "" && d.Aviso == protocolo.EstNormal // estado inicial: nada a avisar
		s.ultimoEst = d.Aviso
		if primeiroNormal {
			return d
		}
		if s.log != nil {
			s.log("tela segura: fonte=%s aviso=%s", d.Fonte, d.Aviso)
		}
		if s.aviso != nil {
			s.aviso(d.Aviso)
		}
	}
	return d
}

// RegistrarFalhaLocal / RegistrarSucessoLocal alimentam o aviso "captura_falhando" (area comum, mas a captura falha em sequencia).
func (s *seguidorDesktop) RegistrarFalhaLocal() { s.mu.Lock(); s.falhas++; s.mu.Unlock() }
func (s *seguidorDesktop) RegistrarSucessoLocal() {
	s.mu.Lock()
	s.falhas = 0
	s.mu.Unlock()
}

// Reenviar manda de novo o estado atual (um tecnico que entrou agora ainda nao o conhece).
func (s *seguidorDesktop) Reenviar() {
	s.mu.Lock()
	est, f := s.ultimoEst, s.aviso
	s.mu.Unlock()
	if est != "" && f != nil {
		f(est)
	}
}

// Capturador devolve o capturador da decisao (nulo para FonteNenhuma: nada a capturar).
func (s *seguidorDesktop) CapturadorAjudante(b image.Rectangle) Capturador {
	return novaCapturaAjudante(s.conexao.Load(), b)
}

const intervaloObservacao = 100 * time.Millisecond
