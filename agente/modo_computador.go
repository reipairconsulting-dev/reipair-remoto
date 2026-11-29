package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/servico"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Modo computador (2.3.65.25, R1 a R3): o programa abre sem cadastro e sem pedir dados de conexao. Mostra o ID de 9 digitos, mantem a presenca no
// servidor e, quando chega um pedido ASSINADO pelo servidor, pergunta Aceitar/Recusar com a loja e o tecnico conferidos. Aceitou: entra na sessao ja
// existente (WebRTC, codigo de verificacao, liberado, video) com as travas de sempre (faixa de aviso, controle numa segunda pergunta).

const versaoPrograma = "0.3.1-r3b"

// telaPrincipal e a janela do programa (Win32 no Windows; console nos testes e fora dele).
type telaPrincipal interface {
	Mostrar(id, estado string)
	Estado(estado string)
	Aceitos(linhas []string) // lojas e tecnicos ja aceitos neste computador (aceitos.go)
	Fim() <-chan struct{}
	Fechar()
}

// pastaDados: o programa PORTATIL guarda a identidade no perfil do usuario (%LOCALAPPDATA%\ReiPair\Remoto; a pasta herda a ACL do usuario e a chave
// e protegida pela DPAPI do usuario). A instalacao como servico migra a identidade para a pasta de maquina na etapa R7.
func pastaDados() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		if base, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(base, "ReiPair", "Remoto"), nil
}

// fonteComputador entrega o ticket do aceite na primeira conexao e, nas seguintes, pede ticket novo a Edge (prova de posse da chave do computador).
type fonteComputador struct {
	comp     *Computador
	sessao   string
	mu       sync.Mutex
	primeiro string
}

func (f *fonteComputador) Proximo(ctx context.Context) (string, error) {
	f.mu.Lock()
	t := f.primeiro
	f.primeiro = ""
	f.mu.Unlock()
	if t != "" {
		return t, nil
	}
	return f.comp.TicketSessao(ctx, f.sessao)
}

func esperar(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// executarSessao roda a sinalizacao e a sessao WebRTC ate o fim da sessao por pedido; reconecta com espera crescente se a rede cair no meio.
func executarSessao(ctx context.Context, cfg config, amb ambiente) {
	defer amb.aviso.Atualizar(false, false)
	bo := novoBackoff(time.Second, 15*time.Second)
	falhas := 0
	for ctx.Err() == nil {
		inicio := time.Now()
		err := rodar(cfg, amb)
		if errors.Is(err, errSessaoTerminou) || errors.Is(err, errSessaoNegada) || errors.Is(err, errSessaoIndisp) || errors.Is(err, errTicketEsgotado) {
			return
		}
		if time.Since(inicio) > 30*time.Second {
			bo.zerar()
			falhas = 0
		} else if falhas++; falhas >= 8 {
			log.Print("sessao abandonada: a sinalizacao nao se firmou")
			return
		}
		d := bo.proxima()
		log.Printf("sinalizacao: %v (nova tentativa em %s)", err, d)
		if !esperar(ctx, d) {
			return
		}
	}
}

func rodarComputador(c config) {
	tela := abrirJanelaPrincipal()
	defer tela.Fechar()
	ctx, cancelar := context.WithCancel(context.Background())
	defer cancelar()
	go func() { <-tela.Fim(); cancelar() }()

	pasta, err := pastaDados()
	if err != nil {
		tela.Mostrar("", "Não foi possível abrir a pasta de dados deste usuário.")
		<-tela.Fim()
		return
	}
	if !construcaoDeTeste {
		configurarLog(pasta) // producao abre sem console (-H=windowsgui): o log vai para remoto.log (tamanho limitado)
	}
	tela.Aceitos(linhasAceitos(lerAceitos(pasta)))
	chave, err := ChaveLocal(pasta, dispositivo.CofreDPAPIUsuario{})
	if err != nil {
		log.Printf("identidade: %v", err)
		tela.Mostrar("", "Não foi possível guardar a identidade deste computador.")
		<-tela.Fim()
		return
	}
	edge := c.edge
	if edge == "" {
		edge = baseEdgeProducao
	}
	comp := &Computador{Edge: &clienteEdge{Base: edge, HTTP: novoClienteEdgeProducao().HTTP}, Chave: chave, Pasta: pasta, Versao: versaoPrograma, HostAPI: hostDaBase(edge)}

	// R1: o ID aparece assim que o servidor responde; sem internet o programa avisa e tenta de novo (espera crescente).
	bo := novoBackoff(2*time.Second, 60*time.Second)
	for {
		err := comp.Registrar(ctx)
		if err == nil {
			break
		}
		log.Printf("registro: %v", err)
		tela.Mostrar("", "Sem conexão, tentando de novo...")
		if !esperar(ctx, bo.proxima()) {
			return
		}
	}
	idTexto := FormatarID(comp.IDPublico())
	tela.Mostrar(idTexto, "Conectando ao servidor...")

	base := c
	base.computador = true
	base.entrada = false
	amb0, err := prepararAmbiente(&base)
	if err != nil {
		tela.Mostrar(idTexto, "Este computador não tem monitor para compartilhar.")
		<-tela.Fim()
		return
	}

	at := &Atendedor{Comp: comp, Publicas: servidor.Publicas, Confirmar: confirmarPedidoLocal}
	at.AoAceitar = func(p servidor.Pedido) {
		tela.Aceitos(linhasAceitos(registrarAceito(pasta, p.Loja, p.Tecnico, time.Now())))
	}
	at.Iniciar = func(sessao, ticket string, controle bool) {
		cfg := base
		cfg.entrada = controle
		cfg.sessaoUnica = true
		cfg.fonte = &fonteComputador{comp: comp, sessao: sessao, primeiro: ticket}
		amb := amb0
		amb.aviso = novoAviso() // um aviso novo por sessao (a faixa fecha no fim)
		amb.injetor, amb.confirmar = nil, nil
		if controle {
			amb.injetor = entrada.NovoSendInput()
			amb.confirmar = confirmarControleLocal // o controle continua sendo uma segunda pergunta (S3)
		}
		amb.aviso.Atualizar(false, false)
		tela.Estado("Sessão em andamento. Uma faixa de aviso fica no topo da tela.")
		executarSessao(ctx, cfg, amb)
		tela.Estado("Pronto: o técnico pode pedir acesso com o ID acima.")
	}

	d := destinos.Producao()
	if c.presenca != "" {
		d.PresencaURL = c.presenca
	}
	p := &servico.Presenca{
		Canal: servico.CanalWS{D: d, Subprotocolos: func() []string {
			cred, err := comp.Credencial(ctx)
			if err != nil {
				log.Printf("credencial: %v", err)
				return []string{"reipair.pres.v1"}
			}
			return []string{"reipair.pres.v1", cred}
		}},
		Host:          d.HostPresencaV(),
		Chave:         chave,
		DispositivoID: comp.ComputadorID(),
		AoPedido:      func(ped servidor.Pedido) { at.Tratar(ctx, ped) },
		AoConectar:    func() { tela.Estado("Pronto: o técnico pode pedir acesso com o ID acima.") },
		AoDesconectar: func(error) { tela.Estado("Sem conexão com o servidor, reconectando...") },
		Log:           log.Printf,
	}
	_ = p.Rodar(ctx) // reconecta com espera crescente (1 s a 30 s) ate a janela ser fechada
}
