import { test } from "node:test";
import assert from "node:assert/strict";
import { createStatusCache, statusAge, compactStatusFreshness, watchStatusReturn } from "./status-cache.ts";
import { JSDOM } from "jsdom";
const flush = async () => { for (let i=0;i<12;i++) await Promise.resolve(); };
function deferred<T>() { let resolve!: (v:T)=>void, reject!: (e:Error)=>void; const promise = new Promise<T>((r,j)=>{resolve=r;reject=j;});return {promise,resolve,reject}; }
type Row = { id: string; observed: number };
const result = (id: string, observed=1) => ({loops:[{id,observed}], errors:[] as string[]});
test("pending invalidations produce one trailing read; old and repeatedly invalidated responses cannot commit", async t => {
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const calls:ReturnType<typeof deferred<ReturnType<typeof result>>>[]=[];
 const c=createStatusCache<Row>(x=>x.id); const off=c.attach('t',()=>{const d=deferred<ReturnType<typeof result>>();calls.push(d);return d.promise;});
 c.refresh('t');await flush();for(let i=0;i<20;i++)c.refresh('t',true);assert.equal(calls.length,1);
 calls[0]!.resolve(result('old'));await flush();assert.equal(calls.length,2);assert.deepEqual(c.snapshot('t')!.loops,[]);
 c.refresh('t',true);calls[1]!.resolve(result('also-old'));await flush();assert.equal(calls.length,2);assert.deepEqual(c.snapshot('t')!.loops,[]);
 c.refresh('t');await flush();calls[2]!.resolve(result('new'));await flush();assert.deepEqual(c.snapshot('t')!.loops,result('new').loops);off();
});
test("failure and partial rows do not renew complete age or omitted observations; identities and complete removal",async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});let response=result('host-a');const c=createStatusCache<Row>(x=>x.id);const off=c.attach('t',async()=>response);
 c.refresh('t');await flush();assert.equal(c.snapshot('t')!.at,1000);t.mock.timers.tick(40000);
 response={loops:[{id:'host-b',observed:41}],errors:['missing a']};c.refresh('t',true);await flush();assert.deepEqual(c.snapshot('t')!.loops,[{id:'host-a',observed:1},{id:'host-b',observed:41}]);assert.equal(c.snapshot('t')!.at,1000);assert.match(statusAge(1000,true,false),/40s ago/);
 response={loops:[],errors:['omitted']};c.refresh('t',true);await flush();assert.equal(c.snapshot('t')!.loops.length,2);
 response={loops:[],errors:[]};c.refresh('t',true);await flush();assert.deepEqual(c.snapshot('t')!.loops,[]);assert.equal(c.snapshot('t')!.at,41000);off();
});
test("timeout keeps physical slot; unmount/remount fences old settlement and clears owned resources",async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});const old=deferred<ReturnType<typeof result>>();let n=0;const c=createStatusCache<Row>(x=>x.id,undefined,100);let off=c.attach('t',()=>{n++;return old.promise;});c.refresh('t');await flush();t.mock.timers.tick(100);assert.equal(c.snapshot('t')!.failed,true);assert.equal(c.snapshot('t')!.at,0);c.refresh('t',true);await flush();assert.equal(n,1);
 off();off=c.attach('t',async()=>{n++;return result('remount');});c.refresh('t');await flush();assert.equal(n,1);old.resolve(result('late'));await flush();assert.equal(n,2);assert.deepEqual(c.snapshot('t')!.loops,result('remount').loops);off();assert.equal(c.snapshot('t'),undefined);
});
test("rejected refresh retains successful observation age",async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});let fail=false;const c=createStatusCache<Row>(x=>x.id);const off=c.attach('t',async()=>{if(fail)throw Error('private');return result('a');});c.refresh('t');await flush();fail=true;t.mock.timers.tick(2000);c.refresh('t',true);await flush();assert.equal(c.snapshot('t')!.at,1000);assert.deepEqual(c.snapshot('t')!.loops,result('a').loops);assert.equal(c.snapshot('t')!.failed,true);off();
});
test("focus/pageshow/visible bursts coalesce and disposal cancels timers/listeners", t=>{
 t.mock.timers.enable({apis:['setTimeout']});const dom=new JSDOM('',{pretendToBeVisual:true});let reads=0;const off=watchStatusReturn(()=>reads++,dom.window as unknown as Window,dom.window.document);
 for(let i=0;i<20;i++){dom.window.dispatchEvent(new dom.window.Event('focus'));dom.window.dispatchEvent(new dom.window.Event('pageshow'));dom.window.document.dispatchEvent(new dom.window.Event('visibilitychange'));}
 t.mock.timers.tick(250);assert.equal(reads,1);dom.window.dispatchEvent(new dom.window.Event('focus'));off();t.mock.timers.tick(250);dom.window.dispatchEvent(new dom.window.Event('focus'));t.mock.timers.tick(250);assert.equal(reads,1);dom.window.close();
});
test('partial duplicate identity never renews complete age; different threads never share evidence',async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});let response=result('a');const c=createStatusCache<Row>(x=>x.id);const off=c.attach('one',async()=>response),other=c.attach('two',async()=>({loops:[],errors:[]}));c.refresh('one');c.refresh('two');await flush();t.mock.timers.tick(3000);response={loops:[{id:'a',observed:4},{id:'a',observed:5}],errors:[]};c.refresh('one',true);await flush();assert.equal(c.snapshot('one')!.at,1000);assert.equal(c.snapshot('one')!.failed,true);assert.deepEqual(c.snapshot('one')!.loops,result('a').loops);assert.deepEqual(c.snapshot('two')!.loops,[]);off();other();
});
test('last unmount before queued microtask skips orphan loader and settles cleanly',async()=>{
 let calls=0,remountCalls=0;const c=createStatusCache<Row>(x=>x.id);
 const off=c.attach('t',async()=>{calls++;return result('orphan');});
 c.refresh('t');off();await flush();
 assert.equal(calls,0);assert.equal(c.snapshot('t'),undefined);
 const off2=c.attach('t',async()=>{calls++;return result('first');});
 const off3=c.attach('t',async()=>{remountCalls++;return result('second');});
 c.refresh('t');off2();off3();
 const off4=c.attach('t',async()=>{remountCalls++;return result('active');});
 c.refresh('t');await flush();
 assert.equal(calls,0);assert.equal(remountCalls,1);assert.deepEqual(c.snapshot('t')!.loops,result('active').loops);off4();
});

