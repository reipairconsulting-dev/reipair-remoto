// Agente do E0: captura o monitor principal, codifica em VP8 (libvpx via cgo) e
// envia por WebRTC (pion). Recebe mouse e teclado pelo DataChannel "entrada" e
// injeta com SendInput, mas so com a flag -entrada E depois de o dono do
// computador responder "Sim" numa caixa local a cada sessao. Prototipo de teste.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"log"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/kbinani/screenshot"
	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
)

type config struct {
	sinal        string
	sala         string
	ticket       string
	computador   bool                // modo AnyDesk (2.3.65.25): ID de 9 digitos, presenca e janela Aceitar/Recusar; e o PADRAO em producao
	presenca     string              // endereco da presenca (so teste; em producao vem de destinos)
	sessaoUnica  bool                // sessao por pedido: termina quando o tecnico sai de vez (e nao ha ticket novo)
	espera       *esperaTecnico      // presenca do tecnico na sessao por pedido (executarSessao cria se faltar); nulo fora dela
	parear       bool                // pareamento colado (2.3.65.21, obsoleto no fluxo padrao): cola os dados de conexao, consentimento local, ticket novo por conexao
	edge         string              // base das Edge Functions (fixa em producao)
	certificado  *webrtc.Certificate // A3: um certificado DTLS por conexao de sinalizacao (so com -ticket)
	verif        *verificacao        // A1/A2: compromisso e codigo da sessao em curso (so com -ticket)
	semSup       *semSupSessao       // acesso sem supervisao: senha pelo DataChannel no lugar da confirmacao do codigo (nulo = sessao assistida)
	ajudante     bool                // modo AJUDANTE da tela segura: so o servico o lanca (SYSTEM, sessao do console); sem janela, sem rede
	backend      bool                // modo BACKEND SYSTEM por conexao (0.7): so o porteiro (servico) o lanca, SYSTEM na sessao do console, sem janela
	canalBackend string              // nome do pipe de controle do porteiro (so com -backend)
	liberarFW    bool                // so cria as regras do Firewall (relancado elevado) e sai
	sair         bool                // so pede a saida limpa da instancia em execucao e sai (o instalador o chama antes de copiar/apagar)
	ligarInicio  bool                // so liga o inicio junto com o Windows (HKCU Run) e sai: o instalador o chama COMO O USUARIO original, nunca elevado
	minimizado   bool                // abre a janela minimizada (inicio junto com o Windows)
	fonte        FonteTicket         // nao nulo quando -ticket: entra no Worker com o ticket rr1
	fps          int
	kbps         int
	maxLargura   int
	monitor      int
	cpuUsed      int
	threads      int
	entrada      bool
	stun         string
	captura      string
	resiliente   bool
	dropFrame    int
	maxQ         int
	adaptativo   bool
	cursor       bool
	keepalive    time.Duration
}

const (
	pongEspera    = 45 * time.Second // sem pong nem mensagem por isso: sinalizacao morta
	pingIntervalo = 15 * time.Second
	escritaPrazo  = 5 * time.Second
)

