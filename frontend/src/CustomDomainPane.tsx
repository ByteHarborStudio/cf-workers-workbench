import {useState} from 'react';
import {ActionGate} from './actionGate';
import {connectionLabels, publicHTTPFailure, type ConnectionCheck} from './connection';

export type DomainTarget = {zone: string; hostname: string};
type DomainCheck = DomainTarget & {worker: string; status: string; url?: string; plan?: string};
type API = {
  InspectNodeDomain(id: string, revision: number, target: DomainTarget): Promise<DomainCheck>;
  BindNodeDomain(id: string, revision: number, plan: string, confirmed: boolean): Promise<DomainCheck>;
  ProbeNodeDomain(id: string, revision: number, target: DomainTarget): Promise<ConnectionCheck>;
};
type Props = {
  id: string;
  revision: number;
  gate: ActionGate;
  busy: boolean;
  selected?: DomainTarget;
  onSelect: (target?: DomainTarget, probe?: ConnectionCheck) => void;
  onProbe: (target: DomainTarget, probe: ConnectionCheck) => void;
};

export default function CustomDomainPane({id, revision, gate, busy, selected, onSelect, onProbe}: Props) {
  const [zone, setZone] = useState('');
  const [hostname, setHostname] = useState('');
  const [check, setCheck] = useState<DomainCheck>();
  const [probe, setProbe] = useState<ConnectionCheck>();
  const [confirmed, setConfirmed] = useState(false);
  const [error, setError] = useState('');

  function reset() {
    setCheck(undefined);
    setProbe(undefined);
    setConfirmed(false);
    setError('');
  }

  async function run(action: (api: API) => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setError('');
    try {
      const api = (window as Window & {go?: {main?: {App?: API}}}).go?.main?.App;
      if (!api) throw new Error('桌面后端尚未就绪');
      await action(api);
    } catch (reason) {
      setError(typeof reason === 'string' ? reason : reason instanceof Error ? reason.message : '操作失败');
    } finally {
      release();
    }
  }

  const target = check ? {zone: check.zone, hostname: check.hostname} : undefined;
  const status = check?.status;
  const rejected = publicHTTPFailure(probe) !== undefined;

  return <details className="result domain-setup">
    <summary>使用自定义测试域名</summary>
    <div className="domain-fields">
      <label>Cloudflare 区域域名<input value={zone} placeholder="例如 example.com" disabled={busy} onChange={e => {
        reset();
        setZone(e.target.value);
      }} /></label>
      <label>完整测试子域名<input value={hostname} placeholder="例如 test.example.com" disabled={busy} onChange={e => {
        reset();
        setHostname(e.target.value);
      }} /></label>
    </div>
    <button className="secondary-button" disabled={busy || !zone.trim() || !hostname.trim()} onClick={() => void run(async api => {
      reset();
      setCheck(await api.InspectNodeDomain(id, revision, {zone, hostname}));
    })}>预检自定义域名</button>
    {check && status === 'available' && <div className="result">
      <p>将 <strong>{check.hostname}</strong> 绑定到 <code>{check.worker}</code>。</p>
      <label className="confirm-label"><input type="checkbox" disabled={busy} checked={confirmed} onChange={e => setConfirmed(e.target.checked)} />确认绑定此测试子域名。Cloudflare 将为它创建 DNS 记录。</label>
      <button disabled={busy || !confirmed || !check.plan} onClick={() => void run(async api => {
        setCheck(undefined);
        setConfirmed(false);
        setCheck(await api.BindNodeDomain(id, revision, check.plan ?? '', confirmed));
      })}>确认绑定自定义域名</button>
    </div>}
    {status === 'occupied' && <p className="probe-result" role="status">该子域名已有其他绑定或绑定未启用。请选择一个可用的测试子域名。</p>}
    {status === 'dns_conflict' && <p className="probe-result" role="status">该子域名已有 DNS 记录。请选择一个可用的测试子域名。</p>}
    {check && target && status === 'bound' && <>
      <p className="probe-result" data-passed="true" role="status">绑定已核对 · {check.url}</p>
      <div className="actions">
        <button className="secondary-button" disabled={busy} onClick={() => void run(async api => {
          const result = await api.ProbeNodeDomain(id, revision, target);
          setProbe(result);
          onProbe(target, result);
        })}>验证自定义域名 HTTPS</button>
        {selected?.hostname !== target.hostname && <button disabled={busy || rejected} onClick={() => onSelect(target, probe)}>用此域名导出节点</button>}
      </div>
    </>}
    {probe && <p className="probe-result" data-passed={probe.reachable && probe.http_status >= 200 && probe.http_status < 300} role="status">
      {probe.reachable ? `HTTP ${probe.http_status}` : connectionLabels[probe.stage] ?? '连接失败'} · {probe.duration_ms} ms
    </p>}
    {rejected && <p className="sub">公网入口返回错误。请重新验证 HTTPS，成功后可继续导出。</p>}
    {selected && <div className="actions">
      <span>当前导出地址 · {selected.hostname}</span>
      <button className="secondary-button" disabled={busy} onClick={() => onSelect(undefined)}>改用 workers.dev</button>
    </div>}
    {error && <p className="probe-result" role="status">{error}</p>}
  </details>;
}
