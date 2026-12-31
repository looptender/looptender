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
export class SetupProjectRequiredError extends Error {
  constructor() {
    super("This form uses the thread's workspace, which BB reports is not a Git repository. Choose a thread in an existing Git checkout with readable worktree metadata and an initial commit, then preview again. This check does not determine whether a commit is missing. No setup command was run.");
  }
}

export const recordSchema = targetSchema.extend({ id: text, configPath: text, loop: text, publication: publicationSchema.optional(), registryId: z.string().regex(/^loop_[0-9a-f]{32}$/).optional(), registryStateDir: text.optional(), startJson: z.literal(true).optional(), startJsonBin: text.optional(), followsStandard: z.literal(true).optional() });
export type SetupRecord = z.infer<typeof recordSchema>;
export function targetOf(r: SetupRecord): SetupTarget {
  return Object.fromEntries(Object.entries(r).filter(([k]) => k in targetSchema.shape)) as SetupTarget;
}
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
  threadId: z.string().max(200).optional(),
  successorThread: z.string().max(200).optional(),
  hasDecisionsRecord: z.boolean().optional(),
  hasMemoryBinding: z.boolean().optional(),
  hasMemoryDir: z.boolean().optional(),
});
export type ContinuationCandidate = z.infer<typeof continuationCandidateSchema>;

