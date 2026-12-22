# Gera instalador/saida/ReiPairRemoto-Store.msix a partir de dist/ReiPairRemoto.exe. Sem assinatura: quem assina e a Microsoft Store, depois da certificacao.
# Sem os dados do Partner Center usa valores de teste: serve para conferir o pacote, nao para enviar.
param(
  [string]$Identidade = "ReiPair.Remoto.Teste",
  [string]$Editor = "CN=ReiPair-Teste",
  [string]$EditorNome = "ReiPair"
)
$ErrorActionPreference = "Stop"
$raiz = Resolve-Path "$PSScriptRoot\..\.."
$versao = [regex]::Match((Get-Content "$raiz\agente\modo_computador.go" -Raw), 'versaoPrograma = "(\d+\.\d+\.\d+)"').Groups[1].Value
if (-not $versao) { throw "versao do programa nao encontrada" }
$kit = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\makeappx.exe" | Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1
if (-not $kit) { throw "makeappx.exe (SDK do Windows) nao encontrado" }
$pasta = Join-Path ([IO.Path]::GetTempPath()) ("reipair-msix-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory $pasta | Out-Null
try {
  Copy-Item "$raiz\dist\ReiPairRemoto.exe" $pasta
  Copy-Item "$raiz\LICENCAS-TERCEIROS.md" $pasta
  Copy-Item -Recurse "$raiz\licencas" "$pasta\licencas"
  Copy-Item -Recurse "$PSScriptRoot\Assets" "$pasta\Assets"
  $esc = { param($t) [Security.SecurityElement]::Escape($t) }
  $m = [IO.File]::ReadAllText("$PSScriptRoot\AppxManifest.xml")
  $m = $m.Replace("__IDENTIDADE__", (& $esc $Identidade)).Replace("__EDITOR__", (& $esc $Editor)).Replace("__EDITOR_NOME__", (& $esc $EditorNome)).Replace("__VERSAO__", $versao)
  [IO.File]::WriteAllText("$pasta\AppxManifest.xml", $m, (New-Object Text.UTF8Encoding $false))
  New-Item -ItemType Directory -Force "$raiz\instalador\saida" | Out-Null
  $saida = "$raiz\instalador\saida\ReiPairRemoto-Store.msix"
  & $kit.FullName pack /o /d $pasta /p $saida
  if ($LASTEXITCODE -ne 0) { throw "makeappx falhou ($LASTEXITCODE)" }
  Write-Host "Pacote: $saida (versao $versao, identidade $Identidade)"
} finally { Remove-Item -Recurse -Force $pasta }
