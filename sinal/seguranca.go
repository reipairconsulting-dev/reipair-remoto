package main

import "net/http"

// cabecalhosSeguros acrescenta CSP, frame-ancestors e afins a pagina do
// tecnico (S10). connect-src lista o proprio host em ws/wss porque 'self' nao
// cobre WebSocket em todos os navegadores.
func cabecalhosSeguros(proximo http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"media-src 'self' blob: mediastream:; connect-src 'self' ws://"+r.Host+" wss://"+r.Host+"; "+
			"base-uri 'none'; form-action 'none'; object-src 'none'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		proximo.ServeHTTP(w, r)
	})
}
