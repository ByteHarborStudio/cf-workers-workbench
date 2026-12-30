import {useState} from 'react';

type Target = {position: number; label: string; endpoint: string; protocol: string};
type Sample = {start_ms: number; duration_ms: number; bytes: number};
type DownloadRecord = Target & {
  id: number;
  version: number;
  source: string;
  started_at: number;
  outcome: string;
  http_status: number;
  bytes: number;
  duration_ms: number;
  average_bytes_per_second: number;
  samples: Sample[];
};
export type DownloadState = {running: boolean; can_cancel: boolean; notice: string; targets: Target[]; history: DownloadRecord[]};

const outcomes: Record<string, string> = {
  time_limit: '已测满 30 秒', byte_limit: '已达到 128 MiB 上限', file_end: '测试文件已读完',
  stalled: '连续 5 秒无数据', disconnected: '下载中途断流', canceled: '已停止测速',
  node_dns: '节点域名解析失败', node_address: '节点无公网地址', node_tcp: '节点 TCP 连接失败',
  node_tls: '节点 TLS 握手失败', node_websocket: '节点 WebSocket 连接失败', relay: '无法通过节点连接下载源',
  source_dns: '下载源域名解析失败', source_address: '下载源无公网地址', source_http: '下载源返回非下载响应',
  source_response: '下载源未返回有效响应', source_type: '下载源未返回可测速的文件流',
};

const bytesPerMiB = 1024 * 1024;
const speed = (bytesPerSecond: number) => `${(bytesPerSecond / bytesPerMiB).toFixed(2)} MiB/s`;
const sampleRate = (sample: Sample) => sample.bytes * 1000 / Math.max(1, sample.duration_ms);
const seconds = (milliseconds: number) => (milliseconds / 1000).toFixed(1);

function lineName(line: Target) {
  return line.label ? `${line.label} · ${line.endpoint} · ${line.protocol}` : `${line.endpoint} · ${line.protocol}`;
}

type Props = {
  state?: DownloadState;
  busy: boolean;
  rechecking: boolean;
  start: (position: number, source: string) => void;
  cancel: () => void;
};

export default function SustainedDownloadPane({state, busy, rechecking, start, cancel}: Props) {
  const [source, setSource] = useState('');
  const [position, setPosition] = useState<number | null>(null);
  const [recordID, setRecordID] = useState<number | null>(null);
  const targets = state?.targets ?? [];
  const selected = targets.find(target => target.position === position) ?? targets[0];
  const history = state?.history ?? [];
  const chosen = history.find(record => record.id === recordID);
  const record = chosen ?? history[0];
  const peak = Math.max(1, ...(record?.samples.map(sampleRate) ?? []));

  return <section>
    <h2>持续下载测速</h2>
    <p>通过所选节点读取 HTTPS 测试文件。单次最多 30 秒或 128 MiB，每 5 秒记录一段速度。</p>
    <div className="domain-fields">
      <div>
        <label htmlFor="download-node">测速线路</label>
        <select id="download-node" disabled={busy || state?.running || !targets.length} value={selected?.position ?? ''}
          onChange={event => setPosition(Number(event.target.value))}>
          {!targets.length && <option value="">暂无可测速线路</option>}
          {targets.map(target => <option key={target.position} value={target.position}>{lineName(target)}</option>)}
        </select>
      </div>
      <div>
        <label htmlFor="download-source">HTTPS 下载地址</label>
        <input id="download-source" type="url" disabled={busy || state?.running} value={source}
          onChange={event => setSource(event.target.value)} placeholder="https://example.com/test-file.bin" spellCheck={false} autoComplete="off"/>
      </div>
    </div>
    <div className="actions">
      <button disabled={busy || state?.running || rechecking || !selected || !source.trim()} onClick={() => {
        if (selected) {setRecordID(null); start(selected.position, source);}
      }}>开始持续测速</button>
      {state?.running && <button className="secondary-button" disabled={busy || !state.can_cancel} onClick={cancel}>停止测速</button>}
    </div>
    {state?.running && <p role="status">正在通过节点下载测试数据。</p>}
    {state?.notice && <p role="status">{state.notice}</p>}
    {record && <>
      <label htmlFor="download-history">下载测速记录</label>
      <select id="download-history" value={chosen ? String(chosen.id) : ''} onChange={event => setRecordID(Number(event.target.value) || null)}>
        <option value="">最近一次</option>
        {history.map(item => <option key={item.id} value={item.id}>
          {new Date(item.started_at).toLocaleString()} · {lineName(item)}
        </option>)}
      </select>
      <p>第 {record.version} 版 · {lineName(record)} · {record.source}</p>
      <dl className="workflow-status">
        <div><dt>结果</dt><dd>{outcomes[record.outcome] ?? '测速未完成'}{record.outcome === 'source_http' && ` · HTTP ${record.http_status}`}</dd></div>
        <div><dt>平均速度</dt><dd>{record.bytes > 0 ? speed(record.average_bytes_per_second) : '—'}</dd></div>
        <div><dt>已读取</dt><dd>{(record.bytes / bytesPerMiB).toFixed(2)} MiB</dd></div>
        <div><dt>取样用时</dt><dd>{seconds(record.duration_ms)} 秒</dd></div>
      </dl>
      {record.samples.length > 0 && <div className="line-check-scroll">
        <table className="line-check-table">
          <thead><tr><th scope="col">分段时间</th><th scope="col">分段速度</th><th scope="col">波动对比</th></tr></thead>
          <tbody>{record.samples.map(sample => <tr key={sample.start_ms}>
            <th scope="row">{seconds(sample.start_ms)}–{seconds(sample.start_ms + sample.duration_ms)} 秒</th>
            <td>{speed(sampleRate(sample))}</td>
            <td><meter aria-label={`${seconds(sample.start_ms)} 秒起的分段速度`} min={0} max={peak} value={sampleRate(sample)}/></td>
          </tr>)}</tbody>
        </table>
      </div>}
    </>}
  </section>;
}
