// Internal deployment coordinator. Only used by injected test transports in R03.3.
// No live-cloud execution route is enabled. Evidence must come from a trusted backend,
// never from UI JSON. Cloudflare API permission & cost discovery remain unverified.
import { DatabaseSync } from 'node:sqlite';
import { randomUUID, createHash } from 'node:crypto';
import { AppError } from './core.mjs';
const id=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
const digest=x=>createHash('sha256').update(JSON.stringify(x)).digest('hex');
const reject=(m,status=409)=>{throw new AppError('release',m,status)};
const terminal=new Set(['verified','conflict','cancelled']);
const recoverable=new Set(['writing','recovery_required','uploaded','activated','verifying','verification_pending','confirmed']);

export class ReleaseController {
  #db; #scope; #adapter; #evidence; #fault; #busy=false; #owner=randomUUID();
  constructor({path=':memory:',accountId,workerName,adapter,evidence,fault=()=>{}}){
    if(typeof accountId!=='string'||!/^[a-f0-9]{32}$/i.test(accountId)||typeof workerName!=='string'||!/^workbench-r03-[a-z0-9][a-z0-9-]{0,39}[a-z0-9]$/.test(workerName)||!adapter||typeof evidence!=='function')reject('控制器目标或证据适配器无效',400);
    this.#scope={accountId,workerName};this.#adapter=adapter;this.#evidence=evidence;this.#fault=fault;this.#db=new DatabaseSync(path);
    this.#db.exec('PRAGMA busy_timeout=3000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; CREATE TABLE IF NOT EXISTS release_state (id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL); CREATE TABLE IF NOT EXISTS release_events (seq INTEGER PRIMARY KEY AUTOINCREMENT, event TEXT NOT NULL, at TEXT NOT NULL, body TEXT NOT NULL); CREATE TABLE IF NOT EXISTS release_lock (id INTEGER PRIMARY KEY CHECK(id=1), pid INTEGER NOT NULL, owner TEXT NOT NULL);');
    this.#db.exec('BEGIN IMMEDIATE');try{const lock=this.#db.prepare('SELECT pid FROM release_lock WHERE id=1').get();if(lock){let alive=true;try{process.kill(lock.pid,0);}catch(e){if(e.code==='ESRCH')alive=false;}if(alive)reject('数据库已被另一实例使用');}this.#db.prepare('INSERT OR REPLACE INTO release_lock VALUES (1,?,?)').run(process.pid,this.#owner);this.#db.prepare('INSERT OR IGNORE INTO release_state VALUES(1,?)').run(JSON.stringify({scope:this.#scope,plan:null,task:null,knownVersions:[]}));const s=this.#read();if(s.scope.accountId!==accountId||s.scope.workerName!==workerName)reject('数据库与目标资源绑定不一致');this.#db.exec('COMMIT');}catch(e){this.#db.exec('ROLLBACK');this.#db.close();throw e;}
  }
  #read(){return JSON.parse(this.#db.prepare('SELECT body FROM release_state WHERE id=1').get().body);}
  #save(s,event,details={}){this.#db.exec('BEGIN IMMEDIATE');try{this.#db.prepare('UPDATE release_state SET body=? WHERE id=1').run(JSON.stringify(s));this.#db.prepare('INSERT INTO release_events(event,at,body) VALUES(?,?,?)').run(event,new Date().toISOString(),JSON.stringify(details));this.#db.exec('COMMIT');}catch(e){this.#db.exec('ROLLBACK');throw e;}}
  state(){const s=this.#read();return {...s,events:this.#db.prepare('SELECT seq,event,at,body FROM release_events ORDER BY seq DESC LIMIT 30').all().map(v=>({...v,body:JSON.parse(v.body)}))};}
  #ready(){if(this.#busy)reject('已有操作正在运行');const s=this.#read();if(s.task&&!terminal.has(s.task.status))reject('前一任务未完成，先核验或恢复');return s;}
  async #gate(base){const e=await this.#evidence({...this.#scope});if(e?.accountId!==this.#scope.accountId||e.workerName!==this.#scope.workerName||e.permission!=='write_verified'||e.cost!=='within_confirmed_limit'||e.isolated!==true||!Number.isFinite(e.validUntil)||e.validUntil<=Date.now())reject('写权限、费用或独立资源证据不足');const current=await this.#adapter.current();if(!id.test(current?.id)||!id.test(current?.version)||base&&current.id!==base)reject('部署基线未知或变化');return {gate:{...this.#scope,baseDeployment:current.id,permission:e.permission,cost:e.cost,isolated:true},current};}
  async plan({operation,target}){const s=this.#ready();this.#busy=true;try{if(!['deploy','rollback'].includes(operation))reject('不支持的操作',400);const {current}=await this.#gate();let version=null;if(operation==='rollback'){version=s.knownVersions.find(v=>v.id===target&&v.activated);if(!version||target===current.version)reject('只能回滚至已由本控制器核验的历史版本');}const p={...this.#scope,id:randomUUID(),operation,target:version?.id??null,marker:version?.marker??randomUUID(),base:current.id,baseVersion:current.version,expiresAt:Date.now()+120000};p.digest=digest(p);s.plan=p;this.#save(s,'plan_created',{id:p.id,operation,base:p.base});return structuredClone(p);}finally{this.#busy=false;}}
  async execute({id:planId,digest:approved}){let s=this.#ready();this.#busy=true;try{const p=s.plan;if(!p||p.id!==planId||p.digest!==approved||p.expiresAt<=Date.now())reject('确认计划已过期或发生变化');const checked=await this.#gate(p.base);if(checked.current.version!==p.baseVersion)reject('版本基线已变化');s.plan=null;s.task={id:randomUUID(),operation:p.operation,base:p.base,marker:p.marker,version:p.target,deployment:null,pending:null,status:'confirmed',health:null};this.#save(s,'confirmed',{id:s.task.id});
    if(p.operation==='deploy'){await this.#write(s,'upload');}else{s.task.status='uploaded';this.#save(s,'rollback_target',{version:p.target});}
    await this.#write(s,'activate');await this.#verify(s);return this.state();
  }catch(e){s=this.#read();if(s.task?.pending){s.task.status='recovery_required';this.#save(s,'write_result_uncertain',{kind:s.task.pending.kind});return this.state();}if(s.task&&['confirmed','uploaded'].includes(s.task.status)){s.task.status='conflict';this.#save(s,'execution_stopped');return this.state();}throw e;}finally{this.#busy=false;}}
  async #write(s,kind){const t=s.task;if(t.pending)reject('存在不确定写入');const {gate}=await this.#gate(t.base);const intent={id:randomUUID(),kind};t.pending=intent;t.status='writing';this.#save(s,'write_intent',intent);this.#fault('before_'+kind);
    const r=kind==='upload'?await this.#adapter.upload(gate,t.marker):await this.#adapter.activate(gate,t.version);if(!id.test(r?.id)||(kind==='upload'?r.marker!==t.marker:r.version!==t.version))reject('上游返回无法匹配本次任务');this.#fault('after_'+kind);this.#ack(s,kind,r.id);}
  #ack(s,kind,remoteId){const t=s.task;t.pending=null;if(kind==='upload'){t.version=remoteId;t.status='uploaded';if(!s.knownVersions.some(x=>x.id===remoteId))s.knownVersions.push({id:remoteId,marker:t.marker,activated:false});}else{t.deployment=remoteId;t.status='activated';}this.#save(s,'write_ack',{kind,id:remoteId});}
  async #verify(s){const t=s.task;t.status='verifying';this.#save(s,'verify_start');let cur=null,health=null;try{cur=await this.#adapter.current();if(cur.id===t.deployment&&cur.version===t.version)health=await this.#adapter.verify(t.marker);}catch{}
    t.health=health?{status:Number.isInteger(health.status)?health.status:null,matched:health.matched===true}:null;t.status=cur&& (cur.id!==t.deployment||cur.version!==t.version)?'conflict':t.health?.status===200&&t.health.matched?'verified':'verification_pending';if(t.status==='verified'){const v=s.knownVersions.find(v=>v.id===t.version&&v.marker===t.marker);if(v)v.activated=true;}this.#save(s,t.status,{version:t.version,deployment:t.deployment,health:t.health});}
  async reconcile(){if(this.#busy)reject('已有操作正在运行');const s=this.#read(),t=s.task;if(!t||!recoverable.has(t.status))reject('没有需要恢复的任务');this.#busy=true;try{
    if(t.pending?.kind==='upload'){let result;try{result=await this.#adapter.findVersion(t.marker);}catch{}if(!result||!id.test(result.id)||result.marker!==t.marker){t.status='recovery_required';this.#save(s,'upload_not_proven');return this.state();}this.#ack(s,'upload',result.id);}
    else if(t.pending?.kind==='activate'){let cur;try{cur=await this.#adapter.current();}catch{}if(!cur||!id.test(cur.id)||cur.id===t.base||cur.version!==t.version){t.status='recovery_required';this.#save(s,'activation_not_proven');return this.state();}this.#ack(s,'activate',cur.id);}
    if(['confirmed','uploaded'].includes(t.status)){t.status='cancelled';this.#save(s,'stopped_before_activation');return this.state();}
    await this.#verify(s);return this.state();
  }finally{this.#busy=false;}}
  close(){if(this.#busy)reject('操作尚未完成');this.#db.prepare('DELETE FROM release_lock WHERE id=1 AND owner=?').run(this.#owner);this.#db.close();}
}
