package ajudante

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
)

// Vinculo liga o usuario do Windows (SID) ao id de computador do ReiPair Remoto que ELE registrou. O ajudante (SYSTEM) NAO aceita o id que o programa
// informa: ele usa so o que esta aqui, gravado por um comando ELEVADO (reipair-servico vincular-ajudante) em %ProgramData%\ReiPair Remoto\ajudante.json
// (dono Administradores, ACL so SYSTEM e Administradores; o ajudante le com seguro.Arquivos{Estrito:true}). Assim um processo comum do usuario nao
// consegue apresentar um pedido de OUTRO computador (mesmo um pedido legitimo assinado pelo servidor) e fazer o ajudante agir.
type Vinculo struct {
	SID          string `json:"sid"`
	ComputadorID string `json:"computador_id"`
}

// ArquivoVinculos e o conteudo de ajudante.json.
type ArquivoVinculos struct {
	Versao   int       `json:"versao"`
	Vinculos []Vinculo `json:"vinculos"`
}

// NomeArquivoVinculos fica na pasta de dados de maquina (seguro.PastaDeDados).
const NomeArquivoVinculos = "ajudante.json"

// MaxVinculos limita o arquivo (um por usuario do computador).
const MaxVinculos = 64

var (
	reSID  = regexp.MustCompile(`^S-1-5-21(-[0-9]{1,10}){3,4}$`) // SID de usuario de dominio/maquina; nunca SYSTEM, Administradores etc.
	reUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

	ErrVinculo    = errors.New("arquivo de vinculos do ajudante invalido")
	ErrSemVinculo = errors.New("este usuario nao esta vinculado ao ajudante (rode: reipair-servico vincular-ajudante, como administrador)")
)

// SIDValido diz se s e um SID de usuario (S-1-5-21-...).
func SIDValido(s string) bool { return reSID.MatchString(s) }

// ComputadorIDValido diz se s e um id de computador (uuid em minusculas, o formato do servidor).
func ComputadorIDValido(s string) bool { return reUUID.MatchString(s) }

// LerVinculos decodifica e valida o arquivo. Qualquer entrada invalida derruba o arquivo inteiro (nao ha "meio confiavel").
func LerVinculos(dados []byte) (ArquivoVinculos, error) {
	var a ArquivoVinculos
	if len(dados) == 0 || len(dados) > 64<<10 || json.Unmarshal(dados, &a) != nil || a.Versao != 1 || len(a.Vinculos) > MaxVinculos {
		return ArquivoVinculos{}, ErrVinculo
	}
	vistos := map[string]bool{}
	for _, v := range a.Vinculos {
		if !SIDValido(v.SID) || !ComputadorIDValido(v.ComputadorID) || vistos[v.SID] {
			return ArquivoVinculos{}, ErrVinculo
		}
		vistos[v.SID] = true
	}
	return a, nil
}

// Computador devolve o id vinculado ao SID, ou ErrSemVinculo.
func (a ArquivoVinculos) Computador(sid string) (string, error) {
	for _, v := range a.Vinculos {
		if v.SID == sid {
			return v.ComputadorID, nil
		}
	}
	return "", ErrSemVinculo
}

// Vincular devolve uma copia com o vinculo do SID trocado (ou criado); a lista sai ordenada pelo SID para a gravacao ser estavel.
func (a ArquivoVinculos) Vincular(sid, computador string) (ArquivoVinculos, error) {
	if !SIDValido(sid) || !ComputadorIDValido(computador) {
		return ArquivoVinculos{}, ErrVinculo
	}
	out := ArquivoVinculos{Versao: 1}
	for _, v := range a.Vinculos {
		if v.SID != sid {
			out.Vinculos = append(out.Vinculos, v)
		}
	}
	out.Vinculos = append(out.Vinculos, Vinculo{SID: sid, ComputadorID: computador})
	sort.Slice(out.Vinculos, func(i, j int) bool { return out.Vinculos[i].SID < out.Vinculos[j].SID })
	if len(out.Vinculos) > MaxVinculos {
		return ArquivoVinculos{}, ErrVinculo
	}
	return out, nil
}

// Codificar serializa o arquivo.
func (a ArquivoVinculos) Codificar() ([]byte, error) {
	if a.Versao == 0 {
		a.Versao = 1
	}
	return json.MarshalIndent(a, "", "  ")
}
