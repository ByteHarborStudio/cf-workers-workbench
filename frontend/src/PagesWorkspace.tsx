import {useEffect, useState} from 'react';
import type {ActionGate} from './actionGate';
import {desktopRuntime} from './desktopRuntime';

type Route = {ip: string; colo: string; protocol: string; latency_ms: number; spread_ms: number; download_bytes_per_second?: number};
type Result = {tested: number; routes: Route[]};
type Subscription = {auto_url: string; count: number; version: number};
type PagesView = {
  plan: string;
  project: string;
  endpoint: string;
  stage: string;
  running: boolean;
  deployment: string;
  verified_at: string;
  failure: string;
  can_resume: boolean;
  report?: Result;
  subscription?: Subscription;
};
type PagesAPI = {
  GetPagesWorkflow(): Promise<PagesView>;
  PreparePagesWorkflow(): Promise<PagesView>;
  ExecutePagesWorkflow(plan: string, confirmed: boolean): Promise<PagesView>;
  RecheckPagesWorkflow(name: string, credential: string): Promise<PagesView>;
  PagesNodeUUID(): Promise<string>;
  LoadVerifiedPagesDraft(version: number): Promise<string>;
};

const stages: Record<string, string> = {
  planned: '等待确认', create: '核对 Pages 项目', deploy: '等待部署生效',
  verify: '验证公网入口和节点鉴权', measure: '实测候选线路',
  subscription: '生成订阅', complete: '验证完成',
};

function pagesAPI() {
  return (window as Window & {go?: {main?: {App?: PagesAPI}}}).go?.main?.App;
}

type Props = {
  accountId: string;
  active: boolean;
  openAccount: () => void;
  openSubscriptionDraft: (links: string[]) => void;
  gate: ActionGate;
  busy: boolean;
};

