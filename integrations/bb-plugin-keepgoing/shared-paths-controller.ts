import type { BbPluginApi } from "@get-bb/plugin-sdk";
import type { SetupRecord } from "./setup-contract.ts";

// Internal SDK observation seam, not the pending shared host wire protocol.
export type SharedPathsSDK = {
  threads: Pick<BbPluginApi["sdk"]["threads"], "list" | "get">;
  environments: Pick<BbPluginApi["sdk"]["environments"], "get">;
  hosts: Pick<BbPluginApi["sdk"]["hosts"], "get">;
};
type Identity = { threadId: string; parentThreadId: string | null; projectId: string; environmentId: string | null; archivedAt: number | null; deletedAt: number | null; status: string };
export type ObservedMember = { threadId: string; parentThreadId: string | null; projectId: string; environmentId: string; hostId: string; path: string; role: "primary" | "child"; status: "open" };
export type ObservedExclusion = Pick<Identity, "threadId" | "parentThreadId" | "projectId" | "archivedAt" | "deletedAt">;
export type MembershipObservation = { members: ObservedMember[]; excluded: ObservedExclusion[] };
function refuse(): never { throw new Error("shared_paths_membership_unavailable"); }
function obj(x: unknown): Record<string, unknown> { if (!x || typeof x !== "object" || Array.isArray(x)) refuse(); return x as Record<string, unknown>; }
function text(x: unknown): string { if (typeof x !== "string" || !x || Buffer.byteLength(x, "utf8") > 4096 || /[\u0000-\u001f\u007f]/.test(x) || Buffer.from(x, "utf8").toString("utf8") !== x) refuse(); return x; }
function timestamp(x: unknown): number | null { if (x === null) return null; if (typeof x !== "number" || !Number.isSafeInteger(x) || x < 0) refuse(); return x; }
function identity(x: unknown): Identity {
  const t = obj(x);
  return { threadId: text(t.id), parentThreadId: t.parentThreadId === null ? null : text(t.parentThreadId), projectId: text(t.projectId), environmentId: t.environmentId === null ? null : text(t.environmentId), archivedAt: timestamp(t.archivedAt), deletedAt: timestamp(t.deletedAt), status: text(t.status) };
}
const compare = (a: { threadId: string }, b: { threadId: string }) => Buffer.compare(Buffer.from(a.threadId), Buffer.from(b.threadId));

/** Each public SDK query has a bounded signal AND a caller-local wait deadline.
 * A timed-out SDK request may still settle remotely; never retry it here. */
export async function sharedPathsQuery<T>(call: (signal: AbortSignal) => Promise<T>, remainingMs: () => number, signal: AbortSignal): Promise<T> {
  const remaining = remainingMs();
  if (signal.aborted || !Number.isFinite(remaining) || remaining <= 0) refuse();
  const controller = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let abort: () => void = () => {};
  try {
    return await Promise.race([
      Promise.resolve().then(() => { controller.signal.throwIfAborted(); return call(controller.signal); }),
      new Promise<never>((_, reject) => {
        abort = () => { controller.abort(); reject(new Error("shared_paths_query_unavailable")); };
        signal.addEventListener("abort", abort, { once: true });
        timer = setTimeout(abort, Math.min(2000, remaining));
        if (signal.aborted) abort();
      }),
    ]).then(value => { if (signal.aborted || controller.signal.aborted || (!Number.isFinite(remainingMs()) || remainingMs() <= 0)) refuse(); return value; });
  } finally {
    if (timer !== undefined) clearTimeout(timer);
    signal.removeEventListener("abort", abort);
  }
}

