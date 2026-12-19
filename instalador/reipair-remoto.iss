; Instalador COMPLETO do ReiPair Remoto 0.7.0 (programa com janela + servico PORTEIRO do backend SYSTEM por conexao). Arquivo so ASCII de proposito.
; Ferramenta: Inno Setup 6 (licenca permissiva; ver LICENCAS-TERCEIROS.md). NAO instalado neste computador: compilar so depois de instalar o ISCC.
;
; Compilar (depois de gerar dist\ReiPairRemoto.exe e dist\reipair-servico.exe):
;   iscc instalador\reipair-remoto.iss
;   (saida: instalador\saida\ReiPairRemoto-Instalador.exe)
;
; Por que existe: UAC, "Seguranca do Windows" (Windows Hello / senha salva), Ctrl+Alt+Del e bloqueio aparecem na area de trabalho SEGURA, que o programa
; comum nao ve nem controla (a tela do tecnico trava). Este instalador registra o servico "ReiPairRemotoAjudante" (LocalSystem, automatico), que mantem
; na sessao do console o processo "ReiPairRemoto.exe -ajudante-seguro" (SYSTEM). O servico NAO abre porta nem fala com a rede e nao autoriza nada:
; o ajudante so atende o programa instalado, na mesma sessao, depois de reconferir o pedido assinado pelo servidor.
;
; CONVIVE COM / SUBSTITUI A VERSAO PORTATIL (mesmo AppId e mesma pasta de reipair-remoto-portatil.iss): instalar por cima atualiza no lugar. Antes de copiar,
; o programa em execucao e encerrado (-sair e, se preciso, a forca, so o processo desta pasta). O programa tambem tem trava de instancia unica por sessao
; do Windows: uma copia portatil aberta em OUTRA pasta ao mesmo tempo da instalada nao responde (ela mostra um aviso e fecha), entao nunca ha dois agentes
; respondendo ao mesmo ID. Este instalador NAO tem modo silencioso e NAO mexe em politica do Windows (SoftwareSASGeneration, UAC, etc.).
; O fluxo antigo de convite do "acesso permanente" (E5, reipair-servico configurar) NAO faz parte desta versao: nunca foi ligado ao programa.
; Sem assinatura de codigo: o Windows mostra o aviso do SmartScreen.

