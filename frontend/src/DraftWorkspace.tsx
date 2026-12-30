import {useEffect,useRef,useState} from 'react';
import {createPortal} from 'react-dom';
import PublishPane from './PublishPane';
import NodeConfigPane from './NodeConfigPane';
import RegionalBatchPane from './RegionalBatchPane';
import type {DomainTarget} from './CustomDomainPane';
import {ActionGate} from './actionGate';
import {desktopRuntime} from './desktopRuntime';

type Draft={id:string;name:string;source:string;compatibility_date:string;revision:number;sha256:string;updated:string};
type Summary=Omit<Draft,'source'>&{is_node:boolean;worker?:string};
type Preview={http_status:number;body:string;duration_ms:number;truncated:boolean;runtime:string};
type Plan={draft_id:string;revision:number;name:string;account:string;source_sha256:string;source_bytes:number;compatibility_date:string;operation:string;deployment:{id:string;versions:{id:string;percentage:number|null}[]}|null;listing_complete:boolean;can_execute:boolean;blockers:string[];expires:string;digest:string};
type API={ListDrafts():Promise<Summary[]>;GetDraft(id:string):Promise<Draft>;SaveDraft(d:Draft):Promise<Draft>;ImportWorker():Promise<string>;ChooseWorkerd():Promise<string>;PreviewDraft(id:string,revision:number,path:string,confirmed:boolean):Promise<Preview>;PlanDraft(id:string,revision:number):Promise<Plan>;
  NewNodeDraft():Promise<{draft:Draft;key:string}>;
  PrepareNativeProbeUpdate(id:string,revision:number,key:string):Promise<Draft>;
  ListNodeDrafts():Promise<{active:Summary[];removed:Summary[]}>;
  RemoveNodeDraft(id:string,revision:number):Promise<void>;
  RestoreNodeDraft(id:string):Promise<void>;
  ExportNodeLink(id:string,revision:number,key:string,protocol:string):Promise<string>;
  ExportNodeLinks(id:string,revision:number,key:string,target:DomainTarget):Promise<string[]>;
  ExportDomainNodeLink(id:string,revision:number,key:string,protocol:string,target:DomainTarget):Promise<string>;
  SaveDomainNodeConfig(id:string,revision:number,key:string,format:string,target:DomainTarget):Promise<boolean>;
  SaveClashConfig(id:string,revision:number,key:string):Promise<boolean>;
  SaveSingBoxConfig(id:string,revision:number,key:string,protocol:string):Promise<boolean>;
};
function backend():API{const a=(window as unknown as {go?:{main?:{App?:API}}}).go?.main?.App;if(!a)throw new Error('桌面后端尚未就绪');return a}
function fresh():Draft{return {id:'',name:'hello-worker',source:"export default {\n  async fetch(request) {\n    return new Response('Hello from Workers!', {\n      headers: { 'Content-Type': 'text/plain; charset=utf-8' },\n    });\n  },\n};\n",compatibility_date:new Date().toISOString().slice(0,10),revision:0,sha256:'',updated:''}}
function nodeLabel(draft:Summary){
  return `${draft.name} · 第 ${draft.revision} 版 · ${draft.worker??`草稿 ${draft.id.slice(0,8)}`}`;
}

type Props={active:boolean;nodeMode?:boolean;accountId:string;accountName:string;openAccount:()=>void;gate:ActionGate;busy:boolean;onAddToSubscription?:(links:string[])=>void;openSubscriptions?:()=>void;projectListTarget?:HTMLDivElement|null;openNodeWorkspace?:()=>void};

