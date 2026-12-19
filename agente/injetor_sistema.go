package main

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Injetor do BACKEND SYSTEM (0.7): implementa entrada.Injetor sem tocar no Windows diretamente. Os eventos entram numa fila (256) e UMA goroutine, presa a
// uma thread do sistema, os aplica: antes de cada evento ela confere (com cache de 100 ms) se a area de trabalho de entrada mudou e, se mudou, anexa a
// thread a area nova (SendInput so alcanca a area a que a thread esta presa) e SOLTA o que estava apertado.
//
// Regras:
//   - sessao com aceite do dono + tela bloqueada (Win+L): a injecao fica PAUSADA; o tecnico nao digita a senha do dono. O "soltar" de tecla e botao
//     passa sempre (nada fica preso). Sem supervisao nao pausa.
//   - Ctrl+Alt+Del (SendSAS) segue a mesma regra de pausa.
//   - a thread nunca e devolvida ao Go depois de anexada a outra area: a goroutine acaba junto com o processo do backend.

// ferramentasSistema e o que o injetor do backend pede ao Windows (trocado por um falso nos testes).
type ferramentasSistema interface {
	NomeDesktop() string         // area de entrada agora ("" = nao deu para ler)
	AnexarArea() (string, error) // prende a thread a area de entrada atual e devolve o nome da area anexada (lista fechada do backend)
	Injetar(i ajudante.Injecao)  // aplica o evento na area a que a thread esta presa
	SAS() error                  // SendSAS
	SessaoBloqueada() bool       // a sessao do console esta bloqueada?
}

const (
	filaInjetorSistema   = 256
	validadeAreaSistema  = 100 * time.Millisecond
	validadePausaSistema = 200 * time.Millisecond
	esperaEssencialFila  = 200 * time.Millisecond
)

type opSistema struct {
	inj ajudante.Injecao
	sas bool
}

type injetorSistema struct {
	hw      ferramentasSistema
	pausada func() bool // injecao pausada agora (sessao com aceite do dono e bloqueada)
	agora   func() time.Time
	log     func(string, ...any)

	fila     chan opSistema
	fechando chan struct{}
	feito    chan struct{}
	uma      sync.Once

	soltarTudoPendente atomic.Bool // um "soltar" nao coube na fila: a goroutine solta tudo o que acha que esta apertado
	descartados        atomic.Int64

	// Estado so da goroutine.
	anexada     string
	proxArea    time.Time
	proxPausa   time.Time
	pausadaVal  bool
	avisouPausa bool
	avisouAnexo bool
	teclas      map[uint32]bool
	botoes      map[int]bool
}

var _ entrada.Injetor = (*injetorSistema)(nil)

// novoInjetorSistema cria o injetor e liga a goroutine. pausada pode ser nulo (nunca pausa).
func novoInjetorSistema(hw ferramentasSistema, pausada func() bool) *injetorSistema {
	return novoInjetorSistemaCom(hw, pausada, time.Now)
}

// novoInjetorSistemaCom e novoInjetorSistema com o relogio trocavel (so os testes).
func novoInjetorSistemaCom(hw ferramentasSistema, pausada func() bool, agora func() time.Time) *injetorSistema {
	i := &injetorSistema{hw: hw, pausada: pausada, agora: agora, log: log.Printf,
		fila: make(chan opSistema, filaInjetorSistema), fechando: make(chan struct{}), feito: make(chan struct{}),
		teclas: map[uint32]bool{}, botoes: map[int]bool{}}
	go i.rodar()
	return i
}

func (i *injetorSistema) enfileirar(op opSistema, essencial bool) {
	select {
	case <-i.fechando:
		return
	default:
	}
	if !essencial { // movimento e rolagem: se a fila encheu, o descarte nao deixa nada preso
		select {
		case i.fila <- op:
		default:
			i.descartados.Add(1)
		}
		return
	}
	t := time.NewTimer(esperaEssencialFila)
	defer t.Stop()
	select {
	case i.fila <- op:
	case <-i.fechando:
	case <-t.C:
		i.soltarTudoPendente.Store(true) // pode ter sido um "soltar": por seguranca solta tudo
	}
}

func (i *injetorSistema) MoverAbsoluto(ax, ay int32) {
	i.enfileirar(opSistema{inj: ajudante.Injecao{Op: ajudante.OpMover, AX: ax, AY: ay}}, false)
}

func (i *injetorSistema) BotaoMouse(b int, baixo bool) {
	i.enfileirar(opSistema{inj: ajudante.Injecao{Op: ajudante.OpBotao, Botao: b, Baixo: baixo}}, true)
}

func (i *injetorSistema) Rolar(horizontal bool, delta int32) {
	i.enfileirar(opSistema{inj: ajudante.Injecao{Op: ajudante.OpRolar, Horizontal: horizontal, Delta: delta}}, false)
}

func (i *injetorSistema) Tecla(t protocolo.Tecla, baixo bool) {
	i.enfileirar(opSistema{inj: ajudante.Injecao{Op: ajudante.OpTecla, Scan: t.Scan, Estendida: t.Estendida, Baixo: baixo}}, true)
}

// CtrlAltDel pede o SendSAS (se a sessao nao estiver pausada). Depende da politica SoftwareSASGeneration do Windows: A CONFIRMAR no Windows real.
func (i *injetorSistema) CtrlAltDel() {
	i.enfileirar(opSistema{sas: true}, true)
}

// Descartados diz quantos movimentos/rolagens foram descartados por fila cheia (diagnostico e testes).
func (i *injetorSistema) Descartados() int64 { return i.descartados.Load() }

