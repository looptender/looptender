import { taskTextProblem } from "./task-text.ts";
import { publishReference } from "./registry-host.ts";
import type { Publication } from "./registry-contract.ts";
import { basename, dirname, isAbsolute, join } from "node:path";
import { homedir } from "node:os";
import { realpath } from "node:fs/promises";
import { z } from "zod";
import { refusesFlag, withClientFlag } from "./client-flag.ts";
import { execProgram } from "./executable.ts";
import { goalSummarySchema } from "./status-details.ts";
import { cleanDisplayName, planSchema, refusedReportSchema, servicePathRefusalSchema, continuationCandidateSchema, handoffRequestSummarySchema, type ContinuationCandidate, type HandoffRequestSummary, type Refusal, type SetupFailure, type SetupTarget, type SetupRecord, type DecisionsChoice } from "./setup-contract.ts";
import { durationMs, type Bounds } from "./new-thread-contract.ts";

export type Execute = (bin: string, args: string[], input: string, threadId: string, signal?: AbortSignal) => Promise<{ code: number; data: unknown; emptyStdout?: boolean; timedOut?: boolean; stderr?: string }>;
export const EXECUTE_TIMEOUT_MS = 20_000;
export const execute: Execute = (bin, args, input, threadId, signal) => {
  const env = { ...process.env };
  if (threadId) env.BB_THREAD_ID = threadId;
  else delete env.BB_THREAD_ID;
  return execProgram(bin, args, { timeout: EXECUTE_TIMEOUT_MS, maxBuffer: 1 << 20, signal, env, input }).then(({ error, stdout, stderr }) => {
    let data: unknown = null;
    try { data = JSON.parse(stdout); } catch { }
    const code = error ? (typeof error.code === "number" && error.code !== 0 ? error.code : 1) : 0;
    return { code, data, emptyStdout: stdout === "", timedOut: !!error && error.killed === true, stderr: stderr.slice(0, 4096) };
  });
};

export function maskLine(raw: string, max = 200): string {
  let line = raw.replace(/[\u0000-\u001f\u007f\u0085\u2028\u2029]/g, " ").trim();
  const home = homedir();
  if (home.length > 1) line = line.split(home).join("~");
  return line.length > max ? `${line.slice(0, max - 3)}...` : line;
}

