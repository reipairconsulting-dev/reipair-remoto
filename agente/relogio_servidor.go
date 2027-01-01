package main

import (
	"crypto/x509"
	"errors"
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

// relogioServidor guarda quanto o relogio deste computador difere do servidor (28/12/2026: um PC 2 min adiantado nao conseguia cadastrar). A hora vem do
// cabecalho Date das respostas da Edge, por HTTPS com certificado conferido; o limite de 60 s do servidor continua o mesmo.
type relogioServidor struct{ desvio atomic.Int64 } // nanossegundos a somar ao relogio local

// toleranciaRelogio: diferenca pequena (arredondamento do Date, demora da rede) nao mexe em nada.
const toleranciaRelogio = 5 * time.Second

func (r *relogioServidor) agora() time.Time { return time.Now().Add(time.Duration(r.desvio.Load())) }

// aprender usa o meio do caminho entre o envio e a resposta. Devolve true se a hora usada mudou.
func (r *relogioServidor) aprender(resp *http.Response, envio, volta time.Time) bool {
	if resp == nil {
		return false
	}
	d, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil {
		return false
	}
	novo := d.Sub(envio.Add(volta.Sub(envio) / 2))
	if novo.Abs() <= toleranciaRelogio {
		novo = 0
	}
	antes := time.Duration(r.desvio.Load())
	if (novo - antes).Abs() <= toleranciaRelogio {
		return false
	}
	r.desvio.Store(int64(novo))
	log.Printf("relogio: este computador difere %s do servidor; usando a hora do servidor", novo.Round(time.Second))
	return true
}

var errDataErrada = errors.New("a data deste computador esta errada")

// erroDeData: com a data muito errada o certificado parece vencido ou ainda nao valido, e a conexao nem comeca.
func erroDeData(err error) bool {
	var c x509.CertificateInvalidError
	return errors.As(err, &c) && c.Reason == x509.Expired
}

// textoFalhaRegistro diz na janela o que aconteceu e o que fazer, em vez de "sem conexao" para tudo.
func textoFalhaRegistro(err error) string {
	switch {
	case errors.Is(err, errDataErrada):
		return "A data deste computador está errada. Acerte a data e a hora do Windows."
	case errors.Is(err, errSemRede):
		return "Sem internet ou servidor fora do ar. Tentando de novo..."
	case errors.Is(err, errosEdge["limite"]):
		return "Muitas tentativas neste local. Espere até 1 hora, com o programa aberto."
	case errors.Is(err, errEdgeIndisponivel):
		return "O servidor está com problema. Tentando de novo..."
	}
	return "O servidor recusou o cadastro. Baixe a versão nova do ReiPair Remoto."
}
