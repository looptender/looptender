import {test} from 'node:test';
import assert from 'node:assert/strict';
import {createFakePluginHost,makeThreadResponse} from '@get-bb/plugin-sdk/testing';
import plugin from './server.ts';
import type {LoopView} from './server.ts';
const flush=async()=>{for(let i=0;i<60;i++)await Promise.resolve();};
const record=(id:string,hostId='host_example')=>({id,hostId,threadId:'thr_example',environmentId:'env_example',projectId:'proj_example',project:'/projects/example',provider:'codex',configPath:'/private/'+id+'/looptender.yaml',loop:id});
const state=(loop:string,control:unknown={})=>({loop,target:'primary',controlState:'enabled',control,window:'open',state:{},primaryAgent:{adapter:'bb',bbThread:'thr_example'}});
test('actual RPC bounds slow host, returns fast identities in source order and never exposes late replacement',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});let release!:(v:unknown)=>void;let seen:AbortSignal|undefined;const calls:string[]=[];
 const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:''},experimental_callHostRpc:async({input,signal})=>{
  const r=(input as {record:{id:string}}).record;calls.push(r.id);if(r.id==='slow'){seen=signal;return new Promise(resolve=>release=resolve);}return {code:0,data:state(r.id)};
 }});
 try {await bb.storage.kv.set('setups.v1',[record('slow'),record('fast-a','host_a'),record('fast-b','host_b')]);await plugin(bb);
 const pending=harness.behavior.callRpc('forThread',{threadId:'thr_example'});await flush();assert.deepEqual(calls,['slow','fast-a','fast-b']);t.mock.timers.tick(8000);await flush();const r=await pending as {loops:LoopView[];errors:string[]};assert.deepEqual(r.loops.map(x=>[x.loop,x.managedHostId]),[['fast-a','host_a'],['fast-b','host_b']]);assert.equal(seen?.aborted,true);assert.match(r.errors[0]!,/unavailable\/incomplete/);release({code:0,data:state('foreign')});await flush();assert.equal(r.loops.length,2);assert.ok(!JSON.stringify(r).includes('foreign'));
 }finally{await harness.lifecycle.dispose();}
});
test('actual projection preserves missing/contradictory control refusal and old omitted false compatibility',async()=>{
 const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:''},experimental_callHostRpc:async({input})=>{const id=(input as {record:{id:string}}).record.id;const data=state(id,id==='contradictory'?{completed:true}:{});if(id==='missing')delete (data as {control?:unknown}).control;return {code:0,data};}});
 try{await bb.storage.kv.set('setups.v1',['missing','contradictory','old'].map(x=>record(x)));await plugin(bb);const r=await harness.behavior.callRpc('forThread',{threadId:'thr_example'}) as {loops:LoopView[]};assert.ok(r.loops[0]!.details?.unparsed?.includes('control'));assert.ok(r.loops[1]!.details?.unparsed?.includes('controlState'));assert.equal(r.loops[2]!.details?.completed,false);const refused=await harness.behavior.callRpc('control',{configPath:record('old').configPath,managedId:'old',expectedThreadId:'thr_example',action:'resume'}) as {ok:boolean};assert.equal(refused.ok,false);}finally{await harness.lifecycle.dispose();}
});
test('oversized reference inventory is unavailable, never successful empty or path disclosure',async()=>{
 const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:'/private/example/'+ 'x'.repeat(65536)}});
 try{await plugin(bb);const r=await harness.behavior.callRpc('forThread',{threadId:'thr_example'}) as {loops:unknown[];errors:string[]};assert.deepEqual(r.loops,[]);assert.equal(r.errors.length,1);assert.ok(!JSON.stringify(r).includes('/private'));assert.match(r.errors[0]!,/not known absent/);}finally{await harness.lifecycle.dispose();}
});

test('UTF-8 reference bound refuses multibyte input before executing reads',async()=>{
 const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:'界'.repeat(22000)}});
 try{await plugin(bb);const r=await harness.behavior.callRpc('forThread',{threadId:'thr_example'}) as {loops:unknown[];errors:string[]};assert.deepEqual(r.loops,[]);assert.equal(r.errors.length,1);}finally{await harness.lifecycle.dispose();}
});
test('actual imported SDK reads retain four permits after abort until their promises settle',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});const releases:Array<(v:ReturnType<typeof makeThreadResponse>)=>void>=[];const signals:AbortSignal[]=[];let hosts=0;
 const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:''},sdk:{threads:{get:async({signal})=>{signals.push(signal!);return new Promise(resolve=>releases.push(resolve));}}},experimental_callHostRpc:async()=>{hosts++;throw Error('must not reach host');}});
 try{await bb.storage.kv.set('setups.v1',Array.from({length:4},(_,i)=>({...record('example_'+i),registryId:'loop_0123456789abcdef0123456789abcdef',registryStateDir:'/private/example/state'})));await plugin(bb);
 const first=harness.behavior.callRpc('forThread',{threadId:'thr_example'});await flush();assert.equal(releases.length,4);t.mock.timers.tick(8000);await flush();const failed=await first as {errors:string[]};assert.equal(failed.errors.length,1);assert.ok(signals.every(s=>s.aborted));
 const nextRead=harness.behavior.callRpc('forThread',{threadId:'thr_example'});await flush();assert.equal(releases.length,4);const next=await nextRead as {loops:unknown[];errors:string[]};assert.deepEqual(next.loops,[]);assert.equal(next.errors.length,1);assert.equal(releases.length,4);assert.equal(hosts,0);
 for(const release of releases)release(makeThreadResponse({id:'thr_example',environmentId:'env_example'}));await flush();assert.equal(hosts,0);assert.equal(harness.inspection.sdk.callsTo('environments.get').length,0);
 }finally{await harness.lifecycle.dispose();}
});
test('name-based CLI cannot select a fast matching loop while another reference is unavailable',async()=>{
 const operations:string[]=[];const {bb,harness}=createFakePluginHost({pluginId:'keepgoing',settings:{configs:''},experimental_callHostRpc:async({input})=>{const p=input as {record:{id:string};operation:string};operations.push(p.operation);if(p.record.id==='unavailable')throw Error('unavailable');return {code:0,data:state('example')};}});
 try{await bb.storage.kv.set('setups.v1',[record('fast'),record('unavailable')].map(r=>({...r,loop:'example'})));await plugin(bb);const result=await harness.behavior.runCli(['pause','example']);assert.deepEqual(operations,['status','status']);assert.equal(result.exitCode,1);assert.match(String(result.stderr),/incomplete/);}finally{await harness.lifecycle.dispose();}
});
