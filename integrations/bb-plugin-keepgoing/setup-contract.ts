import { taskTextSchema } from "./task-text.ts";
import { publicationSchema } from "./registry-contract.ts";
import { z } from "zod";
import { goalSummarySchema, goalStateSchema } from "./status-details.ts";
import { predecessorSchema } from "./predecessor.ts";
import { appFormSchema, tooOldToContinue } from "./app-form.ts";

const text = z.string().min(1).max(4096);
export const targetSchema = z.object({
  threadId: text, environmentId: text, projectId: text, hostId: text, project: text, provider: text,
});
export type SetupTarget = z.infer<typeof targetSchema>;
/** Local SDK preflight only, never reconstructed from a remote exception. */
export class SetupProjectRequiredError extends Error {
  constructor() {
    super("This form uses the thread's workspace, which BB reports is not a Git repository. Choose a thread in an existing Git checkout with readable worktree metadata and an initial commit, then preview again. This check does not determine whether a commit is missing. No setup command was run.");
  }
}

// `startJson` and `startJsonBin` record that the preview this setup was created
// from, run by that binary, advertised `start --json`. Absent on older records.
// `followsStandard` records that the loop was set up to follow the person's
// standard route list. Absent on older records and on single-agent setups.
export const recordSchema = targetSchema.extend({ id: text, configPath: text, loop: text, publication: publicationSchema.optional(), registryId: z.string().regex(/^loop_[0-9a-f]{32}$/).optional(), registryStateDir: text.optional(), startJson: z.literal(true).optional(), startJsonBin: text.optional(), followsStandard: z.literal(true).optional() });
export type SetupRecord = z.infer<typeof recordSchema>;
/** The target a record was saved for: its target fields and no others, so a
 * field added to records later can never make the comparison fail. */
export function targetOf(r: SetupRecord): SetupTarget {
  // In the record's own key order: callers compare serialized targets.
  return Object.fromEntries(Object.entries(r).filter(([k]) => k in targetSchema.shape)) as SetupTarget;
}
/** Whether a loop's `status --json` says it follows the standard route list. */
export function statusFollowsStandard(status: unknown): boolean {
  const parsed = z.object({ routes: z.object({ source: z.literal("standard") }).passthrough() }).safeParse(status);
  return parsed.success;
}
export const continuationCandidateSchema = z.object({
  configPath: text,
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(160).optional(),
  project: z.string().max(120).optional(),
  sameProject: z.boolean(),
  controlState: z.string().max(64),
  archived: z.boolean(),
  // The BB thread the loop supervises, from `status --json`'s primary agent
  // (structured, never a note): how a thread continued from it is matched.
  threadId: z.string().max(200).optional(),
  // The BB thread the loop's owner or a person declared its work was handed
  // to (`looptender successor`, `status --json` successorThread).
  successorThread: z.string().max(200).optional(),
  // Read-only stat-only continuity presence indicators (never paths or prose).
  hasDecisionsRecord: z.boolean().optional(),
  hasMemoryBinding: z.boolean().optional(),
  hasMemoryDir: z.boolean().optional(),
});
export type ContinuationCandidate = z.infer<typeof continuationCandidateSchema>;

/**
 * A decisions record path the person types: absolute, at most 1024 bytes,
 * printable characters and spaces only, like the CLI's own check. The CLI
 * checks again and refuses links, worktrees and loop directories.
 */
export const decisionsRecordPathSchema = z.string().min(2).max(1024).regex(/^(\/|[A-Za-z]:[\\/])[^\p{Cc}\p{Cf}\p{Zl}\p{Zp}]*$/u, "an absolute path of printable characters");
/**
 * The person's choice about the decisions record: a file to name (create:
 * false) or to create empty (create: true), or "decline" to not carry over
 * the earlier loop's record when continuing one. Left out, setup carries
 * the earlier record over when continuing, and names none otherwise.
 */
