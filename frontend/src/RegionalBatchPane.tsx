import {useState} from 'react';
import {ActionGate} from './actionGate';
import type {DomainTarget} from './CustomDomainPane';

type Route = {ip: string; colo: string; protocol: string; latency_ms: number; spread_ms: number; source: string; backup: boolean; download_bytes_per_second?: number};
type Source = {id: string; host: string; checked: number; relay_ips?: number; passed: number; unavailable?: string;
  failures?: {stage: string; http_status?: number; count: number}[]};
type Report = {tested: number; source_limited: boolean; routes: Route[]; links: string[]; sources: Source[]};
type PublishedDraft = {id: string; revision: number; name: string; worker?: string};
type SourceRequest = {draft_id: string; revision: number; credential: string; domain: DomainTarget};
type Backend = {
  BuildRegionalPool(requests: SourceRequest[], candidates: string): Promise<Report>;
};
type Props = {
  draftId: string;
  revision: number;
  nodeKey: string;
  onKeyChange: (value: string) => void;
  target?: DomainTarget;
  publishedDrafts: PublishedDraft[];
  gate: ActionGate;
  busy: boolean;
  onPublish: (links: string[]) => void;
};

const cities: Record<string, string> = {
  HKG: '香港', NRT: '东京', HND: '东京', KIX: '大阪', ICN: '首尔', SIN: '新加坡', TPE: '台北',
  KUL: '吉隆坡', BKK: '曼谷', SYD: '悉尼', LAX: '洛杉矶', SJC: '圣何塞', SEA: '西雅图',
  SFO: '旧金山', DFW: '达拉斯', ORD: '芝加哥', IAD: '阿什本', EWR: '纽瓦克', YYZ: '多伦多',
  FRA: '法兰克福', AMS: '阿姆斯特丹', LHR: '伦敦', CDG: '巴黎',
};

const failureStages: Record<string, string> = {
  tcp: 'TCP 不通', tls: 'TLS 失败', websocket: 'WebSocket 失败',
  relay: '代理请求失败', colo: '缺少机房信息', colo_changed: '两次机房不一致', budget: '到时未完成', download: '下行短测未通过',
};

