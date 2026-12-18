package ajudante

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Formato do canal local entre o programa (sessao do usuario) e o ajudante (SYSTEM na sessao do console): quadros
//
//	[tipo 1 byte][tamanho 4 bytes, little-endian][carga]
//
// Todo tamanho e conferido ANTES de alocar (o ajudante roda como SYSTEM e le bytes de um processo de usuario: nada de alocar o que o outro lado mandar).
const (
	// Programa -> ajudante.
	TOla      byte = 1 // carga JSON (Ola): autorizacao; precisa ser a primeira mensagem
	TCapturar byte = 2 // carga: PedidoQuadro (20 bytes)
	TInjetar  byte = 3 // carga: 1 byte de operacao + parametros (ver Op*)
	TSAS      byte = 4 // sem carga: pede Ctrl+Alt+Del (SendSAS); depende de politica do Windows (A CONFIRMAR)
	// Ajudante -> programa.
	TOlaOk     byte = 20 // carga: 1 byte de Desktop do momento
	TErro      byte = 21 // carga: texto curto (motivo, sem segredo)
	TQuadro    byte = 22 // carga: CabecalhoQuadro (16 bytes) + pixels BGRA
	TSemQuadro byte = 23 // carga vazia ou 1 byte de flags: nada novo (tela igual ou sem imagem ainda)
	// TAviso e espontaneo (nao responde a pedido): 1 byte com o motivo (Aviso*). So e enviado se o programa pediu no Ola (Ola.Avisos); programa antigo nunca recebe.
	TAviso byte = 24
)

// Limites.
const (
	MaxCargaControle = 16 << 10 // Ola, Capturar, Injetar, Erro
	MaxLado          = 8192     // largura/altura maximas de um lado (uma tela muito larga ou alta ainda cabe se a area for pequena)
	// MaxPixels e a area maxima de um quadro: 4K UHD (3840x2160 = 8.294.400 pixels). BGRA tem 4 bytes por pixel, entao um quadro 4K ocupa 33.177.600 bytes
	// (31,6 MiB) mais os 16 do cabecalho = MaxCargaQuadro. O limite anterior (8192x8192x4) permitia 256 MiB por quadro. Quem aloca esse tamanho e o
	// PROGRAMA (usuario) ao ler do ajudante; o ajudante (SYSTEM) NUNCA aceita TQuadro do programa (LerDoPrograma), so quadros de controle de 16 KiB.
	// Monitor acima de 4K em area (ex.: 5K, 5120x2880) NAO e atendido pelo ajudante: o pedido e recusado e o tecnico ve "seguro_sem_acesso" (A CONFIRMAR se algum cliente tem).
	MaxPixels      = 3840 * 2160
	MaxCargaQuadro = 16 + MaxPixels*4
)

// Flags (1 byte) do ajudante para o programa: no byte 10 do cabecalho de TQuadro e na carga (1 byte) de TSemQuadro.
const (
	FlagInjecaoPausada byte = 1 // com_aceite e a sessao esta BLOQUEADA (Win+L): o ajudante NAO injeta; o programa avisa o tecnico
)

// Motivos de TAviso.
const (
	// AvisoJanelaNaoElevada: o ajudante descartou uma injecao na area comum porque a janela em primeiro plano nao e de administrador da sessao do console
	// (ex.: janela de outro usuario, integridade media). O SendInput local do programa serve para ela: o programa volta a injetar localmente por um tempo.
	AvisoJanelaNaoElevada byte = 1
)

// Operacoes de TInjetar.
const (
	OpMover byte = 1 // int32 ax, int32 ay (0..65535 sobre a area virtual)
	OpBotao byte = 2 // byte botao (0..4), byte baixo (0|1)
	OpRolar byte = 3 // byte horizontal (0|1), int32 delta
	OpTecla byte = 4 // uint16 scan, byte estendida (0|1), byte baixo (0|1)
)

var (
	ErrFio        = errors.New("quadro do canal do ajudante invalido")
	ErrTamanhoFio = errors.New("quadro do canal do ajudante grande demais")
)

func limiteDoTipo(t byte) (int, bool) {
	switch t {
	case TOla, TCapturar, TInjetar, TSAS, TOlaOk, TErro, TSemQuadro, TAviso:
		return MaxCargaControle, true
	case TQuadro:
		return MaxCargaQuadro, true
	}
	return 0, false
}

