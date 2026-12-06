import { z } from "zod";
import { commandUnavailableSchema, freshnessCommandSchema } from "./freshness-command";

// Only diagnostic metadata and the CLI's bounded freshness command cross this
// boundary. No task text, provider output, goal specifications or pending-transfer
// records are exposed. A supplied command may include its own CLI-selected path.
export const checkSchema = z.object({
  at: z.string(), target: z.string(), action: z.string(), outcome: z.string(), dryRun: z.boolean().optional(),
});
export const runtimeSchema = z.object({
  state: z.string(), source: z.string(), freshness: z.string(),
  // Added by a later looptender; absent from older ones, and absent when a
  // label does not identify a build. Display-short labels, nothing more.
  recordedBuild: z.string().max(64).optional(), installedBuild: z.string().max(64).optional(), binaryComparison: z.string().optional(),
});
export const scheduleSchema = z.object({
  overdue: z.boolean(), message: z.string().optional(),
  // Present from the CLI that judges held loops and a fallback: "usual"
  // only when the loop's usual interval is known.
  judging: z.boolean().optional(), basis: z.string().optional(), slept: z.boolean().optional(),
  // From a later looptender: checkedBy "ticks" when no daemon answers yet
  // checks keep arriving, with how far apart recent ones were.
  checkedBy: z.string().max(32).optional(), cadence: z.string().max(32).optional(),
});
export const daemonSchema = z.object({
  state: z.string(), phase: z.string().optional(), observedAt: z.string().optional(),
  nextCheckAt: z.string().optional(), dryRun: z.boolean().optional(), binaryComparison: z.string().optional(),
  // Set by a looptender that found no daemon answering and recent checks
  // arriving as ticks (an external scheduler or by hand), with how far apart
  // recent ones were: past checks, not a forecast.
  checkedBy: z.string().max(32).optional(), cadence: z.string().max(32).optional(),
});
// Set by a looptender that says a loop was moved to a new thread and has not
// been checked there; `held` while the awaiting-user hold the move left is in
// place (resuming is then the one action needed). No thread ID or title.
export const movedSchema = z.object({ held: z.boolean(), text: z.string().max(300) });
// A long limit wait with no handoff possible, from status --json limitWait.
// Only its state, reason and reset time cross this boundary.
export const limitWaitSchema = z.object({
  state: z.string(), resetsAt: z.string().optional(), resetPassed: z.boolean().optional(),
  reason: z.string().optional(), reportConfigured: z.boolean().optional(), resetIn: z.string().optional(),
  // Set when the loop is held: its recorded wait is from before the hold.
  held: z.string().optional(),
});
export const goalSummarySchema = z.object({
  id: z.string().regex(/^goal_[0-9a-f]{32}$/), revision: z.number().int().positive().max(Number.MAX_SAFE_INTEGER), state: z.literal("recorded"),
});
export const goalStateSchema = z.enum(["recorded", "unavailable", "not_reported"]);
export function goalDetails(goal: unknown, error: unknown) {
  const parsed = goalSummarySchema.safeParse(goal);
  if (error !== undefined || (goal !== undefined && !parsed.success)) return { goal: null, goalState: "unavailable" as const };
  if (parsed.success) return { goal: parsed.data, goalState: "recorded" as const };
  return { goal: null, goalState: "not_reported" as const };
}
export function goalLabel(goal: z.infer<typeof goalSummarySchema> | null | undefined, state: string | undefined): string {
  if (state === "recorded" && goal) return `Goal: ${goal.id} · revision ${goal.revision} (recorded; not verified completion)`;
  if (state === undefined) return "Goal: unavailable from this response";
  return state === "unavailable" ? "Goal: unavailable; inspect the goal record privately" : "Goal: not reported; no goal record or an older CLI";
}
export const detailsSchema = z.object({
  goal: goalSummarySchema.nullable().optional(), goalState: goalStateSchema.optional(),
  failedChecks: z.number().int().nonnegative().optional(),
  failedSince: z.string().max(40).optional(),
  gitProgress: z.object({ code: z.string().trim().min(1).max(64), text: z.string().trim().min(1).max(400), fix: z.string().max(600).optional() }).optional(),
  readAt: z.string(), completed: z.boolean(),
  targetThread: z.string().nullable(), targetAdapter: z.string(), targetConfigured: z.boolean().nullable(),
  runtime: runtimeSchema.nullable(), daemon: daemonSchema.nullable(), lastCheck: checkSchema.nullable(),
  schedule: scheduleSchema.nullable().optional(),
  // Added by a later looptender; absent from older ones. Configured labels of
  // the current target, not verified identity.
  targetProvider: z.string().max(128).optional(), targetModel: z.string().max(128).optional(),
  moved: movedSchema.optional(),
  limitWait: limitWaitSchema.nullable().optional(),
  // status --json control.supersededBy: the thread a person declared to
  // continue this loop's work in another loop. Present only on a superseded loop.
  supersededBy: z.string().max(128).optional(),
  // status --json deadline/deadlineReached, sendAllowance, sendRecord, diskSpace
  // and unreadable. Each is present only when there is something to say.
  deadline: z.object({ at: z.string().max(64), reached: z.boolean().optional() }).optional(),
  sends: z.object({ max: z.number().int().nonnegative(), used: z.number().int().nonnegative().optional(), remaining: z.number().int().nonnegative().optional(), reached: z.boolean(), unavailable: z.boolean().optional() }).optional(),
  sendRecord: z.string().max(600).optional(),
  disk: z.object({ level: z.enum(["low", "critical", "unknown"]), message: z.string().max(400), measuredAt: z.string().max(40).optional(), source: z.literal("filesystem").optional() }).optional(),
  unreadable: z.array(z.object({ file: z.string().max(64), problem: z.string().max(40), offset: z.number().int().nonnegative().optional(), remedy: z.string().max(1200) })).max(8).optional(),
  // Names of the fields above that status sent in a form this plugin could not read.
  unparsed: z.array(z.string().max(32)).max(8).optional(),
  // The no-progress flag, only while status says it is raised ("flagged"): status's own sentence.
  noProgress: z.object({ text: z.string().max(400) }).optional(),
  // status --json buildFreshness (looptender's own words, shared with the dock and the menu): how this
  // loop's supervisor build compares with the installed one. Absent from a looptender that does not send it.
  // status --json archived (from a looptender that can archive a loop): when, and the hold it had. Absent otherwise.
  // `at` is absent (and `unreadable` set) when the record could not be read or has no usable date: then it is shown as unreadable, never as a date.
  // The archive note is not carried: status sends it only with --private and the card never shows it.
  // continuedIn: the loop (and its BB thread) a succession archived this one for.
  archived: z.object({ at: z.string().max(40).optional(), hold: z.string().max(40).optional(), unreadable: z.boolean().optional(), continuedIn: z.object({ loop: z.string().max(64), thread: z.string().max(200).optional() }).optional() }).optional(),
  // A record left on a loop that supervises again (status --json archiveLapsed); it has no effect.
  archiveLapsed: z.object({ at: z.string().max(40).optional() }).optional(),
  // status --json wait (looptender wait): what the loop waits for. Its sentence and note are not read.
  wait: z.object({ until: z.string().max(60), untilTime: z.string().max(40).optional(), expiresAt: z.string().max(40).optional() }).optional(),
  buildFreshness: z.object({
    state: z.string().max(24), text: z.string().max(200), detail: z.string().max(600).optional(),
    command: freshnessCommandSchema.optional(), commandUnavailable: commandUnavailableSchema.optional(), action: z.string().max(600).optional(),
  }).refine(f => f.command === undefined || f.commandUnavailable === undefined, "A command cannot be both available and omitted").optional(),
  observed: z.boolean().optional(),
  observedWakes: z.boolean().optional(),
  targetSession: z.string().max(160).optional(),
  sessionpipeWake: z.object({ text: z.string().max(400), held: z.boolean().optional(), outcome: z.string().max(32).optional(), code: z.string().max(32).optional() }).optional(),
  // status --json timing and timingChanges[0], present while the loop's own timing is on: whether the
  // owner's device-wide switch keeps it off, the reserve (a share) and the newest recorded change. Read only.
  timing: z.object({
    state: z.enum(["on", "device_off"]), reserve: z.number().min(0).max(1),
    lastChange: z.object({ setting: z.enum(["switch", "reserve"]), from: z.string().max(16), to: z.string().max(16), caller: z.string().max(32), via: z.string().max(16), at: z.string().max(40) }).optional(),
  }).optional(),
});
export type StatusDetails = z.infer<typeof detailsSchema>;

