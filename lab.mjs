import { DatabaseSync } from 'node:sqlite';
import { randomUUID, createHash } from 'node:crypto';
import { AppError } from './core.mjs';

const fail=(message,status=409)=>{throw new AppError('lab',message,status)};
const clone=v=>structuredClone(v);
const hash=v=>createHash('sha256').update(JSON.stringify(v)).digest('hex');
const template=(version,label)=>`export default {async fetch(request){const path=new URL(request.url).pathname;if(path!=="/health")return new Response("Not found",{status:404});return Response.json(${JSON.stringify({ok:true,version,label})});}};`;
const labelValid=v=>typeof v==='string'&&/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$/.test(v);

// Pinned R01 local runtime. No remote API calls or user-supplied code execution.
export async function verifyWithWorkerd(version){
  const {Miniflare,convertV4MiniflareOptions}=await import('../cf-workers-r01-lab/r01-cf-test-c614ae48/node_modules/miniflare/dist/src/index.js');
  const mf=new Miniflare(convertV4MiniflareOptions({workers:[{modules:true,script:template(version.id,version.label),compatibilityDate:'2026-12-01'}],host:'127.0.0.1',port:0}));
  try{const response=await mf.dispatchFetch('http://localhost/health');const body=await response.json();return {status:response.status,version:body.version,ok:body.ok===true};}finally{await mf.dispose();}
}

