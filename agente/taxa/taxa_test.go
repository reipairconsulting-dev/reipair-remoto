package taxa

import "testing"

func TestPerfisESubidaRapidaDescidaLenta(t *testing.T) {
	c := Novo(Config{MaxKbps: 3000})
	if k, _ := c.Atualizar(Amostra{Atividade: 1}); k != 3000 || c.Perfil() != Video {
		t.Fatalf("video deveria subir na hora ao teto: %d %v", k, c.Perfil())
	}
	// Descer exige 3 janelas.
	c.Atualizar(Amostra{Atividade: 0.3})
	c.Atualizar(Amostra{Atividade: 0.3})
	if c.Perfil() != Video {
		t.Fatal("desceu cedo demais")
	}
	if k, m := c.Atualizar(Amostra{Atividade: 0.3}); k != 1200 || !m || c.Perfil() != Escritorio {
		t.Fatalf("esperava escritorio/1200, veio %d %v", k, c.Perfil())
	}
	for i := 0; i < 3; i++ {
		c.Atualizar(Amostra{Atividade: 0})
	}
	if c.Perfil() != Ocioso || c.alvoAtual != 400 {
		t.Fatalf("esperava ocioso/400, veio %v/%d", c.Perfil(), c.alvoAtual)
	}
	if k, _ := c.Atualizar(Amostra{Atividade: 0.9}); k != 3000 {
		t.Fatalf("movimento deveria voltar a 3000, veio %d", k)
	}
}

func TestPerdaCortaEDepoisRecupera(t *testing.T) {
	c := Novo(Config{MaxKbps: 3000})
	c.Atualizar(Amostra{Atividade: 1})
	k, _ := c.Atualizar(Amostra{Atividade: 1, Perda: 0.2})
	if k != 2250 {
		t.Fatalf("esperava 2250 apos perda, veio %d", k)
	}
	for i := 0; i < 40; i++ {
		k, _ = c.Atualizar(Amostra{Atividade: 1})
	}
	if k != 3000 {
		t.Fatalf("deveria recuperar o teto, veio %d", k)
	}
}

func TestPisoENaoPassaDoMaximo(t *testing.T) {
	c := Novo(Config{MaxKbps: 800})
	if k, _ := c.Atualizar(Amostra{Atividade: 1}); k != 800 {
		t.Fatalf("nao pode passar do maximo, veio %d", k)
	}
	var k int
	for i := 0; i < 30; i++ {
		k, _ = c.Atualizar(Amostra{Atividade: 1, Perda: 0.5})
	}
	if k != 250 {
		t.Fatalf("esperava piso 250, veio %d", k)
	}
}
