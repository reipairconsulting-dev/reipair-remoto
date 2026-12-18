package main

import (
	"errors"
	"image"
	"io"
	"log"
	"strings"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
)

// Lado do AJUDANTE (processo SYSTEM na sessao do console, lancado pelo servico com "-ajudante-seguro"). Roda numa unica thread do SO (o chamador
// faz LockOSThread): DXGI/COM, SetThreadDesktop e SendInput precisam da mesma thread. NAO abre porta de rede: so o pipe local, com ACL do usuario
// logado e conferencia do cliente (sessao e caminho do exe) feita por quem aceita a conexao.

// ferramentasAjudante e o que o ajudante pede ao Windows (trocado por um falso nos testes).
type ferramentasAjudante interface {
	Desktop() ajudante.Desktop                         // classe do desktop que recebe a entrada agora
	SessaoBloqueada() bool                             // a sessao do console esta BLOQUEADA (Win+L)? (WTSSessionInfoEx; A CONFIRMAR no Windows real)
	Nome() string                                      // nome do desktop de entrada (para detectar troca)
	Anexar() error                                     // prende a thread ao desktop de entrada atual; RECUSA o desktop comum (Default)
	AnexarPadrao() error                               // prende a thread ao desktop comum (Default) SO para injetar em janela elevada (ver ajudante/elevacao.go)
	JanelaPadrao() (ajudante.Janela, string)           // anexa a thread ao desktop de entrada (so o comum) e le o dono da janela em primeiro plano DAQUELA area; devolve tambem o nome da area efetivamente anexada. Janela vazia se a area anexada nao for "default" ou nao der para ler
	SessaoConsole() uint32                             // sessao do console onde este ajudante roda
	NovaCaptura(b image.Rectangle) (Capturador, error) // DXGI com GDI de reserva, ja no desktop atual
	Injetar(i ajudante.Injecao)
	SAS() error
}

// telaSegura diz se o desktop e um dos que SO o ajudante alcanca (Winlogon, protetor de tela). O ajudante e SYSTEM: na area comum (Default) ele nao captura
// nem injeta nada, porque la o programa do proprio usuario (sem privilegio) ja faz isso e o SYSTEM nao deve ampliar o que o usuario pode.
func telaSegura(d ajudante.Desktop) bool {
	return d == ajudante.DesktopSeguro || d == ajudante.DesktopProtetor
}

