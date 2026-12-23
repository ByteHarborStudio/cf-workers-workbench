$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
if (!(Get-Command go.exe -ErrorAction SilentlyContinue)) { throw 'Go toolchain not installed' }
if (!(Get-Command npm.cmd -ErrorAction SilentlyContinue)) { throw 'Node/npm not installed' }
Push-Location -LiteralPath (Join-Path $PSScriptRoot 'frontend')
try {
    npm.cmd ci --ignore-scripts --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
    npm.cmd run build
    if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
} finally { Pop-Location }
go.exe mod download
if ($LASTEXITCODE -ne 0) { throw 'Go dependencies failed' }
go.exe test -mod=readonly ./...
if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
$env:CGO_ENABLED='0'
$bin=Join-Path $PSScriptRoot 'build\bin'
New-Item -ItemType Directory -Path $bin -Force | Out-Null
$exe=Join-Path $bin 'CFWorkersWorkbench-R04-test.exe'
go.exe build -mod=readonly -trimpath -tags production -ldflags '-H windowsgui -s -w' -o $exe .
if ($LASTEXITCODE -ne 0) { throw 'Windows executable build failed' }
Get-Item -LiteralPath $exe | Select-Object FullName,Length
Get-FileHash -LiteralPath $exe -Algorithm SHA256