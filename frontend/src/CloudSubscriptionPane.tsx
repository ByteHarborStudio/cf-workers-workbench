import {useCallback, useEffect, useRef, useState} from 'react';
import SubscriptionAddresses, {type AddressSet} from './SubscriptionAddresses';
import {desktopRuntime} from './desktopRuntime';

type Operation = 'publish' | 'revoke' | 'rotate';
type CloudState = AddressSet & {revision: number; count: number; published_at: string};
type AutoState = {enabled: boolean; running: boolean; origin: string; notice: string; cloud?: CloudState};
type Provision = {origin: string; secret: string; worker: string; pages: string; stage: string; message?: string; cloud?: CloudState};
type API = {
  ProvisionCloudSubscription(confirmed: boolean): Promise<Provision>;
  CloudSubscriptionStatus(origin: string, secret: string): Promise<CloudState>;
  UpdateCloudSubscription(origin: string, secret: string, operation: Operation, revision: number, localVersion: number): Promise<CloudState>;
  CloudAutoUpdateStatus(): Promise<AutoState>;
  EnableCloudAutoUpdate(origin: string, secret: string, revision: number): Promise<void>;
  DisableCloudAutoUpdate(): Promise<void>;
};

function backend(): API {
  const api = (window as Window & {go?: {main?: {App?: API}}}).go?.main?.App;
  if (!api) throw new Error('桌面后端尚未就绪');
  return api;
}

type Props = {
  active: boolean;
  busy: boolean;
  localVersion: number;
  accountName: string;
  openAccount: () => void;
  run: (action: () => Promise<void>) => Promise<void>;
  tell: (message: string) => void;
  onCopy: (url: string, client: string) => void;
};