// Fechar para de aceitar eventos, descarta da fila tudo que nao seja "soltar" (tecla ou botao), solta tudo o que ficou apertado e encerra a goroutine (espera ate 2 s).
func (i *injetorSistema) Fechar() {
	i.uma.Do(func() { close(i.fechando) })
	select {
	case <-i.feito:
	case <-time.After(2 * time.Second):
	}
}

func (i *injetorSistema) rodar() {
	runtime.LockOSThread() // sem UnlockOSThread: a thread pode acabar presa a Winlogon e morre junto com a goroutine
	defer close(i.feito)
	for {
		select {
		case op := <-i.fila:
			// O select do Go escolhe ao acaso entre casos prontos: confere o fechamento antes de aplicar, senao um "baixo"
			// da fila podia ser aplicado depois do Fechar (falha intermitente no CI de 19/12/2026).
			if i.estaFechando() {
				if ehSoltarSistema(op) {
					i.aplicar(op)
				}
				i.drenarAoFechar()
				return
			}
			i.aplicar(op)
		case <-i.fechando:
			i.drenarAoFechar()
			return
		}
	}
}

func (i *injetorSistema) estaFechando() bool {
	select {
	case <-i.fechando:
		return true
	default:
		return false
	}
}

// drenarAoFechar (I2): no fim da sessao so passa o que solta; um "baixo" ainda na fila seria aplicado e ficaria preso.
func (i *injetorSistema) drenarAoFechar() {
	for {
		select {
		case op := <-i.fila:
			if ehSoltarSistema(op) {
				i.aplicar(op)
			}
		default:
			i.soltarTudo()
			return
		}
	}
}

// areaOk confere (com cache) a area de entrada e anexa a thread quando ela mudou. false = nao deu para anexar: o evento e descartado.
func (i *injetorSistema) areaOk() bool {
	t := i.agora()
	if i.anexada != "" && t.Before(i.proxArea) {
		return true
	}
	i.proxArea = t.Add(validadeAreaSistema)
	nome := i.hw.NomeDesktop()
	if i.anexada != "" && (nome == "" || strings.EqualFold(nome, i.anexada)) {
		return true // nao mudou (ou nao deu para ler: nada muda)
	}
	anexada, err := i.hw.AnexarArea()
	if err != nil {
		if !i.avisouAnexo {
			i.avisouAnexo = true
			i.log("injetor do backend: nao anexou a area de entrada (%v); entrada descartada ate conseguir", err)
		}
		return false
	}
	i.avisouAnexo = false
	trocou := i.anexada != "" && !strings.EqualFold(i.anexada, anexada)
	i.anexada = anexada
	if trocou {
		i.proxPausa = time.Time{} // M3: a area nova pode ter outro estado de bloqueio; reavalia a pausa no proximo evento
		i.soltarTudo()            // o que estava apertado na area antiga nao pode ficar preso na nova
	}
	return true
}

func (i *injetorSistema) estaPausada() bool {
	if i.pausada == nil {
		return false
	}
	t := i.agora()
	if t.Before(i.proxPausa) {
		return i.pausadaVal
	}
	i.proxPausa = t.Add(validadePausaSistema)
	i.pausadaVal = i.pausada()
	return i.pausadaVal
}

// ehSoltarSistema diz se o evento e so um "soltar" de tecla ou botao (o unico tipo que passa durante o fechamento e a pausa).
func ehSoltarSistema(op opSistema) bool {
	return !op.sas && !op.inj.Baixo && (op.inj.Op == ajudante.OpTecla || op.inj.Op == ajudante.OpBotao)
}

func chaveTeclaSistema(inj ajudante.Injecao) uint32 {
	k := uint32(inj.Scan)
	if inj.Estendida {
		k |= 1 << 16
	}
	return k
}

func (i *injetorSistema) aplicar(op opSistema) {
	if i.soltarTudoPendente.Swap(false) {
		if i.areaOk() {
			i.soltarTudo()
		}
	}
	inj := op.inj
	solta := ehSoltarSistema(op)
	if !i.areaOk() {
		return
	}
	if !solta && i.estaPausada() {
		if !i.avisouPausa {
			i.avisouPausa = true
			i.log("injetor do backend: entrada pausada (sessao bloqueada em sessao com aceite do dono)")
		}
		return
	}
	i.avisouPausa = false
	if op.sas {
		if err := i.hw.SAS(); err != nil {
			i.log("injetor do backend: SendSAS: %v (politica SoftwareSASGeneration? A CONFIRMAR)", err)
		}
		return
	}
	switch {
	case inj.Op == ajudante.OpTecla && inj.Baixo:
		i.teclas[chaveTeclaSistema(inj)] = true
	case inj.Op == ajudante.OpTecla:
		delete(i.teclas, chaveTeclaSistema(inj))
	case inj.Op == ajudante.OpBotao && inj.Baixo:
		i.botoes[inj.Botao] = true
	case inj.Op == ajudante.OpBotao:
		delete(i.botoes, inj.Botao)
	}
	i.hw.Injetar(inj)
}

// soltarTudo solta teclas e botoes que ainda estao apertados (troca de area, fim da sessao, "soltar" perdido).
func (i *injetorSistema) soltarTudo() {
	for k := range i.teclas {
		i.hw.Injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: uint16(k & 0xFFFF), Estendida: k&(1<<16) != 0, Baixo: false})
		delete(i.teclas, k)
	}
	for b := range i.botoes {
		i.hw.Injetar(ajudante.Injecao{Op: ajudante.OpBotao, Botao: b, Baixo: false})
		delete(i.botoes, b)
	}
}
