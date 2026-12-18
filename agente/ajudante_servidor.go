package main

import (
	"errors"
	"image"
	"io"
	"log"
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

	// Injecao pausada: pedido com aceite do dono (nao e acesso sem supervisao) e sessao bloqueada (Win+L). O tecnico nao digita a senha do dono; o video continua.
	pausada := func() bool { return !au.SemSup && hw.SessaoBloqueada() }
	flags := func() byte {
		if pausada() {
			return ajudante.FlagInjecaoPausada
		}
		return 0
	}
	avisouPausa := false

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
			if d := hw.Desktop(); !telaSegura(d) { // nunca injeta na area comum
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
