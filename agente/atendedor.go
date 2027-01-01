package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Atendedor trata o PEDIDO DE CONEXAO por ID (2.3.65.25, R3). O programa nunca mostra nada que nao venha assinado pelo servidor: a loja e o tecnico
// da janela saem do pedido ja conferido contra a chave publica fixa no binario (servidor.Chaves), nao do Worker nem do navegador do tecnico.

// respostaPedido e a decisao do dono do computador na janela Aceitar/Recusar.
type respostaPedido int

const (
	respRecusou respostaPedido = iota // clicou em Recusar (padrao)
	respAceitou
	respSemResposta // 60 s sem clicar: recusa silenciosa (o pedido vence sozinho)
)

// semSupLocal e o que o Atendedor precisa saber do acesso sem supervisao (implementado por *SemSupervisao).
type semSupLocal interface {
	TemSenha() bool
	Autorizada(lojaID string) bool
	Autorizar(loja, ref string)
}

type Atendedor struct {
	Comp     *Computador
	Publicas map[string]string
	// Confirmar mostra a janela (sempre no topo, padrao Recusar) e bloqueia ate a resposta ou o prazo.
	Confirmar func(texto string, prazo time.Duration) respostaPedido
	// Iniciar roda a sessao (ticket de uso unico ja em maos) e so volta quando ela termina.
	Iniciar func(sessao, ticket string, controle bool)
	// IniciarSemSup roda a sessao de um pedido sem_supervisao (loja ja autorizada): sem Aceitar e sem a segunda pergunta de mouse e teclado; a senha vem
	// pelo DataChannel (sessao.go). Nulo = este programa nao atende acesso sem supervisao (o pedido e ignorado).
	IniciarSemSup func(sessao, ticket string, controle bool, loja string)
	// SemSup e o estado local da senha e das lojas autorizadas (nulo = recurso desligado).
	SemSup semSupLocal
	// PerguntarPermitir faz a pergunta "Permitir que esta loja acesse sem supervisao?" (padrao Nao) depois do Aceitar; so e chamada se ja ha senha.
	PerguntarPermitir func(loja string) bool
	// AoAceitar roda depois de o servidor confirmar o aceite (loja e tecnico ja conferidos): alimenta a lista "Lojas que ja acessaram este computador".
	AoAceitar func(p servidor.Pedido)
	// AntesDeIniciar recebe o pedido ja conferido (assinatura, validade, nonce) logo antes de a sessao comecar: o programa o entrega ao ajudante da tela segura,
	// que o reconfere sozinho. Nulo = sem ajudante.
	AntesDeIniciar func(p servidor.Pedido)
	Agora     func() time.Time

	mu          sync.Mutex
	emCurso     chan struct{} // uma janela ou sessao por vez: nulo = livre; fecha quando o pedido em curso termina
	interromper func() bool   // encerra a sessao em curso SE ela so espera a volta do tecnico (esperaTecnico.Interromper)
	vistos map[string]int64 // nonce -> expira (unix) dos pedidos ja tratados: o mesmo pedido assinado nao vale duas vezes
}

// registrarNonce guarda em memoria o nonce de um pedido ja conferido ate o instante em que ele expira e devolve false se ele ja tinha sido visto
// (repeticao do mesmo pedido assinado). Os vencidos saem da memoria a cada chamada, entao o mapa so guarda pedidos ainda validos.
func (a *Atendedor) registrarNonce(nonce string, expira int64) bool {
	agora := a.agora().Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vistos == nil {
		a.vistos = map[string]int64{}
	}
	for n, e := range a.vistos {
		if e <= agora {
			delete(a.vistos, n)
		}
	}
	if _, ja := a.vistos[nonce]; ja {
		return false
	}
	a.vistos[nonce] = expira
	return true
}

// tomarVez ocupa o atendimento; soltar o libera.
func (a *Atendedor) tomarVez() (soltar func(), ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.emCurso != nil {
		return nil, false
	}
	c := make(chan struct{})
	a.emCurso, a.interromper = c, nil
	return func() {
		a.mu.Lock()
		a.emCurso, a.interromper = nil, nil
		a.mu.Unlock()
		close(c)
	}, true
}

// DefinirEspera diz como encerrar a sessao em curso se ela so estiver esperando a volta do tecnico. Vale ate o fim do pedido em curso.
func (a *Atendedor) DefinirEspera(interromper func() bool) {
	a.mu.Lock()
	a.interromper = interromper
	a.mu.Unlock()
}

// prazoSoltar e quanto o pedido novo aguarda a sessao antiga, ja encerrada, terminar de fechar.
const prazoSoltar = 10 * time.Second

// vezDaEspera atende o pedido que chegou com outro em curso: so um pedido que passa em todas as conferencias, e que ainda nao foi visto, encerra a espera
// pela volta do tecnico. Tratar repete as conferencias depois, com a vez na mao.
func (a *Atendedor) vezDaEspera(ctx context.Context, p servidor.Pedido) (soltar func(), ok bool) {
	if !a.confere(p) {
		return nil, false
	}
	a.mu.Lock()
	livre, interromper := a.emCurso, a.interromper
	_, repetido := a.vistos[p.Nonce]
	a.mu.Unlock()
	if repetido {
		return nil, false
	}
	if livre != nil { // nulo: o pedido anterior acabou agora mesmo
		if interromper == nil || !interromper() {
			log.Print("pedido de conexao ignorado: ja ha um pedido ou uma sessao em andamento")
			return nil, false
		}
		log.Print("pedido novo: a espera pela volta do tecnico terminou")
		t := time.NewTimer(prazoSoltar)
		defer t.Stop()
		select {
		case <-livre:
		case <-ctx.Done():
			return nil, false
		case <-t.C:
			log.Print("pedido de conexao ignorado: a sessao anterior nao terminou de fechar")
			return nil, false
		}
	}
	return a.tomarVez()
}

