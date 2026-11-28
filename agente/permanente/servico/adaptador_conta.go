package servico

import (
	"errors"

	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
)

// VerificadorConta liga o canal ao conta.Autenticador: cada conferencia conta
// como tentativa (5 erros = bloqueio de 15 min, gravado em disco).
type VerificadorConta struct{ A *conta.Autenticador }

// Conferir traduz o resultado do Autenticador para o do canal.
func (v VerificadorConta) Conferir(senha, totp string) canal.Resultado {
	err := v.A.Autenticar(senha, totp)
	if err == nil {
		return canal.Resultado{OK: true}
	}
	var bl *conta.ErroBloqueado
	if errors.As(err, &bl) {
		return canal.Resultado{Bloqueado: true, BloqueadoAte: bl.Ate}
	}
	var et *conta.ErroTentativa
	if errors.As(err, &et) {
		r := canal.Resultado{Restantes: et.Restantes, Bloqueado: et.Bloqueou}
		if et.Bloqueou {
			if info, err := v.A.Info(); err == nil {
				r.BloqueadoAte = info.BloqueadoAte
			}
		}
		return r
	}
	return canal.Resultado{} // erro interno (arquivo corrompido etc.): nunca libera
}
