//go:build windows

package dispositivo

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// entropia amarra o blob a este programa (nao e segredo; so evita reuso por outro uso da DPAPI).
var entropia = []byte("reipair-remoto/dispositivo/v1")

// CofreDPAPI usa CryptProtectData com escopo de MAQUINA: o servico (SYSTEM) e
// o instalador (administrador) abrem a mesma chave, e o blob nao sai deste
// computador. Como o escopo de maquina deixa qualquer conta local abrir o blob,
// a protecao real contra usuario comum e a permissao do arquivo (RestringirACL).
// Doc: https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata
type CofreDPAPI struct{}

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func copiarELiberar(out *windows.DataBlob) []byte {
	if out.Data == nil {
		return nil
	}
	r := make([]byte, out.Size)
	copy(r, unsafe.Slice(out.Data, out.Size))
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return r
}

// Proteger cifra com a DPAPI (maquina, sem interface).
func (CofreDPAPI) Proteger(claro []byte) ([]byte, error) {
	if len(claro) == 0 {
		return nil, errors.New("nada para proteger")
	}
	var out windows.DataBlob
	err := windows.CryptProtectData(blob(claro), nil, blob(entropia), 0, nil,
		windows.CRYPTPROTECT_LOCAL_MACHINE|windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, err
	}
	return copiarELiberar(&out), nil
}

// Desproteger abre um blob feito por Proteger neste computador.
func (CofreDPAPI) Desproteger(protegido []byte) ([]byte, error) {
	if len(protegido) == 0 {
		return nil, errors.New("blob vazio")
	}
	var out windows.DataBlob
	err := windows.CryptUnprotectData(blob(protegido), nil, blob(entropia), 0, nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, err
	}
	return copiarELiberar(&out), nil
}

// CofreDPAPIUsuario usa a DPAPI com escopo de USUARIO (sem CRYPTPROTECT_LOCAL_MACHINE): o programa PORTATIL guarda a identidade no perfil do
// usuario e so esse usuario a abre (2.3.65.25, D12). Ao instalar como servico a identidade e migrada para o cofre de maquina (etapa R7).
type CofreDPAPIUsuario struct{}

var entropiaUsuario = []byte("reipair-remoto/computador-usuario/v1")

// Proteger cifra com a DPAPI do usuario atual (sem interface).
func (CofreDPAPIUsuario) Proteger(claro []byte) ([]byte, error) {
	if len(claro) == 0 {
		return nil, errors.New("nada para proteger")
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(claro), nil, blob(entropiaUsuario), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return copiarELiberar(&out), nil
}

// Desproteger abre um blob feito por Proteger, no mesmo usuario.
func (CofreDPAPIUsuario) Desproteger(protegido []byte) ([]byte, error) {
	if len(protegido) == 0 {
		return nil, errors.New("blob vazio")
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(protegido), nil, blob(entropiaUsuario), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return copiarELiberar(&out), nil
}
