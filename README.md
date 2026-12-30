# CF Workers Workbench

面向个人 Cloudflare 账户的桌面工作台。用可视化界面部署 Pages 或 Workers 节点，实测线路，再把通过的线路发布成可跨设备刷新的订阅。

[下载 Windows x64](https://github.com/webhuage-debug/cf-workers-workbench/releases/download/v1.0.0/CFWorkersWorkbench-1.0.0-win-x64.zip) · [查看 v1.0.0 发布说明](https://github.com/webhuage-debug/cf-workers-workbench/releases/tag/v1.0.0) · [反馈问题](https://github.com/webhuage-debug/cf-workers-workbench/issues)

![CF Workers Workbench v1.0.0 的节点订阅页面，使用演示账户和演示数据](docs/images/subscriptions-v1.0.0.png)

## 核心优势

- **部署到订阅，一条流程走完。** 界面会显示待部署的项目和进度。Pages 节点通过实测后，点「使用通过线路」就能预览订阅变更。
- **按真实连接筛选。** 工作台检查候选 IP、TLS 和 WebSocket，并使用节点发起代理请求。在线路复测页面，还能查看历史和对单条线路做持续下载测速。
- **一个 HTTPS 地址，跨设备刷新。** 可按客户端导出 v2rayN、Clash Meta / Mihomo 和 sing-box 格式。关闭工作台后，云端仍可提供已发布的版本。
- **复测后更新原订阅。** 工作台运行时可定期复测，并发布本轮通过的线路。整轮连接失败时，保留上一次成功发布的版本。
- **在自己的 Cloudflare 账户部署。** 工作台在创建或发布前显示目标，支持本机订阅预览和回退。账号 API Token 仅用于当前会话。

## 快速上手

1. [下载 Windows x64 ZIP](https://github.com/webhuage-debug/cf-workers-workbench/releases/download/v1.0.0/CFWorkersWorkbench-1.0.0-win-x64.zip)，完整解压后运行 `CFWorkersWorkbench.exe`。系统需要 Microsoft Edge WebView2 Runtime。
2. 打开「部署节点」，连接 Cloudflare 账户。Pages 部署需要所选账户的 Pages 编辑权限。新建 Pages 节点，确认计划并开始部署和实测。
3. 点击「使用通过线路」，预览并发布本机订阅。只在当前电脑测试时，展开「仅本机使用」复制对应地址。
4. 想在其他设备使用时，点「开通并发布订阅」，然后把 HTTPS 地址导入客户端并刷新。开通需要 Pages 与 Workers Scripts 编辑权限。在「订阅服务信息」里保存服务地址和管理密钥。

独立 Workers、自定义域名和批量导出位于「工具 → Workers 节点管理」。线路复测位于顶部导航。

## 支持范围

| 项目 | v1.0.0 |
| --- | --- |
| Windows x64 | 提供便携 ZIP，需要 WebView2，程序尚未代码签名 |
| macOS、Linux | 提供源码和构建流程，原生桌面验收待完成 |
| 节点协议 | 支持经 WebSocket 和 TLS 承载 TCP 的 VLESS 与 Trojan |
| 订阅格式 | v2rayN、Mihomo YAML、sing-box JSON。手动导入的链接需匹配支持的转换参数 |

本机订阅依赖工作台运行。跨设备订阅由 Cloudflare Pages 提供入口、Worker 保存已发布版本。订阅地址包含访问凭据，请仅提供给需要使用的设备。

## 从源码构建

项目使用 Go、Wails、React 和 SQLite。Windows 构建需要 Go 1.23+、Node.js 和 PowerShell。

```powershell
.\Package-Preview.ps1 -OutputDirectory .\artifacts
```

构建脚本会运行前端、Go 和订阅服务测试，再生成 Windows 便携包。可用 `-WorkerdPath` 指定本机的官方 workerd 运行器，增加 Worker 实机测试。正常启动可读取旧版工作台数据。需要便携模式时使用压缩包中的 `Start-Portable.cmd`。

更多操作见[中文快速指南](packaging/README-zh-CN.txt)和[跨设备订阅部署指南](subscription-worker/README-zh-CN.md)。
