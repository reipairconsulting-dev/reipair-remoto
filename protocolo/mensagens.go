// Package protocolo define a Published Language do E0: mensagens do DataChannel
// "entrada" e da sinalizacao. Regras puras, sem rede, sem Windows, sem cgo.
package protocolo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Versao e a versao do envelope do protocolo (sinalizacao e DataChannel). Toda
// mensagem carrega "v"; versao desconhecida e recusada (ErrVersao) para que
// agente e tecnico de geracoes diferentes nao interpretem campos de forma
// diferente (A1).
const Versao = 1

// Tipos de mensagem do DataChannel "entrada".
const (
	MouseMover = "mm" // x, y
	MouseBaixo = "md" // b, x, y
	MouseCima  = "mu" // b, x, y
	Rolagem    = "wh" // dx, dy, dm
	TeclaBaixo = "kd" // c
	TeclaCima  = "ku" // c
	Ping       = "ping"
	Pong       = "pong"
	SASRevelar = "sas"      // agente -> tecnico, ja sobre o DTLS: n = nonce do compromisso (A1)
	Liberado   = "liberado" // agente -> tecnico: o dono confirmou o codigo; video e entrada liberados (A2)

	// Acesso sem supervisao (2.3.65.25.8): a senha so trafega pelo DataChannel, depois do DTLS; nunca pela sinalizacao, Edge ou Worker.
	SenhaPedir  = "senha_pedir"  // agente -> tecnico: pede a senha (totp=true se o segundo fator esta ativo)
	Senha       = "senha"        // tecnico -> agente: s = senha, ct = codigo do autenticador (opcional)
	SenhaOk     = "senha_ok"     // agente -> tecnico: senha conferida (logo depois vem "liberado")
	SenhaErrada = "senha_errada" // agente -> tecnico: r = tentativas restantes
	Bloqueado   = "bloqueado"    // agente -> tecnico: computador bloqueado ate "ate" (segundos Unix); a sessao cai
	// Duas conferencias antes de a senha ser pedida (2.3.65.25.7 passo 7). O programa manda a SUA impressao DTLS assinada com a chave do computador e o
	// navegador a confere com a chave publica lida do banco; o navegador manda o ATESTADO (assinado pelo servidor) da impressao DTLS dele e o programa o confere.
	ImpressaoAgente = "imp_agente" // agente -> tecnico: sess, imp (AA:BB:...), car (carimbo, segundos Unix), sig (Ed25519 base64url)
	Atestado        = "atestado"   // tecnico -> agente: kid, sess, imp, exp, sig (assinado pelo servidor)
	// Tela segura do Windows (0.6.0): UAC, "Seguranca do Windows" (Windows Hello/senha salva), Ctrl+Alt+Del e bloqueio ficam na area de trabalho
	// segura, que o programa comum nao ve nem controla. O agente avisa o tecnico (em vez de parecer travado) e, com o ajudante do servico, continua.
	TelaSegura     = "tela_segura" // agente -> tecnico: est = EstNormal | EstSeguroAjudante | EstSeguroSemAcesso | EstCapturaFalhando
	CtrlAltDel     = "cad"         // tecnico -> agente: pede a sequencia Ctrl+Alt+Del (so o ajudante do servico consegue; sem ele e ignorada)
	AtestadoTamMax = 1024          // bytes da mensagem "atestado"
	SenhaTamMax    = 1024          // bytes da mensagem "senha" (senha de ate 128 caracteres, 4 bytes cada, mais o envelope)
	TamanhoMax     = 512           // bytes por mensagem de entrada
	CanalEntrada   = "entrada"
)

