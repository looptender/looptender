import { taskTextProblem } from "./task-text.ts";
import { continueByPerson, fromAppForm, VIA_APP_FORM } from "./app-form.ts";
import { publicationMessage, type Publication } from "./registry-contract.ts";
import { createHash, randomUUID } from "node:crypto";
import { z } from "zod";
import { goalDetails } from "./status-details.ts";
import { SetupProjectRequiredError, cleanDisplayName, conversationTask, checkSchema, failureMessage, refusalMessage, refusedReportSchema, setupInput, targetOf, statusFollowsStandard, type ContinuationCandidate, type HandoffRequestSummary, type Refusal, type SetupFailure, type SetupTarget, type SetupPlan, type SetupRecord, type SetupResult, type ThreadSetupMeta, type DecisionsChoice } from "./setup-contract.ts";
import { planBounds, sameBounds, type Bounds } from "./new-thread-contract.ts";
import type { TakeoverChoice } from "./setup-host.ts";
import { lineageOf, pickPredecessor, type Predecessor, type ThreadLinks } from "./predecessor.ts";

/**
 * Everything init takes beyond the target, the task and the goal choice,
 * as one object, so a new option is a new field rather than another
 * trailing positional parameter every caller must line up.
 */
export interface InitOptions {
  bounds?: Bounds;
  displayName?: string;
  followStandard?: boolean;
  takeover?: TakeoverChoice;
  // Configuration path of the loop this setup continues (--succeeds).
  succeeds?: string;
  // Leave loop.progress.idle_spacing out of the new configuration.
  noIdleSpacing?: boolean;
  // The person's decisions record choice (decisionsChoiceSchema).
  decisionsRecord?: DecisionsChoice;
  // How a succession was asked for, recorded by looptender (init
  // --succeeds-via): set with `succeeds` only after the app form's
  // cooperative marker was checked (app-form.ts). Never a person.
  succeedsVia?: typeof VIA_APP_FORM;
  // With succeeds: the repositories the new loop tracks (init --repository),
  // as the person edited the previewed list.
  repositories?: string[];
}
/**
 * The continuation fields of one setup action, built once and passed to
 * every init call for it (each preview path, the re-check and create), so
 * no call can name an earlier loop without saying how it was asked: through
 * the BB plugin's form, never as a person (app-form.ts). Built only after
 * the marker check.
 */
function continuationOf(succeeds: string | undefined, repositories?: string[]): Pick<InitOptions, "succeeds" | "succeedsVia" | "repositories"> {
  return succeeds ? { succeeds, succeedsVia: VIA_APP_FORM, ...(repositories?.length ? { repositories } : {}) } : {};
}
export interface SetupDependencies {
  target(threadId: string): Promise<SetupTarget>;
  binary(): Promise<string>;
  records(): Promise<SetupRecord[]>;
  save(records: SetupRecord[]): Promise<void>;
  guard(threadId: string): Promise<void>;
  init(bin: string, target: SetupTarget, name: string, task: string, dryRun: boolean, withGoal: boolean, options?: InitOptions): Promise<{ plan: SetupPlan; registration?: Publication; warnings?: string[] } | { refused: Refusal } | { noRoutes: true } | { failed: SetupFailure }>;
  // Whether the host's looptender has a standard route list with routes.
  standardRoutes(bin: string, target: SetupTarget): Promise<boolean>;
  command(bin: string, record: SetupRecord, operation: "status" | "doctor" | "start", json?: true): Promise<{ code: number; data: unknown; registration?: Publication; method?: "service" | "background" }>;
  // What BB's metadata for the thread says about whether it has had a turn.
  // Optional: absent means "unknown", and the built-in task covers that.
  conversation?(threadId: string): Promise<"none" | "unknown">;
  // Thread title from BB metadata (never transcript content), for default slug.
  threadTitle?(threadId: string): Promise<string | undefined>;
  // Thread provider/model metadata from BB (never transcript content).
  threadMeta?(threadId: string): Promise<ThreadSetupMeta | undefined>;
  // Existing loops on this host that a new setup can continue (--succeeds).
  // When `configPath` is set, validate only that loop rather than scanning all.
  continuationCandidates?(bin: string, target: SetupTarget, configPath?: string): Promise<ContinuationCandidate[]>;
  // A thread's BB lineage (parent and "Continue from" source), metadata only.
  threadLinks?(threadId: string): Promise<ThreadLinks>;
  // Every loop's bound thread for a predecessor search: the continuable
  // candidates, and the threads whose loop was continued elsewhere.
  predecessorScan?(bin: string, target: SetupTarget): Promise<{ candidates: ContinuationCandidate[]; movedThreads: string[] }>;
  // File or check a pending handoff approval request for Looptender's panel
  // (never overrides a predecessor hold here; mutates zero loop controls).
  handoffRequestCreate?(bin: string, target: SetupTarget, name: string, task: string, succeeds: string, options?: { displayName?: string; withGoal?: boolean; followStandard?: boolean; noIdleSpacing?: boolean; decisionsRecord?: DecisionsChoice; repositories?: string[]; takeover?: { provider: string; model: string } }): Promise<{ request: HandoffRequestSummary } | { failed: SetupFailure }>;
  handoffRequestStatus?(bin: string, target: SetupTarget, requestId: string): Promise<{ request: HandoffRequestSummary } | { failed: SetupFailure }>;
  // Register a server-side handoff workflow session bound strictly to the
  // (threadId, predecessorConfigPath, predecessorThreadId) pair that just latched.
  onHandoffLatched?(session: { threadId: string; predecessorConfigPath: string; predecessorThreadId?: string }): string | undefined;
  changed(): void;
}
const agent = z.object({ adapter: z.literal("bb"), bbThread: z.string(), provider: z.string() });
const statusSchema = z.object({
  target: z.string(), primaryAgent: agent, targetAgent: agent, controlState: z.string(),
  goal: z.unknown().optional(), goalError: z.unknown().optional(),
  redundancy: z.unknown().optional(),
  daemon: z.object({ state: z.string() }).optional(),
});
const doctorSchema = z.object({ schemaVersion: z.literal(1), targetAgent: agent, checks: z.array(checkSchema).max(300) });
const startedReport = z.object({ schemaVersion: z.literal(1), outcome: z.literal("started") });
const equal = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
const digest = (s: string) => createHash("sha256").update(s).digest("hex");

