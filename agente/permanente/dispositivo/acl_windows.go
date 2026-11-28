//go:build windows

package dispositivo

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// SDDLRestrito: DACL protegida (sem heranca) com controle total so para SYSTEM
// (SY) e Administradores (BA). Usuario comum nao le nem lista.
const SDDLRestrito = "D:PAI(A;;FA;;;SY)(A;;FA;;;BA)"

// SDDLPastaRestrita: igual, mas com heranca para o que for criado dentro da pasta.
const SDDLPastaRestrita = "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// RestringirPasta aplica SDDLPastaRestrita a uma pasta.
func RestringirPasta(caminho string) error { return RestringirComSDDL(caminho, SDDLPastaRestrita) }

// RestringirACL aplica SDDLRestrito ao arquivo ou pasta.
func RestringirACL(caminho string) error { return RestringirComSDDL(caminho, SDDLRestrito) }

// RestringirComSDDL aplica uma DACL protegida dada em SDDL.
func RestringirComSDDL(caminho, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("sddl: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("dacl: %w", err)
	}
	return windows.SetNamedSecurityInfo(caminho, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

// LerSDDL devolve a DACL atual do arquivo em SDDL (para teste e diagnostico).
func LerSDDL(caminho string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(caminho, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	return sd.String(), nil
}
