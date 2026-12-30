import {useEffect, useRef, useState} from 'react';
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
  onProjectChange?: (name: string) => void;
  openAccount: () => void;
  openSubscriptionDraft: (links: string[]) => void;
  gate: ActionGate;
  busy: boolean;
};

export default function PagesWorkspace({accountId, active, onProjectChange, openAccount, openSubscriptionDraft, gate, busy}: Props) {
  const [view, setView] = useState<PagesView>();
  const [acceptedPlan, setAcceptedPlan] = useState('');
  const [executing, setExecuting] = useState(false);
  const [project, setProject] = useState('');
  const [credential, setCredential] = useState('');
  const [message, setMessage] = useState('');
  const [failure, setFailure] = useState('');
  const viewRevision = useRef(0);

  useEffect(() => {
    if (!active || !accountId) return;
    let mounted = true;
    let timer: number;
    async function refresh() {
      const revision = viewRevision.current;
      try {
        const next = await pagesAPI()?.GetPagesWorkflow();
        if (mounted && next && revision === viewRevision.current) setView(next);
      } catch {
        // The foreground action reports errors and preserves the last status.
      } finally {
        if (mounted) timer = window.setTimeout(refresh, 650);
      }
    }
    void refresh();
    return () => {
      mounted = false;
      window.clearTimeout(timer);
    };
  }, [active, accountId]);

  function showResult(next: PagesView) {
    viewRevision.current++;
    setView(next);
  }

  async function run(action: (api: PagesAPI) => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setMessage('');
    setFailure('');
    try {
      const api = pagesAPI();
      if (!api) throw new Error('桌面后端尚未就绪');
      await action(api);
    } catch (err) {
      setFailure(err instanceof Error ? err.message : String(err));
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

  function execute(plan: string, confirmed: boolean) {
    void run(async api => {
      setExecuting(true);
      try {
        showResult(await api.ExecutePagesWorkflow(plan, confirmed));
      } finally {
        setExecuting(false);
      }
    });
  }

  const running = busy || !!view?.running;
  const ready = view?.stage === 'planned';
  const accepted = !!view?.plan && acceptedPlan === view.plan;
  const subscription = view?.subscription;
  const projectName = view?.project || '';

  useEffect(() => onProjectChange?.(projectName), [onProjectChange, projectName]);

  const report = subscription && <section className="verified-routes">
    <h2>{view.stage === 'complete' ? '线路实测完成' : '通过实测的节点'}</h2>
    {view.report && <p>{view.report.routes.length} / {view.report.tested} 条通过</p>}
    <p>第 {subscription.version} 版 · {subscription.count} 条节点{view.verified_at && ` · ${new Date(view.verified_at).toLocaleString()}`}</p>
    <div className="actions">
      {view.stage === 'complete' && <button disabled={running}
        onClick={() => void useVerifiedSubscription(subscription.version)}>使用通过线路</button>}
      <button className="secondary-button" disabled={running} onClick={() =>
        void run(() => copy(subscription.auto_url, '已复制本机订阅地址。'))}>复制本机订阅地址</button>
    </div>
    {view.deployment && <details className="workflow-details">
      <summary>查看节点凭据</summary>
      <button className="secondary-button" disabled={running}
        onClick={() => void run(async api => copy(await api.PagesNodeUUID(), '已复制节点 UUID，请私下保存。'))}>复制节点 UUID</button>
    </details>}
  </section>;

  return <>
    <h1>{projectName || '部署节点'}</h1>
    {!accountId ? <section>
      <h2>部署 Pages 节点</h2>
      <p>连接 Cloudflare 账户后，工作台会部署节点并实测线路。令牌需要 Pages 编辑权限。</p>
      <button onClick={openAccount} disabled={busy}>连接 Cloudflare 账户</button>
    </section> : <>
      {view?.stage === 'complete' && report}
      <section>
        <h2>{projectName ? '部署与版本' : 'Pages 节点'}</h2>
        <div className="actions">
          <button className={view?.project ? 'secondary-button' : undefined} disabled={running} onClick={() => void run(async api => {
            setAcceptedPlan('');
            showResult(await api.PreparePagesWorkflow());
          })}>{ready ? '重新生成部署计划' : '新建 Pages 节点'}</button>
          {view?.can_resume && !ready && <button className="secondary-button" disabled={running}
            onClick={() => execute(view.plan, true)}>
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
              onChange={event => setAcceptedPlan(event.target.checked ? view.plan : '')}/> 确认在所选账户创建此隔离 Pages 项目</label>
            <div className="actions"><button disabled={running || !accepted} onClick={() => execute(view.plan, accepted)}>
              {executing ? '正在开始部署…' : '部署、实测并生成订阅'}
            </button></div>
          </>}
          {(failure || view.failure) && <p className="pages-error" role="alert">{failure || view.failure}</p>}
        </div>}
        {!view?.project && failure && <p className="pages-error" role="alert">{failure}</p>}
      </section>
      {view?.stage !== 'complete' && report}
      {view?.report && <section>
        <details className="workflow-details">
          <summary>线路实测 · {view.report.routes.length} / {view.report.tested} 条通过</summary>
          {!!view.report.routes.length && <div className="line-check-scroll"><table className="line-check-table">
            <thead><tr><th scope="col">机房</th><th scope="col">IP</th><th scope="col">协议</th><th scope="col">请求耗时</th><th scope="col">下行短测</th></tr></thead>
            <tbody>{view.report.routes.map(route => <tr key={route.ip + route.protocol}>
              <th scope="row">{route.colo}</th><td>{route.ip}</td><td>{route.protocol.toUpperCase()}</td>
              <td>{route.latency_ms} ms</td>
              <td>{route.download_bytes_per_second ? `${(route.download_bytes_per_second / (1 << 20)).toFixed(2)} MiB/s` : '—'}</td>
            </tr>)}</tbody>
          </table></div>}
        </details>
      </section>}
      <section>
        <details className="workflow-details">
          <summary>复测已部署的 Pages 项目</summary>
          <label>工作台生成的项目名称<input value={project} disabled={running}
            placeholder="workbench-pages-…" onChange={event => setProject(event.target.value)}/></label>
          <label>节点 UUID<input type="password" value={credential} autoComplete="off" disabled={running}
            onChange={event => setCredential(event.target.value)}/></label>
          <button disabled={running || !project.trim() || !credential.trim()} onClick={() => void run(async api => {
            showResult(await api.RecheckPagesWorkflow(project.trim(), credential.trim()));
            setCredential('');
          })}>验证并刷新本机订阅</button>
        </details>
      </section>
    </>}
    {!accountId && failure && <p className="pages-error" role="alert">{failure}</p>}
    {message && <p className="status" role="status">{message}</p>}
  </>;
}
