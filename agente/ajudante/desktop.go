// Package ajudante reune a parte PURA do acesso a tela segura do Windows (0.6.0): qual area de trabalho seguir, a maquina de estados da captura, o
// formato do canal entre o programa e o ajudante do servico e a regra de autorizacao do ajudante. Nada aqui chama o Windows; os adaptadores ficam em
// arquivos *_windows.go do agente (build tag), para que tudo isto seja testado em qualquer computador.
//
// Por que existe: UAC, "Seguranca do Windows" (Windows Hello), Ctrl+Alt+Del e bloqueio aparecem na area de trabalho SEGURA (Winlogon). O programa
// comum roda na sessao do usuario e nao consegue duplicar a tela nem injetar entrada la (DXGI 0x80070005, BitBlt falhando). Um processo SYSTEM na
// sessao do console consegue (docs: DuplicateOutput exige LocalSystem na area segura; OpenInputDesktop/SetThreadDesktop). O ajudante e esse processo.
package ajudante

// Desktop e a classe da area de trabalho que recebe a entrada agora.
type Desktop int

const (
	DesktopDesconhecido Desktop = iota // nao deu para saber (erro diferente de acesso negado): mantem o que ja estava
	DesktopPadrao                      // "Default": a area de trabalho comum do usuario
	DesktopSeguro                      // "Winlogon" (UAC, Ctrl+Alt+Del, bloqueio, login) ou qualquer area que o usuario nao consegue abrir
	DesktopProtetor                    // "Screen-saver"
)

func (d Desktop) String() string {
	switch d {
	case DesktopPadrao:
		return "padrao"
	case DesktopSeguro:
		return "seguro"
	case DesktopProtetor:
		return "protetor"
	}
	return "desconhecido"
}

// Codigos de erro do Windows que importam (valores fixos da API; evita importar o Windows aqui).
const (
	ErroNenhum         uint32 = 0
	ErroAcessoNegado   uint32 = 5 // ERROR_ACCESS_DENIED
	ErroAcessoNegadoHR uint32 = 0x80070005
)

// Classificar traduz o resultado de OpenInputDesktop + GetUserObjectInformation (nome da area e codigo de erro) na classe do desktop.
//
// Regra: um processo de usuario NAO consegue abrir a area Winlogon (OpenInputDesktop falha com acesso negado) enquanto ela recebe a entrada; esse e o
// sinal confiavel de "tela segura", mesmo sem saber o nome. Outro erro nao diz nada: DesktopDesconhecido (quem chama mantem o estado).
func Classificar(nome string, codigoErro uint32) Desktop {
	if codigoErro == ErroAcessoNegado || codigoErro == ErroAcessoNegadoHR {
		return DesktopSeguro
	}
	if codigoErro != ErroNenhum {
		return DesktopDesconhecido
	}
	switch igual(nome) {
	case "default":
		return DesktopPadrao
	case "winlogon":
		return DesktopSeguro
	case "screen-saver":
		return DesktopProtetor
	}
	// Nome que nao conhecemos (ex.: area criada por outro programa): trata como protegida em vez de supor que e a comum.
	if nome != "" {
		return DesktopSeguro
	}
	return DesktopDesconhecido
}

// PermitidoAoAjudante e a regra do AJUDANTE (SYSTEM) para capturar e injetar: lista FECHADA, so "Winlogon" e "Screen-saver" (sem diferenciar maiusculas).
// Qualquer outro nome (inclusive vazio, "Default" e areas criadas por outros programas) e recusado. Classificar NAO serve de regra de autorizacao: ela e
// usada tambem pelo programa do usuario so para AVISAR que a tela e segura, e la nome desconhecido tratado como seguro e o lado conservador (mostra o aviso).
func PermitidoAoAjudante(nome string) bool {
	switch igual(nome) {
	case "winlogon", "screen-saver":
		return true
	}
	return false
}

// PermitidoAoBackend e a regra do BACKEND SYSTEM por conexao (0.7): lista FECHADA com as tres areas de trabalho que recebem a entrada numa sessao
// interativa, "Default" (a comum), "Winlogon" (UAC, Ctrl+Alt+Del, bloqueio, login) e "Screen-saver", sem diferenciar maiusculas. Qualquer outro nome
// (vazio, area criada por outro programa) e recusado: o backend nao se prende ao que nao conhece.
func PermitidoAoBackend(nome string) bool {
	switch igual(nome) {
	case "default", "winlogon", "screen-saver":
		return true
	}
	return false
}

func igual(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Fonte diz de onde vem o video e para onde vai a entrada.
type Fonte int

const (
	FonteLocal    Fonte = iota // captura e entrada do proprio programa (area comum)
	FonteAjudante              // captura e entrada pelo ajudante do servico (tela segura)
	FonteNenhuma               // tela segura sem ajudante: nao ha como capturar; espera voltar
)

func (f Fonte) String() string {
	switch f {
	case FonteAjudante:
		return "ajudante"
	case FonteNenhuma:
		return "nenhuma"
	}
	return "local"
}