export const decisionsRecordPathSchema = z.string().min(2).max(1024).regex(/^(\/|[A-Za-z]:[\\/])[^\p{Cc}\p{Cf}\p{Zl}\p{Zp}]*$/u, "an absolute path of printable characters");
export const decisionsChoiceSchema = z.union([z.literal("decline"), z.object({ path: decisionsRecordPathSchema, create: z.boolean() })]);
export type DecisionsChoice = z.infer<typeof decisionsChoiceSchema>;
export const planSchema = z.object({
  withGoal: z.literal(true).optional(),
  loop: text, displayName: z.string().max(160).optional(), project: text, configPath: text, stateDir: text,
  threadId: text, provider: text,
  succeeds: z.object({ configPath: text, loop: text, displayName: z.string().max(160).optional(), held: z.boolean().optional(), thread: z.string().max(200).optional() }).optional(),
  repositories: z.array(z.object({ path: text, inProject: z.boolean(), from: z.enum(["flag", "predecessor", "project"]) })).max(32).optional(),
  startJson: z.literal(true).optional(),
  limits: z.object({ wakeEvery: text, stallAfter: text, interval: text, backoff: text, maxNudges: z.number().int().positive(), maxReprompts: z.number().int().positive(), maxSends: z.number().int().positive().optional(), noProgressTimeout: text.optional() }),
  routes: z.object({
    list: z.literal("standard"),
    apply: z.array(z.object({ id: text, model: z.string().max(256), group: z.string().max(256) })).min(1).max(64),
    handoffOn: z.literal("rate_limit"),
  }).optional(),
  takeover: z.object({ provider: z.string().max(64), model: z.string().max(256), permission: z.string().max(32), text: z.string().max(4096) }).optional(),
  takeoverOffer: z.object({ provider: z.string().max(64), model: z.string().max(256) }).optional(),
  idleSpacing: z.object({ written: z.boolean(), first: z.string().max(32).optional(), max: z.string().max(32).optional(), reason: z.string().max(64).optional() }).optional(),
  decisionsRecord: z.object({ path: text, source: z.enum(["created", "named", "inherited"]), from: z.string().max(200).optional() }).optional(),
  memoryBinding: z.enum(["missing", "declared"]).optional(),
  hasMemoryDir: z.boolean().optional(),
});
export type SetupPlan = z.infer<typeof planSchema>;
export const KEEP_GOING_TASK = [
  "Continue the work already under way in this conversation. Follow the person's most recent instructions here, and keep to any limits or approvals they set in this conversation.",
  "Finish the work and verify it. When it is all done, mark the loop complete.",
  "Use await-user when what remains needs the person, or when this conversation contains no task to continue.",
].join("\n\n");
export const noteSchema = z.string().max(600).regex(/^[^\r\n\u0085\u2028\u2029]*$/, "one line").refine(n => n.trim().length <= 300, "at most 300 characters");
export function conversationTask(note: string | undefined): string {
  const n = (note ?? "").trim();
  return n ? `${KEEP_GOING_TASK}\n\nNote from the person: ${n}` : KEEP_GOING_TASK;
}
export const conversationSchema = z.enum(["none", "unknown"]);
export const namingFactsSchema = z.object({
  bbProject: z.string().max(200).optional(),
  remembered: z.string().max(200).optional(),
  folder: z.string().max(200).optional(),
  lane: z.boolean(),
  sameNameProjects: z.number().int().min(0).max(1000).optional(),
});
export type NamingFacts = z.infer<typeof namingFactsSchema>;
export const titleChangeSchema = z.object({ from: z.string().max(200), to: z.string().min(1).max(240) });
export type TitleChange = z.infer<typeof titleChangeSchema>;
export const titleOutcomeSchema = z.enum(["set", "changed", "failed", "unavailable"]);
export type TitleOutcome = z.infer<typeof titleOutcomeSchema>;
export const setupInput = z.object({
  mode: z.enum(["conversation", "own"]).optional(), note: noteSchema.optional(),
  action: z.enum(["preview", "create", "inspect", "start", "requestApproval", "approvalStatus", "retitle"]), threadId: text,
  title: titleChangeSchema.optional(),
  projectSpelling: z.string().min(1).max(120).optional(),
  requestId: z.string().regex(/^hreq_[0-9a-f]{32}$/).optional(),
  withGoal: z.boolean().optional(),
  name: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/).optional(),
  displayName: z.string().min(1).max(240).optional(),
  task: taskTextSchema.optional(), ticket: text.optional(),
  succeeds: text.optional(),
  repositories: z.array(text).min(1).max(32).optional(),
  predecessor: z.literal(true).optional(),
  followStandard: z.boolean().optional(),
  takeover: z.enum(["on", "off"]).optional(),
  appForm: appFormSchema.optional(),
  idleSpacing: z.enum(["on", "off"]).optional(),
  decisionsRecord: decisionsChoiceSchema.optional(),
});
const loopName = z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/);
export const successionHolds = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress",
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
  kind: z.string().max(32).optional(),
  targetThread: z.string().max(200).optional(),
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
export const successionFreshLine = "Starts with its own limits and counters: send count, no-progress clock, re-prompts, nudges and refusals start at zero, and the deadline is this setup's. The earlier loop's holds and question stay on it and are not carried; a deadline or send limit reached there is not inherited.";
export const refusedReportSchema = z.object({ schemaVersion: z.literal(1), outcome: z.literal("refused"), refusal: refusalSchema });
export const servicePathRefusalSchema = z.object({ schemaVersion: z.literal(1), outcome: z.literal("refused"), reason: z.enum(["service_path", "config_location"]), installed: z.boolean().optional(), message: z.string().min(1) });
export function servicePathRefusal(data: unknown): string | undefined {
  const parsed = servicePathRefusalSchema.safeParse(data);
  if (!parsed.success) return undefined;
  const line = parsed.data.message.replace(/[\u0000-\u001f\u007f\u0085\u2028\u2029]/g, " ").trim();
  return line.length > 16000 ? "looptender refused this service because of a PATH entry or its own location, and its message is too long to show here. Run looptender service install in a terminal to see it." : line;
}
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
export const failureSchema = z.object({
  kind: z.enum(["timeout", "exit", "output", "exists", "written", "too_old"]),
  seconds: z.number().int().positive().max(3600).optional(),
  code: z.number().int().min(0).max(255).optional(),
  line: z.string().max(240).optional(),
});
export type SetupFailure = z.infer<typeof failureSchema>;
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
  record: recordSchema.optional(), recordName: z.string().max(120).optional(), goal: goalSummarySchema.nullable().optional(), goalState: goalStateSchema.optional(), checks: z.array(checkSchema).optional(), canStart: z.boolean().optional(),
  started: z.boolean().optional(),
  refused: refusalSchema.optional(),
  serviceRefused: z.literal(true).optional(),
  standardRoutes: z.literal(true).optional(),
  task: taskTextSchema.optional(),
  conversation: conversationSchema.optional(),
  threadTitle: z.string().max(200).optional(),
  threadMeta: threadSetupMetaSchema.optional(),
  continuationCandidates: z.array(continuationCandidateSchema).max(128).optional(),
  predecessor: predecessorSchema.optional(),
  predecessorChecked: z.boolean().optional(),
  continued: z.object({ loop: text, started: z.boolean() }).optional(),
  warnings: z.array(z.string().max(400)).max(16).optional(),
  canRequestPanelApproval: z.boolean().optional(),
  approvalRequest: handoffRequestSummarySchema.optional(),
  handoffTicket: z.string().min(1).max(200).optional(),
  naming: namingFactsSchema.optional(),
  title: z.object({ outcome: titleOutcomeSchema, to: z.string().max(240) }).optional(),
});
export type SetupResult = z.infer<typeof setupResult>;

