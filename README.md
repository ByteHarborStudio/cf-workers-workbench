# CF Workers Workbench R05.2 — Windows packaging preview

## Workers node and desktop targets

- In Local Projects, create a Workers node draft, keep its generated UUID private, and publish it using the isolated release workflow. The node workspace shows deployment status, public address checks, and client configuration. Once the verified Worker has an enabled `workers.dev` address, export VLESS or Trojan links for v2rayN, a Clash Meta / Mihomo YAML profile, or a per-protocol sing-box JSON configuration. The sing-box profile uses a loopback mixed proxy without setting the system proxy. Both protocols carry TCP over WebSocket with TLS. Verifying the ordinary HTTPS URL is a separate check from carrying client traffic.
- The manually dispatched desktop workflow packages Windows x64, macOS Intel and Apple Silicon, and Linux x64 and ARM64 on native runners. Use the corresponding workflow artifact. Linux previews depend on GTK 3 and WebKitGTK 4.1. macOS and Windows previews require platform signing before standard signed distribution.
- Locally, use `npm ci` and `npm run build` in `frontend`, then run `wails build -s -skipbindings` on the target machine with Wails v2.10.2. Add `-tags webkit2_41` to the Linux build when using WebKitGTK 4.1. Windows packaging also has the script below.

## R05.2 packaging

- Run `Package-Preview.ps1 -OutputDirectory <directory>` on Windows x64 to build, test and create the portable release ZIP. `-Offline` uses existing dependencies, and `-WorkerdPath <absolute path>` enables real local runtime tests.
- Launch `CFWorkersWorkbench-R05.2-preview.exe` from the extracted ZIP. Normal launches preserve the R05.1 per-user data directory. `Start-Portable.cmd` instead stores data under `data` beside the executable.
- `Check-Cloudflare-Network.cmd` runs the compiled application's token-free HTTPS diagnostic even if WebView2 cannot render. The equivalent CLI is `--check-cloud <new absolute report path>`. Exit codes are 0 for an HTTP response, 1 for a connection failure, and 2 for an argument or report error. An HTTP response only establishes reachability.
- Local preview generates the native Cap'n Proto configuration required by `workerd serve`. A draft keeps its saved compatibility date. If the installed runtime is too old for that date, preview reports the newest date it supports.
- The preview ZIP contains the executable, launch and diagnostic scripts, a Chinese quick-start guide and the EXE SHA-256. It requires WebView2. Optional workerd is installed separately.

## R05.1 baseline scope and changes
- Retains the R05 lightweight Windows desktop: embedded React frontend, Go + pure-Go SQLite, optional official workerd, no Rust/Node runtime or extra management server. Windows WebView2 remains required.
- Single shared frontend operation gate across account, drafts, release and diagnostics; synchronous exclusion closes the double-click/rerender gap. Disable navigation, source edits, account and publication controls during active operations. Backend binding independently rejects concurrent account switch/disconnect, draft save, prepare/execute/reconcile and local check. The existing release SQLite interprocess guard still applies. An external application instance may edit a draft independently; publication uses the exact explicitly confirmed saved revision/hash snapshot, not live editor content.
- Account-scoped persistent release state transitions now appear automatically in the task log; no tokens or source are exposed. KV also auto-loads on navigation. Superseded async publish-state reads do not overwrite newer action results; changing the draft's saved state clears typed confirmation and consent.
- New token-free read-only Cloudflare network diagnostic. Reports a bounded DNS/TLS/connection/timeout/HTTPS-response classification; HTTP response (including 401) is network-only and not proof of authorization. Sends no Authorization header and does not follow redirects. No resource writes.
- R05 isolated release implementation remains experimental: only a generated `workbench-test-<random>` resource can be created, and only locally tracked isolated Workers can be updated/rolled back. Initial creation rechecks collision and sends If-None-Match: * to official create/update endpoint; Cloudflare conditional-header enforcement is unverified. Never assume atomic create-only. No production Worker writes, automatic deletion, additional bindings, public HTTP health verification, or automatic retries for uncertain writes. Explicit typed confirmation and separate cost/permission acknowledgment required.

## Build and run
- Run Build-Dev.ps1 with Go/npm; existing dependencies support -Offline and optional -WorkerdPath with official workerd absolute path. Build script includes frontend interaction unit tests, TypeScript/Vite and Go test suite.
- `Build-Dev.ps1` writes `build/bin/CFWorkersWorkbench-R05.2-preview.exe`. The legacy `Start-R05.1-Test.cmd` targets the previously built R05.1 binary. Use `Start-Portable.cmd` from the new ZIP to launch R05.2 in portable mode.
- `--self-test <absolute workerd path> <new report file path>` invokes the actual compiled Go methods without requiring native desktop rendering. Network reachability is reported separately from local self-test success.

## R05.1 baseline verified 2026-12-24
- TypeScript/Vite build passed. 24 top-level Go tests (6 existing recovery subtests) and 2 frontend ActionGate unit tests passed. New cases cover binding-level concurrency exclusion, persistent account-scoped release events, token-free connection check and sanitized error categorization. REST control-plane tests remain simulated.
- Actual final Windows EXE self-test: exit 0, invalid token/read/publish/log requests blocked, concurrent binding operations blocked, draft save/load passed, real workerd HTTP 200 exact marker (144 ms), draft preview HTTP 201 exact body. Actual diagnostic: no HTTP response, connection failure after 15 ms. Direct curl also failed (exit 7 / HTTP 000).
- Final executable Windows x64, 15,186,944 bytes (14.48 MiB), SHA256 CC36B73C94599F5482FB3EA5E4105BA4ECF5559F5A9855F5FBCB47783932C9E7.
- Actual normal native EXE startup in a fresh isolated data directory created SQLite databases and WebView2 environment, then WebView2 process-failure kinds 6/1/0 were recorded. Managed desktop automation reports unusable CODEX_CLI_PATH; an isolated Chromium headless probe also failed at GPU process startup. Do not claim native UI click/renderer validation. No security settings weakened and only the test-owned native smoke process was stopped afterward.

## Remaining live validation
Use normal Windows desktop/network environment to validate startup and token-free network diagnostic, then a limited API Token entered directly into the app (never chat). Live read-only listing and real isolated create/update/rollback, public endpoint health and cleanup need separate scoped authorization. No real Cloudflare resources have been written by these tests. Do not confuse local workerd and simulated REST tests with live cloud acceptance.
