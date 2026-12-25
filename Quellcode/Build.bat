@echo off
cd /d "%~dp0"
go build -trimpath -ldflags="-H=windowsgui -s -w" -o FluxGPT.exe .
pause
