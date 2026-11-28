@echo off
rem ReiPair Remoto (teste E1): pergunta o endereco da sinalizacao. O codigo da sala
rem e gerado pelo agente e aparece nesta janela: leia-o e digite na pagina do tecnico.
setlocal
echo.
echo ReiPair Remoto - agente de teste
echo Exemplos de endereco:
echo   rede local:  ws://192.168.0.20:8787/ws
echo   internet:    wss://algo.trycloudflare.com/ws   (fora da rede local so wss://)
set /p SINAL=Endereco da sinalizacao:
set /p ENTRADA=Permitir que o tecnico controle mouse e teclado (voce sera perguntado a cada sessao)? (s/n):
set OPCOES=
if /i "%ENTRADA%"=="s" set OPCOES=-entrada
echo.
echo Iniciando. O CODIGO DA SALA vai aparecer abaixo. Feche esta janela para encerrar o acesso.
"%~dp0..bin-testegente-teste.exe" -parear=false -sinal %SINAL% %OPCOES%
pause
