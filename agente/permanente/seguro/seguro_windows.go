//go:build windows

// Package seguro guarda o que o acesso permanente grava e confere no disco
// (B2, B3, B4, B14 da revisao Opus). O servico roda como SYSTEM e le/escreve
// em ProgramData e lanca um executavel: se um usuario comum pudesse trocar a
// pasta, um arquivo ou o executavel (por dono, ACL, juncao, link simbolico ou
// hardlink), ele escalaria para SYSTEM. Regras:
//   - a pasta de dados vem de SHGetKnownFolderPath (nao de variavel de ambiente);
//   - e criada com descritor COMPLETO (dono Administradores, DACL protegida
//     SYSTEM + Administradores) numa unica chamada, sem janela aberta;
//   - se ja existir com outro dono, com ACL que deixe terceiros escrever ou como
//     ponto de reanalise, e RECUSADA (nunca "consertada");
//   - arquivos sao abertos com FILE_FLAG_OPEN_REPARSE_POINT e recusados se forem
//     ponto de reanalise ou tiverem mais de um link;
//   - o executavel e a pasta de instalacao so valem com dono SYSTEM, Administradores
//     ou TrustedInstaller e sem ACE de escrita para outros.
package seguro

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Descritores. Dono Administradores (BA): um administrador elevado consegue
// atribuir; o servico (SYSTEM) tambem. SYSTEM como dono exigiria SeRestore.
const (
	sddlPasta   = "O:BAG:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	sddlArquivo = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
)

const (
	sidSystem  = "S-1-5-18"
	sidAdmins  = "S-1-5-32-544"
	sidTI      = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidCriador = "S-1-3-0"
)

// bits de escrita que um terceiro nao pode ter (arquivo e pasta).
const mascaraEscrita = 0x2 | 0x4 | 0x10 | 0x40 | 0x100 | 0x10000 | 0x40000 | 0x80000 | 0x40000000 | 0x10000000 | 0x02000000

// Erros.
var (
	ErrDono       = errors.New("o dono nao e SYSTEM, Administradores nem TrustedInstaller")
	ErrACL        = errors.New("a ACL permite escrita a quem nao e SYSTEM, Administradores ou TrustedInstaller")
	ErrReparse    = errors.New("e um ponto de reanalise (juncao ou link simbolico)")
	ErrHardlink   = errors.New("tem mais de um link rigido")
	ErrNaoElevado = errors.New("execute como administrador (token elevado)")
	ErrSemDACL    = errors.New("sem DACL (acesso total a todos)")
)

// Elevado diz se o processo roda com token elevado (administrador de verdade).
func Elevado() bool { return windows.GetCurrentProcessToken().IsElevated() }

// PastaDeDados devolve a pasta ReiPair Remoto em ProgramData pelo SHGetKnownFolderPath (B14).
func PastaDeDados() (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", fmt.Errorf("SHGetKnownFolderPath(ProgramData): %w", err)
	}
	return filepath.Join(base, "ReiPair Remoto"), nil
}

func ehConfiavel(sid *windows.SID, comCriador bool) bool {
	s := sid.String()
	return s == sidSystem || s == sidAdmins || s == sidTI || (comCriador && s == sidCriador)
}

func ehReparse(attrs uint32) bool { return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 }

// conferirDescritor confere dono e DACL de um descritor ja lido.
func conferirDescritor(sd *windows.SECURITY_DESCRIPTOR) error {
	dono, _, err := sd.Owner()
	if err != nil || dono == nil {
		return fmt.Errorf("ler o dono: %v", err)
	}
	if !ehConfiavel(dono, false) {
		return fmt.Errorf("%w (dono %s)", ErrDono, dono.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("ler a DACL: %w", err)
	}
	if dacl == nil {
		return ErrSemDACL
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("ler ACE %d: %w", i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue // negacoes so restringem
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ehConfiavel(sid, true) {
			continue
		}
		if uint32(ace.Mask)&mascaraEscrita != 0 {
			return fmt.Errorf("%w (%s, mascara 0x%x)", ErrACL, sid.String(), uint32(ace.Mask))
		}
	}
	return nil
}

func lerDescritor(caminho string) (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.GetNamedSecurityInfo(caminho, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
}

func atributos(caminho string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return 0, err
	}
	return windows.GetFileAttributes(p)
}

// VerificarPasta confere uma pasta existente: nao pode ser ponto de reanalise,
// dono confiavel, ninguem alem de SYSTEM/Administradores escreve.
func VerificarPasta(caminho string) error { return verificarItem(caminho, true) }

// GarantirPasta cria a pasta de dados com o descritor completo, ou confere a
// que ja existe. Exige token elevado (ou SYSTEM) para criar.
func GarantirPasta(caminho string) error {
	if _, err := os.Lstat(caminho); err == nil {
		return VerificarPasta(caminho) // ja existe: so confere, nunca conserta
	}
	if !Elevado() && !ehSystem() {
		return ErrNaoElevado
	}
	sd, err := windows.SecurityDescriptorFromString(sddlPasta)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	p, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return err
	}
	if err := windows.CreateDirectory(p, sa); err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return VerificarPasta(caminho) // alguem criou no meio: so vale se passar na conferencia
		}
		return fmt.Errorf("criar a pasta de dados: %w", err)
	}
	return VerificarPasta(caminho)
}

func ehSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.String() == sidSystem
}

// VerificarExecutavel (B3/B4) confere a pasta de instalacao e o executavel que o
// servico vai instalar/lancar: dono SY, BA ou TrustedInstaller, "Usuarios" sem
// escrita, e nenhum dos dois pode ser ponto de reanalise nem ter hardlink.
// Executavel sem extensao .exe e recusado (B14).
func VerificarExecutavel(exe, dirInstalacao string) error {
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return fmt.Errorf("%s: o executavel precisa ter extensao .exe", exe)
	}
	if err := verificarItem(dirInstalacao, true); err != nil {
		return err
	}
	return verificarItem(exe, false)
}

func verificarItem(caminho string, pasta bool) error {
	a, err := atributos(caminho)
	if err != nil {
		return err
	}
	if ehReparse(a) {
		return fmt.Errorf("%s: %w", caminho, ErrReparse)
	}
	if pasta != (a&windows.FILE_ATTRIBUTE_DIRECTORY != 0) {
		return fmt.Errorf("%s: tipo inesperado", caminho)
	}
	sd, err := lerDescritor(caminho)
	if err != nil {
		return err
	}
	if err := conferirDescritor(sd); err != nil {
		return fmt.Errorf("%s: %w", caminho, err)
	}
	return nil
}

func infoDoHandle(h windows.Handle) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if ehReparse(info.FileAttributes) {
		return ErrReparse
	}
	if info.NumberOfLinks != 1 {
		return ErrHardlink
	}
	return nil
}

func abrir(caminho string, acesso, compart, criacao uint32, sa *windows.SecurityAttributes) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, acesso, compart, sa, criacao,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// Arquivos implementa dispositivo.Arquivos com as conferencias acima.
// Estrito=true (producao) tambem exige dono e ACL confiaveis no ARQUIVO lido.
type Arquivos struct{ Estrito bool }

// Ler abre sem seguir reanalise, recusa reparse e hardlink e (se Estrito) confere dono e ACL.
func (a Arquivos) Ler(caminho string) ([]byte, error) {
	h, err := abrir(caminho, windows.GENERIC_READ, windows.FILE_SHARE_READ, windows.OPEN_EXISTING, nil)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), caminho)
	defer f.Close()
	if err := infoDoHandle(h); err != nil {
		return nil, fmt.Errorf("%s: %w", caminho, err)
	}
	if a.Estrito {
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return nil, err
		}
		if err := conferirDescritor(sd); err != nil {
			return nil, fmt.Errorf("%s: %w", caminho, err)
		}
	}
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// Gravar cria um arquivo NOVO ja com o descritor restrito (sem janela aberta),
// escreve, sincroniza e troca por MoveFileEx; nunca escreve em arquivo existente.
func (a Arquivos) Gravar(caminho string, dados []byte) error {
	tmp := caminho + ".tmp"
	// Producao (Estrito): dono Administradores e DACL protegida SYSTEM+Administradores
	// ja na criacao. Fora disso (testes) vale a ACL herdada da pasta.
	var sa *windows.SecurityAttributes
	if a.Estrito {
		sd, err := windows.SecurityDescriptorFromString("O:BA" + sddlArquivo)
		if err != nil {
			return err
		}
		sa = &windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = uint32(unsafe.Sizeof(*sa))
	}
	pt, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	_ = windows.DeleteFile(pt) // sobra de uma queda anterior (se for link, apaga o link)
	h, err := abrir(tmp, windows.GENERIC_WRITE|windows.DELETE, 0, windows.CREATE_NEW, sa)
	if err != nil {
		return fmt.Errorf("criar %s: %w", tmp, err)
	}
	f := os.NewFile(uintptr(h), tmp)
	falha := func(e error) error {
		f.Close()
		_ = windows.DeleteFile(pt)
		return e
	}
	if _, err := f.Write(dados); err != nil {
		return falha(err)
	}
	if err := f.Sync(); err != nil {
		return falha(err)
	}
	if err := f.Close(); err != nil {
		_ = windows.DeleteFile(pt)
		return err
	}
	pd, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(pt, pd, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		_ = windows.DeleteFile(pt)
		return err
	}
	return nil
}

// Remover apaga o arquivo (o link, se for link); ausente nao e erro.
func (Arquivos) Remover(caminho string) error {
	p, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return err
	}
	if err := windows.DeleteFile(p); err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return err
	}
	return nil
}
