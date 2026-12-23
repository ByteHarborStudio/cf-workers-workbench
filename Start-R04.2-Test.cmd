@echo off
setlocal
set "CFWORKBENCH_DATA_DIR=%~dp0build\portable-data"
set "EXE=%~dp0build\bin\CFWorkersWorkbench-R04.2-preview.exe"
if not exist "%EXE%" (
  echo Test executable has not been built.
  pause
  exit /b 1
)
start "" "%EXE%"
endlocal