export const decisionsChoiceSchema = z.union([z.literal("decline"), z.object({ path: decisionsRecordPathSchema, create: z.boolean() })]);
export type DecisionsChoice = z.infer<typeof decisionsChoiceSchema>;
export const planSchema = z.object({
  withGoal: z.literal(true).optional(),
  loop: text, displayName: z.string().max(160).optional(), project: text, configPath: text, stateDir: text,
  threadId: text, provider: text,
  // Set when this setup continues an existing loop (--succeeds). `thread` is
  // the BB thread the earlier loop is bound to; `held` is whether it is not
  // supervising now: Create is offered only then. Create never pauses or
  // otherwise changes the earlier loop.
  succeeds: z.object({ configPath: text, loop: text, displayName: z.string().max(160).optional(), held: z.boolean().optional(), thread: z.string().max(200).optional() }).optional(),
  // The Git repositories the loop will track (init --json repositories):
  // inProject says whether each lies inside the thread's checkout; from is
  // flag, predecessor or project. Absent from a looptender without it.
  repositories: z.array(z.object({ path: text, inProject: z.boolean(), from: z.enum(["flag", "predecessor", "project"]) })).max(32).optional(),
  // Advertised by a CLI whose `start` accepts --json and reports a refusal in it.
  startJson: z.literal(true).optional(),
  limits: z.object({ wakeEvery: text, stallAfter: text, interval: text, backoff: text, maxNudges: z.number().int().positive(), maxReprompts: z.number().int().positive(), maxSends: z.number().int().positive().optional(), noProgressTimeout: text.optional() }),
  // Set when the setup follows the standard route list: the routes that
  // apply to this loop now, by id, model and group only (never a path,
  // thread or login), and that handoff on a rate limit is turned on.
  routes: z.object({
    list: z.literal("standard"),
    apply: z.array(z.object({ id: text, model: z.string().max(256), group: z.string().max(256) })).min(1).max(64),
    handoffOn: z.literal("rate_limit"),
  }).optional(),
  // Set when the setup has a takeover: on a usage limit a new conversation
  // on this provider and model starts and owns the loop. `text` is the
  // CLI's own sentence for what happens.
  takeover: z.object({ provider: z.string().max(64), model: z.string().max(256), permission: z.string().max(32), text: z.string().max(4096) }).optional(),
  // A provider looptender found usable for a takeover, so the person can
  // turn it on or off. Provider and model labels only.
  takeoverOffer: z.object({ provider: z.string().max(64), model: z.string().max(256) }).optional(),
  // What setup does about loop.progress.idle_spacing, from the CLI's own
  // report: the waits it writes, or the fixed reason it leaves the key out.
  // Absent from a CLI that predates it, which writes no idle spacing.
  idleSpacing: z.object({ written: z.boolean(), first: z.string().max(32).optional(), max: z.string().max(32).optional(), reason: z.string().max(64).optional() }).optional(),
  // The loop's decisions record, as init reports it: created empty when the
  // person asked, or carried over from the loop this one continues.
  decisionsRecord: z.object({ path: text, source: z.enum(["created", "named", "inherited"]), from: z.string().max(200).optional() }).optional(),
  // Read-only continuity pointer summaries from init --json (never file prose).
  memoryBinding: z.enum(["missing", "declared"]).optional(),
  hasMemoryDir: z.boolean().optional(),
});
export type SetupPlan = z.infer<typeof planSchema>;
/**
 * The task "Keep this conversation going" sends: fixed text, never read from
 * the conversation. The agent already has that conversation when it is woken.
 * It asks for await-user when there is nothing to continue, because the
 * plugin cannot tell from metadata whether the conversation holds a task.
 */
