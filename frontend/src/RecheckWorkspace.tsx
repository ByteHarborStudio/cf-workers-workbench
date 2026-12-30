import {useCallback, useEffect, useRef, useState} from 'react';
import {ActionGate} from './actionGate';
import SustainedDownloadPane, {type DownloadState} from './SustainedDownloadPane';

type Summary = {
  id: number;
  version: number;
  trigger: 'manual' | 'scheduled';
  started_at: number;
  ended_at: number;
  passed: number;
  tested: number;
  skipped: number;
  cloud_notice?: string;
};
type Status = {
  version: number;
  count: number;
  eligible: number;
  interval_minutes: number;
  next_at: number;
  running: boolean;
  running_version: number;
  notice: string;
  history: Summary[];
  download: DownloadState;
};
type Line = {
  label: string;
  endpoint: string;
  protocol: string;
  stage: string;
  http_status: number;
  colo: string;
  duration_ms: number;
  samples: number;
  successes: number;
  consecutive_failure: number;
  median_ms: number;
};
type Detail = {id: number; lines: Line[]};

type API = {
  SubscriptionRecheckStatus(): Promise<Status>;
  SubscriptionRecheckDetail(id: number): Promise<Detail>;
  StartSubscriptionRecheck(): Promise<void>;
  ConfigureSubscriptionRecheck(minutes: number): Promise<void>;
  StartSubscriptionDownload(version: number, position: number, source: string): Promise<void>;
  CancelSubscriptionDownload(): Promise<void>;
};

function backend(): API {
  const api = (window as Window & {go?: {main?: {App?: API}}}).go?.main?.App;
  if (!api) throw new Error('桌面后端尚未就绪');
  return api;
}

const intervals = [[0, '关闭'], [15, '15 分钟'], [30, '30 分钟'], [60, '1 小时'], [120, '2 小时']] as const;
const stages: Record<string, string> = {
  passed: '通过', unsupported: '未测 · 传输不支持', address: '无公网地址', dns: '域名解析失败',
  tcp: 'TCP 连接失败', tls: 'TLS 握手失败', websocket: 'WebSocket 连接失败', relay: '节点请求失败', budget: '探测超时',
};

function errorText(error: unknown) {
  return typeof error === 'string' ? error : error instanceof Error ? error.message : '无法读取线路复测状态。';
}

type Props = {gate: ActionGate; busy: boolean; openSubscriptions: () => void; openPreferences?: () => void; settingsOnly?: boolean};

