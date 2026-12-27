import {useState} from 'react';

type Client = 'v2rayn' | 'mihomo' | 'sing-box';
type Protocol = 'vless' | 'trojan';

type Props = {
  nodeKey: string;
  onKeyChange: (value: string) => void;
  onCopyKey: () => void;
  onCopyLink: (protocol: Protocol) => void;
  onAddToSubscription?: (protocol: Protocol) => void;
  onSaveClash: () => void;
  onSaveSingBox: (protocol: Protocol) => void;
  blockedReason: string;
  busy: boolean;
};

export default function NodeConfigPane({nodeKey,onKeyChange,onCopyKey,onCopyLink,onAddToSubscription,onSaveClash,onSaveSingBox,blockedReason,busy}:Props) {
  const [client,setClient]=useState<Client>('v2rayn');
  const [protocol,setProtocol]=useState<Protocol>('vless');
  const hasKey=!!nodeKey.trim();
  const canExport=hasKey&&!blockedReason&&!busy;

  return <div className="result node-client">
    <div className="node-client-selects">
      <label>客户端<select value={client} disabled={busy} onChange={e=>setClient(e.target.value as Client)}>
        <option value="v2rayn">v2rayN</option>
        <option value="mihomo">Clash Meta / Mihomo</option>
        <option value="sing-box">sing-box</option>
      </select></label>
      {client!=='mihomo'&&<label>协议<select value={protocol} disabled={busy} onChange={e=>setProtocol(e.target.value as Protocol)}>
        <option value="vless">VLESS</option>
        <option value="trojan">Trojan</option>
      </select></label>}
    </div>
    <label>节点 UUID<input type="password" autoComplete="off" value={nodeKey} disabled={busy} onChange={e=>onKeyChange(e.target.value)} /></label>
    <div className="actions">
      {client==='v2rayn'&&<button disabled={!canExport} onClick={()=>onCopyLink(protocol)}>复制链接</button>}
      {client==='v2rayn'&&onAddToSubscription&&<button className="secondary-button" disabled={!canExport} onClick={()=>onAddToSubscription(protocol)}>加入订阅草稿</button>}
      {client==='mihomo'&&<button disabled={!canExport} onClick={onSaveClash}>保存 YAML</button>}
      {client==='sing-box'&&<button disabled={!canExport} onClick={()=>onSaveSingBox(protocol)}>保存 JSON</button>}
      <button className="secondary-button" disabled={busy||!hasKey} onClick={onCopyKey}>复制 UUID</button>
    </div>
    <small>{blockedReason||(!hasKey?'请粘贴该节点的 UUID。':'配置含节点凭据，请私下保存。')}</small>
    {!blockedReason&&<p>把配置导入所选客户端，再通过该节点发起一次请求，确认能收到预期响应。</p>}
  </div>;
}
