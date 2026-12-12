> fonte: ReiPair Cortex (repo privado reipairconsulting-dev/reipair-cortex). Regras e decisões vigentes ficam lá.

# Licencas de terceiros (E0)

Regra do projeto: dependencias so permissivas (MIT, BSD, Apache, Zlib e ISC, equivalente permissiva); o codigo proprio e AGPL-3.0. GPL, AGPL e LGPL nao entram como dependencia.
Conferido em 27/11/2026 lendo o arquivo LICENSE de cada modulo no cache do Go (`go list -deps` do repositorio inteiro).

## Dependencias diretas

| Biblioteca | Uso | Licenca |
|---|---|---|
| github.com/pion/webrtc/v4 (v4.2.29) | WebRTC (trilha de video, DataChannel, ICE/DTLS/SRTP) | MIT |
| github.com/gorilla/websocket (v1.5.3) | WebSocket da sinalizacao (servidor e agente) | BSD-2-Clause |
| github.com/kbinani/screenshot | captura simples (modo `-captura kbinani`) e enumeracao de monitores | MIT |
| github.com/kirides/go-d3d (v1.0.1) | captura DXGI Desktop Duplication (modo padrao) | MIT |
| golang.org/x/sys (v0.50.0) | SendInput, GDI, tempos de CPU no Windows; DPAPI, ACL, token e CreateProcessAsUser no acesso permanente (E5) | BSD-3-Clause |
| golang.org/x/text (v0.34.0) | `unicode/norm` (normalizacao NFC da senha do acesso permanente, B13) | BSD-3-Clause |
| golang.org/x/crypto (v0.48.0) | `argon2` (hash Argon2id da senha do acesso permanente, E5) | BSD-3-Clause |
| github.com/kardianos/service (v1.3.0) | servico Windows do acesso permanente (E5); LICENSE conferido em 28/11/2026: texto da Zlib ("provided 'as-is'..."), aceita uso comercial e redistribuicao | Zlib |
| libvpx 1.17.0 (do MSYS2, ligada por cgo) | codificacao VP8 | BSD-3-Clause (texto em `licencas/`, ver a tabela de bibliotecas nativas abaixo) |

## Dependencias indiretas (Windows)

| Biblioteca | Licenca |
|---|---|
| github.com/pion/{datachannel, dtls/v3, ice/v4, interceptor, logging, mdns/v2, randutil, rtcp, rtp, sctp, sdp/v3, srtp/v3, stun/v4, transport/v5, turn/v5} | MIT |
| github.com/google/uuid | BSD-3-Clause |
| github.com/lxn/win | BSD-3-Clause |
| github.com/wlynxg/anet | BSD-3-Clause |
| golang.org/x/net, golang.org/x/time | BSD-3-Clause |

| Modulo (so entra em Linux/macOS; nao esta no binario Windows) | Licenca |
|---|---|
| github.com/godbus/dbus/v5 | BSD-2-Clause |
| github.com/jezek/xgb | BSD-3-Clause |
| github.com/gen2brain/shm | BSD-3-Clause |

Esses tres entram na verificacao automatica porque o gate analisa Windows, Linux e macOS; conferir de novo ao abrir E11/E12.

## Codigo proprio nativo (E1)

| Peca | Origem |
|---|---|
| agente/yuv (conversao BGRA para I420 em C) | codigo proprio do repositorio; nao usa libyuv. Compilado com gcc (MinGW-w64 do MSYS2) |

## Bibliotecas nativas ligadas estaticamente ao dist/ReiPairRemoto.exe

O agente e compilado com `-extldflags=-static` (MSYS2 UCRT64, gcc 16.2.0). Versoes e licencas conferidas em 27/11/2026 com `pacman -Qi` no MSYS2; os textos estao na pasta `licencas/` do repositorio, que vai junto no `dist/` (`dist/licencas/`). Nenhuma DLL do MSYS2 acompanha o .exe.

| Biblioteca | Pacote MSYS2 | Licenca (SPDX, segundo o pacote) | Textos em licencas/ |
|---|---|---|---|
| libvpx | mingw-w64-ucrt-x86_64-libvpx 1.17.0-1 | BSD-3-Clause | libvpx-LICENSE.txt, libvpx-PATENTS.txt |
| winpthreads | mingw-w64-ucrt-x86_64-winpthreads 14.0.0.r426 (a mesma fonte do libwinpthread) | MIT AND BSD-3-Clause-Clear | winpthreads-COPYING.txt |
| libgcc | mingw-w64-ucrt-x86_64-libgcc 16.2.0-4 | GPL-3.0-or-later WITH GCC-exception-3.1 (GCC Runtime Library Exception: permite ligar a programas de qualquer licenca) | libgcc-COPYING.RUNTIME.txt, libgcc-COPYING3.txt |
| mingw-w64-crt | mingw-w64-ucrt-x86_64-crt 14.0.0.r426 (CRT do MinGW-w64: inicializacao e runtime) | ZPL-2.1 (partes em dominio publico e BSD) | mingw-w64-crt-COPYING.txt, mingw-w64-crt-COPYING.MinGW-w64-runtime.txt |

Observacoes:
- libvpx: o pacote do MSYS2 nao traz o arquivo LICENSE; os textos `libvpx-LICENSE.txt` e `libvpx-PATENTS.txt` vieram do repositorio oficial (tag v1.17.0, https://github.com/webmproject/libvpx) em 27/11/2026.
- MinGW-w64: o texto do runtime cita cabecalhos e IDLs importados do Wine sob LGPL. Sao so declaracoes usadas na compilacao; nenhum codigo LGPL e ligado ao .exe. Mesmo assim, **revisao juridica antes de distribuir a terceiros** (o teste com o Davi e uso interno).
- libgcc: so a biblioteca de apoio (libgcc, com a excecao de runtime) e ligada; o compilador (GPL) nao entra no .exe.

## Verificacao automatica (fitness function 9 da 2.3.65.11)

`go run ./scripts/fitness licencas` (e `todas`, que inclui a regra de dominio puro). Roda no CI, nos dois jobs (Linux e Windows com `CGO_ENABLED=1`):
- le o LICENSE de cada modulo Go que entra no build para Windows (sem e com cgo), Linux e macOS, classifica pelo texto e falha em GPL/AGPL/LGPL (inclusive o identificador SPDX), Commons Clause, Sleepycat, licenca JSON, licenca desconhecida ou modulo que nao esteja neste documento (comparacao pela celula exata da tabela, nao por trecho de texto);
- confere a tabela de bibliotecas nativas acima: cada biblioteca obrigatoria tem sua linha, cada texto esta citado, existe em `licencas/` e tem o conteudo esperado;
- dominio puro: `protocolo`, `agente/taxa` e `agente/imagem` nao importam pacote de fora do repositorio nem `net`, `os`, `os/exec`, `syscall`, `unsafe`, `time`, e nao usam cgo.