// Mensagem e o formato unico do DataChannel. Campos nao usados ficam zerados.
type Mensagem struct {
	V  int     `json:"v"` // versao do envelope (Versao)
	T  string  `json:"t"`
	X  float64 `json:"x,omitempty"`  // 0..1 relativo ao monitor capturado
	Y  float64 `json:"y,omitempty"`  // 0..1
	B  int     `json:"b,omitempty"`  // botao (padrao JS: 0 esq, 1 meio, 2 dir, 3 voltar, 4 avancar)
	DX float64 `json:"dx,omitempty"` // rolagem horizontal (valor bruto do navegador)
	DY float64 `json:"dy,omitempty"` // rolagem vertical (valor bruto do navegador)
	DM int     `json:"dm,omitempty"` // deltaMode do navegador: 0 pixel, 1 linha, 2 pagina
	C  string  `json:"c,omitempty"`  // KeyboardEvent.code
	TS float64 `json:"ts,omitempty"` // marca de tempo do ping, devolvida no pong
	N  string  `json:"n,omitempty"`  // nonce (hex) revelado pelo agente na mensagem "sas"

	// Acesso sem supervisao.
	S    string `json:"s,omitempty"`    // senha digitada pelo tecnico (so na mensagem "senha"; nunca e registrada)
	CT   string `json:"ct,omitempty"`   // codigo do autenticador (TOTP), se o segundo fator estiver ativo
	Totp bool   `json:"totp,omitempty"` // em "senha_pedir": o segundo fator esta ativo
	R    int    `json:"r,omitempty"`    // em "senha_errada": tentativas restantes
	Ate  int64  `json:"ate,omitempty"`  // em "bloqueado": ate quando (segundos Unix)

	// Conferencia das impressoes DTLS ("imp_agente" e "atestado").
	Kid  string `json:"kid,omitempty"`  // kid da chave do servidor (atestado)
	Sess string `json:"sess,omitempty"` // id da sessao
	Imp  string `json:"imp,omitempty"`  // impressao DTLS "AA:BB:..." (32 pares)
	Exp  int64  `json:"exp,omitempty"`  // atestado: validade (segundos Unix)
	Car  int64  `json:"car,omitempty"`  // imp_agente: carimbo (segundos Unix)
	Sig  string `json:"sig,omitempty"`  // assinatura Ed25519 em base64url

	Est string `json:"est,omitempty"` // em "tela_segura": estado (constantes Est*)
}

// Estados da mensagem "tela_segura".
const (
	EstNormal          = "normal"            // area de trabalho comum: video normal
	EstSeguroAjudante  = "seguro_ajudante"   // tela segura aberta; o ajudante do servico esta mostrando e controlando
	EstSeguroSemAcesso = "seguro_sem_acesso" // tela segura aberta; sem o ajudante o video para ate o dono resolver no computador
	EstCapturaFalhando = "captura_falhando"  // area de trabalho comum, mas a captura falha em sequencia (janela protegida ou troca em andamento)
	// EstSeguroBloqueado: sessao BLOQUEADA (Win+L) numa sessao com aceite do dono: o video continua, mas mouse e teclado do tecnico ficam PAUSADOS ate o dono
	// desbloquear (privacidade: o tecnico nao digita a senha do dono). Em acesso sem supervisao a injecao no bloqueio e permitida (e o proposito dele).
	EstSeguroBloqueado = "seguro_bloqueado"
)

// EstadoTelaSeguraValido diz se est e um dos estados conhecidos (quem recebe ignora o resto).
func EstadoTelaSeguraValido(est string) bool {
	switch est {
	case EstNormal, EstSeguroAjudante, EstSeguroSemAcesso, EstCapturaFalhando, EstSeguroBloqueado:
		return true
	}
	return false
}

var (
	ErrTamanho = errors.New("mensagem maior que o limite")
	ErrTipo    = errors.New("tipo de mensagem desconhecido")
	ErrNumero  = errors.New("numero invalido (NaN ou infinito)")
	ErrBotao   = errors.New("botao de mouse invalido")
	ErrTecla   = errors.New("tecla desconhecida")
	ErrVersao  = errors.New("versao do protocolo desconhecida")
)

// Decodificar le e valida uma mensagem do DataChannel. Coordenadas fora de 0..1
// sao limitadas (clamp); valores nao finitos sao recusados.
func Decodificar(dados []byte) (Mensagem, error) {
	var m Mensagem
	if len(dados) > TamanhoMax {
		return m, ErrTamanho
	}
	if err := json.Unmarshal(dados, &m); err != nil {
		return m, fmt.Errorf("json invalido: %w", err)
	}
	if m.V != Versao {
		return m, ErrVersao
	}
	for _, v := range []float64{m.X, m.Y, m.DX, m.DY, m.TS} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return m, ErrNumero
		}
	}
	switch m.T {
	case MouseMover:
		m.X, m.Y = Limitar01(m.X), Limitar01(m.Y)
	case MouseBaixo, MouseCima:
		if m.B < 0 || m.B > 4 {
			return m, ErrBotao
		}
		m.X, m.Y = Limitar01(m.X), Limitar01(m.Y)
	case Rolagem:
		if m.DM < 0 || m.DM > 2 {
			m.DM = 0
		}
	case TeclaBaixo, TeclaCima:
		if _, ok := BuscarTecla(m.C); !ok {
			return m, ErrTecla
		}
	case Ping, CtrlAltDel:
	default:
		return m, ErrTipo
	}
	return m, nil
}

// ErrSenha: a mensagem "senha" esta malformada.
var ErrSenha = errors.New("mensagem de senha invalida")

