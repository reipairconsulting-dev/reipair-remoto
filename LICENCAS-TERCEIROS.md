# Licencas de terceiros (E0)

Regra do projeto: aceitas MIT, BSD, Apache, Zlib (e ISC, equivalente permissiva). GPL e AGPL nao entram.
Conferido em 27/11/2026 lendo o arquivo LICENSE de cada modulo no cache do Go (`go list -deps` do repositorio inteiro).

## Dependencias diretas

| Biblioteca | Uso | Licenca |
|---|---|---|
| github.com/pion/webrtc/v4 (v4.2.29) | WebRTC (trilha de video, DataChannel, ICE/DTLS/SRTP) | MIT |
| github.com/gorilla/websocket (v1.5.3) | WebSocket da sinalizacao (servidor e agente) | BSD-2-Clause |
| github.com/kbinani/screenshot | captura simples (modo `-captura kbinani`) e enumeracao de monitores | MIT |
| github.com/kirides/go-d3d (v1.0.1) | captura DXGI Desktop Duplication (modo padrao) | MIT |
| golang.org/x/sys (v0.50.0) | SendInput, GDI, tempos de CPU no Windows | BSD-3-Clause |
| libvpx 1.17.0 (do MSYS2, ligada por cgo) | codificacao VP8 | BSD-3-Clause (arquivo LICENSE nao vem no pacote do MSYS2; texto oficial conferido por [L7] na 2.3.65; **A CONFIRMAR** ao empacotar o binario) |

## Dependencias indiretas (Windows)

| Biblioteca | Licenca |
|---|---|
| github.com/pion/{datachannel, dtls/v3, ice/v4, interceptor, logging, mdns/v2, randutil, rtcp, rtp, sctp, sdp/v3, srtp/v3, stun/v4, transport/v5, turn/v5} | MIT |
| github.com/google/uuid | BSD-3-Clause |
| github.com/lxn/win | BSD-3-Clause |
| github.com/wlynxg/anet | BSD-3-Clause |
| golang.org/x/crypto, golang.org/x/net, golang.org/x/time | BSD-3-Clause |
| libwinpthread-1.dll (MSYS2, exigida pela libvpx) | MIT/BSD (pacote `winpthreads` do MSYS2; texto exato **A CONFIRMAR** ao empacotar) |

Modulos que so entram em Linux/macOS (godbus/dbus, jezek/xgb, gen2brain/shm) nao fazem parte do binario Windows e ficam fora desta lista; conferir ao abrir E11/E12.

## Verificacao automatica (fitness function 9 da 2.3.65.11)

Ainda nao automatizada no E0. No E1: script de CI que roda `go list -deps -f '{{with .Module}}{{.Path}}{{end}}' ./...`, le o LICENSE de cada modulo e falha em GPL/AGPL ou licenca ausente.
