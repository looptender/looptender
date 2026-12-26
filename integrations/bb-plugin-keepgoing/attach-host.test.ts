import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, readFile, rename, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { attachmentOnHost } from "./attach-host.ts";
import { attachHostResult, unreadableLoops } from "./attach-contract.ts";
import type { Execute } from "./setup-host.ts";

async function fixture() {
  const root=await mkdtemp(join(tmpdir(),"looptender-attach-"));
  const project=join(root,"project"), state=join(root,"private","state"), config=join(root,"private","loop.yaml");
  await mkdir(project); await mkdir(state,{recursive:true}); await writeFile(config,"fictional private config");
  const target={threadId:"thr_successor",provider:"codex",projectId:"proj_example",environmentId:"env_example",hostId:"host_example",project};
  const entry={id:"loop_0123456789abcdef0123456789abcdef",loop:"example-loop",configPath:config,stateDir:state};
  const agent={adapter:"bb",bbThread:target.threadId,provider:target.provider};
  const status:any={loop:entry.loop,stateDir:state,target:"primary",primaryAgent:{...agent},targetAgent:{...agent},controlState:"enabled",control:{ownership:{threadId:target.threadId,generation:8}},state:{failedChecks:2,lastCheck:{at:"2030-01-01T00:00:00Z",target:"primary",action:"none",outcome:"failed"}},daemon:{state:"responsive"}};
  let registry:any={schemaVersion:1,operation:"list",entries:[entry]};
  let client:any={schemaVersion:1,registrationId:entry.id,outcome:"available",issues:[],snapshot:{loop:entry.loop,target:{alias:"primary",adapter:"bb",bbThread:target.threadId}}};
  const calls:string[][]=[];
  const run:Execute=async (_bin,args,input,thread)=>{
    assert.equal(input,""); assert.equal(thread,target.threadId); calls.push(args);
    if(args[0]==="registry") return {code:0,data:structuredClone(registry)};
    if(args[0]==="client") return {code:0,data:structuredClone(client)};
    assert.deepEqual(args,["status","--json","-c",config]); return {code:0,data:structuredClone(status)};
  };
  return {root,target,entry,status,client,calls,run,setRegistry:(v:unknown)=>{registry=v;},setClient:(v:unknown)=>{client=v;},input:{bin:"keepgoing",target,registryId:entry.id}};
}

test("host attachment selects only registry references, verifies current owner and reports failed checks despite responsive daemon",async()=>{
  const f=await fixture(); try {
    const listing=await attachmentOnHost({...f.input,registryId:undefined},undefined,f.run);
    assert.deepEqual(listing.candidates,[{registryId:f.entry.id,loop:f.entry.loop}]); assert.equal(JSON.stringify(listing).includes(f.root),false);
    const result=await attachmentOnHost(f.input,undefined,f.run);
    assert.equal(result.snapshot?.generation,8); assert.equal(result.snapshot?.state.failedChecks,2); assert.equal(result.snapshot?.state.daemonState,"responsive");
    assert.ok(f.calls.every(c=>["registry","client","status"].includes(c[0]!))); assert.ok(f.calls.every(c=>!c.includes("--client")),"attachment never writes client-version tracking");
  }finally{await rm(f.root,{recursive:true,force:true});}
});

test("host refuses mismatched targets/providers/owners/state, pending transfers, routes, invalid registry bindings and config changes",async()=>{
  for(const kind of ["source-label","other-target","owner","pending","binding","state-dir","fallbacks","routes","unavailable-client","unknown-id","duplicate","config-change","inside-project","oversize","metadata-missing"]){
    const f=await fixture();try{
      let run=f.run;
      switch(kind){
        case "source-label": f.status.primaryAgent.provider="claude-code";break;
        case "other-target": f.status.targetAgent.bbThread="thr_predecessor";break;
        case "owner": f.status.control.ownership.threadId="thr_predecessor";break;
        case "pending": f.status.control.pendingTransfer={version:2};break;
        case "binding": f.status.control.bbTarget="thr_predecessor";break;
        case "state-dir": f.status.stateDir=f.target.project;break;
        case "fallbacks": f.status.redundancy={};break;
        case "routes": f.status.routes={source:"standard"};break;
        case "unavailable-client": f.client.outcome="unavailable";break;
        case "unknown-id": f.input.registryId="loop_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";break;
        case "duplicate": f.setRegistry({schemaVersion:1,operation:"list",entries:[f.entry,f.entry]});break;
        case "config-change": run=async(...a)=>{const r=await f.run(...a);if(a[1][0]==="status")await writeFile(f.entry.configPath,"changed fictional config");return r;};break;
        case "inside-project": f.entry.stateDir=f.target.project;break;
        case "oversize": await writeFile(f.entry.configPath,"x".repeat((1<<20)+1));break;
        case "metadata-missing": delete f.status.control.ownership;break;
      }
      await assert.rejects(attachmentOnHost(f.input,undefined,run),kind);
      assert.ok(!f.calls.some(c=>["start","resume","init","transfer"].includes(c[0]!)),kind);
    }finally{await rm(f.root,{recursive:true,force:true});}
  }
});

