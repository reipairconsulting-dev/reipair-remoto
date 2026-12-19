package main

import (
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"github.com/pion/webrtc/v4"
)

// violacoesRede guarda toda tentativa de abrir socket de escuta fora do loopback durante os testes.
var (
	violacoesMu     sync.Mutex
	violacoesRede   []string
	ajustarICEFeito bool
)

func registrarViolacao(msg string) {
	violacoesMu.Lock()
	violacoesRede = append(violacoesRede, msg)
	violacoesMu.Unlock()
}

func violacoes() []string {
	violacoesMu.Lock()
	defer violacoesMu.Unlock()
	return append([]string(nil), violacoesRede...)
}

// netSoLoopback embute o Net padrao do pion e recusa escuta em IP que nao seja loopback (inclui 0.0.0.0, [::] e nulo),
// registrando a violacao. Assim nenhum teste abre socket que acione o aviso do Firewall do Windows.
type netSoLoopback struct{ transport.Net }

func ipLoopback(ip net.IP) bool { return ip != nil && ip.IsLoopback() }

func hostLoopback(endereco string) bool {
	host, _, err := net.SplitHostPort(endereco)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	return ipLoopback(net.ParseIP(host))
}

func (n netSoLoopback) ListenPacket(rede, endereco string) (net.PacketConn, error) {
	if !hostLoopback(endereco) {
		registrarViolacao(fmt.Sprintf("ListenPacket(%s, %q)", rede, endereco))
		return nil, fmt.Errorf("teste: ListenPacket fora do loopback recusado: %q", endereco)
	}
	return n.Net.ListenPacket(rede, endereco)
}

func (n netSoLoopback) ListenUDP(rede string, l *net.UDPAddr) (transport.UDPConn, error) {
	if l == nil || !ipLoopback(l.IP) {
		registrarViolacao(fmt.Sprintf("ListenUDP(%s, %v)", rede, l))
		return nil, fmt.Errorf("teste: ListenUDP fora do loopback recusado: %v", l)
	}
	return n.Net.ListenUDP(rede, l)
}

func (n netSoLoopback) ListenTCP(rede string, l *net.TCPAddr) (transport.TCPListener, error) {
	if l == nil || !ipLoopback(l.IP) {
		registrarViolacao(fmt.Sprintf("ListenTCP(%s, %v)", rede, l))
		return nil, fmt.Errorf("teste: ListenTCP fora do loopback recusado: %v", l)
	}
	return n.Net.ListenTCP(rede, l)
}

// ajustarICELoopback limita o ICE dos testes a 127.0.0.1 (UDP4): nenhum socket e aberto em outras interfaces, entao o Windows nao abre o aviso do
// Firewall a cada novo agente.test.exe. Tambem desliga o mDNS (bind em 0.0.0.0:5353) e troca a Net por uma que recusa escuta fora do loopback.
func ajustarICELoopback(se *webrtc.SettingEngine) {
	ajustarICEFeito = true
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIncludeLoopbackCandidate(true)
	se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	se.SetInterfaceFilter(func(string) bool { return true })
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	base, err := stdnet.NewNet()
	if err != nil {
		registrarViolacao("stdnet.NewNet: " + err.Error())
		return
	}
	se.SetNet(netSoLoopback{base})
}

func TestMain(m *testing.M) {
	ajusteICE = ajustarICELoopback
	codigo := m.Run()
	if v := violacoes(); len(v) > 0 {
		fmt.Fprintf(os.Stderr, "FALHA: %d socket(s) fora do loopback nos testes:\n  %s\n", len(v), strings.Join(v, "\n  "))
		codigo = 1
	}
	os.Exit(codigo)
}

// O ICE dos testes so pode juntar candidatos 127.x e nao pode tentar escutar fora do loopback (nem mDNS).
func TestICEDosTestesSoNoLoopback(t *testing.T) {
	antes := len(violacoes())
	pc := novoPC(t, nil)
	if _, err := pc.CreateDataChannel("dados", nil); err != nil {
		t.Fatal(err)
	}
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	pronto := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pronto:
	case <-time.After(15 * time.Second):
		t.Fatal("gathering ICE nao terminou")
	}
	if v := violacoes(); len(v) != antes {
		t.Fatalf("socket fora do loopback: %v", v[antes:])
	}
	candidatos := 0
	for _, l := range strings.Split(pc.LocalDescription().SDP, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "a=candidate:") {
			continue
		}
		campos := strings.Fields(l)
		if len(campos) < 5 {
			t.Fatalf("candidato malformado: %q", l)
		}
		candidatos++
		if !strings.HasPrefix(campos[4], "127.") {
			t.Fatalf("candidato fora do loopback: %q", l)
		}
	}
	if candidatos == 0 {
		t.Fatal("nenhum candidato juntado")
	}
}