export default function RegionalBatchPane({draftId, revision, nodeKey, onKeyChange, target, publishedDrafts, gate, busy, onPublish}: Props) {
  const [candidates, setCandidates] = useState('');
  const [additional, setAdditional] = useState<SourceRequest[]>([]);
  const [report, setReport] = useState<{key: string; result: Report}>();
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');
  const result = report?.key === nodeKey ? report.result : undefined;
  const regions = [...new Set(result?.routes.map(route => route.colo))];
  const available = publishedDrafts.filter(draft => draft.id !== draftId && draft.worker);
  const selected = new Set(additional.map(source => source.draft_id));
  const ready = !!nodeKey.trim() && additional.every(source => source.credential.trim() &&
    !!source.domain.zone.trim() === !!source.domain.hostname.trim());

  function updateSource(index: number, source: SourceRequest) {
    setReport(undefined);
    setAdditional(previous => previous.map((item, position) => position === index ? source : item));
  }

  function addSource() {
    const draft = available.find(item => !selected.has(item.id));
    if (!draft) return;
    setReport(undefined);
    setAdditional(previous => [...previous, {draft_id: draft.id, revision: draft.revision, credential: '', domain: {zone: '', hostname: ''}}]);
  }

  async function measure() {
    const release = gate.acquire();
    if (!release) return;
    setReport(undefined);
    setError('');
    setRunning(true);
    try {
      const api = (window as Window & {go?: {main?: {App?: Backend}}}).go?.main?.App;
      if (!api) throw new Error('桌面后端尚未就绪');
      const primary = {draft_id: draftId, revision, credential: nodeKey, domain: target ?? {zone: '', hostname: ''}};
      const checked = await api.BuildRegionalPool([primary, ...additional], candidates);
      setReport({key: nodeKey, result: checked});
    } catch (reason) {
      setError(typeof reason === 'string' ? reason : reason instanceof Error ? reason.message : '地区线路检测失败');
    } finally {
      setRunning(false);
      release();
    }
  }

  return <section className="result" aria-label="多地区优选节点">
    <h2>多地区优选节点</h2>
    <p>先筛选 HTTPS 握手可用的 IP，再发起两次真实代理请求。每个实测机房和协议最多保留 3 条合格线路，优先选择不同网段。</p>
    <label>节点 UUID<input type="password" value={nodeKey} autoComplete="off" disabled={busy}
      onChange={event => {setReport(undefined); onKeyChange(event.target.value)}} /></label>
    <details>
      <summary>补充候选 IP</summary>
      <label>Cloudflare 公网 IP<textarea value={candidates} rows={3} spellCheck={false} disabled={busy}
        placeholder="一行一个，最多 64 个"
        onChange={event => {setReport(undefined); setError(''); setCandidates(event.target.value)}} /></label>
    </details>
    {!!available.length && <details>
      <summary>添加其他 Worker 入口</summary>
      {additional.map((source, index) => <fieldset key={index}>
        <legend>入口 {index + 2}</legend>
        <label>已部署 Worker<select value={source.draft_id} disabled={busy} onChange={event => {
          const draft = available.find(item => item.id === event.target.value);
          if (draft) updateSource(index, {draft_id: draft.id, revision: draft.revision, credential: '', domain: {zone: '', hostname: ''}});
        }}>
          {available.filter(item => item.id === source.draft_id || !selected.has(item.id))
            .map(item => <option value={item.id} key={item.id}>{item.name} · {item.worker}</option>)}
        </select></label>
        <label>此 Worker 的 UUID<input type="password" autoComplete="off" value={source.credential} disabled={busy}
          onChange={event => updateSource(index, {...source, credential: event.target.value})} /></label>
        <div className="domain-fields">
          <label>区域域名<input value={source.domain.zone} placeholder="留空使用 workers.dev" disabled={busy}
            onChange={event => updateSource(index, {...source, domain: {...source.domain, zone: event.target.value}})} /></label>
          <label>已绑定子域名<input value={source.domain.hostname} placeholder="留空使用 workers.dev" disabled={busy}
            onChange={event => updateSource(index, {...source, domain: {...source.domain, hostname: event.target.value}})} /></label>
        </div>
        <button type="button" className="secondary-button" disabled={busy} onClick={() => {
          setReport(undefined);
          setAdditional(previous => previous.filter((_, position) => position !== index));
        }}>移出本次检测</button>
      </fieldset>)}
      <button className="secondary-button" disabled={busy || additional.length >= 2 || available.every(item => selected.has(item.id))}
        onClick={addSource}>加入另一个 Worker</button>
    </details>}
    <div className="actions">
      <button disabled={busy || !ready} onClick={() => void measure()}>实测并生成地区节点</button>
      {!!result?.links.length && <button className="secondary-button" disabled={busy} onClick={() => onPublish(result.links)}>
        将 {result.links.length} 条节点加入订阅
      </button>}
    </div>
    {running && <p role="status">正在筛选候选 IP、验证代理连通性并测量下行速度…</p>}
    {error && <p className="probe-result" role="status">{error}</p>}
    {result && <>
      <p role="status">候选 {result.tested} 个 IP · 已验证 {regions.length} 个接入机房 · {result.links.length} 条节点</p>
      {result.source_limited && <p>部分候选来源暂时不可用，结果基于本次获取的地址。</p>}
      {!result.links.length && <p>本次没有线路通过两次真实代理请求。</p>}
      {!!result.sources.length && <details open={!result.links.length}>
        <summary>各入口的检测结果</summary>
        <ul>{result.sources.map(source => <li key={source.id}>
          <strong>{source.host || publishedDrafts.find(draft => draft.id === source.id)?.worker || '所选入口'}</strong>
          {source.unavailable
            ? <p>{source.unavailable}</p>
            : <p>{source.checked} 个候选 IP · {source.relay_ips ?? source.checked} 个进入代理实测 · {source.passed} 条协议线路通过
              {source.failures?.map(failure => ` · ${failureStages[failure.stage] ?? failure.stage}${failure.http_status ? ` (HTTP ${failure.http_status})` : ''} × ${failure.count}`)}
            </p>}
        </li>)}</ul>
      </details>}
      {!!result.routes.length && <div className="line-check-scroll">
        <table className="line-check-table" aria-label="地区线路实测结果">
          <thead><tr><th scope="col">接入机房</th><th scope="col">入口</th><th scope="col">IP</th><th scope="col">协议</th><th scope="col">最慢耗时 / 波动</th><th scope="col">下行短测</th></tr></thead>
          <tbody>{result.routes.map(route => <tr key={route.source + route.colo + route.protocol + route.ip}>
            <th scope="row">{cities[route.colo] ? `${cities[route.colo]} · ${route.colo}` : route.colo}</th>
            <td>{result.sources.find(source => source.id === route.source)?.host}{route.backup ? ' · 备选' : ''}</td>
            <td>{route.ip}</td><td>{route.protocol.toUpperCase()}</td><td>{route.latency_ms} / {route.spread_ms} ms</td>
            <td>{route.download_bytes_per_second ? `${(route.download_bytes_per_second / (1 << 20)).toFixed(2)} MiB/s` : '未测得'}</td>
          </tr>)}</tbody>
        </table>
      </div>}
    </>}
  </section>;
}
