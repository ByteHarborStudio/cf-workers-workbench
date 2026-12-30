import {useEffect, useRef, useState} from 'react';
import {ActionGate} from './actionGate';
import CloudSubscriptionPane from './CloudSubscriptionPane';
import {desktopRuntime} from './desktopRuntime';
import SubscriptionAddresses, {type AddressSet} from './SubscriptionAddresses';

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
type State = AddressSet & {
  count: number;
  version: number;
  previous_version: number;
};
type API = {
  SubscriptionStatus(): Promise<State>;
  LoadSubscriptionDraft(version: number): Promise<string>;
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

export type DraftRequest = {preview: boolean};
type Props = {input: string; onInput: (value: string) => void; gate: ActionGate; busy: boolean; active: boolean;
  accountName: string; accountRevision: number; openAccount: () => void; openDraftRequest?: DraftRequest};

export default function SubscriptionWorkspace({input, onInput, gate, busy, active, accountName, accountRevision, openAccount, openDraftRequest}: Props) {
  const [checked, setChecked] = useState<{input: string; preview: Preview} | null>(null);
  const [state, setState] = useState<State | null>(null);
  const [message, setMessage] = useState('');
  const [editorOpen, setEditorOpen] = useState(false);
  const [sourceOpen, setSourceOpen] = useState(false);
  const handledDraft = useRef<DraftRequest | undefined>(undefined);
  const preview = checked?.input === input ? checked.preview : null;
  const unsupported = preview?.unsupported_lines ?? [];

  async function readLocal() {
    const current = await backend().SubscriptionStatus();
    setState(current.version ? current : null);
    setChecked(null);
  }

  async function inspectDraft(draft: string) {
    setChecked(null);
    const next = await backend().InspectSubscription(draft);
    setChecked({input: draft, preview: next});
    setSourceOpen(false);
  }

  useEffect(() => {
    if (!active) return;
    const requested = handledDraft.current !== openDraftRequest ? openDraftRequest : undefined;
    void run(async () => {
      if (requested) {
        handledDraft.current = requested;
        setEditorOpen(true);
      }
      await readLocal();
      if (requested?.preview && input.trim()) await inspectDraft(input);
    });
  }, [active, openDraftRequest]);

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

  function copyAddress(url: string, client: string) {
    void run(async () => {
      if (!await desktopRuntime()?.ClipboardSetText(url)) throw new Error('无法写入剪贴板');
      setMessage(`已复制 ${client} 订阅地址。`);
    });
  }

  return <>
    <div className="page-intro">
      <h1>节点订阅</h1>
    </div>
    <section hidden={!!state && !editorOpen}>
      <h2>{preview ? '确认订阅变更' : '订阅草稿'}</h2>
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
          setEditorOpen(false);
          setMessage(`第 ${published.version} 版已发布，可在客户端刷新。`);
        })}>{unsupported.length ? '仅发布 v2rayN' : '发布到本机'}</button>
        {!sourceOpen && <button className="secondary-button" disabled={busy} onClick={() => setSourceOpen(true)}>编辑节点链接</button>}
      </div>}
      <div hidden={!!preview && !sourceOpen}>
        <label htmlFor="subscription-input">每行一条 VLESS 或 Trojan 链接</label>
        <textarea id="subscription-input" className="source-editor subscription-editor" value={input}
          disabled={busy} spellCheck={false} autoComplete="off" onChange={e => {
            setChecked(null);
            setMessage('');
            onInput(e.target.value);
          }} />
        <div className="actions">
          {state && !input.trim() && <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
            onInput(await backend().LoadSubscriptionDraft(state.version));
            setChecked(null);
          })}>载入当前本机版本到草稿</button>}
          <button disabled={busy || !input.trim()} onClick={() => void run(() => inspectDraft(input))}>预览订阅变更</button>
        </div>
      </div>
      {state && <div className="actions"><button className="secondary-button" disabled={busy}
        onClick={() => setEditorOpen(false)}>收起草稿</button></div>}
    </section>
    <div className="subscription-pair">
      <CloudSubscriptionPane key={accountRevision} active={active} busy={busy} localVersion={state?.version ?? 0}
        accountName={accountName} openAccount={openAccount} run={run} tell={setMessage} onCopy={copyAddress}/>
      <section>
        <h2>本机订阅</h2>
        {state && <>
          <p>第 {state.version} 版 · {state.count} 条节点</p>
          <details className="workflow-details">
            <summary>仅本机使用</summary>
            <SubscriptionAddresses addresses={state} busy={busy} onCopy={copyAddress}/>
            <p><small>本机地址需要工作台保持打开。</small></p>
          </details>
        </>}
        {state && !editorOpen && <button className="secondary-button" disabled={busy} onClick={() => setEditorOpen(true)}>编辑订阅草稿</button>}
        <details className="workflow-details">
          <summary>本机版本管理</summary>
          <div className="actions">
            <button className="secondary-button" disabled={busy} onClick={() => void run(readLocal)}>读取本机状态</button>
            {state && state.previous_version > 0 && <button className="secondary-button" disabled={busy} onClick={() => void run(async () => {
              const restored = await backend().RollbackSubscription();
              setState(restored);
              setChecked(null);
              setMessage(`已恢复第 ${restored.version} 版。请在客户端刷新订阅。`);
            })}>恢复第 {state.previous_version} 版</button>}
          </div>
        </details>
      </section>
    </div>
    {(busy || message) && <p className="status" role="status">{busy ? '处理中…' : message}</p>}
  </>;
}
