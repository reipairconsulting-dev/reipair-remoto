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

## Verificacao automatica (fitness function 9 da 2.3.65.11)

Pronta no E1: `go run ./scripts/fitness licencas` (e `todas`, que inclui a regra de dominio puro). Le o LICENSE de cada modulo Go que entra no build para Windows, Linux e macOS, classifica pelo texto e falha em GPL/AGPL/LGPL, licenca desconhecida ou modulo que nao esteja neste documento. Roda no CI (`.github/workflows/ci.yml`). As bibliotecas nativas (libvpx, winpthreads) sao conferidas a mao ao empacotar (ver abaixo).

## Bibliotecas nativas do pacote dist/ (conferir ao publicar)

O `dist/agente.exe` e ligado de forma estatica a libvpx 1.17.0 (BSD-3-Clause) e ao winpthreads (MIT/BSD, pacote do MSYS2). Ao distribuir o binario, incluir o texto da licenca da libvpx (arquivo `LICENCA-libvpx.txt` em `dist/`, copiado do codigo-fonte oficial) e do winpthreads. Texto conferido: **A CONFIRMAR** antes de entregar a terceiros (o teste com o Davi e uso interno).
