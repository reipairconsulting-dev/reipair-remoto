; Instalador do acesso permanente do ReiPair Remoto (E5, 2.3.65.23).
; Ferramenta: Inno Setup 6 (licenca propria permissiva, uso comercial permitido; a
; licenca pede manter os avisos de copyright/enderecos que o instalador gerado
; ja traz, ver LICENCAS-TERCEIROS.md). Este arquivo e so ASCII de proposito.
;
; Compilar (depois de instalar o Inno Setup 6 e gerar o dist/):
;   iscc instalador\reipair-remoto.iss
;   (saida: instalador\saida\ReiPairRemoto-Instalador.exe)
;
; Parametros (vem do link do instalador enviado ao contato cadastrado do dono):
;   /dispositivo=<id>  /token=<token do instalador>
; SO ISSO. Os enderecos da API, da presenca e da sinalizacao estao FIXOS dentro do
; reipair-servico.exe (B1); o nome e o CNPJ da loja vem da resposta do servidor,
; depois de ele validar o token, e sao mostrados no console do passo "configurar".
; NAO existe instalacao silenciosa: /SILENT e /VERYSILENT sao recusados e a senha
; SO e digitada no console do passo "configurar" (nunca em parametro).
; A pasta de instalacao e FIXA em Arquivos de Programas (B4): /DIR e recusado.
;
; O instalador SEM assinatura de codigo (decisao 9 da 2.3.65.2): o Windows mostra o
; aviso do SmartScreen; ver LEIAME-acesso-permanente.txt.

#define NomeApp "ReiPair Remoto"
#define Versao "0.5.1"

