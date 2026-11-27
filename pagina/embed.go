// Package pagina embute a pagina do tecnico no binario do servidor de
// sinalizacao do E0. Sem script nem estilo inline: a CSP so libera 'self'.
package pagina

import "embed"

//go:embed index.html app.js regras.js estilo.css
var Arquivos embed.FS
