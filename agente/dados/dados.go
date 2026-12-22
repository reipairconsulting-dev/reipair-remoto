// Package dados leva texto da area de transferencia e arquivos entre o tecnico e o computador, pelo DataChannel "dados" (0.8.0).
//
// Regra pura: nada de WebRTC, pipe ou Windows aqui. Quem usa entrega cada quadro recebido a Receber e fornece a funcao que envia. Na sessao com backend
// SYSTEM este codigo roda no PROGRAMA (o usuario do computador), nunca no backend: arquivos e area de transferencia sao sempre os do usuario.
//
// Quadros de texto (JSON): ola, ini, ac, fim, ok, erro, cancelar, pedir_texto, pedir_arquivos.
// Quadros binarios: 4 bytes do id da transferencia (big endian) e ate BlocoMax bytes de conteudo.
// Fluxo: quem envia para quando ha Janela blocos sem confirmacao ("ac"), entao nenhuma fila no caminho cresce sem limite.
package dados

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	Canal       = "dados"
	Versao      = 1
	BlocoMax    = 4 << 10 // cabe numa linha do pipe do backend (8 KiB) depois do base64
	Janela      = 256     // blocos sem confirmacao (1 MiB)
	ConfirmarA  = 32      // confirma a cada tantos blocos
	TextoMax    = 1 << 20
	ArquivoMax  = 500 << 20
	ArquivosMax = 50 // por pedido
	controleMax = 4 << 10
	sufixoParte = ".reipair-parte"
)

// Area e a area de transferencia do usuario.
type Area interface {
	LerTexto() (string, error)
	EscreverTexto(string) error
	// LerArquivos devolve os caminhos copiados no Explorador (Ctrl+C num arquivo).
	LerArquivos() ([]string, error)
	// DefinirArquivos poe arquivos na area de transferencia, para o tecnico colar (Ctrl+V) onde quiser.
	DefinirArquivos([]string) error
}

// ErrProtegido: o conteudo foi marcado como sigiloso por quem copiou (gerenciador de senhas): nunca sai do computador.
var ErrProtegido = errors.New("conteudo protegido")

type msg struct {
	V    int    `json:"v"`
	T    string `json:"t"`
	ID   uint32 `json:"id,omitempty"`
	Tipo string `json:"tipo,omitempty"` // texto | arquivo
	Nome string `json:"nome,omitempty"`
	Tam  int64  `json:"tam,omitempty"`
	N    int    `json:"n,omitempty"` // ac: blocos recebidos ate aqui
	M    string `json:"m,omitempty"` // erro: codigo
}

// Config do Gerente.
type Config struct {
	Area Area
	// Pasta onde os arquivos recebidos ficam (Downloads do usuario).
	Pasta func() (string, error)
	// Enviar manda um quadro. Chamada por varias goroutines: quem fornece serializa.
	Enviar func(binario bool, quadro []byte) error
	// MarcarInternet marca o arquivo recebido como vindo da internet (o Windows confere antes de abrir). Nulo = nada.
	MarcarInternet func(caminho string) error
	Registrar      func(formato string, a ...any)
}

type entrada struct {
	id    uint32
	tipo  string
	nome  string
	tam   int64
	lido  int64
	n     int
	texto []byte
	f     *os.File
	parte string
}

type saida struct {
	ac   int
	sem  *sync.Cond
	para bool
}

// Gerente cuida das transferencias de uma sessao. Uma entrada e uma saida por vez.
type Gerente struct {
	c       Config
	mu      sync.Mutex
	fechado bool
	ent     *entrada
	sai     map[uint32]*saida
	ocupado bool // ja ha um envio (pedir_texto/pedir_arquivos) em andamento
	prox    uint32
	wg      sync.WaitGroup
}

func Novo(c Config) *Gerente {
	if c.Registrar == nil {
		c.Registrar = func(string, ...any) {}
	}
	// Ids do computador sao pares; os do tecnico, impares: nunca se confundem.
	return &Gerente{c: c, sai: map[uint32]*saida{}, prox: 2}
}

