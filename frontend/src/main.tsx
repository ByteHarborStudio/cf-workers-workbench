import {useEffect,useMemo,useRef,useState} from 'react';
import AppBrand from './AppBrand';
import {ActionGate} from './actionGate';
import {mergeActivity,type ActivityEntry,type PreflightEvent,type PublishEvent} from './activityLog';
import {connectionLabels,type ConnectionCheck} from './connection';
import {desktopRuntime} from './desktopRuntime';
import {createRoot} from 'react-dom/client';
import ActivityWorkspace from './ActivityWorkspace';
import DraftWorkspace from './DraftWorkspace';
import SubscriptionWorkspace, {type DraftRequest} from './SubscriptionWorkspace';
import RecheckWorkspace from './RecheckWorkspace';
import LiveNodeTest, {useLiveNodeTest} from './LiveNodeTest';
import PagesWorkspace from './PagesWorkspace';
import PagesCleanupWorkspace from './PagesCleanupWorkspace';
import {isSettingsPage, PreferenceLinks, SettingsMenu, SoftwareUpdate} from './SettingsWorkspace';
import {version} from '../package.json';
type GoApp = {
Connect(token:string):Promise<unknown>; Disconnect():Promise<void>;
SelectAccount(id:string):Promise<unknown>; ListWorkers():Promise<unknown>;
ListVersions(name:string):Promise<unknown>; ListKV():Promise<unknown>;
Preflight(name:string):Promise<unknown>; ListEvents():Promise<unknown>;
ChooseWorkerd():Promise<string>; LocalCheck(path:string):Promise<unknown>; CloudConnection():Promise<unknown>; ListPublishEvents():Promise<unknown>;
};
async function invoke<T=void>(name:string,args:Record<string,string>={}):Promise<T>{
  const app=(window as unknown as {go?:{main?:{App?:GoApp}}}).go?.main?.App;
  if(!app)throw 'Desktop backend not available';
  switch(name){
    case 'connect': return await app.Connect(args.token) as T;
    case 'disconnect': return await app.Disconnect() as T;
    case 'select_account': return await app.SelectAccount(args.id) as T;
    case 'list_workers': return await app.ListWorkers() as T;
    case 'list_versions': return await app.ListVersions(args.name) as T;
    case 'list_kv': return await app.ListKV() as T;
    case 'preflight': return await app.Preflight(args.name) as T;
    case 'list_events': return await app.ListEvents() as T;
    case 'choose_workerd': return await app.ChooseWorkerd() as T;
    case 'local_check': return await app.LocalCheck(args.path) as T;
    case 'cloud_connection': return await app.CloudConnection() as T;
    case 'list_publish_events': return await app.ListPublishEvents() as T;
    default: throw 'Unsupported operation';
  }
}
import './style.css';
type Account={id:string;name:string};type Session={accounts:Account[];account:Account|null;revision:number};type Worker={name:string;modified:string};
type Version={id:string;created:string;source:string};type KV={id:string;title:string};
type Preflight={name:string;exists:boolean;listing_complete:boolean;deployment:{id:string;versions:{id:string;percentage:number|null}[]}|null;versions:Version[];can_deploy:boolean;blockers:string[]};
type LocalResult={passed:boolean;http_status:number;matched:boolean;duration_ms:number;runtime:string};
type Page='nodes'|'pages'|'pages-cleanup'|'subscriptions'|'recheck'|'account'|'projects'|'resources'|'activity'|'local'|'drafts'|'preferences'|'update';
type NavigationItem={id:Page;label:string;accessibleLabel?:string;requiresAccount?:boolean};
const primaryNavigation:NavigationItem[]=[
  {id:'pages',label:'节点',accessibleLabel:'部署节点'},
  {id:'subscriptions',label:'订阅',accessibleLabel:'节点订阅'},
  {id:'recheck',label:'复测',accessibleLabel:'线路复测'},
];
const nodeTypes:NavigationItem[]=[{id:'pages',label:'Pages 节点'},{id:'nodes',label:'Workers 节点'}];
const toolsNavigation:NavigationItem[]=[
  {id:'drafts',label:'本地项目'},
  {id:'projects',label:'云端项目',requiresAccount:true}, {id:'resources',label:'资源管理',requiresAccount:true},
];
function App(){
const [token,setToken]=useState(''),[session,setSession]=useState<Session>({accounts:[],account:null,revision:0}),[workers,setWorkers]=useState<Worker[]>([]),[busy,setBusy]=useState(false),[message,setMessage]=useState('请先使用受限 API Token 连接。'),[complete,setComplete]=useState(true),[page,setPage]=useState<Page>('pages'),[target,setTarget]=useState(''),[versions,setVersions]=useState<Version[]>([]),[preflight,setPreflight]=useState<Preflight|null>(null),[kv,setKv]=useState<KV[]>([]),[kvComplete,setKvComplete]=useState(true);
const [runtimePath,setRuntimePath]=useState(''),[localResult,setLocalResult]=useState<LocalResult|null>(null);
const [returnToWorkspace,setReturnToWorkspace]=useState<'nodes'|'pages'|'pages-cleanup'|'subscriptions'|null>(null);
const [subscriptionInput,setSubscriptionInput]=useState('');
const [subscriptionDraftRequest,setSubscriptionDraftRequest]=useState<DraftRequest>();
const gate=useMemo(()=>new ActionGate(setBusy),[]);
const [connection,setConnection]=useState<ConnectionCheck|null>(null);
const [activity,setActivity]=useState<ActivityEntry[]|null>(null);
const [workerListTarget,setWorkerListTarget]=useState<HTMLDivElement|null>(null);
const [pagesProject,setPagesProject]=useState('');
const sessionRevision=useRef(0);
const liveTest=useLiveNodeTest();
function applySession(next:Session){
  if(next.revision<sessionRevision.current)return;
  sessionRevision.current=next.revision;
  setSession(next);
  if(next.account&&returnToWorkspace){
    setPage(returnToWorkspace);
    setReturnToWorkspace(null);
  }
}
function clearSession(){setSession({accounts:[],account:null,revision:sessionRevision.current});}
useEffect(()=>desktopRuntime()?.EventsOn('workbench:auth-expired',revision=>{
  if(typeof revision!=='number'||revision<=sessionRevision.current)return;
  sessionRevision.current=revision;
  clearSession();
  clearData();
  setPage('account');
  setMessage('API Token 已失效，请重新授权。');
}),[]);
async function run(fn:()=>Promise<void>){const release=gate.acquire();if(!release)return;const started=sessionRevision.current;try{await fn();}catch(e){if(sessionRevision.current===started)setMessage(typeof e==='string'?e:e instanceof Error?e.message:'操作失败，请重新检查授权。');}finally{release();}}
function clearData(){setWorkers([]);setVersions([]);setKv([]);setActivity(null);setTarget('');setPreflight(null);setPagesProject('');setComplete(true);setKvComplete(true);}
async function refreshWorkers(){const r=await invoke<{items:Worker[];complete:boolean}>('list_workers');setWorkers(r.items);setComplete(r.complete);setMessage('Worker 列表已读取。');}
async function check(name:string){setTarget(name);setVersions([]);setPreflight(null);const r=await invoke<Preflight>('preflight',{name});setPreflight(r);setVersions(r.versions);setMessage('只读预检完成。普通目标不能直接写入。');}
async function refreshKV(){const r=await invoke<{items:KV[];complete:boolean}>('list_kv');setKv(r.items);setKvComplete(r.complete);setMessage('KV 资源读取成功。');}
async function refreshEvents(){
  const revision = sessionRevision.current;
  const preflight = await invoke<PreflightEvent[]>('list_events');
  if (revision !== sessionRevision.current) return;
  const publish = await invoke<PublishEvent[]>('list_publish_events');
  if (revision !== sessionRevision.current) return;
  setActivity(mergeActivity(preflight, publish));
  setMessage('本地日志已读取。');
}
function copyActivity(text:string){
  void run(async()=>{
    if (!await desktopRuntime()?.ClipboardSetText(text)) throw new Error('无法写入剪贴板');
    setMessage('已复制筛选后的日志。');
  });
}
function navigate(id:Page){if(gate.busy)return;if(id!=='account')setReturnToWorkspace(null);setPage(id);if(id==='projects')void run(refreshWorkers);else if(id==='resources')void run(refreshKV);else if(id==='activity')void run(refreshEvents);else if(id==='local')setMessage('本地运行检查无需连接 Cloudflare。');}
function openWorkspaceAccount(workspace:'nodes'|'pages'|'pages-cleanup'|'subscriptions'){if(gate.busy)return;setReturnToWorkspace(workspace);navigate('account');}
function openNodeAccount(){openWorkspaceAccount('nodes');}
function pageButton({id,label,accessibleLabel,requiresAccount}:NavigationItem){
  const active = page===id || id==='pages'&&nodeArea;
  return <button aria-label={accessibleLabel} aria-current={active?'page':undefined}
    className={accessibleLabel?(active?'active':''):'secondary-button'} key={id}
    disabled={busy||!!requiresAccount&&!session.account} onClick={e=>{
      const menu=e.currentTarget.closest('details');
      if(menu)menu.open=false;
      navigate(id);
    }}>{label}</button>;
}
function addToSubscription(links:string[], preview=false){
  setSubscriptionDraftRequest({preview});
  setSubscriptionInput(input=>{
    const existing=new Set(input.split('\n').map(row=>row.trim()));
    const additions=[...new Set(links)].filter(link=>!existing.has(link));
    if(!additions.length)return input;
    return [input.trimEnd(),...additions].filter(Boolean).join('\n');
  });
}
function openPagesSubscriptionDraft(links:string[]){
  if(gate.busy)return;
  addToSubscription(links,true);
  navigate('subscriptions');
}
if(liveTest?.enabled)return <LiveNodeTest view={liveTest}/>;
const settingsPage = isSettingsPage(page) ? page : undefined;
const nodeArea = page==='pages'||page==='nodes'||page==='pages-cleanup';
return <div className="desktop-shell">
<nav className="sidebar desktop-rail" aria-label="工作台导航">
  <AppBrand subtitle=""/>
  {primaryNavigation.map(pageButton)}
  <button className={settingsPage?'active rail-settings':'rail-settings'} aria-current={settingsPage?'page':undefined}
    disabled={busy} onClick={()=>navigate('account')}>设置</button>
  <small className="rail-version">v{version}</small>
</nav>
<header className="desktop-header">
  <button type="button" className="secondary-button account-pill" data-connected={!!session.account} disabled={busy}
    onClick={()=>navigate('account')}><span className="account-dot" aria-hidden="true"/>{session.account?.name??'未连接账户'}</button>
</header>
<div className="desktop-workspace" data-index={nodeArea||!!settingsPage}>
{nodeArea&&<aside className="workspace-index" aria-label="节点列表">
  <div className="index-heading"><h2>节点</h2><details className="index-create">
    <summary>＋ 新建节点</summary>
    <div>{nodeTypes.map(pageButton)}</div>
  </details></div>
  <button className="secondary-button index-item" aria-current={page==='pages'?'page':undefined} disabled={busy}
    onClick={()=>navigate('pages')}>{pagesProject||'Pages 节点'}{pagesProject&&<small className="sub">Pages 项目</small>}</button>
  <div ref={setWorkerListTarget}/>
  <details className="index-projects" open={page==='pages-cleanup'||undefined}><summary>项目与资源</summary>
    <button type="button" className="secondary-button index-item" aria-current={page==='pages-cleanup'?'page':undefined}
      disabled={busy} onClick={()=>navigate('pages-cleanup')}>清理部署</button>
    {toolsNavigation.map(item=><button type="button" className="secondary-button index-item" key={item.id}
      disabled={busy||!!item.requiresAccount&&!session.account} onClick={()=>navigate(item.id)}>{item.label}</button>)}
  </details>
</aside>}
{settingsPage&&<SettingsMenu page={settingsPage} navigate={navigate} busy={busy} connected={!!session.account}/>}
<main>
<div hidden={page!=='nodes'}><DraftWorkspace nodeMode active={nodeArea} projectListTarget={nodeArea?workerListTarget:null}
  openNodeWorkspace={()=>navigate('nodes')} accountId={session.account?.id??''} accountName={session.account?.name??''}
  openAccount={openNodeAccount} gate={gate} busy={busy} onAddToSubscription={addToSubscription} openSubscriptions={()=>navigate('subscriptions')}/></div>
<div hidden={page!=='pages'}><PagesWorkspace key={session.revision} active={nodeArea} accountId={session.account?.id??''}
  onProjectChange={setPagesProject} openAccount={()=>openWorkspaceAccount('pages')} openSubscriptionDraft={openPagesSubscriptionDraft} gate={gate} busy={busy}/></div>
{page==='pages-cleanup'&&<PagesCleanupWorkspace key={session.revision} accountName={session.account?.name??''}
  gate={gate} busy={busy} openAccount={()=>openWorkspaceAccount('pages-cleanup')} openDeployment={()=>navigate('pages')}/>}
<div hidden={page!=='subscriptions'}><SubscriptionWorkspace active={page==='subscriptions'} input={subscriptionInput}
  onInput={setSubscriptionInput} openDraftRequest={subscriptionDraftRequest} gate={gate} busy={busy} accountName={session.account?.name??''}
  accountRevision={session.revision} openAccount={()=>openWorkspaceAccount('subscriptions')}/></div>
{page==='recheck'&&<RecheckWorkspace gate={gate} busy={busy} openPreferences={()=>navigate('preferences')} openSubscriptions={()=>navigate('subscriptions')}/>}
{page==='preferences'&&<PreferenceLinks openSubscriptions={()=>navigate('subscriptions')}>
  <RecheckWorkspace key="preferences" settingsOnly gate={gate} busy={busy} openSubscriptions={()=>navigate('subscriptions')}/>
</PreferenceLinks>}
<div hidden={page!=='update'}><SoftwareUpdate busy={busy} run={run}/></div>
<div hidden={page!=='drafts'}><DraftWorkspace active={page==='drafts'} accountId={session.account?.id??''} accountName={session.account?.name??''} openAccount={openNodeAccount} gate={gate} busy={busy}/></div>
{page==='local'&&<><h1>本地运行检查</h1><p>通过已安装的官方 workerd 运行一个临时 Worker，检查真实 HTTP 响应。不会连接或修改 Cloudflare 云端资源。</p><section><label>workerd 可执行文件<input value={runtimePath} disabled={busy} onChange={e=>{setRuntimePath(e.target.value);setLocalResult(null);}} placeholder="留空则从 PATH 查找 workerd"/></label><div className="actions"><button disabled={busy} onClick={()=>run(async()=>{const p=await invoke<string>('choose_workerd');if(p){setRuntimePath(p);setLocalResult(null);setMessage('已选择运行器。');}})}>选择文件</button><button disabled={busy} onClick={()=>run(async()=>{setLocalResult(null);const result=await invoke<LocalResult>('local_check',{path:runtimePath.trim()});setLocalResult(result);setMessage(result.passed?'本地 Worker 运行验证通过。':'本地 Worker 验证未通过。');})}>开始检查</button></div><small>此功能为可选诊断。应用本身不捆绑 workerd，也无需安装它即可使用只读管理功能。</small>{localResult&&<div className="result"><h2>{localResult.passed?'本地运行通过':'本地运行未通过'}</h2><dl className="details"><dt>运行器</dt><dd>{localResult.runtime}</dd><dt>HTTP 状态</dt><dd>{localResult.http_status}</dd><dt>响应校验</dt><dd>{localResult.matched?'匹配本次检查':'不匹配'}</dd><dt>检查耗时</dt><dd>{localResult.duration_ms} ms</dd></dl><p>这是本地运行结果，不代表 Cloudflare 云端部署成功。</p></div>}</section></>}
{page==='account'&&<><h1>账号授权</h1><p>凭据仅用于本次会话，不写入普通数据库。</p><section><div className="actions"><button disabled={busy} onClick={()=>run(async()=>{setConnection(null);const r=await invoke<ConnectionCheck>('cloud_connection');setConnection(r);setMessage(r.reachable?'网络检查完成，授权状态仍未确认。':'无法连接 Cloudflare，请先检查网络。');})}>检查 Cloudflare 网络</button></div>{connection&&<div className="result"><strong>{connectionLabels[connection.stage]??'网络检查失败'}</strong><p>{connection.reachable?`HTTP ${connection.http_status} · ${connection.duration_ms} ms（不代表 Token 有效）`:`${connection.duration_ms} ms · 未收到 API HTTPS 响应`}</p><small>此检查不发送 Token，不修改任何资源。</small></div>}<label>API Token<input type="password" autoComplete="off" value={token} onChange={e=>setToken(e.target.value)} disabled={busy}/></label><div className="actions"><button disabled={busy||!token} onClick={()=>run(async()=>{const t=token;setToken('');clearSession();clearData();applySession(await invoke<Session>('connect',{token:t}));setMessage('连接成功。普通云端资源默认只读；隔离发布需要另行确认。');})}>验证并连接</button><button disabled={busy||!session.accounts.length} onClick={()=>run(async()=>{await invoke('disconnect');clearSession();clearData();setToken('');setMessage('本地会话已断开。');})}>断开</button></div><label>目标账户<select disabled={busy||!session.accounts.length} value={session.account?.id??''} onChange={e=>{const account=e.target.value;void run(async()=>{clearData();applySession(await invoke<Session>('select_account',{id:account}));});}}><option value="" disabled>请选择账户</option>{session.accounts.map(a=><option key={a.id} value={a.id}>{a.name}</option>)}</select></label></section><div className="actions account-actions"><button disabled={busy||!session.account} onClick={()=>navigate(returnToWorkspace??'pages')}>{returnToWorkspace==='pages'?'返回 Pages 节点':returnToWorkspace==='nodes'?'返回节点工作区':returnToWorkspace==='subscriptions'?'返回节点订阅':'继续节点部署'}</button><button className="secondary-button" disabled={busy||!session.account} onClick={()=>navigate('projects')}>查看云端项目</button></div></>}
{page==='projects'&&<><h1>云端项目</h1><p>查看 Cloudflare 账户中的 Worker、部署和历史版本。</p><section><div className="actions"><button disabled={busy} onClick={()=>run(refreshWorkers)}>刷新列表</button></div>{!complete&&<p>分页未完整加载，请勿据此判断资源不存在。</p>}{workers.map(w=><div className="item" key={w.name}><div>{w.name}<small className="sub">{w.modified}</small></div><button disabled={busy} onClick={()=>run(()=>check(w.name))}>部署预检</button><button disabled={busy} onClick={()=>run(async()=>{setTarget(w.name);setPreflight(null);setVersions([]);setVersions(await invoke<Version[]>('list_versions',{name:w.name}));setMessage('版本已读取。');})}>版本</button></div>)}{!workers.length&&<p>暂无可见项目，请刷新。</p>}</section><section><h2>新项目名称预检</h2><div className="actions"><input value={target} placeholder="hello-worker" disabled={busy} onChange={e=>{setTarget(e.target.value);setVersions([]);setPreflight(null);}}/><button disabled={busy||!target.trim()} onClick={()=>run(()=>check(target.trim()))}>检查名称</button></div>{preflight&&<div className="result"><strong>{preflight.name}</strong><p>名称：{preflight.exists?'已存在':preflight.listing_complete?'列表中未发现同名项目':'列表不完整'}</p><p>当前部署：{preflight.deployment?.id??'无或不可见'}</p><ul>{preflight.blockers.map(b=><li key={b}>{b}</li>)}</ul><button disabled>确认部署（未开放）</button></div>}</section>{versions.length>0&&<section><h2>{target} · 最近版本</h2>{versions.map((v,i)=><div className="item" key={v.id+i}><span>{v.id}</span><small>{v.created} {v.source}</small></div>)}</section>}</>}
{page==='resources'&&<><h1>KV 资源</h1><section><div className="actions"><button disabled={busy} onClick={()=>run(refreshKV)}>刷新资源</button></div>{!kvComplete&&<p>分页列表不完整。</p>}{kv.map(k=><div className="item" key={k.id}>{k.title}<small>{k.id}</small></div>)}{!kv.length&&<p>暂无可见数据。</p>}</section></>}
{page==='activity'&&<ActivityWorkspace entries={activity} busy={busy} onRefresh={()=>void run(refreshEvents)} onCopy={copyActivity}/>}
{(['account','projects','resources','activity','local'] as Page[]).includes(page)&&<p className="status" role="status">{busy?'处理中…':message}</p>}
</main></div></div>
}
createRoot(document.getElementById('root')!).render(<App/>);
