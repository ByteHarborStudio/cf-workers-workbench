@echo off
setlocal
set "EXE=%~dp0CFWorkersWorkbench-R05.2-preview.exe"
if not exist "%EXE%" (
    echo Extract the complete ZIP before launching the workbench.
    pause
    exit /b 2
)
set "CFWORKBENCH_DATA_DIR=%~dp0data"
start "" "%EXE%"
