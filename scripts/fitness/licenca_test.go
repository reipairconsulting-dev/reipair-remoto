package main

import "testing"

func TestClassificar(t *testing.T) {
	casos := []struct {
		nome  string
		texto string
		quer  Licenca
	}{
		{"mit", "MIT License\n\nPermission is hereby granted, free of charge, to any person", MIT},
		{"bsd3", "Redistribution and use in source and binary forms, with or without\nmodification, are permitted", BSD},
		{"apache", "Apache License\n Version 2.0, January 2004", Apache2},
		{"isc", "Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee", ISC},
		{"zlib", "Altered source versions must be plainly marked as such", Zlib},
		{"gpl", "GNU GENERAL PUBLIC LICENSE Version 3", Copyleft},
		{"agpl", "GNU AFFERO GENERAL PUBLIC LICENSE", Copyleft},
		{"lgpl", "GNU Lesser General Public License", Copyleft},
		{"vazio", "", Desconhecida},
		{"proprietaria", "Todos os direitos reservados", Desconhecida},
		// Texto permissivo que cita a GPL nunca passa sozinho.
		{"mit-citando-gpl", "Permission is hereby granted, free of charge ... incompatible with the GNU General Public License", Copyleft},
	}
	for _, c := range casos {
		if got := Classificar(c.texto); got != c.quer {
			t.Errorf("%s: esperava %s, veio %s", c.nome, c.quer, got)
		}
	}
	for _, l := range []Licenca{Copyleft, Desconhecida} {
		if l.Permitida() {
			t.Errorf("%s nao pode ser permitida", l)
		}
	}
}