export const KEEP_GOING_TASK = [
  "Continue the work already under way in this conversation. Follow the person's most recent instructions here, and keep to any limits or approvals they set in this conversation.",
  "Finish the work and verify it. When it is all done, mark the loop complete.",
  "Use await-user when what remains needs the person, or when this conversation contains no task to continue.",
].join("\n\n");
/** The one-line note a person may add to it, kept to a single short line. */
export const noteSchema = z.string().max(600).regex(/^[^\r\n\u0085\u2028\u2029]*$/, "one line").refine(n => n.trim().length <= 300, "at most 300 characters");
export function conversationTask(note: string | undefined): string {
  const n = (note ?? "").trim();
  return n ? `${KEEP_GOING_TASK}\n\nNote from the person: ${n}` : KEEP_GOING_TASK;
}
/** What BB's thread metadata says about whether there is anything to continue. */
export const conversationSchema = z.enum(["none", "unknown"]);
export const setupInput = z.object({
  // "conversation" sends the built-in task above; "own" (the default, and
  // what every earlier client sends) sends `task` as typed.
  mode: z.enum(["conversation", "own"]).optional(), note: noteSchema.optional(),
  action: z.enum(["preview", "create", "inspect", "start", "requestApproval", "approvalStatus"]), threadId: text,
  requestId: z.string().regex(/^hreq_[0-9a-f]{32}$/).optional(),
  withGoal: z.boolean().optional(),
  name: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/).optional(),
  displayName: z.string().min(1).max(240).optional(),
  task: taskTextSchema.optional(), ticket: text.optional(),
  // Configuration path of an existing loop this setup continues (--succeeds).
  succeeds: text.optional(),
  // With succeeds: the repositories the new loop tracks (init --repository),
  // as the person edited the previewed list. Absent: init's own choice.
  repositories: z.array(text).min(1).max(32).optional(),
  // On inspect: also answer which loop this thread takes over, fresh. Asked
  // only by a form opened to continue a particular loop.
  predecessor: z.literal(true).optional(),
  // Follow the person's standard route list for handoffs. Off unless chosen.
  followStandard: z.boolean().optional(),
  // The takeover by a new conversation on another provider, when one is
  // usable: on unless turned off.
  takeover: z.enum(["on", "off"]).optional(),
  // The app form's cooperative marker (app-form.ts), sent with `succeeds`.
  // An agent can send it too; it is not proof of a person.
  appForm: appFormSchema.optional(),
  // Idle spacing in the new configuration: on unless turned off.
  idleSpacing: z.enum(["on", "off"]).optional(),
  // The decisions record choice (decisionsChoiceSchema). Off unless the
  // person chooses.
  decisionsRecord: decisionsChoiceSchema.optional(),
});
/**
 * A refusal keepgoing reports in a structured form. The plugin shows a fixed
 * sentence for each known code, with the other loop's name and nothing else:
 * no path, no account, no text from the CLI. The name must be a loop name.
 * A refusal is never overridden from the plugin.
 */
const loopName = z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/);
/**
 * Why `init --succeeds` will not continue a loop without a person: the
 * earlier loop is held for a refused, restricted or policy-blocked turn, or
 * at a loop-wide limit. A new loop would start with fresh limits and none of
 * its holds. The override is a person's, from an ordinary terminal; the
 * plugin cannot tell a person from an agent, so it never offers it.
 */
export const successionHolds = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress",
  // Holds the earlier loop's own thread could not clear (the hold-clearer rule).
  "pending_transfer", "stopped", "paused", "completed", "waiting", "awaiting_person", "hold_origin_unknown"] as const;
