import test from "node:test";
import assert from "node:assert/strict";
import { observeSharedPathsMembership, closeSharedPathsMembership, sharedPathsQuery, type SharedPathsSDK } from "./shared-paths-controller.ts";
import type { SetupRecord } from "./setup-contract.ts";

const record: SetupRecord = { id: "record-example", threadId: "thr_primary", environmentId: "env_primary", projectId: "project_example", hostId: "host_example", project: "/fiction/primary", provider: "example", configPath: "/fiction/loop.yaml", loop: "example" };
function thread(id: string, archived = false) {
  return { id, parentThreadId: id === record.threadId ? "thr_upstream" : record.threadId, projectId: record.projectId, environmentId: id === record.threadId ? record.environmentId : "env_" + id, archivedAt: archived ? 1 : null, deletedAt: null, status: "idle" };
}
function fixture(children = 2, archived = 0) {
  const primary = thread(record.threadId);
  const rows = Array.from({ length: children }, (_, i) => thread("thr_child" + i));
  rows.push(...Array.from({ length: archived }, (_, i) => thread("thr_archived" + i, true)));
  const calls: Array<Record<string, unknown>> = [];
  const impl = {
    threads: {
      list: async (args: { archived: boolean; offset: number; limit: number }) => { calls.push({ ...args }); return rows.filter(t => (t.archivedAt !== null) === args.archived).slice(args.offset, args.offset + Math.min(1, args.limit)); },
      get: async ({ threadId }: { threadId: string }) => structuredClone(threadId === primary.id ? primary : rows.find(t => t.id === threadId)),
    },
    environments: { get: async ({ environmentId }: { environmentId: string }) => ({ id: environmentId, projectId: record.projectId, hostId: record.hostId, status: "ready", lifecycle: { phase: "active" }, hostLifecycle: "active", isGitRepo: true, path: environmentId === record.environmentId ? record.project : "/fiction/" + environmentId }) },
    hosts: { get: async () => ({ id: record.hostId, status: "connected", lifecycle: { phase: "active" } }) },
  };
  return { sdk: impl as unknown as SharedPathsSDK, impl, rows, primary, calls };
}
const signal = () => new AbortController().signal;
test("shared paths pages both archive branches through empty and preserves primary actual parent", async () => {
  const f = fixture(2, 1);
  const r = await observeSharedPathsMembership(f.sdk, record, () => 20000, signal());
  assert.equal(r.members.length, 3); assert.equal(r.members[0].parentThreadId, "thr_upstream"); assert.equal(r.excluded.length, 1);
  assert.deepEqual(f.calls.map(c => [c.archived, c.offset]), [[false, 0], [false, 1], [false, 2], [true, 0], [true, 1]]);
  for (const c of f.calls) { assert.equal(c.includeHidden, true); assert.equal(c.parentThreadId, record.threadId); assert.equal(c.projectId, record.projectId); }
  await closeSharedPathsMembership(f.sdk, record, r, () => 20000, signal());
  f.rows[0].environmentId = "env_changed";
  await assert.rejects(closeSharedPathsMembership(f.sdk, record, r, () => 20000, signal()), /unavailable/);
});
test("shared paths caps total members including primary", async () => {
  assert.equal((await observeSharedPathsMembership(fixture(31).sdk, record, () => 20000, signal())).members.length, 32);
  await assert.rejects(observeSharedPathsMembership(fixture(32).sdk, record, () => 20000, signal()));
});
test("shared paths listed cap requires empty EOF even at equality", async () => {
  const f = fixture(0, 200);
  const r = await observeSharedPathsMembership(f.sdk, record, () => 20000, signal());
  assert.equal(r.excluded.length, 200); assert.equal(f.calls.at(-1)?.limit, 1); assert.equal(f.calls.at(-1)?.offset, 200);
  await assert.rejects(observeSharedPathsMembership(fixture(0, 201).sdk, record, () => 20000, signal()));
});
test("shared paths refuses duplicate pages, malformed arrays and unknown identity/lifecycle", async () => {
  for (const change of [
    (f: ReturnType<typeof fixture>) => { f.impl.threads.list = async () => [f.rows[0]]; },
    (f: ReturnType<typeof fixture>) => { f.impl.threads.list = async () => ({ threads: [] }) as never; },
    (f: ReturnType<typeof fixture>) => { f.rows[0].parentThreadId = "thr_other"; },
    (f: ReturnType<typeof fixture>) => { f.rows[0].archivedAt = undefined as never; },
    (f: ReturnType<typeof fixture>) => { f.rows[0].status = "unknown"; },
    (f: ReturnType<typeof fixture>) => { f.impl.hosts.get = async () => ({ id: record.hostId, status: "disconnected", lifecycle: { phase: "active" } }); },
    (f: ReturnType<typeof fixture>) => { f.primary.environmentId = "env_wrong"; },
  ]) { const f = fixture(); change(f); await assert.rejects(observeSharedPathsMembership(f.sdk, record, () => 20000, signal())); }
});
test("shared paths re-resolves show identities rather than trusting list", async () => {
  const f = fixture();
  const get = f.impl.threads.get;
  f.impl.threads.get = async args => { const t = await get(args); assert.ok(t); if (t.id !== record.threadId) t.projectId = "other"; return t; };
  await assert.rejects(observeSharedPathsMembership(f.sdk, record, () => 20000, signal()));
});
test("shared paths total expiry and cancellation refuse without retry", async () => {
  let calls = 0;
  await assert.rejects(sharedPathsQuery(async () => { calls++; return 1; }, () => 0, signal())); assert.equal(calls, 0);
  const ctl = new AbortController(); let resolve!: (v: number) => void;
  const p = sharedPathsQuery(() => { calls++; return new Promise<number>(r => { resolve = r; }); }, () => 20000, ctl.signal);
  await Promise.resolve(); ctl.abort(); await assert.rejects(p); resolve(1); assert.equal(calls, 1);
  let remaining = 20;
  await assert.rejects(sharedPathsQuery(async () => { remaining = 0; return 1; }, () => remaining, signal()));
});

