package main

import (
	"fmt"
	"image"
	"strings"
	"time"
)

// Captura do BACKEND SYSTEM (0.7): como SYSTEM, a thread de captura se prende a area de trabalho que recebe a entrada AGORA (Default, Winlogon ou
// Screen-saver; lista fechada em ajudante.PermitidoAoBackend) e duplica a tela dela. Quando a area muda (UAC abriu, bloqueio, Ctrl+Alt+Del), a rodada
// acaba com errTrocouDesktop e o supervisor recomeca NA HORA, ja na area nova (sem a espera crescente dos outros erros).

// intervaloDesktopSistema e de quanto em quanto tempo o capturador confere o nome da area de entrada.
const intervaloDesktopSistema = 100 * time.Millisecond

// capturaDoDesktop acompanha a area de trabalho de entrada: a cada intervaloDesktopSistema compara o nome da area com a que foi anexada e, se mudou,
// devolve errTrocouDesktop em vez de um quadro.
type capturaDoDesktop struct {
	interno   Capturador
	nome      string        // area a que a captura foi anexada
	atual     func() string // area de entrada agora ("" = nao deu para ler: nada muda)
	agora     func() time.Time
	intervalo time.Duration
	ultima    time.Time
}

func (c *capturaDoDesktop) Capturar(espera int) ([]byte, int, bool, bool, error) {
	if t := c.agora(); c.ultima.IsZero() || t.Sub(c.ultima) >= c.intervalo {
		c.ultima = t
		if n := c.atual(); n != "" && !strings.EqualFold(n, c.nome) {
			return nil, 0, false, false, errTrocouDesktop
		}
	}
	return c.interno.Capturar(espera)
}

func (c *capturaDoDesktop) Fechar() { c.interno.Fechar() }

// novaCapturaDoDesktop anexa a thread a area de entrada (anexar devolve o nome da area anexada) e so entao cria o capturador (DXGI com GDI de reserva):
// o dispositivo D3D nasce ja na area certa. Erro ao anexar ou criar e devolvido; quem chama (o supervisor) espera e tenta de novo.
func novaCapturaDoDesktop(anexar func() (string, error), atual func() string, nova func() (Capturador, error), agora func() time.Time) (Capturador, error) {
	nome, err := anexar()
	if err != nil {
		return nil, fmt.Errorf("area de trabalho de entrada: %w", err)
	}
	cap, err := nova()
	if err != nil {
		return nil, err
	}
	return &capturaDoDesktop{interno: cap, nome: nome, atual: atual, agora: agora, intervalo: intervaloDesktopSistema}, nil
}

// funcaoCapturaSistema e o tipo de ambiente.capturaSistema.
type funcaoCapturaSistema = func(bounds image.Rectangle, monitor int) (Capturador, error)