type SuccessionHoldCode = (typeof successionHolds)[number];
const isKnownHold = (code: string): code is SuccessionHoldCode => (successionHolds as readonly string[]).includes(code);
export const handoffRequestSummarySchema = z.object({
  id: z.string().regex(/^hreq_[0-9a-f]{32}$/),
  status: z.enum(["pending", "approved", "rejected", "expired", "not_found"]),
  predecessorLoop: loopName.optional(),
  targetLoop: loopName.optional(),
  expiresAt: z.string().max(64).optional(),
  createdLoop: loopName.optional(),
  createdRegistryId: z.string().regex(/^loop_[0-9a-f]{32}$/).optional(),
});
export type HandoffRequestSummary = z.infer<typeof handoffRequestSummarySchema>;
export const refusalSchema = z.discriminatedUnion("code", [
  z.object({
    code: z.literal("second_loop_on_session"),
    otherLoop: loopName,
    held: z.enum(["paused", "stopped", "completed", "awaiting a person"]).optional(),
    archived: z.boolean().optional(),
  }),
  z.object({
    code: z.literal("predecessor_held"),
    otherLoop: loopName,
    // A code from a newer looptender is kept and shown as an unknown hold,
    // so the refusal still reads as one rather than as a failed setup.
    successionHold: z.string().regex(/^[a-z][a-z_]{0,39}$/),
  }),
]);
export type Refusal = z.infer<typeof refusalSchema>;
const successionHoldText: Record<SuccessionHoldCode, string> = {
  pending_transfer: "a transfer of it is pending, and its outcome is not settled",
  stopped: "a stop is requested on it, which only a person's resume clears",
  paused: "it is paused, which only a person's resume clears",
  completed: "it is marked complete, which only a person's resume reopens",
  waiting: "it is waiting for a condition the supervisor checks, which its own thread cannot take back",
  awaiting_person: "it is waiting for a person: an await-user its own thread did not set, or one it set on top of another hold",
  hold_origin_unknown: "it is waiting for a person, and its history cannot confirm that its own thread set that hold",
  unavailable: "its records could not be read, so a refused or restricted turn or a reached limit cannot be ruled out",
  restricted: "it is held because the provider denied permission for the request or the account (a restricted turn)",
  refused: "it is held with a question after a long streak of turns the model or provider declined",
  refusal_unrecovered: "its latest turn was declined by the model or provider and no turn has finished since without a refusal",
  unknown_outcome: "a conversation it was creating, or a brief it was sending, has an outcome that is not recorded, so another thread may already be working on the task",
  error: "its last observed state is an error (an auth error, an error that outlasted its re-prompts, or one of an unknown class)",
  deadline: "its deadline has passed",
  send_limit: "its send limit is spent",
  no_progress: "its no-progress timeout passed without Git progress",
};
/** What the preview of a continuing setup says is not carried over. */
export const successionFreshLine = "Starts with its own limits and counters: send count, no-progress clock, re-prompts, nudges and refusals start at zero, and the deadline is this setup's. The earlier loop's holds and question stay on it and are not carried; a deadline or send limit reached there is not inherited.";
/** What `keepgoing init --json` and `start` print on stdout when they refuse. */
export const refusedReportSchema = z.object({ schemaVersion: z.literal(1), outcome: z.literal("refused"), refusal: refusalSchema });
export function refusalMessage(r: Refusal, command: "init" | "start"): string {
  if (r.code === "predecessor_held") {
    const hold = r.successionHold;
    const why = isKnownHold(hold) ? successionHoldText[hold] : `it is held for a reason this version of the plugin does not describe (${hold})`;
    const remedy = !isKnownHold(hold)
      ? `Look at loop ${r.otherLoop} with looptender status, and resolve its hold there.`
      : hold === "paused" || hold === "stopped" || hold === "completed" || hold === "waiting" || hold === "awaiting_person" || hold === "hold_origin_unknown"
        ? `A coordinator that hands its work on holds its own loop with await-user from its own thread, not with pause; a person reviews loop ${r.otherLoop} and resumes it, after which its coordinator can do that.`
        : hold === "pending_transfer"
          ? `Settle the transfer of loop ${r.otherLoop} first.`
          : `Resolve it on loop ${r.otherLoop}: a person reviews why and resumes it from the looptender panel or a terminal outside BB.`;
    return `looptender refused to ${command === "init" ? "set up" : "start"} this loop: it ${command === "init" ? "would continue" : "continues"} the work of loop ${r.otherLoop}, and ${why}. A new loop would start with fresh limits and counters and none of its holds. ${command === "init" ? "Nothing was created." : "Nothing was started."} ${remedy} Only a person may continue it in a new loop anyway, from an ordinary terminal outside BB with init --succeeds and --accept-predecessor-hold; it is not offered here.`;
  }
  const state = r.held ? `registered and enabled, held: ${r.held}` : "registered and enabled; current activity is unverified";
  return `looptender refused to ${command === "init" ? "set up" : "start"} this loop: loop ${r.otherLoop} is ${state}${r.archived ? "; archived" : ""} for this thread's session. ${command === "init" ? "Nothing was created." : "Nothing was started."} ${r.archived ? "A person must unarchive it before reuse; unarchive resumes nothing. " : ""}To reuse it, a person must review its task, routes, limits and holds, then explicitly resume from the looptender panel or a terminal outside BB; resume clears other holds too. For a fresh attachment, disable ${r.otherLoop} first, then preview and attach the new loop. Pause or archive alone does not release this registration guard.`;
}
/**
 * Why a looptender command the plugin ran for setup did not give a plan, said
 * as what happened: it took too long, it exited non-zero (with the first line
 * it printed), or it answered in a form the plugin does not recognise. Only
 * these fields cross back from the host, never the command's other output.
 */
