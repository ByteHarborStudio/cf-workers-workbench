@echo off
cd /d "%~dp0"
where node >nul 2>nul || (echo Node.js 22 or later is required for this development build. & pause & exit /b 1)
node server.mjs
pause