// Escrever grava um quadro (um unico Write, para o pipe nao misturar quadros de goroutines diferentes quando quem chama usa mutex).
func Escrever(w io.Writer, tipo byte, carga []byte) error {
	lim, ok := limiteDoTipo(tipo)
	if !ok {
		return fmt.Errorf("%w: tipo %d", ErrFio, tipo)
	}
	if len(carga) > lim {
		return ErrTamanhoFio
	}
	buf := make([]byte, 5+len(carga))
	buf[0] = tipo
	binary.LittleEndian.PutUint32(buf[1:], uint32(len(carga)))
	copy(buf[5:], carga)
	_, err := w.Write(buf)
	return err
}

// LerDoPrograma e o Ler do lado do AJUDANTE (SYSTEM): so aceita os tipos que o programa pode mandar (1 a 4), todos de controle (ate 16 KiB). Um TQuadro vindo
// do programa seria alocar ate 31 MiB a pedido de um processo de usuario: e recusado antes de ler a carga.
func LerDoPrograma(r io.Reader) (byte, []byte, error) {
	return lerSe(r, func(t byte) bool { return t >= TOla && t <= TSAS })
}

// LerDoAjudante e o Ler do lado do PROGRAMA: so aceita os tipos que o ajudante pode mandar (20 a 23).
func LerDoAjudante(r io.Reader) (byte, []byte, error) {
	return lerSe(r, func(t byte) bool { return t >= TOlaOk && t <= TAviso })
}

// Ler le um quadro. Tipo desconhecido ou tamanho acima do limite do tipo e erro (o chamador derruba a conexao).
func Ler(r io.Reader) (byte, []byte, error) { return lerSe(r, func(byte) bool { return true }) }

func lerSe(r io.Reader, aceita func(byte) bool) (byte, []byte, error) {
	var cab [5]byte
	if _, err := io.ReadFull(r, cab[:]); err != nil {
		return 0, nil, err
	}
	lim, ok := limiteDoTipo(cab[0])
	if !ok || !aceita(cab[0]) {
		return 0, nil, fmt.Errorf("%w: tipo %d", ErrFio, cab[0])
	}
	n := binary.LittleEndian.Uint32(cab[1:])
	if int64(n) > int64(lim) {
		return 0, nil, ErrTamanhoFio
	}
	carga := make([]byte, n)
	if _, err := io.ReadFull(r, carga); err != nil {
		return 0, nil, err
	}
	return cab[0], carga, nil
}

// MaxOrigem limita |X| e |Y| do retangulo pedido (coordenadas de monitor do Windows cabem folgadas em +-32768).
const MaxOrigem = 32768

// PedidoQuadro e a carga de TCapturar: retangulo do monitor e quanto esperar por um quadro novo.
type PedidoQuadro struct {
	X, Y, L, A int32
	EsperaMs   int32
}

func (p PedidoQuadro) Bytes() []byte {
	b := make([]byte, 20)
	for i, v := range []int32{p.X, p.Y, p.L, p.A, p.EsperaMs} {
		binary.LittleEndian.PutUint32(b[i*4:], uint32(v))
	}
	return b
}

// DecodificarPedidoQuadro valida: tamanho exato, origem X e Y entre -MaxOrigem e MaxOrigem, lados entre 2 e MaxLado, espera entre 0 e 1000 ms.
// Somas de origem + lado sao feitas em int64 (nunca em int32), para um pedido hostil nao estourar.
func DecodificarPedidoQuadro(b []byte) (PedidoQuadro, error) {
	if len(b) != 20 {
		return PedidoQuadro{}, ErrFio
	}
	var v [5]int32
	for i := range v {
		v[i] = int32(binary.LittleEndian.Uint32(b[i*4:]))
	}
	p := PedidoQuadro{v[0], v[1], v[2], v[3], v[4]}
	if int64(p.X) < -MaxOrigem || int64(p.X) > MaxOrigem || int64(p.Y) < -MaxOrigem || int64(p.Y) > MaxOrigem {
		return PedidoQuadro{}, ErrFio
	}
	if p.L < 2 || p.A < 2 || p.L > MaxLado || p.A > MaxLado || int64(p.L)*int64(p.A) > MaxPixels || p.EsperaMs < 0 || p.EsperaMs > 1000 {
		return PedidoQuadro{}, ErrFio
	}
	return p, nil
}