export const failureSchema = z.object({
  // too_old: the CLI refused --succeeds-via as an unknown argument (app-form.ts).
  kind: z.enum(["timeout", "exit", "output", "exists", "written", "too_old"]),
  seconds: z.number().int().positive().max(3600).optional(),
  code: z.number().int().min(0).max(255).optional(),
  line: z.string().max(240).optional(),
});
export type SetupFailure = z.infer<typeof failureSchema>;
/**
 * What to tell the person for a failed command. `creating` is true when the
 * failed command was the real one: a timeout there may have written the
 * disabled setup before it was cut off. A preview, which creates nothing, never
 * says that a setup may exist unless the command itself said so.
 */
export function failureMessage(f: SetupFailure, creating: boolean, name?: string): string {
  const what = creating ? "Creating the setup" : "The preview";
  if (f.kind === "too_old") return tooOldToContinue;
  switch (f.kind) {
    case "timeout":
      return creating
        ? `The looptender command timed out after ${f.seconds ?? 20} s and was stopped. A switched-off setup${name ? ` named ${name}` : ""} may have been written before that: refresh status and review or remove it before trying again.`
        : `The preview timed out: the looptender command was still running after ${f.seconds ?? 20} s and was stopped. Nothing was created. The machine may be busy; try again, and if it keeps timing out check \`looptender doctor\`.`;
    case "exists":
      return `A setup${name ? ` named ${name}` : ""} already exists on this host${f.line ? ` (looptender said: ${f.line})` : ""}. Review or remove it, or choose another loop name. Nothing was created by this ${creating ? "attempt" : "preview"}.`;
    case "written":
      // init says it may have written files before it failed: only a creation can have.
      if (!creating) return failureMessage({ ...f, kind: "exit", code: f.code ?? 1 }, false, name);
      return `The looptender command failed after it may have written files${f.line ? ` (looptender said: ${f.line})` : ""}. A switched-off setup${name ? ` named ${name}` : ""} may have been written: refresh status and review or remove it before trying again. The plugin saved nothing.`;
    case "exit":
      return `${what} failed: the looptender command exited with status ${f.code ?? 1}${f.line ? ` and said: ${f.line}` : " and printed nothing to explain it"}. ${creating ? "The plugin saved nothing." : "Nothing was created."}`;
    default:
      return `${what} failed: the looptender command ran but its answer was not in a form this plugin understands${f.line ? ` (it said: ${f.line})` : ""}. The installed looptender and this plugin may be different builds. ${creating ? "The plugin saved nothing; check the destination before trying again." : "Nothing was created."}`;
  }
}
export const checkSchema = z.object({ id: text, status: z.enum(["ok", "warning", "error", "unavailable"]), message: text, fix: z.string().max(4096).optional() });
export const threadSetupMetaSchema = z.object({
  provider: z.string().min(1).max(64),
  providerLabel: z.string().min(1).max(120).optional(),
  model: z.string().min(1).max(256).optional(),
  modelLabel: z.string().min(1).max(120).optional(),
  reasoningLevel: z.string().min(1).max(64).optional(),
});
export type ThreadSetupMeta = z.infer<typeof threadSetupMetaSchema>;
export const setupResult = z.object({
  ok: z.boolean(), message: z.string(), ticket: z.string().optional(), plan: planSchema.optional(),
  record: recordSchema.optional(), goal: goalSummarySchema.nullable().optional(), goalState: goalStateSchema.optional(), checks: z.array(checkSchema).optional(), canStart: z.boolean().optional(),
  // True only when this call ran the start command and it reported success.
  started: z.boolean().optional(),
  // Set when keepgoing itself refused, with a structured reason.
  refused: refusalSchema.optional(),
  // True when the host's looptender reports a usable standard route list
  // with routes, so setup can offer to follow it. Absent otherwise.
  standardRoutes: z.literal(true).optional(),
  // The exact task a preview would send, so the person sees it. Only for the
  // built-in task, whose text the plugin wrote.
  task: taskTextSchema.optional(),
  // On a thread with no setup: "none" when BB's metadata says the thread has
  // not had a turn yet, "unknown" when it cannot tell. Absent from older builds.
  conversation: conversationSchema.optional(),
  // Thread title from BB metadata (never transcript content), used for a
  // readable default loop slug.
  threadTitle: z.string().max(200).optional(),
  // Running provider and model metadata from BB (never transcript content),
  // so Add to Looptender reflects the thread's actual setup.
  threadMeta: threadSetupMetaSchema.optional(),
  // Existing loops on this host that this thread can continue (--succeeds),
  // ordered with same-project non-archived loops first.
  continuationCandidates: z.array(continuationCandidateSchema).max(128).optional(),
  // The one candidate bound to the thread this one was continued from in BB,
  // when lineage establishes it; answered only when inspect asks for it. The
  // panel preselects a loop only when this fresh answer names it.
  predecessor: predecessorSchema.optional(),
  // Present when inspect was asked for the predecessor: whether the check ran.
  predecessorChecked: z.boolean().optional(),
  // Set by a create that continued a loop: whether this loop was started
  // (the earlier loop is never changed by it).
  continued: z.object({ loop: text, started: z.boolean() }).optional(),
  // Any non-fatal warnings printed by `init` (for example if --succeeds
  // could not be recorded on the predecessor).
  warnings: z.array(z.string().max(400)).max(16).optional(),
  // True when preview hit predecessor_held and the host can file a pending
  // approval request for Looptender's panel (outside BB).
  canRequestPanelApproval: z.boolean().optional(),
  // Status of a filed panel handoff approval request.
  approvalRequest: handoffRequestSummarySchema.optional(),
  // Server-issued session ticket bound to (threadId, predecessorConfigPath, predecessorThreadId)
  // when a continuation handoff latches via create or approved Dock/Panel request.
  handoffTicket: z.string().min(1).max(200).optional(),
});
export type SetupResult = z.infer<typeof setupResult>;

