; Instalador do ReiPair Remoto (programa com janela, usuario logado), 2.3.65.25.19. Arquivo so ASCII de proposito.
; Ferramenta: Inno Setup 6 (mesma do instalador do acesso permanente; ver LICENCAS-TERCEIROS.md).
;
; Compilar (depois de gerar dist\ReiPairRemoto.exe):
;   iscc instalador\reipair-remoto-portatil.iss
;   (saida: instalador\saida\ReiPairRemotoSetup.exe)
;
; O instalador roda elevado (UAC uma vez). Cria UMA regra do Firewall do Windows chamada "ReiPair Remoto": ENTRADA, UDP, presa ao caminho do
; programa instalado, perfis Privado e Publico (sem entrada TCP e sem regra de saida). Antes de criar, apaga a de mesmo nome E mesmo caminho
; (nunca duplica e nunca apaga a regra da copia portatil); a desinstalacao apaga so a deste caminho. O netsh e chamado pela pasta do sistema.
; "Iniciar junto com o Windows": a entrada HKCU Run e criada pelo PROPRIO programa (--ligar-inicio) rodando como o usuario original, nunca por este
; instalador elevado (que gravaria no HKCU do administrador). A desinstalacao sempre apaga o valor ReiPairRemoto do HKCU Run.
; Sem assinatura de codigo: o Windows mostra o aviso do SmartScreen.

#define NomeApp "ReiPair Remoto"
#define Versao "0.5.2"
#define Regra "ReiPair Remoto"

[Setup]
AppId={{7E2D9B64-3A15-4F8C-A1D0-5C6B8E9F2A47}
AppName={#NomeApp}
AppVersion={#Versao}
AppPublisher=Grupo ReiPair
DefaultDirName={autopf}\ReiPair Remoto
DisableDirPage=yes
DefaultGroupName=ReiPair Remoto
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=saida
OutputBaseFilename=ReiPairRemotoSetup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
WizardImageFile=imagens\lateral-164.bmp,imagens\lateral-205.bmp,imagens\lateral-246.bmp,imagens\lateral-328.bmp
WizardSmallImageFile=imagens\topo-55.bmp,imagens\topo-69.bmp,imagens\topo-83.bmp,imagens\topo-110.bmp
WizardImageStretch=no
WizardImageBackColor=$38150B
UninstallDisplayName={#NomeApp}
SetupIconFile=..\agente\recursos\reipair.ico
UninstallDisplayIcon={app}\ReiPairRemoto.exe
CloseApplications=yes

[Languages]
Name: "br"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"

[Tasks]
; Mesma entrada que a caixa "Iniciar o ReiPair Remoto junto com o Windows" do programa (HKCU Run, valor ReiPairRemoto, abre minimizado).
Name: "iniciar"; Description: "Iniciar o ReiPair Remoto junto com o Windows"; GroupDescription: "Opcoes:"; Flags: checkedonce

[Files]
Source: "..\dist\ReiPairRemoto.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENCAS-TERCEIROS.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\ReiPair Remoto"; Filename: "{app}\ReiPairRemoto.exe"

[Run]
; Como o usuario que abriu o instalador (nao como administrador): e o HKCU dele que recebe a entrada.
Filename: "{app}\ReiPairRemoto.exe"; Parameters: "--ligar-inicio"; Tasks: iniciar; Flags: runasoriginaluser runhidden waituntilterminated
Filename: "{app}\ReiPairRemoto.exe"; Description: "Abrir o ReiPair Remoto"; Flags: nowait postinstall skipifsilent

[Code]
function Netsh(const Params: String): Boolean;
var
  Codigo: Integer;
begin
  Result := Exec(ExpandConstant('{sys}\netsh.exe'), Params, '', SW_HIDE, ewWaitUntilTerminated, Codigo) and (Codigo = 0);
end;

function CaminhoDoPrograma: String;
begin
  Result := ExpandConstant('{app}\ReiPairRemoto.exe');
end;

// Encerra o ReiPair Remoto antes de copiar ou apagar arquivos (2.3.65.25.23): o X da janela so esconde o programa, entao o CloseApplications sozinho nao basta.
// 1) pede a saida limpa ao proprio programa (ReiPairRemoto.exe -sair, que acha a janela da instancia na sessao do instalador);
// 2) aguarda ate ~5 s e encerra a forca so os processos cujo caminho e exatamente {app}\ReiPairRemoto.exe, de qualquer usuario logado
// (o instalador roda elevado). Nao toca na copia portatil nem em outro processo.
procedure EncerrarReiPairRemoto;
var
  Codigo: Integer;
  Exe, Script: String;
begin
  Exe := CaminhoDoPrograma;
  if FileExists(Exe) then
    Exec(Exe, '-sair', '', SW_HIDE, ewWaitUntilTerminated, Codigo);
  StringChangeEx(Exe, '''', '''''', True);
  Script := '$p=''' + Exe + '''; ' +
    '$f={Get-Process -Name ReiPairRemoto -ErrorAction SilentlyContinue | Where-Object {$_.Path -eq $p}}; ' +
    'for($i=0;$i -lt 10;$i++){ if(-not (& $f)){break}; Start-Sleep -Milliseconds 500 }; ' +
    '& $f | Stop-Process -Force -ErrorAction SilentlyContinue';
  Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
    '-NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "' + Script + '"', '', SW_HIDE, ewWaitUntilTerminated, Codigo);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  EncerrarReiPairRemoto;
  Result := '';
end;

function InitializeUninstall: Boolean;
begin
  EncerrarReiPairRemoto;
  Result := True;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    { Apaga a regra de mesmo nome E mesmo caminho antes: nunca duplica e nao mexe na regra de outra copia. Sem regra antiga o netsh devolve erro, ignorado. }
    Netsh('advfirewall firewall delete rule name="{#Regra}" program="' + CaminhoDoPrograma + '"');
    if not Netsh('advfirewall firewall add rule name="{#Regra}" dir=in action=allow program="' + CaminhoDoPrograma +
         '" protocol=UDP profile=private,public enable=yes') then
      MsgBox('Nao foi possivel criar a regra do Firewall (entrada UDP). O programa funciona mesmo assim; use o botao "Liberar no firewall" dentro dele.', mbInformation, MB_OK);
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
  begin
    Netsh('advfirewall firewall delete rule name="{#Regra}" program="' + CaminhoDoPrograma + '"');
    { Sempre apaga a entrada de inicio do usuario (quem a criou foi o proprio programa; o valor pode existir mesmo se a tarefa nao foi marcada). }
    RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'ReiPairRemoto');
  end;
end;
