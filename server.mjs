import http from 'node:http';
import { readFile } from 'node:fs/promises';
import { randomBytes, timingSafeEqual } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { Workspace, AppError } from './core.mjs';
import { LocalLab } from './lab.mjs';
import { mkdirSync } from 'node:fs';

const assets={'/':['index.html','text/html; charset=utf-8'],'/app.js':['app.js','application/javascript; charset=utf-8'],'/style.css':['style.css','text/css; charset=utf-8'],'/lab':['lab.html','text/html; charset=utf-8'],'/lab.js':['lab.js','application/javascript; charset=utf-8']};
function send(res,status,value){res.writeHead(status,{'Content-Type':'application/json; charset=utf-8'});res.end(JSON.stringify(value));}
async function json(req){if(req.headers['content-type']!=='application/json')throw new AppError('input','只接受 JSON 请求',415);let count=0,chunks=[];for await(const chunk of req){count+=chunk.length;if(count>4096)throw new AppError('input','请求超过大小限制',413);chunks.push(chunk);}try{const body=JSON.parse(Buffer.concat(chunks).toString('utf8'));if(!body||typeof body!=='object'||Array.isArray(body))throw Error();return body;}catch{throw new AppError('input','请求格式无效',400);}}
function safeEqual(a,b){if(typeof a!=='string'||! /^[a-f0-9]{64}$/.test(a))return false;return timingSafeEqual(Buffer.from(a),Buffer.from(b));}
export async function startServer({port=0,fetchImpl,labPath,labOptions}={}){
  const workspace=new Workspace(fetchImpl), nonce=randomBytes(32).toString('hex'),lab=labPath?new LocalLab(labPath,labOptions):null;let origin;
  const server=http.createServer(async(req,res)=>{
    res.setHeader('Cache-Control','no-store');res.setHeader('X-Content-Type-Options','nosniff');res.setHeader('Referrer-Policy','no-referrer');res.setHeader('Content-Security-Policy',"default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'");res.setHeader('Cross-Origin-Resource-Policy','same-origin');
    try{
      if(req.headers.host!==new URL(origin).host)throw new AppError('security','拒绝非本地访问',403);
      if(req.method==='GET'&&Object.hasOwn(assets,req.url)){
        const [name,type]=assets[req.url];let body=await readFile(new URL('./public/'+name,import.meta.url),'utf8');if(req.url==='/'||req.url==='/lab')body=body.replace('__SESSION_NONCE__',nonce);res.writeHead(200,{'Content-Type':type});res.end(body);return;
      }
      if(req.method!=='POST'||!req.url.startsWith('/api/'))throw new AppError('not_found','未知操作',404);
      if(req.headers.origin!==origin||!safeEqual(req.headers['x-workspace-nonce'],nonce))throw new AppError('security','请求来源未经授权',403);
      const b=await json(req);let result;
      if(req.url.startsWith('/api/lab/')&&!lab)throw new AppError('not_found','本地部署实验未启用',404);
      switch(req.url){
        case '/api/lab/state':result=lab.state();break;
        case '/api/lab/plan':result=lab.plan(b);break;
        case '/api/lab/execute':result=await lab.execute(b);break;
        case '/api/lab/reconcile':result=await lab.reconcile();break;
        case '/api/connect':result=await workspace.connect(b.token);break;
        case '/api/disconnect':result=workspace.disconnect();break;
        case '/api/state':result=workspace.state;break;
        case '/api/select':result=workspace.select(b.id);break;
        case '/api/workers':result=await workspace.workers();break;
        case '/api/versions':result=await workspace.versions(b.name);break;
        case '/api/kv':result=await workspace.kv();break;
        case '/api/preflight':result=await workspace.preflight(b.name);break;
        case '/api/plan':result=await workspace.plan(b.name);break;
        default:throw new AppError('not_found','未开放此操作',404);
      }
      send(res,200,{ok:true,result});
    } catch(e){const known=e instanceof AppError;send(res,known?e.status:500,{ok:false,error:{category:known?e.category:'internal',message:known?e.message:'本地服务发生未知错误',cfCode:known?e.cfCode:null}});}
  });
  server.requestTimeout=20000;server.headersTimeout=10000;
  await new Promise((resolve,reject)=>{server.once('error',reject);server.listen(port,'127.0.0.1',resolve);});origin=`http://127.0.0.1:${server.address().port}`;
  return {origin,close:async()=>{workspace.disconnect();server.closeAllConnections();await new Promise(r=>server.close(r));lab?.close();}};
}
if(process.argv[1]&&resolve(process.argv[1])===fileURLToPath(import.meta.url)){
  const data=fileURLToPath(new URL('./data/',import.meta.url));mkdirSync(data,{recursive:true});const app=await startServer({labPath:resolve(data,'lab.sqlite')});console.log(`Workers 工作台 R03.2：${app.origin}`);console.log(`本地部署实验：${app.origin}/lab（不连接云端）`);console.log('使用浏览器打开此地址。按 Ctrl+C 断开并清除会话。');
  for(const signal of ['SIGINT','SIGTERM'])process.once(signal,async()=>{await app.close();process.exit(0);});
}
