import { spawn } from "node:child_process";

type Completion = (error: Error | null) => void;
type Output = {
  on(event: "data", listener: (chunk: Buffer) => void): unknown;
  once(event: "error", listener: () => void): unknown;
};
export type SharedPathsChild = {
  kill(): boolean;
  stdout: Output | null;
  stderr: Output | null;
  stdin: { once(event: "error", listener: () => void): unknown; end(input: Buffer): unknown } | null;
};
export type SharedPathsLaunch = (bin: string, args: readonly string[], done: Completion) => SharedPathsChild;
const launch: SharedPathsLaunch = (bin, args, done) => {
  const child = spawn(bin, [...args], { windowsHide: true, stdio: ["pipe", "pipe", "pipe"] });
  let error: Error | null = null;
  child.once("error", value => { error = value; });
  child.once("close", code => done(error ?? (code === 0 ? null : new Error("shared_paths_exit"))));
  return { stdin:child.stdin, stdout:child.stdout, stderr:child.stderr,
    kill:()=>child.exitCode===null && child.signalCode===null ? child.kill() : false };
};

export async function runSharedPathsProcess(
  bin: string, args: readonly string[], input: Buffer, remainingMs: () => number,
  signal: AbortSignal, start: SharedPathsLaunch = launch, stdoutLimit: 1024 | 131072 = 131072,
): Promise<Buffer> {
  const remaining = remainingMs();
  const failure = () => new Error("shared_paths_process_unavailable");
  if (signal.aborted || !Number.isFinite(remaining) || remaining <= 0 || input.length > 256 * 1024 || (stdoutLimit !== 1024 && stdoutLimit !== 131072)) throw failure();
  return new Promise<Buffer>((resolve, reject) => {
    let child: SharedPathsChild | undefined, settled = false, finished = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stdoutBytes = 0, stderrBytes = 0;
    const chunks: Buffer[] = [];
    const finish = (value?: Buffer) => {
      if (finished) return;
      finished = true;
      chunks.length = 0;
      if (timer !== undefined) clearTimeout(timer);
      signal.removeEventListener("abort", abort);
      if (value === undefined) reject(failure()); else resolve(value);
    };
    const abort = () => {
      if (finished) return;
      finish();
      if (!settled && child) { try { child.kill(); } catch { } }
    };
    signal.addEventListener("abort", abort, { once: true });
    timer = setTimeout(abort, remaining);
    try {
      child = start(bin, args, error => {
        settled = true;
        if (finished) return;
        const left = remainingMs();
        if (error || signal.aborted || !Number.isFinite(left) || left <= 0) { finish(); return; }
        finish(Buffer.concat(chunks, stdoutBytes));
      });
      if (signal.aborted) { abort(); return; }
      if (finished) return;
      if (!child.stdin || !child.stdout || !child.stderr) { abort(); return; }
      child.stdout.on("data", chunk => {
        if (finished) return;
        if (!Buffer.isBuffer(chunk) || chunk.length > stdoutLimit - stdoutBytes) { abort(); return; }
        stdoutBytes += chunk.length;
        chunks.push(Buffer.from(chunk));
      });
      child.stderr.on("data", chunk => {
        if (finished) return;
        if (!Buffer.isBuffer(chunk) || chunk.length > 64 * 1024 - stderrBytes) { abort(); return; }
        stderrBytes += chunk.length;
      });
      child.stdout.once("error", abort);
      child.stderr.once("error", abort);
      child.stdin.once("error", abort);
      child.stdin.end(input);
    } catch { abort(); }
  });
}

import { requestSchemas, sharedPathsResponse, unavailable, type SharedPathsMode } from "./shared-paths-contract.ts";
export async function sharedPathsOnHost(mode: SharedPathsMode, input: unknown, signal: AbortSignal,
  run = runSharedPathsProcess, now = () => performance.now(), platform = process.platform) {
  const started = now();
  try {
    const request = requestSchemas[mode].parse(input);
    if (platform !== "darwin") return unavailable("unsupported_platform");
    const remaining = () => request.budgetMs - (now()-started);
    const bytes = Buffer.from(JSON.stringify(request));
    if(bytes.length>262144) return unavailable("resource_limit");
    const raw = await run(request.executable,["__shared-paths",mode,"--request-stdin","--json"],bytes,remaining,signal,undefined,mode==="collect"?131072:1024);
    const result = sharedPathsResponse(mode,raw,request);
    const encoded=Buffer.from(JSON.stringify(result));
    if(encoded.length>(mode==="collect"?131072:1024)) return unavailable("resource_limit");
    if(signal.aborted||remaining()<=0) return unavailable("deadline");
    return result;
  } catch { return unavailable(signal.aborted?"cancelled":"process_failure"); }
}
