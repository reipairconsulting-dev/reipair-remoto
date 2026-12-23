package main

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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

const versaoPrograma = "0.8.0"

// telaPrincipal e a janela do programa (Win32 no Windows; console nos testes e fora dele).
type telaPrincipal interface {
	Mostrar(id, estado string)
	Estado(estado string)
	Aceitos(linhas []string)                          // lojas e tecnicos ja aceitos neste computador (aceitos.go)
	SemSupervisao(cmd comandosSemSup, e estadoSemSup) // acesso sem supervisao (senha, lojas autorizadas, inicio com o Windows)
	AtualizarSemSup(e estadoSemSup)
	LiberarFirewall(f func()) // botao "Liberar no firewall"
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
	if cfg.sessaoUnica && cfg.espera == nil {
		cfg.espera = novaEspera(prazoVolta)
	}
	var acabou <-chan struct{}
	if esp := cfg.espera; esp != nil {
		acabou = esp.fim
		defer esp.Descartar()
	}
	bo := novoBackoff(time.Second, 15*time.Second)
	falhas := 0
	for ctx.Err() == nil {
		inicio := time.Now()
		err := rodar(cfg, amb)
		if errors.Is(err, errSessaoTerminou) || errors.Is(err, errSessaoNegada) || errors.Is(err, errSessaoIndisp) || errors.Is(err, errTicketEsgotado) {
			return
		}
		if cfg.espera != nil && cfg.espera.Acabou() {
			return // a espera terminou com a sinalizacao fora do ar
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
		select {
		case <-ctx.Done():
			return
		case <-acabou:
			return
		case <-time.After(d):
		}
	}
}

func rodarComputador(c config) {
	if !instanciaUnica() {
		log.Print("outra copia do ReiPair Remoto ja esta aberta nesta sessao: esta saira")
		avisarJaAberto()
		return
	}
	tela := abrirJanelaPrincipal(c.minimizado)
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
	if !noPacote() { // o pacote da Store nao pede elevacao
		tela.LiberarFirewall(liberarFirewallPeloBotao)
		go verificarFirewallNaAbertura(pasta)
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

	// Acesso sem supervisao (portatil): senha local (Argon2id, DPAPI do usuario), lojas autorizadas e inicio junto com o Windows.
	ss := novaSemSupervisao(pasta, dispositivo.CofreDPAPIUsuario{}, novoInicioAutomatico())
	painel := &painelSemSup{comp: comp, ss: ss, tela: tela, ctx: ctx}
	tela.SemSupervisao(painel, painel.estado(""))

	at := &Atendedor{Comp: comp, Publicas: servidor.Publicas, Confirmar: confirmarPedidoLocal, SemSup: ss, PerguntarPermitir: perguntarPermitirSemSupervisao}
	at.AoAceitar = func(p servidor.Pedido) {
		tela.Aceitos(linhasAceitos(registrarAceito(pasta, p.Loja, p.Tecnico, time.Now())))
		tela.AtualizarSemSup(painel.estado("")) // o aceite pode ter autorizado a loja
	}
	var pedidoAtual atomic.Pointer[servidor.Pedido]
	at.AntesDeIniciar = func(p servidor.Pedido) { pp := p; pedidoAtual.Store(&pp) }
	// 0.7: primeiro tenta o backend SYSTEM por conexao (pelo porteiro do servico); se o porteiro ou o backend falharem antes do "pronto" (copia portatil,
	// servico parado, instalacao nao confiavel), a sessao roda local como na 0.6 (plano B).
	tentarBackend := func(sessao, ticket string, controle, semSup bool, loja string) bool {
		ped := pedidoAtual.Load()
		if ped == nil || noPacote() { // o pacote da Store nao tem o servico: sessao local direto, sem procurar o porteiro
			return false
		}
		ui := &uiPrograma{novoAviso: novoAviso, tela: tela, ss: ss, comp: comp, chave: chave, sessao: sessao, ctx: ctx}
		tela.Estado("Sessão em andamento. Uma faixa de aviso fica no topo da tela.")
		usou := iniciarSessaoComBackend(ctx, abridorBackendReal(), paramsBackend{Pedido: *ped, Sessao: sessao, Ticket: ticket, Controle: controle,
			SemSup: semSup, Loja: loja, TOTP: semSup && ss.TOTPAtivo(), DefinirEspera: at.DefinirEspera}, ui)
		if usou {
			tela.Estado("Pronto: o técnico pode pedir acesso com o ID acima.")
		}
		return usou
	}
	at.IniciarSemSup = func(sessao, ticket string, controle bool, loja string) {
		if tentarBackend(sessao, ticket, controle, true, loja) {
			return
		}
		cfg := base
		cfg.entrada = controle
		cfg.sessaoUnica = true
		cfg.espera = novaEspera(prazoVolta)
		at.DefinirEspera(cfg.espera.Interromper)
		cfg.fonte = &fonteComputador{comp: comp, sessao: sessao, primeiro: ticket}
		cfg.semSup = &semSupSessao{
			Loja: loja, Verificar: ss.Verificar, TOTP: ss.TOTPAtivo(),
			// Passo 7 de 2.3.65.25.7: atestado do tecnico conferido com a chave FIXA do servidor e a impressao DTLS do programa assinada com a chave do computador.
			Publicas: servidor.Publicas,
			AssinarImpressao: func(sessaoID, impressao string, carimbo int64) ([]byte, error) {
				return chave.AssinarImpressaoDTLS(comp.ComputadorID(), sessaoID, impressao, carimbo)
			},
			Resultado: func(correta bool) {
				cctx, cancel := context.WithTimeout(ctx, edgePrazo)
				defer cancel()
				if err := comp.SenhaResultado(cctx, sessao, correta); err != nil {
					log.Printf("aviso de senha ao servidor: %v", err)
				}
			},
		}
		amb := amb0
		amb.aviso = novoAviso()
		amb.injetor, amb.confirmar = nil, nil
		amb.faixaSem = faixaSemSupervisao
		fimAjudante := prepararTelaSegura(&amb, controle, entrada.NovoSendInput(), pedidoAtual.Load())
		amb.aviso.Atualizar(false, false)
		tela.Estado("Sessão sem supervisão em andamento. Uma faixa de aviso fica no topo da tela.")
		executarSessao(ctx, cfg, amb)
		fimAjudante()
		tela.Estado("Pronto: o técnico pode pedir acesso com o ID acima.")
	}
	at.Iniciar = func(sessao, ticket string, controle bool) {
		if tentarBackend(sessao, ticket, controle, false, "") {
			return
		}
		cfg := base
		cfg.entrada = controle
		cfg.sessaoUnica = true
		cfg.espera = novaEspera(prazoVolta)
		at.DefinirEspera(cfg.espera.Interromper)
		cfg.fonte = &fonteComputador{comp: comp, sessao: sessao, primeiro: ticket}
		amb := amb0
		amb.aviso = novoAviso() // um aviso novo por sessao (a faixa fecha no fim)
		amb.injetor, amb.confirmar = nil, nil
		fimAjudante := prepararTelaSegura(&amb, controle, entrada.NovoSendInput(), pedidoAtual.Load())
		if controle {
			amb.confirmar = confirmarControleLocal // o controle continua sendo uma segunda pergunta (S3)
		}
		amb.aviso.Atualizar(false, false)
		tela.Estado("Sessão em andamento. Uma faixa de aviso fica no topo da tela.")
		executarSessao(ctx, cfg, amb)
		fimAjudante()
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

// painelSemSup liga os botoes da janela a regra (semsupervisao.go) e ao servidor. Cada acao que muda o que o servidor pode fazer e uma acao ASSINADA
// com a chave do computador (prova de posse); se o servidor nao confirma, o programa desfaz o passo local para os dois lados nao divergirem.
type painelSemSup struct {
	comp *Computador
	ss   *SemSupervisao
	tela telaPrincipal
	ctx  context.Context
}

func (p *painelSemSup) estado(msg string) estadoSemSup {
	var nomes []string
	for _, l := range p.ss.Lojas() {
		nomes = append(nomes, l.Loja)
	}
	return estadoSemSup{TemSenha: p.ss.TemSenha(), Lojas: nomes, Inicio: p.ss.InicioLigado(), Mensagem: msg}
}

func (p *painelSemSup) prazo() (context.Context, context.CancelFunc) {
	return context.WithTimeout(p.ctx, edgePrazo)
}

func (p *painelSemSup) Criar(senha, confirmacao string, inicio bool) error {
	aviso, err := p.ss.Criar(p.comp.ComputadorID(), senha, confirmacao, inicio)
	if err != nil {
		return err
	}
	ctx, cancel := p.prazo()
	defer cancel()
	if err := p.comp.ConfigurarSenha(ctx, true); err != nil {
		_ = p.ss.Remover() // sem o servidor ciente, a senha nao serve: desfaz
		return errors.New("não foi possível avisar o servidor; confira a internet e tente de novo")
	}
	msg := "Senha criada. Agora, quando uma loja pedir acesso, você poderá permitir que ela entre sem supervisão."
	if aviso != "" {
		msg = aviso
	}
	p.tela.AtualizarSemSup(p.estado(msg))
	return nil
}

func (p *painelSemSup) Remover() error {
	ctx, cancel := p.prazo()
	defer cancel()
	if err := p.comp.ConfigurarSenha(ctx, false); err != nil {
		return errors.New("sem conexão com o servidor; tente de novo")
	}
	if err := p.ss.Remover(); err != nil {
		return err
	}
	p.tela.AtualizarSemSup(p.estado("Senha removida. Toda loja volta a precisar do seu Aceitar."))
	return nil
}

func (p *painelSemSup) TirarLoja(loja string) error {
	ref := ""
	for _, l := range p.ss.Lojas() {
		if l.Loja == loja {
			ref = l.Ref
		}
	}
	if ref != "" {
		ctx, cancel := p.prazo()
		defer cancel()
		if err := p.comp.RetirarLoja(ctx, ref); err != nil {
			return errors.New("sem conexão com o servidor; tente de novo")
		}
	}
	p.ss.Tirar(loja)
	msg := "Loja tirada: ela volta a precisar do seu Aceitar."
	if ref == "" {
		msg = "Loja tirada deste computador. Para tirá-la também no servidor, remova a senha."
	}
	p.tela.AtualizarSemSup(p.estado(msg))
	return nil
}

func (p *painelSemSup) DefinirInicio(ligar bool) error {
	if err := p.ss.DefinirInicio(ligar); err != nil {
		p.tela.AtualizarSemSup(p.estado(""))
		return err
	}
	return nil
}

// prepararTelaSegura liga o acompanhamento da area de trabalho segura (UAC, "Seguranca do Windows", Ctrl+Alt+Del, bloqueio) a esta sessao: cria o seguidor,
// poe o injetor que roteia a entrada e, QUANDO O VIDEO FOR LIBERADO (o dono confirmou o codigo, ou a senha do acesso sem supervisao foi aceita), conecta ao
// ajudante do servico (se estiver instalado) apresentando o PEDIDO ja conferido. Antes disso o pedido assinado nao sai do programa. Sem ajudante (copia portatil,
// servico parado, falha) a sessao segue normal e o tecnico e AVISADO quando a tela segura abrir. Devolve a funcao que encerra tudo no fim da sessao.
func prepararTelaSegura(amb *ambiente, controle bool, local entrada.Injetor, ped *servidor.Pedido) func() {
	if noPacote() {
		ped = nil // sem o servico nao ha ajudante a procurar; o tecnico continua avisado quando a tela segura abrir
	}
	return prepararTelaSeguraCom(amb, controle, local, ped, abrirCanalAjudante)
}

func prepararTelaSeguraCom(amb *ambiente, controle bool, local entrada.Injetor, ped *servidor.Pedido, abrir func() (io.ReadWriteCloser, error)) func() {
	seg := novoSeguidor(observarDesktopEntrada, nil)
	seg.elevada = janelaElevadaParaOPrograma
	amb.seguidor = seg
	if controle {
		amb.injetor = novoInjetorRoteado(local, seg)
	}
	if ped != nil {
		var uma sync.Once
		pedido := *ped
		amb.aoLiberar = func() {
			uma.Do(func() {
				go func() {
					c, err := conectarAjudante(abrir, pedido)
					if err != nil {
						log.Printf("ajudante da tela segura indisponivel (%v): o tecnico sera avisado quando a tela segura abrir", err)
						return
					}
					// A5: se a sessao terminou enquanto a conexao era feita, DefinirAjudante fecha a conexao na hora (nada fica orfao).
					if !seg.DefinirAjudante(c) {
						log.Print("ajudante da tela segura: a sessao ja terminou; conexao fechada")
						return
					}
					log.Print("ajudante da tela segura conectado")
				}()
			})
		}
	}
	return seg.Encerrar
}