export async function observeSharedPathsMembership(sdk: SharedPathsSDK, record: SetupRecord, remainingMs: () => number, signal: AbortSignal): Promise<MembershipObservation> {
  const query = <T>(fn: (s: AbortSignal) => Promise<T>) => sharedPathsQuery(fn, remainingMs, signal);
  const host = obj(await query(s => sdk.hosts.get({ hostId: record.hostId, signal: s })));
  if (host.id !== record.hostId || host.status !== "connected" || obj(host.lifecycle).phase !== "active") refuse();
  const primary = identity(await query(s => sdk.threads.get({ threadId: record.threadId, signal: s })));
  if (primary.threadId !== record.threadId || primary.projectId !== record.projectId || primary.environmentId !== record.environmentId || primary.archivedAt !== null || primary.deletedAt !== null) refuse();
  const listed: Identity[] = [], seen = new Set<string>();
  for (const archived of [false, true]) {
    let offset = 0;
    for (;;) {
      const limit = Math.min(32, 201 - listed.length);
      const page: unknown = await query(s => sdk.threads.list({ parentThreadId: record.threadId, projectId: record.projectId, archived, includeHidden: true, limit, offset, signal: s }));
      if (!Array.isArray(page) || page.length > limit) refuse();
      if (page.length === 0) break;
      for (const value of page) {
        const row = identity(value);
        if (row.threadId === record.threadId || row.parentThreadId !== record.threadId || row.projectId !== record.projectId || seen.has(row.threadId) || (row.archivedAt !== null) !== archived) refuse();
        seen.add(row.threadId); listed.push(row);
        if (listed.length > 200) refuse();
      }
      offset += page.length; // A short page is not EOF.
    }
  }
  const members: ObservedMember[] = [], excluded: ObservedExclusion[] = [];
  for (const row of [primary, ...listed.sort(compare)]) {
    const current = row === primary ? primary : identity(await query(s => sdk.threads.get({ threadId: row.threadId, signal: s })));
    if (JSON.stringify(current) !== JSON.stringify(row)) refuse();
    if (row.archivedAt !== null || row.deletedAt !== null) {
      excluded.push({ threadId: row.threadId, parentThreadId: row.parentThreadId, projectId: row.projectId, archivedAt: row.archivedAt, deletedAt: row.deletedAt });
      continue;
    }
    if (!["active", "error", "idle", "pending", "starting", "stopping"].includes(row.status) || row.environmentId === null || members.length >= 32) refuse();
    const env = obj(await query(s => sdk.environments.get({ environmentId: row.environmentId!, signal: s })));
    if (env.id !== row.environmentId || env.projectId !== record.projectId || env.hostId !== record.hostId || env.status !== "ready" || obj(env.lifecycle).phase !== "active" || env.hostLifecycle !== "active" || env.isGitRepo !== true) refuse();
    const path = text(env.path);
    // record.project is supplied saved/configured project metadata, not proof
    // that the primary worktree is the repository root. The host collector
    // establishes physical association; exact SDK environment/host IDs bind here.
    members.push({ threadId: row.threadId, parentThreadId: row.parentThreadId, projectId: row.projectId, environmentId: row.environmentId, hostId: record.hostId, path, role: row === primary ? "primary" : "child", status: "open" });
  }
  return { members, excluded };
}

export async function closeSharedPathsMembership(sdk: SharedPathsSDK, record: SetupRecord, opening: MembershipObservation, remainingMs: () => number, signal: AbortSignal): Promise<void> {
  const closing = await observeSharedPathsMembership(sdk, record, remainingMs, signal);
  if (JSON.stringify(opening) !== JSON.stringify(closing)) refuse();
}

import { randomUUID } from "node:crypto";
import { sharedPathsRecord, sharedPathsDigest, sharedPathsMembership, sharedPathsResponse, sharedPathsPublic,
  sharedPathsCollectResponse, sharedPathsDescribeResponse, sharedPathsValidateResponse, sharedPathsUnavailable, requestSchemas, unavailable,
  type SharedPathsMode, type SharedPathsRequest } from "./shared-paths-contract.ts";
