import { createHash, randomUUID } from 'node:crypto';

const ORIGIN = 'https://api.cloudflare.com/client/v4';
const accountID = /^[a-f0-9]{32}$/i;
const workerName = /^[a-z0-9](?:[a-z0-9-]{0,55}[a-z0-9])?$/;
const tokenFormat = /^[A-Za-z0-9_\-]{20,256}$/;
export class AppError extends Error {
  constructor(category, message, status = 400, cfCode = null) { super(message); Object.assign(this, { category, status, cfCode }); }
}
function fail(category, message, status) { throw new AppError(category, message, status); }
function cfError(status, code) {
  const messages = {401:['authentication','Token 无效或已过期'],403:['permission','权限不足或账户策略限制'],404:['not_visible','资源不存在或当前权限不可见'],409:['conflict','远端资源发生冲突'],429:['rate_limit','请求频率受限，请稍后重试']};
  const [category, message] = messages[status] || (status>=500?['upstream','Cloudflare 服务暂时异常']:['api_error','Cloudflare 未接受请求']);
  return new AppError(category,message,status,Number.isSafeInteger(code)?code:null);
}
function validateAccount(id) { if (typeof id!=='string'||!accountID.test(id)) fail('input','账户 ID 无效'); return id; }
function validateWorker(name) { if (typeof name!=='string'||!workerName.test(name)) fail('input','Worker 名称须为 1–57 位小写字母、数字或连字符，首尾不能为连字符'); return name; }
const trimText = (x, n=200) => typeof x==='string'?x.slice(0,n):'';

