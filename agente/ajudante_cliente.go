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
	rw      io.ReadWriteCloser
	wmu     sync.Mutex
	ok      atomic.Bool
	pausada atomic.Bool // o ajudante diz que a injecao esta pausada (sessao bloqueada em sessao com aceite do dono)
	fim     sync.Once
	// Respostas do ajudante a pedidos (TQuadro, TSemQuadro, TErro) chegam por resp: um unico leitor (leitor) separa os TAviso espontaneos, que podem chegar
	// a qualquer hora (inclusive quando a captura local esta ativa e ninguem pede quadros). Nulos = conexao montada sem leitor (so em testes).
	resp    chan quadroAju
	fechado chan struct{}
	// recusouAte (UnixNano): o ajudante avisou que a janela em primeiro plano nao e dele (nao elevada); ate la a entrada volta ao SendInput local.
	recusouAte atomic.Int64
	avisos     atomic.Int32 // quantos TAviso chegaram (diagnostico e testes)
}

type quadroAju struct {
	tipo  byte
	carga []byte
}

// duracaoRecusaAjudante e quanto tempo o programa volta ao SendInput local depois de um TAviso de janela nao elevada (variavel so para os testes).
var duracaoRecusaAjudante = 2 * time.Second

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
	carga, err := json.Marshal(ajudante.Ola{Pedido: ped, Avisos: true})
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
	c.resp = make(chan quadroAju, 4)
	c.fechado = make(chan struct{})
	c.ok.Store(true)
	go c.leitor()
	return c, nil
}

// leitor e o UNICO leitor da conexao depois do OlaOk: avisos viram estado; o resto e entregue a quem espera a resposta (proxima). Erro de leitura derruba a conexao.
func (c *clienteAjudante) leitor() {
	for {
		tipo, carga, err := ajudante.LerDoAjudante(c.rw)
		if err != nil {
			c.Fechar()
			return
		}
		if tipo == ajudante.TAviso {
			c.avisos.Add(1)
			if len(carga) > 0 && carga[0] == ajudante.AvisoJanelaNaoElevada {
				c.recusouAte.Store(time.Now().Add(duracaoRecusaAjudante).UnixNano())
			}
			continue // aviso desconhecido: ignorado
		}
		select {
		case c.resp <- quadroAju{tipo, carga}:
		case <-c.fechado:
			return
		}
	}
}

// proxima espera a resposta do ajudante a um pedido.
func (c *clienteAjudante) proxima() (byte, []byte, error) {
	if c.resp == nil { // conexao sem leitor (testes antigos): leitura direta
		return ajudante.LerDoAjudante(c.rw)
	}
	select {
	case q := <-c.resp:
		return q.tipo, q.carga, nil
	case <-c.fechado:
		return 0, nil, errAjudanteIndisponivel
	}
}