const LOOP_SLUG = /^[a-z0-9][a-z0-9-]{0,63}$/;
const MAX_SLUG_LEN = 64;
export const DISPLAY_NAME_MAX_CHARS = 80;
// Non-space control and bidi-control characters are deleted (matching Go's
// internal/state/lanetitles.go), while whitespace collapses to a single space.
const DISPLAY_NAME_CONTROL = /[\u0000-\u0008\u000e-\u001f\u007f-\u0084\u0086-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]+/g;
const QUALIFIER_WORD = /\b(claude|codex|gpt|gemini|opus|sonnet|haiku|cursor|antigravity|openai|anthropic|grok|llama|deepseek|qwen|mistral|o1|o3|o4|medium|low|high|max|fast|mini|pro|flash|lite|hydrogen|neon)\b/i;
const KNOWN_PROVIDER_TOKENS: Record<string, string> = {
  "acp-antigravity": "antigravity",
  "claude-code": "claude",
  codex: "codex",
  cursor: "cursor",
};
const TRAILING_PROVIDER_OR_NUM = /(?:-\d+|-(?:claude-code|claude|codex|antigravity|cursor))+$/;

export function fallbackSlug(threadId: string): string {
  return `bb-${threadId.replace(/[^a-z0-9-]/g, "-").slice(0, 50)}`;
}