test("host matchThread discovers a single eligible registered loop for the exact thread without leaking private paths", async () => {
  const f = await fixture();
  try {
    f.status.naming = { displayName: "Example coordinator" };
    const found = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, f.run);
    assert.deepEqual(found.matched, {
      registryId: f.entry.id,
      loop: f.entry.loop,
      displayName: "Example coordinator",
      controlState: "enabled",
    });
    assert.equal(JSON.stringify(found).includes(f.root), false);

    const excluded = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true, excludeConfigPaths: [f.entry.configPath] }, undefined, f.run);
    assert.equal(excluded.matched, undefined);

    f.status.archived = { at: "2030-01-02T00:00:00Z" };
    const archived = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, f.run);
    assert.equal(archived.matched, undefined);
    delete f.status.archived;

    f.status.control.supersededBy = "other-loop";
    const superseded = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, f.run);
    assert.equal(superseded.matched, undefined);
    delete f.status.control.supersededBy;

    f.status.controlState = "superseded";
    const supersededState = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, f.run);
    assert.equal(supersededState.matched, undefined);
    f.status.controlState = "enabled";

    const secondConfig = join(f.root, "private", "loop-two.yaml");
    const secondState = join(f.root, "private", "state-two");
    await mkdir(secondState, { recursive: true });
    await writeFile(secondConfig, "second fictional config");
    const secondEntry = { id: "loop_fedcba9876543210fedcba9876543210", loop: "second-loop", configPath: secondConfig, stateDir: secondState };
    f.setRegistry({ schemaVersion: 1, operation: "list", entries: [f.entry, secondEntry] });
    const runTwo: Execute = async (_bin, args, _input, _thread) => {
      if (args[0] === "registry") return { code: 0, data: { schemaVersion: 1, operation: "list", entries: [f.entry, secondEntry] } };
      if (args[0] === "client") {
        const id = args[3]!;
        const loopName = id === secondEntry.id ? secondEntry.loop : f.entry.loop;
        return { code: 0, data: { schemaVersion: 1, registrationId: id, outcome: "available", issues: [], snapshot: { loop: loopName, target: { alias: "primary", adapter: "bb", bbThread: f.target.threadId } } } };
      }
      return { code: 0, data: structuredClone(f.status) };
    };
    const ambiguous = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, runTwo);
    assert.equal(ambiguous.matched, undefined);
    const ambiguousWithExclusion = await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true, excludeConfigPaths: [secondEntry.configPath] }, undefined, runTwo);
    assert.equal(ambiguousWithExclusion.matched, undefined);
  } finally {
    await rm(f.root, { recursive: true, force: true });
  }
});

