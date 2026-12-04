import test from "node:test";
import { EventEmitter } from "node:events";
import assert from "node:assert/strict";
import { runSharedPathsProcess, type SharedPathsLaunch } from "./shared-paths-host.ts";
function fixture() {
  let complete!: Parameters<SharedPathsLaunch>[2], pipeError!: () => void;
  const stdout = new EventEmitter(), stderr = new EventEmitter();
  let launches = 0, kills = 0; const writes: Buffer[] = [];
  const launch: SharedPathsLaunch = (bin, args, done) => {
    assert.equal(bin, "fictional-program"); assert.deepEqual(args, ["fictional-operation"]);
    launches++; complete = done;
    return { stdout, stderr, kill: () => { kills++; return true; }, stdin: {
      once: (_event, cb) => { pipeError = cb; }, end: b => { writes.push(b); },
    } };
  };
  const ctl = new AbortController(); let remaining = 20000;
  const run = () => runSharedPathsProcess("fictional-program", ["fictional-operation"], Buffer.from("fictional request"), () => remaining, ctl.signal, launch);
  return { run, ctl, stdout, stderr, close: (error: Error | null = null) => complete(error), complete: (error: Error | null, out: Buffer, err: Buffer) => { stdout.emit("data", out); stderr.emit("data", err); complete(error); }, pipeError: () => pipeError(), counts: () => ({ launches, kills }), writes, expire: () => { remaining = 0; } };
}
test("shared paths process accepts raw bounded output once and never signals after reap", async () => {
  const f = fixture(), p = f.run();
  f.complete(null, Buffer.from([0xff]), Buffer.alloc(0));
  assert.deepEqual(await p, Buffer.from([0xff]));
  f.ctl.abort(); f.pipeError(); assert.deepEqual(f.counts(), { launches: 1, kills: 0 });
  assert.equal(f.writes[0].toString(), "fictional request");
});
test("shared paths process rejects errors and oversized output without binary fallback", async () => {
  for (const [error, out, err] of [[Object.assign(new Error("private"), { code: "ENOENT" }), 0, 0], [null, 131073, 0], [null, 0, 65537]] as const) {
    const f = fixture(), p = f.run(); f.complete(error, Buffer.alloc(out), Buffer.alloc(err));
    await assert.rejects(p, /^Error: shared_paths_process_unavailable$/);
    assert.deepEqual(f.counts(), { launches: 1, kills: error ? 0 : 1 });
  }
});
test("shared paths process refuses late completion, pipe failure and cancellation without retry", async () => {
  for (const mode of ["late", "pipe", "abort"]) {
    const f = fixture(), p = f.run();
    if (mode === "late") f.expire(); else if (mode === "pipe") f.pipeError(); else f.ctl.abort();
    f.complete(null, Buffer.from("late"), Buffer.alloc(0)); await assert.rejects(p);
    assert.deepEqual(f.counts(), { launches: 1, kills: mode === "late" ? 0 : 1 });
  }
});
test("shared paths process refuses expired admission before launch", async () => {
  const f = fixture(); f.expire(); await assert.rejects(f.run()); assert.equal(f.counts().launches, 0);
});
test("shared paths deadline latches refusal before termination can settle output", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let launches = 0, kills = 0, done!: Parameters<SharedPathsLaunch>[2];
  const start: SharedPathsLaunch = (_bin, _args, cb) => {
    launches++; done = cb;
    return { stdout: new EventEmitter(), stderr: new EventEmitter(), stdin: { once: () => {}, end: () => {} }, kill: () => { kills++; done(null); return true; } };
  };
  const p = runSharedPathsProcess("fictional-program", [], Buffer.alloc(0), () => 20, new AbortController().signal, start);
  const refused = assert.rejects(p, /^Error: shared_paths_process_unavailable$/);
  t.mock.timers.tick(20); await refused;
  assert.equal(launches, 1); assert.equal(kills, 1);
});

test("shared paths stream limits refuse stderr before close and retain full valid stdout", async t => {
  const good = fixture(), available = good.run();
  good.stdout.emit("data", Buffer.alloc(128 * 1024, 97));
  good.stderr.emit("data", Buffer.alloc(64 * 1024));
  good.close(); assert.equal((await available).length, 128 * 1024);
  assert.deepEqual(good.counts(), { launches: 1, kills: 0 });

  const f = fixture(), p = f.run(); let refused = false;
  t.after(() => f.ctl.abort());
  const observed = p.then(() => assert.fail("overflow accepted"), () => { refused = true; });
  f.stderr.emit("data", Buffer.alloc(64 * 1024));
  assert.equal(f.counts().kills, 0);
  f.stderr.emit("data", Buffer.from([0]));
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(refused, true, "overflow must refuse before process completion");
  assert.deepEqual(f.counts(), { launches: 1, kills: 1 });
  f.stdout.emit("data", Buffer.from("late success")); f.close(); await observed;
  f.ctl.abort(); f.pipeError(); f.stderr.emit("data", Buffer.alloc(64 * 1024));
  assert.deepEqual(f.counts(), { launches: 1, kills: 1 });
});

