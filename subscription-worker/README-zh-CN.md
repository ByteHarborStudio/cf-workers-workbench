# 跨设备订阅部署

同一个 HTTPS 地址可用于长期刷新。云端保存一次成功发布的版本，工作台可以在发布后关闭。撤销地址会停用订阅，重新生成地址后，同一版节点配置可以继续使用。

## 部署订阅服务

在工作台连接 Cloudflare 账户并发布本机节点后，点击 **节点订阅 → 跨设备订阅 → 开通并发布订阅**。令牌需包含所选账户的 Cloudflare Pages 编辑和 Workers Scripts 编辑权限。工作台创建 Pages 订阅入口和保存订阅的 Worker，验证公网接口后发布当前本机版本。发布完成即可复制 HTTPS 订阅地址。专用地址在 **按客户端查看地址** 中，请在 **订阅服务信息** 保存服务地址和管理密钥。

### 手动部署独立 Worker

1. 在 Cloudflare 账户启用 `workers.dev` 子域名。在此文件夹打开终端，使用 Wrangler 登录并部署独立 Worker。首次发布时，确认终端显示的是预期的 Cloudflare 账户和服务名。

   ```powershell
   npx wrangler login
   npx wrangler deploy
   ```

2. 生成管理密钥，把它保存到自己的密码管理器。运行第二行，在 Wrangler 提示时粘贴刚生成的密钥。

   ```powershell
   node -e "console.log(require('node:crypto').randomBytes(32).toString('hex'))"
   npx wrangler secret put ADMIN_SECRET
   ```

3. 在工作台打开 **节点订阅**，把节点发布到本机。展开 **跨设备订阅 → 连接已有订阅服务**，输入 Wrangler 输出的 `https://…workers.dev` 根地址和管理密钥，点 **读取云端状态** 后按页面提示发布或复制订阅地址。

4. 复制与客户端对应的 HTTPS 地址。关闭工作台，在另一台设备导入并刷新。更新时先发布新的本机版本，再发布到同一个云端服务。需要恢复旧配置时，在工作台回滚本机版本，再将回滚后的版本发布到同一个云端服务。

同一个 Worker 服务使用同一条订阅地址，直到主动撤销或更换地址。一键识别取决于客户端的 User-Agent，导入时也可以直接复制客户端专用地址。Cloudflare Worker 内保存的订阅内容包含节点凭据，持有地址的人能读取这些配置。桌面程序只在当前运行期间使用管理密钥。本机订阅数据库包含已发布的节点凭据，请随用户数据保管。

## 复测后自动更新

已有云端订阅地址后，在线路复测页面设置定时间隔，再到 **跨设备订阅** 读取云端状态并启用自动更新。每轮定时复测只将通过的线路更新到原地址。整轮无通过线路时，客户端仍可刷新上次成功发布的版本。

可在复测历史查看本轮的云端更新结果。检测到其他操作修改云端版本，或某次发布结果无法核对时，自动更新会暂停。读取并确认云端状态后可重新启用。重启工作台后也需要重新启用自动更新。

部署用法参见 [Cloudflare Wrangler](https://developers.cloudflare.com/workers/wrangler/commands/) 和 [Workers 密钥](https://developers.cloudflare.com/workers/configuration/secrets/)。