export default function RecheckWorkspace({gate, busy, openSubscriptions, openPreferences, settingsOnly = false}: Props) {
  const [status, setStatus] = useState<Status>();
  const [intervalChoice, setIntervalChoice] = useState<number | null>(null);
  const [selection, setSelection] = useState<number | null>(null);
  const [detail, setDetail] = useState<Detail>();
  const [readError, setReadError] = useState('');
  const [detailError, setDetailError] = useState('');
  const [message, setMessage] = useState('');
  const refreshSequence = useRef(0);
  const history = status?.history ?? [];
  const chosen = history.find(round => round.id === selection);
  const round = chosen ?? history[0];
  const roundID = round?.id;
  const interval = intervalChoice ?? status?.interval_minutes ?? 0;

  const refresh = useCallback(async () => {
    const sequence = ++refreshSequence.current;
    try {
      const next = await backend().SubscriptionRecheckStatus();
      if (sequence !== refreshSequence.current) return;
      setStatus(next);
      setReadError('');
    } catch (error) {
      if (sequence === refreshSequence.current) setReadError(errorText(error));
    }
  }, []);

  useEffect(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      await refresh();
      if (!closed) timer = setTimeout(poll, 2500);
    }
    void poll();
    return () => {
      closed = true;
      refreshSequence.current++;
      clearTimeout(timer);
    };
  }, [refresh]);

  useEffect(() => {
    setDetailError('');
    if (!roundID || settingsOnly) return;
    let current = true;
    void (async () => {
      try {
        const result = await backend().SubscriptionRecheckDetail(roundID);
        if (current) setDetail(result);
      } catch (error) {
        if (current) setDetailError(errorText(error));
      }
    })();
    return () => {current = false;};
  }, [roundID, settingsOnly]);

  async function run(operation: () => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setMessage('');
    try {
      await operation();
      await refresh();
    } catch (error) {
      setMessage(errorText(error));
    } finally {
      release();
    }
  }

  return <>
    <div className="page-intro">
      <h1>{settingsOnly ? '复测与订阅' : '线路复测'}</h1>
      {!settingsOnly && <p>检测当前已发布的本机订阅。定时任务在工作台运行期间执行，历史保留最近 100 轮。</p>}
    </div>
    <section>
      <h2>{settingsOnly ? '定时复测' : '当前订阅'}</h2>
      {status?.version ? <p>本机第 {status.version} 版 · 可尝试复测 {status.eligible} / {status.count} 条</p>
        : status && <p>发布本机订阅后，就可以复测已保存的节点。</p>}
      <div className="actions recheck-controls">
        {settingsOnly ? <><div className="recheck-interval">
          <label htmlFor="recheck-interval">定时复测</label>
          <select id="recheck-interval" disabled={busy || !status} value={interval} onChange={event => setIntervalChoice(Number(event.target.value))}>
            {intervals.map(([minutes, label]) => <option key={minutes} value={minutes}>{label}</option>)}
          </select>
        </div>
        <button className="secondary-button" disabled={busy || !status || interval === status.interval_minutes} onClick={() => void run(async () => {
          await backend().ConfigureSubscriptionRecheck(interval);
          setIntervalChoice(null);
        })}>保存间隔</button></> : <>
        <button disabled={busy || status?.running || status?.download?.running || !status?.eligible} onClick={() => void run(async () => {
          await backend().StartSubscriptionRecheck();
        })}>立即复测</button>
        {!status?.version && <button className="secondary-button" disabled={busy} onClick={openSubscriptions}>打开节点订阅</button>}
        {openPreferences && <button className="secondary-button" disabled={busy} onClick={openPreferences}>定时复测设置</button>}
        </>}
      </div>
      {status?.running && <p role="status">正在复测本机第 {status.running_version} 版。</p>}
      {status?.interval_minutes && !status.running && status.next_at > 0 ?
        <p>下次复测 {new Date(status.next_at).toLocaleString()}</p> : null}
      {status?.notice && <p role="status">{status.notice}</p>}
      {(message || readError) && <p className="status" role="status">{message || readError}</p>}
    </section>
    {!settingsOnly && <><SustainedDownloadPane state={status?.download} busy={busy} rechecking={status?.running ?? false}
      start={(position, source) => void run(async () => {
        if (status) await backend().StartSubscriptionDownload(status.version, position, source);
      })} cancel={() => void run(async () => {
        await backend().CancelSubscriptionDownload();
      })}/>
    <section>
      <h2>复测历史</h2>
      {round ? <>
        <label htmlFor="recheck-history">查看轮次</label>
        <select id="recheck-history" value={chosen ? String(chosen.id) : ''} onChange={event => setSelection(Number(event.target.value) || null)}>
          <option value="">最新一轮</option>
          {history.map(entry => <option key={entry.id} value={entry.id}>
            {new Date(entry.ended_at).toLocaleString()} · 第 {entry.version} 版 · {entry.trigger === 'manual' ? '手动' : '定时'}
          </option>)}
        </select>
        <p>第 {round.version} 版 · {round.trigger === 'manual' ? '手动复测' : '定时复测'} · {new Date(round.ended_at).toLocaleString()}</p>
        <p>{round.passed} / {round.tested} 条通过{round.skipped ? ` · ${round.skipped} 条跳过` : ''}。成功率按截至所选轮次的同版本最近 30 轮计算。</p>
        {round.cloud_notice && <p>云端订阅 · {round.cloud_notice}</p>}
        {detailError && <p className="status" role="status">{detailError}</p>}
        {detail?.id === round.id && <div className="line-check-scroll">
          <table className="line-check-table">
            <thead><tr><th scope="col">线路</th><th scope="col">本轮结果</th><th scope="col">本轮耗时</th><th scope="col">历史成功率</th><th scope="col">通过时的中位耗时</th></tr></thead>
            <tbody>{detail.lines.map((line, index) => <tr key={index}>
              <th scope="row">{line.label || line.endpoint}<small className="sub">{line.protocol}{line.label ? ` · ${line.endpoint}` : ''}{line.colo ? ` · ${line.colo}` : ''}</small></th>
              <td>{stages[line.stage] ?? '检查失败'}{line.http_status > 0 && line.stage !== 'passed' && <small className="sub">HTTP {line.http_status}</small>}{line.consecutive_failure > 1 && <small className="sub">连续 {line.consecutive_failure} 轮失败</small>}</td>
              <td>{line.stage === 'passed' || line.duration_ms > 0 ? `${line.duration_ms} ms` : '—'}</td>
              <td>{line.samples ? `${Math.round(100 * line.successes / line.samples)}%（${line.successes}/${line.samples}）` : '—'}</td>
              <td>{line.successes ? `${line.median_ms} ms` : '—'}</td>
            </tr>)}</tbody>
          </table>
        </div>}
      </> : status && <p>还没有复测记录。</p>}
    </section></>}
  </>;
}