/**
 * Strip non-space control/bidi characters and collapse whitespace to one line
 * before length checking, matching Go's `state.CleanLaneTitle` pre-slice stage.
 */
export function normalizeDisplayName(raw: string | null | undefined): string {
  if (!raw) return "";
  return raw.replace(DISPLAY_NAME_CONTROL, "").replace(/[\s\u0085]+/g, " ").trim();
}

/**
 * Clean a human-readable loop display name to one printable line, matching
 * Go's `state.CleanDisplayName` (up to 80 Unicode code points).
 */
export function cleanDisplayName(raw: string | null | undefined): string {
  const singleLine = normalizeDisplayName(raw);
  return [...singleLine].slice(0, DISPLAY_NAME_MAX_CHARS).join("").trim();
}

/**
 * Return a human-readable suggested display name from a BB thread title, or
 * `undefined` when the title is empty or a generic placeholder.
 */
export function displayNameFromTitle(title: string | null | undefined): string | undefined {
  const cleaned = cleanDisplayName(title);
  if (!cleaned || /^(new thread|untitled)$/i.test(cleaned)) return undefined;
  return cleaned;
}

/**
 * Suggest a human-readable display name when continuing an existing loop:
 * prefer the new thread's own specific title (ignoring generic "Continue from"
 * placeholders), falling back to the predecessor's display name or slug.
 */
export function displayNameFromPredecessor(
  predecessor: { loop: string; displayName?: string },
  threadTitle?: string | null,
): { value: string; fromTitle: boolean } {
  const title = displayNameFromTitle(threadTitle);
  if (title && !/^continue from\b/i.test(title)) {
    return { value: title, fromTitle: true };
  }
  return { value: cleanDisplayName(predecessor.displayName) || predecessor.loop, fromTitle: false };
}

/**
 * Derive a valid lowercase hyphenated loop slug from a human-readable loop
 * name (including spaces, middle dots, parentheses, and uppercase), preserving
 * an already-valid slug as typed, or returning `""` when no slug can be formed.
 */
export function slugFromDisplayName(
  displayName: string,
  threadId: string,
  existingLoops: string[] = [],
  threadMeta?: ThreadSetupMeta,
): string {
  const cleaned = cleanDisplayName(displayName);
  if (!cleaned) return "";
  if (LOOP_SLUG.test(cleaned)) return cleaned;
  if (!toSlug(cleaned)) return "";
  return slugFromTitle(cleaned, threadId, existingLoops, threadMeta);
}

function toSlug(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 52)
    .replace(/-+$/g, "");
}

function capToken(raw: string): string | undefined {
  const token = raw
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 16)
    .replace(/-+$/g, "");
  return token || undefined;
}

function joinSlug(stem: string, suffix: string): string {
  const maxStem = MAX_SLUG_LEN - 1 - suffix.length;
  if (maxStem <= 0) return suffix.slice(0, MAX_SLUG_LEN).replace(/^-+|-+$/g, "");
  const trimmed = stem.slice(0, maxStem).replace(/-+$/g, "") || "loop";
  return `${trimmed}-${suffix}`;
}

/**
 * Derive a short lowercase slug token identifying a thread's provider,
 * or `undefined` when no usable provider metadata is present.
 */
export function providerSlugToken(meta?: ThreadSetupMeta): string | undefined {
  if (!meta) return undefined;
  const provider = meta.provider.trim().toLowerCase();
  if (Object.hasOwn(KNOWN_PROVIDER_TOKENS, provider)) {
    return KNOWN_PROVIDER_TOKENS[provider];
  }
  if (provider.startsWith("acp-")) {
    const rest = capToken(provider.slice(4));
    if (rest) return rest;
  }
  return capToken(meta.providerLabel ?? "") ?? capToken(meta.provider);
}

