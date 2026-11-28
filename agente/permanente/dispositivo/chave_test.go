package dispositivo

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cofreFalso inverte os bytes: basta para provar que o repositorio so grava o
// que o Cofre devolveu (nunca a semente em claro).
type cofreFalso struct{ falhaAbrir bool }

func (cofreFalso) Proteger(b []byte) ([]byte, error) {
	r := make([]byte, len(b))
	for i := range b {
		r[i] = ^b[i]
	}
	return r, nil
}
func (c cofreFalso) Desproteger(b []byte) ([]byte, error) {
	if c.falhaAbrir {
		return nil, errors.New("blob de outro computador")
	}
	return cofreFalso{}.Proteger(b)
}

func TestImpressaoEhSha256DoTextoDaChave(t *testing.T) {
	c, err := Gerar(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	txt := c.PublicaTexto()
	if len(txt) != 43 {
		t.Fatalf("texto da chave publica deveria ter 43 caracteres, tem %d", len(txt))
	}
	h := sha256.Sum256([]byte(txt))
	if c.Impressao() != hex.EncodeToString(h[:]) {
		t.Fatal("impressao diferente de SHA-256 hex do texto (o banco calcula assim)")
	}
	if got := strings.ReplaceAll(ImpressaoLegivel(c.Impressao()), " ", ""); got != c.Impressao() {
		t.Fatal("agrupar nao pode alterar os caracteres")
	}
	pub, err := PublicaDoTexto(txt)
	if err != nil || !bytes.Equal(pub, c.Publica()) {
		t.Fatalf("ida e volta do texto falhou: %v", err)
	}
	if _, err := PublicaDoTexto("curto"); err == nil {
		t.Fatal("texto invalido deveria falhar")
	}
}

func TestRepositorioNaoGravaSementeEmClaroENaoTrocaChave(t *testing.T) {
	r := &Repositorio{Caminho: filepath.Join(t.TempDir(), "sub", "chave.bin"), Cofre: cofreFalso{}}
	if _, err := r.Carregar(); !errors.Is(err, ErrSemChave) {
		t.Fatalf("esperava ErrSemChave, veio %v", err)
	}
	c1, criou, err := r.CriarSeAusente()
	if err != nil || !criou {
		t.Fatalf("criar: %v criou=%v", err, criou)
	}
	bruto, _ := os.ReadFile(r.Caminho)
	if bytes.Contains(bruto, c1.Semente()) {
		t.Fatal("a semente apareceu em claro no arquivo")
	}
	c2, criou2, err := r.CriarSeAusente()
	if err != nil || criou2 {
		t.Fatalf("segunda chamada nao pode recriar: %v criou=%v", err, criou2)
	}
	if c1.PublicaTexto() != c2.PublicaTexto() {
		t.Fatal("a chave mudou entre chamadas")
	}
	if _, err := os.Stat(r.Caminho + ".tmp"); err == nil {
		t.Fatal("sobrou arquivo temporario")
	}
	if err := r.Remover(); err != nil || r.Existe() {
		t.Fatalf("remover: %v", err)
	}
	if err := r.Remover(); err != nil {
		t.Fatalf("remover de novo deveria ser silencioso: %v", err)
	}
}

func TestRepositorioBlobDeOutroComputadorFalha(t *testing.T) {
	dir := t.TempDir()
	r := &Repositorio{Caminho: filepath.Join(dir, "chave.bin"), Cofre: cofreFalso{}}
	if _, _, err := r.CriarSeAusente(); err != nil {
		t.Fatal(err)
	}
	r2 := &Repositorio{Caminho: r.Caminho, Cofre: cofreFalso{falhaAbrir: true}}
	if _, err := r2.Carregar(); err == nil {
		t.Fatal("blob que o cofre nao abre deveria dar erro")
	}
}

func TestRestritorChamadoAntesDeEscrever(t *testing.T) {
	var vistoVazio bool
	r := &Repositorio{Caminho: filepath.Join(t.TempDir(), "k.bin"), Cofre: cofreFalso{},
		Restringir: func(p string) error {
			b, err := os.ReadFile(p)
			vistoVazio = err == nil && len(b) == 0
			return nil
		}}
	if _, _, err := r.CriarSeAusente(); err != nil {
		t.Fatal(err)
	}
	if !vistoVazio {
		t.Fatal("a restricao deve ser aplicada com o arquivo ainda vazio")
	}
	falha := &Repositorio{Caminho: filepath.Join(t.TempDir(), "k.bin"), Cofre: cofreFalso{},
		Restringir: func(string) error { return errors.New("sem permissao") }}
	if _, _, err := falha.CriarSeAusente(); err == nil {
		t.Fatal("se nao der para restringir, nao pode gravar")
	}
	if falha.Existe() {
		t.Fatal("chave nao pode existir se a restricao falhou")
	}
}