func main() {
	var c config
	registrarFlagsLab(&c) // producao: sinal fixo e so pareamento; -sinal/-sala/-ticket/-parear/-edge so no build de teste
	flag.IntVar(&c.fps, "fps", 30, "quadros por segundo alvo")
	flag.IntVar(&c.kbps, "kbps", 3000, "taxa de bits alvo do VP8 (kbps)")
	flag.IntVar(&c.maxLargura, "max-largura", 1920, "reduz a captura se a largura passar disso (0 = nativo)")
	flag.IntVar(&c.monitor, "monitor", -1, "indice do monitor (-1 = principal)")
	flag.IntVar(&c.cpuUsed, "cpu-used", 8, "velocidade do VP8 (0 a 16; maior = mais rapido e menos qualidade)")
	flag.IntVar(&c.threads, "threads", 2, "threads do codificador VP8")
	flag.BoolVar(&c.entrada, "entrada", false, "permite o controle de mouse e teclado (SendInput); mesmo assim cada sessao pergunta ao dono do computador")
	flag.StringVar(&c.stun, "stun", "stun:stun.l.google.com:19302", "servidor STUN (vazio = so rede local)")
	flag.StringVar(&c.captura, "captura", "dxgi", "metodo de captura: dxgi (Desktop Duplication; cai para GDI sozinho se faltar), gdi (BitBlt) ou kbinani")
	flag.BoolVar(&c.resiliente, "resiliente", false, "modo resiliente a erro da libvpx (menos eficiente; a perda ja e coberta por NACK e PLI)")
	flag.IntVar(&c.dropFrame, "drop", 0, "limiar de descarte de quadros do controle de taxa (0 = nunca descarta)")
	flag.IntVar(&c.maxQ, "max-q", 52, "quantizador maximo do VP8 (0 a 63)")
	flag.BoolVar(&c.adaptativo, "adaptativo", true, "taxa de bits adaptativa (tela parada, escritorio, video, perda)")
	flag.BoolVar(&c.cursor, "cursor", true, "desenha o ponteiro do mouse no video (o DXGI nao captura)")
	flag.DurationVar(&c.keepalive, "keepalive", time.Second, "intervalo do quadro de manutencao com a tela parada")
	flag.BoolVar(&c.minimizado, "minimizado", false, "abre a janela minimizada na barra de tarefas (usado pelo inicio junto com o Windows)")
	flag.BoolVar(&c.ajudante, "ajudante-seguro", false, "uso interno do servico: ajudante da tela segura (UAC, Seguranca do Windows, Ctrl+Alt+Del); recusa rodar fora de SYSTEM")
	flag.BoolVar(&c.backend, "backend", false, "uso interno do servico (porteiro): backend SYSTEM de UMA conexao, com a propria sessao WebRTC; recusa rodar fora de SYSTEM")
	flag.StringVar(&c.canalBackend, "canal", "", "uso interno do servico: nome do pipe de controle do porteiro (so com -backend)")
	flag.BoolVar(&c.liberarFW, "liberar-firewall", false, "cria as regras do Firewall do Windows para este executavel (exige administrador) e sai")
	flag.BoolVar(&c.ligarInicio, "ligar-inicio", false, "liga \"Iniciar junto com o Windows\" para o usuario que o executa (HKCU Run) e sai")
	flag.BoolVar(&c.sair, "sair", false, "pede a saida limpa da instancia do ReiPair Remoto em execucao nesta sessao (usado pelo instalador) e sai")
	flag.Parse()
	if noPacote() && abertoPelaTarefaDeInicio() {
		c.minimizado = true
	}
	if c.ajudante {
		os.Exit(rodarAjudanteSeguro())
	}
	if c.backend {
		os.Exit(rodarBackend(c))
	}
	if c.sair {
		os.Exit(enviarPedidoSair())
	}
	if c.ligarInicio {
		if err := novoInicioAutomatico().Ligar(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if c.liberarFW {
		os.Exit(executarLiberacaoFirewall())
	}

	if !c.computador && !c.parear && c.ticket == "" && c.sala == "" && !construcaoDeTeste {
		c.computador = true // defesa: em producao nunca cai no laboratorio
	}
	if c.computador {
		rodarComputador(c)
		return
	}
	if c.parear {
		if c.ticket != "" || c.sala != "" {
			log.Fatal("use -parear OU -ticket/-sala")
		}
		ctx, cancelar := context.WithTimeout(context.Background(), 10*time.Minute)
		r, err := Parear(ctx, &clienteEdge{Base: c.edge, HTTP: novoClienteEdgeProducao().HTTP}, interacaoConsole())
		cancelar()
		if err != nil {
			encerrarComMensagem(err)
		}
		c.fonte = r.Fonte
		c.entrada = r.Perfil.Controle // o tecnico pediu controle E o dono concedeu; cada sessao ainda pergunta (S3)
		fmt.Println()
		fmt.Println("Permissão registrada. Conectando; aguarde o técnico (uma faixa de aviso aparecerá na tela).")
	} else if c.ticket != "" {
		if c.sala != "" {
			log.Fatal("use -ticket OU -sala, nao os dois")
		}
		f, err := NovoTicketFixo(c.ticket)
		if err != nil {
			log.Fatal(err)
		}
		c.fonte = f
	} else if c.sala == "" {
		cod, err := GerarCodigoSala(tamanhoSalaGerada)
		if err != nil {
			log.Fatal(err)
		}
		c.sala = cod
	} else if err := ValidarSalaInformada(c.sala); err != nil {
		log.Fatal(err)
	}
	if _, err := ValidarURLSinal(c.sinal); err != nil {
		log.Fatal(err)
	}
	if c.fonte == nil {
		mostrarCodigo(c.sala)
	}
	amb, err := prepararAmbiente(&c)
	if err != nil {
		log.Fatal(err)
	}

	sair := make(chan os.Signal, 1)
	signal.Notify(sair, os.Interrupt)
	go func() { <-sair; log.Print("encerrando"); os.Exit(0) }()

	bo := novoBackoff(time.Second, 30*time.Second)
	for {
		inicio := time.Now()
		err := rodar(c, amb)
		if errors.Is(err, errTicketEsgotado) {
			log.Fatalf("encerrado: %v", err) // ticket de uso unico: nao ha o que repetir
		}
		if errors.Is(err, errSessaoNegada) || errors.Is(err, errSessaoIndisp) {
			encerrarComMensagem(err) // sessao encerrada/expirada: nao adianta insistir
		}
		if time.Since(inicio) > 30*time.Second {
			bo.zerar() // a conexao durou: a proxima queda recomeca devagar
		}
		d := bo.proxima()
		log.Printf("sinalizacao: %v (nova tentativa em %s)", err, d)
		time.Sleep(d)
	}
}

// prepararAmbiente escolhe o monitor e monta o que a sessao pede ao sistema operacional (aviso, entrada, confirmacao do codigo).
func prepararAmbiente(c *config) (ambiente, error) {
	entrada.ConfigurarDPI()
	idx, err := escolherMonitor(c)
	if err != nil {
		return ambiente{}, err
	}

	amb := ambiente{
		aviso:     novoAviso(),
		limites:   func() (image.Rectangle, error) { return limitesDoMonitor(idx) },
		geometria: geometriaDe,
	}
	if c.entrada {
		amb.injetor = entrada.NovoSendInput()
		amb.confirmar = confirmarControleLocal
		amb.dados = novoCanalDados
		log.Print("-entrada ligada: a cada sessao o dono do computador sera perguntado antes de liberar mouse e teclado")
	}
	if c.fonte != nil || c.computador {
		amb.confirmarCodigo = confirmarCodigoLocal // A2: o dono confirma o codigo de verificacao antes de video e entrada
	}
	amb.aviso.Atualizar(false, false) // titulo "aguardando tecnico"
	return amb, nil
}

// escolherMonitor resolve o indice do monitor (principal quando -1), grava em c.monitor e registra a escolha. Usada pelo programa e pelo backend.
func escolherMonitor(c *config) (int, error) {
	n := screenshot.NumActiveDisplays()
	if n == 0 {
		return 0, errors.New("nenhum monitor ativo")
	}
	idx := c.monitor
	if idx < 0 {
		idx = 0
		for i := 0; i < n; i++ {
			if b := screenshot.GetDisplayBounds(i); b.Min.X == 0 && b.Min.Y == 0 {
				idx = i
				break
			}
		}
	}
	if idx >= n {
		return 0, fmt.Errorf("monitor %d nao existe (ha %d)", idx, n)
	}
	c.monitor = idx
	log.Printf("monitor %d de %d: %v | entrada=%v | %d fps | %d kbps", idx, n, screenshot.GetDisplayBounds(idx), c.entrada, c.fps, c.kbps)
	return idx, nil
}

// mostrarCodigo imprime o codigo da sala no console, so no console: nunca vai
// para o log (S9). Quem tem o codigo e a pagina ve a tela deste computador.
func mostrarCodigo(sala string) {
	fmt.Println()
	fmt.Println("==============================================================")
	fmt.Println("  CODIGO DA SALA:  " + sala)
	fmt.Println("  Digite este codigo na pagina do tecnico (ou abra a pagina com")
	fmt.Println("  #sala=" + sala + " no fim do endereco).")
	fmt.Println("  So passe o codigo a quem vai dar o suporte; nao o publique.")
	fmt.Println("==============================================================")
	fmt.Println()
}

// encerrarComMensagem mostra o motivo e segura a janela para o cliente ler (o duplo clique fecha o console ao sair).
func encerrarComMensagem(err error) {
	fmt.Println()
	fmt.Println("Encerrado: " + err.Error())
	esperarEnter()
	os.Exit(1)
}

func limitesDoMonitor(idx int) (image.Rectangle, error) {
	if idx < 0 || idx >= screenshot.NumActiveDisplays() {
		return image.Rectangle{}, fmt.Errorf("monitor %d nao esta ativo", idx)
	}
	return screenshot.GetDisplayBounds(idx), nil
}

func geometriaDe(mon image.Rectangle) entrada.Geometria {
	g := entrada.Geometria{
		Monitor: entrada.Retangulo{MinX: mon.Min.X, MinY: mon.Min.Y, MaxX: mon.Max.X, MaxY: mon.Max.Y},
		Virtual: entrada.AreaVirtual(),
	}
	if g.Virtual.Largura() == 0 {
		g.Virtual = g.Monitor
	}
	return g
}

// errSessaoTerminou: a sessao por pedido acabou (o tecnico saiu e nao voltou); o programa volta a esperar novos pedidos.
var errSessaoTerminou = errors.New("a sessao terminou")

var errRecusada = errors.New("a sinalizacao recusou a entrada (codigo invalido, sala ocupada por outro agente ou tentativas demais)")

// rodar mantem uma conexao de sinalizacao ate ela cair. Cada oferta recebida
// inicia uma sessao WebRTC nova (a anterior e encerrada). O codigo da sala vai
// na primeira mensagem, nunca na URL.
func rodar(c config, amb ambiente) error {
	u, err := ValidarURLSinal(c.sinal)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("papel", "agente")
	var ticket, sid string
	dialer := *websocket.DefaultDialer
	if c.fonte != nil {
		// O sid (sessao) vai na URL so para escolher a sala (nao e segredo). O ticket, que e o segredo, vai no
		// cabecalho Sec-WebSocket-Protocol (A5), nunca na URL; o Worker o confere antes de criar a sala.
		if ticket, err = c.fonte.Proximo(context.Background()); err != nil {
			return err
		}
		if sid, err = protocolo.SidDoTicket(ticket); err != nil {
			return err
		}
		q.Set("sid", sid)
		dialer.Subprotocols = []string{subprotocoloSinal, ticket}
		// A3: um certificado DTLS por conexao de sinalizacao, reaproveitado em todas as sessoes dela, para a
		// impressao fixada pelo Worker nao mudar numa renegociacao.
		if c.certificado, err = NovoCertificadoDTLS(); err != nil {
			return err
		}
	}
	u.RawQuery = q.Encode()
	ws, _, err := dialer.Dial(u.String(), nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	ws.SetReadLimit(protocolo.SinalTamanhoMax)

	var escrita sync.Mutex
	enviar := func(v any) {
		escrita.Lock()
		defer escrita.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(escritaPrazo))
		_ = ws.WriteJSON(v)
	}
	if c.fonte == nil { // sinal Go de laboratorio: o codigo da sala vai na primeira mensagem
		entrar := protocolo.NovoSinal(protocolo.SinalEntrar)
		entrar.Sala = c.sala
		enviar(entrar)
	}

	// Sinalizacao morta (rede caiu sem fechar) e detectada por ping/pong.
	_ = ws.SetReadDeadline(time.Now().Add(pongEspera))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(pongEspera)) })
	fim := make(chan struct{})
	defer close(fim)
	go func() {
		t := time.NewTicker(pingIntervalo)
		defer t.Stop()
		for {
			select {
			case <-fim:
				return
			case <-t.C:
				if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(escritaPrazo)) != nil {
					return
				}
			}
		}
	}()

	var sessao *Sessao
	defer func() {
		if sessao != nil {
			sessao.Fechar()
		}
	}()
	log.Print("sinalizacao conectada, aguardando o tecnico")

	// Sessao por pedido (modo computador): se o tecnico sai e nao volta no prazo, ou se um pedido novo chega nessa espera, a sessao acaba (espera.go).
	esp := c.espera
	if esp != nil {
		go func() {
			select {
			case <-fim:
			case <-esp.fim:
				_ = ws.Close() // solta o ReadMessage
			}
		}()
	}

	for {
		_, dados, err := ws.ReadMessage()
		if err != nil {
			if esp != nil && esp.Acabou() {
				return errSessaoTerminou
			}
			return err
		}
		_ = ws.SetReadDeadline(time.Now().Add(pongEspera))
		s, err := protocolo.DecodificarSinal(dados)
		if err != nil {
			continue // versao desconhecida ou lixo: ignora
		}
		switch s.Tipo {
		case protocolo.SinalErro:
			return errRecusada
		case protocolo.SinalPar:
			if esp != nil && s.Presente != nil && *s.Presente && !esp.Presente() {
				return errSessaoTerminou
			}
			// R1: o servidor so avisa saida de quem era o ocupante atual.
			if s.Presente != nil && !*s.Presente && sessao != nil {
				log.Print("tecnico saiu, encerrando sessao")
				sessao.Fechar()
				sessao = nil
			}
			if esp != nil && s.Presente != nil && !*s.Presente {
				esp.Ausente() // so depois de fechar a conexao: quem espera nunca tem tecnico conectado
			}
		case protocolo.SinalOferta:
			if esp != nil && !esp.Presente() { // so o tecnico manda oferta
				return errSessaoTerminou
			}
			if sessao != nil {
				sessao.Fechar()
				sessao = nil
			}
			cfgSessao := c
			if c.fonte != nil {
				// Itens S2/A1/A2: a oferta precisa ter impressao DTLS valida; o agente sorteia o nonce, manda so o
				// compromisso na resposta e so libera video e entrada depois que o dono confirmar o codigo.
				v, e := novaVerificacao(sid, s.SDP)
				if e != nil {
					log.Printf("oferta recusada: %v", e)
					continue
				}
				cfgSessao.verif = v
			}
			sessao, err = NovaSessao(cfgSessao, amb, enviar)
			if err != nil {
				log.Printf("erro ao criar sessao: %v", err)
				sessao = nil
				continue
			}
			if amb.aoCriarSessao != nil {
				amb.aoCriarSessao(sessao) // o backend guarda a sessao corrente para fecha-la na hora se o pipe com o programa cair
			}
			if err := sessao.TratarOferta(s.SDP); err != nil {
				log.Printf("erro na oferta: %v", err)
				sessao.Fechar()
				sessao = nil
			}
		case protocolo.SinalCandidato:
			if sessao != nil && len(s.Candidato) > 0 {
				sessao.AdicionarCandidato(s.Candidato)
			}
		}
	}
}
