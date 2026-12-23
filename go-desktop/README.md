# CF Workers Workbench R04 - Go + Wails candidate (Windows)

## Scope
This isolated migration preserves the R03.4 native read-only account, Worker, version, KV, preflight, and account-local journal features. No cloud writes are enabled. R03.4 Node release coordinator, write guards and local workerd lab remain in the original source; their port is a separate next milestone.

## Build
Run Build-Dev.ps1 in this directory in PowerShell with Go, Node/npm and WebView2 installed. It uses locked dependencies, full frontend build, Go tests and compiles a portable executable under build/bin. A local proxy may be needed in China; for this test an ephemeral process GOPROXY=https://goproxy.cn plus GOSUMDB=sum.golang.org worked. No GOSUMDB disable and no persistent proxy changes. Do not use production credentials in tests.

The Go 1.27.5 + Wails 2.10.2 CLI failed its Go type/binding generator even with -skipbindings. The direct standard Go production build, using Wails runtime bindings and the typed frontend bridge, succeeded. This is a portable test only, not an NSIS installer nor official release.

## 2026-12-23 Windows evidence
- Go 1.27.5 / Wails 2.10.2 / full TypeScript + Vite build passed.
- Go tests: three passed (read-only API contract and account scope, unsafe resource name/redirect rejection, SQLite persistence and isolation). HTTP test uses mocked transport, not actual account credentials.
- Actual portable EXE length 14921728 bytes, SHA256 6B94D9F5943B5DE8F1BCC324D1210095A1B7201D2180FCB23037E598D4AF8890.
- Actual Windows process launched and main window reported responding. UI control could not interact with the window; real UI actions and live Cloudflare account access are unverified.
- Uses separate local configuration directory CFWorkersWorkbench-R04-Test; no modifications to earlier projects, main branch or production cloud resources.

## Next acceptance gate
First confirm the actual UI rejects an intentionally invalid API token without external requests, then verify account auth and read-only resources with an authorized user token securely entered directly in the app. Do not paste credentials to chat. After that, migrate the original deployment coordination and write preflight safeguards to Go and validate isolated real deployments only with explicit permission. Keep the UI clear and lightweight; no test-only success data in the product.