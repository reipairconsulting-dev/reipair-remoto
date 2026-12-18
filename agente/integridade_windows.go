//go:build windows

package main

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/ajudante"
)

// Integridade do dono da janela em primeiro plano (UIPI). Docs: GetForegroundWindow, GetWindowThreadProcessId, OpenProcess
// (PROCESS_QUERY_LIMITED_INFORMATION), GetTokenInformation(TokenIntegrityLevel = 25; SID_AND_ATTRIBUTES, ultimo sub-autoridade = RID de integridade).

// integridadeDoToken le o RID de integridade de um token aberto com TOKEN_QUERY.
func integridadeDoToken(t windows.Token) (ajudante.Integridade, bool) {
	var n uint32
	_ = windows.GetTokenInformation(t, windows.TokenIntegrityLevel, nil, 0, &n) // devolve o tamanho
	if n < 8 || n > 1024 {
		return ajudante.IntegDesconhecida, false
	}
	buf := make([]byte, n)
	if err := windows.GetTokenInformation(t, windows.TokenIntegrityLevel, &buf[0], n, &n); err != nil {
		return ajudante.IntegDesconhecida, false
	}
	// TOKEN_MANDATORY_LABEL = SID_AND_ATTRIBUTES {Sid *SID; Attributes uint32}; o SID fica dentro do mesmo buffer. Leitura manual (sem aritmetica de ponteiro
	// do pacote windows, que o checkptr do -race recusa): Revision(1) SubAuthorityCount(1) IdentifierAuthority(6) SubAuthority[n]*4.
	p := uintptr(binary.LittleEndian.Uint64(buf[:8]))
	base := uintptr(unsafe.Pointer(&buf[0]))
	if p < base || p-base+8 > uintptr(len(buf)) {
		return ajudante.IntegDesconhecida, false
	}
	sid := buf[p-base:]
	cont := int(sid[1])
	if cont == 0 || 8+4*cont > len(sid) {
		return ajudante.IntegDesconhecida, false
	}
	return ajudante.IntegridadeDoRID(binary.LittleEndian.Uint32(sid[8+4*(cont-1):])), true
}

// integridadeDoProcesso devolve a integridade do processo pid e se deu para ler; negado indica OpenProcess/OpenProcessToken com acesso negado.
func integridadeDoProcesso(pid uint32) (integ ajudante.Integridade, ok bool, negado bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ajudante.IntegDesconhecida, false, err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var t windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t); err != nil {
		return ajudante.IntegDesconhecida, false, err == windows.ERROR_ACCESS_DENIED
	}
	defer t.Close()
	integ, ok = integridadeDoToken(t)
	return integ, ok, false
}

// janelaPrimeiroPlano descreve o dono da janela em primeiro plano do desktop DESTA thread. negadoComoElevado: o programa do usuario trata acesso negado
// como "elevado" (so um processo mais forte nos nega); o ajudante (SYSTEM) NAO: sem leitura, Valida = falso e nada e injetado.
func janelaPrimeiroPlano(negadoComoElevado bool) ajudante.Janela {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return ajudante.Janela{}
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return ajudante.Janela{}
	}
	integ, ok, negado := integridadeDoProcesso(pid)
	if !ok {
		if negado && negadoComoElevado {
			return ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 0xFFFFFFFF}
		}
		return ajudante.Janela{}
	}
	var sessao uint32
	if err := windows.ProcessIdToSessionId(pid, &sessao); err != nil {
		return ajudante.Janela{}
	}
	return ajudante.Janela{Valida: true, Integ: integ, Sessao: sessao}
}

var integridadeDoPrograma = func() ajudante.Integridade {
	var t windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &t); err != nil {
		return ajudante.IntegDesconhecida
	}
	defer t.Close()
	i, _ := integridadeDoToken(t)
	return i
}()

// janelaElevadaParaOPrograma diz se a janela em primeiro plano (na area desta thread) e de um processo MAIS forte que o programa.
func janelaElevadaParaOPrograma() bool {
	return ajudante.JanelaMaisAltaQueOPrograma(janelaPrimeiroPlano(true), integridadeDoPrograma)
}