[Setup]
AppId={{B3A1F5D2-6C57-4C7E-9E0B-1A2C3D4E5F60}
AppName={#NomeApp}
AppVersion={#Versao}
AppPublisher=Grupo ReiPair
DefaultDirName={autopf}\ReiPair Remoto
; B4: o dono nao escolhe a pasta, e uma instalacao anterior em outro lugar nao e reaproveitada.
DisableDirPage=yes
UsePreviousAppDir=no
DefaultGroupName=ReiPair Remoto
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=saida
OutputBaseFilename=ReiPairRemoto-Instalador
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayName={#NomeApp} (acesso permanente)
CloseApplications=yes

[Languages]
Name: "br"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"

[Files]
Source: "..\dist\agente.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\reipair-servico.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\licencas\*"; DestDir: "{app}\licencas"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\LICENCAS-TERCEIROS.md"; DestDir: "{app}"; Flags: ignoreversion

[Run]
; So depois de o passo "configurar" ter dado certo OU de ja existir um acesso valido (atualizacao, B8).
; "instalar-servico" confere dono e ACL da pasta e dos executaveis (B4) e e idempotente.
Filename: "{app}\reipair-servico.exe"; Parameters: "instalar-servico"; Flags: runhidden waituntilterminated; Check: AcessoValido; StatusMsg: "Registrando o servico..."
Filename: "{app}\reipair-servico.exe"; Parameters: "iniciar"; Flags: runhidden waituntilterminated; Check: AcessoValido; StatusMsg: "Iniciando o servico..."

[UninstallRun]
; Desinstalar REVOGA neste computador: avisa o servidor, desregistra o servico e apaga chave e
; senha (trava 5 da 2.3.65.9; B12).
Filename: "{app}\reipair-servico.exe"; Parameters: "remover-acesso -sim"; Flags: runhidden waituntilterminated; RunOnceId: "RemoverAcesso"
Filename: "{app}\reipair-servico.exe"; Parameters: "desinstalar-servico"; Flags: runhidden waituntilterminated; RunOnceId: "DesinstalarServico"

[Code]
var
  PgAviso: TOutputMsgMemoWizardPage;
  PgOpcoes: TInputOptionWizardPage;
  AcessoJaExistia: Boolean;     { havia acesso permanente valido antes desta execucao (atualizacao) }
  ConfigurouAgora: Boolean;     { este instalador criou o acesso agora }
  ConfigFalhou: Boolean;
  ResultadoStatus: Integer;

function AcessoValido: Boolean;
begin
  Result := AcessoJaExistia or ConfigurouAgora;
end;

{ Aceita so letras, numeros e os separadores de ids e tokens; sem aspas, sem
  espaco, sem & | < > ^ %. O valor entra numa linha de comando, entao nada de
  caractere especial passa. }
function ValorSeguro(const S: String): Boolean;
var
  I: Integer;
  C: Char;
begin
  Result := True;
  for I := 1 to Length(S) do
  begin
    C := S[I];
    if not (((C >= 'a') and (C <= 'z')) or ((C >= 'A') and (C <= 'Z')) or ((C >= '0') and (C <= '9'))
            or (Pos(C, '-_.~') > 0)) then
    begin
      Result := False;
      Exit;
    end;
  end;
end;

{ B4: a pasta de instalacao tem de ficar dentro de Arquivos de Programas. Recusa
  /DIR para qualquer outro lugar (o servico roda como SYSTEM e lanca um .exe de la). }
function PastaPermitida: Boolean;
var
  Base, Dir: String;
begin
  Base := Lowercase(ExpandConstant('{autopf}')) + '\';
  Dir := Lowercase(WizardDirValue) + '\';
  Result := (Pos(Base, Dir) = 1) and (Pos('..', Dir) = 0);
end;

function InitializeSetup: Boolean;
begin
  Result := True;
  if WizardSilent then
  begin
    MsgBox('Este instalador nao tem modo silencioso: o dono do computador precisa ler o aviso, criar a senha e aprovar o vinculo.', mbError, MB_OK);
    Result := False;
    Exit;
  end;
end;

procedure InitializeWizard;
begin
  if not PastaPermitida then
  begin
    MsgBox('A pasta de instalacao precisa ficar em Arquivos de Programas. O instalador sera fechado.', mbError, MB_OK);
    Abort;
  end;

  { Atualizacao (B8): se ja ha acesso valido, NAO pede convite nem senha de novo. }
  AcessoJaExistia := False;
  if FileExists(ExpandConstant('{autopf}\ReiPair Remoto\reipair-servico.exe')) then
    AcessoJaExistia := Exec(ExpandConstant('{autopf}\ReiPair Remoto\reipair-servico.exe'), 'status -configurado', '', SW_HIDE, ewWaitUntilTerminated, ResultadoStatus) and (ResultadoStatus = 0);

  if not AcessoJaExistia then
  begin
    if (ExpandConstant('{param:dispositivo|}') = '') or (ExpandConstant('{param:token|}') = '') then
    begin
      MsgBox('Faltam os dados do convite. Abra o instalador pelo link que a loja enviou ao seu contato cadastrado.', mbError, MB_OK);
      Abort;
    end;
    if not (ValorSeguro(ExpandConstant('{param:dispositivo|}')) and ValorSeguro(ExpandConstant('{param:token|}'))) then
    begin
      MsgBox('O convite contem caracteres nao permitidos. Peca um novo link a loja.', mbError, MB_OK);
      Abort;
    end;
  end;

  PgAviso := CreateOutputMsgMemoPage(wpWelcome, 'Acesso permanente',
    'Leia com atencao antes de continuar',
    'O que este programa faz:',
    'Ao continuar, a loja que enviou o convite podera ver a tela deste computador e, se voce permitir, controlar o mouse e o teclado, mesmo quando voce nao estiver na frente dele. Isso SO acontece com a senha que voce vai criar agora.' + #13#10 + #13#10 +
    'O nome e o CNPJ da loja serao mostrados na proxima etapa, vindos do servidor da ReiPair depois de conferir o seu convite.' + #13#10 + #13#10 +
    'Voce sera avisado a cada acesso (aviso na tela e mensagem ao contato cadastrado) e uma faixa ficara visivel durante toda a sessao.' + #13#10 + #13#10 +
    'Para remover o acesso a qualquer momento: desinstale este programa em "Aplicativos instalados" ou use o comando "remover-acesso".' + #13#10 + #13#10 +
    'ATENCAO: bancos e orgaos publicos NUNCA pedem acesso remoto ao seu computador. Continue somente se foi voce quem pediu este acesso.');

  PgOpcoes := CreateInputOptionPage(PgAviso.ID, 'Opcoes do dono do computador',
    'Voce decide', 'Marque apenas o que voce aceita:', False, False);
  PgOpcoes.Add('Permitir o MODO PRIVACIDADE (a tela deste computador fica preta enquanto o tecnico trabalha; so funciona se a loja tambem permitir)');
  PgOpcoes.Add('Exigir SEGUNDO FATOR: alem da senha, um codigo do aplicativo autenticador a cada acesso (recomendado)');
  PgOpcoes.Values[0] := False;  { privacidade: desmarcada por padrao }
  PgOpcoes.Values[1] := True;   { segundo fator: marcado por padrao }
end;

{ Atualizacao: para o servico antes de trocar os arquivos (B8). }
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Codigo: Integer;
begin
  Result := '';
  if AcessoJaExistia then
    Exec(ExpandConstant('{app}\reipair-servico.exe'), 'parar', '', SW_HIDE, ewWaitUntilTerminated, Codigo);
end;

{ Roda o passo interativo "configurar" num console: o dono ve nome e CNPJ da loja
  (do servidor), cria a senha (sem eco), confirma o segundo fator e ve o codigo de
  aprovacao e a impressao digital. Numa atualizacao (B8) NAO roda. }
procedure CurStepChanged(CurStep: TSetupStep);
var
  Params: String;
  Codigo: Integer;
begin
  if CurStep <> ssPostInstall then Exit;
  if AcessoJaExistia then Exit;

  Params := 'configurar -dispositivo "' + ExpandConstant('{param:dispositivo|}') + '" -token "' + ExpandConstant('{param:token|}') + '"';
  if PgOpcoes.Values[0] then Params := Params + ' -tela-preta';
  if PgOpcoes.Values[1] then Params := Params + ' -2fa';

  { SW_SHOWNORMAL: o console precisa aparecer para o dono digitar a senha. }
  if Exec(ExpandConstant('{app}\reipair-servico.exe'), Params, ExpandConstant('{app}'), SW_SHOWNORMAL, ewWaitUntilTerminated, Codigo) and (Codigo = 0) then
    ConfigurouAgora := True
  else
  begin
    ConfigFalhou := True;
    MsgBox('A configuracao do acesso permanente nao foi concluida (codigo ' + IntToStr(Codigo) + '). Nada foi ativado e o programa sera removido.', mbError, MB_OK);
  end;
end;

{ So se ESTE instalador criou o acesso e a configuracao falhou e que ele se desfaz.
  Numa atualizacao que falhe, o acesso valido que ja existia NUNCA e apagado (B8). }
procedure DeinitializeSetup;
var
  Codigo: Integer;
begin
  if ConfigFalhou and (not AcessoJaExistia) then
    Exec(ExpandConstant('{app}\unins000.exe'), '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART', '', SW_HIDE, ewNoWait, Codigo);
end;