export function warningLines(stderr: string | undefined): string[] {
  const out: string[] = [];
  for (const raw of (stderr ?? "").split("\n")) {
    const line = maskLine(raw);
    if (!line || !/^(?:init:\s*)?warning:/i.test(line)) continue;
    out.push(line);
    if (out.length >= 8) break;
  }
  return out;
}
export function firstErrorLine(stderr: string | undefined): string {
  for (const raw of (stderr ?? "").split("\n")) {
    let line = raw.replace(/[\u0000-\u001f\u007f\u0085\u2028\u2029]/g, " ").trim();
    if (!line || /^warning:/i.test(line)) continue;
    const home = homedir();
    if (home.length > 1) line = line.split(home).join("~");
    return line.length > 200 ? `${line.slice(0, 197)}...` : line;
  }
  return "";
}
function failureOf(result: { code: number; timedOut?: boolean; stderr?: string }, parsedOk: boolean): SetupFailure {
  const line = firstErrorLine(result.stderr);
  if (result.timedOut) return { kind: "timeout", seconds: Math.round(EXECUTE_TIMEOUT_MS / 1000) };
  if (/may already exist/i.test(line)) return { kind: "written", ...(line ? { line } : {}) };
  if (/file exists|already exists/i.test(line)) return { kind: "exists", ...(line ? { line } : {}) };
  if (result.code !== 0) return { kind: "exit", code: Math.min(255, Math.max(0, result.code)), ...(line ? { line } : {}) };
  return { kind: "output", ...(parsedOk ? {} : line ? { line } : {}) };
}
const cliPlan = z.object({
  schemaVersion: z.literal(1), outcome: z.enum(["preview", "created"]),
  goal: z.unknown().optional(), taskPath: z.string().optional(),
  startJson: z.unknown().optional(),
  loop: z.string(), displayName: z.string().max(160).optional(), project: z.string(), configPath: z.string(), stateDir: z.string(),
  primary: z.object({ agent: z.object({ adapter: z.literal("bb"), bbThread: z.string(), provider: z.string() }) }),
  fallbacks: z.array(z.unknown()).length(0),
  limits: planSchema.shape.limits.extend({ failoverOn: z.array(z.unknown()).length(0) }),
  newThreadOffer: z.object({ provider: z.string().min(1).max(64), model: z.string().min(1).max(256) }).optional(),
  idleSpacing: planSchema.shape.idleSpacing,
  decisionsRecord: planSchema.shape.decisionsRecord,
  repositories: planSchema.shape.repositories,
  memory: z.object({ binding: z.enum(["missing", "declared"]).optional() }).passthrough().optional(),
  memoryDir: z.object({ source: z.string().optional() }).passthrough().optional(),
});
const takeoverPlan = cliPlan.extend({
  routes: z.literal("own"),
  fallbacks: z.tuple([z.object({ id: z.string().min(1).max(64), newThread: z.object({ provider: z.string().min(1).max(64), model: z.string().min(1).max(256), permission: z.string().max(32), text: z.string().min(1).max(4096) }) })]),
  limits: planSchema.shape.limits.extend({ failoverOn: z.tuple([z.literal("rate_limit")]) }),
});
export type TakeoverChoice = { provider: string; model: string } | "none" | "detect";
const followingPlan = cliPlan.extend({
  routes: z.literal("standard"),
  fallbacks: z.array(z.object({ id: z.string().min(1).max(64), target: z.object({ agent: z.object({ model: z.string().max(256).optional(), group: z.string().max(256).optional() }) }) })).min(1).max(64),
  limits: planSchema.shape.limits.extend({ failoverOn: z.tuple([z.literal("rate_limit")]) }),
});
const routeLists = z.object({
  schemaVersion: z.literal(1), kind: z.literal("route_lists"),
  standard: z.object({
    state: z.enum(["ok", "missing", "unreadable"]), can: z.array(z.string()),
    routes: z.array(z.object({ provider: z.string(), enter: z.string(), group: z.string(), disabled: z.boolean() }).passthrough()),
  }),
});
function couldApply(r: { provider: string; enter: string; group: string; disabled: boolean }, target: SetupTarget) {
  return !r.disabled && r.enter === "same_conversation" && r.provider === target.provider && r.group !== target.provider;
}
export async function standardRoutesOnHost(input: { bin: string; target: SetupTarget }, signal?: AbortSignal, run: Execute = execute): Promise<{ available: boolean }> {
  try {
    const result = await run(input.bin, ["routes", "list", "--json"], "", input.target.threadId, signal);
    const parsed = routeLists.safeParse(result.data);
    return { available: result.code === 0 && parsed.success && parsed.data.standard.state === "ok" && parsed.data.standard.routes.some(r => couldApply(r, input.target)) };
  } catch {
    return { available: false };
  }
}
export async function setupOnHost(input: { bin: string; target: SetupTarget; name: string; displayName?: string; task: string; dryRun: boolean; withGoal?: boolean; bounds?: Bounds; followStandard?: true; takeover?: TakeoverChoice; succeeds?: string; noIdleSpacing?: true; decisionsRecord?: DecisionsChoice; succeedsVia?: "bb-plugin-form"; repositories?: string[] }, signal?: AbortSignal, run: Execute = execute): Promise<{ plan: z.infer<typeof planSchema>; registration?: Publication; warnings?: string[] } | { refused: Refusal } | { noRoutes: true } | { failed: SetupFailure }> {
  const { bin, target, name, displayName, task, dryRun, withGoal = false, bounds, followStandard, takeover, succeeds, noIdleSpacing, decisionsRecord, succeedsVia, repositories } = input;
  const taskProblem = taskTextProblem(task);
  if (taskProblem) throw new Error(taskProblem);
  const project = await realpath(target.project);
  const args = ["init", "--non-interactive", "--json", "--name", name, "--agent", "bb", "--thread", target.threadId, "--provider", target.provider, "--project", project, "--task-file", "-"];
  if (displayName) args.push("--display-name", displayName);
  if (withGoal) args.push("--with-goal");
  if (succeeds) args.push("--succeeds", succeeds, "--succeeds-via", succeedsVia ?? "bb-plugin");
  for (const r of repositories ?? []) args.push("--repository", r);
  if (decisionsRecord === "decline") args.push("--no-decisions-record");
  else if (decisionsRecord) args.push("--decisions-record", decisionsRecord.path, ...(decisionsRecord.create ? ["--create-decisions-record"] : []));
  if (bounds) args.push("--max-sends", String(bounds.maxSends), "--no-progress-timeout", bounds.noProgressTimeout);
  if (followStandard) args.push("--routes", "standard");
  if (takeover === "none") args.push("--new-thread-provider", "none");
  else if (takeover === "detect") args.push("--detect-takeover");
  else if (takeover) args.push("--new-thread-provider", takeover.provider, "--new-thread-model", takeover.model);
  if (noIdleSpacing) args.push("--no-idle-spacing");
  if (dryRun) args.push("--dry-run");
  const initThread = succeeds ? "" : target.threadId;
  let lastArgs = args;
  let result = await run(bin, args, task, initThread, signal);
  if ((takeover === "detect" || takeover === "none") && refusesFlag({ code: result.code, emptyStdout: result.emptyStdout ?? false, timedOut: result.timedOut ?? false })) {
    const fallbackArgs = takeover === "detect"
      ? args.filter(a => a !== "--detect-takeover")
      : (() => {
          const i = args.indexOf("--new-thread-provider");
          return i >= 0 ? [...args.slice(0, i), ...args.slice(i + 2)] : args;
        })();
    lastArgs = fallbackArgs;
    result = await run(bin, fallbackArgs, task, initThread, signal);
  }
  if (noIdleSpacing && refusesFlag({ code: result.code, emptyStdout: result.emptyStdout ?? false, timedOut: result.timedOut ?? false })) {
    result = await run(bin, lastArgs.filter(a => a !== "--no-idle-spacing"), task, initThread, signal);
  }
  if (succeeds && refusesFlag({ code: result.code, emptyStdout: result.emptyStdout ?? false, timedOut: result.timedOut ?? false })) return { failed: { kind: "too_old" } };
  const refused = result.code !== 0 ? refusedReportSchema.safeParse(result.data) : undefined;
  if (refused?.success) return { refused: refused.data.refusal };
  if (followStandard && result.code === 0 && followingPlan.extend({ fallbacks: z.array(z.unknown()).length(0) }).safeParse(result.data).success) return { noRoutes: true };
  const following = followStandard ? followingPlan.safeParse(result.data) : undefined;
  const taking = typeof takeover === "object" ? takeoverPlan.safeParse(result.data) : undefined;
  if (taking && typeof takeover === "object" && result.code === 0) {
    const nt = taking.success ? taking.data.fallbacks[0].newThread : undefined;
    if (!nt || nt.provider !== takeover.provider || nt.model !== takeover.model) throw new Error("Setup did not report the takeover that was asked for. Nothing was created.");
  }
  const parsed = following ?? taking ?? cliPlan.safeParse(result.data);
  if (result.code !== 0 || !parsed.success) return { failed: failureOf(result, parsed.success) };
  const p = parsed.data;
  if (!isAbsolute(p.configPath) || !["looptender.yaml", "keepgoing.yaml"].includes(basename(p.configPath)) || p.stateDir !== join(dirname(p.configPath), "state")) throw new Error("Setup paths could not be verified.");
  if (p.outcome !== (dryRun ? "preview" : "created") || p.loop !== name || p.project !== project || p.primary.agent.bbThread !== target.threadId || p.primary.agent.provider !== target.provider) throw new Error("Setup returned a different target. No supervisor was started.");
  if (displayName && p.displayName !== undefined && p.displayName !== displayName) throw new Error("Setup did not report the display name that was asked for. Nothing was created.");
  if (repositories?.length && (!p.repositories || p.repositories.map(r => r.path).join("\0") !== repositories.join("\0"))) throw new Error("Setup did not report the repositories that were asked for. Nothing was created.");
  if (bounds && (p.limits.maxSends !== bounds.maxSends || durationMs(p.limits.noProgressTimeout ?? "") !== durationMs(bounds.noProgressTimeout))) throw new Error("Setup did not report the requested loop-wide limits. No supervisor was started.");
  if (withGoal) {
    const goal = z.object({ promptContext: z.literal(true), titleSource: z.literal("loop_name"), specificationSource: z.literal("task_snapshot"), record: goalSummarySchema.optional() }).safeParse(p.goal);
    if (!goal.success || p.taskPath !== join(dirname(p.configPath), "task.md") || (dryRun ? goal.data.record !== undefined : goal.data.record?.revision !== 1)) throw new Error("Goal setup could not be verified. A disabled setup may exist; inspect the destination before retrying.");
  } else if (p.goal !== undefined) throw new Error("Setup unexpectedly included a goal. No supervisor was started.");
  if (noIdleSpacing && p.idleSpacing?.written) throw new Error("Setup reported idle spacing that was turned off. No supervisor was started.");
  const dr = p.decisionsRecord;
  const asked = typeof decisionsRecord === "object" ? decisionsRecord : undefined;
  if (asked ? dr?.source !== (asked.create ? "created" : "named") || dr.path !== asked.path : dr !== undefined && (decisionsRecord === "decline" || !(succeeds && dr.source === "inherited"))) throw new Error("Setup did not report the decisions record that was asked for. Nothing was started.");
  const { startJson, fallbacks, routes: _routes, newThreadOffer, memory, memoryDir, ...plan } = p as typeof p & { routes?: string; newThreadOffer?: { provider: string; model: string } };
  const nt = taking?.success ? taking.data.fallbacks[0].newThread : undefined;
  const takeoverFields = { ...(nt ? { takeover: { provider: nt.provider, model: nt.model, permission: nt.permission, text: nt.text } } : {}), ...(newThreadOffer ? { takeoverOffer: newThreadOffer } : {}) };
  const routes = following?.success ? { list: "standard" as const, handoffOn: "rate_limit" as const, apply: following.data.fallbacks.map(f => ({ id: f.id, model: f.target.agent.model ?? "", group: f.target.agent.group ?? "" })) } : undefined;
  const memoryFields = {
    ...(memory?.binding ? { memoryBinding: memory.binding } : {}),
    ...(memoryDir ? { hasMemoryDir: true } : {}),
  };
  void fallbacks;
  const warnings = dryRun ? [] : warningLines(result.stderr);
  return { ...(dryRun ? {} : { registration: await publishReference(bin, p.configPath, target.threadId, target.provider, signal, run) }), ...(warnings.length ? { warnings } : {}), plan: planSchema.parse({ ...plan, ...(startJson === true ? { startJson: true } : {}), ...(withGoal ? { withGoal: true } : {}), ...(routes ? { routes } : {}), ...takeoverFields, ...memoryFields, threadId: target.threadId, provider: target.provider }) };
}