export default function PagesWorkspace({accountId, active, openAccount, openSubscriptionDraft, gate, busy}: Props) {
  const [view, setView] = useState<PagesView>();
  const [accepted, setAccepted] = useState(false);
  const [project, setProject] = useState('');
  const [credential, setCredential] = useState('');
  const [message, setMessage] = useState('');

  useEffect(() => {
    if (!active || !accountId) return;
    let mounted = true;
    async function refresh() {
      try {
        const next = await pagesAPI()?.GetPagesWorkflow();
        if (mounted && next) setView(next);
      } catch {
        // The foreground action reports errors and preserves the last status.
      }
    }
    void refresh();
    const timer = window.setInterval(refresh, 650);
    return () => {
      mounted = false;
      window.clearInterval(timer);
    };
  }, [active, accountId]);

  async function run(action: (api: PagesAPI) => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setMessage('');
    try {
      const api = pagesAPI();
      if (!api) throw new Error('桌面后端尚未就绪');
      await action(api);
    } catch (err) {
      setMessage(err instanceof Error ? err.message : String(err));
    } finally {
      release();
    }
  }

  async function copy(text: string, message: string) {
    if (!await desktopRuntime()?.ClipboardSetText(text)) throw new Error('无法写入剪贴板');
    setMessage(message);
  }

  async function useVerifiedSubscription(version: number) {
    let links = '';
    await run(async api => {
      links = await api.LoadVerifiedPagesDraft(version);
    });
    if (links) openSubscriptionDraft(links.split('\n'));
  }

  const running = busy || !!view?.running;
  const ready = view?.stage === 'planned';
  const subscription = view?.subscription;

  return <>
    <h1>Pages 节点</h1>
    {!accountId ? <section>
      <p>请连接具有 Cloudflare Pages 编辑权限的账户。</p>
      <button onClick={openAccount} disabled={busy}>连接账户</button>
    </section> : <>
      <section>
        <h2>部署与验证</h2>
        <p>创建隔离项目后，工作台会自动核对默认地址、实测代理线路，并生成本机订阅。</p>
        <div className="actions">
          <button disabled={running} onClick={() => void run(async api => {
            setAccepted(false);
            setView(await api.PreparePagesWorkflow());
          })}>检查权限并生成计划</button>
          {view?.can_resume && !ready && <button className="secondary-button" disabled={running}
            onClick={() => void run(async api => setView(await api.ExecutePagesWorkflow(view.plan, true)))}>
            {view.stage === 'complete' ? '重新实测并更新订阅' : '核对并继续'}
          </button>}
        </div>
        {view?.project && <div className="result">
          <dl className="details">
            <dt>项目</dt><dd>{view.project}</dd>
            <dt>默认地址</dt><dd>{view.endpoint}</dd>
            <dt>进度</dt><dd role="status">{stages[view.stage] ?? view.stage}</dd>
          </dl>
          {ready && <>
            <label className="inline-check"><input type="checkbox" checked={accepted} disabled={running}
              onChange={event => setAccepted(event.target.checked)}/> 确认在所选账户创建此隔离 Pages 项目</label>
            <div className="actions"><button disabled={running || !accepted} onClick={() => void run(async api => {
              setView(await api.ExecutePagesWorkflow(view.plan, accepted));
            })}>部署、实测并生成订阅</button></div>
          </>}
          {view.failure && <p role="alert">{view.failure}</p>}
        </div>}
      </section>
      <section>
        <details>
          <summary>复测已部署的 Pages 项目</summary>
          <label>工作台生成的项目名称<input value={project} disabled={running}
            placeholder="workbench-pages-…" onChange={event => setProject(event.target.value)}/></label>
          <label>节点 UUID<input type="password" value={credential} autoComplete="off" disabled={running}
            onChange={event => setCredential(event.target.value)}/></label>
          <button disabled={running || !project.trim() || !credential.trim()} onClick={() => void run(async api => {
            setView(await api.RecheckPagesWorkflow(project.trim(), credential.trim()));
            setCredential('');
          })}>验证并刷新本机订阅</button>
        </details>
      </section>
      {view?.report && <section>
        <h2>线路实测</h2>
        <p>筛选 {view.report.tested} 个候选 IP，保留 {view.report.routes.length} 条合格线路。</p>
        {!!view.report.routes.length && <div className="line-check-scroll"><table className="line-check-table">
          <thead><tr><th scope="col">机房</th><th scope="col">IP</th><th scope="col">协议</th><th scope="col">请求耗时</th><th scope="col">下行短测</th></tr></thead>
          <tbody>{view.report.routes.map(route => <tr key={route.ip + route.protocol}>
            <th scope="row">{route.colo}</th><td>{route.ip}</td><td>{route.protocol.toUpperCase()}</td>
            <td>{route.latency_ms} ms</td>
            <td>{route.download_bytes_per_second ? `${(route.download_bytes_per_second / (1 << 20)).toFixed(2)} MiB/s` : '—'}</td>
          </tr>)}</tbody>
        </table></div>}
      </section>}
      {subscription && <section>
        <h2>最近一次验证通过的订阅</h2>
        <p>第 {subscription.version} 版 · {subscription.count} 条节点{view.verified_at && ` · ${new Date(view.verified_at).toLocaleString()}`}</p>
        <label>本机自动识别订阅<input readOnly value={subscription.auto_url}/></label>
        <div className="actions">
          <button disabled={running} onClick={() => void run(() => copy(subscription.auto_url, '已复制订阅地址。'))}>复制订阅地址</button>
          {view.stage === 'complete' && <button className="secondary-button" disabled={running}
            onClick={() => void useVerifiedSubscription(subscription.version)}>将通过线路加入订阅草稿</button>}
          {view?.deployment && <button className="secondary-button" disabled={running}
            onClick={() => void run(async api => copy(await api.PagesNodeUUID(), '已复制节点 UUID，请私下保存。'))}>复制节点 UUID</button>}
        </div>
        <small>在本机客户端刷新订阅时，请保持工作台运行。</small>
      </section>}
    </>}
    {message && <p className="status" role="status">{message}</p>}
  </>;
}
