import {useCallback, useEffect, useRef, useState, type ReactNode} from 'react';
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
  const [provision, setProvision] = useState<Provision>();
  const [publishedLocalVersion, setPublishedLocalVersion] = useState<number>();

  let targetOrigin = '';
  try {targetOrigin = new URL(origin.trim()).origin;} catch { /* The user may still be editing the address. */ }
  const autoCloud = auto?.enabled && auto.origin === targetOrigin ? auto.cloud : undefined;
  const displayed = state && autoCloud && autoCloud.revision > state.revision ? autoCloud : state;
  const address = displayed?.auto_url || displayed?.url;
  const writing = busy || !!auto?.running;
  const canRead = !writing && !!origin.trim() && !!secret.trim();
  const localChanged = !auto?.enabled && publishedLocalVersion !== undefined &&
    localVersion > 0 && publishedLocalVersion !== localVersion;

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

  async function writeCloud(operation: Operation, endpoint: string, key: string, revision: number) {
    try {
      const next = await backend().UpdateCloudSubscription(endpoint, key, operation, revision, localVersion);
      setState(next);
      if (operation === 'publish') {
        setPublishedLocalVersion(localVersion);
        tell('云端已更新为当前本机版本。');
      } else if (operation === 'revoke') {
        tell('已撤销旧订阅地址。');
      } else {
        tell('已生成新的订阅地址。');
      }
    } catch (error) {
      setNeedsRefresh(true);
      throw error;
    } finally {
      await readAuto();
    }
  }

  function update(operation: Operation) {
    if (!displayed || needsRefresh) return;
    void run(() => writeCloud(operation, origin, secret, displayed.revision));
  }

  function provisionAndPublish() {
    if (!accountName || !localVersion) return;
    void run(async () => {
      const next = await backend().ProvisionCloudSubscription(true);
      setProvision(next);
      if (!next.cloud) return;
      setOrigin(next.origin);
      setSecret(next.secret);
      setState(next.cloud);
      setNeedsRefresh(false);
      if (!next.cloud.revision && !next.cloud.count && !next.cloud.url) {
        await writeCloud('publish', next.origin, next.secret, next.cloud.revision);
      } else {
        tell('已连接已有订阅。');
      }
    });
  }

  function refreshCloud() {
    void run(async () => {
      setNeedsRefresh(true);
      const current = await backend().CloudSubscriptionStatus(origin, secret);
      setState(current);
      setNeedsRefresh(false);
      await readAuto();
      tell('已读取云端订阅状态。');
    });
  }

  function changeConnection(setValue: (value: string) => void, value: string) {
    setValue(value);
    setState(null);
    setPublishedLocalVersion(undefined);
    setNeedsRefresh(false);
  }

  let primaryAction: ReactNode;
  if (needsRefresh) {
    primaryAction = <button type="button" disabled={!canRead} onClick={refreshCloud}>重新核对云端状态</button>;
  } else if (!displayed) {
    primaryAction = !accountName ? <button disabled={busy} onClick={openAccount}>连接 Cloudflare 账户</button>
      : !localVersion ? <p>发布本机节点后，即可开通跨设备订阅。</p>
      : <>
        <p>在 {accountName} 创建隔离 Pages 项目和订阅 Worker，发布本机第 {localVersion} 版。</p>
        <button type="button" disabled={writing} onClick={provisionAndPublish}>
          {provision ? '继续开通并发布' : '开通并发布订阅'}
        </button>
        {provision?.message && <p role="alert">{provision.message}</p>}
      </>;
  } else if (!address && displayed.count) {
    primaryAction = <button type="button" disabled={writing} onClick={() => update('rotate')}>生成新地址</button>;
  } else if (!address || localChanged) {
    primaryAction = localVersion ? <button type="button" disabled={writing} onClick={() => update('publish')}>
      {address ? '更新订阅' : '发布订阅'}
    </button> : <p>先发布本机节点，再发布跨设备订阅。</p>;
  } else {
    primaryAction = <button type="button" disabled={busy} onClick={() => onCopy(address, '跨设备')}>复制订阅地址</button>;
  }

  return <section>
    <h2>跨设备订阅</h2>
    {!needsRefresh && displayed && displayed.count > 0 &&
      <p>云端 {displayed.count} 条节点 · 最后发布于 {new Date(displayed.published_at).toLocaleString()}</p>}
    {localChanged && address && !needsRefresh && <p>本机有新版待更新。</p>}
    <div className="subscription-next">
      {primaryAction}
      {localChanged && address && !needsRefresh && <button type="button" className="secondary-button"
        disabled={busy} onClick={() => onCopy(address, '跨设备')}>复制现有地址</button>}
    </div>
    {provision && <details className="workflow-details">
      <summary>订阅服务信息</summary>
      <p>{provision.origin}</p>
      <small>请保存服务地址和管理密钥，重启后可用它们连接已有服务。</small>
      {provision.secret &&
        <div className="actions">
          <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
            if (!await desktopRuntime()?.ClipboardSetText(provision.secret)) throw new Error('无法写入剪贴板');
            tell('已复制管理密钥，请保存在密码管理器中。');
          })}>复制管理密钥</button>
        </div>}
    </details>}
    <details className="workflow-details">
      <summary>连接已有订阅服务</summary>
      <div className="domain-fields">
        <label>订阅服务地址<input type="url" placeholder="https://…"
          value={origin} disabled={busy} onChange={event => changeConnection(setOrigin, event.target.value)}/></label>
        <label>订阅服务管理密钥<input type="password" autoComplete="off" spellCheck={false}
          value={secret} disabled={busy} onChange={event => changeConnection(setSecret, event.target.value)}/></label>
      </div>
      <div className="actions">
        <button type="button" className="secondary-button" disabled={!canRead}
          onClick={refreshCloud}>读取云端状态</button>
      </div>
    </details>
    {displayed && !needsRefresh && displayed.count > 0 && <>
      {address ? <SubscriptionAddresses addresses={displayed} busy={busy} onCopy={onCopy} showPrimary={false}/>
        : <p>订阅地址已停用。生成新地址即可恢复刷新。</p>}
      <details className="workflow-details">
        <summary>管理订阅地址</summary>
        <small>持有地址的人可读取节点配置。撤销或更换后，旧地址会失效。</small>
        <div className="actions">
          {address && <>
            {localVersion > 0 && <button type="button" className="secondary-button" disabled={writing}
              onClick={() => update('publish')}>用本机版本更新</button>}
            <button type="button" className="secondary-button" disabled={writing} onClick={() => update('rotate')}>更换地址</button>
            <button type="button" className="secondary-button" disabled={writing} onClick={() => update('revoke')}>撤销地址</button>
          </>}
        </div>
      </details>
    </>}
    {(displayed?.url || auto?.enabled || autoError || auto?.notice) && <details className="workflow-details">
      <summary>复测后自动更新{auto?.enabled ? ' · 已启用' : ''}</summary>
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
    </details>}
  </section>;
}
