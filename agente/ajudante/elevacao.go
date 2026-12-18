package ajudante

// Entrada em janela de administrador na area comum (0.6.1).
//
// Problema (UIPI, Windows): o programa do usuario roda em integridade MEDIA e o SendInput dele nao chega a uma janela de integridade ALTA (programa
// aberto "como administrador", por exemplo o PowerShell elevado que o UAC acabou de liberar). O tecnico ve a janela (a captura local enxerga) mas nao
// consegue clicar nem digitar. Quem consegue e um processo de integridade igual ou maior: o ajudante (SYSTEM). E o mesmo papel do servico do AnyDesk.
//
// MUDANCA DA REGRA A2: antes o ajudante so injetava em Winlogon e Screen-saver. Agora tambem injeta na area "Default", mas SOMENTE se ELE MESMO
// verificar, a cada injecao (cache curto), que a janela em primeiro plano pertence a um processo da mesma sessao do console, de integridade ALTA ou
// maior, e que nao e processo de sessao 0. O ajudante NAO confia no programa para decidir (o programa so escolhe para onde mandar; quem autoriza e o
// ajudante). O tecnico ja tem controle autorizado pelo dono; isto so evita que o UIPI o impeca de usar uma janela que o proprio dono elevou. A captura
// continua restrita a Winlogon e Screen-saver (a captura local do programa ja ve as janelas elevadas).

// Integridade e o nivel de integridade obrigatorio (MIC) de um processo.
type Integridade int

const (
	IntegDesconhecida Integridade = iota // nao deu para ler
	IntegBaixa
	IntegMedia
	IntegAlta
	IntegSistema
)

func (i Integridade) String() string {
	switch i {
	case IntegBaixa:
		return "baixa"
	case IntegMedia:
		return "media"
	case IntegAlta:
		return "alta"
	case IntegSistema:
		return "sistema"
	}
	return "desconhecida"
}

// IntegridadeDoRID traduz o ultimo sub-autoridade do SID de integridade (SECURITY_MANDATORY_*_RID: 0x1000 baixa, 0x2000 media, 0x3000 alta,
// 0x4000 sistema). Valores intermediarios sao arredondados para baixo ao nivel conhecido; abaixo de 0x1000 conta como baixa.
func IntegridadeDoRID(rid uint32) Integridade {
	switch {
	case rid >= 0x4000:
		return IntegSistema
	case rid >= 0x3000:
		return IntegAlta
	case rid >= 0x2000:
		return IntegMedia
	default:
		return IntegBaixa
	}
}

// Janela descreve o dono da janela em primeiro plano.
type Janela struct {
	Valida bool        // havia janela e o dono foi identificado (o programa pode marcar Valida com Integ alta quando o acesso foi negado)
	Integ  Integridade // integridade do processo dono
	Sessao uint32      // sessao do processo dono
}

// JanelaMaisAltaQueOPrograma e a decisao do PROGRAMA: mandar a entrada ao ajudante porque o SendInput local nao alcancaria a janela (UIPI).
// minha desconhecida conta como media (o programa do usuario).
func JanelaMaisAltaQueOPrograma(j Janela, minha Integridade) bool {
	if !j.Valida {
		return false
	}
	if minha == IntegDesconhecida {
		minha = IntegMedia
	}
	return j.Integ > minha
}

// JanelaElevadaDoConsole e a regra do AJUDANTE para a area comum: janela identificada, da MESMA sessao do console (e nunca a sessao 0), de integridade
// alta ou maior. Janela de outra sessao, de sessao 0 (servicos), de integridade media/baixa ou nao identificada: falso.
func JanelaElevadaDoConsole(j Janela, sessaoConsole uint32) bool {
	return j.Valida && sessaoConsole != 0 && j.Sessao == sessaoConsole && j.Integ >= IntegAlta
}

// InjecaoPermitida e a regra completa do ajudante para injetar: lista fechada da tela segura (PermitidoAoAjudante) OU area "Default" com janela
// elevada do console (JanelaElevadaDoConsole). Qualquer outro nome de area (vazio, criada por outro programa) e recusado.
func InjecaoPermitida(nomeDesktop string, j Janela, sessaoConsole uint32) bool {
	if PermitidoAoAjudante(nomeDesktop) {
		return true
	}
	if igual(nomeDesktop) == "default" {
		return JanelaElevadaDoConsole(j, sessaoConsole)
	}
	return false
}
