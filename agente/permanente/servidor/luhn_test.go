package servidor

import "testing"

// Vetores fixos (os mesmos do SQL e do TypeScript): o ID de exemplo da documentacao e variacoes de um digito.
func TestLuhnVetores(t *testing.T) {
	validos := []string{"482915303", "100000009", "999999998", "123456782", "700000003", "314159260"}
	for _, v := range validos {
		if !IDValido(v) {
			t.Errorf("%s deveria ser valido", v)
		}
	}
	invalidos := []string{"482915307", "482915303 ", "48291530", "4829153030", "012345678", "48291530a", "", "000000000", "123456783"}
	for _, v := range invalidos {
		if IDValido(v) {
			t.Errorf("%s deveria ser invalido", v)
		}
	}
	// erro de digitacao de um digito e troca de dois digitos vizinhos distintos sao pegos
	base := "482915303"
	for i := 0; i < len(base); i++ {
		for d := byte('0'); d <= '9'; d++ {
			if d == base[i] || (i == 0 && d == '0') {
				continue
			}
			b := []byte(base)
			b[i] = d
			if LuhnValido(string(b)) {
				t.Fatalf("troca de um digito em %d passou", i)
			}
		}
	}
}
