// Reference state machine for the future native deployment engine.
// Not connected to the read-only local HTTP service; writes require a separate verified adapter.
import { createHash, randomUUID } from 'node:crypto';

const transitions={draft:['validating'],validating:['validation_failed','plan_ready'],plan_ready:['awaiting_confirmation','cancelled'],awaiting_confirmation:['executing','conflict','cancelled'],executing:['uploaded','failed','recovery_required'],uploaded:['activated','failed','recovery_required'],activated:['verifying','recovery_required'],verifying:['verified','verification_pending','recovery_required'],verification_pending:['verifying','recovery_required'],recovery_required:['verification_pending','conflict']};
const digest=x=>createHash('sha256').update(JSON.stringify(x)).digest('hex');
const copy=x=>structuredClone(x);
export class DeploymentTask {
  #task; #journal=[]; #persist;
  constructor({accountId,name,sourceDigest,baseVersion=null},persist=()=>{}){
    this.#persist=persist;this.#task={id:randomUUID(),state:'draft',accountId,name,sourceDigest,baseVersion,planDigest:null,expiry:null,pendingWrite:null,remoteVersion:null,remoteDeployment:null,needsReconcile:false};this.#save('draft');
  }
  get snapshot(){return copy(this.#task);}
  get journal(){return copy(this.#journal);}
  #save(event,details={}){const entry={taskId:this.#task.id,state:this.#task.state,event,details,time:new Date().toISOString()};this.#persist(copy(this.#task),copy(entry));this.#journal.push(entry);}
  #move(to,event,fields={}){if(!transitions[this.#task.state]?.includes(to))throw Error('INVALID_TRANSITION');const old=this.#task;this.#task={...old,...fields,state:to};try{this.#save(event);}catch(e){this.#task=old;throw e;}}
  validate({permission,cost,complete,conflict,expiresAt}){
    this.#move('validating','validate');
    if(permission!=='write_verified'||cost!=='within_confirmed_limit'||complete!==true||conflict!==false||!Number.isFinite(expiresAt)||expiresAt<=Date.now()){this.#move('validation_failed','blocked');return null;}
    const t=this.#task,plan={accountId:t.accountId,name:t.name,sourceDigest:t.sourceDigest,baseVersion:t.baseVersion,expiresAt,steps:['upload','activate','verify']};const d=digest(plan);this.#move('plan_ready','plan_created',{planDigest:d,expiry:expiresAt});this.#move('awaiting_confirmation','review');return {...plan,digest:d};
  }
  confirm({approvedDigest,accountId,sourceDigest,baseVersion}){
    if(this.#task.state!=='awaiting_confirmation')throw Error('INVALID_TRANSITION');const t=this.#task;
    if(approvedDigest!==t.planDigest||accountId!==t.accountId||sourceDigest!==t.sourceDigest||baseVersion!==t.baseVersion||Date.now()>=t.expiry){this.#move('conflict','plan_changed');return false;}
    this.#move('executing','confirmed');return true;
  }
  cancel(){if(this.#task.pendingWrite)throw Error('RECONCILE_REQUIRED');this.#move('cancelled','cancelled');}
  // Persist write intent before the caller invokes any remote write.
  intent(kind){const t=this.#task;if(t.pendingWrite)throw Error('RECONCILE_REQUIRED');if(!((kind==='upload'&&t.state==='executing')||(kind==='activate'&&t.state==='uploaded')))throw Error('INVALID_STEP');const intent={id:randomUUID(),kind};this.#task={...t,pendingWrite:intent};try{this.#save('write_intent',intent);}catch(e){this.#task=t;throw e;}return copy(intent);}
  acknowledge(intentId,remoteId){const t=this.#task,p=t.pendingWrite;if(!p||p.id!==intentId||typeof remoteId!=='string'||!remoteId||remoteId.length>128)throw Error('INVALID_ACK');const fields=p.kind==='upload'?{remoteVersion:remoteId}:{remoteDeployment:remoteId};this.#move(p.kind==='upload'?'uploaded':'activated','write_ack',{...fields,pendingWrite:null});}
  uncertain(){if(!this.#task.pendingWrite)throw Error('NO_PENDING_WRITE');this.#move('recovery_required','ambiguous_write',{needsReconcile:true});}
  verification(result){if(['activated','verification_pending'].includes(this.#task.state))this.#move('verifying','verify');if(this.#task.state!=='verifying')throw Error('INVALID_TRANSITION');if(result?.httpStatus===200&&result?.observedVersion===this.#task.remoteVersion&&this.#task.remoteVersion)this.#move('verified','version_match');else this.#move('verification_pending','not_verified');}
  recover({confirmedRemoteVersion,confirmedRemoteDeployment}){if(this.#task.state!=='recovery_required')throw Error('INVALID_TRANSITION');if(typeof confirmedRemoteVersion!=='string'||typeof confirmedRemoteDeployment!=='string'||!confirmedRemoteVersion||!confirmedRemoteDeployment){this.#move('conflict','reconciliation_requires_review');return false;}this.#move('verification_pending','remote_state_observed',{remoteVersion:confirmedRemoteVersion,remoteDeployment:confirmedRemoteDeployment,pendingWrite:null,needsReconcile:false});return true;}
}