type Runtime = StatusDetails["runtime"];

// The build the loop's supervisor last recorded running, and the installed
// looptender's. Never a guess: a missing label is "version unknown", and no
// claim is made about which build is newer.
export function buildSummary(runtime: Runtime | undefined): { running?: string; installed?: string; differs: boolean; text: string } {
  const running = runtime?.recordedBuild || undefined, installed = runtime?.installedBuild || undefined;
  const differs = !!running && !!installed && runtime?.binaryComparison === "different";
  const text = !running ? "version unknown" : differs ? `last check ran ${running} · installed ${installed}` : `last check ran ${running}`;
  return { running, installed, differs, text };
}

/**
 * The line `bb looptender status` adds when the CLI's registry lists loops this
 * plugin does not show: how many, which, and how to show them. Empty when
 * every registered loop is shown. Names only; loops are matched by name.
 */
/**
 * The line `bb looptender status` ends with about the plugin's own build, so a
 * plugin BB kept serving after an install is obvious. built is the looptender
 * build the plugin was stamped with (null for a source build) and running is
 * what the looptender it runs reports (null when it could not be read).
 * Labels are compared whole; nothing says which is newer.
 */
/** The shape of a build label, as the Go side checks it before showing one. */
export const isBuildLabel = (s: string): boolean => /^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$/.test(s);