test('compactStatusFreshness omits inline text when fresh and surfaces concise status when stale, refreshing, unread or failed', () => {
 const at = 1_000_000;
 assert.equal(compactStatusFreshness(at, false, false, at + 4_000), "");
 assert.equal(compactStatusFreshness(at, false, false, at + 25_000), "");
 assert.equal(compactStatusFreshness(at, false, true, at + 4_000), "Refreshing");
 assert.equal(compactStatusFreshness(at, false, false, at + 30_000), "Stale (30s)");
 assert.equal(compactStatusFreshness(at, false, true, at + 30_000), "Stale (30s) · refreshing");
 assert.equal(compactStatusFreshness(0, false, false, at), "Not yet read");
 assert.equal(compactStatusFreshness(0, false, true, at), "Refreshing");
 assert.equal(compactStatusFreshness(at, false, false, at - 5_000), "Freshness unavailable");
 assert.equal(compactStatusFreshness(at, false, true, at - 5_000), "Freshness unavailable · refreshing");
 assert.equal(compactStatusFreshness(at, true, false, at + 40_000), "Refresh failed (40s old)");
 assert.equal(compactStatusFreshness(at, true, true, at + 40_000), "Refresh failed (40s old) · refreshing");
 assert.equal(compactStatusFreshness(0, true, false, at), "Refresh failed");
});
