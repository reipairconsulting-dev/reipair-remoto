package main

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/reipair/reipair-remoto/agente/ajudante"
)

const (
	sidA  = "S-1-5-21-111-222-333-1001"
	sidB  = "S-1-5-21-111-222-333-1002"
	compA = "11111111-1111-4111-8111-111111111111"
	compB = "22222222-2222-4222-8222-222222222222"
)

type discoFalso struct {
	arq map[string][]byte
	// erroLer, se nao nulo, e o erro de leitura do ajudante.json (ex.: dono nao confiavel)
	erroLer error
}

func (d *discoFalso) ler(c string) ([]byte, error) {
	if d.erroLer != nil {
		return nil, d.erroLer
	}
	b, ok := d.arq[c]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return b, nil
}
func (d *discoFalso) gravar(c string, b []byte) error { d.arq[c] = b; return nil }

func usuarioCom(registro string) func(string) ([]byte, error) {
	return func(string) ([]byte, error) { return []byte(registro), nil }
}

func TestVincularGravaSIDParaComputador(t *testing.T) {
	d := &discoFalso{arq: map[string][]byte{}}
	res, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compA+`","id_publico":"123456789"}`), `C:\dados`, `C:\u\registro.json`, sidA, opcoesVinculo{})
	if err != nil || !strings.Contains(res.Msg, sidA) || res.ComputadorID != compA {
		t.Fatalf("%+v %v", res, err)
	}
	v, err := ajudante.LerVinculos(d.arq[`C:\dados\ajudante.json`])
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.Computador(sidA); err != nil || got != compA {
		t.Fatalf("%q %v", got, err)
	}
	// outro usuario no mesmo computador: acrescenta, nao troca o primeiro
	if _, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compB+`"}`), `C:\dados`, `x`, sidB, opcoesVinculo{}); err != nil {
		t.Fatal(err)
	}
	v, _ = ajudante.LerVinculos(d.arq[`C:\dados\ajudante.json`])
	if a, _ := v.Computador(sidA); a != compA {
		t.Fatalf("o vinculo do primeiro usuario mudou: %q", a)
	}
	if b, _ := v.Computador(sidB); b != compB {
		t.Fatalf("segundo usuario: %q", b)
	}
}

func TestVincularRecusa(t *testing.T) {
	d := &discoFalso{arq: map[string][]byte{}}
	ok := usuarioCom(`{"computador_id":"` + compA + `"}`)
	// SYSTEM / conta que nao e de usuario
	if _, err := vincularAjudante(d.ler, d.gravar, ok, `p`, `r`, "S-1-5-18", opcoesVinculo{}); err == nil {
		t.Error("vinculou SYSTEM")
	}
	// sem registro.json (o programa nunca rodou): mensagem orienta abrir o programa
	semReg := func(string) ([]byte, error) { return nil, fs.ErrNotExist }
	if _, err := vincularAjudante(d.ler, d.gravar, semReg, `p`, `r`, sidA, opcoesVinculo{}); err == nil || !strings.Contains(err.Error(), "ReiPairRemoto.exe") {
		t.Errorf("sem registro: %v", err)
	}
	// computador_id malformado no registro do usuario (arquivo adulterado)
	for _, ruim := range []string{`{}`, `{"computador_id":"../../x"}`, `lixo`, `{"computador_id":"AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA"}`} {
		if _, err := vincularAjudante(d.ler, d.gravar, usuarioCom(ruim), `p`, `r`, sidA, opcoesVinculo{}); err == nil {
			t.Errorf("aceitou registro %q", ruim)
		}
	}
	// ajudante.json existente invalido ou nao confiavel: nao sobrescreve
	d.arq[`p\ajudante.json`] = []byte("{lixo")
	if _, err := vincularAjudante(d.ler, d.gravar, ok, `p`, `r`, sidA, opcoesVinculo{}); err == nil {
		t.Error("sobrescreveu um ajudante.json invalido")
	}
	d2 := &discoFalso{arq: map[string][]byte{}, erroLer: errors.New("o dono nao e SYSTEM, Administradores nem TrustedInstaller")}
	if _, err := vincularAjudante(d2.ler, d2.gravar, ok, `p`, `r`, sidA, opcoesVinculo{}); err == nil || len(d2.arq) != 0 {
		t.Error("gravou sobre um arquivo de dono nao confiavel")
	}
	if len(d.arq) != 1 {
		t.Errorf("nada novo deveria ter sido gravado: %v", d.arq)
	}
}

