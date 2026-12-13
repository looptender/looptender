import { taskTextProblem } from "./task-text.ts";
import type { SetupResult } from "./setup-contract.ts";
import { boundsPhrase, loopName, markerSchema, newThreadInput, planBounds, sameBounds, stricter, type Bounds, type NewThreadInput, type NewThreadResult, type Outcome, type StartMode } from "./new-thread-contract.ts";

export const INTENT_TTL_MS = 120_000;
export const JOB_WAIT_MS = 600_000;
export const MAX_INTENTS = 16;
const MAX_JOBS = 32;

export interface Dispatch {
  data: unknown;
  threadId: string; projectId: string; threadCreatedAt: number;
  attempt: string; initiator: string; senderThreadId: string | null; parentThreadId: string | null; sourceThreadId: string | null;
  queued: number; text: string;
  threadStatus: string;
}
type SetupCall = { action: "preview" | "create" | "start"; threadId: string; name?: string; task?: string; ticket?: string; withGoal?: boolean };
export interface NewThreadDependencies {
  now(): number;
  id(): string;
  mode(): Promise<StartMode>;
  unavailable(): Promise<string | null>;
  capacity(): Promise<{ used: number; max: number }>;
  ready(threadId: string): Promise<{ project: string } | { reason: string } | null>;
  supervision(threadId: string): Promise<"none" | "supervised" | "unverified">;
  setup(input: SetupCall, bounds: Bounds): Promise<SetupResult>;
  changed(): void;
}
interface Intent { id: string; draftKey: string; projectId: string; bounds: Bounds; mode: StartMode; createdAt: number; expires: number; threadId?: string }
interface Job {
  threadId: string; task: string; bounds: Bounds; mode: StartMode; expires: number; outcome: Outcome;
  withdrawn?: string;
}

const NOT_READY = "This thread's first turn did not start in time, so looptender set nothing up. Use Add to Looptender to set it up here.";
const NOT_MATCHED = "looptender could not confirm that this thread is the one Add to Looptender was turned on for, so nothing was created or started. Use Add to Looptender to set it up here.";
const NOT_SENT = "The message may not have been sent, so looptender set nothing up and started nothing.";
const LIMITS = "Setup did not report the loop-wide limits that were asked for, so looptender did not create it. Nothing was created or started.";
const FULL = (c: { used: number; max: number }) => `This plugin already holds ${c.used} of ${c.max} setups, which is the most it can hold, and it has no way to remove one yet. Add to Looptender cannot create another.`;

