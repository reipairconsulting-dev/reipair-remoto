package main

import "strings"

// Licenca identificada pelo texto do arquivo LICENSE.
type Licenca string

const (
	MIT          Licenca = "MIT"
	BSD          Licenca = "BSD"
	Apache2      Licenca = "Apache-2.0"
	ISC          Licenca = "ISC"
	Zlib         Licenca = "Zlib"
	Copyleft     Licenca = "COPYLEFT (GPL/AGPL/LGPL)"
	Desconhecida Licenca = "DESCONHECIDA"
)

// Permitida: so licencas permissivas (regra do projeto, 2.3.65.11 item 9).
func (l Licenca) Permitida() bool {
	switch l {
	case MIT, BSD, Apache2, ISC, Zlib:
		return true
	}
	return false
}

// Classificar le o texto de uma licenca. Copyleft vence qualquer outra pista:
// um arquivo que cita a GPL nunca e aceito automaticamente.
func Classificar(texto string) Licenca {
	t := strings.ToLower(strings.Join(strings.Fields(texto), " "))
	switch {
	case strings.Contains(t, "gnu affero general public license"),
		strings.Contains(t, "gnu lesser general public license"),
		strings.Contains(t, "gnu library general public license"),
		strings.Contains(t, "gnu general public license"):
		return Copyleft
	case strings.Contains(t, "apache license") && strings.Contains(t, "version 2.0"):
		return Apache2
	case strings.Contains(t, "permission is hereby granted, free of charge"):
		return MIT
	case strings.Contains(t, "redistribution and use in source and binary forms"):
		return BSD
	case strings.Contains(t, "permission to use, copy, modify, and/or distribute this software for any purpose"):
		return ISC
	case strings.Contains(t, "altered source versions must be plainly marked"):
		return Zlib
	}
	return Desconhecida
}
