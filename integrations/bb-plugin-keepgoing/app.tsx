// Shows keepgoing's state beside each supervised thread: a row in the thread
// context card when bb shows the card, and a segment in the context banner
// above the composer when it shows the banner. On the New thread screen it
// adds the Add to Looptender switch and its banner to the composer.
import {
  definePluginApp,
  experimental_THREAD_INFO_ROW_GROUPS as ROW_GROUPS,
  experimental_ThreadContextCardRow as ContextRow,
  experimental_useThreadContextKind as useContextKind,
  useBbNavigate,
  useComposer,
  useRealtime,
  useRpc,
} from "@get-bb/plugin-sdk/app";
import { createStatusCache, watchStatusReturn, statusAge, compactStatusFreshness } from "./status-cache";
import { freshnessCommandGuidance } from "./freshness-command";
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { LoopView, rpcContract } from "./server";
import { diagnosticLines, diskChip, diskLine, diskSummary, checkFailureChip, checkFailureLine, checkFailureSummary, isCheckFailing, dateLabel, buildSummary, reasonLines, boundedTitle, recordsUnreadable, freshnessToShow, lastLabel, archivedLine, listingState, firstSentenceOf, observedRoleLabel } from "./status-details";
import { lineageDue, type LineageEntry } from "./lineage";
import type { Predecessor } from "./predecessor";
import { heldSentence, isWait, isObserved, waitFor, resumeCommand, PhoneResumeLink } from "./held-card";
import { SetupPanel } from "./setup-panel";
import { SetupStyles } from "./setup-style";
import { AttachPanel } from "./attach-panel";
import { AttachBanner, StaleConfigNotice } from "./attach-banner";
import type { AttachableLoop } from "./attach-contract";
import { TransferPanel } from "./transfer-panel";
import { KeepGoingBanner, KeepGoingSwitch, turnOn } from "./new-thread-control";
import { NewThreadOutcome, outcomeLabel, useOutcome } from "./new-thread-outcome";

type Rpc = ReturnType<typeof useRpc<typeof rpcContract>>;

// One cached lookup per thread, shared by the card row, the banner segment,
// and its visibility check, so a thread is fetched once per refresh.
const START_CHECKS_MAX_MS = 120_000;
type StartingEntry = { baselineCheckAt: string | null; refreshes: number; startedAt: number };
const statusCache = createStatusCache<LoopView>(loopKey, reconcileStartingChecks);
const watches = new Map<string, { count: number; dispose(): void; invalidate(): void }>();
const startingChecks = new Map<string, Map<string, StartingEntry>>();
const listeners = new Set<() => void>();
const notify = () => {
  for (const l of listeners) l();
};
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

function checkMarker(loop: LoopView): string | null {
  return loop.details?.lastCheck?.at ?? loop.checkedAt ?? null;
}

function isOverdueEnabledLoop(loop: LoopView): boolean {
  return (
    !loop.imported &&
    loop.controlState === "enabled" &&
    !recordsUnreadable(loop.details) &&
    !loop.details?.archived &&
    loop.details?.schedule?.overdue === true
  );
}

function markStartingChecks(threadId: string, loop: LoopView) {
  const next = new Map(startingChecks.get(threadId));
  next.set(loopKey(loop), { baselineCheckAt: checkMarker(loop), refreshes: 0, startedAt: Date.now() });
  startingChecks.set(threadId, next);
  notify();
}

function clearStartingChecks(threadId: string, key: string) {
  const current = startingChecks.get(threadId);
  if (!current?.has(key)) return;
  const next = new Map(current);
  next.delete(key);
  if (next.size === 0) startingChecks.delete(threadId);
  else startingChecks.set(threadId, next);
}

function reconcileStartingChecks(threadId: string, loops: LoopView[], failed: boolean) {
  const current = startingChecks.get(threadId);
  if (!current || current.size === 0) return;
  if (failed) {
    startingChecks.delete(threadId);
    return;
  }
  const byKey = new Map(loops.map(l => [loopKey(l), l]));
  const next = new Map(current);
  const now = Date.now();
  let changed = false;
  for (const [key, entry] of current.entries()) {
    const loop = byKey.get(key);
    if (!loop || !isOverdueEnabledLoop(loop) || now - entry.startedAt >= START_CHECKS_MAX_MS) {
      next.delete(key);
      changed = true;
      continue;
    }
    const marker = checkMarker(loop);
    if (marker !== null && marker !== entry.baselineCheckAt) {
      next.delete(key);
      changed = true;
      continue;
    }
    const refreshes = entry.refreshes + 1;
    // Keep the transitional label through the immediate refresh (#1) while the
    // service starts; clear on a later refresh if the daemon still isn't responsive.
    if (refreshes >= 2 && loop.details?.daemon?.state !== "responsive") {
      next.delete(key);
    } else {
      next.set(key, { ...entry, refreshes });
    }
    changed = true;
  }
  if (!changed) return;
  if (next.size === 0) startingChecks.delete(threadId);
  else startingChecks.set(threadId, next);
}

function fetchLoops(_rpc: Rpc, threadId: string, force = false) {
  statusCache.refresh(threadId, force);
}
function watchLoops(rpc: Rpc, threadId: string) {
  const detach = statusCache.attach(threadId, () => rpc.call("forThread", { threadId }));
  let watch = watches.get(threadId);
  if (!watch) {
    let invalidation: ReturnType<typeof setTimeout> | undefined;
    const invalidate = () => {
      if (invalidation !== undefined) return;
      invalidation = setTimeout(() => { invalidation = undefined; statusCache.refresh(threadId, true); }, 250);
    };
    const stopReturn = watchStatusReturn(() => statusCache.refresh(threadId, true), window, document);
    const poll = setInterval(() => statusCache.refresh(threadId), 30_000);
    watch = { count: 0, invalidate, dispose() { clearInterval(poll); clearTimeout(invalidation); stopReturn(); } };
    watches.set(threadId, watch);
  }
  watch.count++;
  fetchLoops(rpc, threadId);
  return () => { detach(); if (--watch!.count === 0) { watch!.dispose(); watches.delete(threadId); } };
}

// Whether a thread is a child, and which ancestor's loop covers it. Cached per
// thread, refreshed after a few minutes and whenever the thread's loop list
// changes; a failed lookup is retried with backoff and meanwhile reads as "not
// a child" (setup is offered as before).
const lineageCache = new Map<string, LineageEntry>();
function useLineage(threadId: string, loopsKey = "") {
  const rpc = useRpc<typeof rpcContract>();
  const [, bump] = useState(0);
  useEffect(() => {
    const check = (force: boolean) => {
      const entry = lineageCache.get(threadId);
      if (!force && !lineageDue(entry, Date.now())) return;
      if (entry?.inflight) return;
      lineageCache.set(threadId, { ...(entry ?? { at: 0, failures: 0 }), inflight: true, key: loopsKey });
      rpc.call("lineage", { threadId })
        .then(value => lineageCache.set(threadId, { value, at: Date.now(), failures: 0, inflight: false, key: loopsKey }))
        .catch(() => lineageCache.set(threadId, { value: entry?.value, at: Date.now(), failures: (entry?.failures ?? 0) + 1, inflight: false, key: loopsKey }))
        .finally(() => bump(n => n + 1));
    };
    const known = lineageCache.get(threadId);
    check(!!known && known.key !== loopsKey);
    const timer = setInterval(() => check(false), 5_000);
    return () => clearInterval(timer);
  }, [rpc, threadId, loopsKey]);
  const e = lineageCache.get(threadId);
  // While the first answer is pending nothing that depends on it is drawn, so the entry button never flashes in and out.
  return e?.value ? { ...e.value, pending: false } : { child: false as boolean, coveredBy: undefined, pending: !e || (e.inflight && e.failures === 0) };
}