// CabecalhoQuadro precede os pixels BGRA (stride = L*4, sem sobra) em TQuadro: L, A (4 bytes cada), mudou (byte 8), desktop (byte 9), flags (byte 10).
type CabecalhoQuadro struct {
	L, A    int32
	Mudou   bool
	Desktop Desktop
	Flags   byte // Flag*
}

func (c CabecalhoQuadro) Montar(pix []byte) []byte {
	b := make([]byte, 16+len(pix))
	binary.LittleEndian.PutUint32(b[0:], uint32(c.L))
	binary.LittleEndian.PutUint32(b[4:], uint32(c.A))
	if c.Mudou {
		b[8] = 1
	}
	b[9] = byte(c.Desktop)
	b[10] = c.Flags
	copy(b[16:], pix)
	return b
}

// DecodificarQuadro confere que o tamanho dos pixels bate exatamente com L*A*4.
func DecodificarQuadro(carga []byte) (CabecalhoQuadro, []byte, error) {
	if len(carga) < 16 {
		return CabecalhoQuadro{}, nil, ErrFio
	}
	c := CabecalhoQuadro{L: int32(binary.LittleEndian.Uint32(carga[0:])), A: int32(binary.LittleEndian.Uint32(carga[4:])), Mudou: carga[8] == 1, Desktop: Desktop(carga[9]), Flags: carga[10]}
	if c.L < 2 || c.A < 2 || c.L > MaxLado || c.A > MaxLado || int64(c.L)*int64(c.A) > MaxPixels || len(carga)-16 != int(c.L)*int(c.A)*4 {
		return CabecalhoQuadro{}, nil, ErrFio
	}
	return c, carga[16:], nil
}

// Injecao e uma operacao de entrada decodificada de TInjetar.
type Injecao struct {
	Op         byte
	AX, AY     int32
	Botao      int
	Baixo      bool
	Horizontal bool
	Delta      int32
	Scan       uint16
	Estendida  bool
}

// CodificarInjecao monta a carga de TInjetar.
func CodificarInjecao(i Injecao) []byte {
	b2i := func(v bool) byte {
		if v {
			return 1
		}
		return 0
	}
	switch i.Op {
	case OpMover:
		b := []byte{OpMover, 0, 0, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint32(b[1:], uint32(i.AX))
		binary.LittleEndian.PutUint32(b[5:], uint32(i.AY))
		return b
	case OpBotao:
		return []byte{OpBotao, byte(i.Botao), b2i(i.Baixo)}
	case OpRolar:
		b := []byte{OpRolar, b2i(i.Horizontal), 0, 0, 0, 0}
		binary.LittleEndian.PutUint32(b[2:], uint32(i.Delta))
		return b
	case OpTecla:
		b := []byte{OpTecla, 0, 0, b2i(i.Estendida), b2i(i.Baixo)}
		binary.LittleEndian.PutUint16(b[1:], i.Scan)
		return b
	}
	return nil
}

// DecodificarInjecao valida tamanho exato por operacao; botao 0..4; mover dentro de 0..65535.
func DecodificarInjecao(b []byte) (Injecao, error) {
	if len(b) == 0 {
		return Injecao{}, ErrFio
	}
	i := Injecao{Op: b[0]}
	switch i.Op {
	case OpMover:
		if len(b) != 9 {
			return i, ErrFio
		}
		i.AX, i.AY = int32(binary.LittleEndian.Uint32(b[1:])), int32(binary.LittleEndian.Uint32(b[5:]))
		if i.AX < 0 || i.AX > 65535 || i.AY < 0 || i.AY > 65535 {
			return i, ErrFio
		}
	case OpBotao:
		if len(b) != 3 || b[1] > 4 || b[2] > 1 {
			return i, ErrFio
		}
		i.Botao, i.Baixo = int(b[1]), b[2] == 1
	case OpRolar:
		if len(b) != 6 || b[1] > 1 {
			return i, ErrFio
		}
		i.Horizontal, i.Delta = b[1] == 1, int32(binary.LittleEndian.Uint32(b[2:]))
		if i.Delta < -12000 || i.Delta > 12000 {
			return i, ErrFio
		}
	case OpTecla:
		if len(b) != 5 || b[3] > 1 || b[4] > 1 {
			return i, ErrFio
		}
		i.Scan, i.Estendida, i.Baixo = binary.LittleEndian.Uint16(b[1:]), b[3] == 1, b[4] == 1
	default:
		return i, ErrFio
	}
	return i, nil
}
