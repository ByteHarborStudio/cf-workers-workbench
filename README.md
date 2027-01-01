# 云线匣

面向个人 Cloudflare 账户的桌面工作台。用可视化界面部署 Pages 或 Workers 节点，实测线路，再把通过的线路发布成可跨设备刷新的订阅。

[下载最新版](https://github.com/ByteHarborStudio/cf-workers-workbench/releases/latest) · [反馈问题](https://github.com/ByteHarborStudio/cf-workers-workbench/issues)

![云线匣的三栏节点工作区，使用演示账户和演示数据](docs/images/node-workspace-yunxianxia.png)

## 核心优势

- **部署到订阅，一条流程走完。** 界面会显示待部署的项目和进度。Pages 节点通过实测后，点「使用通过线路」就能预览订阅变更。
- **按真实连接筛选。** 工作台检查候选 IP、TLS 和 WebSocket，并使用节点发起代理请求。在线路复测页面，还能查看历史和对单条线路做持续下载测速。
- **一个 HTTPS 地址，跨设备刷新。** 可按客户端导出 v2rayN、Clash Meta / Mihomo 和 sing-box 格式。关闭工作台后，云端仍可提供已发布的版本。
- **复测后更新原订阅。** 工作台运行时可定期复测，并发布本轮通过的线路。整轮连接失败时，保留上一次成功发布的版本。
- **在自己的 Cloudflare 账户部署。** 工作台在创建或发布前显示目标，支持本机订阅预览和回退。Windows 可选「记住此账户」，使用系统凭据管理器保存 API Token，启动时重新验证。

## 快速上手

1. 从发布页下载对应系统和处理器的包。Windows x64 解压后运行 `Yunxianxia.exe`，需要 Microsoft Edge WebView2 Runtime。macOS 解压后打开 `Yunxianxia.app`。Linux 解压后运行 `Yunxianxia`，需要 GTK 3 和 WebKitGTK 4.1。
2. 打开左栏「节点」，连接 Cloudflare 账户。Pages 部署需要所选账户的 Pages 编辑权限。新建 Pages 节点，确认计划并开始部署和实测。
3. 点击「使用通过线路」，预览并发布本机订阅。只在当前电脑测试时，展开「仅本机使用」复制对应地址。
4. 想在其他设备使用时，点「开通并发布订阅」，然后把 HTTPS 地址导入客户端并刷新。开通需要 Pages 与 Workers Scripts 编辑权限。在「订阅服务信息」里保存服务地址和管理密钥。

在「节点」选择 Workers 项目，可管理自定义域名和批量导出。点左栏「复测」可立即检测线路并查看历史。账号授权、定时复测、诊断和软件更新都可以从左下角「设置」进入。

在「节点 → 项目与资源 → 清理部署」选择要删除的独立 Pages 项目。核对名称和默认域名后确认。删除会让该项目的旧线路失效，已导入的线路可在订阅编辑器中移除。

从「设置 → 软件更新」检查 GitHub 正式版。发现更新后可下载对应系统和处理器的包，应用会校验下载结果。退出当前程序后，解压并打开新版。便携模式使用程序旁边的数据文件夹，请在替换程序时一并保留该文件夹。

## 支持范围

| 项目 | 支持范围 |
| --- | --- |
| Windows x64 | 提供便携 ZIP，需要 WebView2，程序尚未代码签名 |
| macOS | Apple 芯片与 Intel 为独立构建目标，下载以发布页附件为准 |
| Linux | Ubuntu 24.04 x64 与 ARM64 为独立构建目标，下载以发布页附件为准 |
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
