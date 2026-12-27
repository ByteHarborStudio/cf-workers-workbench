import {useState} from 'react';
import {ActionGate} from './actionGate';
import type {DomainTarget} from './CustomDomainPane';

type Step = {status: string; duration_ms: number; http_status?: number};
type Path = {tcp?: Step; tls?: Step; websocket?: Step};
type Report = {
  host: string;
  dns: Step;
  lines: {ip: string; vless: Path; trojan: Path}[];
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

function stepText(step?: Step) {
  if (!step) return '未执行';
  const elapsed = step.duration_ms === 0 ? '< 1 ms' : `${step.duration_ms} ms`;
  const status = step.http_status && step.status !== 'invalid_upgrade'
    ? `HTTP ${step.http_status}`
    : labels[step.status] ?? '失败';
  return `${status} · ${elapsed}`;
}

function PathSteps({path}: {path: Path}) {
  return <>{[path.tcp, path.tls, path.websocket].map((step, index) =>
    <td key={index} data-status={step?.status}>{stepText(step)}</td>,
  )}</>;
}

type Props = {draftId: string; revision: number; gate: ActionGate; busy: boolean; target?: DomainTarget};
type Backend = {
  DiagnoseNodeLines(draftId: string, revision: number): Promise<Report>;
  DiagnoseDomainLines(draftId: string, revision: number, target: DomainTarget): Promise<Report>;
};

export default function NodeLineCheck({draftId, revision, gate, busy, target}: Props) {
  const [report, setReport] = useState<Report | null>(null);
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

  return <div className="result line-check">
    <div className="line-check-heading">
      <h3>线路检测</h3>
      <button className="secondary-button" disabled={busy} onClick={() => void check()}>检测节点线路</button>
    </div>
    {running && <p role="status">正在解析域名并测试本机直连…</p>}
    {error && <p className="probe-result" role="status">{error}</p>}
    {report && <>
      <p className="probe-result" role="status" data-passed={report.dns.status === 'passed'}>
        DNS · {stepText(report.dns)}{report.lines.length > 0 && ` · 已检测 ${report.lines.length} 个 IP`}
      </p>
      {report.lines.length > 0 && <div className="line-check-scroll">
        <table className="line-check-table" aria-label="线路检测结果">
          <thead><tr><th scope="col">解析到的 IP</th><th scope="col">协议</th><th scope="col">TCP</th><th scope="col">TLS</th><th scope="col">WebSocket</th></tr></thead>
          {report.lines.map(line => <tbody key={line.ip}>
            <tr><th scope="rowgroup" rowSpan={2}>{line.ip}</th><th scope="row">VLESS</th><PathSteps path={line.vless} /></tr>
            <tr><th scope="row">Trojan</th><PathSteps path={line.trojan} /></tr>
          </tbody>)}
        </table>
      </div>}
      {report.remaining > 0 && <p>还有 {report.remaining} 个 DNS 地址未检测。</p>}
      {report.lines.length > 0 && <p>双协议握手通过的线路按本次耗时排列。实际节点连通需在客户端发起请求验证。</p>}
    </>}
  </div>;
}