const registryListShape = z.object({
  entries: z.array(z.object({ loop: z.string(), configPath: z.string() })).max(128),
});
const candidateStatusShape = z.object({
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  controlState: z.string(),
  control: z.object({ supersededBy: z.unknown().optional() }).passthrough().optional(),
  archived: z.object({ continuedIn: z.unknown().optional() }).passthrough().optional(),
  naming: z.object({ displayName: z.string().optional(), project: z.string().optional() }).passthrough().optional(),
  primaryAgent: z.object({ adapter: z.string().optional(), bbThread: z.string().optional() }).passthrough().optional(),
  successorThread: z.object({ thread: z.string().optional(), superseded: z.string().optional(), unavailable: z.string().optional() }).passthrough().optional(),
  decisionsRecord: z.object({ state: z.string().optional() }).passthrough().optional(),
  memoryDir: z.object({ state: z.string().optional() }).passthrough().optional(),
  memory: z.object({ binding: z.string().optional() }).passthrough().optional(),
});

export async function continuationCandidatesOnHost(
  input: { bin: string; target: SetupTarget; extraPaths?: string[]; configPath?: string },
  signal?: AbortSignal,
  run: Execute = execute,
): Promise<{ candidates: ContinuationCandidate[]; movedThreads?: string[] }> {
  const paths = new Set<string>();
  const inExtra = !!input.configPath && (input.extraPaths ?? []).includes(input.configPath);
  if (!inExtra) {
    try {
      const reg = await run(input.bin, ["registry", "list", "--private", "--json"], "", input.target.threadId, signal);
      const parsed = reg.code === 0 ? registryListShape.safeParse(reg.data) : undefined;
      if (parsed?.success) for (const e of parsed.data.entries) paths.add(e.configPath);
    } catch { }
  }
  for (const p of input.extraPaths ?? []) paths.add(p);
  const allPaths = input.configPath
    ? (paths.has(input.configPath) ? [input.configPath] : [])
    : [...paths].slice(0, 128);
  const projectBase = basename(await realpath(input.target.project).catch(() => input.target.project));
  const candidates: ContinuationCandidate[] = [];
  const moved = new Set<string>();
  const queue = [...allPaths];
  const worker = async () => {
    while (queue.length > 0) {
      const configPath = queue.shift()!;
      try {
        const res = await run(input.bin, ["status", "--json", "-c", configPath], "", input.target.threadId, signal);
        if (res.code !== 0) continue;
        const parsed = candidateStatusShape.safeParse(res.data);
        if (!parsed.success) continue;
        const s = parsed.data;
        const bound = s.primaryAgent?.adapter === "bb" && s.primaryAgent.bbThread && s.primaryAgent.bbThread.length <= 200 ? s.primaryAgent.bbThread : undefined;
        if (s.controlState === "superseded" || s.archived?.continuedIn !== undefined || s.control?.supersededBy !== undefined) { if (bound) moved.add(bound); continue; }
        const rawDisplay = cleanDisplayName(s.naming?.displayName);
        const displayName = rawDisplay && rawDisplay !== s.loop ? rawDisplay : undefined;
        const project = s.naming?.project?.replace(/\s+/g, " ").trim().slice(0, 120);
        const sameProject = !!projectBase && project === projectBase;
        const archived = s.archived !== undefined && s.archived !== null;
        const d = s.successorThread;
        const declared = d?.thread && !d.superseded && !d.unavailable && /^thr_[A-Za-z0-9_-]{1,128}$/.test(d.thread) ? d.thread : undefined;
        candidates.push(continuationCandidateSchema.parse({
          configPath,
          loop: s.loop,
          ...(displayName ? { displayName } : {}),
          ...(project ? { project } : {}),
          sameProject,
          controlState: s.controlState.slice(0, 64),
          archived,
          ...(bound ? { threadId: bound } : {}),
          ...(declared ? { successorThread: declared } : {}),
          ...(s.decisionsRecord?.state === "present" ? { hasDecisionsRecord: true } : {}),
          ...(s.memory?.binding === "declared" ? { hasMemoryBinding: true } : {}),
          ...(s.memoryDir?.state === "present" ? { hasMemoryDir: true } : {}),
        }));
      } catch { }
    }
  };
  await Promise.all(Array.from({ length: Math.min(6, allPaths.length) }, worker));
  candidates.sort((a, b) => {
    const rank = (c: ContinuationCandidate) => (c.archived ? 2 : 0) + (c.sameProject ? 0 : 1);
    const diff = rank(a) - rank(b);
    if (diff !== 0) return diff;
    return (a.displayName ?? a.loop).localeCompare(b.displayName ?? b.loop);
  });
  return { candidates, ...(moved.size ? { movedThreads: [...moved].slice(0, 128) } : {}) };
}
export async function commandOnHost(input: { bin: string; record: SetupRecord; operation: "status" | "doctor" | "start" | "pause" | "resume" | "stop"; json?: true }, signal?: AbortSignal, run: Execute = execute) {
  const { bin, record, operation } = input;
  const args: string[] = [operation];
  if (operation === "status" || operation === "doctor") args.push("--json");
  if (operation === "start") args.push("--background");
  if (operation === "start" && input.json === true) args.push("--json");
  if (operation === "status") {
    return withClientFlag(bin, (extra) => run(bin, [...args, ...extra, "-c", record.configPath], "", record.threadId, signal), (r) => ({ code: r.code, emptyStdout: r.emptyStdout ?? false, timedOut: r.timedOut ?? false }));
  }
  args.push("-c", record.configPath);
  const result = await run(bin, args, "", record.threadId, signal);
  const started = result.code === 0 && (input.json !== true || z.object({ schemaVersion: z.literal(1), outcome: z.literal("started") }).safeParse(result.data).success);
  return operation === "start" && started ? { ...result, registration: await publishReference(bin, record.configPath, record.threadId, record.provider, signal, run) } : result;
}

