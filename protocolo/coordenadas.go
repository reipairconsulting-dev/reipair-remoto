package protocolo

// Limitar01 restringe v ao intervalo [0, 1]. Coordenadas do DataChannel viajam
// normalizadas (0..1 sobre o video); a conversao para pixels e para a escala do
// SendInput e regra do agente (agente/entrada), e a do ponteiro no video e da
// pagina (pagina/regras.js).
func Limitar01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