import { readFileSync } from "node:fs";
import { sharedPathsOnHost } from "./shared-paths-host.ts";
const operations=JSON.parse(readFileSync(new URL("../../testdata/fc3-contract/operations.json",import.meta.url),"utf8"));
test("shared paths host modes use exact fixed argv, private stdin and frozen response bindings",async()=>{
  for(const mode of ["describe","validate","collect"] as const){let calls=0;
    const r=await sharedPathsOnHost(mode,operations[mode+"Request"],new AbortController().signal,async(bin,args,input,remaining)=>{
      calls++;assert.equal(bin,"looptender");assert.deepEqual(args,["__shared-paths",mode,"--request-stdin","--json"]);assert.deepEqual(JSON.parse(input.toString()),operations[mode+"Request"]);assert.equal(remaining(),20000);
      return Buffer.from(JSON.stringify(operations[mode+"Response"])+"\n");
    },()=>0,"darwin");assert.deepEqual(r,operations[mode+"Response"]);assert.equal(calls,1);
  }
});
test("shared paths host unsupported platform or invalid request makes zero process calls",async()=>{
  for(const [platform,input] of [["win32",operations.collectRequest],["linux",operations.collectRequest],["darwin",{...operations.collectRequest,unknown:"private"}]] as const){let calls=0;
    const r=await sharedPathsOnHost("collect",input,new AbortController().signal,async()=>{calls++;throw Error("private");},()=>0,platform);assert.equal(r.outcome,"unavailable");assert.equal(calls,0);
  }
});
test("shared paths host refuses duplicate stdout, failed acquisition and post-serialization deadline",async()=>{
  for(const mode of ["duplicate","error","expiry"]){let time=0,calls=0;
    const r=await sharedPathsOnHost("collect",operations.collectRequest,new AbortController().signal,async()=>{calls++;if(mode==="error")throw Error("private");if(mode==="expiry")time=20000;return Buffer.from(mode==="duplicate"?'{"version":1,"version":1}':JSON.stringify(operations.collectResponse));},()=>time,"darwin");
    assert.equal(r.outcome,"unavailable");assert.equal(calls,1);assert.ok(!JSON.stringify(r).includes("private"));
  }
});

test("shared paths host mode caps refuse overflow before close and accept exact boundaries",async t=>{
  for(const mode of ["describe","validate","collect"] as const) {
    const cap=mode==="collect"?131072:1024;
    for(const overflow of [false,true]) {
      const stdout=new EventEmitter(),stderr=new EventEmitter(),ctl=new AbortController();
      let close!:Parameters<SharedPathsLaunch>[2],kills=0,launches=0;
      const start:SharedPathsLaunch=(_bin,_args,done)=>{launches++;close=done;return{stdout,stderr,stdin:{once:()=>{},end:()=>{}},kill:()=>{kills++;return true;}};};
      t.after(()=>ctl.abort());
      let settled=false;
      const pending=sharedPathsOnHost(mode,operations[mode+"Request"],ctl.signal,
        (bin,args,input,remaining,signal,_start,limit)=>runSharedPathsProcess(bin,args,input,remaining,signal,start,limit),()=>0,"darwin")
        .then(result=>{settled=true;return result;});
      // Padding is inside the object, keeping the hidden stdout frame exact.
      const json=JSON.stringify(operations[mode+"Response"]);
      const bytes=Buffer.from(json.slice(0,-1)+" ".repeat(cap-Buffer.byteLength(json))+"}");
      assert.equal(bytes.length,cap);stdout.emit("data",bytes);
      assert.equal(kills,0);
      if(overflow) {
        stdout.emit("data",Buffer.from("\n"));
        await new Promise<void>(resolve=>setImmediate(resolve));
        assert.equal(settled,true,`${mode}: overflow must refuse before close`);
        assert.equal(kills,1);assert.equal((await pending).outcome,"unavailable");
        stdout.emit("data",Buffer.from(json));close(null);stderr.emit("error");ctl.abort();
        assert.equal(kills,1,"late completion/events must not signal again");
      } else {
        close(null);assert.equal((await pending).outcome,"available");ctl.abort();assert.equal(kills,0);
      }
      assert.equal(launches,1);
    }
  }
});