// Recusando diz se o ajudante avisou ha pouco que nao atende a janela em primeiro plano (a entrada deve ir ao SendInput local).
func (c *clienteAjudante) Recusando() bool {
	return c != nil && time.Now().UnixNano() < c.recusouAte.Load()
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
		if c.fechado != nil {
			close(c.fechado)
		}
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
	tipo, carga, err := a.c.proxima()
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
//
// Alem da tela segura, a entrada tambem vai ao ajudante quando o desktop e o comum E a janela em primeiro plano e de um processo de integridade maior que a
// do programa (UIPI: o SendInput local nao a alcanca). Quem autoriza de verdade e o ajudante, que refaz a conferencia (regra A2 mudada: ver ajudante/elevacao.go).
func (r *injetorRoteado) destino() *clienteAjudante {
	if !r.seg.entradaLiberada.Load() {
		return nil
	}
	if c := r.seg.clienteAtivo(); c.Vivo() {
		return c
	}
	return r.seg.clienteParaJanelaElevada()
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
	if !baixo {
		r.soltarTambemNoAjudante(ajudante.Injecao{Op: ajudante.OpBotao, Botao: b, Baixo: false})
	}
}

// soltarTambemNoAjudante: o "apertar" foi LOCAL, mas se agora a janela em primeiro plano e elevada (ex.: Alt+Tab para o PowerShell elevado com o Alt apertado),
// o SendInput local nao a alcanca e o Alt ficaria preso nela. O "soltar" tambem vai ao ajudante (consulta SEM cache; so com entrada liberada, fonte local e
// ajudante vivo). O ajudante confere a janela de novo e descarta o que nao for dele; um soltar a mais e inofensivo.
func (r *injetorRoteado) soltarTambemNoAjudante(i ajudante.Injecao) {
	if c := r.seg.clienteElevadoSemCache(); c != nil {
		c.injetar(i)
	}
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
	if !baixo {
		r.soltarTambemNoAjudante(ajudante.Injecao{Op: ajudante.OpTecla, Scan: t.Scan, Estendida: t.Estendida, Baixo: false})
	}
}

var _ entrada.Injetor = (*injetorRoteado)(nil)

// seguidorDesktop liga a maquina de estados (ajudante.Maquina) ao laco de captura: observa o desktop de entrada, decide a fonte e avisa o tecnico.
type seguidorDesktop struct {
	observar func() ajudante.Desktop // desktop de entrada agora (Windows: OpenInputDesktop)
	conexao  atomic.Pointer[clienteAjudante]
	// entradaLiberada: o despachante da sessao foi ligado. Antes disso nada da entrada vai ao ajudante.
	entradaLiberada atomic.Bool
	encerrado       atomic.Bool // a sessao acabou: conexao nova com o ajudante e fechada na hora (sem conexao orfa)
	// elevada diz se a janela em primeiro plano e de integridade maior que a do programa (Windows: janelaElevadaParaOPrograma). Nulo = nunca.
	elevada func() bool
	agora   func() time.Time
	muElev  sync.Mutex
	elevAte time.Time // o valor em cache vale ate aqui
	elevVal bool
	usaAju  bool // ultimo roteamento logado: true = ajudante por janela de administrador
	// sistema: este e o seguidor do BACKEND SYSTEM (0.7). Nao ha ajudante: o proprio backend alcanca a tela segura, entao a maquina recebe AjudanteOK=true
	// e a "injecao pausada" vem de bloqueada (sessao com aceite do dono e tela bloqueada) em vez da conexao com o ajudante.
	sistema   bool
	bloqueada func() bool
	aviso     func(est string) // manda "tela_segura" ao tecnico (protegido por mu); nulo = ninguem a avisar
	log       func(string, ...any)

	mu        sync.Mutex
	m         ajudante.Maquina
	fonteAtiv atomic.Int32
	ultimoEst string
	falhas    int
}

func novoSeguidor(observar func() ajudante.Desktop, aviso func(string)) *seguidorDesktop {
	return &seguidorDesktop{observar: observar, aviso: aviso, log: log.Printf, agora: time.Now}
}

// novoSeguidorSistema e o seguidor do backend SYSTEM: so avisa o tecnico (tela_segura) e decide a fonte; quem captura e injeta e o proprio backend.
// bloqueada diz se a injecao esta pausada (sessao com aceite do dono e tela bloqueada): o tecnico recebe "seguro_bloqueado" em vez de ver o mouse parado.
func novoSeguidorSistema(observar func() ajudante.Desktop, bloqueada func() bool) *seguidorDesktop {
	s := novoSeguidor(observar, nil)
	s.sistema, s.bloqueada = true, bloqueada
	return s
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

// validadeElevada e o tempo em que a resposta "a janela em primeiro plano e elevada?" fica em cache (barato: a entrada chega dezenas de vezes por segundo).
var validadeElevada = 200 * time.Millisecond

// clienteParaJanelaElevada devolve a conexao do ajudante quando a area e a comum (fonte local), ha ajudante vivo e a janela em primeiro plano e de
// integridade maior que a do programa. Registra UMA vez a cada troca de rota.
func (s *seguidorDesktop) clienteParaJanelaElevada() *clienteAjudante {
	if s == nil || s.elevada == nil || ajudante.Fonte(s.fonteAtiv.Load()) != ajudante.FonteLocal {
		return nil
	}
	c := s.conexao.Load()
	if !c.Vivo() {
		return nil
	}
	if c.Recusando() { // o ajudante avisou que a janela nao e dele (ex.: de outro usuario): SendInput local por um tempo
		return nil
	}
	s.muElev.Lock()
	agora := time.Now
	if s.agora != nil {
		agora = s.agora
	}
	if t := agora(); !t.Before(s.elevAte) {
		s.elevVal = s.elevada()
		s.elevAte = t.Add(validadeElevada)
	}
	elev := s.elevVal
	if elev != s.usaAju {
		s.usaAju = elev
		if s.log != nil {
			if elev {
				s.log("entrada: janela de administrador em primeiro plano, usando o ajudante")
			} else {
				s.log("entrada: de volta ao SendInput local")
			}
		}
	}
	s.muElev.Unlock()
	if elev {
		return c
	}
	return nil
}

// clienteElevadoSemCache e como clienteParaJanelaElevada, mas consulta a janela AGORA (sem o cache de 200 ms) e exige a entrada liberada. Usado so para o
// "soltar" de teclas/botoes apertados localmente.
func (s *seguidorDesktop) clienteElevadoSemCache() *clienteAjudante {
	if s == nil || s.elevada == nil || !s.entradaLiberada.Load() || ajudante.Fonte(s.fonteAtiv.Load()) != ajudante.FonteLocal {
		return nil
	}
	c := s.conexao.Load()
	if !c.Vivo() || c.Recusando() || !s.elevada() {
		return nil
	}
	return c
}

// Passo faz uma observacao e devolve a decisao; avisa o tecnico quando o estado muda.
func (s *seguidorDesktop) Passo() ajudante.Decisao {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.m.Passo(ajudante.Observacao{Desktop: s.observar(), AjudanteOK: s.sistema || s.conexao.Load().Vivo(), FalhasLocal: s.falhas})
	s.fonteAtiv.Store(int32(d.Fonte))
	if d.Fonte == ajudante.FonteAjudante && (s.conexao.Load().Pausada() || s.sistema && s.bloqueada != nil && s.bloqueada()) {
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