// Ola diz ao tecnico que este programa sabe copiar, colar e transferir arquivos.
func (g *Gerente) Ola() { g.msg(msg{T: "ola"}) }

func (g *Gerente) msg(m msg) error {
	m.V = Versao
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return g.c.Enviar(false, b)
}

func (g *Gerente) erro(id uint32, codigo string) { _ = g.msg(msg{T: "erro", ID: id, M: codigo}) }

// Receber trata um quadro do tecnico. Quadro invalido e descartado; nunca derruba a sessao.
func (g *Gerente) Receber(binario bool, q []byte) {
	if binario {
		g.bloco(q)
		return
	}
	var m msg
	if len(q) > controleMax || json.Unmarshal(q, &m) != nil || m.V != Versao {
		return
	}
	switch m.T {
	case "ini":
		g.iniciar(m)
	case "fim":
		g.terminar(m.ID)
	case "cancelar":
		g.cancelar(m.ID)
	case "ac":
		g.mu.Lock()
		if s := g.sai[m.ID]; s != nil && m.N > s.ac {
			s.ac = m.N
			s.sem.Broadcast()
		}
		g.mu.Unlock()
	case "erro":
		g.pararSaida(m.ID)
	case "pedir_texto":
		g.emSegundoPlano(g.enviarTexto)
	case "pedir_arquivos":
		g.emSegundoPlano(g.enviarArquivos)
	}
}

func (g *Gerente) emSegundoPlano(f func()) {
	g.mu.Lock()
	if g.fechado || g.ocupado {
		oc := g.ocupado && !g.fechado
		g.mu.Unlock()
		if oc {
			g.erro(0, "ocupado")
		}
		return
	}
	g.ocupado = true
	g.wg.Add(1)
	g.mu.Unlock()
	go func() {
		defer g.wg.Done()
		defer func() {
			g.mu.Lock()
			g.ocupado = false
			g.mu.Unlock()
		}()
		f()
	}()
}

// ---- Tecnico -> computador ----

func (g *Gerente) iniciar(m msg) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fechado {
		return
	}
	if m.ID == 0 || m.ID%2 == 0 || m.Tam < 0 {
		g.erro(m.ID, "invalido")
		return
	}
	if g.ent != nil {
		g.erro(m.ID, "ocupado")
		return
	}
	e := &entrada{id: m.ID, tipo: m.Tipo, tam: m.Tam}
	switch m.Tipo {
	case "texto":
		if m.Tam > TextoMax {
			g.erro(m.ID, "grande")
			return
		}
	case "arquivo":
		if m.Tam > ArquivoMax {
			g.erro(m.ID, "grande")
			return
		}
		e.nome = NomeSeguro(m.Nome)
		pasta, err := g.c.Pasta()
		if err != nil {
			g.erro(m.ID, "pasta")
			return
		}
		f, err := os.CreateTemp(pasta, "~reipair-*"+sufixoParte)
		if err != nil {
			g.erro(m.ID, "gravar")
			return
		}
		e.f, e.parte = f, f.Name()
	default:
		g.erro(m.ID, "invalido")
		return
	}
	g.ent = e
}

func (g *Gerente) bloco(q []byte) {
	if len(q) < 5 || len(q) > 4+BlocoMax {
		return
	}
	id, corpo := binary.BigEndian.Uint32(q), q[4:]
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.ent
	if e == nil || e.id != id {
		return
	}
	if e.lido+int64(len(corpo)) > e.tam { // mais do que foi anunciado
		g.descartar()
		g.erro(id, "invalido")
		return
	}
	if e.f != nil {
		if _, err := e.f.Write(corpo); err != nil {
			g.descartar()
			g.erro(id, "gravar")
			return
		}
	} else {
		e.texto = append(e.texto, corpo...)
	}
	e.lido += int64(len(corpo))
	e.n++
	if e.n%ConfirmarA == 0 {
		_ = g.msg(msg{T: "ac", ID: id, N: e.n})
	}
}

