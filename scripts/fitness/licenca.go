package main

import (
	"regexp"
	"strings"
)

// Licenca identificada pelo texto do arquivo LICENSE.
type Licenca string

const (
	MIT          Licenca = "MIT"
	BSD          Licenca = "BSD"
	Apache2      Licenca = "Apache-2.0"
	ISC          Licenca = "ISC"
	Zlib         Licenca = "Zlib"
	ZPL          Licenca = "ZPL-2.1"
	Copyleft     Licenca = "COPYLEFT (GPL/AGPL/LGPL)"
	Restritiva   Licenca = "RESTRITIVA (Commons Clause, Sleepycat, licenca JSON)"
	ExcecaoGCC   Licenca = "GCC Runtime Library Exception"
	Desconhecida Licenca = "DESCONHECIDA"
)

// Permitida: so licencas permissivas (regra do projeto, 2.3.65.11 item 9).
func (l Licenca) Permitida() bool {
	switch l {
	case MIT, BSD, Apache2, ISC, Zlib, ZPL:
		return true
	}
	return false
}

// spdxCopyleft pega identificadores SPDX (GPL-2.0-only, LGPL-3.0-or-later,
// AGPL-3.0...) mesmo quando o arquivo traz so a etiqueta e nao o texto.
var spdxCopyleft = regexp.MustCompile(`\b(a|l)?gpl-[0-9]`)

// Classificar le o texto de uma licenca. Copyleft e restritivas vencem qualquer
// outra pista: um arquivo que cita a GPL (por nome ou por identificador SPDX),
// a Commons Clause, a Sleepycat ou a licenca JSON ("para o bem, nao para o mal")
// nunca e aceito automaticamente.
func Classificar(texto string) Licenca {
	t := strings.ToLower(strings.Join(strings.Fields(texto), " "))
	switch {
	case strings.Contains(t, "gnu affero general public license"),
		strings.Contains(t, "gnu lesser general public license"),
		strings.Contains(t, "gnu library general public license"),
		strings.Contains(t, "gnu general public license"),
		spdxCopyleft.MatchString(t):
		return Copyleft
	case strings.Contains(t, "commons clause"),
		strings.Contains(t, "sleepycat"),
		strings.Contains(t, "shall be used for good, not evil"):
		return Restritiva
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
	case strings.Contains(t, "zope public license"):
		return ZPL
	}
	return Desconhecida
}

// TemExcecaoRuntimeGCC: o texto e a GCC Runtime Library Exception (libgcc), que
// permite ligar a biblioteca de apoio do GCC a programas de qualquer licenca.
func TemExcecaoRuntimeGCC(texto string) bool {
	t := strings.ToLower(strings.Join(strings.Fields(texto), " "))
	return strings.Contains(t, "gcc runtime library exception")
}