// servirAjudante atende UMA conexao ate ela cair, a autorizacao vencer ou algo invalido chegar. Devolve sempre (nunca bloqueia depois do fim).
// computador e o id VINCULADO ao usuario da sessao do console (ajudante.json), nunca o que o programa disser; vazio recusa tudo.
func servirAjudante(rw io.ReadWriteCloser, aut *ajudante.Autorizador, hw ferramentasAjudante, agora func() time.Time, computador string) error {
	defer rw.Close()
	// A primeira mensagem tem de ser o Ola, em ate 5 s; senao o pipe e fechado (quem conectou e nao fala nao fica pendurado).
	abriu := make(chan struct{})
	t := time.AfterFunc(5*time.Second, func() {
		select {
		case <-abriu:
		default:
			rw.Close()
		}
	})
	tipo, carga, err := ajudante.LerDoPrograma(rw)
	t.Stop()
	if err != nil {
		return err
	}
	if tipo != ajudante.TOla {
		_ = ajudante.Escrever(rw, ajudante.TErro, []byte("abertura esperada"))
		return errors.New("primeira mensagem nao foi a abertura")
	}
	au, err := aut.Conferir(carga, computador)
	if err != nil {
		_ = ajudante.Escrever(rw, ajudante.TErro, []byte("nao autorizado"))
		return errors.New("autorizacao recusada: " + err.Error())
	}
	close(abriu)
	intervaloAviso, validadeJanela := intervaloAvisoAjudante, validadeJanelaAjudante // lidas uma vez, antes do OlaOk (as variaveis so mudam nos testes)
	log.Printf("ajudante: sessao %s autorizada (controle=%v)", au.Sessao, au.Controle)
	if err := ajudante.Escrever(rw, ajudante.TOlaOk, []byte{byte(hw.Desktop())}); err != nil {
		return err
	}
	vence := time.AfterFunc(au.Expira.Sub(agora()), func() { rw.Close() })
	defer vence.Stop()

	var (
		cap               Capturador
		nomeCap           string
		retCap            image.Rectangle
		avisouSemControle bool
	)
	fechaCap := func() {
		if cap != nil {
			cap.Fechar()
			cap = nil
		}
	}
	defer fechaCap()
	// Teclas e botoes que ESTE ajudante apertou na area comum: o "soltar" sempre passa (senao a janela mudar entre apertar e soltar deixaria a tecla presa).
	teclasAp := map[uint32]bool{}
	botoesAp := map[int]bool{}
	// Ao sair (qualquer motivo: erro de leitura, autorizacao vencida, pipe fechado) solta tudo o que ficou apertado, na area certa. Registrado DEPOIS do
	// fechaCap para rodar ANTES dele (o capturador antigo e fechado antes de trocar de area).
	defer func() { soltarTudo(hw, teclasAp, botoesAp, fechaCap) }()

	// Aviso espontaneo ao programa (TAviso), no maximo um a cada intervaloAvisoAjudante e so se o programa pediu no Ola.
	var ultimoAviso time.Time
	avisar := func(motivo byte) error {
		if !au.Avisos {
			return nil
		}
		t := agora()
		if !ultimoAviso.IsZero() && t.Sub(ultimoAviso) < intervaloAviso {
			return nil
		}
		ultimoAviso = t
		return ajudante.Escrever(rw, ajudante.TAviso, []byte{motivo})
	}

	// Injecao pausada: pedido com aceite do dono (nao e acesso sem supervisao) e sessao bloqueada (Win+L). O tecnico nao digita a senha do dono; o video continua.
	pausada := func() bool { return !au.SemSup && hw.SessaoBloqueada() }
	flags := func() byte {
		if pausada() {
			return ajudante.FlagInjecaoPausada
		}
		return 0
	}
	avisouPausa := false

	// Janela elevada na area comum (UIPI): a conferencia e do ajudante a cada injecao, com cache curto (validadeJanelaAjudante).
	var (
		cacheJanela  time.Time
		cacheOK      bool
		avisouPadrao bool
	)
	janelaElevadaOK := func() bool {
		if t := agora(); !t.Before(cacheJanela) {
			// A conferencia e atomica em relacao a area cuja janela foi lida: JanelaPadrao anexa a thread e devolve o nome da area ANEXADA (nao o nome vivo,
			// que pode ja ser outro). Tem de ser a comum e a janela, elevada do console. A thread vai para a area comum: o capturador antigo (de outra area)
			// e fechado ANTES, e o proximo TCapturar recria e anexa de novo.
			fechaCap()
			j, anexada := hw.JanelaPadrao()
			cacheOK = strings.EqualFold(anexada, "default") && ajudante.JanelaElevadaDoConsole(j, hw.SessaoConsole())
			cacheJanela = t.Add(validadeJanela)
		}
		return cacheOK
	}
	for {
		tipo, carga, err := ajudante.LerDoPrograma(rw)
		if err != nil {
			return err
		}
		switch tipo {
		case ajudante.TCapturar:
			pq, err := ajudante.DecodificarPedidoQuadro(carga)
			if err != nil {
				return err
			}
			if d := hw.Desktop(); !telaSegura(d) {
				// Area comum (ou desconhecida): o ajudante nao captura. Solta o capturador do desktop antigo e responde erro; a maquina do programa volta para a fonte local.
				fechaCap()
				_ = ajudante.Escrever(rw, ajudante.TErro, []byte("desktop comum: o ajudante so atende a tela segura"))
				continue
			}
			b := image.Rect(int(pq.X), int(pq.Y), int(int64(pq.X)+int64(pq.L)), int(int64(pq.Y)+int64(pq.A)))
			if nome := hw.Nome(); cap == nil || nome != nomeCap || b != retCap {
				fechaCap() // o capturador antigo pertence ao desktop antigo: fecha ANTES de trocar a thread
				if err := hw.Anexar(); err != nil {
					_ = ajudante.Escrever(rw, ajudante.TErro, []byte("desktop: "+err.Error()))
					continue
				}
				c, err := hw.NovaCaptura(b)
				if err != nil {
					_ = ajudante.Escrever(rw, ajudante.TErro, []byte("captura: "+err.Error()))
					continue
				}
				cap, nomeCap, retCap = c, hw.Nome(), b
			}
			pix, stride, _, mudou, err := cap.Capturar(int(pq.EsperaMs))
			switch {
			case errors.Is(err, errSemQuadro):
				if f := flags(); f != 0 {
					err = ajudante.Escrever(rw, ajudante.TSemQuadro, []byte{f})
				} else {
					err = ajudante.Escrever(rw, ajudante.TSemQuadro, nil)
				}
			case err != nil:
				fechaCap() // recria no proximo pedido
				err = ajudante.Escrever(rw, ajudante.TErro, []byte("quadro: "+err.Error()))
			default:
				err = ajudante.Escrever(rw, ajudante.TQuadro, ajudante.CabecalhoQuadro{L: pq.L, A: pq.A, Mudou: mudou, Desktop: hw.Desktop(), Flags: flags()}.Montar(compactar(pix, stride, int(pq.L), int(pq.A))))
			}
			if err != nil {
				return err
			}
		case ajudante.TInjetar, ajudante.TSAS:
			// So com controle: decidido pelo PEDIDO ASSINADO, nao pelo que o programa diz. Sem controle a mensagem e ignorada (e registrada uma vez).
			if !au.Controle {
				if !avisouSemControle {
					log.Print("ajudante: entrada ignorada (o pedido assinado nao concede controle)")
					avisouSemControle = true
				}
				continue
			}
			if pausada() {
				if !avisouPausa {
					log.Print("ajudante: entrada pausada (sessao bloqueada em sessao com aceite do dono)")
					avisouPausa = true
				}
				continue
			}
			avisouPausa = false
			if tipo == ajudante.TSAS {
				if err := hw.SAS(); err != nil {
					log.Printf("ajudante: SendSAS: %v (politica SoftwareSASGeneration? A CONFIRMAR)", err)
				}
				continue
			}
			inj, err := ajudante.DecodificarInjecao(carga)
			if err != nil {
				return err
			}
			if d := hw.Desktop(); !telaSegura(d) {
				// Area comum: so com janela de administrador (mesma sessao do console, integridade alta ou maior, nunca sessao 0) em primeiro plano, conferida AQUI.
				// O "soltar" de algo que este ajudante apertou passa sempre.
				solta := soltaDoQueApertou(inj, teclasAp, botoesAp)
				if d != ajudante.DesktopPadrao {
					continue
				}
				if !solta && !janelaElevadaOK() {
					// A janela nao e de administrador da sessao do console (ex.: janela de outro usuario, integridade media): o programa nao a alcanca
					// pelo UIPI, mas o SendInput LOCAL dele serve. Avisa para ele voltar ao local por um tempo (senao tudo iria para ca e seria descartado).
					if err := avisar(ajudante.AvisoJanelaNaoElevada); err != nil {
						return err
					}
					continue
				}
				fechaCap() // a thread vai para a area comum: o capturador da area anterior nao pode sobreviver a isso
				if err := hw.AnexarPadrao(); err != nil {
					log.Printf("ajudante: anexar (area comum): %v", err)
					continue
				}
				if !avisouPadrao {
					log.Print("ajudante: injetando na area comum porque a janela em primeiro plano e de administrador")
					avisouPadrao = true
				}
				registrarApertos(inj, teclasAp, botoesAp)
				hw.Injetar(inj)
				continue
			}
			if err := hw.Anexar(); err != nil { // acompanha o desktop que recebe a entrada neste instante (recusa o desktop comum)
				log.Printf("ajudante: anexar: %v", err)
				continue
			}
			hw.Injetar(inj)
		default:
			return errors.New("mensagem inesperada do programa")
		}
	}
}

