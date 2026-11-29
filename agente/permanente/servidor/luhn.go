package servidor

// LuhnValido confere o verificador Luhn de um numero so de digitos. E a MESMA conta de remoto.fn_luhn_valido (SQL) e de luhnValido (TypeScript);
// os vetores fixos de luhn_test.go sao os mesmos dos outros dois lados.
func LuhnValido(p string) bool {
	if p == "" {
		return false
	}
	soma, dobrar := 0, false
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
		d := int(p[i] - '0')
		if dobrar {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		soma += d
		dobrar = !dobrar
	}
	return soma%10 == 0
}

// IDValido diz se o texto e um ID publico: 9 digitos, o primeiro de 1 a 9, com verificador Luhn.
func IDValido(id string) bool {
	return reID.MatchString(id) && LuhnValido(id)
}
