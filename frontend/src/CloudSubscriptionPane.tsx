import {useCallback, useEffect, useRef, useState} from 'react';
import SubscriptionAddresses, {type AddressSet} from './SubscriptionAddresses';

type Operation = 'publish' | 'revoke' | 'rotate';
type CloudState = AddressSet & {revision: number; count: number; published_at: string};
type AutoState = {enabled: boolean; running: boolean; origin: string; notice: string; cloud?: CloudState};
type API = {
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
  run: (action: () => Promise<void>) => Promise<void>;
  tell: (message: string) => void;
  onCopy: (url: string, client: string) => void;
};

export default function CloudSubscriptionPane({active, busy, localVersion, run, tell, onCopy}: Props) {
  const [origin, setOrigin] = useState('');
  const [secret, setSecret] = useState('');
  const [state, setState] = useState<CloudState | null>(null);
  const [needsRefresh, setNeedsRefresh] = useState(false);
  const [auto, setAuto] = useState<AutoState>();
  const [autoError, setAutoError] = useState('');
  const autoSequence = useRef(0);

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

  return <section>
    <h2>跨设备订阅</h2>
    <p>连接已部署的订阅服务后，发布当前本机版本。关闭工作台后，客户端仍可通过 HTTPS 刷新。</p>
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
