import {test} from 'node:test';
import assert from 'node:assert/strict';
import {createStatusReads} from './status-reads.ts';
const flush=async()=>{for(let i=0;i<16;i++)await Promise.resolve();};
function deferred<T>(){let resolve!:(v:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve};}
test('slow first read cannot erase fast rows; deadline preserves source order and fences late completion',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});const c=createStatusReads(3,64,100);const slow=deferred<string>();const middle=deferred<string>();let signal!:AbortSignal;
 const p=c.read(async()=>[s=>{signal=s;return slow.promise;},()=>middle.promise,async()=> 'third']);await flush();middle.resolve('second');await flush();t.mock.timers.tick(100);const r=await p;assert.deepEqual(r,{values:['second','third'],unavailable:1});assert.equal(signal.aborted,true);slow.resolve('late');await flush();assert.deepEqual(r.values,['second','third']);c.dispose();
});
test('status and inventory promises keep physical permits after timeout and dispose; no new work',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});const c=createStatusReads(1,64,100);const inventory=deferred<Array<()=>Promise<string>>>();let called=0;
 const p=c.read(()=>inventory.promise);await flush();t.mock.timers.tick(100);assert.equal((await p).unavailable,1);assert.equal((await c.read(async()=>{called++;return [];})).unavailable,1);assert.equal(called,0);inventory.resolve([]);await flush();
 const slow=deferred<string>();const q=c.read(async()=>[()=>slow.promise]);await flush();t.mock.timers.tick(100);await q;assert.equal((await c.read(async()=>{called++;return [];})).unavailable,1);assert.equal(called,0);slow.resolve('late');await flush();assert.deepEqual(await c.read(async()=>[async()=> 'new']),{values:['new'],unavailable:0});
 const d=deferred<string>();const pending=c.read(async()=>[()=>d.promise]);await flush();c.dispose();assert.equal((await pending).unavailable,1);assert.equal((await c.read(async()=>[])).unavailable,1);d.resolve('late');await flush();
});
test('bounded deterministic admission counts duplicates and omissions even with zero matches',async()=>{
 const c=createStatusReads(4,64,1000);const selected:number[]=[];const r=await c.read(async()=>Array.from({length:66},(_,i)=>async()=>{selected.push(i);return null;}));assert.deepEqual(selected,Array.from({length:64},(_,i)=>i));assert.deepEqual(r,{values:[],unavailable:2});c.dispose();
});
test('completion order never changes source order; rejected and aborted discovery are unavailable',async()=>{
 const c=createStatusReads();const a=deferred<string>();const p=c.read(async()=>[()=>a.promise,async()=> 'b',async()=>{throw Error('private');}]);await flush();a.resolve('a');assert.deepEqual(await p,{values:['a','b'],unavailable:1});assert.deepEqual(await c.read(async()=>{throw Error('private');}),{values:[],unavailable:1});c.dispose();
});
test('concurrent callers share the physical bound including SDK inventory; rejection settles capacity',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});const c=createStatusReads(2,64,100);const a=deferred<Array<()=>Promise<string>>>(), b=deferred<Array<()=>Promise<string>>>();let reads=0;
 const first=c.read(()=>a.promise),second=c.read(()=>b.promise);await flush();assert.deepEqual(await c.read(async()=>{reads++;return[];}),{values:[],unavailable:1});assert.equal(reads,0);t.mock.timers.tick(100);await Promise.all([first,second]);assert.equal((await c.read(async()=>[])).unavailable,1);a.resolve([]);b.resolve([]);await flush();assert.deepEqual(await c.read(async()=>[]),{values:[],unavailable:0});c.dispose();
});