test("built CLI attachment reads a registered existing Codex loop without provider calls or changing private loop files", { skip: !process.env.KEEPGOING_TEST_BINARY }, async()=>{
  const {execFile}=await import("node:child_process");const {promisify}=await import("node:util");const {readFile,readdir}=await import("node:fs/promises");
  const exec=promisify(execFile);const root=await mkdtemp(join(tmpdir(),"looptender-attach-cli-"));
  try{
    const project=join(root,"example-project"),priv=join(root,"private"),state=join(priv,"state"),config=join(priv,"loop.yaml"),registry=join(root,"registry");
    await mkdir(project);await mkdir(state,{recursive:true});
    await exec("git",["init","-q",project]);
    await writeFile(config,`version: 1\nloop:\n  name: example-loop\n  adapter: bb\n  provider: codex\n  state_dir: ./state\n  bb:\n    thread: thr_successor\n  prompt: Fictional task\n  limits:\n    max_sends: 9\n`);
    await writeFile(join(state,"control.json"),JSON.stringify({enabled:true,paused:true,stop:true,awaitingUser:true,completed:true,note:"Fictional preserved note",ownership:{threadId:"thr_successor",generation:8}}));
    await writeFile(join(state,"state.json"),JSON.stringify({activeTarget:"primary",failedChecks:3,nudges:2,reprompts:1,handoffs:1,lastCheck:{at:"2030-01-01T00:00:00Z",target:"primary",action:"none",outcome:"failed"}}));
    await writeFile(join(state,"sends.json"),JSON.stringify({version:1,used:4}));
    const env={...process.env,LOOPTENDER_REGISTRY_DIR:registry,KEEPGOING_REGISTRY_DIR:registry,XDG_CONFIG_HOME:join(root,"config"),XDG_STATE_HOME:join(root,"user-state"),BB_THREAD_ID:"thr_successor"};
    const bin=process.env.KEEPGOING_TEST_BINARY!;
    const added=JSON.parse((await exec(bin,["registry","add","-c",config,"--json"],{env})).stdout);
    const before=await Promise.all((await readdir(state)).map(async name=>[name,await readFile(join(state,name),"utf8")]));const configBefore=await readFile(config,"utf8");
    const operations:string[]=[];
    const run:Execute=async(b,args,input,thread)=>{
      assert.equal(input,"");assert.equal(thread,"thr_successor");assert.ok(["registry","client","status"].includes(args[0]!));operations.push(args[0]!);
      const {stdout}=await exec(b,args,{env,timeout:20000,maxBuffer:1<<20});return {code:0,data:JSON.parse(stdout)};
    };
    const target={threadId:"thr_successor",provider:"codex",projectId:"proj_example",environmentId:"env_example",hostId:"host_example",project};
    const result=await attachmentOnHost({bin,target,registryId:added.entries[0].id},undefined,run);
    assert.equal(result.snapshot?.generation,8);assert.equal(result.snapshot?.state.controlState,"stop requested");assert.equal(result.snapshot?.state.failedChecks,3);
    assert.equal(await readFile(config,"utf8"),configBefore);assert.deepEqual(await Promise.all((await readdir(state)).map(async name=>[name,await readFile(join(state,name),"utf8")])),before);
    assert.deepEqual(operations,["registry","client","status","registry"]);
  }finally{await rm(root,{recursive:true,force:true});}
});

