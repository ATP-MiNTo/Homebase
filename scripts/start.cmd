@echo off
rem Starts HomeBase on Windows: needs Node, then builds when the source changed and runs.
cd /d "%~dp0.."
where node >nul 2>nul
if errorlevel 1 (
  echo HomeBase: Node 22 or newer is needed. See https://nodejs.org/
  exit /b 1
)
node scripts\start.mjs %*
