package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Itens A1 e A2 da revisao Opus: com -ticket a sessao so libera video e entrada depois que o dono do
// computador confirmar, numa caixa local, o codigo de verificacao que o tecnico leu em voz alta.
//
//  1. A resposta (SDP) do agente leva so o COMPROMISSO H(nonce).
//  2. Quando o DTLS sobe e o DataChannel "entrada" abre, o agente revela o nonce pelo canal ({"t":"sas","n":...}).
//     A pagina confere H(nonce) contra o compromisso e calcula o mesmo codigo.
//  3. O agente mostra "O tecnico leu o codigo NNNNNN?". So com "Sim": a captura e o video comecam, o
//     controle (se -entrada) e perguntado, e o agente avisa a pagina ({"t":"liberado"}), que so entao
//     passa a enviar entrada. "Nao" (ou prazo estourado) encerra a sessao.

// prazoConfirmacao e quanto tempo o dono tem para confirmar o codigo antes de a sessao cair.
var prazoConfirmacao = 2 * time.Minute

// verificacao guarda o compromisso e o codigo de UMA oferta/resposta.
type verificacao struct {
	sid         string
	impTecnico  string
	nonce       string // 16 bytes em hex minusculo; so sai pelo DataChannel depois do DTLS
	compromisso string

	mu        sync.Mutex
	codigo    string
	impAgente string // impressao DTLS da resposta do agente ("sha-256 AA:BB:...")
}

// novaVerificacao confere a impressao DTLS da oferta e sorteia o nonce com crypto/rand.
func novaVerificacao(sid, ofertaSDP string) (*verificacao, error) {
	imp, err := protocolo.ImpressaoDoSDP(ofertaSDP)
	if err != nil {
		return nil, fmt.Errorf("oferta: %w", err)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("sem fonte de aleatoriedade: %w", err)
	}
	n := hex.EncodeToString(b)
	return &verificacao{sid: sid, impTecnico: imp, nonce: n, compromisso: protocolo.Compromisso(n)}, nil
}

// Responder calcula o codigo com a impressao da resposta do agente.
func (v *verificacao) Responder(respostaSDP string) error {
	imp, err := protocolo.ImpressaoDoSDP(respostaSDP)
	if err != nil {
		return fmt.Errorf("resposta: %w", err)
	}
	v.mu.Lock()
	v.codigo = protocolo.CodigoVerificacao(v.sid, v.impTecnico, imp, v.nonce)
	v.impAgente = imp
	v.mu.Unlock()
	return nil
}

func (v *verificacao) Codigo() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.codigo
}

// impressoes devolve as impressoes DTLS do tecnico (oferta) e do agente (resposta) no formato AA:BB:... das mensagens assinadas.
func (v *verificacao) impressoes() (tecnico, agente string, err error) {
	v.mu.Lock()
	t, a := v.impTecnico, v.impAgente
	v.mu.Unlock()
	if t, err = dispositivo.NormalizarImpressaoDTLS(t); err != nil {
		return "", "", err
	}
	if a, err = dispositivo.NormalizarImpressaoDTLS(a); err != nil {
		return "", "", err
	}
	return t, a, nil
}

func (v *verificacao) Compromisso() string { return v.compromisso }

var errSemCodigo = errors.New("codigo de verificacao ainda nao calculado")

// aoAbrirCanal liga a revelacao do nonce ao abrir do DataChannel (uma unica vez).
func (s *Sessao) aoAbrirCanal(dc *webrtc.DataChannel) {
	var uma sync.Once
	rodar := func() {
		uma.Do(func() { go s.confirmarCodigo(func(texto string) { _ = dc.SendText(texto) }) })
	}
	dc.OnOpen(rodar)
	if dc.ReadyState() == webrtc.DataChannelStateOpen {
		rodar()
	}
}

// confirmarCodigo revela o nonce, pergunta ao dono e libera (ou encerra). Bloqueia na caixa local.
func (s *Sessao) confirmarCodigo(enviar func(string)) {
	v := s.cfg.verif
	if v == nil {
		return
	}
	cod := v.Codigo()
	if cod == "" || s.amb.confirmarCodigo == nil {
		log.Printf("verificacao: %v; encerrando a sessao", errSemCodigo)
		s.Fechar()
		return
	}
	rev, _ := json.Marshal(protocolo.Mensagem{V: protocolo.Versao, T: protocolo.SASRevelar, N: v.nonce})
	enviar(string(rev))
	if !s.amb.confirmarCodigo(cod) {
		log.Print("o dono do computador NAO confirmou o codigo: sessao encerrada, nada foi liberado")
		s.Fechar()
		return
	}
	if s.fechada.Load() {
		return
	}
	s.retido.Store(false)
	s.aoLiberarVideo()
	s.forcarChave.Store(true)
	lib, _ := json.Marshal(protocolo.Mensagem{V: protocolo.Versao, T: protocolo.Liberado})
	enviar(string(lib))
	log.Print("dono do computador confirmou o codigo: video liberado")
	s.iniciarCaptura()
	if s.amb.injetor != nil && s.pedirOk != nil {
		s.pedirEntrada() // o controle continua sendo uma segunda pergunta (S3)
	}
}

// vigiarConfirmacao encerra a sessao se o codigo nao for confirmado a tempo.
func (s *Sessao) vigiarConfirmacao() {
	time.AfterFunc(prazoConfirmacao, func() {
		if s.retido.Load() && !s.fechada.Load() {
			log.Print("prazo para confirmar o codigo estourou: sessao encerrada")
			s.Fechar()
		}
	})
}