// intervaloAvisoAjudante limita os TAviso (variavel so para os testes).
var intervaloAvisoAjudante = 500 * time.Millisecond

// soltarTudo solta o que este ajudante apertou na area comum e ainda nao soltou (saida da conexao): anexa a thread a area certa (a comum se a entrada esta
// la; senao a que o Anexar aceitar). Falha ao anexar so e registrada.
func soltarTudo(hw ferramentasAjudante, teclas map[uint32]bool, botoes map[int]bool, fechaCap func()) {
	if len(teclas) == 0 && len(botoes) == 0 {
		return
	}
	fechaCap()
	var err error
	if hw.Desktop() == ajudante.DesktopPadrao {
		err = hw.AnexarPadrao()
	} else {
		err = hw.Anexar()
	}
	if err != nil {
		log.Printf("ajudante: ao sair, nao deu para anexar a area e soltar teclas/botoes: %v", err)
		return
	}
	for k := range teclas {
		hw.Injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: uint16(k & 0xFFFF), Estendida: k&(1<<16) != 0, Baixo: false})
		delete(teclas, k)
	}
	for b := range botoes {
		hw.Injetar(ajudante.Injecao{Op: ajudante.OpBotao, Botao: b, Baixo: false})
		delete(botoes, b)
	}
}

// validadeJanelaAjudante e o cache da conferencia da janela em primeiro plano feita pelo ajudante (a entrada chega dezenas de vezes por segundo).
var validadeJanelaAjudante = 200 * time.Millisecond

func chaveTecla(i ajudante.Injecao) uint32 {
	k := uint32(i.Scan)
	if i.Estendida {
		k |= 1 << 16
	}
	return k
}

// soltaDoQueApertou diz se a injecao e o "soltar" de uma tecla/botao que este ajudante apertou (e ja o tira da lista).
func soltaDoQueApertou(i ajudante.Injecao, teclas map[uint32]bool, botoes map[int]bool) bool {
	switch i.Op {
	case ajudante.OpTecla:
		if !i.Baixo && teclas[chaveTecla(i)] {
			delete(teclas, chaveTecla(i))
			return true
		}
	case ajudante.OpBotao:
		if !i.Baixo && botoes[i.Botao] {
			delete(botoes, i.Botao)
			return true
		}
	}
	return false
}

func registrarApertos(i ajudante.Injecao, teclas map[uint32]bool, botoes map[int]bool) {
	switch {
	case i.Op == ajudante.OpTecla && i.Baixo:
		teclas[chaveTecla(i)] = true
	case i.Op == ajudante.OpBotao && i.Baixo:
		botoes[i.Botao] = true
	}
}

// compactar devolve os pixels sem sobra de linha (stride = largura*4), copiando so se preciso.
func compactar(pix []byte, stride, l, a int) []byte {
	linha := l * 4
	if stride == linha && len(pix) >= linha*a {
		return pix[:linha*a]
	}
	out := make([]byte, linha*a)
	for y := 0; y < a; y++ {
		copy(out[y*linha:(y+1)*linha], pix[y*stride:y*stride+linha])
	}
	return out
}
