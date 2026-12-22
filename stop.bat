@echo off
curl -s -X POST http://127.0.0.1:16800/api/shutdown >nul 2>&1
echo Jahirul Download Manager stopped.
timeout /t 2 /nobreak >nul
exit