// The loop this thread takes over (see predecessor.ts): one a held loop
// declared this thread its successor, or one on the thread this one was forked
// from. Asked only for a thread with no loop of its own that is not a child
// lane. An offer is re-asked every 30 seconds and "none" like the lineage.
// While the first answer is pending nothing that depends on it is drawn. A
// failed lookup reads as "none", also after an earlier answer, so the banner
// is as before and never keeps offering a loop it can no longer confirm. The
// answer only words the banner: the form it opens checks again and
// preselects only what that fresh check confirms.
type PredecessorEntry = { value?: Predecessor | null; at: number; failures: number; inflight: boolean };
const predecessorCache = new Map<string, PredecessorEntry>();
const OFFER_TTL_MS = 30_000;
function usePredecessor(threadId: string, enabled: boolean): { predecessor?: Predecessor; pending: boolean } {
  const rpc = useRpc<typeof rpcContract>();
  const [, bump] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const check = () => {
      const entry = predecessorCache.get(threadId);
      const now = Date.now();
      // An offer is re-asked sooner than "none": only an offer can mislead.
      const due = lineageDue(entry, now) || (!!entry?.value && now - entry.at >= OFFER_TTL_MS);
      if (entry?.inflight || !due) return;
      predecessorCache.set(threadId, { ...(entry ?? { at: 0, failures: 0 }), inflight: true });
      rpc.call("predecessor", { threadId })
        .then(r => predecessorCache.set(threadId, { value: r.predecessor ?? null, at: Date.now(), failures: 0, inflight: false }))
        .catch(() => predecessorCache.set(threadId, { value: null, at: Date.now(), failures: (entry?.failures ?? 0) + 1, inflight: false }))
        .finally(() => bump(n => n + 1));
    };
    check();
    const timer = setInterval(check, 5_000);
    return () => clearInterval(timer);
  }, [rpc, threadId, enabled]);
  if (!enabled) return { pending: false };
  const e = predecessorCache.get(threadId);
  if (e?.value) return { predecessor: e.value, pending: false };
  return { pending: !e || e.value === undefined };
}

type AttachableEntry = { value?: AttachableLoop | null; at: number; failures: number; inflight: boolean };
const attachableCache = new Map<string, AttachableEntry>();
function useAttachable(threadId: string, enabled: boolean, loopsKey = ""): AttachableLoop | undefined {
  const rpc = useRpc<typeof rpcContract>();
  const [, bump] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const check = (force: boolean) => {
      const entry = attachableCache.get(threadId);
      const now = Date.now();
      const due = force || lineageDue(entry, now) || (!!entry?.value && now - entry.at >= OFFER_TTL_MS);
      if (entry?.inflight || !due) return;
      attachableCache.set(threadId, { ...(entry ?? { at: 0, failures: 0 }), inflight: true });
      rpc.call("discoverAttachable", { threadId })
        .then(r => attachableCache.set(threadId, { value: r.attachable ?? null, at: Date.now(), failures: 0, inflight: false }))
        .catch(() => attachableCache.set(threadId, { value: null, at: Date.now(), failures: (entry?.failures ?? 0) + 1, inflight: false }))
        .finally(() => bump(n => n + 1));
    };
    check(!attachableCache.get(threadId));
    const timer = setInterval(() => check(false), 5_000);
    return () => clearInterval(timer);
  }, [rpc, threadId, enabled, loopsKey]);
  if (!enabled) return undefined;
  return attachableCache.get(threadId)?.value ?? undefined;
}

// A form a person opened with "Continue <loop> here", per thread: it stays
// open, with what was typed in it, until it is closed or the thread has a
// loop, even if a later check no longer offers that loop (the form made its
// own check when it opened).
// It belongs to the surface it was opened in (the banner or the card); the
// other surface says where it is instead of opening a second form.
type Surface = "banner" | "card";
type Continuing = { configPath: string; name: string; surface: Surface; handoffActive?: boolean };
const continuing = new Map<string, Continuing>();
const setContinuing = (threadId: string, entry: Continuing | undefined) => {
  if (entry) continuing.set(threadId, entry);
  else if (!continuing.delete(threadId)) return; // nothing to end: no re-render
  notify();
};
const useContinuing = (threadId: string) => useSyncExternalStore(subscribe, () => continuing.get(threadId));
/** Once the thread has a loop, a form opened to continue one is done unless its post-latch handoff steps are active. */
function useEndContinuing(threadId: string, hasLoop: boolean) {
  useEffect(() => {
    if (!hasLoop) return;
    if (continuing.get(threadId)?.handoffActive) return;
    setContinuing(threadId, undefined);
  }, [threadId, hasLoop]);
}

// Only the display clock advances here: no RPC, cache timestamp or sample changes.
// A pending/slow refresh must not freeze the age of retained filesystem evidence.
function useDiskDisplayClock(active: boolean) {
  const [, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    const update = () => setNow(Date.now());
    const timer = setInterval(update, 1_000);
    document.addEventListener("visibilitychange", update);
    window.addEventListener("pageshow", update);
    update();
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", update);
      window.removeEventListener("pageshow", update);
    };
  }, [active]);
}

function useLoops(threadId: string) {
  const rpc = useRpc<typeof rpcContract>();
  const entry = useSyncExternalStore(statusCache.subscribe, () => statusCache.snapshot(threadId));
  const starting = useSyncExternalStore(subscribe, () => startingChecks.get(threadId));
  useDiskDisplayClock(!!entry);
  // A completed action needs an immediate observation; realtime bursts coalesce.
  // Both paths share the pending-request fence and bounded trailing read.
  const refresh = useCallback(() => statusCache.refresh(threadId, true), [threadId]);
  const changed = useCallback(() => watches.get(threadId)?.invalidate(), [threadId]);
  const hasStarting = !!starting?.size;
  useEffect(() => watchLoops(rpc, threadId), [rpc, threadId]);
  useEffect(() => {
    if (!hasStarting) return;
    const timer = setInterval(() => {
      const current = statusCache.snapshot(threadId);
      if (!current?.at || Date.now() - current.at >= 3_500) fetchLoops(rpc, threadId, true);
    }, 4_000);
    return () => clearInterval(timer);
  }, [rpc, threadId, hasStarting]);
  useRealtime("changed", changed);
  return { loops: entry?.loops ?? [], references: entry?.references ?? new Map<string, number>(), warnings: entry?.warnings ?? [], attachable: entry?.attachable, starting, refresh, failed: entry?.failed ?? false, loaded: entry?.attempted ?? false, freshness: statusAge(entry?.at ?? 0, entry?.failed ?? false, entry?.inflight ?? false), compactFreshness: compactStatusFreshness(entry?.at ?? 0, entry?.failed ?? false, entry?.inflight ?? false) };
}

// The running build after the state word, so a narrow card never cuts the
// state off. A running build that differs from the installed one says so.
function buildSuffix(loop: LoopView): string {
  const b = buildSummary(loop.details?.runtime);
  // Short on purpose: the chip sits beside other chips. The installed build and what to do are in the Build line below.
  return !b.running ? "" : b.differs ? ` ${b.running} · build differs` : ` ${b.running}`;
}

function label(loop: LoopView, starting = false): string {
  const base = stateLabel(loop, starting);
  return base === `looptender: ${loop.controlState}` || base === "looptender: enabled" ? base + buildSuffix(loop) : base;
}