function titleToBaseSlug(title: string | null | undefined, threadId: string): string {
  if (!title) return fallbackSlug(threadId);
  let cleaned = title.trim();
  // Strip trailing parenthetical or separator provider/model qualifiers.
  for (;;) {
    const paren = cleaned.match(/\s*\(([^()]{1,60})\)\s*$/);
    if (paren && QUALIFIER_WORD.test(paren[1]!)) {
      cleaned = cleaned.slice(0, paren.index).trim();
      continue;
    }
    const sep = cleaned.match(/\s+(?:·|—|-)\s+([^·—-]{1,60})$/);
    if (sep && QUALIFIER_WORD.test(sep[1]!)) {
      cleaned = cleaned.slice(0, sep.index).trim();
      continue;
    }
    break;
  }
  if (/^(new thread|untitled)$/i.test(cleaned)) return fallbackSlug(threadId);
  const slug = toSlug(cleaned);
  return LOOP_SLUG.test(slug) ? slug : fallbackSlug(threadId);
}

/**
 * Derive a clean lowercase hyphenated loop slug from a BB thread title,
 * stripping trailing provider/model qualifiers, falling back to `bb-<id>`
 * when no usable title exists, and disambiguating collisions against existing
 * loops using the thread's provider token when available.
 */
export function slugFromTitle(
  title: string | null | undefined,
  threadId: string,
  existingLoops: string[] = [],
  threadMeta?: ThreadSetupMeta,
): string {
  const base = titleToBaseSlug(title, threadId);
  if (existingLoops.length === 0) return base;
  const taken = new Set(existingLoops);
  if (!taken.has(base)) return base;

  const providerToken = providerSlugToken(threadMeta);
  if (providerToken && base !== providerToken && !base.endsWith(`-${providerToken}`)) {
    const withProvider = joinSlug(base, providerToken);
    if (LOOP_SLUG.test(withProvider) && !taken.has(withProvider)) {
      return withProvider;
    }
  }
  for (let n = 2; n < 102; n++) {
    const candidate = joinSlug(base, String(n));
    if (LOOP_SLUG.test(candidate) && !taken.has(candidate)) {
      return candidate;
    }
  }
  return fallbackSlug(threadId);
}

/**
 * Derive a clean default slug for a loop that continues an existing loop,
 * preferring a provider-suffixed slug when thread metadata provides one and
 * avoiding collisions with existing loop names on the host.
 */
export function slugFromPredecessor(
  predecessor: { loop: string; displayName?: string },
  existingLoops: string[] = [],
  threadMeta?: ThreadSetupMeta,
): string {
  const taken = new Set(existingLoops);
  let base = predecessor.loop;
  if (/^bb-thr[-_]/.test(base) && predecessor.displayName) {
    const fromDisplay = slugFromTitle(predecessor.displayName, "");
    if (fromDisplay && fromDisplay !== "bb-" && !/^(?:bb-)?thr[-_]/.test(fromDisplay)) {
      base = fromDisplay;
    }
  }
  const numbered = base.match(/^(.*)-(\d+)$/);
  const stripped = base.replace(TRAILING_PROVIDER_OR_NUM, "");
  const stem = toSlug(stripped || base).slice(0, 56).replace(/-+$/g, "") || "loop";
  const providerToken = providerSlugToken(threadMeta);
  if (providerToken) {
    const first = joinSlug(stem, providerToken);
    if (LOOP_SLUG.test(first) && !taken.has(first) && first !== predecessor.loop) {
      return first;
    }
    for (let n = 2; n < 102; n++) {
      const candidate = joinSlug(stem, `${providerToken}-${n}`);
      if (LOOP_SLUG.test(candidate) && !taken.has(candidate) && candidate !== predecessor.loop) {
        return candidate;
      }
    }
    return fallbackSlug(stem);
  }
  let n = numbered ? Number(numbered[2]) + 1 : 2;
  for (let i = 0; i < 100; i++, n++) {
    const candidate = joinSlug(stem, String(n));
    if (LOOP_SLUG.test(candidate) && !taken.has(candidate) && candidate !== predecessor.loop) return candidate;
  }
  return fallbackSlug(stem);
}
