# CF Workers Workbench R04.2 — Go + Wails test candidate

## Product changes
- Local Worker project workspace: create a draft, edit/import one UTF-8 JavaScript module, choose compatibility date, explicitly save to local SQLite, reopen and revise. Stale revisions cannot overwrite newer edits.
- Genuine optional workerd preview: execute the saved source on loopback, once per explicit user confirmation, show the HTTP status and bounded response. The child process receives no API credentials or proxy environment. User code can make its own network requests. Workerd is not bundled; no Cloudflare account is required.
- Cloud release plan: freezes the saved source SHA256, revision, compatibility date, target account and Worker, and reports the actual observed deployment baseline. Create/update/unknown classification and blockers are visible. No cloud mutation is enabled.
- Reconciles API list shapes against the current official cloudflare-go SDK: workers/script.go uses a single page; workers/scriptversion.go and workers/scriptdeployment.go return paginated lists. Supports both direct result arrays and earlier wrapped deployment/version responses. No repeated unsupported Worker script pagination.
- R04.1 durable isolated release controller remains in source with tests; ordinary source upload, first cloud creation, live authorization/cost/ownership verification, and enabling writes remain unfinished.

## Build and run
- Go, npm and Windows WebView2 required for development/desktop. The Wails frontend is embedded in a standard Go production EXE.
- Run Build-Dev.ps1. With already available dependencies, use -Offline and optionally -WorkerdPath <absolute official workerd executable>.
- Windows output build/bin/CFWorkersWorkbench-R04.2-preview.exe. Start-R04.2-Test.cmd selects a separate portable data directory.
- Normal launch uses the R04.2 per-user config directory; no earlier database is touched.
- EXE --self-test <absolute workerd path> <new report file path> exercises actual compiled Go authorization, local draft and runtime methods without requiring the desktop renderer.

## Verified on 2026-12-23
- TypeScript and Vite production build passed.
- 17 top-level Go tests passed, plus 3 recovery subtests. Includes persisted draft/revision handling, source hash/target checks, official single-page 60-item listing and array response shapes, write-intent recovery and actual local Worker executions. Cloud control plane responses are simulated.
- Official installed workerd returned HTTP 201 and exact source body for user-draft preview, and HTTP 200 with correct markers on local publish/update/rollback cycle.
- Final compiled Windows x64 executable 15,056,896 bytes (14.36 MiB), SHA256 0D536E5C6B6263A73C2400212D06DB4BD763BAA5C3B27489CABE02F06E5B23B8.
- Actual final EXE exited 0 in self-test: invalid token rejected, unauthenticated reads blocked, local health HTTP 200 and exact marker (141 ms), draft save/reload true, draft preview HTTP 201 and matching response.
- Managed desktop control is unavailable and R04.1 WebView2 child process reported renderer failures under that environment. Native desktop clicks remain unverified; no security settings changed to work around this.
- Direct unauthenticated connection to api.cloudflare.com:443 failed (curl exit 7 / HTTP 000). No real Cloudflare resources have been written. Do not represent simulated REST or local workerd as live Cloudflare deployment.

## Next gate
Verify the desktop in a normal user session and the actual Cloudflare API network path. Enter an authorized limited API token into the application (never paste to chat); validate live read-only listing and an isolated test resource. Only after real explicit authorization and resource/cost checks, validate creation/activation/update/rollback and enable cloud writes. User-source deployment must preserve unrelated resources and never retry uncertain writes automatically.