export class CloudflareReadClient {
  #token; #fetch;
  constructor(token, fetchImpl=globalThis.fetch) {
    if(typeof token!=='string'||!tokenFormat.test(token)) fail('input','请填写 API Token，不允许空白字符');
    this.#token=token; this.#fetch=fetchImpl;
  }
  async #get(path) {
    if (!this.#token) fail('authentication','会话已断开',401);
    let res;
    try { res=await this.#fetch(ORIGIN+path,{method:'GET',headers:{Authorization:`Bearer ${this.#token}`,Accept:'application/json'},redirect:'error',cache:'no-store',signal:AbortSignal.timeout(15000)}); }
    catch { fail('network','无法连接 Cloudflare API，请检查网络与 TLS',503); }
    let body;
    // Never return upstream error messages or headers that may contain credentials.
    try { body=await res.json(); } catch { throw cfError(res.status>=400?res.status:502,null); }
    if(!res.ok || body?.success!==true) throw cfError(res.ok?502:res.status,body?.errors?.[0]?.code);
    return body;
  }
  async verify() { const b=await this.#get('/user/tokens/verify'); if(b.result?.status!=='active') fail('authentication','Token 未处于有效状态',401); return {active:true}; }
  async #pages(path,perPage=50) {
    const items=[]; let complete=false;
    for(let page=1;page<=5;page++) {
      const b=await this.#get(`${path}?page=${page}&per_page=${perPage}`);
      if(!Array.isArray(b.result)) fail('contract','Cloudflare 返回结构不匹配',502);
      items.push(...b.result);
      const info=b.result_info;
      if(Number.isSafeInteger(info?.total_pages) ? page>=info.total_pages : Number.isSafeInteger(info?.total_count)? items.length>=info.total_count : b.result.length<perPage){complete=true;break;}
    }
    return {items,complete};
  }
  async accounts() { const r=await this.#pages('/accounts'); return {complete:r.complete,items:r.items.filter(x=>accountID.test(x?.id)).map(x=>({id:x.id,name:trimText(x.name)||'未命名账户'}))}; }
  async workers(id) { const r=await this.#pages(`/accounts/${validateAccount(id)}/workers/scripts`); return {complete:r.complete,items:r.items.filter(x=>typeof x?.id==='string'&&workerName.test(x.id)).map(x=>({name:x.id,modified:trimText(x.modified_on),created:trimText(x.created_on)}))}; }
  async versions(id,name) { const b=await this.#get(`/accounts/${validateAccount(id)}/workers/scripts/${validateWorker(name)}/versions?page=1&per_page=25`); const items=b.result?.items??b.result; if(!Array.isArray(items))fail('contract','版本接口返回结构不匹配',502); return items.map(x=>({id:trimText(x.id,100),created:trimText(x.metadata?.created_on??x.created_on),source:trimText(x.metadata?.source)})); }
  async deployment(id,name){const b=await this.#get(`/accounts/${validateAccount(id)}/workers/scripts/${validateWorker(name)}/deployments`);const ds=b.result?.deployments;if(!Array.isArray(ds))fail('contract','部署列表接口返回结构不匹配',502);const d=ds[0];if(!d)return null;if(typeof d.id!=='string'||!Array.isArray(d.versions))fail('contract','部署结构不匹配',502);return {id:trimText(d.id,100),versions:d.versions.map(v=>({id:trimText(v.version_id,100),percentage:Number.isFinite(v.percentage)?v.percentage:null}))};}
  async kv(id) { const r=await this.#pages(`/accounts/${validateAccount(id)}/storage/kv/namespaces`); return {complete:r.complete,items:r.items.filter(x=>typeof x?.id==='string').map(x=>({id:trimText(x.id,100),title:trimText(x.title)}))}; }
  disconnect(){this.#token=null;}
}

export class Workspace {
  #client=null; #fetch; #accounts=[]; #account=null; #epoch=0; #plan=null;
  constructor(fetchImpl){this.#fetch=fetchImpl;}
  get state(){return {connected:!!this.#client,accounts:this.#accounts.map(x=>({...x})),account:this.#account?{...this.#account}:null,mode:'read_only',canDeploy:false};}
  disconnect(){this.#epoch++;this.#client?.disconnect();this.#client=null;this.#accounts=[];this.#account=null;this.#plan=null;return this.state;}
  async connect(token){
    this.disconnect(); const epoch=this.#epoch; const candidate=new CloudflareReadClient(token,this.#fetch);
    try{await candidate.verify();const accounts=await candidate.accounts();if(epoch!==this.#epoch)fail('conflict','授权状态已变化',409);if(!accounts.items.length)fail('permission','未发现可访问的 Cloudflare 账户',403);this.#client=candidate;this.#accounts=accounts.items;this.#account=accounts.items.length===1&&accounts.complete?accounts.items[0]:null;return {...this.state,accountsComplete:accounts.complete};}
    catch(e){candidate.disconnect();throw e;}
  }
  select(id){validateAccount(id);const found=this.#accounts.find(x=>x.id===id);if(!this.#client||!found)fail('permission','只能选择已授权返回的账户',403);this.#epoch++;this.#plan=null;this.#account=found;return this.state;}
  #scope(){if(!this.#client||!this.#account)fail('authentication','请连接并选择账户',401);return {client:this.#client,id:this.#account.id,epoch:this.#epoch};}
  #still(scope){if(scope.epoch!==this.#epoch)fail('conflict','账户状态变化，请重新查询',409);}
  async workers(){const s=this.#scope();const r=await s.client.workers(s.id);this.#still(s);return r;}
  async versions(name){const s=this.#scope();const r=await s.client.versions(s.id,name);this.#still(s);return r;}
  async kv(){const s=this.#scope();const r=await s.client.kv(s.id);this.#still(s);return r;}
  async preflight(name){validateWorker(name);const s=this.#scope();await s.client.verify();this.#still(s);const workers=await s.client.workers(s.id);this.#still(s);const exists=workers.items.some(w=>w.name===name);let deployment=null,versions=[];if(exists){deployment=await s.client.deployment(s.id,name);this.#still(s);versions=await s.client.versions(s.id,name);this.#still(s);}return {account:s.id,name,token:'active',workerRead:'verified',exists,listingComplete:workers.complete,deployment,versions,writePermission:'unverified',costRisk:'unknown',ownership:'unverified',canDeploy:false,blockers:['只读权限验证不等于写权限','套餐及剩余额度未经核对','资源独立性及所有权未经核对','真实写入适配器未启用']};}
  async plan(name){
    validateWorker(name);const s=this.#scope();const list=await s.client.workers(s.id);this.#still(s);
    if(list.items.some(x=>x.name===name))fail('conflict','同名 Worker 已存在，不允许覆盖',409);
    const template='export default { async fetch() { return Response.json({ok:true,version:"r03"}); } };';
    const plan={id:randomUUID(),account:s.id,name,sourceDigest:createHash('sha256').update(template).digest('hex'),steps:['创建独立 Worker','上传健康检查模板','激活版本','HTTPS 版本核验'],nameCheck:list.complete?'not_found_in_list':'incomplete',costRisk:'unknown',writePermission:'unverified',status:'blocked',blockers:['当前仅开放只读契约，云端写入已关闭','真实套餐与可用额度尚未核验','创建 Worker 和 HTTPS 验证适配器尚未实测'],expiresAt:new Date(Date.now()+5*60*1000).toISOString()};this.#plan=plan;return structuredClone(plan);
  }
}