#define NomeApp "ReiPair Remoto"
#define Versao "0.7.0"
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
UsePreviousAppDir=no
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=saida
OutputBaseFilename=ReiPairRemoto-Instalador
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
WizardImageFile=imagens\lateral-164.bmp,imagens\lateral-205.bmp,imagens\lateral-246.bmp,imagens\lateral-328.bmp
WizardSmallImageFile=imagens\topo-55.bmp,imagens\topo-69.bmp,imagens\topo-83.bmp,imagens\topo-110.bmp
WizardImageStretch=no
WizardImageBackColor=$38150B
UninstallDisplayName={#NomeApp} (com ajudante da tela segura)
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
Source: "..\dist\reipair-servico.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\licencas\*"; DestDir: "{app}\licencas"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\LICENCAS-TERCEIROS.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\ReiPair Remoto"; Filename: "{app}\ReiPairRemoto.exe"

[Run]
; Como o usuario que abriu o instalador (nao como administrador): e o HKCU dele que recebe a entrada.
Filename: "{app}\ReiPairRemoto.exe"; Parameters: "--ligar-inicio"; Tasks: iniciar; Flags: runasoriginaluser runhidden waituntilterminated
Filename: "{app}\ReiPairRemoto.exe"; Description: "Abrir o ReiPair Remoto"; Flags: nowait postinstall skipifsilent

[UninstallRun]
; Para e remove o servico do ajudante ANTES de apagar os arquivos (o desinstalador tambem encerra o programa; ver InitializeUninstall).
Filename: "{app}\reipair-servico.exe"; Parameters: "parar-ajudante"; Flags: runhidden waituntilterminated; RunOnceId: "PararAjudante"
Filename: "{app}\reipair-servico.exe"; Parameters: "desinstalar-ajudante"; Flags: runhidden waituntilterminated; RunOnceId: "DesinstalarAjudante"

[UninstallDelete]
; O vinculo usuario -> computador do ajudante so existe por causa deste programa (pasta de dados de maquina; a pasta e os logs ficam).
Type: files; Name: "{commonappdata}\ReiPair Remoto\ajudante.json"

[Code]
var
  { Verdadeiro quando ja existia uma instalacao (reipair-servico.exe na pasta) ANTES de copiar os arquivos: atualizacao nunca revincula (R1). }
  EhAtualizacao: Boolean;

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

function InitializeSetup: Boolean;
begin
  Result := True;
  if WizardSilent then
  begin
    MsgBox('Este instalador nao tem modo silencioso: o servico da tela segura roda como SYSTEM e a instalacao precisa ser vista por quem a faz.', mbError, MB_OK);
    Result := False;
  end;
end;

function Servico(const Params: String): Integer;
var
  Codigo: Integer;
begin
  Result := -1;
  if FileExists(ExpandConstant('{app}\reipair-servico.exe')) then
    if Exec(ExpandConstant('{app}\reipair-servico.exe'), Params, '', SW_HIDE, ewWaitUntilTerminated, Codigo) then
      Result := Codigo;
end;

{ R1: vincula o ajudante a este usuario SO na primeira instalacao, SO se ele ainda nao tem vinculo, e depois de o administrador CONFIRMAR o computador_id que sera
  vinculado (lido do registro.json do usuario, que o proprio usuario pode editar). Codigo 3 do comando = ja vinculado: nada a fazer, sem perguntar. Em atualizacao
  nao faz nada. O id confirmado e passado em --id: se o registro mudar entre a pergunta e a gravacao, o comando recusa. }
procedure VincularAjudanteComConfirmacao;
var
  Codigo: Integer;
  Arq: String;
  Id: AnsiString;
  Comando: String;
begin
  if EhAtualizacao then
    Exit;
  Comando := ExpandConstant('{app}') + '\reipair-servico.exe';
  Arq := ExpandConstant('{tmp}\vinculo-id.txt');
  DeleteFile(Arq);
  Id := '';
  Codigo := -1;
  if Exec(Comando, 'vincular-ajudante --consultar --saida "' + Arq + '"', '', SW_HIDE, ewWaitUntilTerminated, Codigo) and (Codigo = 3) then
    Exit; { ja existe vinculo para este usuario: o instalador nao mexe }
  if (Codigo = 0) and LoadStringFromFile(Arq, Id) and (Length(Id) = 36) then
  begin
    if MsgBox('O ajudante da tela segura sera vinculado a este usuario e ao computador abaixo (ID lido de registro.json, na pasta do usuario):' + #13#10#13#10 +
              String(Id) + #13#10#13#10 +
              'So continue se este e o computador desta pessoa e o ID bate com o que o ReiPair Remoto mostra na tela dela. Vincular agora?', mbConfirmation, MB_YESNO) = IDYES then
    begin
      if not Exec(Comando, 'vincular-ajudante --id ' + String(Id), '', SW_HIDE, ewWaitUntilTerminated, Codigo) or (Codigo <> 0) then
        MsgBox('Nao foi possivel vincular o ajudante (o ID do computador mudou ou houve erro). Rode depois, num PowerShell como administrador, na conta do usuario: ' +
               '& "' + ExpandConstant('{app}') + '\reipair-servico.exe" vincular-ajudante', mbError, MB_OK);
    end
    else
      MsgBox('O ajudante NAO foi vinculado. Sem isso ele recusa tudo. Para vincular depois: abra o ReiPair Remoto, confira o ID e rode num PowerShell como administrador, na conta do usuario: ' +
             '& "' + ExpandConstant('{app}') + '\reipair-servico.exe" vincular-ajudante', mbInformation, MB_OK);
  end
  else
    MsgBox('Falta um passo para as janelas de permissao do Windows (UAC): vincular o ajudante da tela segura a este usuario. Numa primeira instalacao isto e esperado (o programa precisa ser aberto uma vez para gerar o ID). ' +
           'Abra o ReiPair Remoto, espere o ID de 9 digitos aparecer e, num PowerShell como administrador, rode: ' +
           '& "' + ExpandConstant('{app}') + '\reipair-servico.exe" vincular-ajudante   (use a mesma conta do usuario do computador). Sem isso o ajudante recusa tudo.', mbInformation, MB_OK);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  EhAtualizacao := FileExists(ExpandConstant('{app}\reipair-servico.exe'));
  { Atualizacao ou troca da versao portatil: para o ajudante e o programa ANTES de trocar os arquivos (assim os .exe nao estao em uso). }
  Servico('parar-ajudante');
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
    { Servico do ajudante da tela segura: instalar confere dono e ACL da pasta e dos .exe (recusa instalacao com permissao frouxa) e e idempotente. }
    { Vinculo (A1): o ajudante so aceita o computador que o administrador liga ao usuario (ajudante.json). O comando le o registro.json do usuario que esta rodando este
      instalador (o programa precisa ter sido aberto uma vez para o ID existir). Se ainda nao existir, o instalador avisa e o vinculo e feito depois, com o comando abaixo.
      O vinculo NAO e refeito em atualizacao nem trocado se ja existir (R1): trocar so com o comando manual e --trocar. }
    if Servico('instalar-ajudante') <> 0 then
      MsgBox('O servico do ajudante da tela segura NAO foi instalado. Veja o roteiro de teste (passo de diagnostico) ou reinstale como administrador.', mbError, MB_OK)
    else
    begin
      VincularAjudanteComConfirmacao;
    end;
    if (Servico('iniciar-ajudante') <> 0) then
      MsgBox('O programa foi instalado, mas o servico do ajudante da tela segura NAO foi iniciado. Sem ele, janelas de permissao do Windows (UAC, Seguranca do Windows) ' +
             'continuam travando a tela do tecnico. Veja o roteiro de teste (passo de diagnostico) ou reinstale como administrador.', mbError, MB_OK);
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
