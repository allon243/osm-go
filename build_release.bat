@echo off
chcp 65001 >nul
setlocal

set "DIST=dist"

echo [1/3] Cleaning %DIST%...
if exist "%DIST%" rmdir /s /q "%DIST%"
mkdir "%DIST%"

echo [2/3] Building osm.exe (no console window)...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o "%DIST%\osm.exe" .
if %errorlevel% neq 0 (
    echo Build failed!
    pause
    exit /b %errorlevel%
)

echo [3/3] Copying bin\ (without tts_*.wav)...
robocopy "bin" "%DIST%\bin" /E /XF tts_*.wav /NFL /NDL /NJH /NJS /nc /ns /np
if %errorlevel% geq 8 (
    echo Failed to copy bin\ (robocopy code %errorlevel%)
    pause
    exit /b %errorlevel%
)

echo.
echo Done! Release folder: %DIST%\
echo Next: open installer.iss in Inno Setup and press Compile (F9).
pause
