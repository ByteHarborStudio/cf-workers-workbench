#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]
use serde::Serialize;
use serde_json::Value;
use std::{sync::Mutex, time::Duration};
use tauri::{Manager,State};
use zeroize::Zeroizing;
mod journal;
use journal::{Event,Journal};

const API: &str="https://api.cloudflare.com/client/v4";
#[derive(Clone,Serialize)] struct Account { id:String, name:String }
#[derive(Serialize)] struct Session { accounts:Vec<Account>, account:Option<Account> }
#[derive(Serialize)] struct Worker { name:String, modified:String }
#[derive(Serialize)] struct WorkerList { items:Vec<Worker>, complete:bool }
#[derive(Default)] struct Auth { token:Option<Zeroizing<String>>, accounts:Vec<Account>, selected:Option<Account>, epoch:u64 }
struct AppState { auth:Mutex<Auth>, client:reqwest::Client, journal:Mutex<Journal> }
#[derive(Serialize)] struct Version {id:String,created:String,source:String}
#[derive(Serialize)] struct Kv {id:String,title:String}
#[derive(Serialize)] struct KvList {items:Vec<Kv>,complete:bool}
#[derive(Serialize)] struct DeploymentVersion {id:String,percentage:Option<f64>}
#[derive(Serialize)] struct Deployment {id:String,versions:Vec<DeploymentVersion>}
#[derive(Serialize)] struct Preflight {account:String,name:String,exists:bool,listing_complete:bool,deployment:Option<Deployment>,versions:Vec<Version>,can_deploy:bool,blockers:Vec<String>}
fn safe_id(s:&str)->bool{s.len()==32&&s.bytes().all(|b|b.is_ascii_hexdigit())}
fn safe_worker(s:&str)->bool{let b=s.as_bytes();!b.is_empty()&&b.len()<=57&&b[0]!=b'-'&&b[b.len()-1]!=b'-'&&b.iter().all(|v|v.is_ascii_lowercase()||v.is_ascii_digit()||*v==b'-')}
fn public(a:&Auth)->Session{Session{accounts:a.accounts.clone(),account:a.selected.clone()}}
fn lock(s:&AppState)->Result<std::sync::MutexGuard<'_,Auth>,String>{s.auth.lock().map_err(|_|"会话不可用".into())}
fn clear(a:&mut Auth){a.epoch=a.epoch.wrapping_add(1);a.token=None;a.accounts.clear();a.selected=None;}
async fn get(s:&AppState,token:&str,path:&str)->Result<Value,String>{let r=s.client.get(format!("{API}{path}")).bearer_auth(token).send().await.map_err(|_|"Cloudflare API 网络连接失败".to_string())?;let status=r.status();let body:Value=r.json().await.map_err(|_|"API 返回格式异常".to_string())?;if !status.is_success()||body["success"].as_bool()!=Some(true){return Err(format!("Cloudflare API 请求未通过，HTTP {}",status.as_u16()));}Ok(body)}
async fn pages(s:&AppState,token:&str,path:&str)->Result<(Vec<Value>,bool),String>{let mut items=Vec::new();for page in 1..=5{let b=get(s,token,&format!("{path}?page={page}&per_page=50")).await?;let list=b["result"].as_array().ok_or("返回结果不是数组")?;items.extend(list.iter().cloned());let done=if let Some(total)=b["result_info"]["total_pages"].as_u64(){page>=total}else if let Some(total)=b["result_info"]["total_count"].as_u64(){items.len() as u64>=total}else{list.len()<50};if done{return Ok((items,true));}}Ok((items,false))}
#[tauri::command] async fn connect(token:String,state:State<'_,AppState>)->Result<Session,String>{let token=Zeroizing::new(token);let epoch={let mut a=lock(&state)?;clear(&mut a);a.epoch};if token.len()<20||token.len()>256||!token.bytes().all(|b|b.is_ascii_alphanumeric()||b==b'_'||b==b'-'){return Err("API Token 格式无效".into());}let b=get(&state,&token,"/user/tokens/verify").await?;if b["result"]["status"].as_str()!=Some("active"){return Err("Token 未处于有效状态".into());}let (list,complete)=pages(&state,&token,"/accounts").await?;let accounts:Vec<Account>=list.iter().filter_map(|v|{let id=v["id"].as_str()?;if !safe_id(id){return None;}Some(Account{id:id.into(),name:v["name"].as_str().unwrap_or("未命名账户").chars().take(200).collect()})}).collect();if accounts.is_empty(){return Err("未发现可访问账户".into());}let mut a=lock(&state)?;if a.epoch!=epoch{return Err("授权状态已变化".into());}a.token=Some(token);a.selected=if accounts.len()==1&&complete{Some(accounts[0].clone())}else{None};a.accounts=accounts;Ok(public(&a))}
#[tauri::command] fn disconnect(state:State<'_,AppState>)->Result<(),String>{let mut a=lock(&state)?;clear(&mut a);Ok(())}
#[tauri::command] fn select_account(id:String,state:State<'_,AppState>)->Result<Session,String>{let mut a=lock(&state)?;let found=a.accounts.iter().find(|x|x.id==id).cloned().ok_or("账户未授权")?;a.selected=Some(found);a.epoch=a.epoch.wrapping_add(1);Ok(public(&a))}
#[tauri::command] async fn list_workers(state:State<'_,AppState>)->Result<WorkerList,String>{let (token,id,epoch)={let a=lock(&state)?;(Zeroizing::new(a.token.as_ref().ok_or("请连接账户")?.to_string()),a.selected.as_ref().ok_or("请选择账户")?.id.clone(),a.epoch)};let (list,complete)=pages(&state,&token,&format!("/accounts/{id}/workers/scripts")).await?;if lock(&state)?.epoch!=epoch{return Err("账户状态变化，请重新查询".into());}let items=list.iter().filter_map(|x|Some(Worker{name:x["id"].as_str()?.chars().take(100).collect(),modified:x["modified_on"].as_str().unwrap_or("").chars().take(100).collect()})).collect();Ok(WorkerList{items,complete})}
fn scope(s:&AppState)->Result<(Zeroizing<String>,String,u64),String>{let a=lock(s)?;Ok((Zeroizing::new(a.token.as_ref().ok_or("请连接账户")?.to_string()),a.selected.as_ref().ok_or("请选择账户")?.id.clone(),a.epoch))}
fn still(s:&AppState,epoch:u64)->Result<(),String>{if lock(s)?.epoch!=epoch{return Err("账户状态变化，请重新查询".into())}Ok(())}
fn text(v:&Value,max:usize)->String{v.as_str().unwrap_or("").chars().take(max).collect()}
async fn versions(s:&AppState,token:&str,account:&str,name:&str)->Result<Vec<Version>,String>{if !safe_worker(name){return Err("Worker 名称无效".into())}let b=get(s,token,&format!("/accounts/{account}/workers/scripts/{name}/versions?page=1&per_page=25")).await?;let a=b["result"]["items"].as_array().or_else(||b["result"].as_array()).ok_or("版本列表格式异常")?;Ok(a.iter().map(|x|Version{id:text(&x["id"],100),created:text(&x["metadata"]["created_on"],100),source:text(&x["metadata"]["source"],100)}).collect())}
#[tauri::command] async fn list_versions(name:String,state:State<'_,AppState>)->Result<Vec<Version>,String>{let(token,account,epoch)=scope(&state)?;let r=versions(&state,&token,&account,&name).await?;still(&state,epoch)?;Ok(r)}
#[tauri::command] async fn list_kv(state:State<'_,AppState>)->Result<KvList,String>{let(token,account,epoch)=scope(&state)?;let(items,complete)=pages(&state,&token,&format!("/accounts/{account}/storage/kv/namespaces")).await?;still(&state,epoch)?;Ok(KvList{items:items.iter().map(|x|Kv{id:text(&x["id"],100),title:text(&x["title"],200)}).collect(),complete})}
#[tauri::command] async fn preflight(name:String,state:State<'_,AppState>)->Result<Preflight,String>{
    if !safe_worker(&name){return Err("Worker 名称无效".into())}
    let(token,account,epoch)=scope(&state)?;
    let v=get(&state,&token,"/user/tokens/verify").await?;if v["result"]["status"].as_str()!=Some("active"){return Err("Token 不再有效".into())}still(&state,epoch)?;
    let(list,complete)=pages(&state,&token,&format!("/accounts/{account}/workers/scripts")).await?;still(&state,epoch)?;
    let exists=list.iter().any(|x|x["id"].as_str()==Some(name.as_str()));let(mut deployment,mut vs)=(None,Vec::new());
    if exists{let d=get(&state,&token,&format!("/accounts/{account}/workers/scripts/{name}/deployments")).await?;still(&state,epoch)?;let ds=d["result"]["deployments"].as_array().ok_or("部署列表格式异常")?;if let Some(x)=ds.first(){let id=x["id"].as_str().ok_or("部署 ID 缺失")?;let vers=x["versions"].as_array().ok_or("部署版本格式异常")?;deployment=Some(Deployment{id:id.into(),versions:vers.iter().map(|n|DeploymentVersion{id:text(&n["version_id"],100),percentage:n["percentage"].as_f64()}).collect()});}vs=versions(&state,&token,&account,&name).await?;still(&state,epoch)?;}
    {let a=lock(&state)?;if a.epoch!=epoch{return Err("账户状态变化".into())}state.journal.lock().map_err(|_|"任务记录不可用")?.record(&account,&name,"preflight","blocked").map_err(|_|"任务记录保存失败")?;}
    Ok(Preflight{account,name,exists,listing_complete:complete,deployment,versions:vs,can_deploy:false,blockers:vec!["写权限尚未核验".into(),"套餐及费用额度未知".into(),"资源归属尚未核验".into(),"真实云端写入未开放".into()]})
}
#[tauri::command] fn list_events(state:State<'_,AppState>)->Result<Vec<Event>,String>{let a=lock(&state)?;let account=&a.selected.as_ref().ok_or("请选择账户")?.id;state.journal.lock().map_err(|_|"任务记录不可用".to_string())?.list(account).map_err(|_|"读取任务记录失败".into())}
fn main(){let client=reqwest::Client::builder().redirect(reqwest::redirect::Policy::none()).timeout(Duration::from_secs(15)).build().expect("HTTPS client");tauri::Builder::default().setup(move|app|{let dir=app.path().app_data_dir()?;std::fs::create_dir_all(&dir)?;let journal=Journal::open(&dir.join("workbench.sqlite"))?;app.manage(AppState{auth:Mutex::new(Auth::default()),client:client.clone(),journal:Mutex::new(journal)});Ok(())}).invoke_handler(tauri::generate_handler![connect,disconnect,select_account,list_workers,list_versions,list_kv,preflight,list_events]).run(tauri::generate_context!()).expect("desktop build failed");}
#[cfg(test)] mod tests{use super::*;#[test]fn name_validation(){assert!(safe_worker("worker-01"));assert!(!safe_worker("../worker"));assert!(!safe_worker("a-"));assert!(!safe_worker("A"));assert!(!safe_worker(""));assert!(!safe_worker(&"a".repeat(58)));}}