export default function CloudSubscriptionPane({active, busy, localVersion, accountName, openAccount, run, tell, onCopy}: Props) {
  const [origin, setOrigin] = useState('');
  const [secret, setSecret] = useState('');
  const [state, setState] = useState<CloudState | null>(null);
  const [needsRefresh, setNeedsRefresh] = useState(false);
  const [auto, setAuto] = useState<AutoState>();
  const [autoError, setAutoError] = useState('');
  const autoSequence = useRef(0);
  const [confirmed, setConfirmed] = useState(false);
  const [provision, setProvision] = useState<Provision>();

  let targetOrigin = '';
  try {targetOrigin = new URL(origin.trim()).origin;} catch { /* The user may still be editing the address. */ }
  const autoCloud = auto?.enabled && auto.origin === targetOrigin ? auto.cloud : undefined;
  const displayed = state && autoCloud && autoCloud.revision > state.revision ? autoCloud : state;

  useEffect(() => {
    if (!autoCloud || needsRefresh) return;
    setState(current => current && autoCloud.revision > current.revision ? autoCloud : current);
  }, [autoCloud, needsRefresh]);

  const readAuto = useCallback(async () => {
    const sequence = ++autoSequence.current;
    try {
      const current = await backend().CloudAutoUpdateStatus();
      if (sequence !== autoSequence.current) return;
      setAuto(current);
      setAutoError('');
    } catch {
      if (sequence === autoSequence.current) setAutoError('无法读取自动更新状态。');
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      await readAuto();
      if (!closed) timer = setTimeout(poll, 2500);
    }
    void poll();
    return () => {
      closed = true;
      autoSequence.current++;
      clearTimeout(timer);
    };
  }, [active, readAuto]);

  function update(operation: Operation) {
    if (!displayed || needsRefresh) return;
    void run(async () => {
      try {
        const next = await backend().UpdateCloudSubscription(origin, secret, operation, displayed.revision, localVersion);
        setState(next);
        if (operation === 'publish') tell('云端已更新为当前本机版本。');
        else if (operation === 'revoke') tell('已撤销旧订阅地址。');
        else tell('已生成新的订阅地址。');
      } catch (error) {
        setNeedsRefresh(true);
        throw error;
      } finally {
        await readAuto();
      }
    });
  }

  function provisionService() {
    void run(async () => {
      const next = await backend().ProvisionCloudSubscription(confirmed);
      setProvision(next);
      if (!next.cloud) return;
      setOrigin(next.origin);
      setSecret(next.secret);
      setState(next.cloud);
      setNeedsRefresh(false);
      tell('订阅服务已通过公网验证，可以发布当前本机版本。');
    });
  }

  return <section>
    <h2>跨设备订阅</h2>
    <p>发布后，其他设备可通过同一个 HTTPS 地址刷新。关闭工作台后，地址仍可使用。</p>
    <details>
      <summary>开通订阅服务</summary>
      {accountName ? <>
        <p>在 {accountName} 中创建一个隔离 Pages 项目和一个订阅 Worker。API Token 需要 Pages 与 Workers Scripts 编辑权限。</p>
        {provision?.stage !== 'ready' && <label className="inline-check">
          <input type="checkbox" checked={confirmed} disabled={busy} onChange={event => setConfirmed(event.target.checked)}/>
          确认在此账户创建订阅服务
        </label>}
        <div className="actions">
          {provision?.stage !== 'ready' && <button disabled={busy || auto?.running || !confirmed} onClick={provisionService}>
            {provision ? '继续核对开通结果' : '创建并验证订阅服务'}
          </button>}
          {provision && <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
            if (!await desktopRuntime()?.ClipboardSetText(provision.secret)) throw new Error('无法写入剪贴板');
            tell('已复制管理密钥，请保存在密码管理器中。');
          })}>复制管理密钥</button>}
        </div>
        {provision && <div className="result">
          <p>{provision.origin}</p>
          {provision.message ? <p role="alert">{provision.message}</p> : <p>公网订阅接口已验证。</p>}
          <small>请保存服务地址和管理密钥，重启后可用它们连接已有服务。</small>
        </div>}
      </> : <button className="secondary-button" disabled={busy} onClick={openAccount}>连接 Cloudflare 账户</button>}
    </details>
    <div className="domain-fields">
      <label>订阅服务地址<input type="url" placeholder="https://workbench-subscriptions.example.workers.dev"
        value={origin} disabled={busy} onChange={event => {setOrigin(event.target.value); setState(null);}}/></label>
      <label>订阅服务管理密钥<input type="password" autoComplete="off" spellCheck={false}
        value={secret} disabled={busy} onChange={event => {setSecret(event.target.value); setState(null);}}/></label>
    </div>
    <div className="actions">
      <button type="button" className="secondary-button" disabled={busy || auto?.running || !origin.trim() || !secret.trim()} onClick={() => void run(async () => {
        setNeedsRefresh(true);
        const current = await backend().CloudSubscriptionStatus(origin, secret);
        await readAuto();
        setState(current);
        setNeedsRefresh(false);
        tell('已读取云端订阅状态。');
      })}>读取云端状态</button>
      <button type="button" disabled={busy || auto?.running || !displayed || needsRefresh || !localVersion} onClick={() => update('publish')}>
        {localVersion ? `发布本机第 ${localVersion} 版到云端` : '发布当前本机版本到云端'}
      </button>
    </div>
    {displayed && !needsRefresh && (displayed.count ? <>
      <p>云端 {displayed.count} 条节点 · 最后发布于 {new Date(displayed.published_at).toLocaleString()}</p>
      {displayed.url ? <>
        <SubscriptionAddresses addresses={displayed} busy={busy} onCopy={onCopy}/>
        <small>持有地址的人可读取节点配置。撤销或更换后，旧地址会失效。</small>
      </> : <p>订阅地址已停用。生成新地址即可恢复刷新。</p>}
      <div className="actions">
        {displayed.url && <button type="button" className="secondary-button" disabled={busy || auto?.running} onClick={() => update('revoke')}>撤销地址</button>}
        <button type="button" className="secondary-button" disabled={busy || auto?.running} onClick={() => update('rotate')}>
          {displayed.url ? '更换地址' : '生成新地址'}
        </button>
      </div>
    </> : <p>云端尚未发布订阅。</p>)}
    <div className="result">
      <h3>复测后自动更新</h3>
      <p>启用后，定时复测只发布本轮通过的线路。整轮无通过线路时继续提供上次发布的订阅。设置在本次运行期间有效。</p>
      {auto?.enabled && <p>更新目标 {auto.origin}</p>}
      {(autoError || auto?.notice) && <p role="status">{autoError || auto?.notice}</p>}
      <div className="actions">
        {auto?.enabled ? <button type="button" className="secondary-button" disabled={busy} onClick={() => void run(async () => {
          await backend().DisableCloudAutoUpdate();
          await readAuto();
        })}>停用自动更新</button> : <button type="button" disabled={busy || !auto || needsRefresh || !displayed?.url || !secret.trim()} onClick={() => void run(async () => {
          if (!displayed) return;
          await backend().EnableCloudAutoUpdate(origin, secret, displayed.revision);
          await readAuto();
        })}>启用自动更新</button>}
      </div>
    </div>
  </section>;
}
