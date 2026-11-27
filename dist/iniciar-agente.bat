@echo off
rem ReiPair Remoto (teste E1): pergunta o endereco da sinalizacao e o codigo da sala.
setlocal
echo.
echo ReiPair Remoto - agente de teste
echo Exemplo de endereco: ws://192.168.0.20:8787/ws   ou   wss://algo.trycloudflare.com/ws
set /p SINAL=Endereco da sinalizacao:
set /p SALA=Codigo da sala:
set /p ENTRADA=Permitir controlar mouse e teclado deste computador? (s/n):
set OPCOES=
if /i "%ENTRADA%"=="s" set OPCOES=-entrada
echo.
echo Iniciando. Feche esta janela para encerrar o acesso.
"%~dp0agente.exe" -sinal %SINAL% -sala %SALA% %OPCOES%
pause
