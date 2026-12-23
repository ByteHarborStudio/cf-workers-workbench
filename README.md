# CF Workers Workbench - R04.1 isolated Go + Wails candidate

## Current scope
- Reuses R04 desktop read-only account/Worker/version/KV management, preflight and account-scoped journal.
- Adds optional local runtime check, available before account connection. Runs generated JS in a separately installed official workerd executable on loopback, verifies HTTP 200 and a unique response marker, and cleans up its subprocess and temporary files. It does not access Cloudflare, and workerd is not bundled.
- Migrates the release controller and existing isolated Worker versions/deployments contract to Go. Durable SQLite write intent, plan digest and expiry, separate cross-process lock, baseline checks, strict binding inheritance, exact marker recovery, rollback to previously verified versions, and no automatic replay of uncertain writes.
- Cloud writes are NOT bound to the desktop UI. Real permission/cost/isolation evidence, first creation, actual API integration, and genuine Cloudflare account acceptance remain unfinished. The candidate adapter generates an isolated health Worker only, not arbitrary customer projects.

## Build locally
Requires Go, Node/npm for building and Windows WebView2 for desktop runtime. An optional installed workerd is only needed for real local runtime tests.
- Use Build-Dev.ps1 in PowerShell.
- With cached dependencies, use Build-Dev.ps1 -Offline -WorkerdPath <absolute path to official workerd.exe>.
- Standard Go production build embeds frontend/dist, avoiding the previous Wails CLI type generator compatibility problem.
- Output: build/bin/CFWorkersWorkbench-R04.1-preview.exe.
- Start-R04.1-Test.cmd explicitly uses build/portable-data for isolation. Normal EXE launch uses a separate R04.1 directory in the user's application configuration directory.
- To exercise the actual EXE backend without using the UI, run the executable with --self-test <absolute workerd path> <new absolute report path>. The report path must not exist.

## 2026-12-23 verified results
- TypeScript type checking and Vite build passed.
- Eleven top-level Go tests passed (plus three recovery subtests). The API control plane transport is simulated.
- Real workerd ran each generated multipart script in a local v1 -> v2 -> v1 cycle; all health requests returned HTTP 200 and matched their expected markers.
- Compiled actual Windows x64 portable executable: 15,009,280 bytes (about 14.31 MiB), SHA256 EA3AF3177738432A3DA9ED5431ECA29510C02799698797C880B2AE2D0C0E090C.
- Final compiled EXE self-test exit 0: HTTP 200, unique marker matched, 138 ms; invalid token and unauthenticated reads rejected.
- During desktop startup under the managed test environment, the default AppData write was denied. Explicit portable data path resolved that write error and WebView2 reported environment creation, but WebView2 subprocesses still reported failures. This is an unresolved UI runtime validation, not a verified desktop interaction. No WebView2 security settings were disabled.
- Original R04 and main branches remain unchanged. No real Cloudflare resource was written.

## Next gate
Verify the actual desktop UI under the normal user session; use a limited API token entered directly into the application for authorized read-only checks. Then validate the release API contract using only explicitly authorized, isolated test resources and confirmed limits before enabling writes. No production tokens or test-only success data in UI, Git or logs.