import { sharedPathsCLI, type SharedPathsDependencies } from "./shared-paths-controller.ts";
import { sharedPathsDigest, sharedPathsCollectRequest } from "./shared-paths-contract.ts";
function consumer() {
  const f=fixture(1), calls:string[]=[], token="a".repeat(64), sources="b".repeat(64);
  let time=0, records:unknown=[record], executable="fictional-program";
  const deps:SharedPathsDependencies={sdk:f.sdk,records:async()=>structuredClone(records),executable:async()=>executable,now:()=>time,attempt:()=>"attempt-example",
    call:async(mode,request,options)=>{
      calls.push(mode);assert.equal(options.hostId,record.hostId);assert.equal(request.executable,executable);
      if(mode==="describe")return {version:1,outcome:"available",requestDigest:sharedPathsDigest(request),token,sources,repositories:[{index:1}],selection:[1]};
      if(mode==="validate")return {version:1,outcome:"available",requestDigest:sharedPathsDigest(request),token};
      const c=sharedPathsCollectRequest.parse(request);
      return {version:1,outcome:"available",attempt:c.attempt,requestDigest:sharedPathsDigest(c),describeToken:token,sources,membershipDigest:c.membershipDigest,bases:c.bases,scope:"tracked_net_from_explicit_common_base",consistency:"bracketed_best_effort",coverage:"complete",memberCount:2,pairs:[{a:"L1",b:"L2",count:0,relationship:"independent"}],interval:{startedUnixMs:1000,finishedUnixMs:1001,elapsedMs:1}};
    }};
  const args=["--record",record.id,"--host",record.hostId,"--json","--describe-token",token,"--sources",sources,"--base",`1:${"c".repeat(40)}`];
  return {f,deps,calls,args,setTime:(v:number)=>{time=v;},setRecords:(v:unknown)=>{records=v;},setExecutable:(v:string)=>{executable=v;}};
}
test("shared paths CLI connected explicit-host flow and frozen private map",async()=>{
  for(const privateMap of [false,true]){
    const f=consumer();const result=await sharedPathsCLI(f.deps,[...f.args,...(privateMap?["--identifiers"]:[])]);
    assert.equal(result.exitCode,0,result.stdout);assert.deepEqual(f.calls,["validate","collect","validate"]);
    const data=JSON.parse(result.stdout);assert.equal(data.memberCount,2);assert.equal(data.pairs[0].count,0);
    if(privateMap)assert.deepEqual(data.identifiers,[{label:"L1",threadId:record.threadId,role:"primary"},{label:"L2",threadId:f.f.rows[0].id,role:"child"}]);
    else for(const privateValue of [record.threadId,record.project,record.hostId,"a".repeat(64),"b".repeat(64),"attempt-example"])assert.ok(!result.stdout.includes(privateValue));
  }
  const f=consumer(),r=await sharedPathsCLI(f.deps,["--describe","--record",record.id,"--host",record.hostId,"--json"]);assert.equal(r.exitCode,0);assert.deepEqual(f.calls,["describe"]);
});
test("shared paths CLI refuses usage without SDK or dispatch and hides supplied arguments",async()=>{
  for(const extra of [["--unknown","private-secret"],["--json"],["--base",`1:${"c".repeat(40)}`]]){
    const f=consumer();let reads=0;f.deps.records=async()=>{reads++;throw Error("private-secret");};const r=await sharedPathsCLI(f.deps,[...f.args,...extra]);assert.equal(r.exitCode,2);assert.equal(reads,0);assert.equal(f.calls.length,0);assert.ok(!r.stdout.includes("private-secret"));
  }
});
test("shared paths CLI supplied token is never adopted from host and unknown dispatch never retries",async()=>{
  for(const kind of ["token","throw","pairs","binding"]) {
    const f=consumer(),call=f.deps.call;
    f.deps.call=async(...a)=>{const r=await call(...a) as Record<string,unknown>;if(kind==="throw")throw Error("private detail");if(kind==="token")r.token="d".repeat(64);if(a[0]==="collect"){if(kind==="pairs")r.pairs=[];if(kind==="binding")r.sources="0".repeat(64);}return r;};
    const r=await sharedPathsCLI(f.deps,[...f.args,"--identifiers"]);assert.equal(r.exitCode,1);assert.ok(!r.stdout.includes("identifiers"));assert.ok(!r.stdout.includes("private detail"));assert.deepEqual(f.calls,kind==="token"||kind==="throw"?["validate"]:["validate","collect"]);
  }
});
test("shared paths CLI closing roster, saved record and executable change withhold all output",async()=>{
  for(const kind of ["roster","record","executable","closing-token","deadline"]) {
    const f=consumer(),call=f.deps.call;
    f.deps.call=async(...a)=>{const r=await call(...a) as Record<string,unknown>;if(a[0]==="collect"){
      if(kind==="roster")f.f.rows[0].status="unknown";
      if(kind==="record")f.setRecords([{...record,loop:"changed"}]);
      if(kind==="executable")f.setExecutable("changed");
      if(kind==="deadline")f.setTime(20000);
    }if(kind==="closing-token"&&f.calls.length===3)r.token="e".repeat(64);return r;};
    const r=await sharedPathsCLI(f.deps,[...f.args,"--identifiers"]);assert.equal(r.exitCode,1,kind);const v=JSON.parse(r.stdout);assert.deepEqual(Object.keys(v).sort(),["code","outcome","version"]);
  }
});
test("shared paths CLI final serialization deadline equality refuses complete result",async()=>{
  const f=consumer();let afterClosing=false, checks=0;const call=f.deps.call;
  f.deps.call=async(...a)=>{const r=await call(...a);if(f.calls.length===3)afterClosing=true;return r;};
  // After closing transport: call's completion check, then final serialized check.
  f.deps.now=()=>afterClosing?(++checks===1?19999:20000):0;
  const r=await sharedPathsCLI(f.deps,f.args);assert.equal(r.exitCode,1);assert.equal(JSON.parse(r.stdout).code,"deadline");assert.deepEqual(f.calls,["validate","collect","validate"]);
});
test("shared paths primary linked worktree may differ from saved project, identity still exact",async()=>{
  const f=fixture(0),get=f.impl.environments.get;
  f.impl.environments.get=async a=>({...await get(a),path:"/fiction/linked-primary"});
  const result=await observeSharedPathsMembership(f.sdk,record,()=>20000,signal());
  assert.equal(result.members[0].path,"/fiction/linked-primary");assert.notEqual(result.members[0].path,record.project);
  f.primary.environmentId="env_wrong";
  await assert.rejects(observeSharedPathsMembership(f.sdk,record,()=>20000,signal()));
});