func (a *Atendedor) agora() time.Time {
	if a.Agora != nil {
		return a.Agora()
	}
	return time.Now()
}

// textoPedido monta a pergunta. Loja e tecnico conferidos pelo servidor.
func textoPedido(p servidor.Pedido) string {
	t := "A loja " + p.Loja + " (conferida pelo ReiPair) quer acessar este computador.\n" +
		"Técnico: " + p.Tecnico + "\n\n" +
		"O que foi pedido:\n - ver a tela deste computador\n"
	if p.PerfilControle() {
		t += " - controlar mouse e teclado (só se você permitir de novo, numa pergunta separada)\n"
	}
	if p.PrimeiraVez {
		t += "\nATENÇÃO: é a primeira vez que esta loja pede acesso a este computador. " +
			"Banco, órgão público e central de cartão NUNCA pedem acesso remoto.\n"
	}
	t += "\nAntes de qualquer imagem sair daqui, você ainda confirma um código de verificação. Durante toda a sessão aparece um ícone do ReiPair Remoto ao lado do relógio, e nele você pode encerrar o acesso.\n\n" +
		"SIM = aceitar.  NÃO = recusar.\nSe você não reconhece esta loja ou não pediu este atendimento, clique NÃO.\n\n(texto " + versaoTextoPedido + ")"
	return t
}

// confere valida o pedido: assinatura do servidor, computador, validade, modo e, sem supervisao, a senha e a loja autorizada neste computador.
func (a *Atendedor) confere(p servidor.Pedido) bool {
	if err := p.Verificar(a.Publicas, a.Comp.ComputadorID(), a.agora()); err != nil || (p.Modo != "com_aceite" && p.Modo != "sem_supervisao") {
		log.Print("pedido de conexao ignorado: nao confere com o servidor")
		return false
	}
	if p.Modo == "sem_supervisao" && (a.SemSup == nil || a.IniciarSemSup == nil || !a.SemSup.TemSenha() || !a.SemSup.Autorizada(p.LojaID)) {
		// Loja que o dono nao autorizou neste computador (ou computador sem senha): o pedido assinado nao basta; ninguem aceita por ele.
		log.Print("pedido sem supervisao ignorado: loja nao autorizada neste computador")
		return false
	}
	return time.Unix(p.Expira, 0).After(a.agora())
}

// Tratar confere e atende um pedido. Roda em goroutine propria (a presenca nao fica bloqueada).
func (a *Atendedor) Tratar(ctx context.Context, p servidor.Pedido) {
	soltar, ok := a.tomarVez()
	if !ok {
		if soltar, ok = a.vezDaEspera(ctx, p); !ok {
			return
		}
	}
	defer soltar()
	if !a.confere(p) {
		return
	}
	semSup := p.Modo == "sem_supervisao"
	prazo := time.Unix(p.Expira, 0).Sub(a.agora())
	if prazo <= 0 {
		return
	}
	if !a.registrarNonce(p.Nonce, p.Expira) {
		log.Print("pedido de conexao ignorado: repetido (mesmo nonce ja tratado)")
		return
	}
	modo := aceiteNormal
	if semSup {
		modo = aceiteAutomatico // sem janela Aceitar: a autorizacao do dono ja foi dada antes, de forma assinada
	} else {
		switch a.Confirmar(textoPedido(p), prazo) {
		case respAceitou:
		case respRecusou:
			cctx, cancel := context.WithTimeout(ctx, edgePrazo)
			_ = a.Comp.Recusar(cctx, p.Sessao, p.Nonce, false)
			cancel()
			return
		default:
			return
		}
		if a.SemSup != nil && a.PerguntarPermitir != nil && a.SemSup.TemSenha() && !a.SemSup.Autorizada(p.LojaID) && a.PerguntarPermitir(p.Loja) {
			modo = aceitePermitindo
		}
	}
	cctx, cancel := context.WithTimeout(ctx, edgePrazo)
	r, err := a.Comp.Aceitar(cctx, p.Sessao, p.Nonce, perfilConcedidoPeloAgente(), modo)
	cancel()
	if err != nil {
		log.Print(fmt.Sprintf("aceite nao concluido: %v", err))
		return
	}
	if modo == aceitePermitindo && a.SemSup != nil {
		if r.LojaRef == p.LojaID { // o servidor confirma a MESMA loja que ele assinou no pedido
			a.SemSup.Autorizar(p.Loja, r.LojaRef) // so depois de o servidor confirmar o aceite assinado
		}
	}
	if a.AoAceitar != nil {
		a.AoAceitar(p)
	}
	controle := r.Perfil.Controle && p.PerfilControle()
	if a.AntesDeIniciar != nil {
		a.AntesDeIniciar(p)
	}
	if semSup {
		a.IniciarSemSup(p.Sessao, r.Ticket, controle, p.Loja)
		return
	}
	a.Iniciar(p.Sessao, r.Ticket, controle)
}