function stateLabel(loop: LoopView, starting = false): string {
  // status exits 1 and says which record it could not read; the control state beside it cannot be trusted.
  if (recordsUnreadable(loop.details)) return "looptender: records unreadable";
  if (loop.details?.archived) return loop.details.archived.unreadable || !loop.details.archived.at ? "looptender: archive record unreadable" : loop.details.archived.continuedIn ? `looptender: ${listingState(loop.controlState, loop.details)}` : "looptender: archived";
  // Also reject contradictory snapshots from an older projection before a
  // positive enabled/watching label. Archive and other holds keep precedence.
  if (loop.controlState === "enabled" && loop.details?.completed) return "looptender: records unreadable";
  if (loop.imported && loop.controlState === "enabled" && ((loop.details?.failedChecks ?? 0) > 0 || ["failed", "error"].includes(loop.details?.lastCheck?.outcome ?? ""))) return "looptender: checks failing";
  if (loop.imported && loop.controlState === "enabled" && !loop.details?.lastCheck) return "looptender: no check recorded";
  if (loop.controlState === "enabled" && loop.details?.schedule?.overdue) return starting && !loop.imported ? "looptender: starting checks" : "looptender: checks have stopped";
  if (isWait(loop)) return `looptender: waiting for ${waitFor(loop.details!.wait!.until)}`;
  if (loop.details?.moved?.held && loop.controlState === "awaiting user") return "looptender: moved, resume to start";
  if (loop.controlState === "enabled") {
    if (isObserved(loop)) return loop.details?.observedWakes ? "looptender: observed (idle wakes)" : "looptender: observed";
    return loop.supervising ? "looptender: enabled" : `looptender: watching ${loop.details?.targetThread ?? loop.target}`;
  }
  return loop.controlState === "completed" ? "looptender: loop completion declared" : `looptender: ${loop.controlState}`;
}

const sameBuild = (a: string, b: string) => a.startsWith(b) || b.startsWith(a);

function describe(loop: LoopView): string[] {
  return [
    `Loop ${nameOf(loop)}${loop.displayName ? ` (${loop.loop})` : ""}`,
    loop.referenceSource === "plugin_setting" ? "Reference: plugin setting; CLI menu registration checked separately" : loop.referenceSource === "registry_attachment" ? "Reference: explicitly attached from CLI registry" : loop.referenceSource === "plugin_setup" ? "Reference: saved BB setup" : "Reference source: unavailable",
    loop.publication?.state === "registered" ? "Last explicit CLI menu publication: registered; current health checked separately" : loop.referenceSource === "plugin_setup" ? "CLI menu publication: unverified; use explicit registry reconcile on the host" : null,
    // One Build line: status's, with looptender's freshness detail joined to it.
    ...diagnosticLines(loop.details, loop.target, loop.supervising).map(l => l.startsWith("Build: ") && freshnessToShow(loop.details)?.detail ? `${l} · ${freshnessToShow(loop.details)!.detail}` : l),
    // Which build is which: the supervisor's (above) and the plugin's own code.
    ...(loop.pluginBuild && loop.details?.runtime?.installedBuild && !sameBuild(loop.pluginBuild, loop.details.runtime.installedBuild) ? [`Plugin build: ${loop.pluginBuild} (the code drawing this card); the builds above are each supervisor's, read from looptender status`] : []),
    // The word bb looptender status prints as last=, beside the recorded action it does not mean.
    `Last check state: ${lastLabel(loop.lastState, loop.details)} (the word looptender status lists after last=)`,
    freshnessToShow(loop.details)?.action ? `Build note: ${freshnessToShow(loop.details)!.action}` : null,
    loop.note ? `Note: ${loop.note}` : null,
    loop.details?.schedule?.overdue ? `Needs you: ${loop.details.schedule.message ?? "no check has run for longer than usual"}` : null,
    dateLabel(loop.lastSendAttemptAt) !== "unavailable" ? `Last send attempt ${dateLabel(loop.lastSendAttemptAt)}` : "Last send attempt: unavailable",
    loop.handoffs > 0 ? `${loop.handoffs} handoffs` : null,
    loop.fallbacks ? `Fallbacks: ${loop.fallbacks}` : null,
  ].filter((line): line is string => line !== null);
}

// A target a finger or pointer can hit (at least 28 px high) and, through FocusStyle, a ring when reached by keyboard.
const buttonStyle = {
  background: "none",
  color: "inherit",
  font: "inherit",
  fontSize: 12,
  lineHeight: "18px",
  minHeight: 28,
  padding: "3px 10px",
  border: "1px solid currentColor",
  borderRadius: 6,
  opacity: 0.85,
  cursor: "pointer",
} as const;

const actionsStyle = { display: "flex", gap: 8, flexWrap: "wrap" } as const;

// A loop a person can resume: held in any way but superseded, and its records readable.
function needsResume(loop: LoopView): boolean {
  if (loop.controlState === "enabled" || loop.controlState === "superseded" || recordsUnreadable(loop.details) || loop.details?.archived) return false;
  return !(loop.managedId && ["disabled", "move requires inspection"].includes(loop.controlState));
}

/** The focus ring for this plugin's buttons, and the phone rules inline styles cannot say: a 44 px touch target
 *  and readable text wherever the pointer is a finger or the screen is narrow. */
const PHONE = "(max-width: 640px), (pointer: coarse)";
const STYLE = [
  "button[data-kg]:focus-visible, summary[data-kg]:focus-visible { outline: 2px solid #1a73e8; outline-offset: 2px; }",
  `@media ${PHONE} {`,
  "  button[data-kg]:not(.kgs-chip) { min-height: 44px !important; min-width: 44px; box-sizing: border-box; display: inline-flex !important; align-items: center; font-size: 14px !important; line-height: 20px !important; padding: 0 14px !important; }",
  "  summary[data-kg] { display: list-item !important; min-height: 44px; box-sizing: border-box; padding: 12px 0; font-size: 14px !important; line-height: 20px !important; cursor: pointer; }",
  "  button[data-kg=chip] { padding: 0 0 0 8px !important; min-width: 0; }",
  "  .kg-actions button[data-kg] { flex: 1 1 140px; justify-content: center; }",
  "  .kg-t { font-size: 14px !important; line-height: 20px !important; }",
  "}",
].join("\n");
function FocusStyle() {
  return <style>{STYLE}</style>;
}
/** True where the details open closed: a phone-sized or touch screen. Unknown (a test DOM) reads as wide. */
const isPhone = () => typeof matchMedia === "function" && matchMedia(PHONE).matches;
const kg = { "data-kg": "" } as const;

function canStartChecks(loop: LoopView, starting = false): boolean {
  return !starting && isOverdueEnabledLoop(loop) && loop.details?.daemon?.state !== "responsive";
}

function StartChecksButton({ loop, threadId, starting = false, onDone }: { loop: LoopView; threadId: string; starting?: boolean; onDone: () => void }) {
  const rpc = useRpc<typeof rpcContract>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!canStartChecks(loop, starting)) return null;
  const act = () => {
    setBusy(true);
    setError("");
    rpc
      .call("startChecks", { configPath: loop.configPath, ...(loop.managedId ? { managedId: loop.managedId } : {}), expectedThreadId: threadId })
      .then(result => {
        if (result.ok) {
          markStartingChecks(threadId, loop);
        } else {
          clearStartingChecks(threadId, loopKey(loop));
          setError(result.message);
        }
      })
      .catch(() => {
        clearStartingChecks(threadId, loopKey(loop));
        setError("Could not start checks. Refresh status before retrying.");
      })
      .finally(() => { setBusy(false); onDone(); });
  };
  return <>
    <button type="button" {...kg} aria-label={`Start checks ${nameOf(loop)}`} title="Install user service (or start background checks) so checks resume and survive reboot" disabled={busy} onClick={act} style={buttonStyle}>{busy ? "Starting…" : "Start checks"}</button>
    {error && <span role="alert">{error}</span>}
  </>;
}

