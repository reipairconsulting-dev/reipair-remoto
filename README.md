> fonte: ReiPair Cortex (repo privado reipairconsulting-dev/reipair-cortex). Regras e decisões vigentes ficam lá.

# ReiPair Remoto

Suporte remoto assistido do Grupo ReiPair, no estilo AnyDesk: o dono do computador abre o programa, passa o ID de 9 digitos ao tecnico da loja e decide, numa janela Aceitar/Recusar, se libera a tela (e, numa pergunta separada, o mouse e o teclado). Nada acontece sem a confirmacao de quem esta na frente do computador, e uma faixa de aviso fica visivel durante toda a sessao.

Copyright (C) 2026 ReiPair

## Como funciona

- `agente/`: o programa que roda no computador acessado (`ReiPairRemoto.exe`, um unico arquivo para Windows). Captura a tela, codifica em VP8 e envia por WebRTC.
- `sinal-worker/`: Worker da Cloudflare que faz a sinalizacao (um Durable Object por sessao) e a presenca dos computadores.
- `protocolo/`, `sinal/`, `cmd/`, `pagina/`, `scripts/`: protocolo, utilitarios, servico do acesso permanente, pagina de teste e verificacoes do projeto.

Partes do codigo espelham regras de um servico privado da ReiPair (o cadastro de lojas e tecnicos e a assinatura dos pedidos). Esse servico nao faz parte deste repositorio.

## Como compilar

Requisitos: Go (versao de `go.mod`), Windows 64 bits e MSYS2 UCRT64 com `gcc`, `pkgconf`, `binutils` e `libvpx` (a captura VP8 usa cgo).

```
pacman -S mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-pkgconf mingw-w64-ucrt-x86_64-libvpx
bash scripts/gerar-recursos.sh        # gera agente/rsrc_windows_amd64.syso (icone e versao); o arquivo nao e versionado
set CGO_ENABLED=1
set CC=C:\msys64\ucrt64\bin\gcc.exe
set PKG_CONFIG=C:\msys64\ucrt64\bin\pkgconf.exe
go build -trimpath -ldflags "-s -w -H=windowsgui -extldflags=-static" -o dist/ReiPairRemoto.exe ./agente
```

Testes e verificacoes:

```
go test ./...
go run ./scripts/fitness todas        # licencas das dependencias e dominio puro
node --test sinal-worker/test/*.test.mjs
```

O fluxo oficial de compilacao e o de `.github/workflows/ci.yml` (testes) e `.github/workflows/release.yml` (binario de producao, gerado so a partir do codigo deste repositorio). O build de teste (tag de laboratorio) nunca entra no binario do cliente.

## Licenca

Este projeto e software livre sob a GNU Affero General Public License, versao 3 (AGPL-3.0). O texto completo esta em [LICENSE](LICENSE). Nao ha licenciamento comercial alternativo (sem dual-licensing) nem componente proprietario. As dependencias sao todas de licenca permissiva e estao listadas em [LICENCAS-TERCEIROS.md](LICENCAS-TERCEIROS.md).

## Seguranca e contato

Encontrou uma falha de seguranca? Nao abra uma issue publica: escreva para comercial@reipair.com.br com os passos para reproduzir. Veja tambem [CONTRIBUTING.md](CONTRIBUTING.md).

## Politica de assinatura de código

*Code signing policy*

Free code signing provided by [SignPath.io](https://signpath.io), certificate by [SignPath Foundation](https://signpath.org).

Os binarios de release do `ReiPairRemoto.exe` sao compilados pelo GitHub Actions a partir do codigo deste repositorio (`.github/workflows/release.yml`) e enviados para assinatura somente depois da aprovacao manual de cada release.

Papeis da equipe:

- Committers e revisores (Authors e Reviewers): a conta GitHub [reipairconsulting-dev](https://github.com/reipairconsulting-dev). CONFERIR: se a SignPath exigir um link para um time ou lista de membros da organizacao, trocar por ele.
- Aprovadores (Approvers): a conta GitHub [reipairconsulting-dev](https://github.com/reipairconsulting-dev), que aprova manualmente cada solicitacao de assinatura.

Nome do produto nos metadados do binario: "ReiPair Remoto"; a versao do produto e a mesma em todos os arquivos do release.

### Aviso de privacidade

O programa nao grava nem envia a tela para nenhum servidor da ReiPair para guarda: a imagem vai direto de um computador ao outro (WebRTC) durante a sessao aceita, e nada de tela fica gravado no servidor. Alem disso, o programa so transfere para outros sistemas em rede:

- o ID do computador (numero de 9 digitos);
- a presenca (o computador esta ligado e disponivel);
- a sinalizacao da sessao (mensagens de negociacao da conexao WebRTC), que passa pelo Worker da Cloudflare.

Servicos de terceiros usados: Cloudflare (Worker de sinalizacao e presenca). CONFERIR: link da politica de privacidade publica do grupo ReiPair (a SignPath aceita um link proprio no lugar deste texto).
