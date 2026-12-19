package main

import (
	"errors"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/protocolo"
)

type capFalsa struct {
	quadros atomic.Int32
	fechou  atomic.Bool
}

func (c *capFalsa) Capturar(int) ([]byte, int, bool, bool, error) {
	c.quadros.Add(1)
	return make([]byte, 16), 8, true, true, nil
}
func (c *capFalsa) Fechar() { c.fechou.Store(true) }

func TestCapturaDoDesktopTrocaDeAreaDevolveErroEEntreQuadrosAntes(t *testing.T) {
	agora := time.Unix(1000, 0)
	area := "Default"
	interno := &capFalsa{}
	cap, err := novaCapturaDoDesktop(
		func() (string, error) { return "Default", nil },
		func() string { return area },
		func() (Capturador, error) { return interno, nil },
		func() time.Time { return agora },
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := cap.Capturar(10); err != nil {
		t.Fatalf("mesma area: %v", err)
	}
	// A area muda, mas ainda nao passaram 100 ms desde a ultima conferencia: segue capturando.
	area = "Winlogon"
	agora = agora.Add(50 * time.Millisecond)
	if _, _, _, _, err := cap.Capturar(10); err != nil {
		t.Fatalf("antes de 100 ms nao confere: %v", err)
	}
	agora = agora.Add(60 * time.Millisecond)
	if _, _, _, _, err := cap.Capturar(10); !errors.Is(err, errTrocouDesktop) {
		t.Fatalf("depois de 100 ms deveria dar errTrocouDesktop: %v", err)
	}
	if interno.quadros.Load() != 2 {
		t.Fatalf("o capturador interno nao deve ser chamado na rodada da troca: %d", interno.quadros.Load())
	}
	cap.Fechar()
	if !interno.fechou.Load() {
		t.Fatal("Fechar deve fechar o capturador interno")
	}
}

func TestCapturaDoDesktopIgnoraMaiusculasENomeIlegivel(t *testing.T) {
	agora := time.Unix(1000, 0)
	area := "default"
	cap, _ := novaCapturaDoDesktop(
		func() (string, error) { return "Default", nil },
		func() string { return area },
		func() (Capturador, error) { return &capFalsa{}, nil },
		func() time.Time { return agora },
	)
	for _, nome := range []string{"DEFAULT", "default", "", "Default"} { // "" = nao deu para ler: nada muda
		area = nome
		agora = agora.Add(200 * time.Millisecond)
		if _, _, _, _, err := cap.Capturar(10); err != nil {
			t.Fatalf("area %q: %v", nome, err)
		}
	}
	// A primeira chamada ja confere (nao espera 100 ms): uma troca logo apos anexar nao passa batida.
	cap2, _ := novaCapturaDoDesktop(
		func() (string, error) { return "Default", nil },
		func() string { return "Winlogon" },
		func() (Capturador, error) { return &capFalsa{}, nil },
		func() time.Time { return agora },
	)
	if _, _, _, _, err := cap2.Capturar(10); !errors.Is(err, errTrocouDesktop) {
		t.Fatalf("troca antes do primeiro quadro: %v", err)
	}
}

func TestNovaCapturaDoDesktopPropagaFalhaDeAnexarECriar(t *testing.T) {
	semAnexar := errors.New("acesso negado")
	if _, err := novaCapturaDoDesktop(
		func() (string, error) { return "", semAnexar },
		func() string { return "" },
		func() (Capturador, error) { t.Fatal("nao deveria criar sem anexar"); return nil, nil },
		time.Now,
	); !errors.Is(err, semAnexar) {
		t.Fatalf("anexar: %v", err)
	}
	semCriar := errors.New("sem dxgi nem gdi")
	if _, err := novaCapturaDoDesktop(
		func() (string, error) { return "Winlogon", nil },
		func() string { return "" },
		func() (Capturador, error) { return nil, semCriar },
		time.Now,
	); !errors.Is(err, semCriar) {
		t.Fatalf("criar: %v", err)
	}
}

// capQueTroca devolve errTrocouDesktop no primeiro quadro, como o capturador do backend quando o UAC abre.
type capQueTroca struct{}

func (capQueTroca) Capturar(int) ([]byte, int, bool, bool, error) {
	return nil, 0, false, false, errTrocouDesktop
}
func (capQueTroca) Fechar() {}

func TestCicloComCapturaSistemaDevolveTrocaDeAreaSemTratarComoFalha(t *testing.T) {
	var criadas atomic.Int32
	amb := ambienteTeste(nil, nil, &avisoFalso{})
	amb.capturaSistema = func(b image.Rectangle, monitor int) (Capturador, error) {
		criadas.Add(1)
		if b != monitorTeste {
			t.Errorf("limites: %v", b)
		}
		return capQueTroca{}, nil
	}
	s := novaSessaoBase(config{fps: 30, kbps: 1000, maxLargura: 1920, cpuUsed: 8, threads: 2, maxQ: 52, keepalive: time.Second}, amb, func(any) {})
	err := s.cicloCaptura()
	if !errors.Is(err, errTrocouDesktop) {
		t.Fatalf("a rodada deveria acabar com errTrocouDesktop: %v", err)
	}
	if criadas.Load() != 1 {
		t.Fatalf("capturaSistema chamada %d vezes", criadas.Load())
	}
	// Falha ao criar o capturador do sistema: erro comum (o supervisor espera e tenta de novo).
	amb.capturaSistema = func(image.Rectangle, int) (Capturador, error) { return nil, errors.New("sem tela") }
	s2 := novaSessaoBase(config{fps: 30, kbps: 1000, maxLargura: 1920, cpuUsed: 8, threads: 2, maxQ: 52, keepalive: time.Second}, amb, func(any) {})
	if err := s2.cicloCaptura(); err == nil || errors.Is(err, errTrocouDesktop) {
		t.Fatalf("falha de criacao: %v", err)
	}
}

func TestSeguidorDoSistemaAvisaTelaSeguraSemAjudante(t *testing.T) {
	area := ajudante.DesktopPadrao
	bloqueada := false
	var avisos []string
	s := novoSeguidorSistema(func() ajudante.Desktop { return area }, func() bool { return bloqueada })
	s.log = nil
	s.aviso = func(e string) { avisos = append(avisos, e) }

	if d := s.Passo(); d.Fonte != ajudante.FonteLocal || d.Aviso != protocolo.EstNormal {
		t.Fatalf("area comum: %+v", d)
	}
	area = ajudante.DesktopSeguro // UAC / Ctrl+Alt+Del: no backend a tela segura TEM acesso (ele e SYSTEM)
	d := s.Passo()
	if d.Fonte != ajudante.FonteAjudante || d.Aviso != protocolo.EstSeguroAjudante || !d.Recriar {
		t.Fatalf("tela segura no backend: %+v", d)
	}
	bloqueada = true // sessao com aceite e tela bloqueada: injecao pausada, o tecnico precisa saber
	if d := s.Passo(); d.Aviso != protocolo.EstSeguroBloqueado {
		t.Fatalf("bloqueada: %+v", d)
	}
	bloqueada = false
	if d := s.Passo(); d.Aviso != protocolo.EstSeguroAjudante {
		t.Fatalf("desbloqueada: %+v", d)
	}
	if len(avisos) != 3 || avisos[0] != protocolo.EstSeguroAjudante || avisos[1] != protocolo.EstSeguroBloqueado {
		t.Fatalf("avisos ao tecnico: %v", avisos)
	}
	// O seguidor comum (programa) continua sem ajudante = sem acesso.
	comum := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopSeguro }, nil)
	comum.log = nil
	if d := comum.Passo(); d.Fonte != ajudante.FonteNenhuma {
		t.Fatalf("seguidor do programa sem ajudante: %+v", d)
	}
}
