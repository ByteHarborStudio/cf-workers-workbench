import {useEffect, useState} from 'react';
import {desktopRuntime} from './desktopRuntime';

type LiveRow = {
  name: string;
  ip: string;
  original_ip: string;
  protocol: string;
  state: string;
  result: {stage: string; http_status: number; colo: string; duration_ms: number};
};
type PreferredIP = {ip: string; colo: string; successes: number; attempts: number; median_ms: number; stable: boolean};
type PreferredRun = {node: number; running: boolean; error?: string; results?: PreferredIP[]};
type Snapshot = {enabled: boolean; running: boolean; ended_at: string; rows: LiveRow[]; preferred?: PreferredRun};
type LiveBackend = {
  GetLiveNodeTest(): Promise<Snapshot>;
  StartLiveNodeTest(): Promise<void>;
  StartLiveIPPreference(node: number, input: string): Promise<void>;
  ApplyLivePreferredIP(node: number, ip: string): Promise<void>;
  RestoreLiveNodeIP(node: number): Promise<void>;
  LiveNodeLink(node: number): Promise<string>;
};

function backend() {
  return (window as Window & {go?: {main?: {App?: LiveBackend}}}).go?.main?.App;
}

export function useLiveNodeTest() {
  const [view, setView] = useState<Snapshot>();
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    let attempts = 0;
    async function refresh() {
      const app = backend();
      if (stopped) return;
      if (!app?.GetLiveNodeTest) {
        if (attempts++ < 15) timer = setTimeout(refresh, 300);
        return;
      }
      try {
        const state = await app.GetLiveNodeTest();
        if (stopped || !state.enabled) return;
        setView(state);
        timer = setTimeout(refresh, 400);
      } catch {
        if (!stopped && attempts++ < 15) timer = setTimeout(refresh, 400);
      }
    }
    void refresh();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);
  return view;
}

const stageLabel: Record<string, string> = {
  address: '地址无效', tcp: 'TCP 未连接', tls: 'TLS 失败', websocket: 'WebSocket 失败',
  relay: '转发请求未通过', colo: '未读到机房', budget: '未完成',
};

