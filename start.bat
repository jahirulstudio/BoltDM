@echo off
cd /d "%~dp0"
set JDM_OPEN=1
start "Jahirul Download Manager" /min node.exe server.js
timeout /t 2 /nobreak >nul
start "" http://127.0.0.1:16800/
exit