// DecodificarSenha le a mensagem "senha" do tecnico (limite proprio, maior que o da entrada). Qualquer outra coisa e recusada.
func DecodificarSenha(dados []byte) (Mensagem, error) {
	var m Mensagem
	if len(dados) > SenhaTamMax {
		return m, ErrTamanho
	}
	if err := json.Unmarshal(dados, &m); err != nil {
		return m, ErrSenha
	}
	if m.V != Versao || m.T != Senha || m.S == "" || len([]rune(m.S)) > 128 || len(m.CT) > 8 {
		return m, ErrSenha
	}
	return m, nil
}

// ErrAtestado: a mensagem "atestado" esta malformada.
var ErrAtestado = errors.New("mensagem de atestado invalida")

// DecodificarAtestado le a mensagem "atestado" do tecnico (so o formato; quem confere a assinatura e o programa). Qualquer outra coisa e recusada.
func DecodificarAtestado(dados []byte) (Mensagem, error) {
	var m Mensagem
	if len(dados) > AtestadoTamMax {
		return m, ErrTamanho
	}
	if err := json.Unmarshal(dados, &m); err != nil {
		return m, ErrAtestado
	}
	if m.V != Versao || m.T != Atestado || m.Kid == "" || len(m.Kid) > 16 || m.Sess == "" || len(m.Sess) > 64 || m.Imp == "" || len(m.Imp) > 100 ||
		m.Exp <= 0 || m.Sig == "" || len(m.Sig) > 100 {
		return m, ErrAtestado
	}
	return m, nil
}

// --- Sinalizacao (WebSocket) ---

// Tipos de mensagem de sinalizacao. O servidor so repassa oferta, resposta e
// candidato; "par" e "erro" sao gerados pelo proprio servidor e "entrar" e a
// primeira mensagem de todo cliente (o codigo da sala viaja ali, nunca na URL,
// para nao cair em log de proxy ou de servidor).
const (
	SinalEntrar     = "entrar" // {"v":1,"tipo":"entrar","sala":"CODIGO"}
	SinalOferta     = "oferta"
	SinalResposta   = "resposta"
	SinalCandidato  = "candidato"
	SinalPar        = "par"  // {"v":1,"tipo":"par","presente":true|false}
	SinalErro       = "erro" // {"v":1,"tipo":"erro","motivo":"..."}; motivo sempre generico
	SinalTamanhoMax = 64 * 1024

	// MotivoRecusa e a unica mensagem de recusa: igual para codigo invalido,
	// papel ocupado e excesso de tentativas, para nao revelar se a sala existe.
	MotivoRecusa = "entrada recusada"

	// SalaMinimaPadrao e o tamanho minimo do codigo de sala que os servidores
	// aceitam por padrao (codigo aleatorio de 24 caracteres do agente).
	SalaMinimaPadrao = 16
)

// Sinal e o envelope minimo; o conteudo (SDP, candidato ICE) segue opaco.
type Sinal struct {
	V           int             `json:"v"`
	Tipo        string          `json:"tipo"`
	Sala        string          `json:"sala,omitempty"`   // so no sinal Go de laboratorio
	Ticket      string          `json:"ticket,omitempty"` // ticket rr1 (Worker de sinalizacao); nunca vai na URL
	SDP         string          `json:"sdp,omitempty"`
	Candidato   json.RawMessage `json:"candidato,omitempty"`
	Presente    *bool           `json:"presente,omitempty"`
	Motivo      string          `json:"motivo,omitempty"`
	Compromisso string          `json:"compromisso,omitempty"` // na resposta do agente: H(nonce) (A1)
}

// NovoSinal cria um envelope ja na versao atual.
func NovoSinal(tipo string) Sinal { return Sinal{V: Versao, Tipo: tipo} }

// DecodificarSinal le um envelope de sinalizacao e recusa tamanho excessivo,
// JSON invalido e versao desconhecida.
func DecodificarSinal(dados []byte) (Sinal, error) {
	var s Sinal
	if len(dados) > SinalTamanhoMax {
		return s, ErrTamanho
	}
	if err := json.Unmarshal(dados, &s); err != nil {
		return s, fmt.Errorf("json invalido: %w", err)
	}
	if s.V != Versao {
		return s, ErrVersao
	}
	return s, nil
}

// TipoRepassavel diz se o servidor de sinalizacao pode repassar este tipo.
func TipoRepassavel(tipo string) bool {
	switch tipo {
	case SinalOferta, SinalResposta, SinalCandidato:
		return true
	}
	return false
}

// CodigoSalaValido aceita 4 a 32 caracteres de [A-Za-z0-9-].
func CodigoSalaValido(s string) bool {
	if len(s) < 4 || len(s) > 32 {
		return false
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// CodigoSalaForte aceita o codigo valido com pelo menos minimo caracteres.
func CodigoSalaForte(s string, minimo int) bool {
	return CodigoSalaValido(s) && len(s) >= minimo
}