export default function LiveNodeTest({view}: {view: Snapshot}) {
  const passed = view.rows.filter(row => row.result.http_status === 204).length;
  const completed = view.rows.filter(row => row.state === 'complete').length;
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [showPreferred, setShowPreferred] = useState(false);
  const [selected, setSelected] = useState(0);
  const [input, setInput] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const busy = submitting || view.running || view.preferred?.running === true;
  const chosen = view.rows[selected];
  const preferred = view.preferred?.node === selected ? view.preferred : undefined;

  async function run(action: (api: LiveBackend) => Promise<void>, done = '') {
    setError('');
    setMessage('');
    setSubmitting(true);
    try {
      const api = backend();
      if (!api) throw new Error('桌面测速服务尚未就绪');
      await action(api);
      setMessage(done);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setSubmitting(false);
    }
  }
  return <>
    <header className="app-header">
      <div className="app-brand"><span className="brand-mark" aria-hidden="true">W</span><div>
        <strong>Workers 工作台</strong><small className="sub">节点现场实测</small>
      </div></div>
      <div className="account-pill">{view.preferred?.running ? '优选 IP 实测中' : view.running ? '实测中' : view.ended_at ? '本轮已完成' : '准备测试'}</div>
    </header>
    <div className="shell"><main>
      <h1>Pages 批量节点实测</h1>
      <p>逐条通过节点请求 HTTPS 测试地址。收到 HTTP 204 即通过，耗时包含连接和请求。</p>
      <section>
        <div className="actions">
          <button disabled={busy} onClick={() => void run(api => api.StartLiveNodeTest())}>重新实测</button>
          <button className="secondary-button" aria-expanded={showPreferred} aria-controls="preferred-ip-panel"
            onClick={() => setShowPreferred(value => !value)}>优选 IP</button>
          <span role="status">已测 {completed} / {view.rows.length} · 通过 {passed} 条</span>
        </div>
        {error && <p role="alert">{error}</p>}
        {message && <p role="status">{message}</p>}
        {showPreferred && <div id="preferred-ip-panel" className="result">
          <label>选择节点<select disabled={busy} value={selected} onChange={event => {
            setSelected(Number(event.target.value)); setMessage(''); setError('');
          }}>{view.rows.map((row, index) => <option key={index} value={index}>{row.name || row.ip}</option>)}</select></label>
          {chosen && <p>当前连接 IP <strong>{chosen.ip}</strong></p>}
          <label>候选 IP<textarea rows={3} maxLength={1024} disabled={busy} value={input}
            placeholder="留空使用本页 IP。也可输入最多 7 个 Cloudflare 公网 IP。"
            onChange={event => setInput(event.target.value)} /></label>
          <div className="actions">
            <button disabled={busy || !chosen} onClick={() => void run(api => api.StartLiveIPPreference(selected, input))}>开始优选测速</button>
            {chosen && chosen.original_ip !== chosen.ip && <button className="secondary-button" disabled={busy}
              onClick={() => void run(api => api.RestoreLiveNodeIP(selected), '已恢复原 IP，下次实测会使用原地址。')}>恢复原 IP</button>}
            {chosen && <button className="secondary-button" disabled={busy} onClick={() => void run(async api => {
              const link = await api.LiveNodeLink(selected);
              if (!await desktopRuntime()?.ClipboardSetText(link)) throw new Error('无法写入剪贴板');
            }, '已复制当前节点链接，可粘贴到客户端导入。')}>复制当前节点链接</button>}
          </div>
          <p>每个 IP 进行 3 次同口径 HTTPS 204 实测。应用只影响此窗口的节点连接地址。</p>
          {preferred?.running && <p role="status">正在并行实测候选，结果按成功率和中位耗时排序。</p>}
          {preferred?.error && <p role="alert">{preferred.error}</p>}
          {!!preferred?.results?.length && <div className="line-check-scroll"><table className="line-check-table" aria-label="优选 IP 实测结果">
            <thead><tr><th>连接 IP</th><th>实测机房</th><th>通过</th><th>请求中位耗时</th><th>操作</th></tr></thead>
            <tbody>{preferred.results.map(row => <tr key={row.ip}>
              <th scope="row">{row.ip}</th><td>{row.colo || '—'}</td><td>{row.successes} / {row.attempts}</td>
              <td>{row.successes ? `${row.median_ms} ms` : '—'}</td>
              <td>{row.ip === chosen?.ip ? '当前 IP' : row.stable ? <button className="secondary-button" disabled={busy}
                onClick={() => void run(api => api.ApplyLivePreferredIP(selected, row.ip), `已应用 ${row.ip}，可重新实测或恢复原 IP。`)}>应用</button> : '待核'}</td>
            </tr>)}</tbody>
          </table></div>}
        </div>}
        <div className="line-check-scroll"><table className="line-check-table">
          <thead><tr><th scope="col">节点</th><th scope="col">连接 IP</th><th scope="col">实测机房</th><th scope="col">状态</th><th scope="col">请求耗时</th></tr></thead>
          <tbody>{view.rows.map((row, i) => <tr key={i}>
            <th scope="row">{row.name || row.ip}</th>
            <td>{row.ip}{row.ip !== row.original_ip ? ' · 已应用' : ''}</td>
            <td>{row.result.colo || '—'}</td>
            <td>{row.state === 'ready' ? '排队中' : row.state === 'running' ? '连接中' :
              row.result.http_status === 204 ? '通过 · HTTP 204' :
              `${stageLabel[row.result.stage] ?? '未通过'}${row.result.http_status ? ` · HTTP ${row.result.http_status}` : ''}`}</td>
            <td>{row.state === 'complete' ? `${row.result.duration_ms} ms` : '—'}</td>
          </tr>)}</tbody>
        </table></div>
      </section>
    </main></div>
  </>;
}
