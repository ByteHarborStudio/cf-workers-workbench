import {useState} from 'react';
import {ActionGate} from './actionGate';
import type {DomainTarget} from './CustomDomainPane';

type Step = {status: string; duration_ms: number; http_status?: number};
type Path = {tcp?: Step; tls?: Step; websocket?: Step};
type Line = {ip: string; vless: Path; trojan: Path};
type Report = {
  host: string;
  dns: Step;
  lines: Line[];
  remaining: number;
};

const labels: Record<string, string> = {
  passed: '通过',
  failed: '失败',
  timeout: '超时',
  cancelled: '已取消',
  certificate: '证书验证失败',
  http_rejected: '服务端拒绝握手',
  invalid_upgrade: '握手响应无效',
  no_public_ip: '未解析到公网 IP',
};
const stages = [
  {id: 'tcp', label: 'TCP'},
  {id: 'tls', label: 'TLS'},
  {id: 'websocket', label: 'WebSocket'},
] as const;

function stepText(step?: Step) {
  if (!step) return '未执行';
  const elapsed = step.duration_ms === 0 ? '< 1 ms' : `${step.duration_ms} ms`;
  const status = step.http_status && step.status !== 'invalid_upgrade'
    ? `HTTP ${step.http_status}`
    : labels[step.status] ?? '失败';
  return `${status} · ${elapsed}`;
}

function StageSummary({first, second}: {first?: Step; second?: Step}) {
  const passed = Number(first?.status === 'passed') + Number(second?.status === 'passed');
  const status = passed === 2 ? 'passed' : passed === 1 ? 'partial' : first || second ? 'failed' : undefined;
  const summary = passed === 2 ? '通过' : passed === 1 ? '部分通过' : first || second ? '未通过' : '未执行';
  return <td data-status={status}>{summary}</td>;
}

function ProtocolDetails({name, path}: {name: string; path: Path}) {
  return <div className="line-protocol">
    <h4>{name}</h4>
    <dl>{stages.map(({id, label}) => <div key={id}>
      <dt>{label}</dt>
      <dd data-status={path[id]?.status}>{stepText(path[id])}</dd>
    </div>)}</dl>
  </div>;
}

type Props = {draftId: string; revision: number; gate: ActionGate; busy: boolean; target?: DomainTarget; address: string};
type Backend = {
  DiagnoseNodeLines(draftId: string, revision: number): Promise<Report>;
  DiagnoseDomainLines(draftId: string, revision: number, target: DomainTarget): Promise<Report>;
};

export default function NodeLineCheck({draftId, revision, gate, busy, target, address}: Props) {
  const [report, setReport] = useState<Report | null>(null);
  const [selectedIP, setSelectedIP] = useState('');
  const [error, setError] = useState('');
  const [running, setRunning] = useState(false);

  async function check() {
    const release = gate.acquire();
    if (!release) return;
    setReport(null);
    setError('');
    setRunning(true);
    try {
      const api = (window as Window & {go?: {main?: {App?: Backend}}}).go?.main?.App;
      if (!api) throw new Error('桌面后端尚未就绪');
      setReport(await (target ? api.DiagnoseDomainLines(draftId, revision, target) : api.DiagnoseNodeLines(draftId, revision)));
    } catch (reason) {
      setError(typeof reason === 'string' ? reason : reason instanceof Error ? reason.message : '线路检测失败');
    } finally {
      setRunning(false);
      release();
    }
  }

  const selection = report?.lines.find(line => line.ip === selectedIP) ?? report?.lines[0];
  return <div className="line-check">
    <div className="line-check-heading">
      <code className="line-address" aria-label="当前检测入口">{address}</code>
      <button disabled={busy} onClick={() => void check()}>检测节点线路</button>
    </div>
    {running && <p role="status">正在解析域名并测试本机直连…</p>}
    {error && <p className="probe-result" role="status">{error}</p>}
    {report && <>
      <p className="probe-result" role="status" data-passed={report.dns.status === 'passed'}>
        DNS · {stepText(report.dns)}{report.lines.length > 0 && ` · 已检测 ${report.lines.length} 个 IP`}
      </p>
      {selection && <div className="line-layout">
        <div className="line-check-scroll">
          <table className="line-check-table" aria-label="线路检测结果">
            <thead><tr><th scope="col">IP 地址</th>{stages.map(stage => <th scope="col" key={stage.id}>{stage.label}</th>)}</tr></thead>
            <tbody>{report.lines.map(line => <tr key={line.ip} data-selected={line.ip === selection.ip}>
              <th scope="row"><button type="button" className="secondary-button line-select"
                aria-pressed={line.ip === selection.ip} onClick={() => setSelectedIP(line.ip)}>{line.ip}</button></th>
              {stages.map(({id}) => <StageSummary key={id} first={line.vless[id]} second={line.trojan[id]} />)}
            </tr>)}</tbody>
          </table>
        </div>
        <article className="line-details" aria-label="线路详情">
          <h2>线路详情</h2>
          <code className="line-address">{selection.ip}</code>
          <ProtocolDetails name="VLESS" path={selection.vless}/>
          <ProtocolDetails name="Trojan" path={selection.trojan}/>
        </article>
      </div>}
      {report.remaining > 0 && <p>还有 {report.remaining} 个 DNS 地址未检测。</p>}
      {report.lines.length > 0 && <p>双协议握手通过的线路按本次耗时排列。实际节点连通需在客户端发起请求验证。</p>}
    </>}
  </div>;
}
