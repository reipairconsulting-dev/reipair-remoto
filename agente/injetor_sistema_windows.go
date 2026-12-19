//go:build windows

package main

// hwSistema e a implementacao real de ferramentasSistema: reaproveita o hwWindows do ajudante (SendInput, SendSAS, bloqueio da sessao) e acrescenta a
// leitura e o anexo da area de entrada com a lista do BACKEND (Default, Winlogon, Screen-saver). O anexador e usado so pela goroutine do injetor.
type hwSistema struct{ *hwWindows }

func (h hwSistema) NomeDesktop() string { return h.anexo.Nome() }

func (h hwSistema) AnexarArea() (string, error) {
	if err := h.anexo.AnexarBackend(); err != nil {
		return "", err
	}
	return h.anexo.Anexado(), nil
}
