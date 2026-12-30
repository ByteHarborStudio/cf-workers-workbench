param(
    [Parameter(Mandatory)][string]$OutputDirectory,
    [switch]$Offline,
    [string]$WorkerdPath = ''
)

$ErrorActionPreference = 'Stop'
$output = (New-Item -ItemType Directory -Path $OutputDirectory -Force).FullName
$project = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'wails.json') -Raw | ConvertFrom-Json
$version = $project.info.productVersion
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'Invalid release version in wails.json.' }
$appName = $project.outputfilename
$archive = Join-Path $output "$appName-$version-win-x64.zip"
if (Test-Path -LiteralPath $archive) { throw "Package already exists: $archive" }

$target = go.exe env GOOS GOARCH
if ($LASTEXITCODE -ne 0 -or ($target -join '/') -ne 'windows/amd64') {
    throw 'The release package requires a Windows x64 Go target.'
}
& (Join-Path $PSScriptRoot 'Build-Dev.ps1') -Offline:$Offline -WorkerdPath $WorkerdPath

$stage = Join-Path $PSScriptRoot ('build\package\' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage -Force | Out-Null
$exeName = $appName + '.exe'
Copy-Item -LiteralPath (Join-Path $PSScriptRoot "build\bin\$exeName") -Destination $stage
$files = 'Start-Portable.cmd', 'Check-Cloudflare-Network.cmd', 'README-zh-CN.txt'
foreach ($file in $files) {
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot "packaging\$file") -Destination $stage
}
$subscriptionStage = (New-Item -ItemType Directory -Path (Join-Path $stage 'subscription-worker')).FullName
foreach ($file in @('wrangler.toml', 'index.mjs', 'subscription.mjs', 'README-zh-CN.md')) {
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot "subscription-worker\$file") -Destination $subscriptionStage
}

$hash = (Get-FileHash -LiteralPath (Join-Path $stage $exeName) -Algorithm SHA256).Hash
$checksums = Join-Path $stage 'SHA256SUMS.txt'
Set-Content -LiteralPath $checksums -Encoding ascii -Value "$hash  $exeName"
$entries = @($exeName) + $files + 'SHA256SUMS.txt' + 'subscription-worker'
Compress-Archive -LiteralPath @($entries | ForEach-Object { Join-Path $stage $_ }) -DestinationPath $archive -CompressionLevel Optimal
Get-FileHash -LiteralPath $archive -Algorithm SHA256