// R1: um vinculo existente NAO e trocado sem --trocar; o registro.json adulterado depois do primeiro vinculo nao ganha nada.
func TestVincularNaoTrocaVinculoExistente(t *testing.T) {
	d := &discoFalso{arq: map[string][]byte{}}
	if _, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compA+`"}`), `p`, `r`, sidA, opcoesVinculo{}); err != nil {
		t.Fatal(err)
	}
	antes := string(d.arq[`p\ajudante.json`])
	// registro adulterado (outro id): recusa com o erro de "ja vinculado", codigo proprio, sem gravar
	_, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compB+`"}`), `p`, `r`, sidA, opcoesVinculo{})
	var jv *erroJaVinculado
	if !errors.As(err, &jv) || jv.CodigoSaida() != codigoJaVinculado || jv.Atual != compA || jv.Novo != compB {
		t.Fatalf("esperava erroJaVinculado: %v", err)
	}
	if !strings.Contains(err.Error(), "--trocar") || !strings.Contains(err.Error(), "DIFERENTE") {
		t.Errorf("aviso pouco claro: %v", err)
	}
	// mesmo id tambem nao regrava (idempotente, mas sem erro de falha: continua o codigo 3, que o instalador trata como "nada a fazer")
	if _, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compA+`"}`), `p`, `r`, sidA, opcoesVinculo{}); !errors.As(err, &jv) {
		t.Fatalf("mesmo id: %v", err)
	}
	if string(d.arq[`p\ajudante.json`]) != antes {
		t.Fatal("gravou apesar de ja vinculado")
	}
	// com --trocar, troca
	if _, err := vincularAjudante(d.ler, d.gravar, usuarioCom(`{"computador_id":"`+compB+`"}`), `p`, `r`, sidA, opcoesVinculo{Trocar: true}); err != nil {
		t.Fatal(err)
	}
	v, _ := ajudante.LerVinculos(d.arq[`p\ajudante.json`])
	if got, _ := v.Computador(sidA); got != compB {
		t.Fatalf("--trocar nao trocou: %q", got)
	}
}

// Consultar nao grava e devolve o id; IDEsperado trava o id entre a confirmacao do administrador e a gravacao.
func TestVincularConsultarEIDEsperado(t *testing.T) {
	d := &discoFalso{arq: map[string][]byte{}}
	reg := usuarioCom(`{"computador_id":"` + compA + `"}`)
	res, err := vincularAjudante(d.ler, d.gravar, reg, `p`, `r`, sidA, opcoesVinculo{Consultar: true})
	if err != nil || res.ComputadorID != compA || len(d.arq) != 0 {
		t.Fatalf("consultar: %+v %v %v", res, err, d.arq)
	}
	if _, err := vincularAjudante(d.ler, d.gravar, reg, `p`, `r`, sidA, opcoesVinculo{IDEsperado: compB}); err == nil || len(d.arq) != 0 {
		t.Fatalf("vinculou um id diferente do confirmado: %v", err)
	}
	if _, err := vincularAjudante(d.ler, d.gravar, reg, `p`, `r`, sidA, opcoesVinculo{IDEsperado: compA}); err != nil || len(d.arq) != 1 {
		t.Fatalf("id confirmado: %v", err)
	}
	// ja vinculado: consultar tambem sinaliza (o instalador nao pergunta nada)
	if _, err := vincularAjudante(d.ler, d.gravar, reg, `p`, `r`, sidA, opcoesVinculo{Consultar: true}); err == nil {
		t.Fatal("consultar com vinculo existente deveria sinalizar")
	}
}