export class LocalLab {
  #db; #verify; #fault; #busy=false; #owner=randomUUID();
  constructor(path,{verify=verifyWithWorkerd,fault=()=>{}}={}){
    this.#db=new DatabaseSync(path);this.#verify=verify;this.#fault=fault;
    this.#db.exec('PRAGMA busy_timeout=3000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; CREATE TABLE IF NOT EXISTS lab_state (id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL); CREATE TABLE IF NOT EXISTS runtime_state (id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL); CREATE TABLE IF NOT EXISTS lab_events (seq INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, type TEXT NOT NULL, body TEXT NOT NULL); CREATE TABLE IF NOT EXISTS lab_lock (id INTEGER PRIMARY KEY CHECK(id=1), pid INTEGER NOT NULL, owner TEXT NOT NULL);');
    this.#db.exec('BEGIN IMMEDIATE');try{const lock=this.#db.prepare('SELECT pid FROM lab_lock WHERE id=1').get();if(lock){let alive=true;try{process.kill(lock.pid,0);}catch(e){if(e.code==='ESRCH')alive=false;}if(alive)fail('本地实验数据库已被另一个实例打开');}this.#db.prepare('INSERT OR REPLACE INTO lab_lock VALUES (1,?,?)').run(process.pid,this.#owner);this.#db.exec('COMMIT');}catch(e){this.#db.exec('ROLLBACK');this.#db.close();throw e;}
    this.#db.prepare('INSERT OR IGNORE INTO lab_state VALUES (1,?)').run(JSON.stringify({plan:null,task:null}));
    this.#db.prepare('INSERT OR IGNORE INTO runtime_state VALUES (1,?)').run(JSON.stringify({versions:[],deployments:[],active:null}));
  }
  #read(table){return JSON.parse(this.#db.prepare(`SELECT body FROM ${table} WHERE id=1`).get().body);}
  #save(table,value,type,details={}){this.#db.exec('BEGIN IMMEDIATE');try{this.#db.prepare(`UPDATE ${table} SET body=? WHERE id=1`).run(JSON.stringify(value));this.#db.prepare('INSERT INTO lab_events(at,type,body) VALUES (?,?,?)').run(new Date().toISOString(),type,JSON.stringify(details));this.#db.exec('COMMIT');}catch(e){this.#db.exec('ROLLBACK');throw e;}}
  #state(){return this.#read('lab_state');}
  #runtime(){return this.#read('runtime_state');}
  #activeId(){return this.#runtime().active?.id??null;}
  state(){const s=this.#state(),r=this.#runtime();return {mode:'local_workerd',plan:s.plan,task:s.task,versions:r.versions.map(({id,label,created})=>({id,label,created})),active:r.active,events:this.#db.prepare('SELECT seq,at,type,body FROM lab_events ORDER BY seq DESC LIMIT 25').all().map(e=>({...e,body:JSON.parse(e.body)})),busy:this.#busy};}
  #ready(){const t=this.#state().task;if(t&&!['verified','conflict','failed','cancelled'].includes(t.status))fail('先完成现有任务的核验或恢复');}
  plan({operation,label,target}){
    if(this.#busy)fail('正在执行其他任务');this.#ready();const s=this.#state(),r=this.#runtime();
    if(!['deploy','rollback'].includes(operation))fail('操作无效',400);
    if(operation==='deploy'&&!labelValid(label))fail('版本标签仅支持 1–40 位字母、数字、点、下划线和连字符',400);
    if(operation==='rollback'&&(!r.versions.find(v=>v.id===target)||!r.deployments.some(d=>d.version===target)||r.active?.version===target))fail('请选择已激活过且非当前运行的版本',400);
    const p={id:randomUUID(),project:'local-health-check',operation,label:operation==='deploy'?label:null,target:operation==='rollback'?target:null,base:r.active?.id??null,expiresAt:Date.now()+5*60*1000};p.digest=hash(p);s.plan=p;this.#save('lab_state',s,'plan_created',{id:p.id,operation,base:p.base});return clone(p);
  }
  async execute({id,digest}){
    if(this.#busy)fail('正在执行其他任务');this.#ready();const s=this.#state(),p=s.plan;
    if(!p||p.id!==id||p.digest!==digest||p.expiresAt<=Date.now()||p.base!==this.#activeId())fail('计划已失效，请重新生成');
    this.#busy=true;try{
      const t={id:randomUUID(),operation:p.operation,label:p.label,target:p.target,base:p.base,status:'confirmed',pending:null,version:null,deployment:null};s.plan=null;s.task=t;this.#save('lab_state',s,'confirmed',{task:t.id,operation:t.operation});
      if(t.operation==='deploy'){this.#write(s,'upload');}else{t.version=t.target;t.status='uploaded';this.#save('lab_state',s,'rollback_target',{version:t.version});}
      this.#write(s,'activate');await this.#verifyTask(s);return this.state();
    }catch(e){const current=this.#state();if(current.task?.pending){current.task.status='recovery_required';this.#save('lab_state',current,'write_uncertain',{kind:current.task.pending.kind});return this.state();}throw e;}finally{this.#busy=false;}
  }
  #write(s,kind){
    const t=s.task;if(t.pending)fail('存在未确认的写入');
    if(kind==='activate'&&this.#activeId()!==t.base){t.status='conflict';this.#save('lab_state',s,'baseline_conflict');fail('部署基线已改变');}
    const intent={id:randomUUID(),kind};t.pending=intent;t.status='writing';this.#save('lab_state',s,'write_intent',intent);this.#fault('before_'+kind);
    const r=this.#runtime();let result;
    if(kind==='upload'){result={id:randomUUID(),label:t.label,created:new Date().toISOString(),intent:intent.id};r.versions.push(result);}
    else{if(!r.versions.some(v=>v.id===t.version))fail('版本不存在');result={id:randomUUID(),version:t.version,intent:intent.id,created:new Date().toISOString()};r.deployments.unshift(result);r.active=result;}
    this.#save('runtime_state',r,'runtime_'+kind,{id:result.id,intent:intent.id});this.#fault('after_'+kind);
    this.#ack(s,kind,result);
  }
  #ack(s,kind,result){const t=s.task;t.pending=null;if(kind==='upload'){t.version=result.id;t.status='uploaded';}else{t.deployment=result.id;t.status='activated';}this.#save('lab_state',s,'write_ack',{kind,id:result.id});}
  async #verifyTask(s){const t=s.task,r=this.#runtime();if(r.active?.id!==t.deployment||r.active?.version!==t.version){t.status='conflict';this.#save('lab_state',s,'verification_conflict');return;}
    t.status='verifying';this.#save('lab_state',s,'verify_start',{version:t.version});let result;try{result=await this.#verify(r.versions.find(v=>v.id===t.version));}catch{result=null;}
    t.status=result?.status===200&&result.ok===true&&result.version===t.version?'verified':'verification_pending';t.health=result?{status:result.status,version:result.version,ok:result.ok}:null;this.#save('lab_state',s,t.status,{version:t.version,httpStatus:result?.status??null});
  }
  async reconcile(){if(this.#busy)fail('正在执行其他任务');this.#busy=true;try{const s=this.#state(),t=s.task;if(!t||!['writing','recovery_required','uploaded','activated','verifying','verification_pending','confirmed'].includes(t.status))fail('没有需要恢复的任务');
    if(t.pending){const r=this.#runtime(),kind=t.pending.kind,object=(kind==='upload'?r.versions:r.deployments).find(v=>v.intent===t.pending.id);
      if(!object){t.status='conflict';t.pending=null;this.#save('lab_state',s,'intent_not_observed');return this.state();}
      this.#ack(s,kind,object);
    }
    // Do not replay any writes, including an unstarted activation after a recovered upload.
    if(['confirmed','uploaded'].includes(t.status)){t.status='cancelled';this.#save('lab_state',s,'stopped_before_activation');return this.state();}
    await this.#verifyTask(s);return this.state();
  }finally{this.#busy=false;}}
  close(){if(this.#busy)fail('任务运行中，退出后需恢复');this.#db.prepare('DELETE FROM lab_lock WHERE id=1 AND owner=?').run(this.#owner);this.#db.close();}
}