const serviceUnsupportedPattern = /user-service management currently supports macOS GUI LaunchAgents and Linux systemd user services|unknown subcommand|expected install, remove, or status/i;
const serviceAlreadyRecordedPattern = /already recorded|existing or unknown registration/i;

export async function startServiceOnHost(
  input: { bin: string; record: SetupRecord; enable: boolean; json?: true },
  signal?: AbortSignal,
  run: Execute = execute,
): Promise<{ code: number; data: unknown; registration?: Publication; method?: "service" | "background" }> {
  const { bin, record, enable, json } = input;
  let keptService = false;
  let svc = await run(bin, ["service", "install", "--json", "-c", record.configPath], "", record.threadId, signal);
  if (svc.code !== 0) {
    if (serviceUnsupportedPattern.test(svc.stderr ?? "")) {
      const bg = await commandOnHost({ bin, record, operation: "start", ...(json ? { json } : {}) }, signal, run);
      return { ...bg, method: "background" };
    }
    if (serviceAlreadyRecordedPattern.test(svc.stderr ?? "")) {
      const st = await run(bin, ["status", "--json", "-c", record.configPath], "", record.threadId, signal);
      const daemonState = typeof st.data === "object" && st.data !== null ? (Reflect.get(st.data, "daemon") as { state?: unknown } | undefined)?.state : undefined;
      if (st.code !== 0 || daemonState === "responsive") {
        return { code: svc.code, data: svc.data };
      }
      const rm = await run(bin, ["service", "remove", "--json", "-c", record.configPath], "", record.threadId, signal);
      if (rm.code !== 0) {
        return { code: rm.code, data: rm.data };
      }
      svc = await run(bin, ["service", "install", "--json", "-c", record.configPath], "", record.threadId, signal);
      if (svc.code !== 0) {
        return { code: svc.code, data: svc.data };
      }
    } else {
      const kept = servicePathRefusalSchema.safeParse(svc.data);
      if (!kept.success || kept.data.installed !== true) return { code: svc.code, data: svc.data };
      const st = await run(bin, ["status", "--json", "-c", record.configPath], "", record.threadId, signal);
      const daemonState = typeof st.data === "object" && st.data !== null ? (Reflect.get(st.data, "daemon") as { state?: unknown } | undefined)?.state : undefined;
      if (st.code !== 0 || daemonState !== "responsive") return { code: svc.code, data: svc.data };
      keptService = true;
    }
  }
  if (enable) {
    const en = await run(bin, ["enable", "-c", record.configPath], "", record.threadId, signal);
    if (en.code !== 0) {
      if (!keptService) await run(bin, ["service", "remove", "--json", "-c", record.configPath], "", record.threadId, signal).catch(() => {});
      return { code: en.code, data: en.data };
    }
  }
  const registration = await publishReference(bin, record.configPath, record.threadId, record.provider, signal, run);
  return { code: 0, data: { schemaVersion: 1, outcome: "started" }, registration, method: "service" };
}

