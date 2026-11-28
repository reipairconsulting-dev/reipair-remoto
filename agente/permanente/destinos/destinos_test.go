package destinos

import "testing"

func TestProducaoSoAceitaOsHostsFixos(t *testing.T) {
	d := Producao()
	boas := []string{d.APIBase + "/reipairsys-remoto-agente-vinculo", d.PresencaURL, d.SinalURL,
		"https://" + HostAPI + "/functions/v1/x?a=1"}
	for _, b := range boas {
		if _, err := d.Validar(b); err != nil {
			t.Errorf("%s deveria valer: %v", b, err)
		}
	}
	ruins := []string{
		"https://evil.example/functions/v1/x",
		"https://" + HostAPI + ".evil.example/x",
		"https://evil.example/" + HostAPI,
		"https://" + HostAPI + "@evil.example/x",
		"https://user:pw@" + HostAPI + "/x",
		"https://" + HostAPI + ":8443/x",
		"http://" + HostAPI + "/x",
		"ws://" + HostSinal + "/presenca",
		"wss://" + HostSinal + ":444/presenca",
		"https://127.0.0.1:8788/x", "http://127.0.0.1:8788/x", "ws://localhost/p",
		"ftp://" + HostAPI, "", "https://", "wss://" + HostSinal + "/p#x",
	}
	for _, r := range ruins {
		if _, err := d.Validar(r); err == nil {
			t.Errorf("%q deveria ser recusado", r)
		}
	}
}

func TestHostsEstaoNaListaCombinada(t *testing.T) {
	if HostAPI != "zfnfqcbnxzguforojabq.supabase.co" || HostSite != "reipairsys.reipair.com.br" || HostSinal != "reipair-remoto-sinal.reipairconsulting.workers.dev" {
		t.Fatal("os hosts fixos mudaram: so com revisao de seguranca")
	}
}
