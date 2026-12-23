# CF Workers 工作台 R03.4 — 原生只读工作台与 Windows 构建

2026-12-23。保留 R03.1–R03.3，独立工作目录。原生 Tauri 2 / React / Rust 桌面候选源码。

## 本轮进展
- 原生账号授权、账户切换、Worker 列表、版本查询、KV 只读查询、部署预检和按账户隔离的 SQLite 本地日志。
- 预检获取真实读取接口候选数据，写权限、费用与资源归属未确认时始终禁止云端写入。现有 Node 部署协调器和本地 workerd 验证保留，尚未迁入原生写入引擎。
- 增加手动 Windows CI 工作流。仅特定开发分支 push 或手动触发，安装依赖、TypeScript 构建、Rust tests、NSIS debug 安装包构建、上传私有 Actions artifacts 及锁文件；无 Release 发布、无 Cloudflare Token、无云端部署。初次 CI 尚未实际运行，生成锁文件后须审核固定依赖。
- 现有 30 项 Node 回归通过；TSX 经本地 esbuild 语法转换通过，但不等同于完整 TypeScript 类型检查与 React 构建。2 项 Rust 单测已经编写，未运行。原生安装包尚未生成，GUI 未实测。

## 构建阻塞
本机存在 WebView2；Rust/Cargo/MSVC 缺失，npm 全局缓存访问受限，无法从执行环境联网安装依赖。GitHub 已连接，但可访问列表尚未出现 CF 专用仓库；用户同意创建与授权独立私有仓库。不得把 CF 代码放入其他项目仓库。
准备好私有仓库后，将无凭据源码上传至 codex/r03.4-build 分支，依 GitHub Actions 结果修复并测试安装包。私有仓库 Actions 使用量受账户套餐限制，不启用计费或公开发布。

## 本地
- 现有 Node 调试工作台：node server.mjs；/lab 是隔离本地 workerd 验证，不是远程服务。依赖相邻固定 Miniflare。
- 原生候选：desktop/Build-Dev.ps1，必须先安装 Rust/Cargo、MSVC、Node 和 WebView2。脚本不会自动安装系统工具。
- 真实 API 网络、真实写权限/费用预检、创建独立 Worker、版本激活回滚、真实 HTTPS、凭据系统安全存储、原生写入协调器仍待实测与完成；禁止未经确认执行任何真实写入。未达到完整软件交付/统一验收条件。