// descartar apaga a entrada em andamento (com g.mu).
func (g *Gerente) descartar() {
	e := g.ent
	g.ent = nil
	if e != nil && e.f != nil {
		_ = e.f.Close()
		_ = os.Remove(e.parte)
	}
}

func (g *Gerente) terminar(id uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.ent
	if e == nil || e.id != id {
		return
	}
	if e.lido != e.tam {
		g.descartar()
		g.erro(id, "incompleto")
		return
	}
	if e.f == nil {
		g.ent = nil
		if !utf8.Valid(e.texto) || g.c.Area.EscreverTexto(string(e.texto)) != nil {
			g.erro(id, "area")
			return
		}
		_ = g.msg(msg{T: "ok", ID: id})
		return
	}
	if err := e.f.Close(); err != nil {
		g.descartar()
		g.erro(id, "gravar")
		return
	}
	destino, err := moverSemSobrescrever(e.parte, filepath.Dir(e.parte), e.nome)
	if err != nil {
		g.descartar()
		g.erro(id, "gravar")
		return
	}
	g.ent = nil
	if g.c.MarcarInternet != nil {
		if err := g.c.MarcarInternet(destino); err != nil {
			g.c.Registrar("dados: arquivo sem a marca de internet: %v", err)
		}
	}
	_ = g.c.Area.DefinirArquivos([]string{destino})
	g.c.Registrar("dados: arquivo recebido do tecnico: %q (%d bytes)", filepath.Base(destino), e.tam)
	_ = g.msg(msg{T: "ok", ID: id, Nome: filepath.Base(destino)})
}

func (g *Gerente) cancelar(id uint32) {
	g.mu.Lock()
	if g.ent != nil && g.ent.id == id {
		g.descartar()
	}
	g.mu.Unlock()
	g.pararSaida(id)
}

func (g *Gerente) pararSaida(id uint32) {
	g.mu.Lock()
	if s := g.sai[id]; s != nil {
		s.para = true
		s.sem.Broadcast()
	}
	g.mu.Unlock()
}

// ---- Computador -> tecnico ----

func (g *Gerente) enviarTexto() {
	t, err := g.c.Area.LerTexto()
	switch {
	case errors.Is(err, ErrProtegido):
		g.erro(0, "protegido")
	case err != nil:
		g.erro(0, "area")
	case t == "":
		g.erro(0, "vazio")
	case len(t) > TextoMax:
		g.erro(0, "grande")
	default:
		_ = g.mandar("texto", "", int64(len(t)), strings.NewReader(t))
	}
}

func (g *Gerente) enviarArquivos() {
	nomes, err := g.c.Area.LerArquivos()
	if err != nil {
		g.erro(0, "area")
		return
	}
	if len(nomes) == 0 {
		g.erro(0, "vazio")
		return
	}
	if len(nomes) > ArquivosMax {
		g.erro(0, "muitos")
		return
	}
	for _, n := range nomes {
		st, err := os.Stat(n)
		if err != nil || !st.Mode().IsRegular() { // pasta, atalho quebrado, dispositivo
			g.erro(0, "pasta_nao")
			continue
		}
		if st.Size() > ArquivoMax {
			g.erro(0, "grande")
			continue
		}
		f, err := os.Open(n)
		if err != nil {
			g.erro(0, "ler")
			continue
		}
		err = g.mandar("arquivo", filepath.Base(n), st.Size(), f)
		_ = f.Close()
		if err != nil {
			g.c.Registrar("dados: envio de %q interrompido: %v", filepath.Base(n), err)
			return
		}
		g.c.Registrar("dados: arquivo enviado ao tecnico: %q (%d bytes)", filepath.Base(n), st.Size())
	}
}

var errParado = errors.New("transferencia interrompida")