test("recognition names every registered loop whose target is this thread, with why it cannot be attached, and nothing about other threads", async () => {
  const f = await fixture();
  try {
    const recognize = () => attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, f.run);
    let r = await recognize();
    assert.deepEqual(r.recognition?.recognized.map(l => [l.loop, l.attachable]), [[f.entry.loop, true]]);
    assert.equal(r.recognition?.complete, true);

    f.status.redundancy = { healthy: ["backup"], distinct: 1, min: 1, meets: true };
    f.status.target = "backup";
    f.setClient({ schemaVersion: 1, registrationId: f.entry.id, outcome: "available", issues: ["fictional issue"], snapshot: { loop: f.entry.loop, controlState: "enabled", target: { alias: "backup", adapter: "bb", bbThread: f.target.threadId } } });
    r = await recognize();
    assert.equal(r.matched, undefined);
    assert.deepEqual(r.recognition?.recognized.map(l => [l.loop, l.attachable, l.reason, l.controlState]), [[f.entry.loop, false, "fallbacks", "enabled"]], "a loop on a fallback target after a handoff into this thread is still recognised");
    delete f.status.redundancy; f.status.target = "primary";

    f.status.control.ownership.threadId = "thr_other_owner";
    f.setClient({ schemaVersion: 1, registrationId: f.entry.id, outcome: "available", issues: [], snapshot: { loop: f.entry.loop, target: { alias: "primary", adapter: "bb", bbThread: f.target.threadId } } });
    r = await recognize();
    assert.deepEqual(r.recognition?.recognized.map(l => l.reason), ["owner"]);
    f.status.control.ownership.threadId = f.target.threadId;

    f.setClient({ schemaVersion: 1, registrationId: f.entry.id, outcome: "available", issues: [], snapshot: { loop: f.entry.loop, target: { alias: "primary", adapter: "bb", bbThread: "thr_another_project" } } });
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: true });
    assert.equal(JSON.stringify(r).includes("thr_another_project"), false);

    f.setClient({ schemaVersion: 1, registrationId: f.entry.id, outcome: "available", issues: [], snapshot: { loop: f.entry.loop, archived: { at: "2030-01-02T00:00:00Z" }, target: { alias: "primary", adapter: "bb", bbThread: f.target.threadId } } });
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: true }, "an archived loop is history, not supervision");

    f.setClient({ schemaVersion: 1, registrationId: f.entry.id, outcome: "unavailable", issues: ["config missing"] });
    r = await recognize();
    assert.deepEqual(r.recognition?.recognized.map(l => l.loop), [f.entry.loop], "an entry the client cannot read is still recognised from the threads its status names");
    assert.equal(r.recognition?.complete, true);

    const owner = f.status.primaryAgent.bbThread;
    f.status.primaryAgent.bbThread = "thr_unrelated_example"; f.status.targetAgent.bbThread = "thr_unrelated_example"; f.status.control.ownership.threadId = "thr_unrelated_example";
    f.status.control.pendingTransfer = { version: 1, id: "move-example", from: "thr_unrelated_example", to: "thr_other_example" };
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: true }, "an unreadable entry that names only other threads, even mid-transfer, does not touch this thread");
    f.status.control.pendingTransfer.to = f.target.threadId;
    r = await recognize();
    assert.deepEqual(r.recognition?.recognized.map(l => l.loop), [f.entry.loop], "a transfer into this thread is recognised");
    delete f.status.control.pendingTransfer;
    f.status.primaryAgent.bbThread = owner; f.status.targetAgent.bbThread = owner; f.status.control.ownership.threadId = f.target.threadId;

    const saved = structuredClone(f.status);
    for (const k of Object.keys(f.status)) delete f.status[k];
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: false, unreadable: [{ registryId: f.entry.id, kind: "unknown" }] });
    assert.equal(JSON.stringify(r).includes(f.entry.loop), false, "an unreadable entry that is not recorded for this thread is an id, never a name");

    const record = join(f.entry.stateDir, "control.json");
    const control = async (value: unknown) => { await writeFile(record, typeof value === "string" ? value : JSON.stringify(value)); return (await recognize()).recognition?.unreadable; };
    const here = f.target.threadId, id = f.entry.id;
    const named = (state: string) => [{ registryId: id, kind: "named", loop: f.entry.loop, state }], unknown = [{ registryId: id, kind: "unknown" }];
    for (const over of [{ bbTarget: here }, { ownership: { threadId: here } }, { bbTarget: "thr_other_example", pendingTransfer: { to: here } }]) assert.deepEqual(await control({ enabled: true, ...over }), named("enabled"));
    for (const [over, state] of [[{ paused: true }, "paused"], [{ stop: true, paused: true }, "stopped"], [{ awaitingUser: true }, "awaiting"], [{ enabled: false, paused: true }, "disabled"], [{ completed: true }, "completed"]] as const) assert.deepEqual(await control({ enabled: true, bbTarget: here, ...over }), named(state), state);
    for (const over of [{ enabled: true }, { enabled: true, bbTarget: "thr_other_example" }, { enabled: false, completed: true, bbTarget: here }, { enabled: true, bbTarget: here, supersededBy: "example-next" }, "{broken"]) assert.deepEqual(await control(over), unknown);
    await rm(record);
    const configText = await readFile(f.entry.configPath, "utf8");
    await rm(f.entry.configPath);
    assert.deepEqual((await recognize()).recognition?.unreadable, unknown, "a state directory that is still there is not reported as gone");
    await rename(f.entry.stateDir, `${f.entry.stateDir}-away`);
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: false, unreadable: [{ registryId: id, kind: "missing" }] });
    assert.equal(JSON.stringify(r).includes(f.root), false);
    await rename(`${f.entry.stateDir}-away`, f.entry.stateDir);
    await writeFile(f.entry.configPath, configText, { mode: 0o600 });
    Object.assign(f.status, saved);

    f.setRegistry({ schemaVersion: 2 });
    r = await recognize();
    assert.deepEqual(r.recognition, { recognized: [], complete: false });
    assert.equal(JSON.stringify(r).includes(f.root), false);
  } finally {
    await rm(f.root, { recursive: true, force: true });
  }
});

test("a full registry of unreadable loops parses, keeps the exact count and the loop recorded for this thread; a larger one cannot be listed", async () => {
  const f = await fixture();
  try {
    const entries = Array.from({ length: 128 }, (_, i) => ({ id: `loop_${String(i).padStart(32, "0")}`, loop: `example-${i}`, configPath: join(f.root, `gone-${i}`, "looptender.yaml"), stateDir: join(f.root, `gone-${i}`) }));
    const last = entries[127]!;
    await mkdir(last.stateDir);
    await writeFile(join(last.stateDir, "control.json"), JSON.stringify({ enabled: true, awaitingUser: true, bbTarget: f.target.threadId }));
    let listed = entries;
    const run: Execute = async (_bin, args) => args[0] === "registry" ? { code: 0, data: { schemaVersion: 1, operation: "list", entries: listed } } : { code: 1, data: null };
    const recognize = async () => attachHostResult.parse(await attachmentOnHost({ bin: "keepgoing", target: f.target, matchThread: true }, undefined, run)).recognition;
    const found = unreadableLoops(await recognize());
    assert.equal(found.missing.length, 127);
    assert.deepEqual(found.named, [{ registryId: last.id, kind: "named", loop: last.loop, state: "awaiting" }]);
    listed = [...entries, { id: `loop_${"f".repeat(32)}`, loop: "example-128", configPath: "/private/example-128/looptender.yaml", stateDir: "/private/example-128/state" }];
    assert.deepEqual(await recognize(), { recognized: [], complete: false }, "the CLI refuses a registry this large; the card then says it could not be listed");
  } finally { await rm(f.root, { recursive: true, force: true }); }
});