import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
test("shared paths registered CLI routes only admitted saved references through public host client",async()=>{
  const methods:string[]=[];
  const {bb,harness}=createFakePluginHost({pluginId:"keepgoing",settings:{looptenderPath:"fictional-program",configs:"/fiction/ignored-settings.yaml"},
    sdk:{threads:{get:async()=>makeThreadResponse({id:record.threadId,environmentId:record.environmentId,projectId:record.projectId}),list:async()=>[]},
      environments:{get:async()=>({id:record.environmentId,projectId:record.projectId,hostId:record.hostId,path:"/fiction/linked-primary",isGitRepo:true,status:"ready",hostLifecycle:"active",lifecycle:{phase:"active"}})},
      hosts:{get:async()=>makeHostResponse({id:record.hostId,status:"connected"})}},
    experimental_callHostRpc:async({method,input,hostId})=>{assert.equal(hostId,record.hostId);assert.equal(method,"sharedPathsDescribe");methods.push(method);const req=hostContract.sharedPathsDescribe.input.parse(input);assert.equal(req.executable,"fictional-program");return{version:1,outcome:"available",requestDigest:sharedPathsDigest(req),token:"a".repeat(64),sources:"b".repeat(64),repositories:[{index:1}],selection:[1]};},
  });
  try {
    await bb.storage.kv.set("setups.v1",[record]);await plugin(bb);
    const args=["shared-paths","--describe","--record",record.id,"--host",record.hostId,"--json"];
    const ok=await harness.behavior.runCli(args);assert.equal(ok.exitCode,0,JSON.stringify(ok));assert.deepEqual(methods,["sharedPathsDescribe"]);
    await bb.storage.kv.set("setups.v1",[]);const missing=await harness.behavior.runCli(args);assert.equal(missing.exitCode,1);assert.deepEqual(methods,["sharedPathsDescribe"]);
    for(const operation of ["threads.spawn","threads.send","threads.fork"])assert.deepEqual(harness.inspection.sdk.callsTo(operation),[]);
    assert.deepEqual(harness.inspection.logEntries,[]);
    for(const method of [hostContract.sharedPathsDescribe,hostContract.sharedPathsValidate,hostContract.sharedPathsCollect])assert.notEqual((method as {experimental_retryable?:boolean}).experimental_retryable,true);
  }finally{await harness.lifecycle.dispose();}
});