/** The most setups the plugin keeps a reference to. There is no removal yet. */
export const MAX_SETUPS = 32;
/** How long one host's loop scan answers banners, on any thread: the form's
 *  own check is always fresh, so a banner may be this much behind. */
export const SCAN_SHARE_MS = 60_000;

export function createSetupController(d: SetupDependencies) {
  const previews = new Map<string, { target: SetupTarget; name: string; displayName?: string; taskHash: string; withGoal: boolean; followStandard: boolean; takeover: "on" | "off"; noIdleSpacing: boolean; choice?: TakeoverChoice; succeeds?: string; succeedsMeta?: { configPath: string; loop: string; displayName?: string; held?: boolean; thread?: string }; repositories?: string[]; decisionsRecord?: DecisionsChoice; bounds?: Bounds; bin: string; plan: SetupPlan; expires: number }>();
  const pendingApprovals = new Map<string, { threadId: string; predecessorConfigPath: string; predecessorThreadId?: string; expires: number }>();
  const offers = new Map<string, { provider: string; model: string }>();
  let queue: Promise<unknown> = Promise.resolve();
  const serialize = <T>(fn: () => Promise<T>): Promise<T> => {
    const next = queue.then(fn, fn);
    queue = next.catch(() => {});
    return next;
  };
  const sameTarget = async (r: SetupRecord) => {
    const now = await d.target(r.threadId);
    if (!equal(now, targetOf(r))) throw new SetupPolicyError("The thread's environment or provider changed. Setup does not transfer an existing loop.");
  };
  const inspect = async (bin: string, saved: SetupRecord): Promise<SetupResult> => {
    let r = saved;
    await sameTarget(r);
    const status = await d.command(bin, r, "status");
    const s = statusSchema.safeParse(status.data);
    const matches = (a: z.infer<typeof agent>) => a.bbThread === r.threadId && a.provider === r.provider;
    // Only a loop that follows the standard route list has other routes, and
    // can be on one of them: its routes are this thread on another model, so
    // the target agent is still this thread. Status says which it is, so a
    // flag an older plugin build dropped from the record is restored here.
    const follows = statusFollowsStandard(status.data);
    if (status.code !== 0 || !s.success || (!follows && (s.data.redundancy !== undefined || s.data.target !== "primary")) || !matches(s.data.primaryAgent) || !matches(s.data.targetAgent)) throw new SetupPolicyError("The saved loop target could not be verified. No start or transfer was performed.");
    if (follows && r.followsStandard !== true) {
      const restored = { ...r, followsStandard: true as const };
      try { await d.save((await d.records()).map(x => x.id === r.id ? restored : x)); r = restored; } catch { /* shown as following; saved next time */ }
    }
    const result = await d.command(bin, r, "doctor");
    const report = doctorSchema.safeParse(result.data);
    if (!report.success || !matches(report.data.targetAgent)) return { ok: true, record: r, canStart: false, message: "Setup is saved, but diagnostics could not verify this target. Check host access and retry diagnostics." };
    const checks = report.data.checks;
    const goal = goalDetails(s.data.goal, s.data.goalError);
    // "Unsupervised" (supervisor.schedule) is the problem Start fixes, so it
    // alone never blocks Start; every other error does.
    const blocking = checks.filter(c => c.status === "error" && c.id !== "supervisor.schedule");
    const onlyUnsupervised = result.code !== 0 && blocking.length === 0 && checks.some(c => c.status === "error");
    const canStart = !r.registryId && goal.goalState !== "unavailable" && (result.code === 0 || onlyUnsupervised) && checks.some(c => c.id === "agent.primary.target" && c.status === "ok") && blocking.length === 0 && ["disabled", "enabled"].includes(s.data.controlState) && s.data.daemon?.state !== "responsive";
    return { ok: true, record: r, ...goal, checks, canStart, message: r.registryId ? "Imported loop reference saved. This panel does not start imported loops; inspect check evidence and use the host CLI separately when appropriate." : canStart ? "Review the diagnostics, then start background supervision when ready." : "Setup is saved. Existing holds, a responding daemon, or diagnostic failures prevent another start here." };
  };
  // Continuing a loop is one reviewed action, offered only when it leaves
  // one supervising loop: init --succeeds (its guard, judged in the dry run,
  // allows a succession only from an earlier loop that holds itself with its
  // own await-user, or that is otherwise not holding a hold its thread could
  // not clear) and the earlier loop is not supervising. Create then creates
  // the new loop and starts it. Nothing is done to the earlier loop: the new
  // loop's first completed check archives it. If the earlier loop is found
  // supervising again, or is no longer listed, at Create, the new loop is
  // created but not started, and the result says why.
  const continueAfterCreate = async (bin: string, target: SetupTarget, record: SetupRecord, succeeds: string, meta: { loop: string; displayName?: string }, warnings: string[] | undefined, registration: Publication | undefined): Promise<SetupResult> => {
    const name = meta.displayName ?? meta.loop;
    const extra = { ...(warnings?.length ? { warnings } : {}) };
    let blocked: string | undefined;
    try {
      const now = (await d.continuationCandidates?.(bin, target, succeeds) ?? []).find(c => c.configPath === succeeds);
      if (!now) blocked = `${name} is no longer listed on this host, so whether it still supervises cannot be told`;
      else if (now.controlState === "enabled") blocked = `${name} is supervising${now.threadId ? ` ${now.threadId}` : ""} again`;
    } catch { blocked = `${name} could not be read`; }
    d.changed();
    if (blocked) {
      let inspected: SetupResult = { ok: true, record, canStart: false, message: "" };
      try { inspected = await inspect(bin, record); } catch { /* shown below */ }
      return { ...inspected, ...extra, continued: { loop: meta.loop, started: false }, message: `This loop was created and continues ${name}, but ${blocked}, so this loop was not started: two loops could supervise. ${supervisingHint(name, succeeds, record.threadId)} Then start this loop here.` + publicationMessage(registration) };
    }
    const started = await handle({ action: "start", threadId: record.threadId });
    const archived = `${name} is left as it is and is archived after this loop's first completed check.`;
    // Created either way: a start that is blocked leaves a saved setup, said as such.
    return { ...started, ok: started.started === true || !!started.record, ...extra, continued: { loop: meta.loop, started: started.started === true }, message: started.started === true ? `${started.message} ${archived}` : `This loop was created but not started: ${started.message} Start it here once that is resolved. ${archived}` };
  };
  const handle = async (raw: z.infer<typeof setupInput>, bounds?: Bounds): Promise<SetupResult> => {
    // Direct callers get the same recoverable task error as the RPC schema.
    if (typeof raw.task === "string") {
      const problem = taskTextProblem(raw.task);
      if (problem) throw new SetupPolicyError(problem);
    }
    const input = setupInput.parse(raw);
    const bin = await d.binary();
    const records = await d.records();
    const existing = records.find(r => r.threadId === input.threadId);
    if (input.action === "inspect" || input.action === "start") {
      if (!existing) return { ok: true, message: "No loop is set up for this thread yet." };
      let result: SetupResult;
      try { result = await inspect(bin, existing); }
      catch { return { ok: false, record: existing, canStart: false, message: "The saved target could not be verified. Refresh diagnostics after checking the host and configuration; no transfer was performed." }; }
      if (input.action === "inspect" || !result.canStart) return result;
      await sameTarget(existing);
      // --json only when the preview this setup came from advertised it, and
      // the same binary is configured now. Otherwise start exactly as before.
      const json = existing.startJson === true && existing.startJsonBin === bin ? true as const : undefined;
      const start = await d.command(bin, existing, "start", json);
      const startRefused = start.code !== 0 ? refusedReportSchema.safeParse(start.data) : undefined;
      if (startRefused?.success) { d.changed(); return { ...result, ok: false, canStart: false, started: false, refused: startRefused.data.refusal, message: refusalMessage(startRefused.data.refusal, "start") }; }
      d.changed();
      // With --json, a start is confirmed by its own report as well as its exit code.
      const confirmed = start.code === 0 && (!json || startedReport.safeParse(start.data).success);
      let publicationSaved = true;
      if (confirmed) {
        try {
          await sameTarget(existing);
          const current = await d.records();
          const saved = current.find(r => r.id === existing.id);
          if (!saved || !equal(targetOf(saved), targetOf(existing)) || saved.configPath !== existing.configPath) throw new Error("Reference changed");
          const updated = { ...saved, publication: start.registration ?? { state: "repair_needed" as const, source: "cli_registry" as const } };
          await d.save(current.map(r => r.id === updated.id ? updated : r));
          result = { ...result, record: updated };
        } catch { publicationSaved = false; }
      }
      const startedText = start.method === "service"
        ? "Background supervision started (user service installed; survives reboot). Existing timers were not changed."
        : "Background supervision started. Existing timers were not changed.";
      return { ...result, canStart: false, ok: confirmed, started: confirmed, message: confirmed ? startedText + publicationMessage(start.registration) + (publicationSaved ? "" : " The plugin could not record this publication result; inspect references separately before retrying anything.") : "Start could not be confirmed. Check loop status before retrying; no holds were cleared." };
    }
    if (input.action === "approvalStatus") {
      if (!input.requestId) throw new SetupPolicyError("A handoff request ID is required to check approval status.");
      if (!d.handoffRequestStatus) throw new SetupPolicyError("Handoff approval status checks are unavailable on this host.");
      const target = await d.target(input.threadId);
      const res = await d.handoffRequestStatus(bin, target, input.requestId);
      if ("failed" in res) return { ok: false, message: failureMessage(res.failed, false) };
      const req = res.request;
      if (req.status === "approved") {
        d.changed();
        const now = Date.now();
        for (const [k, v] of pendingApprovals) if (v.expires < now) pendingApprovals.delete(k);
        const pending = pendingApprovals.get(input.requestId);
        let handoffTicket: string | undefined;
        if (pending && pending.threadId === input.threadId) {
          pendingApprovals.delete(input.requestId);
          handoffTicket = d.onHandoffLatched?.({
            threadId: input.threadId,
            predecessorConfigPath: pending.predecessorConfigPath,
            ...(pending.predecessorThreadId ? { predecessorThreadId: pending.predecessorThreadId } : {}),
          });
        }
        return {
          ok: true,
          approvalRequest: req,
          ...(handoffTicket ? { handoffTicket } : {}),
          message: `Approved in Looptender's panel: loop ${req.createdLoop ?? req.targetLoop ?? "successor"} was created switched off. Attach or inspect it on this thread to start checks.`,
        };
      }
      if (req.status === "rejected" || req.status === "expired") {
        pendingApprovals.delete(input.requestId);
      }
      if (req.status === "pending") {
        return {
          ok: true,
          approvalRequest: req,
          message: "Waiting for your approval in Looptender's panel. Open looptender panel from a terminal outside BB to review and approve or reject this handoff; nothing was created yet.",
        };
      }
      if (req.status === "rejected") {
        return { ok: false, approvalRequest: req, message: "This handoff request was rejected in Looptender's panel. Nothing was created." };
      }
      return { ok: false, approvalRequest: req, message: "This handoff request expired or is no longer pending. Nothing was created." };
    }
    if (existing) throw new SetupPolicyError("This thread already has a saved setup. Use its diagnostics and controls.");
    // Continuing an earlier loop is a person's action; the plugin cannot tell
    // who called it, so it takes the app form's cooperative marker, bound to
    // the preview ticket on create (app-form.ts). Not proof of a person.
    if (input.succeeds && !fromAppForm(input.appForm, "continue", input.action === "create" ? input.ticket ?? "" : undefined)) return { ok: false, message: continueByPerson(input.succeeds) };
    await d.guard(input.threadId);
    const target = await d.target(input.threadId);
    const builtIn = input.mode === "conversation";
    const task = builtIn ? conversationTask(input.note) : input.task ?? "";
    const withGoal = input.withGoal ?? false;
    const followStandard = input.followStandard ?? false;
    // Idle spacing is written unless the person turned it off.
    const noIdleSpacing = input.idleSpacing === "off";
    // A takeover is opt-in ("off" by default) so non-Claude threads never
    // silently default to another provider's model.
    const takeover = followStandard ? "off" : input.takeover ?? "off";
    if (input.repositories && !input.succeeds) throw new SetupPolicyError("Repositories are chosen only when continuing an existing loop.");
    const repositories = input.succeeds ? input.repositories : undefined;
    // Continuing is never offered on a child lane: it is covered through its
    // parent's loop.
    if (input.succeeds && (input.action === "preview" || input.action === "create" || input.action === "requestApproval") && d.threadLinks && (await d.threadLinks(input.threadId)).parentThreadId) throw new SetupPolicyError("This thread is a child lane, covered through its parent thread's loop. Continue the loop on the parent thread instead.");
    const taskProblem = taskTextProblem(task);
    if (taskProblem) throw new SetupPolicyError(taskProblem);
    const displayName = input.displayName !== undefined ? cleanDisplayName(input.displayName) : undefined;
    if (input.displayName !== undefined && !displayName) throw new SetupPolicyError("Enter a readable loop name with printable characters.");
    const displayOpt = displayName ? { displayName } : {};
    if (input.action === "requestApproval") {
      if (!input.succeeds) throw new SetupPolicyError("Choose a loop to continue before requesting panel approval.");
      if (!input.name) throw new SetupPolicyError("Enter a loop name using lowercase letters, digits, and hyphens.");
      if (!d.handoffRequestCreate) throw new SetupPolicyError("Filing panel handoff approval requests is unavailable on this host.");
      const candidates = await d.continuationCandidates?.(bin, target, input.succeeds) ?? [];
      const match = candidates.find(c => c.configPath === input.succeeds);
      if (!match) throw new SetupPolicyError("The selected loop to continue is not registered or configured on this host.");
      const offerKey = `${bin}\0${target.threadId}\0${target.provider}`;
      const cachedOffer = takeover === "on" && !followStandard ? offers.get(offerKey) : undefined;
      const filed = await d.handoffRequestCreate(bin, target, input.name, task, input.succeeds, {
        ...displayOpt,
        withGoal,
        followStandard,
        noIdleSpacing,
        decisionsRecord: input.decisionsRecord,
        repositories,
        ...(cachedOffer ? { takeover: cachedOffer } : {}),
      });
      if ("failed" in filed) return { ok: false, message: failureMessage(filed.failed, false, input.name) };
      const now = Date.now();
      for (const [k, v] of pendingApprovals) if (v.expires < now) pendingApprovals.delete(k);
      if (pendingApprovals.size >= 64) {
        const oldest = pendingApprovals.keys().next().value;
        if (oldest) pendingApprovals.delete(oldest);
      }
      pendingApprovals.set(filed.request.id, {
        threadId: input.threadId,
        predecessorConfigPath: input.succeeds,
        ...(match.threadId ? { predecessorThreadId: match.threadId } : {}),
        expires: now + 24 * 60 * 60 * 1000,
      });
      return {
        ok: true,
        approvalRequest: filed.request,
        message: "Waiting for your approval in Looptender's panel. Open looptender panel from a terminal outside BB to review and approve or reject this handoff; nothing was created yet.",
      };
    }
    if (input.action === "preview") {
      const continuation = continuationOf(input.succeeds, repositories);
      if (!input.name) throw new SetupPolicyError("Enter a loop name using lowercase letters, digits, and hyphens.");
      for (const [key, p] of previews) if (p.expires < Date.now()) previews.delete(key);
      if (previews.size >= 64) throw new SetupPolicyError("Too many pending previews. Wait five minutes and retry.");
      let succeedsMeta: { configPath: string; loop: string; displayName?: string; held?: boolean; thread?: string } | undefined;
      if (input.succeeds) {
        const candidates = await d.continuationCandidates?.(bin, target, input.succeeds) ?? [];
        const match = candidates.find(c => c.configPath === input.succeeds);
        if (!match) throw new SetupPolicyError("The selected loop to continue is not registered or configured on this host.");
        succeedsMeta = { configPath: match.configPath, loop: match.loop, ...(match.displayName ? { displayName: match.displayName } : {}), held: match.controlState !== "enabled", ...(match.threadId ? { thread: match.threadId } : {}) };
      }
      // When takeover is off, pass "none" directly so preview skips
      // --detect-takeover; only detect when takeover is requested ("on") and
      // no offer is cached yet for this binary and target.
      let choice: TakeoverChoice | undefined;
      let offer: { provider: string; model: string } | undefined;
      let previewed: Awaited<ReturnType<SetupDependencies["init"]>>;
      const offerKey = `${bin}\0${target.threadId}\0${target.provider}`;
      if (followStandard) {
        previewed = await d.init(bin, target, input.name, task, true, withGoal, { bounds, ...displayOpt, followStandard, takeover: undefined, ...continuation, noIdleSpacing: noIdleSpacing, decisionsRecord: input.decisionsRecord });
      } else if (takeover === "off") {
        choice = "none";
        previewed = await d.init(bin, target, input.name, task, true, withGoal, { bounds, ...displayOpt, followStandard, takeover: choice, ...continuation, noIdleSpacing: noIdleSpacing, decisionsRecord: input.decisionsRecord });
      } else {
        const cached = offers.get(offerKey);
        if (cached) {
          offer = cached;
          choice = { provider: cached.provider, model: cached.model };
          previewed = await d.init(bin, target, input.name, task, true, withGoal, { bounds, ...displayOpt, followStandard, takeover: choice, ...continuation, noIdleSpacing: noIdleSpacing, decisionsRecord: input.decisionsRecord });
          if ("failed" in previewed || "noRoutes" in previewed || "refused" in previewed || previewed.plan.takeover?.provider !== choice.provider || previewed.plan.takeover?.model !== choice.model) {
            offers.delete(offerKey);
          }
        } else {
          previewed = await d.init(bin, target, input.name, task, true, withGoal, { bounds, ...displayOpt, followStandard, takeover: "detect", ...continuation, noIdleSpacing: noIdleSpacing, decisionsRecord: input.decisionsRecord });
          if (!("failed" in previewed || "noRoutes" in previewed || "refused" in previewed)) {
            offer = previewed.plan.takeoverOffer;
            if (offer) {
              offers.set(offerKey, offer);
              choice = { provider: offer.provider, model: offer.model };
              previewed = await d.init(bin, target, input.name, task, true, withGoal, { bounds, ...displayOpt, followStandard, takeover: choice, ...continuation, noIdleSpacing: noIdleSpacing, decisionsRecord: input.decisionsRecord });
              if (!("failed" in previewed) && ("noRoutes" in previewed || "refused" in previewed)) {
                offers.delete(offerKey);
                throw new SetupPolicyError("The resolved setup changed. Preview again before creating it.");
              }
            }
          }
        }
      }
      if ("failed" in previewed) return { ok: false, message: failureMessage(previewed.failed, false, input.name) };
      if ("noRoutes" in previewed) return { ok: false, message: "None of your standard route list's routes applies to this thread, so this setup cannot follow it. Clear the choice to set it up without other routes." };
      // The succession guard's structured refusal, from init's own dry run,
      // in its own words: why, and the step that makes continuing possible.
      if ("refused" in previewed) {
        return {
          ok: false,
          refused: previewed.refused,
          ...(previewed.refused.code === "predecessor_held" && input.succeeds && d.handoffRequestCreate ? { canRequestPanelApproval: true } : {}),
          message: refusalMessage(previewed.refused, "init"),
        };
      }
      offer ??= previewed.plan.takeoverOffer;
      const plan: SetupPlan = { ...previewed.plan, ...(offer ? { takeoverOffer: offer } : {}), ...(succeedsMeta ? { succeeds: succeedsMeta } : {}) };
      if (typeof choice === "object" && (plan.takeover?.provider !== choice.provider || plan.takeover?.model !== choice.model)) throw new SetupPolicyError("Setup did not report the takeover that was asked for. Nothing was created.");
      if (typeof choice !== "object" && plan.takeover) throw new SetupPolicyError("Setup reported a takeover that was not asked for. Nothing was created.");
      // Asked-for loop-wide limits must be exactly what keepgoing reports it
      // will write. Creation is then bound to this plan, so they cannot change.
      // Still supervising: the guard allows the succession (the archive waits
      // until it is held), but creating and starting now would leave two
      // supervising loops. The preview says so, and offers no Create.
      if (succeedsMeta && !succeedsMeta.held) {
        const name = succeedsMeta.displayName ?? succeedsMeta.loop;
        return { ok: true, plan, message: `Create is not offered yet: ${name} is still supervising${succeedsMeta.thread ? ` ${succeedsMeta.thread}` : ""}, and continuing it now would leave two supervising loops. ${supervisingHint(name, succeedsMeta.configPath, input.threadId)} Then preview again.` };
      }
      if (bounds) { const reported = planBounds(plan.limits); if (!reported || !sameBounds(reported, bounds)) throw new SetupPolicyError("Setup did not report the loop-wide limits that were asked for. Nothing was created."); }
      if (noIdleSpacing && plan.idleSpacing?.written) throw new SetupPolicyError("Setup reported idle spacing that was turned off. Nothing was created.");
      const ticket = randomUUID();
      // Following the list must come back as exactly that, with the routes
      // to show; not following must come back with none.
      if (followStandard !== (plan.routes !== undefined)) throw new SetupPolicyError("Setup did not report the route choice that was asked for. Nothing was created.");
      previews.set(ticket, { target, name: input.name, ...displayOpt, taskHash: digest(task), withGoal, followStandard, takeover: plan.takeover ? "on" : "off", noIdleSpacing, choice, ...(input.succeeds ? { succeeds: input.succeeds, succeedsMeta } : {}), ...(repositories ? { repositories } : {}), ...(input.decisionsRecord ? { decisionsRecord: input.decisionsRecord } : {}), bounds, bin, plan, expires: Date.now() + 300_000 });
      let threadMeta: ThreadSetupMeta | undefined;
      try { threadMeta = (await d.threadMeta?.(input.threadId)) ?? { provider: target.provider }; } catch { threadMeta = { provider: target.provider }; }
      const continuing = succeedsMeta ? ` ${continuingSentence(succeedsMeta)}` : "";
      return { ok: true, ticket, plan, ...(threadMeta ? { threadMeta } : {}), ...(builtIn ? { task } : {}), message: (succeedsMeta ? `Preview only. Nothing changes until you create it.${continuing}` : "") || (followStandard ? "Preview only. Creating this setup leaves supervision disabled. It follows your standard route list and hands off to it on a rate limit." : plan.takeover ? `Preview only. Creating this setup leaves supervision disabled. ${plan.takeover.text}` : "Preview only. Creating this setup leaves supervision disabled; fallbacks and automatic handoffs are off.") };
    }
    const preview = previews.get(input.ticket ?? "");
    previews.delete(input.ticket ?? ""); // one attempt, including failure; never replay a creation
    if (!preview || preview.expires < Date.now() || preview.bin !== bin || (input.name !== undefined && preview.name !== input.name) || preview.displayName !== displayName || preview.withGoal !== withGoal || preview.followStandard !== followStandard || preview.takeover !== takeover || preview.noIdleSpacing !== noIdleSpacing || preview.succeeds !== input.succeeds || !equal(preview.repositories, repositories) || !equal(preview.decisionsRecord, input.decisionsRecord) || !equal(preview.bounds, bounds) || preview.taskHash !== digest(task) || !equal(preview.target, target)) throw new SetupPolicyError("The preview expired or its task, name, goal choice, route choice, target, or binary changed. Preview again.");
    if (records.length >= MAX_SETUPS) throw new SetupPolicyError(`The plugin already has ${MAX_SETUPS} saved setups; manage existing loops before adding another.`);
    const continuation = continuationOf(preview.succeeds, preview.repositories);
    const previewDisplay = preview.displayName ? { displayName: preview.displayName } : {};
    const fresh = await d.init(bin, target, preview.name, task, true, withGoal, { bounds, ...previewDisplay, followStandard, takeover: preview.choice, ...continuation, noIdleSpacing: preview.noIdleSpacing, decisionsRecord: preview.decisionsRecord });
    if ("failed" in fresh) return { ok: false, message: failureMessage(fresh.failed, false, preview.name) };
    if ("noRoutes" in fresh) throw new SetupPolicyError("The resolved setup changed. Preview again before creating it.");
    if ("refused" in fresh) return { ok: false, refused: fresh.refused, message: refusalMessage(fresh.refused, "init") };
    const { takeoverOffer: _o, succeeds: _s1, ...previewedPlan } = preview.plan;
    void _o; void _s1;
    const same = (p: SetupPlan) => { const { takeoverOffer: _x, succeeds: _s2, ...rest } = p; void _x; void _s2; return equal(rest, previewedPlan); };
    if (!same(fresh.plan)) throw new SetupPolicyError("The resolved setup changed. Preview again before creating it.");
    const created = await d.init(bin, target, preview.name, task, false, withGoal, { bounds, ...previewDisplay, followStandard, takeover: preview.choice, ...continuation, noIdleSpacing: preview.noIdleSpacing, decisionsRecord: preview.decisionsRecord });
    if ("failed" in created) return { ok: false, message: failureMessage(created.failed, true, preview.name) };
    if ("noRoutes" in created) throw new SetupPolicyError("Setup result changed. A disabled configuration may exist; inspect the destination before retrying.");
    // Refused at creation, after a preview that passed: keepgoing checks
    // before it writes anything, so nothing was created.
    if ("refused" in created) return { ok: false, refused: created.refused, message: refusalMessage(created.refused, "init") };
    if (!same(created.plan)) throw new SetupPolicyError("Setup result changed. A disabled configuration may exist; inspect the destination before retrying.");
    const record = { ...target, ...(created.registration ? { publication: created.registration } : {}), id: randomUUID(), configPath: created.plan.configPath, loop: created.plan.loop, ...(created.plan.startJson === true ? { startJson: true as const, startJsonBin: bin } : {}), ...(created.plan.routes ? { followsStandard: true as const } : {}) };
    try { await d.save([...records, record]); }
    catch { return { ok: false, record, ...(created.warnings?.length ? { warnings: created.warnings } : {}), message: "A disabled setup was created, but the plugin could not save its reference. Keep the displayed config path for recovery; do not recreate or start it automatically." + publicationMessage(created.registration) }; }
    d.changed();
    if (preview.succeeds && preview.succeedsMeta) {
      const handoffTicket = d.onHandoffLatched?.({
        threadId: record.threadId,
        predecessorConfigPath: preview.succeeds,
        ...(preview.succeedsMeta.thread ? { predecessorThreadId: preview.succeedsMeta.thread } : {}),
      });
      const cont = await continueAfterCreate(bin, target, record, preview.succeeds, preview.succeedsMeta, created.warnings, created.registration);
      return { ...cont, ...(handoffTicket ? { handoffTicket } : {}) };
    }
    try { const result = await inspect(bin, record); return { ...result, ...(created.warnings?.length ? { warnings: created.warnings } : {}), message: result.message + publicationMessage(created.registration) }; }
    catch { return { ok: true, record, canStart: false, ...(created.warnings?.length ? { warnings: created.warnings } : {}), message: "Setup was saved, but target diagnostics are unavailable. Retry diagnostics before starting." + publicationMessage(created.registration) }; }
  };
  // A child lane is answered from its own metadata, without resolving a host
  // or scanning loops. Any other thread needs a scan, since a held loop may
  // declare it as its successor; banners for several threads on one host share
  // a scan made in the last few seconds. A form's own check (`fresh`) never does.
  const scans = new Map<string, { at: number; scan: Promise<{ candidates: ContinuationCandidate[]; movedThreads: string[] }> }>();
  const findPredecessor = async (threadId: string, fresh: boolean, knownBin?: string, knownTarget?: SetupTarget): Promise<Predecessor | undefined> => {
    if (!d.threadLinks || !d.predecessorScan) return undefined;
    const { child, chain } = await lineageOf(threadId, d.threadLinks);
    if (child) return undefined;
    const bin = knownBin ?? await d.binary();
    const target = knownTarget ?? await d.target(threadId);
    const key = JSON.stringify([bin, target.hostId]);
    const now = Date.now();
    let entry = fresh ? undefined : scans.get(key);
    if (!entry || now - entry.at >= SCAN_SHARE_MS) {
      entry = { at: now, scan: d.predecessorScan(bin, target) };
      scans.set(key, entry);
      entry.scan.catch(() => { if (scans.get(key) === entry) scans.delete(key); });
    }
    const scan = await entry.scan;
    return pickPredecessor(threadId, chain, scan.candidates, scan.movedThreads);
  };
  return {
    // Serialize mutations and previews so concurrent clients cannot create two
    // loops for one thread or overwrite the stored record list.
    // `bounds` are loop-wide limits chosen by a server-side caller. They are
    // not part of the browser's input, and a preview made with one set
    // cannot be created with another.
    call: async (input: z.infer<typeof setupInput>, bounds?: Bounds): Promise<SetupResult> => {
      const result = await serialize(async (): Promise<SetupResult> => {
        try { return await handle(input, bounds); }
        catch (error) {
          // Dependency/SDK errors can contain paths, command arguments, or task
          // input, so only the error's name is used (see unexpectedMessage). A
          // failed looptender command is not an error here: it comes back as a
          // `failed` result carrying its status and one masked line of its output.
          return { ok: false, message: error instanceof SetupPolicyError || error instanceof SetupProjectRequiredError ? error.message : unexpectedMessage(error, input.action) };
        }
      });
      // A thread with no setup yet: ask whether the standard route list can
      // be offered, outside the queue, so it never holds up Resume or a move.
      // Offered only when the host's CLI says a route applies to this thread;
      // any failure to tell means setup is offered exactly as before.
      if (input.action === "inspect" && result.ok && !result.record) {
        // Asked outside the queue and each defaults to "not said":
        // the standard route list is offered only when the host's CLI says a
        // route applies here, and the conversation is "unknown" unless BB's
        // metadata says the thread has not started.
        let standardRoutes = false;
        let resolvedBin: string | undefined;
        let resolvedTarget: SetupTarget | undefined;
        try {
          resolvedBin = await d.binary();
          resolvedTarget = await d.target(input.threadId);
          standardRoutes = await d.standardRoutes(resolvedBin, resolvedTarget);
        } catch { /* not offered */ }
        let conversation: "none" | "unknown" = "unknown";
        try { conversation = (await d.conversation?.(input.threadId)) ?? "unknown"; } catch { /* cannot tell */ }
        let threadTitle: string | undefined;
        try { threadTitle = await d.threadTitle?.(input.threadId); } catch { /* fallback slug */ }
        let threadMeta: ThreadSetupMeta | undefined;
        try { threadMeta = (await d.threadMeta?.(input.threadId)) ?? (resolvedTarget ? { provider: resolvedTarget.provider } : undefined); } catch { threadMeta = resolvedTarget ? { provider: resolvedTarget.provider } : undefined; }
        let continuationCandidates: ContinuationCandidate[] | undefined;
        try {
          if (resolvedBin && resolvedTarget && d.continuationCandidates) {
            continuationCandidates = await d.continuationCandidates(resolvedBin, resolvedTarget);
          }
        } catch { /* none listed */ }
        // Asked only by a form opened to continue one loop, so an ordinary
        // inspect does no lineage walk; the form trusts this fresh answer, not
        // the banner's cached one.
        // `predecessorChecked` says the check ran, so a form can tell "this loop
        // no longer continues here" from "it could not be confirmed".
        let predecessor: Predecessor | undefined;
        let predecessorChecked = false;
        if (input.predecessor && resolvedBin && resolvedTarget) {
          try { predecessor = await findPredecessor(input.threadId, true, resolvedBin, resolvedTarget); predecessorChecked = true; } catch { /* not confirmed */ }
        }
        return {
          ...result,
          ...(predecessor ? { predecessor } : {}),
          ...(input.predecessor ? { predecessorChecked } : {}),
          ...(standardRoutes ? { standardRoutes: true as const } : {}),
          conversation,
          ...(threadTitle ? { threadTitle } : {}),
          ...(threadMeta ? { threadMeta } : {}),
          ...(continuationCandidates ? { continuationCandidates } : {}),
        };
      }
      return result;
    },
    /**
     * The loop this thread takes over, when BB's "Continue from" lineage says
     * which thread it continues and exactly one continuable loop is bound to
     * it. Read only: it creates, moves and resumes nothing. A thread with no
     * source (a child lane, or one made by hand) is answered without a scan.
     */
    predecessor: async (threadId: string): Promise<{ predecessor?: Predecessor }> => {
      const found = await findPredecessor(threadId, false);
      return found ? { predecessor: found } : {};
    },
    dispose: () => { previews.clear(); pendingApprovals.clear(); offers.clear(); scans.clear(); },
  };
}