function ToggleButton({ loop, threadId, onDone }: { loop: LoopView; threadId: string; onDone: () => void }) {
  const rpc = useRpc<typeof rpcContract>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const paused = loop.controlState !== "enabled";
  if (loop.managedId && ["disabled", "move requires inspection"].includes(loop.controlState)) return null;
  // Pause, stop and resume cannot be saved while the control record cannot be read.
  if (recordsUnreadable(loop.details)) return null;
  // An enabled loop whose current target is another thread: this card belongs
  // to its primary, so pausing it is allowed, but only after it is said which
  // loop and which thread are meant.
  const watching = !paused && !loop.supervising;
  // A full-width 44 px Pause is one stray tap away, and only a person at a terminal undoes it: on a phone, ask first, as for another thread's loop.
  const askFirst = watching || isPhone();
  const pauseVerb = isObserved(loop) ? "Pause checking" : "Pause";
  const act = () => {
    setBusy(true);
    setError("");
    // A key left undefined is not JSON; send managedId only when there is one.
    rpc
      .call("control", { configPath: loop.configPath, action: "pause", ...(loop.managedId ? { managedId: loop.managedId } : {}), expectedThreadId: threadId })
      .then(result => { if (!result.ok) setError(result.message); })
      .catch(() => setError("Control could not be confirmed. Refresh status before retrying."))
      .finally(() => {
        setBusy(false);
        setConfirming(false);
        onDone();
      });
  };
  return <>
    {/* Resume is a person's, from the panel or a terminal: the plugin
        cannot tell a click from the supervised session. */}
    {paused
      ? <ResumeNote loop={loop} />
      : askFirst && confirming
        ? <span role="group" aria-label={`Confirm pausing ${nameOf(loop)}`} style={{ display: "grid", gap: 8 }}>
            <span>{isObserved(loop) ? `Pause checking ${nameOf(loop)}?` : `Pause loop ${nameOf(loop)}?`} {!watching ? "A person resumes it from a terminal." : loop.details?.targetThread ? `It supervises ${loop.details.targetThread}, not this thread.` : `Its current target is ${loop.details?.targetSession ?? loop.details?.targetAdapter ?? loop.target}, not this thread.`}</span>
            <span className="kg-actions" style={actionsStyle}>
              <button type="button" {...kg} disabled={busy} onClick={act} style={buttonStyle}>{isObserved(loop) ? `Pause checking ${nameOf(loop)}` : `Pause loop ${nameOf(loop)}`}</button>
              <button type="button" {...kg} disabled={busy} onClick={() => setConfirming(false)} style={buttonStyle}>Cancel</button>
            </span>
          </span>
        : <button type="button" {...kg} aria-label={`${askFirst ? `${pauseVerb}…` : pauseVerb} ${nameOf(loop)}`} disabled={busy} onClick={askFirst ? () => setConfirming(true) : act} style={buttonStyle}>{askFirst ? `${pauseVerb}…` : pauseVerb}</button>}
    {error && <span role="alert">{error}</span>}
  </>;
}

// Where a held loop is resumed, in the words `looptender status` uses for the
// same state. A superseded loop is never resumed: its successor continues.
const wrap = { minWidth: 0, overflowWrap: "anywhere" } as const;
function ResumeNote({ loop }: { loop: LoopView }) {
  // An archived loop is not resumed: looptender says so, and a person unarchives it first.
  if (loop.details?.archived) return <span className="kg-t" style={wrap}>{archivedLine(loop.details.archived)}.</span>;
  if (loop.controlState === "superseded") {
    const successor = loop.details?.supersededBy;
    return <span className="kg-t" style={wrap}>Resume is refused for a superseded loop; its successor continues the work{successor ? ` (${successor})` : ""}.</span>;
  }
  // The same structure for every held state, each with its own true sentence; the command is in Details.
  return <span className="kg-t" style={{ ...wrap, display: "grid", gap: 8 }}><span>{heldSentence(loop)}</span>{!isWait(loop) && <PhoneResumeLink loop={loop} />}</span>;
}

function ThreadSetup({ threadId, onChanged, onClose, onHandoffActiveChange, hideStart = false, continueFrom }: { threadId: string; onChanged(): void; onClose?(): void; onHandoffActiveChange?(active: boolean): void; hideStart?: boolean; continueFrom?: string }) {
  const rpc = useRpc<typeof rpcContract>();
  const [started, setStarted] = useState(false);
  const call = useCallback(async (input: Parameters<typeof rpc.call<"setup">>[1]) => {
    const result = await rpc.call("setup", input);
    if (result.started) setStarted(true);
    return result;
  }, [rpc]);
  const handoffCall = useCallback((input: Parameters<typeof rpc.call<"handoffWorkflow">>[1]) => rpc.call("handoffWorkflow", input), [rpc]);
  const [generation, setGeneration] = useState(0);
  const attach = useCallback(async (input: Parameters<typeof rpc.call<"attachment">>[1]) => {
    const result = await rpc.call("attachment", input);
    if (result.attached) setGeneration(n => n + 1);
    return result;
  }, [rpc]);
  const transfer = useCallback(async (input: Parameters<typeof rpc.call<"transfer">>[1]) => {
    const result = await rpc.call("transfer", input);
    if (result.moved) setGeneration(n => n + 1);
    return result;
  }, [rpc]);
  // One primary flow first. Attaching and moving are for a loop that already
  // exists, so they sit behind a collapsed section of their own (hidden once started).
  return <><SetupPanel key={`${threadId}-${generation}-${continueFrom ?? ""}`} threadId={threadId} call={call} handoffCall={handoffCall} onChanged={onChanged} onClose={onClose} onHandoffActiveChange={onHandoffActiveChange} hideStart={hideStart} {...(continueFrom ? { continueFrom } : {})} />
    {!started && <details className="kgs-more"><SetupStyles /><summary>Already have a loop?</summary>
      <AttachPanel key={`attach-${threadId}`} threadId={threadId} call={attach} onChanged={onChanged} />
      <TransferPanel key={`move-${threadId}`} threadId={threadId} call={transfer} onChanged={onChanged} />
    </details>}</>;
}

const predecessorName = (p: Predecessor) => p.displayName ?? p.loop;

