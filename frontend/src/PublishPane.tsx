import {useEffect,useRef,useState,type ReactNode} from 'react';
import {ActionGate} from './actionGate';
import {connectionLabels,publicHTTPFailure,type ConnectionCheck} from './connection';
import {desktopRuntime} from './desktopRuntime';
import NodeLineCheck from './NodeLineCheck';
import CustomDomainPane, {type DomainTarget} from './CustomDomainPane';
type Plan={id:string;account:string;draft_id:string;worker:string;operation:string;revision:number;sha256:string;compatibility_date:string;base_deployment:string;base_version:string;target:string;marker:string;expires:string;digest:string};
type Version={id:string;marker:string;sha256:string;revision:number};
type Task={operation:string;worker:string;status:string;pending:string;version:string;deployment:string;diagnostic?:string};
type State={account:string;draft_id:string;worker:string;active_deployment:string;active_version:string;versions:Version[];plan:Plan|null;task:Task|null;endpoint?:{url:string;enabled:boolean};reachability?:ConnectionCheck};
type API={PublishState(id:string):Promise<State>;CheckWorkersDev(id:string):Promise<State>;ProbeWorkersDev(id:string):Promise<State>;EnableWorkersDev(id:string,worker:string,deployment:string,version:string,confirmed:boolean):Promise<State>;PreparePublish(id:string,revision:number,operation:string,target:string):Promise<State>;ExecutePublish(id:string,revision:number,planID:string,digest:string,worker:string,accepted:boolean):Promise<State>;ReconcilePublish(id:string):Promise<State>};
function backend():API{const a=(window as unknown as {go?:{main?:{App?:API}}}).go?.main?.App;if(!a)throw new Error('桌面后端尚未就绪');return a}
const names:Record<string,string>={create:'首次创建',update:'上传并激活新版本',rollback:'回滚'};
const statuses:Record<string,string>={verified:'控制面核对通过',recovery_required:'写入结果待核对',writing:'存在未完成写入',confirmed:'已确认，尚未写入',uploaded:'已上传，尚未激活',conflict:'部署基线冲突',cancelled:'已停止，未重复写入'};
const errText=(e:unknown)=>typeof e==='string'?e:e instanceof Error?e.message:'操作失败';
const endpointKey=(key:string,s:State)=>`${key}|${s.active_version}|${s.active_deployment}|${s.endpoint?.url}`;

function publicResult(check: ConnectionCheck) {
  if (!check.reachable) return `${connectionLabels[check.stage] ?? '公网检查失败'} · ${check.duration_ms} ms`;
  const status = check.http_status;
  const outcome = status >= 200 && status < 300 ? '公网访问通过' : '公网返回非成功响应';
  return `${outcome} · HTTP ${status} · ${check.duration_ms} ms`;
}

type NodeWorkflow={sourceHash:string;accountName:string;openAccount:()=>void;openSubscriptions?:()=>void;toolbar?:ReactNode;probeUpdate?:ReactNode;clientConfig:(blockedReason:string, target?:DomainTarget)=>ReactNode;regionalConfig:(target?:DomainTarget)=>ReactNode};
type Props={draftId:string;revision:number;saved:boolean;accountId:string;gate:ActionGate;busy:boolean;nodeWorkflow?:NodeWorkflow};
const modules=[
 {id:'deployment',label:'节点部署'},
 {id:'address',label:'域名接入'},
 {id:'lines',label:'IP 优选'},
 {id:'export',label:'批量节点'},
] as const;
type NodeModule=typeof modules[number]['id'];

