package ajudante

// Regra pura de quando o servico (SYSTEM, sessao 0) lanca, mantem ou derruba o processo ajudante na sessao do console.

// Alvo descreve a sessao do console agora: ha usuario logado nela?
type Alvo struct {
	Sessao uint32
	SID    string // SID do usuario logado no console ("" = ninguem logado / tela de login)
	Ok     bool   // ha sessao no console
}

// AcaoHelper e a decisao do servico.
type AcaoHelper int

const (
	Manter    AcaoHelper = iota
	Lancar               // nao ha ajudante e ha alvo
	Reiniciar            // o alvo mudou (outra sessao ou outro usuario): derrubar e lancar de novo
	Derrubar             // nao ha mais alvo (logoff): derrubar e esperar
)

// Decidir compara o que esta rodando (rodando=false: nada) com o alvo atual. rodou diz que o processo atual ja foi lancado para o alvo "lancadoPara".
// Processo que morreu sozinho conta como rodando=false (o servico relanca).
func Decidir(rodando bool, lancadoPara Alvo, agora Alvo) AcaoHelper {
	temAlvo := agora.Ok && agora.SID != ""
	switch {
	case !rodando && temAlvo:
		return Lancar
	case !rodando:
		return Manter
	case !temAlvo:
		return Derrubar
	case lancadoPara.Sessao != agora.Sessao || lancadoPara.SID != agora.SID:
		return Reiniciar
	}
	return Manter
}
