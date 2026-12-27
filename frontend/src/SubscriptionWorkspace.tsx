import {useState} from 'react';
import {ActionGate} from './actionGate';
import {desktopRuntime} from './desktopRuntime';

type Node = {label: string; endpoint: string; protocol: string};
type Preview = {
  digest: string;
  count: number;
  duplicates: number;
  changed: boolean;
  added: Node[];
  removed: Node[];
  unsupported_lines: number[];
};
type State = {
  url: string;
  mihomo_url: string;
  sing_box_url: string;
  count: number;
  version: number;
  previous_version: number;
};
type API = {
  InspectSubscription(input: string): Promise<Preview>;
  PublishSubscription(input: string, digest: string): Promise<State>;
  RollbackSubscription(): Promise<State>;
};

function backend(): API {
  const api = (window as Window & {go?: {main?: {App?: API}}}).go?.main?.App;
  if (!api) throw new Error('桌面后端尚未就绪');
  return api;
}

function Changes({title, nodes}: {title: string; nodes: Node[]}) {
  if (!nodes.length) return null;
  return <div>
    <h3>{title} {nodes.length} 条</h3>
    <ul className="subscription-changes">
      {nodes.map((node, index) => <li key={index}>
        <strong>{node.label || node.endpoint}</strong>
        <span>{node.protocol}{node.label && ` · ${node.endpoint}`}</span>
      </li>)}
    </ul>
  </div>;
}

type Props = {input: string; onInput: (value: string) => void; gate: ActionGate; busy: boolean};

export default function SubscriptionWorkspace({input, onInput, gate, busy}: Props) {
  const [checked, setChecked] = useState<{input: string; preview: Preview} | null>(null);
  const [state, setState] = useState<State | null>(null);
  const [message, setMessage] = useState('');
  const preview = checked?.input === input ? checked.preview : null;
  const unsupported = preview?.unsupported_lines ?? [];
  const addresses = state ? [
    {client: 'v2rayN', url: state.url},
    {client: 'Clash Meta / Mihomo', url: state.mihomo_url},
    {client: 'sing-box', url: state.sing_box_url},
  ].filter(item => item.url) : [];

  async function run(action: () => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setMessage('');
    try {
      await action();
    } catch (error) {
      setMessage(typeof error === 'string' ? error : error instanceof Error ? error.message : '操作失败');
    } finally {
      release();
    }
  }

  return <>
    <div className="page-intro">
      <h1>节点订阅</h1>
      <p>合并多条节点链接，发布后复制对应客户端的本机订阅地址。</p>
    </div>
    <section>
      <h2>订阅草稿</h2>
      <label htmlFor="subscription-input">每行一条 VLESS 或 Trojan 链接</label>
      <textarea id="subscription-input" className="source-editor subscription-editor" value={input}
        disabled={busy} spellCheck={false} autoComplete="off" onChange={e => {
          setChecked(null);
          setMessage('');
          onInput(e.target.value);
        }} />
      <div className="actions">
        <button disabled={busy || !input.trim()} onClick={() => void run(async () => {
          setChecked(null);
          setChecked({input, preview: await backend().InspectSubscription(input)});
        })}>预览订阅变更</button>
      </div>
      {preview && <div className="result subscription-preview">
        <h2>发布后共 {preview.count} 条节点</h2>
        {preview.duplicates > 0 && <p>已去掉 {preview.duplicates} 条完全重复的链接。</p>}
        {!preview.changed && <p>草稿与当前发布的订阅相同。</p>}
        {preview.changed && !preview.added.length && !preview.removed.length && <p>本次调整节点顺序。</p>}
        <div className="subscription-diff">
          <Changes title="新增" nodes={preview.added} />
          <Changes title="移除" nodes={preview.removed} />
        </div>
        {unsupported.length > 0 && <p>
          第 {unsupported.join('、')} 行含当前无法转换的传输或参数。
          {state?.mihomo_url ? '发布此版本会暂停 Clash Meta 和 sing-box 订阅。' : '此版本可用于 v2rayN。'}
        </p>}
        <button disabled={busy || !preview.changed} onClick={() => void run(async () => {
          const published = await backend().PublishSubscription(input, preview.digest);
          setState(published);
          setChecked(null);
          setMessage(`第 ${published.version} 版已发布，可在客户端刷新。`);
        })}>{unsupported.length ? '仅发布 v2rayN' : '发布到本机'}</button>
      </div>}
    </section>
    {state && <section>
      <h2>本机订阅</h2>
      <p>第 {state.version} 版 · {state.count} 条节点</p>
      {addresses.map(({client, url}) => <div className="subscription-address" key={client}>
        <label>{client} 订阅地址<input readOnly value={url} /></label>
        <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
          if (!await desktopRuntime()?.ClipboardSetText(url)) throw new Error('无法写入剪贴板');
          setMessage(`已复制 ${client} 订阅地址。`);
        })}>复制 {client} 地址</button>
      </div>)}
      <p><small>订阅地址和版本只在本次运行期间有效。刷新时请保持工作台打开。</small></p>
      {state.previous_version > 0 && <div className="actions">
        <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
          const restored = await backend().RollbackSubscription();
          setState(restored);
          setChecked(null);
          setMessage(`已恢复第 ${restored.version} 版。请在客户端刷新订阅。`);
        })}>恢复第 {state.previous_version} 版</button>
      </div>}
    </section>}
    {message && <p className="status" role="status">{message}</p>}
  </>;
}