func (g *Gerente) mandar(tipo, nome string, tam int64, r io.Reader) error {
	g.mu.Lock()
	if g.fechado {
		g.mu.Unlock()
		return errParado
	}
	id := g.prox
	g.prox += 2
	s := &saida{sem: sync.NewCond(&g.mu)}
	g.sai[id] = s
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.sai, id)
		g.mu.Unlock()
	}()
	if err := g.msg(msg{T: "ini", ID: id, Tipo: tipo, Nome: nome, Tam: tam}); err != nil {
		return err
	}
	q := make([]byte, 4+BlocoMax)
	binary.BigEndian.PutUint32(q, id)
	var foi int64
	for n := 0; foi < tam; n++ {
		g.mu.Lock()
		for !s.para && !g.fechado && n-s.ac >= Janela {
			s.sem.Wait()
		}
		parado := s.para || g.fechado
		g.mu.Unlock()
		if parado {
			return errParado
		}
		falta := tam - foi
		if falta > BlocoMax {
			falta = BlocoMax
		}
		lido, err := io.ReadFull(r, q[4:4+falta])
		if err != nil { // o arquivo encolheu ou sumiu no meio
			g.erro(id, "ler")
			return fmt.Errorf("leitura: %w", err)
		}
		// Copia: quem envia pode guardar o quadro numa fila.
		if err := g.c.Enviar(true, append([]byte(nil), q[:4+lido]...)); err != nil {
			return err
		}
		foi += int64(lido)
	}
	return g.msg(msg{T: "fim", ID: id})
}

// Fechar interrompe tudo e apaga o que ficou pela metade. Espera os envios em andamento sairem. Idempotente.
func (g *Gerente) Fechar() {
	g.mu.Lock()
	g.fechado = true
	g.descartar()
	for _, s := range g.sai {
		s.sem.Broadcast()
	}
	g.mu.Unlock()
	g.wg.Wait()
}

// ---- Nomes ----

var reservados = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

// NomeSeguro transforma o nome mandado pelo tecnico num nome de arquivo do Windows: sem caminho, sem caractere de controle ou invertido, sem nome reservado.
func NomeSeguro(n string) string {
	if i := strings.LastIndexAny(n, `/\`); i >= 0 {
		n = n[i+1:]
	}
	n = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // Cf inclui os que invertem o texto (gnp.exe)
			return -1
		}
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, n)
	n = strings.Trim(n, " .")
	ext := filepath.Ext(n)
	if len(ext) > 20 {
		ext = ""
	}
	base := strings.TrimRight(strings.TrimSuffix(n, ext), " .")
	if r := []rune(base); len(r) > 120 {
		base = strings.TrimRight(string(r[:120]), " .")
	}
	if base == "" {
		base = "arquivo"
	}
	// O Windows reserva pelo que vem antes do PRIMEIRO ponto (CON.a.txt tambem e reservado).
	raiz := strings.ToUpper(strings.TrimRight(strings.SplitN(base, ".", 2)[0], " "))
	if reservados[raiz] || (len([]rune(raiz)) == 4 && (strings.HasPrefix(raiz, "COM") || strings.HasPrefix(raiz, "LPT")) && strings.ContainsAny(raiz[3:], "0123456789¹²³")) {
		base = "_" + base
	}
	return base + ext
}

// moverSemSobrescrever poe o arquivo pronto na pasta; se o nome ja existe usa "nome (2).ext". Nunca troca um arquivo do usuario.
func moverSemSobrescrever(parte, pasta, nome string) (string, error) {
	ext := filepath.Ext(nome)
	base := strings.TrimSuffix(nome, ext)
	for i := 1; i <= 999; i++ {
		alvo := nome
		if i > 1 {
			alvo = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		destino := filepath.Join(pasta, alvo)
		// Reserva o nome com criacao exclusiva; o renomear troca so o arquivo vazio que acabamos de criar.
		f, err := os.OpenFile(destino, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_ = f.Close()
		if err := os.Rename(parte, destino); err != nil {
			_ = os.Remove(destino)
			return "", err
		}
		return destino, nil
	}
	return "", errors.New("nomes esgotados")
}