const handoffRequestCreateReport = z.object({
  schemaVersion: z.literal(1),
  request: handoffRequestSummarySchema,
});
const handoffRequestStatusReport = z.object({
  schemaVersion: z.literal(1),
  id: z.string().regex(/^hreq_[0-9a-f]{32}$/),
  status: z.enum(["pending", "approved", "rejected", "expired", "not_found"]),
  request: handoffRequestSummarySchema.optional(),
});

export async function handoffRequestOnHost(
  input:
    | {
        operation: "create";
        bin: string;
        target: SetupTarget;
        name: string;
        displayName?: string;
        task: string;
        succeeds: string;
        withGoal?: boolean;
        followStandard?: true;
        noIdleSpacing?: true;
        decisionsRecord?: DecisionsChoice;
        repositories?: string[];
        takeover?: { provider: string; model: string };
      }
    | { operation: "status"; bin: string; target: SetupTarget; requestId: string },
  signal?: AbortSignal,
  run: Execute = execute,
): Promise<{ request: HandoffRequestSummary } | { failed: SetupFailure }> {
  if (input.operation === "status") {
    const res = await run(input.bin, ["handoff-request", "status", "--id", input.requestId, "--json"], "", input.target.threadId, signal);
    const parsed = res.code === 0 ? handoffRequestStatusReport.safeParse(res.data) : undefined;
    if (!parsed?.success) return { failed: failureOf(res, false) };
    const req: HandoffRequestSummary = parsed.data.request ?? { id: parsed.data.id, status: parsed.data.status };
    return { request: { ...req, status: parsed.data.status } };
  }
  const problem = taskTextProblem(input.task);
  if (problem) throw new Error(problem);
  const project = await realpath(input.target.project);
  const args = [
    "handoff-request", "create",
    "--kind", "continue",
    "--succeeds", input.succeeds,
    "--name", input.name,
    "--project", project,
    "--thread", input.target.threadId,
    "--provider", input.target.provider,
    "--task-file", "-",
    "--json",
  ];
  const displayName = input.displayName !== undefined ? cleanDisplayName(input.displayName) : undefined;
  if (input.displayName !== undefined && !displayName) throw new Error("Enter a readable loop name with printable characters.");
  if (displayName) args.push("--display-name", displayName);
  if (input.withGoal) args.push("--with-goal");
  if (input.followStandard) args.push("--routes", "standard");
  if (input.noIdleSpacing) args.push("--no-idle-spacing");
  if (input.decisionsRecord === "decline") args.push("--no-decisions-record");
  else if (typeof input.decisionsRecord === "object") {
    args.push("--decisions-record", input.decisionsRecord.path);
    if (input.decisionsRecord.create) args.push("--create-decisions-record");
  }
  for (const repo of input.repositories ?? []) args.push("--repository", repo);
  if (input.takeover) {
    args.push("--new-thread-provider", input.takeover.provider, "--new-thread-model", input.takeover.model);
  }
  const res = await run(input.bin, args, input.task, input.target.threadId, signal);
  const parsed = res.code === 0 ? handoffRequestCreateReport.safeParse(res.data) : undefined;
  if (!parsed?.success) return { failed: failureOf(res, false) };
  return { request: parsed.data.request };
}
