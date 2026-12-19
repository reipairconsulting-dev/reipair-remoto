package ajudante

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAutorizadorDoBackendUsaFolgaDeLancamentoEDuracaoDeOitoHoras(t *testing.T) {
	if FolgaLancamento != 60*time.Second || DuracaoMaximaBackend != 8*time.Hour {
		t.Fatalf("decisoes da 0.7: folga %v, duracao %v", FolgaLancamento, DuracaoMaximaBackend)
	}
	agora := time.Unix(1_800_000_000, 0)
	pubs, p := chaveEPedido(t, "controle=1", agora) // expira em agora+55 s
	carga, _ := json.Marshal(Ola{Pedido: p})
	novo := func(quando time.Time) *Autorizador {
		return &Autorizador{Publicas: pubs, Agora: func() time.Time { return quando }, Folga: FolgaLancamento, Duracao: DuracaoMaximaBackend}
	}
	// Dentro da folga de 60 s depois do vencimento: vale, e a conexao dura 8 h; a loja sai do pedido assinado.
	au, err := novo(agora.Add(55*time.Second+59*time.Second)).Conferir(carga, p.Computador)
	if err != nil {
		t.Fatalf("dentro da folga: %v", err)
	}
	if au.Loja != "Loja X" || !au.Controle {
		t.Fatalf("autorizacao: %+v", au)
	}
	if want := agora.Add(55*time.Second + 59*time.Second + 8*time.Hour); !au.Expira.Equal(want) {
		t.Fatalf("expira %v, queria %v", au.Expira, want)
	}
	// Alem da folga de 60 s o mesmo pedido, que o ajudante da tela segura ainda aceitaria (3 min), e recusado.
	if _, err := novo(agora.Add(55*time.Second+90*time.Second)).Conferir(carga, p.Computador); err == nil {
		t.Fatal("aceitou pedido vencido alem da folga de lancamento")
	}
	antigo := &Autorizador{Publicas: pubs, Agora: func() time.Time { return agora.Add(55*time.Second + 90*time.Second) }}
	if _, err := antigo.Conferir(carga, p.Computador); err != nil {
		t.Fatalf("o ajudante antigo continua com a folga de 3 min: %v", err)
	}
}