export default function PublishPane({draftId,revision,saved,accountId,gate,busy,nodeWorkflow}:Props){
 const [state,setState]=useState<State|null>(null),[message,setMessage]=useState(''),[acceptedDigest,setAcceptedDigest]=useState(''),[rollback,setRollback]=useState('');
 const [publicConsent,setPublicConsent]=useState(false);
 const [copyMessage,setCopyMessage]=useState('');
 const [domainChoice,setDomainChoice]=useState<{key:string; target:DomainTarget; probe?:ConnectionCheck}>();
 const [workersProbe,setWorkersProbe]=useState<{key:string; check:ConnectionCheck}>();
 const [module,setModule]=useState<NodeModule>('deployment');
 const [feedbackStep,setFeedbackStep]=useState<'deployment'|'address'>('deployment');
 const key=accountId+'|'+draftId+'|'+revision;
 const keyRef=useRef(key);keyRef.current=key;
 const running=useRef(false);
 const generation=useRef(0);
 function valid(s:State,k:string){return keyRef.current===k&&s.account===accountId&&s.draft_id===draftId}
 async function run(fn:()=>Promise<State>,step:'deployment'|'address'='deployment'){
  const release=gate.acquire();if(!release)return;running.current=true;setFeedbackStep(step);setMessage('');setAcceptedDigest('');setPublicConsent(false);setCopyMessage('');const k=key;generation.current++;
  try{
   const s=await fn();
   if(valid(s,k)){
    setState(s);
    if(s.reachability)setWorkersProbe({key:endpointKey(k,s),check:s.reachability});
   }else if(keyRef.current===k)setMessage('账户或草稿范围已改变');
  }
  catch(e){if(keyRef.current===k){setMessage(errText(e));try{const s=await backend().PublishState(draftId);if(valid(s,k))setState(s)}catch{}}}
  finally{running.current=false;release()}
 }
 useEffect(()=>{const request=++generation.current;setState(null);setAcceptedDigest('');setPublicConsent(false);setCopyMessage('');setRollback('');setMessage('');if(accountId&&draftId){const k=key;void Promise.resolve().then(()=>backend().PublishState(draftId)).then(s=>{if(generation.current===request&&valid(s,k)&&!running.current)setState(s)}).catch(e=>{if(generation.current===request&&keyRef.current===k)setMessage(errText(e))})}},[key,saved]);
 const scoped=state?.account===accountId&&state?.draft_id===draftId?state:null;
 const task=scoped?.task,currentPlan=scoped?.plan?.revision===revision&&saved?scoped.plan:null;
 const accepted=!!currentPlan&&acceptedDigest===currentPlan.digest;
 const pending=!!task&&!['verified','cancelled','conflict'].includes(task.status);
 const canPlan=!!saved&&!!accountId&&!!scoped&&!pending&&!busy;
 const oldVersions=(scoped?.versions??[]).filter(v=>v.id!==scoped?.active_version);
 const endpoint=scoped?.endpoint;
 async function copyAddress(address:string){
  try{
   const copied=await desktopRuntime()?.ClipboardSetText(address);
   if(keyRef.current===key)setCopyMessage(copied?'已复制公网地址。':'无法写入剪贴板。');
  }catch{if(keyRef.current===key)setCopyMessage('无法写入剪贴板。');}
 }
 function prepare(op:string,target=''){void run(()=>backend().PreparePublish(draftId,revision,op,target))}
 const verified=task?.status==='verified';
 const activeHash=scoped?.versions?.find(version=>version.id===scoped.active_version)?.sha256;
 const nodePublished=saved&&verified&&activeHash===nodeWorkflow?.sourceHash;
 const domainKey=`${key}|${scoped?.active_version}|${scoped?.active_deployment}`;
 const selectedDomain=domainChoice?.key===domainKey?domainChoice:undefined;
 const customTarget=selectedDomain?.target;
 const addressReady=nodePublished&&!!(customTarget||endpoint?.enabled);
 const probe=scoped&&workersProbe?.key===endpointKey(key,scoped)?workersProbe.check:undefined;
 const selectedProbe=selectedDomain?selectedDomain.probe:probe;
 const failureStatus=publicHTTPFailure(selectedProbe);
 const rejected=failureStatus!==undefined;
 const exportBlockedReason=!accountId?'请先连接 Cloudflare 账户。':!saved?'请先保存节点草稿。':!nodePublished?'请先发布当前草稿并核对活动版本。':!addressReady?'请先启用 workers.dev 地址或绑定自定义测试域名。':rejected?`当前入口返回 HTTP ${failureStatus}。请在「域名接入」重新验证 HTTPS。`:'';
 const httpsPassed=!!selectedProbe?.reachable&&!rejected;
 const httpsStatus=selectedProbe?(httpsPassed?'已收到成功响应':selectedProbe.reachable?`HTTP ${selectedProbe.http_status}`:connectionLabels[selectedProbe.stage]??'检查失败'):'尚未检查';
 const endpointPanel=scoped&&verified&&<div className="result node-address">
   {!nodeWorkflow&&<h3>workers.dev 公网地址</h3>}
   {endpoint&&<p>{endpoint.url?`${endpoint.enabled?'已启用':'未启用'} · ${endpoint.url}`:'Cloudflare 未返回 workers.dev 地址。'}</p>}
   <div className="actions">
     <button className={endpoint?.url?'secondary-button':undefined} disabled={busy} onClick={()=>run(()=>backend().CheckWorkersDev(draftId),'address')}>检查 workers.dev 地址</button>
     {endpoint?.url&&<button className="secondary-button" disabled={busy} onClick={()=>void copyAddress(endpoint.url)}>复制地址</button>}
     {endpoint?.enabled&&<button disabled={busy} onClick={()=>run(()=>backend().ProbeWorkersDev(draftId),'address')}>验证公网 HTTPS</button>}
   </div>
   {endpoint?.url&&!endpoint.enabled&&<>
     <label className="confirm-label"><input type="checkbox" checked={publicConsent} disabled={busy} onChange={e=>setPublicConsent(e.target.checked)}/>确认允许公网访问此隔离 Worker 的活动版本。</label>
     <button disabled={busy||!publicConsent} onClick={()=>run(()=>backend().EnableWorkersDev(draftId,scoped.worker,scoped.active_deployment,scoped.active_version,publicConsent),'address')}>启用 workers.dev 地址</button>
   </>}
   {probe&&<p className="probe-result" data-passed={probe.reachable&&publicHTTPFailure(probe)===undefined} role="status">{publicResult(probe)}</p>}
   {copyMessage&&<p role="status">{copyMessage}</p>}
 </div>;
 const deploymentDetails=scoped&&<dl className="details"><dt>隔离资源</dt><dd>{scoped.worker||task?.worker||'尚未创建'}</dd><dt>当前部署</dt><dd>{scoped.active_deployment||'尚未核对'}</dd><dt>当前版本</dt><dd>{scoped.active_version||'尚未核对'}</dd>{task&&<><dt>最近任务</dt><dd>{statuses[task.status]??task.status}</dd></>}</dl>;
 const refreshLocal=accountId&&draftId&&<button className="secondary-button" disabled={busy} onClick={()=>run(()=>backend().PublishState(draftId))}>读取本地发布记录</button>;
 const deployment=<>
 <p>发布范围限于工作台随机命名的隔离 Worker。上线操作可能产生 Cloudflare 账单费用。</p>
 {!accountId&&<small className="sub">请先连接具有目标账户 Workers 权限的 Token。</small>}
 {!saved&&<small className="sub">先保存草稿后再发布。</small>}
 {!nodeWorkflow&&<>{refreshLocal&&<div className="actions">{refreshLocal}</div>}{deploymentDetails}</>}
 {nodeWorkflow&&scoped?.worker&&<p className="deployment-summary"><code>{scoped.worker}</code>{task&&<span>{statuses[task.status]??task.status}</span>}</p>}
 {scoped&&<>
 {pending?<div className="result"><strong>写入结果不能确认，已阻止继续发布。</strong>{task.diagnostic&&<p>{task.diagnostic}</p>}<p>核对操作只读取云端，不会重复上传或激活。</p><button disabled={busy} onClick={()=>run(()=>backend().ReconcilePublish(draftId))}>只读核对</button></div>:<><div className="actions">{(!nodeWorkflow||!scoped.worker)&&<button disabled={!canPlan||!!scoped.worker} onClick={()=>prepare('create')}>生成首次创建计划</button>}{(!nodeWorkflow||scoped.worker)&&<button disabled={!canPlan||!scoped.worker} onClick={()=>prepare('update')}>生成更新计划</button>}</div>
 {oldVersions.length>0&&<div className="actions draft-toolbar"><select aria-label="回滚历史版本" value={rollback} disabled={busy} onChange={e=>setRollback(e.target.value)}><option value="">选择已核对的历史版本</option>{oldVersions.map(v=><option value={v.id} key={v.id}>草稿第 {v.revision} 版 · {v.id.slice(0,8)}</option>)}</select><button disabled={!canPlan||!rollback} onClick={()=>prepare('rollback',rollback)}>生成回滚计划</button></div>}</>}
 {currentPlan&&!pending&&<div className="result"><h3>确认真实云端操作</h3><dl className="details"><dt>操作</dt><dd>{names[currentPlan.operation]??currentPlan.operation}</dd><dt>账户</dt><dd>{currentPlan.account}</dd><dt>Worker</dt><dd>{currentPlan.worker}</dd><dt>保存版本</dt><dd>{currentPlan.revision}</dd><dt>源码指纹</dt><dd>{currentPlan.sha256}</dd><dt>部署基线</dt><dd>{currentPlan.base_deployment||'新资源'}</dd>{currentPlan.target&&<><dt>回滚目标</dt><dd>{currentPlan.target}</dd></>}<dt>计划有效期</dt><dd>{new Date(currentPlan.expires).toLocaleString()}</dd></dl>
 <label className="confirm-label"><input type="checkbox" checked={accepted} disabled={busy} onChange={e=>setAcceptedDigest(e.target.checked?currentPlan.digest:'')}/>我确认对上方账户和 Worker 执行所示操作，已核对权限、可能产生的费用及源码对外运行的条件。</label>
 <button disabled={busy||!accepted} onClick={()=>void run(()=>backend().ExecutePublish(draftId,revision,currentPlan.id,currentPlan.digest,currentPlan.worker,accepted))}>确认执行 {names[currentPlan.operation]??'发布'}</button></div>}
 </>}
 {nodeWorkflow&&refreshLocal&&<details className="deployment-details"><summary>部署与版本详情</summary>{deploymentDetails}<div className="actions">{refreshLocal}</div></details>}
 </>;
 const feedback=<>
 {running.current&&busy&&<p role="status">正在处理 Cloudflare 请求…</p>}{message&&<p className="status" role="status">{message}</p>}
 </>;
 if(!nodeWorkflow)return <section><h2>隔离云端发布（实验性）</h2>{deployment}{endpointPanel}{feedback}</section>;
 return <section className="node-workflow" aria-label="节点工作区">
   <nav className="node-modules" aria-label="节点操作模块">
     {modules.map(({id,label})=><button key={id} className="secondary-button" aria-current={module===id?'page':undefined}
       aria-controls={`node-module-${id}`} disabled={busy} onClick={()=>setModule(id)}>{label}</button>)}
     {nodeWorkflow.openSubscriptions&&<button className="secondary-button" disabled={busy} onClick={nodeWorkflow.openSubscriptions}>节点订阅</button>}
   </nav>
   {nodeWorkflow.toolbar}
   <dl className="workflow-status">
     <div><dt>活动部署</dt><dd data-state={nodePublished?'good':'neutral'}>{nodePublished?'已核对当前版本':'待核对'}</dd></div>
     <div><dt>公网地址</dt><dd data-state={customTarget||endpoint?.enabled?'good':'neutral'}>{customTarget?.hostname??(endpoint?.enabled?'已启用':endpoint?'未启用':'尚未检查')}</dd></div>
     <div><dt>{customTarget?'自定义域名 HTTPS':'workers.dev HTTPS'}</dt><dd data-state={selectedProbe?(httpsPassed?'good':'bad'):'neutral'}>{httpsStatus}</dd></div>
     <div><dt>客户端配置</dt><dd data-state={rejected?'bad':exportBlockedReason?'neutral':'ready'}>{rejected?'公网验证失败':exportBlockedReason?'待开放导出':'可导出 · 待客户端实测'}</dd></div>
   </dl>
   <div className="node-module" id="node-module-deployment" hidden={module!=='deployment'}>
       <h1>节点部署</h1>
       <div className="node-account">
         <p>{accountId?`目标账户 · ${nodeWorkflow.accountName||accountId}`:'验证 API Token 并选择要部署节点的账户。'}</p>
         <button className={accountId?'secondary-button':undefined} disabled={busy} onClick={nodeWorkflow.openAccount}>{accountId?'管理账户':'前往账号授权'}</button>
       </div>
       {deployment}
       {nodeWorkflow.probeUpdate}
       {feedbackStep==='deployment'&&feedback}
       {nodePublished&&<div className="actions">
         <button className="secondary-button" disabled={busy} onClick={()=>setModule('address')}>进入域名接入</button>
       </div>}
   </div>
   <div className="node-module" id="node-module-address" hidden={module!=='address'}>
       <h1>域名接入</h1>
       {endpointPanel||<p>发布并核对活动版本后，可检查并启用地址。</p>}
       {nodePublished&&<CustomDomainPane key={domainKey} id={draftId} revision={revision} gate={gate} busy={busy}
         selected={customTarget} onSelect={(target,probe)=>setDomainChoice(target?{key:domainKey,target,probe}:undefined)}
         onProbe={(target,probe)=>setDomainChoice(current=>current?.key===domainKey&&current.target.hostname===target.hostname&&current.target.zone===target.zone
           ?{...current,probe}:current)}/>}
       {feedbackStep==='address'&&feedback}
       <div className="actions">
         {nodePublished?(addressReady&&<button className="secondary-button" disabled={busy} onClick={()=>setModule('lines')}>进入 IP 优选</button>):
          <button className="secondary-button" disabled={busy} onClick={()=>setModule('deployment')}>前往节点部署</button>}
       </div>
   </div>
   <div className="node-module" id="node-module-lines" hidden={module!=='lines'}>
       <h1>IP 优选</h1>
       {addressReady?<>
         <NodeLineCheck key={`${domainKey}|${customTarget?.hostname??endpoint?.url}`}
           draftId={draftId} revision={revision} gate={gate} busy={busy} target={customTarget} address={customTarget?.hostname??endpoint?.url??''}/>
         <div className="actions"><button className="secondary-button" disabled={busy} onClick={()=>setModule('export')}>进入多地区批量节点</button></div>
       </>:<><p>{exportBlockedReason}</p>
         <button className="secondary-button" disabled={busy} onClick={()=>setModule(nodePublished?'address':'deployment')}>{nodePublished?'前往域名接入':'前往节点部署'}</button>
       </>}
   </div>
   <div className="node-module" id="node-module-export" hidden={module!=='export'}>
       <h1>批量节点</h1>
       {addressReady&&<p>配置地址 · {customTarget?.hostname??endpoint?.url}</p>}
       {addressReady&&<div key={`${domainKey}|${customTarget?.hostname??endpoint?.url}`}>{nodeWorkflow.regionalConfig(customTarget)}</div>}
       <details open={!addressReady} className="deployment-details">
         <summary>按域名导出</summary>
         {nodeWorkflow.clientConfig(exportBlockedReason, customTarget)}
       </details>
       {!addressReady&&<div className="actions">
         <button className="secondary-button" disabled={busy} onClick={()=>setModule(nodePublished?'address':'deployment')}>{nodePublished?'前往域名接入':'前往节点部署'}</button>
       </div>}
   </div>
 </section>;
}
