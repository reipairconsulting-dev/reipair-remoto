// Agente do E0: captura o monitor principal, codifica em VP8 (libvpx via cgo) e
// envia por WebRTC (pion). Recebe mouse e teclado pelo DataChannel "entrada" e
// injeta com SendInput. Prototipo descartavel, sem seguranca de producao.
package main

import (
	"encoding/json"
	"flag"
	"image"
	"log"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/kbinani/screenshot"

	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
)

type config struct {
	sinal      string
	sala       string
	fps        int
	kbps       int
	maxLargura int
	monitor    int
	cpuUsed    int
	threads    int
	entrada    bool
	stun       string
	captura    string
	resiliente bool
	dropFrame  int
	maxQ       int
	adaptativo bool
	cursor     bool
	keepalive  time.Duration
}

func main() {
	var c config
	flag.StringVar(&c.sinal, "sinal", "ws://127.0.0.1:8787/ws", "URL WebSocket da sinalizacao")
	flag.StringVar(&c.sala, "sala", "teste-e0", "codigo da sala (4 a 32: letras, numeros, hifen)")
	flag.IntVar(&c.fps, "fps", 30, "quadros por segundo alvo")
	flag.IntVar(&c.kbps, "kbps", 3000, "taxa de bits alvo do VP8 (kbps)")
	flag.IntVar(&c.maxLargura, "max-largura", 1920, "reduz a captura se a largura passar disso (0 = nativo)")
	flag.IntVar(&c.monitor, "monitor", -1, "indice do monitor (-1 = principal)")
	flag.IntVar(&c.cpuUsed, "cpu-used", 8, "velocidade do VP8 (0 a 16; maior = mais rapido e menos qualidade)")
	flag.IntVar(&c.threads, "threads", 2, "threads do codificador VP8")
	flag.BoolVar(&c.entrada, "entrada", false, "ATENCAO: liga a injecao de mouse e teclado (SendInput)")
	flag.StringVar(&c.stun, "stun", "stun:stun.l.google.com:19302", "servidor STUN (vazio = so rede local)")
	flag.StringVar(&c.captura, "captura", "dxgi", "metodo de captura: dxgi (Desktop Duplication), gdi (BitBlt) ou kbinani")
	flag.BoolVar(&c.resiliente, "resiliente", false, "modo resiliente a erro da libvpx (menos eficiente; a perda ja e coberta por NACK e PLI)")
	flag.IntVar(&c.dropFrame, "drop", 0, "limiar de descarte de quadros do controle de taxa (0 = nunca descarta)")
	flag.IntVar(&c.maxQ, "max-q", 52, "quantizador maximo do VP8 (0 a 63)")
	flag.BoolVar(&c.adaptativo, "adaptativo", true, "taxa de bits adaptativa (tela parada, escritorio, video, perda)")
	flag.BoolVar(&c.cursor, "cursor", true, "desenha o ponteiro do mouse no video (o DXGI nao captura)")
	flag.DurationVar(&c.keepalive, "keepalive", time.Second, "intervalo do quadro de manutencao com a tela parada")
	flag.Parse()

	if !protocolo.CodigoSalaValido(c.sala) {
		log.Fatal("codigo de sala invalido")
	}
	entrada.ConfigurarDPI()

	n := screenshot.NumActiveDisplays()
	if n == 0 {
		log.Fatal("nenhum monitor ativo")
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
		log.Fatalf("monitor %d nao existe (ha %d)", idx, n)
	}
	bounds := screenshot.GetDisplayBounds(idx)
	c.monitor = idx
	log.Printf("monitor %d de %d: %v | entrada=%v | %d fps | %d kbps", idx, n, bounds, c.entrada, c.fps, c.kbps)

	var injetor entrada.Injetor
	if c.entrada {
		injetor = entrada.NovoSendInput()
		log.Print("INJECAO DE ENTRADA LIGADA: o tecnico controla este computador")
	}
	geo := entrada.Geometria{
		Monitor: protocolo.Retangulo{MinX: bounds.Min.X, MinY: bounds.Min.Y, MaxX: bounds.Max.X, MaxY: bounds.Max.Y},
		Virtual: entrada.AreaVirtual(),
	}
	if geo.Virtual.Largura() == 0 {
		geo.Virtual = geo.Monitor
	}

	sair := make(chan os.Signal, 1)
	signal.Notify(sair, os.Interrupt)
	go func() { <-sair; log.Print("encerrando"); os.Exit(0) }()

	for {
		if err := rodar(c, bounds, geo, injetor); err != nil {
			log.Printf("sinalizacao: %v (nova tentativa em 2 s)", err)
		}
		time.Sleep(2 * time.Second)
	}
}

// rodar mantem uma conexao de sinalizacao ate ela cair. Cada oferta recebida
// inicia uma sessao WebRTC nova (a anterior e encerrada).
func rodar(c config, bounds image.Rectangle, geo entrada.Geometria, injetor entrada.Injetor) error {
	u, err := url.Parse(c.sinal)
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("sala", c.sala)
	q.Set("papel", "agente")
	u.RawQuery = q.Encode()
	ws, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	log.Printf("sinalizacao conectada, sala=%s", c.sala)

	var sessao *Sessao
	defer func() {
		if sessao != nil {
			sessao.Fechar()
		}
	}()
	var escrita sync.Mutex
	enviar := func(v any) {
		escrita.Lock()
		defer escrita.Unlock()
		_ = ws.WriteJSON(v)
	}

	for {
		_, dados, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		var s protocolo.Sinal
		if json.Unmarshal(dados, &s) != nil {
			continue
		}
		switch s.Tipo {
		case protocolo.SinalPar:
			if s.Presente != nil && !*s.Presente && sessao != nil {
				log.Print("tecnico saiu, encerrando sessao")
				sessao.Fechar()
				sessao = nil
			}
		case protocolo.SinalOferta:
			if sessao != nil {
				sessao.Fechar()
			}
			sessao, err = NovaSessao(c, bounds, geo, injetor, enviar)
			if err != nil {
				log.Printf("erro ao criar sessao: %v", err)
				sessao = nil
				continue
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
