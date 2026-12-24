# CF Workers Workbench R05 — Go + Wails isolated-publish candidate

## Scope
- Windows portable x64 desktop, embedded React UI and Go/SQLite backend. No Rust, Node runtime or extra management server required for the packaged application. Windows WebView2 required; optional workerd is not bundled.
- Retains authorization, account selection, read-only Worker/versions/KV, preflight, local JavaScript drafts, revision protection and real local workerd preview from R04.2.
- New isolated release workflow for a saved single-file JavaScript module, without additional bindings. Generates a cryptographically random `workbench-test-...` Worker name; only app-created locally recorded test Workers support update/rollback. No writes to ordinary selected Worker names. No automatic deletion.
- Explicit confirmation includes exact generated Worker name, selected account, revision, source SHA256 and compatibility date. Verify active token, recheck target and deployment baseline, persist write intent before calling API. No credential stored in publication SQLite.
- On ambiguous write, stop and perform read-only reconciliation; never automatically repeat the write. A recovered upload is not automatically activated. Observed remote active deployment/version/tag denotes control-plane verification, not public Worker endpoint health.
- The real REST adapter uses official Workers list, upload, versions and deployments API shapes. Initial creation uses the official create/update PUT endpoint, immediate name collision recheck, random 96-bit suffix and If-None-Match: *. Actual Cloudflare conditional-header enforcement has not been verified; the code does not claim atomic create-only behavior. Real account permissions, cost and live endpoint behavior are also unverified.

## Build and run
- Go, npm and WebView2 required for development; run Build-Dev.ps1. Existing dependencies: -Offline, optionally -WorkerdPath followed by absolute official workerd executable.
- Windows output: build/bin/CFWorkersWorkbench-R05-preview.exe. Start-R05-Test.cmd uses a separate portable data folder; normal launches use the R05 test per-user config directory. No previous test database is changed.
- The compiled EXE accepts --self-test <absolute workerd path> <new report file path>. This exercises the actual Go bindings without relying on desktop rendering.

## Verified 2026-12-24
- TypeScript and Vite production build passed. All 20 top-level Go tests passed, including REST transport simulations for isolated create/update/rollback, content digest, typed confirmation, account and deployment isolation, and restart/uncertain-write recovery. Includes six recovery subtests across the release and publish packages.
- Actual final compiled EXE self-test exit 0: invalid token blocked, unauthenticated read and publish blocked, SQLite draft save/load success, actual workerd HTTP 200 (145 ms) and exact marker, actual draft preview HTTP 201 with exact source body.
- Windows x64 EXE 15,162,880 bytes (14.46 MiB); SHA256 5C28A0FD09EE0169CC75614B7A4C4DC09B45272CC73F445C2D9C623F97F9B869.

## Remaining validation gates
- Managed desktop automation unavailable (managed execution requires usable CODEX_CLI_PATH). Native desktop button interactions not verified. Prior test environment WebView2 renderer errors are not considered fixed; no security settings changed.
- Direct connection to api.cloudflare.com:443 failed with curl exit 7 / HTTP 000. No actual Cloudflare resource writes performed. No live Cloudflare token supplied. Do not represent simulated control plane or local workerd tests as live deployment.
- Next: normal desktop session and functioning Cloudflare network, limited account token entered directly into app (not chat). Test live read-only APIs, then separately authorized real isolated Worker creation/update/rollback, public endpoint health where applicable, and cleanup. Existing production Worker writes remain disabled. Review all remaining limitations before general release.
