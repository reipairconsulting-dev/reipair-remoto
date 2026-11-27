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
		{"spdx-gpl", "SPDX-License-Identifier: GPL-2.0-only", Copyleft},
		{"spdx-lgpl", "// SPDX-License-Identifier: LGPL-3.0-or-later", Copyleft},
		{"spdx-agpl", "AGPL-3.0", Copyleft},
		{"spdx-mit-com-gpl-na-linha", "SPDX-License-Identifier: MIT OR GPL-2.0", Copyleft},
		{"commons-clause", "Apache License Version 2.0 ... with Commons Clause License Condition v1.0", Restritiva},
		{"sleepycat", "Sleepycat License Redistribution and use in source and binary forms", Restritiva},
		{"json", "Permission is hereby granted, free of charge ... The Software shall be used for Good, not Evil.", Restritiva},
		{"zpl", "Zope Public License (ZPL) Version 2.1", ZPL},
		// Texto permissivo que cita a GPL nunca passa sozinho.
		{"mit-citando-gpl", "Permission is hereby granted, free of charge ... incompatible with the GNU General Public License", Copyleft},
	}
	for _, c := range casos {
		if got := Classificar(c.texto); got != c.quer {
			t.Errorf("%s: esperava %s, veio %s", c.nome, c.quer, got)
		}
	}
	for _, l := range []Licenca{Copyleft, Desconhecida, Restritiva, ExcecaoGCC} {
		if l.Permitida() {
			t.Errorf("%s nao pode ser permitida", l)
		}
	}
}

func TestExcecaoRuntimeGCC(t *testing.T) {
	if !TemExcecaoRuntimeGCC("GCC RUNTIME LIBRARY EXCEPTION Version 3.1") {
		t.Error("deveria reconhecer a excecao")
	}
	if TemExcecaoRuntimeGCC("GNU GENERAL PUBLIC LICENSE Version 3") {
		t.Error("a GPL pura nao tem excecao")
	}
}
