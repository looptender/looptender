import { z } from "zod";
import { commandUnavailableSchema, freshnessCommandSchema } from "./freshness-command";

export const checkSchema = z.object({
  at: z.string(), target: z.string(), action: z.string(), outcome: z.string(), dryRun: z.boolean().optional(),
});
export const runtimeSchema = z.object({
  state: z.string(), source: z.string(), freshness: z.string(),
  recordedBuild: z.string().max(64).optional(), installedBuild: z.string().max(64).optional(), binaryComparison: z.string().optional(),
});
export const scheduleSchema = z.object({
  overdue: z.boolean(), message: z.string().optional(),
  judging: z.boolean().optional(), basis: z.string().optional(), slept: z.boolean().optional(),
  checkedBy: z.string().max(32).optional(), cadence: z.string().max(32).optional(),
});
export const daemonSchema = z.object({
  state: z.string(), phase: z.string().optional(), observedAt: z.string().optional(),
  nextCheckAt: z.string().optional(), dryRun: z.boolean().optional(), binaryComparison: z.string().optional(),
  checkedBy: z.string().max(32).optional(), cadence: z.string().max(32).optional(),
});
export const movedSchema = z.object({ held: z.boolean(), text: z.string().max(300) });
export const limitWaitSchema = z.object({
  state: z.string(), resetsAt: z.string().optional(), resetPassed: z.boolean().optional(),
  reason: z.string().optional(), reportConfigured: z.boolean().optional(), resetIn: z.string().optional(),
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
export const requestSchema = z.object({
  state: z.string().max(24), text: z.string().max(1000), expiresAt: z.string().max(40).optional(),
  via: z.string().max(32).optional(), thread: z.string().max(140).optional(),
});
export const detailsSchema = z.object({
  completionRequest: requestSchema.optional(), awaitRequest: requestSchema.optional(),
  goal: goalSummarySchema.nullable().optional(), goalState: goalStateSchema.optional(),
  failedChecks: z.number().int().nonnegative().optional(),
  failedSince: z.string().max(40).optional(),
  gitProgress: z.object({ code: z.string().trim().min(1).max(64), text: z.string().trim().min(1).max(400), fix: z.string().max(600).optional() }).optional(),
  readAt: z.string(), completed: z.boolean(),
  targetThread: z.string().nullable(), targetAdapter: z.string(), targetConfigured: z.boolean().nullable(),
  runtime: runtimeSchema.nullable(), daemon: daemonSchema.nullable(), lastCheck: checkSchema.nullable(),
  schedule: scheduleSchema.nullable().optional(),
  targetProvider: z.string().max(128).optional(), targetModel: z.string().max(128).optional(),
  moved: movedSchema.optional(),
  limitWait: limitWaitSchema.nullable().optional(),
  supersededBy: z.string().max(128).optional(),
  deadline: z.object({ at: z.string().max(64), reached: z.boolean().optional() }).optional(),
  sends: z.object({ max: z.number().int().nonnegative(), used: z.number().int().nonnegative().optional(), remaining: z.number().int().nonnegative().optional(), reached: z.boolean(), unavailable: z.boolean().optional() }).optional(),
  sendRecord: z.string().max(600).optional(),
  disk: z.object({ level: z.enum(["low", "critical", "unknown"]), message: z.string().max(400), measuredAt: z.string().max(40).optional(), source: z.literal("filesystem").optional() }).optional(),
  unreadable: z.array(z.object({ file: z.string().max(64), problem: z.string().max(40), offset: z.number().int().nonnegative().optional(), remedy: z.string().max(1200) })).max(8).optional(),
  unparsed: z.array(z.string().max(32)).max(8).optional(),
  noProgress: z.object({ text: z.string().max(400) }).optional(),
  archived: z.object({ at: z.string().max(40).optional(), hold: z.string().max(40).optional(), unreadable: z.boolean().optional(), continuedIn: z.object({ loop: z.string().max(64), displayName: z.string().max(120).optional(), thread: z.string().max(200).optional() }).optional() }).optional(),
  archiveLapsed: z.object({ at: z.string().max(40).optional() }).optional(),
  wait: z.object({ until: z.string().max(60), untilTime: z.string().max(40).optional(), expiresAt: z.string().max(40).optional() }).optional(),
  buildFreshness: z.object({
    state: z.string().max(24), text: z.string().max(200), detail: z.string().max(600).optional(),
    command: freshnessCommandSchema.optional(), commandUnavailable: commandUnavailableSchema.optional(), action: z.string().max(600).optional(),
  }).refine(f => f.command === undefined || f.commandUnavailable === undefined, "A command cannot be both available and omitted").optional(),
  observed: z.boolean().optional(),
  observedWakes: z.boolean().optional(),
  targetSession: z.string().max(160).optional(),
  sessionpipeWake: z.object({ text: z.string().max(400), held: z.boolean().optional(), outcome: z.string().max(32).optional(), code: z.string().max(32).optional() }).optional(),
  timing: z.object({
    state: z.enum(["on", "device_off"]), reserve: z.number().min(0).max(1),
    lastChange: z.object({ setting: z.enum(["switch", "reserve"]), from: z.string().max(16), to: z.string().max(16), caller: z.string().max(32), via: z.string().max(16), at: z.string().max(40) }).optional(),
  }).optional(),
});
export type StatusDetails = z.infer<typeof detailsSchema>;

type Runtime = StatusDetails["runtime"];

export function buildSummary(runtime: Runtime | undefined): { running?: string; installed?: string; differs: boolean; text: string } {
  const running = runtime?.recordedBuild || undefined, installed = runtime?.installedBuild || undefined;
  const differs = !!running && !!installed && runtime?.binaryComparison === "different";
  const text = !running ? "version unknown" : differs ? `last check ran ${running} · installed ${installed}` : `last check ran ${running}`;
  return { running, installed, differs, text };
}

export const isBuildLabel = (s: string): boolean => /^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$/.test(s);

export function pluginBuildLine(built: string | null, running: string | null): string {
  if (!built) return "Plugin: not stamped with a looptender build (a source build), so it cannot say whether BB is serving a copy from before an install.";
  if (!running) return `Plugin: built from looptender ${built}; the looptender it runs did not report its version.`;
  if (built === running) return `Plugin: built from looptender ${built}, the build it runs.`;
  return `Plugin: built from looptender ${built}; the looptender it runs is ${running}. These are different builds. If one of them was installed recently, BB may still be serving the plugin from before it; see the plugin README, "After installing a new build".`;
}

export function cutAtWord(text: string, max: number): string {
  const chars = Array.from(text);
  if (chars.length <= max) return text;
  const room = chars.slice(0, max - 1).join("");
  const at = room.lastIndexOf(" ");
  return `${(at > max / 2 ? room.slice(0, at) : room).trimEnd().replace(/[,;:\u2014-]+$/, "").trimEnd()}…`;
}

const ABBREVIATIONS = /(?:^|[\s(])(?:e\.g|i\.e|etc|vs|dr|mr|mrs|ms|prof|inc|ltd|no|approx|st|cf|fig)\.$/i;
export function firstSentenceOf(text: string, max = 200): string {
  const t = text.replace(/\s+/g, " ").trim();
  const end = /[.!?](?=\s|$)/g;
  let m: RegExpExecArray | null, cut = -1;
  while ((m = end.exec(t))) { if (!ABBREVIATIONS.test(t.slice(0, m.index + 1))) { cut = m.index + 1; break; } }
  const one = cut < 0 ? t : t.slice(0, cut);
  return cutAtWord(Array.from(one).length < 8 && one.length < t.length ? t : one, max);
}

export function shortNote(note: string, max = 120): string {
  return cutAtWord(note.replace(/\s+/g, " ").trim(), max);
}

export function notShownLine(registered: readonly string[], shown: readonly string[]): string {
  const have = new Set(shown);
  const missing = [...new Set(registered)].filter(name => !have.has(name));
  if (missing.length === 0) return "";
  const names = missing.length > 8 ? `${missing.slice(0, 8).join(", ")}, and ${missing.length - 8} more` : missing.join(", ");
  return `${missing.length} registered loop${missing.length === 1 ? "" : "s"} could not be read here (${names}). looptender client status --id <id> says why; looptender registry list names every registered loop.`;
}

export function registeredRow(loop: string, controlState: string | undefined): string {
  return `${loop}\t${controlState ? cutAtWord(controlState, 64) : "state unavailable"}\treference=registry\t(registered, not attached here; its thread's card shows it and offers Attach)`;
}

export function lastLabel(lastState: string | null | undefined, details: { moved?: unknown } | null | undefined): string {
  return details?.moved ? "none yet (new target, not yet checked)" : lastState || "never";
}

const LIMIT_WAIT_LISTING_WHY: Record<string, string> = {
  limit_failover_disabled: "failover disabled",
  limit_no_fallback: "no confirmed fallback",
  limit_refusal_unrecovered: "unrecovered refusal",
};

const NO_RESET_WAIT = "Long limit wait: no reset was reported and no other route can take over yet; the loop tries again from time to time";

export function limitWaitListingTag(d: StatusDetails | undefined): string {
  const wait = d?.limitWait;
  if (!wait || wait.state === "none" || wait.resetPassed || wait.held) return "";
  const parts: string[] = [];
  const why = LIMIT_WAIT_LISTING_WHY[wait.reason ?? ""];
  if (why) parts.push(why);
  if (wait.resetIn) parts.push(`resets in ${wait.resetIn}`);
  return parts.length > 0 ? `\tlimit=waiting (${parts.join("; ")})` : "\tlimit=waiting";
}

function requestTag(name: string, waiting: string, r: StatusDetails["completionRequest"]): string {
  if (!r || r.state === "applied") return "";
  if (r.state !== "pending") return `\t${name}=request unreadable (refused at the next check)`;
  const asked = r.via === "bb-plugin" ? `; asked through the BB plugin as ${r.thread ? `thread ${r.thread}, which` : "a thread"} BB does not confirm`
    : r.via === "bb-plugin-tool" ? `; asked, as the request says, through the BB plugin's tool${r.thread ? ` as thread ${r.thread}` : ""}, where BB supplies the thread; looptender did not check that` : "";
  return `\t${name}=${waiting} (${r.expiresAt ? `expires ${r.expiresAt}` : "expiry unavailable"}${asked})`;
}

export function requestListingTags(d: StatusDetails | undefined): string {
  return requestTag("completion", "requested, not recorded yet", d?.completionRequest) + requestTag("hold", "requested, not set yet", d?.awaitRequest);
}

export function dateLabel(value: string | null | undefined): string {
  if (!value || value.startsWith("0001-")) return "unavailable";
  const time = new Date(value);
  return Number.isNaN(time.getTime()) ? "unavailable" : time.toLocaleString();
}

const UNREADABLE_WHAT: Record<string, string> = {
  frozen_control: "it contains a restrictive freeze with preserved evidence",
  unsupported_control: "it contains an unsupported or unverifiable control envelope",
  not_json: "its content is not JSON",
  wrong_shape: "its content is JSON of the wrong shape",
  too_large: "it is far larger than the record can be",
  not_a_file: "it is not a regular file",
  cannot_open: "it could not be opened",
};
type Unreadable = NonNullable<StatusDetails["unreadable"]>[number];
export const unreadableHead = (u: Unreadable): string => `${u.file} could not be read (${UNREADABLE_WHAT[u.problem] ?? "reason not recorded"}${u.offset !== undefined ? `, at byte ${u.offset}` : ""})`;
const firstSentence = (text: string): string => firstSentenceOf(text, 240);

const AFTER_DEADLINE = "the reset falls after this loop's deadline: the loop will be held by the deadline on its first check after it, before this wait can end";
const resetAfterDeadline = (d: StatusDetails | undefined): boolean => {
  const reset = Date.parse(d?.limitWait?.resetsAt ?? ""), deadline = Date.parse(d?.deadline?.at ?? "");
  return !!d?.deadline && d.deadline.reached === false && Number.isFinite(reset) && Number.isFinite(deadline) && reset > deadline;
};

const sendsText = (s: NonNullable<StatusDetails["sends"]>) => s.unavailable || s.used === undefined || s.remaining === undefined ? `${s.max} allowed; the count is unavailable` : `${s.used}/${s.max} attempts reserved; ${s.remaining} remaining`;

export const archivedLine = (a: NonNullable<StatusDetails["archived"]>): string =>
  a.unreadable || !a.at || dateLabel(a.at) === "unavailable" ? ARCHIVE_UNREADABLE
    : a.continuedIn ? `${continuedInText(a.continuedIn)}: archived since ${dateLabel(a.at)}; its successor carries the work, so this loop is not resumed`
    : `Archived since ${dateLabel(a.at)} · unarchive to use it again`;
const successorText = (c: { loop: string; displayName?: string; thread?: string }): string => `${c.displayName ?? c.loop}${c.thread ? ` (${c.thread})` : ""}`;
const continuedInText = (c: { loop: string; displayName?: string; thread?: string }): string => `Continued in ${successorText(c)}`;
export function listingState(controlState: string, d: StatusDetails | undefined, withIds = false): string {
  const a = d?.archived;
  if (a?.continuedIn && !a.unreadable) return withIds && a.continuedIn.displayName
    ? `continued in ${a.continuedIn.displayName} (loop ${a.continuedIn.loop})${a.continuedIn.thread ? ` (${a.continuedIn.thread})` : ""}`
    : `continued in ${successorText(a.continuedIn)}`;
  if (a) return "archived";
  if (controlState === "superseded" && d?.supersededBy) return `superseded (successor thread ${d.supersededBy})`;
  return controlState;
}
export const ARCHIVE_UNREADABLE = "The archive record could not be read, so no resume command is shown; run looptender status for this loop";
export const archiveLapsedLine = (l: NonNullable<StatusDetails["archiveLapsed"]>): string =>
  `An earlier archive record${l.at && dateLabel(l.at) !== "unavailable" ? ` (${dateLabel(l.at)})` : ""} is left on this loop, which supervises again; it has no effect`;

const HELD_WORD: Record<string, string> = { "stop requested": "stopped", completed: "completed", "awaiting user": "awaiting a person", paused: "paused", disabled: "disabled" };
const TIMING_CALLER: Record<string, string> = { person: "a person", bb_thread: "a BB thread", supervised_session: "a supervised session", unverified_session: "an unverified panel session" };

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

export function freshnessToShow(d: StatusDetails | undefined): NonNullable<StatusDetails["buildFreshness"]> | undefined {
  const f = d?.buildFreshness;
  return f && f.state !== "current" ? f : undefined;
}

export function observedRoleLabel(d: StatusDetails | undefined): string | undefined {
  if (!d?.observed && d?.targetAdapter !== "sessionpipe") return undefined;
  return d?.observedWakes ? "Observed, woken only when idle" : "Observed, never woken";
}

const controlUnavailable = (d: StatusDetails | undefined): boolean =>
  !!d?.unparsed?.some(name => name === "control" || name === "controlState") ||
  !!d?.unreadable?.some(record => record.file === "control.json");
export const recordsUnreadable = (d: StatusDetails | undefined): boolean => controlUnavailable(d) || !!d?.unreadable?.length || !!d?.unparsed?.includes("unreadable");
const unparsedLine = (names: readonly string[]) => `Status could not be read for: ${names.join(", ")}`;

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

export function isCheckFailing(controlState: string, d: StatusDetails | undefined, imported = false): boolean {
  if (!d || recordsUnreadable(d) || d.archived) return false;
  if (controlState !== "enabled" || d.completed) return false;
  if (d.runtime?.state === "check_failed") return true;
  return (d.failedChecks ?? 0) > 0 || (imported && ["failed", "error"].includes(d.lastCheck?.outcome ?? ""));
}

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
  if (d?.awaitRequest) out.push(`Request: ${d.awaitRequest.text}`);
  if (d?.completionRequest) out.push(`Completion request: ${d.completionRequest.text}`);
  if (d?.sendRecord) out.push(`Send record: ${firstSentence(d.sendRecord)}`);
  if (d?.deadline?.reached === true) out.push(`Deadline reached (${dateLabel(d.deadline.at)}); review loop.limits.deadline before resuming`);
  if (d?.sends?.reached) out.push(`Send limit reached: ${sendsText(d.sends)}`);
  if (d?.disk) out.push(diskLine(d, refreshFailed));
  const wait = d?.limitWait;
  if (wait && wait.state !== "none" && !wait.resetPassed) {
    out.push(wait.held
      ? `Long limit wait recorded before the loop was held (${wait.held}); it may be out of date`
      : !wait.resetsAt ? NO_RESET_WAIT
      : `Long limit wait: no handoff possible; resets ${dateLabel(wait.resetsAt)}${wait.resetIn ? ` (in ${wait.resetIn})` : ""}; the loop sends nothing until then${resetAfterDeadline(d) ? `; ${AFTER_DEADLINE}` : ""}`);
  }
  if (d?.schedule?.overdue) out.push(`Needs you: ${d.schedule.message ?? "no check has run for longer than usual"}`);
  if (d?.sessionpipeWake?.text) out.push(`Wake: ${firstSentence(d.sessionpipeWake.text)}`);
  const np = noProgressLine(controlState, d);
  if (np) out.push(np);
  if (note && controlState !== "enabled") out.push(`Note: ${shortNote(note, 160)}`);
  return out;
}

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
    ...(d.archived?.continuedIn?.displayName && !d.archived.unreadable ? [`Continued in loop ID: ${d.archived.continuedIn.loop}`] : []),
    ...(d.archiveLapsed ? [archiveLapsedLine(d.archiveLapsed)] : []),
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
    if (!wait.resetsAt) lines.push(`${NO_RESET_WAIT}; ${told}. The loop is not held.`);
    else lines.push(`Long limit wait: no handoff possible (${why[wait.reason ?? ""] ?? "reason not recorded"}); resets ${dateLabel(wait.resetsAt)}${wait.resetIn ? ` (in ${wait.resetIn})` : ""}; ${told}. The loop is not held and sends nothing until then.${resetAfterDeadline(d) ? ` ${AFTER_DEADLINE[0]!.toUpperCase()}${AFTER_DEADLINE.slice(1)}.` : ""}`);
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