test("the attach list carries each loop's shown name and marks one whose status cannot be read",async()=>{
  const f=await fixture(); try {
    f.setClient({schemaVersion:1,registrationId:f.entry.id,outcome:"available",issues:[],snapshot:{loop:f.entry.loop,naming:{displayName:"Example Notes \u00b7 Coordinator",nameSource:"set"},target:{alias:"primary",adapter:"bb",bbThread:f.target.threadId}}});
    const named=await attachmentOnHost({...f.input,registryId:undefined},undefined,f.run);
    assert.deepEqual(named.candidates,[{registryId:f.entry.id,loop:f.entry.loop,displayName:"Example Notes \u00b7 Coordinator"}]);
    assert.deepEqual(f.calls.at(-1),["client","status","--id",f.entry.id,"--offline","--json"]);
    f.setClient({schemaVersion:1,registrationId:f.entry.id,outcome:"unavailable",issues:["config_unreadable"]});
    const broken=await attachmentOnHost({...f.input,registryId:undefined},undefined,f.run);
    assert.deepEqual(broken.candidates,[{registryId:f.entry.id,loop:f.entry.loop,unreadable:true}]);
    assert.equal(attachHostResult.safeParse(broken).success,true); assert.equal(JSON.stringify(broken).includes(f.root),false);
  } finally { await rm(f.root,{recursive:true,force:true}); }
});

test("the attach list names several registrations in order, a few at a time, and one hanging read costs a short deadline and no failure",async()=>{
  const f=await fixture(); try {
    const ids=[0,1,2,3,4,5,6].map(n=>`loop_${String(n).repeat(32)}`);
    const entries=ids.map((id,n)=>({id,loop:`example-${n}`,configPath:join(f.root,"private",`loop-${n}.yaml`),stateDir:join(f.root,"private",`state-${n}`)}));
    let running=0,most=0; const stopped:string[]=[];
    const run:Execute=async(_bin,args,_input,_thread,signal)=>{
      if(args[0]==="registry") return {code:0,data:{schemaVersion:1,operation:"list",entries}};
      assert.equal(args[0],"client"); const id=args[3]!, n=ids.indexOf(id);
      most=Math.max(most,++running);
      try {
        if(n===2) await new Promise<never>((_,reject)=>signal!.addEventListener("abort",()=>{stopped.push(id);reject(new Error("aborted"));},{once:true}));
        await new Promise(r=>setTimeout(r,3*(7-n)));
        if(n===4) throw new Error("PRIVATE failure");
        if(n===5) return {code:0,data:{schemaVersion:1,registrationId:id,outcome:"unavailable",issues:["config_unreadable"]}};
        return {code:0,data:{schemaVersion:1,registrationId:id,outcome:"available",issues:[],snapshot:{loop:`example-${n}`,...(n===6?{}:{naming:{displayName:`Example ${n}`}})}}};
      } finally { running--; }
    };
    const started=Date.now();
    const listing=await attachmentOnHost({...f.input,registryId:undefined},undefined,run,80);
    assert.ok(Date.now()-started<5_000);
    assert.deepEqual(listing.candidates,[
      {registryId:ids[0],loop:"example-0",displayName:"Example 0"},{registryId:ids[1],loop:"example-1",displayName:"Example 1"},
      {registryId:ids[2],loop:"example-2"},{registryId:ids[3],loop:"example-3",displayName:"Example 3"},
      {registryId:ids[4],loop:"example-4",unreadable:true},{registryId:ids[5],loop:"example-5",unreadable:true},{registryId:ids[6],loop:"example-6"},
    ]);
    assert.equal(most,4); assert.deepEqual(stopped,[ids[2]]);
    assert.equal(attachHostResult.safeParse(listing).success,true); assert.equal(JSON.stringify(listing).includes("PRIVATE"),false);
  } finally { await rm(f.root,{recursive:true,force:true}); }
});
