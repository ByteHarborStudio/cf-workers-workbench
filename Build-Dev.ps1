param([switch]$Offline, [string]$WorkerdPath = '')
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
if (!(Get-Command go.exe -ErrorAction SilentlyContinue)) { throw 'Go toolchain not installed' }
if (!(Get-Command npm.cmd -ErrorAction SilentlyContinue)) { throw 'Node/npm not installed' }
Push-Location -LiteralPath (Join-Path $PSScriptRoot 'frontend')
try {
    if (!$Offline) {
        npm.cmd ci --ignore-scripts --no-audit --no-fund
        if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
    } elseif (!(Test-Path -LiteralPath 'node_modules')) { throw 'Offline frontend dependencies unavailable' }
    node.exe --test tests/actionGate.test.mjs
    if ($LASTEXITCODE -ne 0) { throw 'Frontend interaction tests failed' }
    npm.cmd run build
    if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
} finally { Pop-Location }
node.exe --test subscription-worker/subscription.test.mjs
if ($LASTEXITCODE -ne 0) { throw 'Cloud subscription Worker tests failed' }
if (!$Offline) {
    go.exe mod download
    if ($LASTEXITCODE -ne 0) { throw 'Go dependencies failed' }
} else { $env:GOPROXY = 'off' }
if ($WorkerdPath) { $env:WORKBENCH_TEST_WORKERD = $WorkerdPath }
$env:CGO_ENABLED='0'
go.exe test -mod=readonly -count=1 -v ./...
if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
$env:CGO_ENABLED='0'
$bin=Join-Path $PSScriptRoot 'build\bin'
New-Item -ItemType Directory -Path $bin -Force | Out-Null
$project = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'wails.json') -Raw | ConvertFrom-Json
$exe = Join-Path $bin ($project.outputfilename + '.exe')
$resource = Join-Path $PSScriptRoot 'yunxianxia-res_windows_amd64.syso'
if (Test-Path -LiteralPath $resource) { throw 'A Windows resource file is already present.' }
try {
    go.exe run -mod=readonly ./internal/tools/windowsresources $resource
    if ($LASTEXITCODE -ne 0) { throw 'Windows resource generation failed.' }
    go.exe build -mod=readonly -trimpath -tags production -ldflags '-H windowsgui -s -w' -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Windows executable build failed' }
} finally {
    if (Test-Path -LiteralPath $resource) { Remove-Item -LiteralPath $resource }
}
Get-Item -LiteralPath $exe | Select-Object FullName,Length
Get-FileHash -LiteralPath $exe -Algorithm SHA256