// How the offered loop relates to this thread, in structured words only; the
// loop's hold note is never shown or read.
function PredecessorSentence({ predecessor }: { predecessor: Predecessor }) {
  const nav = useBbNavigate();
  const name = predecessorName(predecessor);
  const loop = <>Loop <strong>{name}</strong>{predecessor.displayName ? <span style={{ opacity: 0.7 }}> ({predecessor.loop})</span> : null}</>;
  const earlier = predecessor.threadId ? <a href={`#thread-${predecessor.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(predecessor.threadId!); }}>an earlier thread</a> : "an earlier thread";
  return predecessor.via === "declared"
    ? <div>{loop}, on {earlier}, declares this thread as the one its work was handed to. It is {predecessor.controlState} and does not supervise this thread.</div>
    : <div>This thread was forked from {earlier}. {loop} supervises that thread ({predecessor.controlState}), not this one.</div>;
}

// A thread the work of a held loop was handed to, or forked from its thread:
// say which loop exists and where, and offer the one action, continuing it
// here, as the Continue existing review with that loop chosen.
function ContinueHere({ threadId, surface, predecessor, onChanged, onClose, onOtherHandoffActiveChange }: { threadId: string; surface: Surface; predecessor?: Predecessor; onChanged(): void; onClose?(): void; onOtherHandoffActiveChange?(active: boolean): void }) {
  const open = useContinuing(threadId);
  // The other form is mounted only once opened: it inspects and scans loops.
  const [other, setOther] = useState(false);
  const close = () => { setContinuing(threadId, undefined); onOtherHandoffActiveChange?.(false); onClose?.(); };
  const closeOther = () => { setOther(false); onOtherHandoffActiveChange?.(false); onClose?.(); };
  const onHandoffActiveChange = useCallback((active: boolean) => {
    const cur = continuing.get(threadId);
    if (!cur || Boolean(cur.handoffActive) === active) return;
    setContinuing(threadId, { ...cur, handoffActive: active });
  }, [threadId]);
  if (open && open.surface !== surface) return <div className="kg-t" role="status" style={{ padding: "4px 12px 8px", fontSize: 12 }}>{`Continuing ${open.name} in the ${open.surface === "banner" ? "banner above the composer" : "thread's context card"}.`}</div>;
  if (open) return <ThreadSetup key={`continue-${threadId}`} threadId={threadId} onChanged={onChanged} onClose={close} onHandoffActiveChange={onHandoffActiveChange} continueFrom={open.configPath} />;
  if (!predecessor && !other) return null;
  const name = predecessor ? predecessorName(predecessor) : "loop";
  return <section aria-label={`${name} on an earlier thread`} className="kg-t" style={{ display: "grid", gap: 8, padding: "4px 12px 8px", fontSize: 12, overflowWrap: "anywhere", minWidth: 0 }}>
    {predecessor && <>
      <PredecessorSentence predecessor={predecessor} />
      <div style={{ opacity: 0.85 }}>Continuing it here opens the End-to-End Looptender Handoff Workflow: renames this thread, latches Looptender onto its goal, shows continuity pointers, retires the old thread, and checks child worktrees before archiving. Nothing is created, moved or resumed until you create it.</div>
      <div className="kg-actions" style={actionsStyle}><button type="button" {...kg} style={buttonStyle} onClick={() => setContinuing(threadId, { configPath: predecessor.configPath, name, surface })}>{`Continue ${name} here`}</button></div>
    </>}
    <details className="kgs-more" open={other} onToggle={e => setOther(e.currentTarget.open)}><summary>Set up a different loop instead</summary>
      {other && <ThreadSetup key={`other-${threadId}`} threadId={threadId} onChanged={onChanged} onClose={closeOther} onHandoffActiveChange={onOtherHandoffActiveChange} />}
    </details>
  </section>;
}

function StatusWarning({ refresh }: { refresh(): void }) {
  return <div role="alert">Status could not be verified for every registered loop. Controls and setup are hidden until refreshed. <button type="button" {...kg} style={buttonStyle} onClick={refresh}>Refresh status</button></div>;
}

// What a thread created with Add to Looptender on shows about that request.
function useThreadOutcome(threadId: string, loops: LoopView[]) {
  const rpc = useRpc<typeof rpcContract>();
  const call = useCallback((input: Parameters<typeof rpc.call<"newThread">>[1]) => rpc.call("newThread", input), [rpc]);
  const start = useCallback((input: { action: "start"; threadId: string }) => rpc.call("setup", input), [rpc]);
  const { outcome } = useOutcome(threadId, call, JSON.stringify(loops.map(l => [l.configPath, l.managedId, l.controlState, l.checkedAt])));
  // New-thread controls belong only to one unambiguous saved setup for this
  // thread, never the first reference or a loop inferred from its display name.
  const setups = loops.filter(l => l.managedThreadId === threadId && l.managedId && !l.imported && (!l.referenceSource || l.referenceSource === "plugin_setup"));
  const loop = setups.length === 1 ? setups[0] : undefined;
  // Pause and stop go to the loop's own recorded configuration, as the ordinary controls do.
  const control = useCallback((action: "pause" | "stop") => loop
    ? rpc.call("control", { configPath: loop.configPath, action, managedId: loop.managedId, expectedThreadId: threadId })
    : Promise.resolve({ ok: false, message: "Status is not loaded yet." }), [rpc, loop, threadId]);
  return { outcome, start, control, loop };
}

const READY_NOT_STARTED = "looptender: ready, not started";
// A thread started from the New thread screen carries its own Pause and Stop.
const KEEPING_GOING = "looptender: keeping this going";

// Stable record/config identity keeps pending controls attached to the same loop
// when a status refresh changes order or removes another reference.
function observationAge(loop: LoopView): string {
  const at = Date.parse(loop.details?.readAt ?? "");
  const now = Date.now();
  return `Loop snapshot read: ${Number.isFinite(at) && at > 0 && at <= now ? `${Math.floor((now - at) / 1000)}s ago` : "time unavailable"} (not a disk measurement)`;
}
function loopKey(loop: LoopView) { return JSON.stringify([loop.configPath, loop.managedId ?? null, loop.managedHostId ?? null, loop.managedThreadId ?? null]); }

// The name the card shows: looptender's display name when it has one, else the slug.
const nameOf = (l: LoopView) => l.displayName ?? l.loop;

function referenceName(loop: LoopView, loops: LoopView[], references: Map<string, number>) {
  return loops.filter(l => nameOf(l) === nameOf(loop)).length > 1 ? `${nameOf(loop)} · reference ${references.get(loopKey(loop))}` : nameOf(loop);
}

// The slug, as secondary text beside a display name.
function Slug({ loop }: { loop: LoopView }) {
  return loop.displayName ? <span style={{ opacity: 0.7 }}> ({loop.loop})</span> : null;
}

function ReferenceDetails({ loop, name }: { loop: LoopView; name: string }) {
  return name === nameOf(loop) ? null : <details><summary {...kg}>Configuration reference</summary><code>{loop.configPath}</code><div>Reference numbers identify rows in this plugin session; they are not loop IDs.</div></details>;
}

// What the reasons already say is not said again in the details.
function detailLines(l: LoopView, reasons: string[]): string[] {
  const said = (prefix: string, reason: string) => reasons.some(r => r.startsWith(reason)) && prefix;
  const dropped = ["Note: ", "Needs you: ", "Disk: ", "Send record: ", "Unreadable record: ", said("Git progress: ", "Checks failing"), said("Git progress: ", "Check failed"), said("Deadline: ", "Deadline reached"), said("Sends: ", "Send limit reached")];
  return describe(l).slice(1).filter(line => !dropped.some(prefix => prefix && line.startsWith(prefix)));
}

// Lines about how looptender works inside (records, ids, daemon, build comparison): kept, behind "Technical details".
const TECHNICAL = ["Reference", "Last explicit CLI menu publication", "CLI menu publication", "Status read:", "Check evidence:", "Daemon answered:", "Plugin build:", "Last check state:", "Build note:"];

/** The details of one loop: plain lines, the technical ones apart, and the resume command a held loop's person runs. */
function splitDetails(l: LoopView, reasons: string[]) {
  const all = detailLines(l, reasons);
  const command = needsResume(l) && l.details?.deadline?.reached !== true && !isWait(l) && heldSentence(l) ? resumeCommand(l) : undefined;
  return { lines: all.filter(x => !TECHNICAL.some(p => x.startsWith(p))), technical: all.filter(x => TECHNICAL.some(p => x.startsWith(p))), command };
}

// The build line: how this loop's supervisor compares with the installed build, visible, never a tooltip.
function BuildFreshness({ loop }: { loop: LoopView }) {
  const f = freshnessToShow(loop.details);
  if (!f) return null;
  // Keep the CLI's text/command intact; a rejected command gets an explicit local omission reason.
  return <div aria-label="Build" className="kg-t" style={{ margin: 0, padding: "0 12px 4px 12px", fontSize: 12, overflowWrap: "anywhere" }}>
    <span>{f.text}</span>{f.command && <> — <code style={{ whiteSpace: "pre-wrap" }}>{f.command}</code></>}{f.commandUnavailable ? <> — {freshnessCommandGuidance(f.commandUnavailable)}</> : !f.command && f.action && <> — {firstSentenceOf(f.action)}</>}
  </div>;
}

const plainList = { margin: 0, padding: 0, listStyle: "none" } as const;

function Reasons({ loop, failed = false }: { loop: LoopView; failed?: boolean }) {
  const lines = failed
    ? [
        ...(isCheckFailing(loop.controlState, loop.details, loop.imported) ? [checkFailureLine(loop.details, true)] : []),
        ...(loop.details?.disk ? [diskLine(loop.details, true)] : []),
      ]
    : reasonLines(loop.controlState, loop.note, loop.details, false, loop.imported);
  return lines.length ? <ul aria-label="Why" className="kg-t" style={{ margin: 0, padding: "0 12px 4px 28px", fontSize: 12, opacity: 0.85, overflowWrap: "anywhere" }}>{lines.map((l, i) => <li key={i}>{l}</li>)}</ul> : null;
}

// The rest of a loop's status, behind one disclosure. Closed on a phone, where
// the lines are many and the reason and Pause above it are what matter.
function LoopDetails({ lines, technical = [], command, padding = "0 12px 6px" }: { lines: string[]; technical?: string[]; command?: string; padding?: string }) {
  const [open, setOpen] = useState(() => !isPhone());
  return <details open={open} onToggle={e => setOpen(e.currentTarget.open)} className="kg-t" style={{ padding, fontSize: 12 }}><summary {...kg}>Details</summary>
    <ul aria-label="Details" style={{ ...plainList, overflowWrap: "anywhere" }}>
      {command && <li>To resume from a terminal: <code>{command}</code></li>}
      {lines.map((line, i) => <li key={i}>{line}</li>)}
    </ul>
    {technical.length > 0 && <details style={{ paddingTop: 4 }}><summary {...kg}>Technical details</summary>
      <ul aria-label="Technical details" style={{ ...plainList, overflowWrap: "anywhere" }}>{technical.map((line, i) => <li key={i}>{line}</li>)}</ul>
    </details>}
  </details>;
}

function ObservedRole({ loop }: { loop: LoopView }) {
  const role = observedRoleLabel(loop.details);
  if (!role) return null;
  return <div className="kg-t" style={{ margin: 0, padding: "0 12px 4px 12px", fontSize: 12, opacity: 0.85, overflowWrap: "anywhere" }}>{role}</div>;
}

function CardLoop({ loop, name, threadId, starting, refresh, failed, created, showName }: { loop: LoopView; name: string; threadId: string; starting: boolean; refresh(): void; failed: boolean; created: string | null; showName: boolean }) {
  return <section aria-label={`Loop ${name}`} style={{ overflowWrap: "anywhere", minWidth: 0 }}>
    {(showName || loop.displayName) && <strong style={{ fontSize: 12 }}>{name}<Slug loop={loop} /></strong>}
    <ReferenceDetails loop={loop} name={name} />
    <ContextRow icon="Repeat" label={failed ? "looptender: status unavailable (previous snapshot)" : created ?? label(loop, starting)}
      title={boundedTitle(describe(loop).filter(line => !line.startsWith("Note: ")).join("\n"), 800)} trailing={loop.handoffs > 0 ? `${loop.handoffs} handoffs` : undefined}
      action={<>{!failed && created !== KEEPING_GOING && <><StartChecksButton loop={loop} threadId={threadId} starting={starting} onDone={refresh} /><ToggleButton loop={loop} threadId={threadId} onDone={refresh} /></>}</>} />
    {!failed && <ObservedRole loop={loop} />}
    {!failed && <BuildFreshness loop={loop} />}
    <div style={{ fontSize: 12 }}>{observationAge(loop)}</div>
    <Reasons loop={loop} failed={failed} />
    {/* Everything the tooltip holds, in the card itself: reachable by keyboard and touch. */}
    <LoopDetails {...splitDetails(loop, reasonLines(loop.controlState, loop.note, loop.details, failed, loop.imported))} />
  </section>;
}

function CardRow({ threadId }: { threadId: string }) {
  const rpc = useRpc<typeof rpcContract>();
  const callAttach = useCallback((input: Parameters<typeof rpc.call<"attachment">>[1]) => rpc.call("attachment", input), [rpc]);
  const { loops, references, warnings, attachable, starting, refresh, failed, loaded, freshness } = useLoops(threadId);
  const { outcome, start, control, loop } = useThreadOutcome(threadId, loops);
  const created = outcomeLabel(outcome, loop?.controlState, loop?.supervising);
  const [open, setOpen] = useState(false);
  const [otherHandoffActive, setOtherHandoffActive] = useState(false);
  const lineage = useLineage(threadId, loops.map(l => `${loopKey(l)}:${l.controlState}`).join(","));
  const nav = useBbNavigate();
  const childMoreRef = useRef<HTMLDetailsElement>(null);
  // A lane is covered through its parent's loop, and a session has one loop: no
  // entry button, one quiet line, and setup kept in a collapsed "more" below.
  const quiet = loaded && !failed && !loops.length && lineage.child;
  const waitingOnLineage = loaded && !failed && !loops.length && lineage.pending;
  const takeOver = usePredecessor(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child);
  const discoveredAttachable = useAttachable(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child, `${loops.length}`);
  const attachableLoop = attachable ?? discoveredAttachable;
  const openContinue = useContinuing(threadId);
  useEndContinuing(threadId, loaded && loops.length > 0 && !openContinue?.handoffActive);
  if (quiet) return <div>
    <SetupStyles />
    {lineage.coveredBy && <ContextRow icon="Repeat" label={<>Covered by <a href={`#thread-${lineage.coveredBy.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(lineage.coveredBy!.threadId); }}>{lineage.coveredBy.loop}</a></>} title="This thread is covered through its parent thread's loop" />}
    <details ref={childMoreRef} className="kgs-more"><summary>Set up a loop for this thread anyway</summary>
      <ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={() => { if (childMoreRef.current) childMoreRef.current.open = false; }} hideStart={false} />
    </details>
  </div>;
  if (loaded && !failed && (!loops.length || openContinue?.handoffActive) && openContinue) return <div>
    <SetupStyles />
    <FocusStyle />
    <ContinueHere threadId={threadId} surface="card" onChanged={refresh} />
  </div>;
  if (!otherHandoffActive && (waitingOnLineage || takeOver.pending)) return <div><SetupStyles /></div>;
  if (takeOver.predecessor || otherHandoffActive) return <div>
    <SetupStyles />
    <FocusStyle />
    {takeOver.predecessor && <ContextRow icon="Repeat" label={`looptender: ${predecessorName(takeOver.predecessor)} is on an earlier thread`} title={takeOver.predecessor.via === "declared" ? "A held loop declares this thread as the one its work was handed to" : "This thread was forked from a supervised thread; its loop has not been continued here"} />}
    <ContinueHere threadId={threadId} surface="card" predecessor={takeOver.predecessor} onChanged={refresh} onClose={() => setOtherHandoffActive(false)} onOtherHandoffActiveChange={setOtherHandoffActive} />
  </div>;
  return <div>
    <SetupStyles />
    <FocusStyle />
    <div role="status" aria-live="off" aria-label="Status freshness" style={{ fontSize: 12 }}>{freshness}</div>
    {failed && <StatusWarning refresh={refresh} />}
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    {loaded && !failed && <NewThreadOutcome threadId={threadId} outcome={outcome} controlState={loop?.controlState} supervising={loop?.supervising} start={start} control={control} onChanged={refresh} showLabel={false} />}
    {loaded && !failed && !loops.length && attachableLoop && <AttachBanner threadId={threadId} loop={attachableLoop} call={callAttach} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />}
    {!loaded ? <ContextRow icon="Repeat" label="looptender: checking status" /> : !loops.length ? <ContextRow icon="Repeat" label="looptender" action={!failed && <button type="button" className="kgs-chip" {...kg} style={buttonStyle} onClick={() => setOpen(!open)} aria-expanded={open}>Add to Looptender</button>} /> : loops.map(l => <CardLoop key={loopKey(l)} loop={l} name={referenceName(l, loops, references)} threadId={threadId} starting={!!starting?.has(loopKey(l))} refresh={refresh} failed={failed} created={l === loop ? created : null} showName={loops.length > 1} />)}
    {!failed && loops.some(l => l.managedId) && <button type="button" className="kgs-chip" {...kg} style={buttonStyle} onClick={() => setOpen(!open)} aria-expanded={open}>{loops.length > 1 ? "Thread setup" : "Setup"}</button>}
    {open && <div hidden={failed}><ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={() => setOpen(false)} hideStart={created === READY_NOT_STARTED} /></div>}
  </div>;
}

// The collapsed banner's tooltip: each loop's state and its reasons, cut to a
// length a person reads. Everything in it is also in the expanded details, so
// nothing is reachable only by hover.
function summaryTitle(loops: LoopView[], starting?: Map<string, StartingEntry>): string {
  // Never the raw note: it is an agent's free text. The expanded details carry it.
  return boundedTitle(loops.map(l => [label(l, !!starting?.has(loopKey(l))), ...reasonLines(l.controlState, null, l.details, false, l.imported)].join("\n")).join("\n\n"), 600);
}

// Build differences belong on the collapsed chip only when the loop is in an
// active/resumable state and its daemon is not known to be stopped; stopped or
// terminal states keep build details inside the expanded card.
const CHIP_BUILD_DIFFERS_STATES = new Set(["looptender: enabled", "looptender: paused", "looptender: awaiting user"]);
function showBuildDiffersOnChip(loop: LoopView, base: string): boolean {
  if (!CHIP_BUILD_DIFFERS_STATES.has(base)) return false;
  const daemonState = loop.details?.daemon?.state;
  return !daemonState || daemonState === "responsive";
}

// The one reason worth a few words beside the state on a collapsed chip: the one
// that matters most now, from a fixed set of phrases, never free text (a note may
// carry paths, ids or names; the expanded card holds it). A reason that needs a
// person comes before one that resolves by itself: a send limit, a passed
// deadline (held until a person acts, and it wins over a limit wait), a low disk,
// then a usage limit that resets on its own, then a build that differs.
function shortReason(loop: LoopView, base: string): string {
  const d = loop.details;
  if (recordsUnreadable(d) || d?.archived || isWait(loop)) return "";
  if (d?.sends?.reached) return "send limit reached";
  if (d?.deadline?.reached === true) return "deadline passed";
  const wait = d?.limitWait;
  if (wait && wait.state !== "none" && !wait.resetPassed) return "waiting on a usage limit";
  if (buildSummary(d?.runtime).differs && showBuildDiffersOnChip(loop, base)) return "build differs";
  return "";
}

/** The collapsed chip: the state said once, then at most one reason. No version: the details carry it. */
function chipLabel(loop: LoopView, starting = false): string {
  const base = stateLabel(loop, starting);
  return [base, shortReason(loop, base)].filter(Boolean).join(" · ");
}

const chipButtonStyle = {
  background: "none",
  border: 0,
  padding: "0 0 0 8px",
  boxSizing: "border-box",
  font: "inherit",
  color: "inherit",
  cursor: "pointer",
  textAlign: "left",
  display: "inline-flex",
  alignItems: "center",
  whiteSpace: "nowrap",
  overflow: "hidden",
  textOverflow: "ellipsis",
  minWidth: 0,
  maxWidth: "100%",
  flexShrink: 1,
} as const;

const chipTextStyle = {
  display: "block",
  minWidth: 0,
  maxWidth: "100%",
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
} as const;

function BannerSummary({ threadId, isExpanded, onToggle }: { threadId: string; isExpanded: boolean; onToggle(): void }) {
  const { loops, starting, failed, loaded, freshness, compactFreshness } = useLoops(threadId);
  const { outcome, loop } = useThreadOutcome(threadId, loops);
  const created = outcomeLabel(outcome, loop?.controlState, loop?.supervising);
  const only = loops.length === 1 ? loops[0] : undefined;
  const lineage = useLineage(threadId, loops.map(l => `${loopKey(l)}:${l.controlState}`).join(","));
  const noLoop = loaded && !failed && !loops.length;
  const takeOver = usePredecessor(threadId, noLoop && !lineage.pending && !lineage.child);
  // Nothing while the lineage or the predecessor is pending; on a child, no "Add to Looptender" entry.
  if (noLoop && (lineage.pending || takeOver.pending)) return null;
  const childText = noLoop && lineage.child ? (lineage.coveredBy ? `Covered by ${lineage.coveredBy.loop}` : "looptender") : undefined;
  const continueText = noLoop && takeOver.predecessor ? `looptender: continue ${predecessorName(takeOver.predecessor)} here` : undefined;
  const text = failed ? "looptender: status unavailable" : !loaded ? "looptender: checking status" : loops.length > 1 ? `looptender: ${loops.length} matching loops` : created ?? (only ? chipLabel(only, !!starting?.has(loopKey(only))) : childText ?? continueText ?? "Add to Looptender");
  const baseTitle = failed ? "Status could not be refreshed. Open details to retry." : loops.length ? summaryTitle(loops, starting) : childText ? "This thread is a child; setup is in the details" : takeOver.predecessor ? (takeOver.predecessor.via === "declared" ? `Loop ${predecessorName(takeOver.predecessor)} (${takeOver.predecessor.controlState}) declares this thread as the one its work was handed to. Open to continue it here.` : `Loop ${predecessorName(takeOver.predecessor)} supervises the thread this one was forked from (${takeOver.predecessor.controlState}). Open to continue it here.`) : "Set up a loop for this thread";
  const chipTitle = `${boundedTitle(baseTitle, 480)}\n\n${freshness}`;
  return <><FocusStyle />
    <button type="button" data-kg="chip" onClick={onToggle} aria-expanded={isExpanded} title={chipTitle}
      style={chipButtonStyle}>
      <span style={chipTextStyle}>{text}</span>
    </button>
    {compactFreshness && <span role="status" aria-live="off" aria-label={`Status freshness: ${freshness}`} title={freshness} className="kg-t" style={{ fontSize: 12, marginLeft: 8, opacity: 0.78, overflowWrap: "anywhere" }}>{compactFreshness}</span>}
    {loops.filter(l => isCheckFailing(l.controlState, l.details, l.imported)).map(l => {
      const prefix = loops.length > 1 ? `${nameOf(l)} · ` : "";
      const chip = checkFailureChip(l.controlState, l.details, failed, l.imported);
      if (!chip) return null;
      const fullSummary = `${prefix}${checkFailureSummary(l.details, failed)}`;
      const fullLine = `${prefix}${checkFailureLine(l.details, failed)}`;
      return <span key={`fail-${loopKey(l)}`} role="status" aria-label={fullSummary} title={boundedTitle(fullLine, 400)} className="kg-t" style={{ display: "inline-flex", alignItems: "center", fontSize: 12, marginLeft: 8, padding: "1px 7px", borderRadius: 999, border: "1px solid rgba(180, 83, 9, 0.55)", overflowWrap: "anywhere" }}>{prefix}{chip}</span>;
    })}
    {loops.filter(l => l.details?.disk).map(l => {
      const prefix = loops.length > 1 ? `${nameOf(l)} · ` : "";
      const fullSummary = `${prefix}${diskSummary(l.details, failed)}`;
      const fullLine = `${prefix}${diskLine(l.details!, failed)}`;
      return <span key={`disk-${loopKey(l)}`} role="status" aria-label={fullSummary} title={boundedTitle(fullLine, 400)} className="kg-t" style={{ display: "inline-flex", alignItems: "center", fontSize: 12, marginLeft: 8, padding: "1px 7px", borderRadius: 999, border: "1px solid rgba(128, 128, 128, 0.35)", overflowWrap: "anywhere" }}>{prefix}{diskChip(l.details, failed)}</span>;
    })}
    </>;
}


function BannerDetails({ threadId, isExpanded, onToggle }: { threadId: string; isExpanded: boolean; onToggle(): void }) {
  const rpc = useRpc<typeof rpcContract>();
  const callAttach = useCallback((input: Parameters<typeof rpc.call<"attachment">>[1]) => rpc.call("attachment", input), [rpc]);
  const { loops, references, warnings, attachable, starting, refresh, failed, loaded, freshness } = useLoops(threadId);
  const { outcome, start, control, loop } = useThreadOutcome(threadId, loops);
  const created = outcomeLabel(outcome, loop?.controlState, loop?.supervising);
  const lineage = useLineage(threadId, loops.map(l => `${loopKey(l)}:${l.controlState}`).join(","));
  const nav = useBbNavigate();
  const takeOver = usePredecessor(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child);
  const discoveredAttachable = useAttachable(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child, `${loops.length}`);
  const attachableLoop = attachable ?? discoveredAttachable;
  const [handoffActive, setHandoffActive] = useState(false);
  const [otherHandoffActive, setOtherHandoffActive] = useState(false);
  const openContinue = useContinuing(threadId);
  useEndContinuing(threadId, loaded && loops.length > 0 && !openContinue?.handoffActive);
  if (!isExpanded) return null;
  const childNoLoop = loaded && !failed && !loops.length && lineage.child;
  if (loaded && !failed && !loops.length && !openContinue && !otherHandoffActive && (lineage.pending || takeOver.pending)) return null;
  if (loaded && !failed && ((!loops.length && (takeOver.predecessor || openContinue)) || openContinue?.handoffActive || otherHandoffActive)) return <div className="kg-banner-body">
    <FocusStyle />
    <SetupStyles />
    <ContinueHere threadId={threadId} surface="banner" predecessor={takeOver.predecessor} onChanged={refresh} onClose={() => { setOtherHandoffActive(false); onToggle(); }} onOtherHandoffActiveChange={setOtherHandoffActive} />
  </div>;
  if (childNoLoop) return <div className="kg-banner-body">
    <SetupStyles />
    {lineage.coveredBy && <div style={{ padding: "4px 12px", fontSize: 12 }}>Covered by <a href={`#thread-${lineage.coveredBy.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(lineage.coveredBy!.threadId); }}>{lineage.coveredBy.loop}</a>, a loop on a parent thread.</div>}
    <details className="kgs-more"><summary>Set up a loop for this thread anyway</summary>
      <ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={onToggle} hideStart={false} />
    </details>
  </div>;
  return <div className="kg-banner-body">
    <FocusStyle />
    <SetupStyles />
    <div role="status" aria-live="off" aria-label="Status freshness" style={{ fontSize: 12 }}>{freshness}</div>
    {failed && <StatusWarning refresh={refresh} />}
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    {loaded && !failed && <NewThreadOutcome threadId={threadId} outcome={outcome} controlState={loop?.controlState} supervising={loop?.supervising} start={start} control={control} onChanged={refresh} showLabel={false} />}
    {loaded && !failed && !loops.length && attachableLoop && <AttachBanner threadId={threadId} loop={attachableLoop} call={callAttach} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />}
    {loops.map(l => {
      const name = referenceName(l, loops, references);
      const isStarting = !!starting?.has(loopKey(l));
      const reasons = reasonLines(l.controlState, l.note, l.details, failed, l.imported);
      const split = splitDetails(l, reasons);
      return <section key={loopKey(l)} aria-label={`Loop ${name}`} style={{ display: "grid", gap: 8, padding: "4px 12px 8px", fontSize: 12, overflowWrap: "anywhere", minWidth: 0 }}>
        <div className="kg-t" style={{ minWidth: 0, opacity: 0.9 }}>
          {failed && <div>Previous snapshot</div>}
          <div><strong>Loop {name}</strong><Slug loop={l} />{loops.length > 1 || failed ? <>: {l === loop ? created ?? label(l, isStarting) : label(l, isStarting)}</> : null}</div>
          {!failed && observedRoleLabel(l.details) && <div>{observedRoleLabel(l.details)}</div>}
          <div>{observationAge(l)}</div>
          <ReferenceDetails loop={l} name={name} />
          <BuildFreshness loop={l} />
          {reasons.length > 0 && <ul aria-label="Why" style={{ ...plainList, paddingTop: 4 }}>{reasons.map((line, i) => <li key={i}>{line}</li>)}</ul>}
        </div>
        {/* Under the reason, full width on a phone: not beside the text, where it takes a fifth of the column. */}
        {!failed && !(l === loop && created === KEEPING_GOING) && <div className="kg-actions" style={actionsStyle}><StartChecksButton loop={l} threadId={threadId} starting={isStarting} onDone={refresh} /><ToggleButton loop={l} threadId={threadId} onDone={refresh} /></div>}
        <LoopDetails {...split} padding="0" />
      </section>;
    })}
    {loaded && (!loops.length || loops.some(l => l.managedId) || handoffActive) && <div hidden={failed}><ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={() => { setHandoffActive(false); onToggle(); }} onHandoffActiveChange={setHandoffActive} hideStart={created === READY_NOT_STARTED} /></div>}
  </div>;
}

function ComposerSwitch() {
  const rpc = useRpc<typeof rpcContract>();
  const call = useCallback((input: Parameters<typeof rpc.call<"newThread">>[1]) => rpc.call("newThread", input), [rpc]);
  return <KeepGoingSwitch composer={useComposer()} call={call} />;
}

function ComposerBanner() {
  const rpc = useRpc<typeof rpcContract>();
  const call = useCallback((input: Parameters<typeof rpc.call<"newThread">>[1]) => rpc.call("newThread", input), [rpc]);
  return <KeepGoingBanner composer={useComposer()} call={call} />;
}

export default definePluginApp((app) => {
  // New thread screen only. The banner draws its own frame, so nothing shows
  // while the switch is off.
  app.composer.customize({
    id: "keepgoing-new-thread",
    scopes: ["new-thread"],
    actions: [{ id: "keep-going", component: ComposerSwitch }],
    banners: [{ id: "keep-going", chrome: "bare", component: ComposerBanner }],
    // The action row is not drawn in the compact layout; this row reaches the
    // same switch from the menu beside Send.
    sendMenu: [{
      id: "keep-going",
      label: "Add to Looptender…",
      icon: "Repeat",
      description: "Turns on Add to Looptender for this new thread without sending. A plain Send still sends with no looptender; the banner's send button then sends your message and adds the thread to looptender, as your setting says.",
      run: ({ composer }) => { if (composer.scope.kind === "new-thread") turnOn(composer.key); },
    }],
  });
  app.slots.experimental_threadContextCardRow({
    id: "keepgoing",
    group: ROW_GROUPS.lifecycle,
    order: 50,
    component: CardRow,
  });
  app.slots.experimental_threadContextSegment({
    id: "keepgoing",
    title: "looptender",
    group: "6_keepgoing",
    summary: BannerSummary,
    details: BannerDetails,
    // Offer setup on unsupervised threads using whichever context UI is active.
    useVisible: () => {
      const kind = useContextKind();
      return kind === "banner";
    },
  });
});
