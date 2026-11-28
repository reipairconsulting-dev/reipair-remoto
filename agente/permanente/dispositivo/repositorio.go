package dispositivo

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Cofre protege bytes para ficarem em disco. No Windows e a DPAPI com escopo de
// maquina (CryptProtectData + CRYPTPROTECT_LOCAL_MACHINE).
type Cofre interface {
	Proteger(claro []byte) ([]byte, error)
	Desproteger(protegido []byte) ([]byte, error)
}

// Arquivos e o acesso a arquivos do acesso permanente. Em producao e
// seguro.Arquivos (B2: dono e ACL conferidos, sem seguir link simbolico,
// juncao nem hardlink); nos testes pode ser ArquivosComuns.
type Arquivos interface {
	Ler(caminho string) ([]byte, error)
	Gravar(caminho string, dados []byte) error
	Remover(caminho string) error
}

// ArquivosComuns usa o sistema de arquivos sem as conferencias do Windows.
// So para testes e para plataformas sem acesso permanente.
type ArquivosComuns struct{ Restringir Restritor }

// Ler le o arquivo.
func (a ArquivosComuns) Ler(c string) ([]byte, error) { return os.ReadFile(c) }

// Gravar escreve de forma atomica.
func (a ArquivosComuns) Gravar(c string, d []byte) error { return GravarRestrito(c, d, a.Restringir) }

// Remover apaga (ausente nao e erro).
func (a ArquivosComuns) Remover(c string) error {
	err := os.Remove(c)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Restritor limita quem le o arquivo (no Windows: so SYSTEM e Administradores).
type Restritor func(caminho string) error

// ErrSemChave: o dispositivo ainda nao foi vinculado neste computador.
var ErrSemChave = errors.New("este computador ainda nao tem chave de dispositivo")

// Repositorio guarda a chave privada protegida em um arquivo.
type Repositorio struct {
	Caminho    string
	Cofre      Cofre
	Restringir Restritor // usado so se Arq for nulo
	Arq        Arquivos  // producao: seguro.Arquivos
}

func (r *Repositorio) arq() Arquivos {
	if r.Arq != nil {
		return r.Arq
	}
	return ArquivosComuns{Restringir: r.Restringir}
}

// Existe diz se ja ha chave guardada.
func (r *Repositorio) Existe() bool {
	_, err := r.arq().Ler(r.Caminho)
	return err == nil
}

// Carregar le e abre a chave.
func (r *Repositorio) Carregar() (*Chave, error) {
	dados, err := r.arq().Ler(r.Caminho)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSemChave
	}
	if err != nil {
		return nil, err
	}
	semente, err := r.Cofre.Desproteger(dados)
	if err != nil {
		return nil, fmt.Errorf("abrir a chave protegida: %w", err)
	}
	defer zerar(semente)
	return DaSemente(semente)
}

// CriarSeAusente gera a chave na instalacao. Nunca troca uma chave existente
// (trocar a chave exige revogar e vincular de novo). O bool diz se criou agora.
func (r *Repositorio) CriarSeAusente() (*Chave, bool, error) {
	if r.Existe() {
		c, err := r.Carregar()
		return c, false, err
	}
	c, err := Gerar(rand.Reader)
	if err != nil {
		return nil, false, err
	}
	semente := c.Semente()
	defer zerar(semente)
	protegido, err := r.Cofre.Proteger(semente)
	if err != nil {
		return nil, false, fmt.Errorf("proteger a chave: %w", err)
	}
	if err := r.arq().Gravar(r.Caminho, protegido); err != nil {
		return nil, false, err
	}
	return c, true, nil
}

// Remover apaga a chave (revogacao local: "Remover acesso").
func (r *Repositorio) Remover() error { return r.arq().Remover(r.Caminho) }

// GravarRestrito escreve em arquivo temporario ja restrito e troca por rename,
// para o conteudo nunca existir em disco com permissao aberta. Tambem e usado
// pelo estado da conta (pacote conta).
func GravarRestrito(caminho string, dados []byte, restringir Restritor) error {
	if err := os.MkdirAll(filepath.Dir(caminho), 0o700); err != nil {
		return err
	}
	tmp := caminho + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	falhar := func(e error) error {
		f.Close()
		os.Remove(tmp)
		return e
	}
	if restringir != nil {
		if err := restringir(tmp); err != nil {
			return falhar(fmt.Errorf("restringir permissoes: %w", err))
		}
	}
	if _, err := f.Write(dados); err != nil {
		return falhar(err)
	}
	if err := f.Sync(); err != nil {
		return falhar(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, caminho)
}

func zerar(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