export default function DraftWorkspace({active,nodeMode=false,accountId,accountName,openAccount,gate,busy,onAddToSubscription,openSubscriptions,projectListTarget,openNodeWorkspace}:Props){
const [draft,setDraft]=useState<Draft>(fresh),[list,setList]=useState<Summary[]>([]),[chosen,setChosen]=useState(''),[dirty,setDirty]=useState(false),[message,setMessage]=useState('新建或打开本地 Worker 草稿。'),[runtimePath,setRuntimePath]=useState(''),[confirmed,setConfirmed]=useState(false),[preview,setPreview]=useState<Preview|null>(null),[plan,setPlan]=useState<Plan|null>(null);
const accountRef=useRef(accountId);accountRef.current=accountId;
const editable=!busy,saved=!!draft.id&&!dirty;
const [nodeKey,setNodeKey]=useState('');
const [isNode,setIsNode]=useState(false);
const [removed,setRemoved]=useState<Summary[]>([]);
const [removal,setRemoval]=useState<Summary|null>(null);
const nodeAccount=nodeMode?accountId:'';
const selectedNode=nodeMode?list.find(item=>item.id===chosen):undefined;
async function run(fn:()=>Promise<void>){const release=gate.acquire();if(!release)return;try{await fn()}catch(e){setMessage(typeof e==='string'?e:e instanceof Error?e.message:'操作失败')}finally{release()}}
async function refresh(){
  if(nodeMode){
    const nodes=await backend().ListNodeDrafts();
    setList(nodes.active);
    setRemoved(nodes.removed);
  }else setList(await backend().ListDrafts());
}
useEffect(()=>{if(active)void run(refresh)},[active,nodeAccount]);
useEffect(()=>{setPlan(null)},[accountId]);
function resetResults(){setPreview(null);setPlan(null);setConfirmed(false)}
function edit<K extends 'name'|'source'|'compatibility_date'>(key:K,value:Draft[K],fromImport=false){if(gate.busy&&!fromImport)return;setDraft(d=>({...d,[key]:value}));setDirty(true);resetResults()}
function loaded(d:Draft){
  if(d.id!==draft.id)setNodeKey('');
  const node=d.source.startsWith('// CF Workers Workbench node v1\n');
  setIsNode(node);
  setDraft(d);
  setChosen(d.id);
  setDirty(false);
  setRemoval(null);
  if(d.id){
    const {source: _source,...summary}=d;
    setList(items=>items.map(item=>item.id===summary.id?{...item,...summary,is_node:node}:item));
  }
  resetResults();
}
async function removeNode(target:Summary){
  await backend().RemoveNodeDraft(target.id,target.revision);
  setList(items=>items.filter(item=>item.id!==target.id));
  setRemoved(items=>[target,...items]);
  setRemoval(null);
  if(draft.id===target.id)loaded(fresh());
  else setChosen(draft.id);
  setMessage('本地节点已移到「已删除节点」。');
}
function openNode(id:string){
  openNodeWorkspace?.();
  void run(async()=>{
    loaded(await backend().GetDraft(id));
    setMessage('节点草稿已打开。');
  });
}
const projectList = projectListTarget && createPortal(<div className="worker-project-list">
  {list.filter(item=>item.is_node).map(item=><div className="worker-index-row" key={item.id}>
    <button type="button" className="secondary-button index-item" disabled={busy||dirty} onClick={()=>openNode(item.id)}
      aria-current={draft.id===item.id?'page':undefined}>
      {item.name}<small className="sub">{item.worker?'Workers 节点':'Workers 草稿'} · 第 {item.revision} 版</small>
    </button>
    <details>
      <summary aria-label={`${item.name}的更多操作`}>⋯</summary>
      <button type="button" className="secondary-button" disabled={busy||dirty} onClick={event=>{
        const menu=event.currentTarget.closest('details');
        if(menu)menu.open=false;
        openNodeWorkspace?.();
        setRemoval(item);
      }}>删除本地节点</button>
    </details>
  </div>)}
</div>,projectListTarget);
const editor=<>
  <div className="draft-fields"><label>Worker 名称<input value={draft.name} disabled={!editable} onChange={e=>edit('name',e.target.value)} /></label><label>兼容日期<input type="date" value={draft.compatibility_date} disabled={!editable} onChange={e=>edit('compatibility_date',e.target.value)} /></label></div>
  <label>入口源码（worker.js）<textarea className="source-editor" spellCheck={false} value={draft.source} disabled={!editable} onChange={e=>edit('source',e.target.value)} /></label>
  <div className="actions"><button disabled={busy} onClick={()=>run(async()=>{const code=await backend().ImportWorker();if(code){edit('source',code,true);setMessage('文件已导入，请保存草稿。')}})}>导入 JS</button><button disabled={busy||!dirty&&!!draft.id} onClick={()=>run(async()=>{loaded(await backend().SaveDraft(draft));await refresh();setMessage('草稿已保存到本机。')})}>保存草稿</button>{dirty&&<button disabled={busy} onClick={()=>run(async()=>{loaded(draft.id?await backend().GetDraft(draft.id):fresh());setMessage('已放弃未保存修改。')})}>放弃未保存修改</button>}</div>
  <small>{draft.id?`本地版本 ${draft.revision}${dirty?' · 有未保存修改':''}`:'新草稿 · 尚未保存'}。源码保存在本机，不要将 API Token 或生产密钥写进源码。</small>
</>;
const messageBox=<p role="status" className="status">{busy?'处理中…':message}</p>;
function renderPublishPane(){return <PublishPane key={draft.id} draftId={draft.id} revision={draft.revision} saved={saved} accountId={accountId} gate={gate} busy={busy}
  nodeWorkflow={isNode?{sourceHash:draft.sha256,accountName,openAccount,openSubscriptions,toolbar:nodeMode?draftToolbar:undefined,
    probeUpdate:saved&&!draft.source.includes('\n// Workers Workbench native probe v1\n')&&<details className="deployment-details">
      <summary>为旧节点添加测速模块</summary>
      <label>原节点 UUID<input type="password" value={nodeKey} disabled={busy} autoComplete="off" onChange={e=>setNodeKey(e.target.value)}/></label>
      <button disabled={busy||!nodeKey.trim()} onClick={()=>run(async()=>{
        loaded(await backend().PrepareNativeProbeUpdate(draft.id,draft.revision,nodeKey));
        setMessage('测速模块已写入本地草稿。生成更新计划并发布后可测速。');
      })}>保存测速更新草稿</button>
    </details>,
    regionalConfig:target=>onAddToSubscription&&<RegionalBatchPane draftId={draft.id} revision={draft.revision}
      nodeKey={nodeKey} onKeyChange={setNodeKey} gate={gate} busy={busy} target={target} publishedDrafts={list}
      onPublish={links=>{
        onAddToSubscription(links);
        openSubscriptions?.();
      }}/>,
    clientConfig:(reason,target)=><NodeConfigPane key={draft.id} nodeKey={nodeKey} onKeyChange={setNodeKey} blockedReason={reason} busy={busy}
    onCopyKey={()=>run(async()=>{
      if(!await desktopRuntime()?.ClipboardSetText(nodeKey.trim()))throw new Error('无法写入剪贴板');
      setMessage('已复制节点 UUID。');
    })}
    onCopyLink={protocol=>run(async()=>{
      const link=await (target?backend().ExportDomainNodeLink(draft.id,draft.revision,nodeKey,protocol,target):backend().ExportNodeLink(draft.id,draft.revision,nodeKey,protocol));
      if(!await desktopRuntime()?.ClipboardSetText(link))throw new Error('无法写入剪贴板');
      setMessage(`已复制 ${protocol==='vless'?'VLESS':'Trojan'} 链接，可导入 v2rayN。`);
    })}
    onAddToSubscription={onAddToSubscription && (protocol=>run(async()=>{
      const link=await (target?backend().ExportDomainNodeLink(draft.id,draft.revision,nodeKey,protocol,target):backend().ExportNodeLink(draft.id,draft.revision,nodeKey,protocol));
      onAddToSubscription([link]);
      setMessage('节点链接已加入草稿。打开左侧“节点订阅”可预览并发布。');
    }))}
    onAddBoth={onAddToSubscription && (()=>run(async()=>{
      const links=await backend().ExportNodeLinks(draft.id,draft.revision,nodeKey,target??{zone:'',hostname:''});
      onAddToSubscription(links);
      setMessage('VLESS 和 Trojan 已汇总到订阅草稿。');
    }))}
    onSaveClash={()=>run(async()=>{
      const saved=await (target?backend().SaveDomainNodeConfig(draft.id,draft.revision,nodeKey,'mihomo',target):backend().SaveClashConfig(draft.id,draft.revision,nodeKey));
      if(saved)setMessage('已保存 Clash Meta / Mihomo YAML。');
    })}
    onSaveSingBox={protocol=>run(async()=>{
      const saved=await (target?backend().SaveDomainNodeConfig(draft.id,draft.revision,nodeKey,'sing-box-'+protocol,target):backend().SaveSingBoxConfig(draft.id,draft.revision,nodeKey,protocol));
      if(saved)setMessage(`已保存 sing-box ${protocol==='vless'?'VLESS':'Trojan'} JSON。`);
    })}
  />}:undefined} />;}
const draftToolbar=
<section className={nodeMode?'workspace-picker':undefined}><div className="actions draft-toolbar">
  {(!nodeMode||!projectListTarget)&&<><select aria-label={nodeMode?'打开节点草稿':'打开本地草稿'} value={chosen} disabled={busy||dirty} onChange={e=>{setChosen(e.target.value);setRemoval(null)}}>
    <option value="">{nodeMode?'选择已保存的节点':'选择已保存草稿'}</option>
    {list.filter(item=>item.is_node===nodeMode).map(d=><option key={d.id} value={d.id}>{nodeMode?nodeLabel(d):`${d.name} · 第 ${d.revision} 版`}</option>)}
  </select>
  <button className="secondary-button" disabled={busy||dirty||!chosen} onClick={()=>run(async()=>{loaded(await backend().GetDraft(chosen));setMessage(nodeMode?'节点草稿已打开。':'本地草稿已打开。')})}>打开</button>
  {nodeMode&&<button className="secondary-button remove-node" disabled={busy||dirty||!selectedNode}
    onClick={()=>{if(selectedNode)setRemoval(selectedNode)}}>删除本地节点</button>}</>}
  {!nodeMode&&<button disabled={busy||dirty} onClick={()=>{loaded(fresh());setMessage('新项目尚未保存。')}}>新建</button>}
  {nodeMode&&
  <button disabled={busy||dirty} onClick={()=>run(async()=>{
    const node=await backend().NewNodeDraft();
    loaded(node.draft);
    setNodeKey(node.key);
    setMessage('节点草稿已保存。复制并妥善保存本次生成的节点 UUID。');
    await refresh();
  })}>新建 Workers 节点</button>}
</div>
{removal&&nodeMode&&<div className="result node-removal" role="region" aria-label="确认删除本地节点">
  <h3>删除选中的本地节点？</h3>
  <p><strong>{nodeLabel(removal)}</strong></p>
  <p>草稿会移到「已删除节点」，可以恢复。云端 Worker 和域名绑定继续运行。</p>
  <div className="actions">
    <button className="confirm-removal" disabled={busy||dirty} onClick={()=>void run(()=>removeNode(removal))}>确认删除本地节点</button>
    <button className="secondary-button" disabled={busy} onClick={()=>setRemoval(null)}>取消</button>
  </div>
</div>}
{nodeMode&&removed.length>0&&<details className="removed-nodes">
  <summary>已删除节点（{removed.length}）</summary>
  {removed.map(item=><div className="item" key={item.id}>
    <div>{nodeLabel(item)}</div>
    <button className="secondary-button" disabled={busy} onClick={()=>void run(async()=>{
      await backend().RestoreNodeDraft(item.id);
      setRemoved(items=>items.filter(row=>row.id!==item.id));
      setMessage('节点已恢复到项目列表。');
      await refresh();
    })}>恢复</button>
  </div>)}
</details>}
{!isNode&&(!nodeMode||draft.id)&&editor}
</section>;
const tools=<>
<section><h2>本地预览</h2><p>通过官方 workerd 执行已保存的单模块源码，并显示一次真实 GET / 响应；无需 Cloudflare 账户，不提供云端绑定。</p>
<label>workerd 路径<input value={runtimePath} disabled={busy} onChange={e=>{setRuntimePath(e.target.value);setPreview(null)}} placeholder="留空则从 PATH 查找"/></label>
<div className="actions"><button disabled={busy} onClick={()=>run(async()=>{const path=await backend().ChooseWorkerd();if(path){setRuntimePath(path);setPreview(null)}})}>选择运行器</button></div>
<label className="confirm-label"><input type="checkbox" checked={confirmed} disabled={busy||!saved} onChange={e=>setConfirmed(e.target.checked)}/>我确认执行此源码；代码自身可能发出网络请求。</label>
<button disabled={busy||!saved||!confirmed} onClick={()=>run(async()=>{setPreview(null);setConfirmed(false);const r=await backend().PreviewDraft(draft.id,draft.revision,runtimePath.trim(),true);setPreview(r);setMessage('已收到真实本地 HTTP 响应。')})}>运行本地预览</button>
{preview&&<div className="result"><strong>HTTP {preview.http_status} · {preview.duration_ms} ms</strong><pre className="response-body">{preview.body}{preview.truncated?'\n…（响应截断）':''}</pre><small>这是本地响应，不代表云端部署成功。</small></div>}
</section>
<section><h2>云端发布计划</h2><p>读取当前账户及目标 Worker 的实际状态，核对草稿版本和发布条件。隔离发布请使用独立的节点部署或隔离发布区域。</p><button disabled={busy||!saved||!accountId} onClick={()=>run(async()=>{setPlan(null);const p=await backend().PlanDraft(draft.id,draft.revision);if(p.account!==accountRef.current)throw new Error('目标账户已改变，请重新预检');setPlan(p);setMessage('已生成只读发布计划。')})}>生成发布计划</button>{!accountId&&<small className="sub">请先进入账号授权，选择目标账户。</small>}
{plan&&<div className="result"><dl className="details"><dt>发布目标</dt><dd>{plan.name}</dd><dt>账户 ID</dt><dd>{plan.account}</dd><dt>操作</dt><dd>{plan.operation==='create'?'新建':plan.operation==='update'?'更新':'目标状态未知'}</dd><dt>本地版本</dt><dd>{plan.revision} · {plan.source_bytes} 字节</dd><dt>源码 SHA256</dt><dd>{plan.source_sha256}</dd><dt>当前部署</dt><dd>{plan.deployment?.id??'无或未确认'}</dd><dt>有效期</dt><dd>{new Date(plan.expires).toLocaleString()}</dd></dl>{plan.deployment?.versions.map(v=><p key={v.id}>版本 {v.id} · {v.percentage??'未知'}%</p>)}<strong>发布条件尚未满足</strong><ul>{plan.blockers.map((b,i)=><li key={i}>{b}</li>)}</ul></div>}
</section>
</>;
return <>{projectList}<div key={nodeMode?draft.id||'node-empty':'local-drafts'}>{(!nodeMode||!isNode)&&<div className="page-intro"><h1>{nodeMode?'Workers 节点':'本地项目'}</h1>
{nodeMode&&<p>{draft.id?`当前草稿 · ${draft.name} · 第 ${draft.revision} 版`:'打开已保存的节点，或新建节点开始部署。'}</p>}</div>
}
{(!nodeMode||!isNode)&&draftToolbar}
{nodeMode&&!draft.id?<>{!accountId&&<section className="node-empty"><h2>连接 Cloudflare 账户</h2><p>连接后可以生成部署计划、查看公网入口和导出配置。</p><button className="secondary-button" disabled={busy} onClick={openAccount}>前往账号授权</button></section>}{(busy||message!=='新建或打开本地 Worker 草稿。')&&messageBox}</>:isNode?<>{renderPublishPane()}{messageBox}<details key={draft.id} className="node-advanced">
  <summary>高级工具 · 源码、本地预览与部署预检{dirty?' · 有未保存修改':''}</summary>
  <section><h2>Worker 源码与兼容日期</h2>{editor}</section>
  {tools}
</details></>:<>{tools}{renderPublishPane()}{messageBox}</>}
</div></>;
}
