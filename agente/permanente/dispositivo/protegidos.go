package dispositivo

import (
	"errors"
	"fmt"
	"os"
)

// ArquivosProtegidos grava e le arquivos CIFRADOS pelo Cofre (no portatil: DPAPI do usuario). O conteudo so abre na conta do Windows que o gravou:
// copiar o arquivo para outro usuario ou computador nao serve de nada, e editar o arquivo por fora o deixa ilegivel (a conferencia falha fechada).
// Usado pelo estado da senha do acesso sem supervisao (hash Argon2id, falhas e bloqueio) e pela lista de lojas autorizadas.
type ArquivosProtegidos struct {
	Cofre      Cofre
	Restringir Restritor
}

// Ler abre o arquivo e o desprotege. Arquivo ausente devolve os.ErrNotExist (quem chama trata como "ainda nao existe").
func (a ArquivosProtegidos) Ler(caminho string) ([]byte, error) {
	b, err := os.ReadFile(caminho)
	if err != nil {
		return nil, err
	}
	claro, err := a.Cofre.Desproteger(b)
	if err != nil {
		return nil, fmt.Errorf("abrir arquivo protegido: %w", err)
	}
	return claro, nil
}

// Gravar protege e grava de forma atomica.
func (a ArquivosProtegidos) Gravar(caminho string, dados []byte) error {
	if a.Cofre == nil {
		return errors.New("sem cofre")
	}
	protegido, err := a.Cofre.Proteger(dados)
	if err != nil {
		return fmt.Errorf("proteger arquivo: %w", err)
	}
	return GravarRestrito(caminho, protegido, a.Restringir)
}

// Remover apaga (ausente nao e erro).
func (a ArquivosProtegidos) Remover(caminho string) error {
	return ArquivosComuns{}.Remover(caminho)
}
