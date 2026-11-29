#!/usr/bin/env bash
# Regera agente/rsrc_windows_amd64.syso (icone e informacoes de versao do ReiPairRemoto.exe) com windres (GNU binutils, MSYS2 UCRT64).
# O .ico (16, 24, 32, 48, 64, 128 e 256 px) sai do favicon do ReiPairSyS (public/favicon.png). Rodar a partir de reipair-remoto/.
set -euo pipefail
export PATH="$(cygpath -u "${RAIZ_UCRT64:-C:/msys64/ucrt64}")/bin:$PATH"
cd "$(dirname "$0")/../agente/recursos"
windres --target=pe-x86-64 -O coff -i reipair.rc -o ../rsrc_windows_amd64.syso
echo "ok: agente/rsrc_windows_amd64.syso"
