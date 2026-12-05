package main

import (
	"net"
	"os"
	"testing"

	"github.com/pion/webrtc/v4"
)

// ajustarICELoopback limita o ICE dos testes a 127.0.0.1 (UDP4): nenhum socket e aberto em outras interfaces, entao o Windows nao abre o aviso do
// Firewall a cada novo agente.test.exe.
func ajustarICELoopback(se *webrtc.SettingEngine) {
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIncludeLoopbackCandidate(true)
	se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	se.SetInterfaceFilter(func(string) bool { return true })
}

func TestMain(m *testing.M) {
	ajusteICE = ajustarICELoopback
	os.Exit(m.Run())
}
