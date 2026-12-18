package ajudante

import "github.com/reipair/reipair-remoto/protocolo"

// Parametros da maquina (em observacoes, uma a cada ~100 ms no laco de captura).
const (
	// ConfirmacoesParaVoltar: quantas observacoes seguidas de "area comum" antes de sair da tela segura. Evita ir e voltar enquanto o UAC
	// escurece a tela ou fecha (a troca para a area segura e imediata; a volta espera um instante).
	ConfirmacoesParaVoltar = 2
	// FalhasParaAvisar: capturas locais seguidas que falharam, com a area comum ativa, antes de avisar "captura_falhando" (~300 ms a 10 fps).
	FalhasParaAvisar = 3
)

// Observacao e o que o laco de captura viu neste instante.
type Observacao struct {
	Desktop     Desktop // classe do desktop de entrada
	AjudanteOK  bool    // ha conexao autorizada com o ajudante do servico
	FalhasLocal int     // capturas locais seguidas que falharam
}

// Decisao e a resposta da maquina: de onde capturar, o que avisar ao tecnico e se e preciso recriar a captura.
type Decisao struct {
	Fonte   Fonte
	Aviso   string // um dos protocolo.Est*
	Recriar bool   // a fonte mudou: fechar e recriar capturador (DXGI/GDI) e codificador no novo desktop
	Mudou   bool   // o aviso mudou desde a decisao anterior (so entao vale mandar mensagem ao tecnico)
}

// Maquina segue a area de trabalho e decide a fonte. Nao e segura para uso concorrente: so o laco de captura a usa.
type Maquina struct {
	fonte    Fonte
	aviso    string
	voltando int
	iniciada bool
}

// Passo aplica uma observacao e devolve a decisao.
//
//	area comum              -> FonteLocal, "normal" (ou "captura_falhando" se a captura local falha em sequencia)
//	tela segura + ajudante  -> FonteAjudante, "seguro_ajudante"
//	tela segura sem ajudante-> FonteNenhuma, "seguro_sem_acesso" (nao martela BitBlt/DXGI; espera voltar)
//	desconhecido            -> mantem tudo como estava
func (m *Maquina) Passo(o Observacao) Decisao {
	alvoFonte, alvoAviso := m.fonte, m.aviso
	if !m.iniciada {
		alvoFonte, alvoAviso = FonteLocal, protocolo.EstNormal
	}
	switch o.Desktop {
	case DesktopPadrao:
		m.voltando++
		if m.fonte == FonteLocal || m.voltando >= ConfirmacoesParaVoltar || !m.iniciada {
			alvoFonte, alvoAviso = FonteLocal, protocolo.EstNormal
			if o.FalhasLocal >= FalhasParaAvisar {
				alvoAviso = protocolo.EstCapturaFalhando
			}
		}
	case DesktopSeguro, DesktopProtetor:
		m.voltando = 0
		if o.AjudanteOK {
			alvoFonte, alvoAviso = FonteAjudante, protocolo.EstSeguroAjudante
		} else {
			alvoFonte, alvoAviso = FonteNenhuma, protocolo.EstSeguroSemAcesso
		}
	default:
		// Sem informacao: nada muda (primeira chamada cai no padrao).
	}
	d := Decisao{Fonte: alvoFonte, Aviso: alvoAviso}
	d.Recriar = m.iniciada && alvoFonte != m.fonte
	d.Mudou = !m.iniciada && alvoAviso != protocolo.EstNormal || m.iniciada && alvoAviso != m.aviso
	m.fonte, m.aviso, m.iniciada = alvoFonte, alvoAviso, true
	return d
}
