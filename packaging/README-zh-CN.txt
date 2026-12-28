CF Workers Workbench R05.2 · Windows x64 预览版

1. 将完整 ZIP 解压到可写目录。系统需要 Microsoft Edge WebView2 Runtime。
2. 双击 CFWorkersWorkbench-R05.2-preview.exe。普通启动沿用 R05.1 的用户数据目录
   %APPDATA%\CFWorkersWorkbench-R05.1-Test，可以继续使用已有普通模式草稿。
3. 如需随解压目录保存数据，双击 Start-Portable.cmd。它使用本目录下的 data 文件夹。
   R05.1 便携模式创建的数据仍在旧目录中。需要继承时先退出两版，再将旧 build\portable-data
   文件夹复制到新解压目录并命名为 data。已有 data 时请先备份，避免覆盖另一套草稿。
4. 账号授权页可以点“检查 Cloudflare 网络”。遇到窗口白屏时，双击
   Check-Cloudflare-Network.cmd，查看 HTTP 状态或 DNS、TLS、连接、超时等诊断阶段。
   脚本无需 Token，报告保存在系统临时目录。收到任意 HTTP 响应表示请求已到达 HTTPS 对端，
   Token 有效性需要另外验证。“账号授权”页的 Token 只用于当前会话。

云端项目页支持只读的 Worker 列表、版本、KV 和部署预检。本地项目页支持保存草稿、生成计划，
安装并指定官方 workerd 后可运行草稿预览。若草稿日期超出该运行器支持的范围，应用会显示
当前运行器支持的最新日期。软件运行无需 Go 或 Node，包内未捆绑 workerd。

在左侧打开“节点工作区”。点“新建 Workers 节点”后，按顶部模块顺序操作。
下拉框会显示当前账户中与草稿关联的 Worker 名称。选中条目后可点“删除本地节点”。
确认后草稿移到“已删除节点”，可以恢复。此操作仅整理本地草稿列表。
1. 节点部署。验证 API Token 并选择 Cloudflare 账户。生成创建或更新计划，核对目标后确认。
2. 域名接入。启用该 Worker 的 workers.dev 地址或绑定自定义测试子域名，然后验证 HTTPS。
3. IP 优选。查看 DNS 返回的各个 IP 和握手结果，筛选后再用客户端发起真实流量。
4. 批量节点。填入 UUID，点“批量加入 VLESS 和 Trojan”会把当前入口的两种协议一起加入草稿。
   也可分别导出 v2rayN 链接、Clash Meta / Mihomo 配置和 sing-box 配置。
5. 节点订阅。预览、发布或回退本机订阅。
v2rayN 可复制 VLESS 或 Trojan 链接。Clash 可保存 YAML，sing-box 可保存所选协议的 JSON。
sing-box 配置默认在 127.0.0.1:2080 提供 HTTP/SOCKS 入口，不改动系统代理。
两种协议通过 WebSocket/TLS 承载 TCP。配置中含有可连接节点的凭据，请勿公开。
客户端实际传输成功才证明节点连通。普通 HTTPS 检查用于排查接入问题。
启用地址后可点“检测节点线路”，查看域名解析到的公网 IP，以及 VLESS 和 Trojan 的
TCP、TLS 证书验证和 WebSocket 握手结果。双协议握手成功的地址按本次耗时排列。
线路检测通过本机直连执行，握手阶段不发送节点凭据。实际流量仍需用客户端验证。
如果用自有域名测试，在“域名接入”展开“使用自定义测试域名”。填写当前账户内的
Cloudflare 区域域名以及一个尚未占用的完整测试子域名，先点“预检自定义域名”。
确认目标 Worker 然后勾选绑定。Cloudflare 创建所需的 DNS 记录。绑定后可验证 HTTPS，
也可选择“用此域名导出节点”。该操作需要 Workers Scripts 编辑、区域读取和 DNS 读取权限。

“节点订阅”可将多条 VLESS 或 Trojan 链接合并成一份本机订阅。
可在节点工作区点击“加入订阅草稿”，也可将链接逐行粘贴到草稿。预览新增和移除的
节点后点击“发布到本机”，再把地址加到 v2rayN 的订阅分组，通过直连方式更新分组。
若所有链接都可转换成 VLESS 或 Trojan 的 WebSocket/TLS 配置，同次发布还会生成
Clash Meta / Mihomo 的 YAML 地址和 sing-box 的 JSON 地址。支持远程配置的客户端可
直接填写对应地址，命令行内核可读取下载后的文件。存在无法转换的参数时，预览会标
出对应行，其中的链接仍可发布给 v2rayN。
下次发布或恢复上一版后，用原有地址刷新。刷新时请保持工作台打开。
地址和订阅版本仅在本次运行期间有效，订阅服务只监听本机。
SHA256SUMS.txt 内有本包 EXE 的 SHA-256。当前 EXE 为未签名预览版。