export function pluginBuildLine(built: string | null, running: string | null): string {
  if (!built) return "Plugin: not stamped with a looptender build (a source build), so it cannot say whether BB is serving a copy from before an install.";
  if (!running) return `Plugin: built from looptender ${built}; the looptender it runs did not report its version.`;
  if (built === running) return `Plugin: built from looptender ${built}, the build it runs.`;
  return `Plugin: built from looptender ${built}; the looptender it runs is ${running}. These are different builds. If one of them was installed recently, BB may still be serving the plugin from before it; see the plugin README, "After installing a new build".`;
}

/** Text cut at the last whole word that fits, with an ellipsis; never mid-word, never inside a character. Short enough text is returned as it is. */
export function cutAtWord(text: string, max: number): string {
  const chars = Array.from(text); // by code point: a surrogate pair is never split
  if (chars.length <= max) return text;
  const room = chars.slice(0, max - 1).join("");
  const at = room.lastIndexOf(" ");
  return `${(at > max / 2 ? room.slice(0, at) : room).trimEnd().replace(/[,;:\u2014-]+$/, "").trimEnd()}…`;
}

const ABBREVIATIONS = /(?:^|[\s(])(?:e\.g|i\.e|etc|vs|dr|mr|mrs|ms|prof|inc|ltd|no|approx|st|cf|fig)\.$/i;
/** The first sentence of a text. A full stop after a common abbreviation does not end it, and a first "sentence" that is only a few characters falls back to a cut at a word. */
export function firstSentenceOf(text: string, max = 200): string {
  const t = text.replace(/\s+/g, " ").trim();
  const end = /[.!?](?=\s|$)/g;
  let m: RegExpExecArray | null, cut = -1;
  while ((m = end.exec(t))) { if (!ABBREVIATIONS.test(t.slice(0, m.index + 1))) { cut = m.index + 1; break; } }
  const one = cut < 0 ? t : t.slice(0, cut);
  return cutAtWord(Array.from(one).length < 8 && one.length < t.length ? t : one, max);
}

/** A control note cut to one short line for a listing; the full note stays in the loop's own detail. */
export function shortNote(note: string, max = 120): string {
  return cutAtWord(note.replace(/\s+/g, " ").trim(), max);
}

export function notShownLine(registered: readonly string[], shown: readonly string[]): string {
  const have = new Set(shown);
  const missing = [...new Set(registered)].filter(name => !have.has(name));
  if (missing.length === 0) return "";
  const names = missing.length > 8 ? `${missing.slice(0, 8).join(", ")}, and ${missing.length - 8} more` : missing.join(", ");
  return `${missing.length} registered loop${missing.length === 1 ? " is" : "s are"} not shown here (${names}). To show ${missing.length === 1 ? "it" : "one"}, add its configuration path to this plugin's configs setting, one path per line; a loop created from the CLI is not added there for you, and its thread's card needs the same entry. looptender registry list names every registered loop.`;
}

/** What `bb looptender status` prints after `last=`: a moved loop has history
 * but nothing checked on its new target, which is not "never". */
export function lastLabel(lastState: string | null | undefined, details: { moved?: unknown } | null | undefined): string {
  return details?.moved ? "none yet (new target, not yet checked)" : lastState || "never";
}

const LIMIT_WAIT_LISTING_WHY: Record<string, string> = {
  limit_failover_disabled: "failover disabled",
  limit_no_fallback: "no confirmed fallback",
  limit_refusal_unrecovered: "unrecovered refusal",
};

/** Concise tab-prefixed usage-limit status field for `bb looptender status`, or empty when none is active. */
export function limitWaitListingTag(d: StatusDetails | undefined): string {
  const wait = d?.limitWait;
  if (!wait || wait.state === "none" || wait.resetPassed || wait.held) return "";
  const parts: string[] = [];
  const why = LIMIT_WAIT_LISTING_WHY[wait.reason ?? ""];
  if (why) parts.push(why);
  if (wait.resetIn) parts.push(`resets in ${wait.resetIn}`);
  return parts.length > 0 ? `\tlimit=waiting (${parts.join("; ")})` : "\tlimit=waiting";
}

export function dateLabel(value: string | null | undefined): string {
  if (!value || value.startsWith("0001-")) return "unavailable";
  const time = new Date(value);
  return Number.isNaN(time.getTime()) ? "unavailable" : time.toLocaleString();
}

// The reason `looptender status` gives for a record it could not read.
const UNREADABLE_WHAT: Record<string, string> = {
  frozen_control: "it contains a restrictive freeze with preserved evidence",
  unsupported_control: "it contains an unsupported or unverifiable control envelope",
  not_json: "its content is not JSON",
  wrong_shape: "its content is JSON of the wrong shape",
  not_a_file: "it is not a regular file",
  cannot_open: "it could not be opened",
};
type Unreadable = NonNullable<StatusDetails["unreadable"]>[number];
/** `<file> could not be read (<why>)`, as status prints it. */
export const unreadableHead = (u: Unreadable): string => `${u.file} could not be read (${UNREADABLE_WHAT[u.problem] ?? "reason not recorded"}${u.offset !== undefined ? `, at byte ${u.offset}` : ""})`;
const firstSentence = (text: string): string => firstSentenceOf(text, 240);

/** status: "the reset falls after this loop's deadline: the loop will be held by the deadline on its first check after it, before this wait can end". */
const AFTER_DEADLINE = "the reset falls after this loop's deadline: the loop will be held by the deadline on its first check after it, before this wait can end";
const resetAfterDeadline = (d: StatusDetails | undefined): boolean => {
  const reset = Date.parse(d?.limitWait?.resetsAt ?? ""), deadline = Date.parse(d?.deadline?.at ?? "");
  return !!d?.deadline && d.deadline.reached === false && Number.isFinite(reset) && Number.isFinite(deadline) && reset > deadline;
};

/** The send allowance as status prints it: `used/max attempts reserved; N remaining`. */
const sendsText = (s: NonNullable<StatusDetails["sends"]>) => s.unavailable || s.used === undefined || s.remaining === undefined ? `${s.max} allowed; the count is unavailable` : `${s.used}/${s.max} attempts reserved; ${s.remaining} remaining`;

/** "Archived since <date> · unarchive to use it again", as looptender words an archived loop: no resume applies. */
export const archivedLine = (a: NonNullable<StatusDetails["archived"]>): string =>
  a.unreadable || !a.at || dateLabel(a.at) === "unavailable" ? ARCHIVE_UNREADABLE
    : a.continuedIn ? `${continuedInText(a.continuedIn)}: archived since ${dateLabel(a.at)}; its successor carries the work, so this loop is not resumed`
    : `Archived since ${dateLabel(a.at)} · unarchive to use it again`;
/** "Continued in <loop> (<thread>)", from status --json archived.continuedIn. */
const continuedInText = (c: { loop: string; thread?: string }): string => `Continued in ${c.loop}${c.thread ? ` (${c.thread})` : ""}`;
/** The state word bb looptender status lists: where the work went for a loop that moved on, never the hold an archived loop keeps. */
export function listingState(controlState: string, d: StatusDetails | undefined): string {
  const a = d?.archived;
  if (a?.continuedIn && !a.unreadable) return `continued in ${a.continuedIn.loop}${a.continuedIn.thread ? ` (${a.continuedIn.thread})` : ""}`;
  if (a) return "archived";
  if (controlState === "superseded" && d?.supersededBy) return `superseded (successor thread ${d.supersededBy})`;
  return controlState;
}
export const ARCHIVE_UNREADABLE = "The archive record could not be read, so no resume command is shown; run looptender status for this loop";
export const archiveLapsedLine = (l: NonNullable<StatusDetails["archiveLapsed"]>): string =>
  `An earlier archive record${l.at && dateLabel(l.at) !== "unavailable" ? ` (${dateLabel(l.at)})` : ""} is left on this loop, which supervises again; it has no effect`;

/** What status calls a hold, in the sentence it puts after a no-progress flag recorded before the hold. */
const HELD_WORD: Record<string, string> = { "stop requested": "stopped", completed: "completed", "awaiting user": "awaiting a person", paused: "paused", disabled: "disabled" };
/** status's own sentence for a raised no-progress flag, qualified as status qualifies it for a held loop. */
const TIMING_CALLER: Record<string, string> = { person: "a person", bb_thread: "a BB thread", supervised_session: "a supervised session", unverified_session: "an unverified panel session" };

/** Usage-aware timing in one read-only line: on or off by the owner's switch, the reserve, the newest change. */
export function timingLine(d: StatusDetails | undefined): string | undefined {
  const t = d?.timing;
  if (!t) return undefined;
  const reserve = `${Math.round(t.reserve * 1000) / 10}%`;
  let line = t.state === "device_off"
    ? `Timing: off on this device by the owner's switch; this loop's own setting is kept (reserve ${reserve})`
    : `Timing: on · reserve ${reserve}`;
  const c = t.lastChange;
  if (c) line += `; last change: ${c.setting === "reserve" ? "reserve" : "switch"} ${c.from} → ${c.to} by ${TIMING_CALLER[c.caller] ?? "a caller not recorded"}${c.via === "panel" ? " from the panel" : ""}, ${dateLabel(c.at)}`;
  return line;
}

export function noProgressLine(controlState: string, d: StatusDetails | undefined): string | undefined {
  if (!d?.noProgress) return undefined;
  const held = HELD_WORD[controlState];
  return held ? `${d.noProgress.text} (recorded before the hold; the loop is held (${held}), so this is not current)` : d.noProgress.text;
}

/** The loop's build freshness as looptender worded it; nothing when it sent none or the build is current. */
export function freshnessToShow(d: StatusDetails | undefined): NonNullable<StatusDetails["buildFreshness"]> | undefined {
  const f = d?.buildFreshness;
  return f && f.state !== "current" ? f : undefined;
}

/** Plain role sentence for an observed sessionpipe loop, or undefined for ordinary targets. */
export function observedRoleLabel(d: StatusDetails | undefined): string | undefined {
  if (!d?.observed && d?.targetAdapter !== "sessionpipe") return undefined;
  return d?.observedWakes ? "Observed, woken only when idle" : "Observed, never woken";
}

// Reuse the existing diagnostic channel: a missing or contradictory control
// cannot turn the compatibility boolean into evidence of no completion hold.
const controlUnavailable = (d: StatusDetails | undefined): boolean =>
  !!d?.unparsed?.some(name => name === "control" || name === "controlState") ||
  !!d?.unreadable?.some(record => record.file === "control.json");
/** status reported unreadable records, whether or not their details could be read. */
export const recordsUnreadable = (d: StatusDetails | undefined): boolean => controlUnavailable(d) || !!d?.unreadable?.length || !!d?.unparsed?.includes("unreadable");
const unparsedLine = (names: readonly string[]) => `Status could not be read for: ${names.join(", ")}`;

/**
 * Short, visible reasons a loop is not simply "enabled", most important first,
 * in the words `looptender status` uses. The card shows these under the state
 * word so nothing that matters is only in a tooltip. Empty for a loop with
 * nothing to say.
 */

/** Age is derived from the actual probe timestamp. A view read is never a sample. */
export function diskEvidence(d: StatusDetails | undefined, refreshFailed = false, now = Date.now()): { state: string; age: string } {
  const disk = d?.disk;
  const at = disk?.measuredAt ? Date.parse(disk.measuredAt) : NaN;
  if (!disk || disk.level === "unknown" || disk.source !== "filesystem" || !Number.isFinite(at) || at > now || at <= 0) return { state: "unavailable", age: "measurement time/provenance unavailable" };
  const seconds = Math.floor((now - at) / 1000);
  const age = seconds < 60 ? `${seconds}s` : seconds < 3600 ? `${Math.floor(seconds / 60)}m` : seconds < 86400 ? `${Math.floor(seconds / 3600)}h` : `${Math.floor(seconds / 86400)}d`;
  return { state: refreshFailed || seconds > 90 ? "stale" : seconds > 25 ? "cached" : "recent", age: `${age} old; measured ${disk.measuredAt}` };
}

export function diskSummary(d: StatusDetails | undefined, refreshFailed = false, now = Date.now()): string {
  const evidence = diskEvidence(d, refreshFailed, now);
  if (evidence.state === "unavailable") {
    const previous = d?.disk?.level === "low" || d?.disk?.level === "critical" ? `; previously reported ${d.disk.level}` : "";
    return `State-volume disk: unverified${previous} (measurement evidence unavailable${refreshFailed ? "; refresh failed" : ""})`;
  }
  return `State-volume disk: ${d?.disk?.level} (${refreshFailed ? "stale; refresh failed" : evidence.state})`;
}
/** Concise inline disk chip for the composer bar; full measurement evidence stays in diskSummary/diskLine. */
export function diskChip(d: StatusDetails | undefined, refreshFailed = false, now = Date.now()): string {
  const evidence = diskEvidence(d, refreshFailed, now);
  if (evidence.state === "unavailable") {
    return refreshFailed ? "Disk unverified (refresh failed)" : "Disk unverified";
  }
  const level = d?.disk?.level ?? "low";
  if (evidence.state === "recent") return `Disk ${level}`;
  if (evidence.state === "cached") return `Disk ${level} (cached)`;
  return refreshFailed ? `Disk ${level} (stale; refresh failed)` : `Disk ${level} (stale)`;
}
export function diskLine(d: StatusDetails, refreshFailed = false, now = Date.now()): string {
  const evidence = diskEvidence(d, refreshFailed, now);
  return `${diskSummary(d, refreshFailed, now)} · ${evidence.age} · ${d.disk?.source === "filesystem" ? "filesystem reading for the device volume holding loop state" : "source unavailable"}. ${d.disk?.message ?? ""}`;
}

/** Whether structured status reports active check failures that prevent observing or acting. */
export function isCheckFailing(controlState: string, d: StatusDetails | undefined, imported = false): boolean {
  if (!d || recordsUnreadable(d) || d.archived) return false;
  if (controlState !== "enabled" || d.completed) return false;
  if (d.runtime?.state === "check_failed") return true;
  return (d.failedChecks ?? 0) > 0 || (imported && ["failed", "error"].includes(d.lastCheck?.outcome ?? ""));
}

/** Concise inline check-failure warning chip for the composer bar; full reason stays in tooltip and expanded details. */
export function checkFailureChip(controlState: string, d: StatusDetails | undefined, refreshFailed = false, imported = false): string | undefined {
  if (!isCheckFailing(controlState, d, imported)) return undefined;
  const count = d?.failedChecks ?? 0;
  const base = count > 1 ? `Checks failing (${count})` : "Check failed";
  return refreshFailed ? `${base} (stale; refresh failed)` : base;
}

export function checkFailureSummary(d: StatusDetails | undefined, refreshFailed = false): string {
  const count = d?.failedChecks ?? 0;
  const base = count > 1 ? `Checks failing: ${count} in a row` : "Check failed";
  return refreshFailed ? `${base} (stale; refresh failed)` : base;
}

export function checkFailureLine(d: StatusDetails | undefined, refreshFailed = false): string {
  const count = d?.failedChecks ?? 0;
  const since = d?.failedSince && dateLabel(d.failedSince) !== "unavailable" ? ` since ${dateLabel(d.failedSince)}` : "";
  const head = count > 1 ? `Checks failing (${count} in a row${since})` : `Check failed${since}`;
  const reason = d?.gitProgress?.text
    ? `could not verify Git progress: ${d.gitProgress.text}${d.gitProgress.fix ? `. ${d.gitProgress.fix}` : ""}`
    : "checks are running but could not observe or act; run `looptender status` for the last check reason and inspect the run log";
  const staleNote = refreshFailed ? " (snapshot may be stale; refresh failed)" : "";
  return `${head}: ${reason}${staleNote}`;
}

export function reasonLines(controlState: string, note: string | null, d: StatusDetails | undefined, refreshFailed = false, imported = false): string[] {
  const out: string[] = [];
  for (const u of d?.unreadable ?? []) out.push(`${unreadableHead(u)}. ${firstSentence(u.remedy)}`);
  if (d?.unparsed?.includes("unreadable") && !d?.unreadable?.length) out.push("status reported records it could not read, and their details could not be read");
  if (d?.unparsed?.length) out.push(unparsedLine(d.unparsed));
  if (controlState === "enabled" && d?.completed) out.push("Control status is inconsistent: enabled and completion declared.");
  if (isCheckFailing(controlState, d, imported)) out.push(checkFailureLine(d, refreshFailed));
  if (d?.sendRecord) out.push(`Send record: ${firstSentence(d.sendRecord)}`);
  if (d?.deadline?.reached === true) out.push(`Deadline reached (${dateLabel(d.deadline.at)}); review loop.limits.deadline before resuming`);
  if (d?.sends?.reached) out.push(`Send limit reached: ${sendsText(d.sends)}`);
  if (d?.disk) out.push(diskLine(d, refreshFailed));
  const wait = d?.limitWait;
  if (wait && wait.state !== "none" && !wait.resetPassed) {
    out.push(wait.held
      ? `Long limit wait recorded before the loop was held (${wait.held}); it may be out of date`
      : `Long limit wait: no handoff possible; resets ${dateLabel(wait.resetsAt)}${wait.resetIn ? ` (in ${wait.resetIn})` : ""}; the loop sends nothing until then${resetAfterDeadline(d) ? `; ${AFTER_DEADLINE}` : ""}`);
  }
  if (d?.schedule?.overdue) out.push(`Needs you: ${d.schedule.message ?? "no check has run for longer than usual"}`);
  if (d?.sessionpipeWake?.text) out.push(`Wake: ${firstSentence(d.sessionpipeWake.text)}`);
  const np = noProgressLine(controlState, d);
  if (np) out.push(np);
  if (note && controlState !== "enabled") out.push(`Note: ${shortNote(note, 160)}`);
  return out;
}

/** A tooltip cut to a length a person can read; the full text stays in the expanded view. */
export function boundedTitle(text: string, max = 600): string {
  return cutAtWord(text, max);
}

export function diagnosticLines(d: StatusDetails | undefined, target: string, supervising: boolean): string[] {
  if (!d) return ["Detailed status unavailable from this build"];
  const role = observedRoleLabel(d);
  const targetName = role && d.targetSession ? d.targetSession : (d.targetThread ?? d.targetAdapter);
  const targetScope = role ?? (supervising ? "this thread" : "not this thread");
  const lines = [
    `Status read: ${dateLabel(d.readAt)} (snapshot)`,
    goalLabel(d.goal, d.goalState),
    `Loop completion: ${controlUnavailable(d) ? "unavailable; control status could not be read consistently" : d.completed ? "declared for this loop; project and current thread work are not independently verified" : "not declared"}`,
    `Current target: ${targetName} (${target}); ${targetScope}${d.targetConfigured === false ? "; missing or disabled in config" : ""}`,
    ...(role ? [`Mode: ${role}`] : []),
    ...(d.sessionpipeWake?.text ? [`Wake: ${d.sessionpipeWake.text}`] : []),
    ...(timingLine(d) ? [timingLine(d)!] : []),
    `Build: ${buildSummary(d.runtime).text}${d.runtime?.installedBuild && !buildSummary(d.runtime).differs ? ` · installed ${d.runtime.installedBuild}` : ""}`,
    ...(d.targetProvider ? [`Provider: ${d.targetProvider}${d.targetModel ? ` · model ${d.targetModel}` : ""} (configured)`] : []),
    ...(d.moved ? [`Moved: ${d.moved.text}`] : []),
    ...(d.archived ? [archivedLine(d.archived)] : []),
    ...(d.archiveLapsed ? [archiveLapsedLine(d.archiveLapsed)] : []),
    // The words `looptender status` prints, with the successor when it names one.
    ...(d.supersededBy !== undefined ? [`Superseded: successor reference is recorded${d.supersededBy ? ` (${d.supersededBy})` : ""}; resume and takeover are refused`] : []),
    d.runtime ? `Check evidence: ${d.runtime.state} · ${d.runtime.freshness} · source ${d.runtime.source}` : "Check evidence: unavailable from this build",
  ];
  const daemon = d.daemon;
  if (daemon?.state === "responsive") {
    lines.push(`Daemon answered: ${dateLabel(daemon.observedAt)} · ${daemon.phase ?? "phase unavailable"}${daemon.dryRun ? " · dry run" : ""} · build comparison ${daemon.binaryComparison ?? "unknown"}`);
    lines.push(`Next daemon check: ${daemon.nextCheckAt ? dateLabel(daemon.nextCheckAt) + " (expected, not guaranteed)" : "not scheduled yet"}`);
  } else if (daemon?.checkedBy === "ticks") {
    lines.push(`Daemon: ${daemon.state}; the loop is checked by ticks run without a daemon (an external scheduler or by hand), about every ${daemon.cadence ?? "unknown interval"}`);
  } else {
    lines.push(`Daemon: ${daemon?.state ?? "unavailable from this build"}; running supervisor not confirmed`);
  }
  if (d.schedule?.overdue) lines.push(`Schedule: ${d.schedule.message ?? "no check has run for longer than usual; the loop's scheduler may have stopped"}`);
  // Only a judged loop whose usual interval is known is said to be on time.
  else if (d.schedule?.checkedBy === "ticks" && daemon?.checkedBy !== "ticks") lines.push(`Schedule: checked by ticks run without a daemon (an external scheduler or by hand), about every ${d.schedule.cadence ?? "unknown interval"}`);
  else if (d.schedule?.judging && d.schedule.basis === "usual" && !d.schedule.slept) lines.push("Schedule: checks are running at their usual interval");
  else if (!d.schedule) lines.push("External scheduler health: not inspected; a daemon reply does not establish agent health");
  const wait = d.limitWait;
  if (wait && wait.state !== "none" && !wait.resetPassed && wait.held) {
    lines.push(`Long limit wait: recorded before the loop was held (${wait.held}); a held loop observes nothing, so it may be out of date.`);
  } else if (wait && wait.state !== "none" && !wait.resetPassed) {
    const why: Record<string, string> = {
      limit_failover_disabled: "automatic handoff is off for this error",
      limit_no_fallback: "no other route is configured or none passed its check",
      limit_refusal_unrecovered: "a refusal on this route is unrecovered",
    };
    const told = wait.state === "reported" ? "a report was requested (receipt unverified)"
      : wait.state === "report_failed" ? "the report failed (delivery not confirmed)"
      : wait.reportConfigured === false ? "nobody was told: no report section when it was recorded"
      : wait.reportConfigured === true ? "nobody was told: limit_wait was not in report.events" : "no report was sent";
    lines.push(`Long limit wait: no handoff possible (${why[wait.reason ?? ""] ?? "reason not recorded"}); resets ${dateLabel(wait.resetsAt)}${wait.resetIn ? ` (in ${wait.resetIn})` : ""}; ${told}. The loop is not held and sends nothing until then.${resetAfterDeadline(d) ? ` ${AFTER_DEADLINE[0]!.toUpperCase()}${AFTER_DEADLINE.slice(1)}.` : ""}`);
  }
  for (const u of d.unreadable ?? []) lines.push(`Unreadable record: ${unreadableHead(u)}. ${u.remedy}`);
  if (d.sendRecord) lines.push(`Send record: ${d.sendRecord}`);
  if (d.deadline) lines.push(`Deadline: ${dateLabel(d.deadline.at)} (reached: ${d.deadline.reached ?? "could not be read"}; evaluated on next check)`);
  if (d.unparsed?.length) lines.push(unparsedLine(d.unparsed));
  if (d.sends) lines.push(`Sends: ${sendsText(d.sends)} (reached: ${d.sends.reached})`);
  if (d.disk) lines.push(`Disk: ${d.disk.message}`);
  if ((d.failedChecks ?? 0) > 0) lines.push(`Checks failing: ${d.failedChecks} failed checks recorded; a responsive daemon does not establish operational supervision`);
  else if (d.runtime?.state === "check_failed") lines.push("Check failed: latest recorded check failed to observe or act; a responsive daemon does not establish operational supervision");
  if (d.gitProgress) lines.push(`Git progress: ${d.gitProgress.text}${d.gitProgress.fix ? `. ${d.gitProgress.fix}` : ""}`);
  const check = d.lastCheck;
  lines.push(check
    ? `Last recorded action: ${check.action} · ${check.outcome}${check.dryRun ? " · dry run" : ""} · target ${check.target} · ${dateLabel(check.at)}`
    : "Last recorded action: unavailable");
  return lines;
}