export type SharedPathsDependencies = {
  sdk: SharedPathsSDK;
  records: () => Promise<unknown>;
  executable: () => Promise<string>;
  call: (mode:SharedPathsMode,request:SharedPathsRequest,options:{hostId:string;signal:AbortSignal})=>Promise<unknown>;
  now?:()=>number;
  attempt?:()=>string;
};
type Choice={record:string;host:string;describe:boolean;identifiers:boolean;token?:string;sources?:string;bases:{repo:number;oid:string}[]};
function parseCLI(args:readonly string[]):Choice {
  const values=new Map<string,string>(), bases:{repo:number;oid:string}[]=[];
  if(args.length>42||args.some(x=>Buffer.byteLength(x)>4096))throw Error("invalid_request");
  for(let i=0;i<args.length;i++) {
    const key=args[i]; if(!["--describe","--identifiers","--json","--record","--host","--describe-token","--sources","--base"].includes(key)||(key!=="--base"&&values.has(key))) throw Error("invalid_request");
    if(["--describe","--identifiers","--json"].includes(key)) {values.set(key,"true");continue;}
    const v=args[++i];if(!v)throw Error("invalid_request");
    if(key==="--base") {const m=/^([1-9]|1[0-6]):([0-9a-f]{40})$/.exec(v);if(!m||v.length!==m[0].length)throw Error("invalid_request");bases.push({repo:Number(m[1]),oid:m[2]});}else values.set(key,v);
  }
  const describe=values.has("--describe");
  if(!values.get("--record")||!values.get("--host")||!values.has("--json")||
    (describe?(values.has("--identifiers")||values.has("--describe-token")||values.has("--sources")||bases.length>0):(!/^[0-9a-f]{64}$/.test(values.get("--describe-token")??"")||values.get("--describe-token")?.length!==64||!/^[0-9a-f]{64}$/.test(values.get("--sources")??"")||values.get("--sources")?.length!==64||bases.length<1||bases.some((b,i)=>b.repo!==i+1))))throw Error("invalid_request");
  return {record:values.get("--record")!,host:values.get("--host")!,describe,identifiers:values.has("--identifiers"),token:values.get("--describe-token"),sources:values.get("--sources"),bases};
}
/** One explicit invocation. No retries, cache, settings paths or server-local IO. */
export async function sharedPathsCLI(deps:SharedPathsDependencies,args:readonly string[]) {
  const now=deps.now??(()=>performance.now()), start=now(), remaining=()=>20000-(now()-start);
  let choice:Choice;try{choice=parseCLI(args);}catch{return {exitCode:2,stdout:JSON.stringify(unavailable("invalid_request"))+"\n"};}
  const controller=new AbortController();const timer=setTimeout(()=>controller.abort(),Math.max(1,remaining()));
  const signal=controller.signal;
  const check=()=>{if(signal.aborted||remaining()<=0)throw Error("deadline");};
  const query=<T>(fn:()=>Promise<T>)=>sharedPathsQuery(()=>fn(),remaining,signal);
  try {
    const resolve=async()=>{
      const raw=await query(deps.records);
      if(!Array.isArray(raw)||raw.length>32)throw Error("unavailable_reference");
      const records=raw.map(r=>sharedPathsRecord.parse(r));
      const matches=records.filter(r=>r.id===choice.record&&r.hostId===choice.host);
      if(matches.length!==1)throw Error("unavailable_reference");
      return {record:matches[0],executable:await query(deps.executable)};
    };
    const opening=await resolve(), attempt=(deps.attempt??randomUUID)();
    const base={version:1 as const,attempt,...opening,host:choice.host};
    const call=async(mode:SharedPathsMode,extra:Record<string,unknown>={})=>{
      check(); const request=requestSchemas[mode].parse({...base,...extra,budgetMs:Math.floor(remaining())});
      const encoded=Buffer.from(JSON.stringify(request));if(encoded.length>262144)throw Error("resource_limit");
      // Host work gets the remaining total, not the per-SDK-query two-second cap.
      const promise=deps.call(mode,request,{hostId:choice.host,signal});
      let onAbort:()=>void=()=>{};
      let value:unknown;
      try {value=await Promise.race([promise,new Promise<never>((_,reject)=>{onAbort=()=>reject(Error("deadline"));signal.addEventListener("abort",onAbort,{once:true});if(signal.aborted)onAbort();})]);}
      finally{signal.removeEventListener("abort",onAbort);}
      check();
      const response=sharedPathsResponse(mode,Buffer.from(JSON.stringify(value)),request);
      if(response.outcome==="unavailable")throw Error(response.code);
      return response;
    };
    const observed=await observeSharedPathsMembership(deps.sdk,opening.record,remaining,signal);
    let result:unknown;
    if(choice.describe){result=sharedPathsDescribeResponse.parse(await call("describe"));}
    else {
      const selection=choice.bases.map(b=>b.repo);
      const validate=async()=>{const r=sharedPathsValidateResponse.parse(await call("validate",{selection}));if(r.outcome!=="available"||r.token!==choice.token)throw Error("binding_changed");};
      await validate();
      const membership=sharedPathsMembership.parse({...observed,members:observed.members.map((m,i)=>({...m,label:`L${i+1}`}))});
      const collected=sharedPathsCollectResponse.parse(await call("collect",{selection,describeToken:choice.token,sources:choice.sources,bases:choice.bases,membership,membershipDigest:sharedPathsDigest(membership)}));
      if(collected.outcome!=="available")throw Error("internal_unknown");
      await closeSharedPathsMembership(deps.sdk,opening.record,observed,remaining,signal);
      if(sharedPathsDigest(await resolve())!==sharedPathsDigest(opening))throw Error("binding_changed");
      await validate();
      const {version,outcome,scope,consistency,coverage,memberCount,pairs,interval}=collected;
      result=sharedPathsPublic.parse({version,outcome,scope,consistency,coverage,memberCount,pairs,interval,...(choice.identifiers?{identifiers:membership.members.map(({label,threadId,role})=>({label,threadId,role}))}:{})});
    }
    if(choice.describe){await closeSharedPathsMembership(deps.sdk,opening.record,observed,remaining,signal);if(sharedPathsDigest(await resolve())!==sharedPathsDigest(opening))throw Error("binding_changed");}
    const stdout=JSON.stringify(result)+"\n";if(Buffer.byteLength(stdout)>131072)throw Error("resource_limit");check();
    return {exitCode:0,stdout};
  }catch(error){
    const code=error instanceof Error?error.message:"internal_unknown";
    const classified=sharedPathsUnavailable.safeParse({version:1,outcome:"unavailable",code});
    const safe=classified.success?classified.data.code:(code.startsWith("shared_paths_membership")||code.startsWith("shared_paths_query")?"unavailable_membership":"transport_unknown");
    return {exitCode:1,stdout:JSON.stringify(unavailable(safe))+"\n"};
  }finally{clearTimeout(timer);controller.abort();}
}