const LOOP_SLUG = /^[a-z0-9][a-z0-9-]{0,63}$/;
const MAX_SLUG_LEN = 64;
export const DISPLAY_NAME_MAX_CHARS = 80;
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

export function normalizeDisplayName(raw: string | null | undefined): string {
  if (!raw) return "";
  return raw.replace(DISPLAY_NAME_CONTROL, "").replace(/[\s\u0085]+/g, " ").trim();
}

export function cleanDisplayName(raw: string | null | undefined): string {
  const singleLine = normalizeDisplayName(raw);
  return [...singleLine].slice(0, DISPLAY_NAME_MAX_CHARS).join("").trim();
}

export function displayNameFromTitle(title: string | null | undefined): string | undefined {
  const cleaned = cleanDisplayName(title);
  if (!cleaned || /^(new thread|untitled)$/i.test(cleaned)) return undefined;
  return cleaned;
}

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

function qualifierKey(raw: string): string {
  return raw.toLowerCase().replace(/[^a-z0-9]+/g, "");
}

function namesProvider(text: string, meta?: ThreadSetupMeta): boolean {
  if (QUALIFIER_WORD.test(text)) return true;
  if (!meta) return false;
  const key = qualifierKey(text);
  return key !== "" && [meta.providerLabel ?? "", meta.provider, providerSlugToken(meta) ?? ""].some(known => qualifierKey(known) === key);
}

function titleToBaseSlug(title: string | null | undefined, threadId: string, meta?: ThreadSetupMeta): string {
  if (!title) return fallbackSlug(threadId);
  let cleaned = title.trim();
  for (;;) {
    const paren = cleaned.match(/\s*\(([^()]{1,60})\)\s*$/);
    if (paren && namesProvider(paren[1]!, meta)) {
      cleaned = cleaned.slice(0, paren.index).trim();
      continue;
    }
    const sep = cleaned.match(/\s+(?:·|—|-)\s+([^·—-]{1,60})$/);
    if (sep && namesProvider(sep[1]!, meta)) {
      cleaned = cleaned.slice(0, sep.index).trim();
      continue;
    }
    break;
  }
  if (/^(new thread|untitled)$/i.test(cleaned)) return fallbackSlug(threadId);
  const slug = toSlug(cleaned);
  return LOOP_SLUG.test(slug) ? slug : fallbackSlug(threadId);
}

export function slugFromTitle(
  title: string | null | undefined,
  threadId: string,
  existingLoops: string[] = [],
  threadMeta?: ThreadSetupMeta,
): string {
  const base = titleToBaseSlug(title, threadId, threadMeta);
  const taken = new Set(existingLoops);
  if (!taken.has(base)) return base;
  for (let n = 2; n < 102; n++) {
    const candidate = joinSlug(base, String(n));
    if (LOOP_SLUG.test(candidate) && !taken.has(candidate)) {
      return candidate;
    }
  }
  return fallbackSlug(threadId);
}

function withoutTrailingProvider(id: string, meta?: ThreadSetupMeta): string {
  const own = providerSlugToken(meta);
  let rest = id;
  for (;;) {
    let next = rest.replace(TRAILING_PROVIDER_OR_NUM, "");
    if (own && next.endsWith(`-${own}`)) next = next.slice(0, -own.length - 1);
    if (next === rest) return rest;
    rest = next;
  }
}

export function slugFromPredecessor(
  predecessor: { loop: string; displayName?: string },
  existingLoops: string[] = [],
  threadMeta?: ThreadSetupMeta,
): string {
  const taken = new Set(existingLoops);
  let base = predecessor.loop;
  if (/^bb-thr[-_]/.test(base) && predecessor.displayName) {
    const fromDisplay = slugFromTitle(predecessor.displayName, "", [], threadMeta);
    if (fromDisplay && fromDisplay !== "bb-" && !/^(?:bb-)?thr[-_]/.test(fromDisplay)) {
      base = fromDisplay;
    }
  }
  const numbered = base.match(/^(.*)-(\d+)$/);
  const stripped = withoutTrailingProvider(base, threadMeta);
  const stem = toSlug(stripped || base).slice(0, 56).replace(/-+$/g, "") || "loop";
  let n = numbered ? Number(numbered[2]) + 1 : 2;
  for (let i = 0; i < 100; i++, n++) {
    const candidate = joinSlug(stem, String(n));
    if (LOOP_SLUG.test(candidate) && !taken.has(candidate) && candidate !== predecessor.loop) return candidate;
  }
  return fallbackSlug(stem);
}
