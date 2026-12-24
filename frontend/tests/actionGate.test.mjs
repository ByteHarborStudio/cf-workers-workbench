import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import ts from 'typescript';
const code=ts.transpileModule(fs.readFileSync(new URL('../src/actionGate.ts',import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.ESNext,target:ts.ScriptTarget.ES2022}}).outputText;
const {ActionGate}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'));

test('synchronous cross-panel exclusion before React rerender',()=>{
 const signals=[];const gate=new ActionGate(v=>signals.push(v));
 const publish=gate.acquire();assert.ok(publish);assert.equal(gate.busy,true);
 for(let i=0;i<4;i++)assert.equal(gate.acquire(),null);
 publish();assert.equal(gate.busy,false);assert.deepEqual(signals,[true,false]);
});
test('stale release cannot unlock another action and failure releases gate',async()=>{
 const gate=new ActionGate(()=>{});const first=gate.acquire();first();
 const second=gate.acquire();first();assert.equal(gate.busy,true);assert.equal(gate.acquire(),null);
 try{await Promise.reject(new Error('test rejection'))}catch{}finally{second()}
 assert.equal(gate.busy,false);const third=gate.acquire();assert.ok(third);third();
});
