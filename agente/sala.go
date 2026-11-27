package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/reipair/reipair-remoto/protocolo"
)

// alfabetoSala: minusculas e digitos sem os que se confundem (0 o, 1 l i).
// 31 simbolos: 24 caracteres dao ~119 bits, 26 dao ~129 bits.
const alfabetoSala = "abcdefghjkmnpqrstuvwxyz23456789"

const tamanhoSalaGerada = 26

// GerarCodigoSala devolve um codigo aleatorio de n caracteres (24 a 32) do
// alfabeto sem ambiguos, sorteado com crypto/rand e sem vies (descarta os bytes
// que nao cabem num multiplo do tamanho do alfabeto).
func GerarCodigoSala(n int) (string, error) {
	if n < 24 || n > 32 {
		return "", errors.New("o codigo da sala deve ter entre 24 e 32 caracteres")
	}
	limite := 256 - 256%len(alfabetoSala) // bytes >= limite sao descartados
	saida := make([]byte, 0, n)
	buf := make([]byte, n*2)
	for len(saida) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("sem fonte de aleatoriedade: %w", err)
		}
		for _, b := range buf {
			if int(b) >= limite {
				continue
			}
			saida = append(saida, alfabetoSala[int(b)%len(alfabetoSala)])
			if len(saida) == n {
				break
			}
		}
	}
	return string(saida), nil
}

// ValidarSalaInformada confere um codigo passado em -sala: mesmo minimo do servidor.
func ValidarSalaInformada(s string) error {
	if !protocolo.CodigoSalaForte(s, protocolo.SalaMinimaPadrao) {
		return fmt.Errorf("codigo de sala invalido: use %d a 32 caracteres (letras, numeros, hifen); deixe vazio para o agente gerar um aleatorio", protocolo.SalaMinimaPadrao)
	}
	return nil
}

// ValidarURLSinal exige wss:// fora da rede local. ws:// so e aceito para
// loopback, endereco privado/link-local, "localhost", nome sem ponto (rede
// interna) ou *.local: o video nao passa pela sinalizacao, mas o codigo e as
// ofertas passam, e em texto puro na internet qualquer um no caminho le a sala.
func ValidarURLSinal(bruto string) (*url.URL, error) {
	u, err := url.Parse(bruto)
	if err != nil || u.Host == "" {
		return nil, errors.New("endereco da sinalizacao invalido")
	}
	switch strings.ToLower(u.Scheme) {
	case "wss":
		return u, nil
	case "ws":
		if hostLocal(u.Hostname()) {
			return u, nil
		}
		return nil, errors.New("fora da rede local use wss:// (ws:// em texto puro so e aceito em localhost e enderecos privados)")
	}
	return nil, errors.New("o endereco da sinalizacao deve comecar com ws:// (rede local) ou wss://")
}

func hostLocal(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return !strings.Contains(h, ".") && h != "" // nome de rede interna (ex.: "servidor")
}
