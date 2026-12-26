@echo off
setlocal
set "EXE=%~dp0CFWorkersWorkbench-R05.2-preview.exe"
if not exist "%EXE%" (
    echo Extract the complete ZIP before running the network check.
    if /i not "%~1"=="--no-pause" pause
    exit /b 2
)
set "REPORT=%TEMP%\CFWorkersWorkbench-Network-%RANDOM%-%RANDOM%.json"
start "" /wait "%EXE%" --check-cloud "%REPORT%"
set "RESULT=%ERRORLEVEL%"
if "%RESULT%"=="0" echo Cloudflare returned an HTTP response. Token status was not checked.
if "%RESULT%"=="1" echo No HTTP response. See the diagnostic stage in the report.
if "%RESULT%"=="2" echo The diagnostic report could not be written.
if exist "%REPORT%" (
    type "%REPORT%"
    echo Report file: "%REPORT%"
)
if /i not "%~1"=="--no-pause" pause
exit /b %RESULT%
