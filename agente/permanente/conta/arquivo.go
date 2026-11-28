package conta

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

// ArmazemArquivo guarda o Estado em JSON num arquivo de permissao restrita
// (no Windows, so SYSTEM e Administradores; o segredo TOTP ainda vai
// protegido pela DPAPI). A troca e atomica (temporario + rename).
type ArmazemArquivo struct {
	Caminho    string
	Restringir dispositivo.Restritor // usado so se Arq for nulo
	Arq        dispositivo.Arquivos  // producao: seguro.Arquivos
}

func (a *ArmazemArquivo) arq() dispositivo.Arquivos {
	if a.Arq != nil {
		return a.Arq
	}
	return dispositivo.ArquivosComuns{Restringir: a.Restringir}
}

// Carregar le o estado.
func (a *ArmazemArquivo) Carregar() (*Estado, error) {
	b, err := a.arq().Ler(a.Caminho)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSemConta
	}
	if err != nil {
		return nil, err
	}
	var st Estado
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, errors.New("arquivo de estado do acesso permanente corrompido")
	}
	if st.Versao != 1 {
		return nil, errors.New("versao desconhecida do estado do acesso permanente")
	}
	return &st, nil
}

// Salvar grava o estado.
func (a *ArmazemArquivo) Salvar(st *Estado) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return a.arq().Gravar(a.Caminho, b)
}

// Apagar remove o arquivo.
func (a *ArmazemArquivo) Apagar() error {
	return a.arq().Remover(a.Caminho)
}