export function createNewThreadController(d: NewThreadDependencies) {
  const intents = new Map<string, Intent>();
  const jobs = new Map<string, Job>();
  let queue: Promise<unknown> = Promise.resolve();
  const serialize = <T>(fn: () => Promise<T>): Promise<T> => { const next = queue.then(fn, fn); queue = next.catch(() => {}); return next; };
  const fail = (job: Job, message: string, extra: Partial<Outcome> = {}) => { job.task = ""; job.outcome = { state: "failed", message, ...extra }; };
  const withdraw = (job: Job, message: string) => { job.withdrawn = message; fail(job, message); d.changed(); };
  const chains = new Map<string, Promise<void>>();
  const queue_ = (threadId: string): Promise<void> => {
    const next = (chains.get(threadId) ?? Promise.resolve()).then(() => advance(threadId)).catch(() => {});
    chains.set(threadId, next);
    void next.then(() => { if (chains.get(threadId) === next) chains.delete(threadId); });
    return next;
  };
  const prune = () => {
    const now = d.now();
    for (const [key, i] of intents) if (i.expires < now) intents.delete(key);
    for (const job of jobs.values()) if (job.outcome.state === "waiting" && job.expires < now) fail(job, NOT_READY);
    for (const key of jobs.keys()) { if (jobs.size <= MAX_JOBS) break; if (jobs.get(key)?.outcome.state !== "waiting") jobs.delete(key); }
  };
  const explain = (threadId: string, message: string) => {
    if (jobs.size < MAX_JOBS * 2) jobs.set(threadId, { threadId, task: "", bounds: { maxSends: 1, noProgressTimeout: "2h" }, mode: "manual", expires: 0, outcome: { state: "failed", message } });
  };

  const advance = async (threadId: string) => {
    const job = jobs.get(threadId);
    if (!job || job.outcome.state !== "waiting") return;
    if (d.now() > job.expires) { fail(job, NOT_READY); d.changed(); return; }
    let ready: Awaited<ReturnType<NewThreadDependencies["ready"]>>;
    try { ready = await d.ready(threadId); } catch { ready = null; }
    if (!ready) return;
    if (jobs.get(threadId) !== job || job.withdrawn) return;
    if ("reason" in ready) { fail(job, ready.reason); d.changed(); return; }
    const task = job.task;
    let attempted: { loop: string; configPath: string } | undefined;
    try {
      const supervision = await d.supervision(threadId);
      if (supervision !== "none") { fail(job, supervision === "supervised" ? "Another loop is already registered for this thread; this does not establish current activity. Nothing was created or started. Open its diagnostics to review the configured task, holds and supported reuse or attachment choices." : "looptender could not check whether this thread is already supervised, so it set nothing up. Refresh, then use Add to Looptender."); return; }
      const capacity = await d.capacity();
      if (capacity.used >= capacity.max) { fail(job, FULL(capacity)); return; }
      const preview = await d.setup({ action: "preview", threadId, name: loopName(ready.project, d.id()), task, withGoal: true }, job.bounds);
      if (!preview.ok || !preview.ticket || !preview.plan) { fail(job, preview.message || "Setup could not be previewed. Nothing was created."); return; }
      if (jobs.get(threadId) !== job || job.withdrawn) return;
      const planned = planBounds(preview.plan.limits);
      if (!planned || !sameBounds(planned, job.bounds)) { fail(job, LIMITS); return; }
      attempted = { loop: preview.plan.loop, configPath: preview.plan.configPath };
      const created = await d.setup({ action: "create", threadId, ticket: preview.ticket, task, withGoal: true }, job.bounds);
      job.task = "";
      if (created.refused) { fail(job, created.message); return; }
      if (!created.ok || !created.record) {
        fail(job, `${created.message || "Setup could not be confirmed."} A switched-off setup named ${attempted.loop} may exist on this thread's host and was not started. Check it there with looptender status -c (installed as keepgoing in releases up to v0.2.0) on the path below; to discard it, run looptender registry remove --id <id> for it (looptender registry list shows the id), then delete its directory.`, attempted);
        return;
      }
      const l = preview.plan.limits;
      job.outcome = {
        state: "ready", loop: created.record.loop, bounds: planned,
        cadence: `Checks every ${l.interval}. Nudges a stalled turn after ${l.stallAfter}, at most ${l.maxNudges} times. Re-prompts an error at most ${l.maxReprompts} times, ${l.backoff} apart. No fallbacks.`,
        message: created.canStart ? "Created from this thread's first message. It is switched off until you start it." : `Created from this thread's first message and left switched off: ${created.message}`,
        startedAutomatically: false,
      };
      if (job.withdrawn) {
        job.outcome = { ...job.outcome, message: "Created from this thread's first message, then the request was withdrawn while it was being set up, so it was left switched off and not started. Start it here if you still want it." };
        return;
      }
      if (job.mode === "automatic" && created.canStart && await d.mode() === "automatic" && jobs.get(threadId) === job && !job.withdrawn) {
        const started = await d.setup({ action: "start", threadId }, job.bounds);
        job.outcome = started.started === true
          ? { ...job.outcome, startedAutomatically: true, message: "Started when this thread was created." }
          : { ...job.outcome, message: started.refused ? `Created from this thread's first message and left switched off. ${started.message}` : `Created from this thread's first message. It was not started automatically${started.ok ? `: ${started.message}` : ", because the start could not be confirmed, and it was not tried again. Check the status below, then start it here if it is not running."}` };
      }
    } catch {
      fail(job, attempted
        ? `Setup could not complete. A switched-off setup named ${attempted.loop} may exist on this thread's host and was not started. Check it there with looptender status -c (installed as keepgoing in releases up to v0.2.0) on the path below; to discard it, run looptender registry remove --id <id> for it (looptender registry list shows the id), then delete its directory.`
        : "Setup could not complete. Nothing was created or started.", attempted);
    } finally { job.task = ""; d.changed(); }
  };

  const handle = async (input: NewThreadInput): Promise<NewThreadResult> => {
    prune();
    if (input.action === "outcome") {
      void queue_(input.threadId);
      return { ok: true, message: "", outcome: jobs.get(input.threadId)?.outcome ?? { state: "none", message: "" } };
    }
    if (input.action === "cancel") {
      const intent = intents.get(input.intent);
      if (intent && !intent.threadId) intents.delete(input.intent);
      const job = intent?.threadId ? jobs.get(intent.threadId) : undefined;
      if (job && !job.withdrawn && !job.outcome.startedAutomatically) {
        if (job.outcome.state === "waiting") withdraw(job, NOT_SENT);
        else job.withdrawn = NOT_SENT;
      }
      return { ok: true, message: "Add to Looptender is off." };
    }
    const reason = await d.unavailable();
    if (reason) return { ok: false, message: reason };
    const current = await d.mode();
    const setups = await d.capacity();
    if (setups.used >= setups.max) return { ok: false, message: FULL(setups), setups };
    if (input.action === "check") return { ok: true, mode: current, setups, message: "" };
    const mode = stricter(input.shownMode, current);
    for (const [key, i] of intents) if (i.draftKey === input.draftKey && !i.threadId) intents.delete(key);
    if (intents.size >= MAX_INTENTS) return { ok: false, message: "Too many Add to Looptender requests are waiting. Wait two minutes and try again." };
    const now = d.now();
    const intent: Intent = { id: d.id(), draftKey: input.draftKey, projectId: input.projectId, bounds: input.bounds, mode, createdAt: now, expires: now + INTENT_TTL_MS };
    intents.set(intent.id, intent);
    return { ok: true, mode, setups, intent: intent.id, expiresAt: intent.expires, message: boundsPhrase(input.bounds) };
  };

  return {
    call: (raw: NewThreadInput): Promise<NewThreadResult> => serialize(async () => {
      try { return await handle(newThreadInput.parse(raw)); }
      catch { return { ok: false, message: "Add to Looptender could not be checked. Nothing was created or started." }; }
    }),
    dispatched(x: Dispatch): void {
      try {
        prune();
        const job = jobs.get(x.threadId);
        if (x.data === null || x.data === undefined) {
          if (job && !job.withdrawn && job.outcome.state === "waiting" && x.threadStatus === "pending" && x.attempt === "start-turn" && x.queued === 0) withdraw(job, NOT_MATCHED);
          return;
        }
        const parsed = markerSchema.safeParse(x.data);
        if (!parsed.success) return;
        const intent = intents.get(parsed.data.intent);
        if (intent?.threadId === x.threadId || job) return;
        if (!intent || intent.threadId || intent.expires < d.now()) return explain(x.threadId, NOT_MATCHED);
        intent.threadId = x.threadId;
        const exact = x.projectId === intent.projectId && x.attempt === "start-turn" && x.initiator === "user" && x.senderThreadId === null && x.parentThreadId === null && x.sourceThreadId === null && x.queued === 0 && x.threadCreatedAt >= intent.createdAt;
        if (!exact) return explain(x.threadId, NOT_MATCHED);
        const taskProblem = taskTextProblem(x.text);
        if (taskProblem) return explain(x.threadId, `${taskProblem} Nothing was created. Looptender left the message unchanged. The same limit applies in Add to Looptender; this plugin cannot import a larger task.`);
        jobs.set(x.threadId, { threadId: x.threadId, task: x.text, bounds: intent.bounds, mode: intent.mode, expires: d.now() + JOB_WAIT_MS, outcome: { state: "waiting", message: "looptender is waiting for this thread's first turn to start, then sets it up from the first message." } });
      } catch { }
    },
    advance: (threadId: string): Promise<void> => queue_(threadId),
    whenIdle: async (): Promise<void> => { while (chains.size) await Promise.all([...chains.values()]); },
    forget(threadId: string): void { jobs.delete(threadId); },
    held(): { requests: number; threads: number; taskBytes: number } {
      let taskBytes = 0;
      for (const job of jobs.values()) taskBytes += Buffer.byteLength(job.task);
      return { requests: intents.size, threads: jobs.size, taskBytes };
    },
    dispose(): void { intents.clear(); jobs.clear(); },
  };
}