class SetupPolicyError extends Error {}

/** What creating a continuing setup will do, said in the preview, before Create. */
function continuingSentence(meta: { loop: string; displayName?: string; held?: boolean }): string {
  const name = meta.displayName ?? meta.loop;
  return `Create continues ${name}, which holds itself and is left as it is, and starts this loop, so one loop supervises. ${name} is archived after this loop's first completed check.`;
}

/** The one thing that makes Create available while the earlier loop still supervises. */
function supervisingHint(name: string, config: string, thread: string): string {
  // The commands exactly as docs/coordinating-lanes.md gives them for the outgoing coordinator.
  return `To continue here, ${name}'s coordinator holds itself from its own thread: looptender successor -c ${JSON.stringify(config)} --thread ${thread}, then looptender await-user -c ${JSON.stringify(config)} --note "handed to the new thread".`;
}

/**
 * For an error nothing above anticipated. Only the error's name is used, never
 * its text, which can carry paths or task input. A call to the host that ran
 * out of time says so; anything else says it was unexpected and, for a preview,
 * that nothing was created.
 */
function unexpectedMessage(error: unknown, action: z.infer<typeof setupInput>["action"]): string {
  const name = error instanceof Error ? error.name : "";
  const timedOut = name === "TimeoutError" || name === "AbortError" || name === "HostOnlineRpcTimeoutError";
  const creating = action === "create";
  const effect = creating ? "The plugin saved nothing, but a switched-off setup may exist on the host: refresh status before trying again." : action === "preview" ? "Nothing was created." : "Nothing was changed.";
  const what = action === "preview" ? "The preview" : creating ? "Creating the setup" : action === "start" ? "Starting" : "Checking the setup";
  return timedOut
    ? `${what} did not finish: the host did not answer within the plugin's time limit (30 s). The machine may be busy or looptender may be unresponsive. ${effect}`
    : `${what} failed unexpectedly${name && name !== "Error" ? ` (${name})` : ""}. ${effect} Refresh status and try again; if it keeps failing, run \`looptender doctor\` on the host.`;
}
