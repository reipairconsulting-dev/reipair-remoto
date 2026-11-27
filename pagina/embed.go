// Package pagina embute a pagina do tecnico (index.html + app.js) no binario
// do servidor de sinalizacao do E0.
package pagina

import "embed"

//go:embed index.html app.js
var Arquivos embed.FS
