$ErrorActionPreference='Stop'
Set-Location -LiteralPath $PSScriptRoot
foreach($cmd in @('node','npm','cargo','rustc')){if(!(Get-Command $cmd -ErrorAction SilentlyContinue)){throw "Missing build tool: $cmd"}}
node --version; rustc --version; cargo --version
npm install --no-audit --no-fund
if($LASTEXITCODE -ne 0){exit $LASTEXITCODE}
npm run build
if($LASTEXITCODE -ne 0){exit $LASTEXITCODE}
cargo test --manifest-path src-tauri/Cargo.toml
if($LASTEXITCODE -ne 0){exit $LASTEXITCODE}
npm run tauri -- build --debug --bundles nsis
exit $LASTEXITCODE
