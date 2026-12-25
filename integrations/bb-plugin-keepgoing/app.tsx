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
import { createStatusCache, watchStatusReturn, outOfDateNote, statusAge, compactStatusFreshness } from "./status-cache";
import { freshnessCommandGuidance } from "./freshness-command";
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { LoopView, rpcContract } from "./server";
import { ARCHIVE_UNREADABLE, diagnosticLines, diskChip, diskLine, diskSummary, checkFailureChip, checkFailureLine, checkFailureSummary, isCheckFailing, dateLabel, buildSummary, reasonLines, boundedTitle, recordsUnreadable, freshnessToShow, lastLabel, archivedLine, listingState, firstSentenceOf, observedRoleLabel } from "./status-details";
import { lineageDue, type LineageEntry } from "./lineage";
import type { Predecessor } from "./predecessor";
import { heldSentence, isWait, isObserved, waitFor, resumeCommand, PhoneResumeLink } from "./held-card";
import { SetupPanel } from "./setup-panel";
import { SetupStyles } from "./setup-style";
import { AttachPanel } from "./attach-panel";
import { idBeside, labelOf, nameOf } from "./loop-label";
import { NamedUnreadable, RegisteredLoops, RegisteredNotice, StaleConfigNotice, registeredChip } from "./attach-banner";
import type { AttachableLoop, Recognition } from "./attach-contract";
import { blockingLoops } from "./attach-contract";
import { TransferPanel } from "./transfer-panel";
import { KeepGoingBanner, KeepGoingSwitch, turnOn } from "./new-thread-control";
import { NewThreadOutcome, outcomeLabel, useOutcome } from "./new-thread-outcome";

type Rpc = ReturnType<typeof useRpc<typeof rpcContract>>;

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

const lineageCache = new Map<string, LineageEntry>();
function useLineage(threadId: string, loopsKey = "") {
  const rpc = useRpc<typeof rpcContract>();
  const [, bump] = useState(0);
  useEffect(() => {
    const coveringName = ({ threadId: parent, loop }: { threadId: string; loop: string }) => rpc.call("forThread", { threadId: parent })
      .then(r => r.loops.find(l => l.loop === loop)?.displayName ?? loop, () => loop);
    const check = (force: boolean) => {
      const entry = lineageCache.get(threadId);
      if (!force && !lineageDue(entry, Date.now())) return;
      if (entry?.inflight) return;
      lineageCache.set(threadId, { ...(entry ?? { at: 0, failures: 0 }), inflight: true, key: loopsKey });
      rpc.call("lineage", { threadId })
        .then(async value => ({ ...value, coveredName: value.coveredBy && await coveringName(value.coveredBy) }))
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
  return e?.value ? { ...e.value, pending: false } : { child: false as boolean, coveredBy: undefined, coveredName: undefined, pending: !e || (e.inflight && e.failures === 0) };
}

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

type Discovered = { attachable?: AttachableLoop; recognition?: Recognition; lookupFailed?: true };
type AttachableEntry = { value?: Discovered | null; at: number; failures: number; inflight: boolean };
const attachableCache = new Map<string, AttachableEntry>();
function useAttachable(threadId: string, enabled: boolean, loopsKey = ""): { attachable?: AttachableLoop; recognition?: Recognition; settled: boolean; recheck(): void } {
  const rpc = useRpc<typeof rpcContract>();
  const [, bump] = useState(0);
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const check = (force: boolean) => {
      const entry = attachableCache.get(threadId);
      const now = Date.now();
      const due = force || lineageDue(entry, now) || (!!entry?.value && now - entry.at >= OFFER_TTL_MS);
      if (entry?.inflight || !due) return;
      attachableCache.set(threadId, { ...(entry ?? { at: 0, failures: 0 }), inflight: true });
      rpc.call("discoverAttachable", { threadId })
        .then(r => attachableCache.set(threadId, { value: { ...(r.attachable ? { attachable: r.attachable } : {}), recognition: r.recognition ?? { recognized: [], complete: false } }, at: Date.now(), failures: 0, inflight: false }))
        .catch(() => attachableCache.set(threadId, { value: { lookupFailed: true }, at: Date.now(), failures: (entry?.failures ?? 0) + 1, inflight: false }))
        .finally(() => bump(n => n + 1));
    };
    check(!attachableCache.get(threadId) || nonce > 0);
    const timer = setInterval(() => check(false), 5_000);
    return () => clearInterval(timer);
  }, [rpc, threadId, enabled, loopsKey, nonce]);
  const recheck = () => { attachableCache.delete(threadId); setNonce(n => n + 1); };
  if (!enabled) return { settled: false, recheck };
  const v = attachableCache.get(threadId)?.value;
  return { ...(v?.attachable ? { attachable: v.attachable } : {}), ...(v?.recognition ? { recognition: v.recognition } : {}), settled: !!v, recheck };
}
function registeredHere(d: { recognition?: Recognition; settled: boolean }): boolean {
  if (!d.settled) return true;
  return blockingLoops(d.recognition).length > 0;
}

type Surface = "banner" | "card";
type Continuing = { configPath: string; name: string; surface: Surface; handoffActive?: boolean };
const continuing = new Map<string, Continuing>();
const setContinuing = (threadId: string, entry: Continuing | undefined) => {
  if (entry) continuing.set(threadId, entry);
  else if (!continuing.delete(threadId)) return;
  notify();
};
const useContinuing = (threadId: string) => useSyncExternalStore(subscribe, () => continuing.get(threadId));
function useEndContinuing(threadId: string, hasLoop: boolean) {
  useEffect(() => {
    if (!hasLoop) return;
    if (continuing.get(threadId)?.handoffActive) return;
    setContinuing(threadId, undefined);
  }, [threadId, hasLoop]);
}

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
  return { loops: entry?.loops ?? [], references: entry?.references ?? new Map<string, number>(), warnings: entry?.warnings ?? [], attachable: entry?.attachable, starting, refresh, failed: entry?.failed ?? false, loaded: entry?.attempted ?? false, completeAt: entry?.at ?? 0, freshness: statusAge(entry?.at ?? 0, entry?.failed ?? false, entry?.inflight ?? false), compactFreshness: compactStatusFreshness(entry?.at ?? 0, entry?.failed ?? false, entry?.inflight ?? false) };
}

function buildSuffix(loop: LoopView): string {
  const b = buildSummary(loop.details?.runtime);
  return !b.running ? "" : b.differs ? ` ${b.running} · build differs` : ` ${b.running}`;
}

function label(loop: LoopView, starting = false): string {
  const base = stateLabel(loop, starting);
  return base === `looptender: ${loop.controlState}` || base === "looptender: enabled" ? base + buildSuffix(loop) : base;
}

function cardLabel(loop: LoopView, starting = false): string {
  const base = stateLabel(loop, starting);
  return label(loop, starting) !== base && buildSummary(loop.details?.runtime).differs ? `${base} · build differs` : base;
}

function stateLabel(loop: LoopView, starting = false): string {
  if (recordsUnreadable(loop.details)) return "looptender: records unreadable";
  if (loop.details?.archived) return loop.details.archived.unreadable || !loop.details.archived.at ? "looptender: archive record unreadable" : loop.details.archived.continuedIn ? `looptender: ${listingState(loop.controlState, loop.details)}` : "looptender: archived";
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

function describe(loop: LoopView, name = nameOf(loop)): string[] {
  return [
    `Loop ${name}`,
    loop.referenceSource === "plugin_setting" ? "Reference: plugin setting; CLI menu registration checked separately" : loop.referenceSource === "registry_attachment" ? "Reference: explicitly attached from CLI registry" : loop.referenceSource === "plugin_setup" ? "Reference: saved BB setup" : "Reference source: unavailable",
    loop.publication?.state === "registered" ? "Last explicit CLI menu publication: registered; current health checked separately" : loop.referenceSource === "plugin_setup" ? "CLI menu publication: unverified; use explicit registry reconcile on the host" : null,
    ...diagnosticLines(loop.details, loop.target, loop.supervising).map(l => l.startsWith("Build: ") && freshnessToShow(loop.details)?.detail ? `${l} · ${freshnessToShow(loop.details)!.detail}` : l),
    ...(loop.pluginBuild && loop.details?.runtime?.installedBuild && !sameBuild(loop.pluginBuild, loop.details.runtime.installedBuild) ? [`Plugin build: ${loop.pluginBuild} (the code drawing this card); the builds above are each supervisor's, read from looptender status`] : []),
    `Last check state: ${lastLabel(loop.lastState, loop.details)} (the word looptender status lists after last=)`,
    freshnessToShow(loop.details)?.action ? `Build note: ${freshnessToShow(loop.details)!.action}` : null,
    loop.note ? `Note: ${loop.note}` : null,
    loop.details?.schedule?.overdue ? `Needs you: ${loop.details.schedule.message ?? "no check has run for longer than usual"}` : null,
    dateLabel(loop.lastSendAttemptAt) !== "unavailable" ? `Last send attempt ${dateLabel(loop.lastSendAttemptAt)}` : "Last send attempt: unavailable",
    loop.handoffs > 0 ? `${loop.handoffs} handoffs` : null,
    loop.fallbacks ? `Fallbacks: ${loop.fallbacks}` : null,
  ].filter((line): line is string => line !== null);
}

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

function needsResume(loop: LoopView): boolean {
  if (loop.controlState === "enabled" || loop.controlState === "superseded" || recordsUnreadable(loop.details) || loop.details?.archived) return false;
  return !(loop.managedId && ["disabled", "move requires inspection"].includes(loop.controlState));
}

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
const isPhone = () => typeof matchMedia === "function" && matchMedia(PHONE).matches;
const kg = { "data-kg": "" } as const;

function canStartChecks(loop: LoopView, starting = false): boolean {
  return !starting && isOverdueEnabledLoop(loop) && loop.details?.daemon?.state !== "responsive";
}

function StartChecksButton({ loop, name, threadId, starting = false, onDone }: { loop: LoopView; name: string; threadId: string; starting?: boolean; onDone: () => void }) {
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
    <button type="button" {...kg} aria-label={`Start checks ${name}`} title="Install user service (or start background checks) so checks resume and survive reboot" disabled={busy} onClick={act} style={buttonStyle}>{busy ? "Starting…" : "Start checks"}</button>
    {error && <span role="alert">{error}</span>}
  </>;
}

function ToggleButton({ loop, name, threadId, onDone }: { loop: LoopView; name: string; threadId: string; onDone: () => void }) {
  const rpc = useRpc<typeof rpcContract>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const paused = loop.controlState !== "enabled";
  if (loop.managedId && ["disabled", "move requires inspection"].includes(loop.controlState)) return null;
  if (recordsUnreadable(loop.details)) return null;
  const watching = !paused && !loop.supervising;
  const askFirst = watching || isPhone();
  const pauseVerb = isObserved(loop) ? "Pause checking" : "Pause";
  const act = () => {
    setBusy(true);
    setError("");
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
    {paused
      ? <ResumeNote loop={loop} />
      : askFirst && confirming
        ? <span role="group" aria-label={`Confirm pausing ${name}`} style={{ display: "grid", gap: 8 }}>
            <span>{isObserved(loop) ? `Pause checking ${name}?` : `Pause loop ${name}?`} {!watching ? "A person resumes it from a terminal." : loop.details?.targetThread ? `It supervises ${loop.details.targetThread}, not this thread.` : `Its current target is ${loop.details?.targetSession ?? loop.details?.targetAdapter ?? loop.target}, not this thread.`}</span>
            <span className="kg-actions" style={actionsStyle}>
              <button type="button" {...kg} disabled={busy} onClick={act} style={buttonStyle}>{isObserved(loop) ? `Pause checking ${name}` : `Pause loop ${name}`}</button>
              <button type="button" {...kg} disabled={busy} onClick={() => setConfirming(false)} style={buttonStyle}>Cancel</button>
            </span>
          </span>
        : <button type="button" {...kg} aria-label={`${askFirst ? `${pauseVerb}…` : pauseVerb} ${name}`} disabled={busy} onClick={askFirst ? () => setConfirming(true) : act} style={buttonStyle}>{askFirst ? `${pauseVerb}…` : pauseVerb}</button>}
    {error && <span role="alert">{error}</span>}
  </>;
}

const wrap = { minWidth: 0, overflowWrap: "anywhere" } as const;
function ResumeNote({ loop }: { loop: LoopView }) {
  if (loop.details?.archived) return <span className="kg-t" style={wrap}>{archivedLine(loop.details.archived)}.</span>;
  if (loop.controlState === "superseded") {
    const successor = loop.details?.supersededBy;
    return <span className="kg-t" style={wrap}>Resume is refused for a superseded loop; its successor continues the work{successor ? ` (${successor})` : ""}.</span>;
  }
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
  return <><SetupPanel key={`${threadId}-${generation}-${continueFrom ?? ""}`} threadId={threadId} call={call} handoffCall={handoffCall} onChanged={onChanged} onClose={onClose} onHandoffActiveChange={onHandoffActiveChange} hideStart={hideStart} {...(continueFrom ? { continueFrom } : {})} />
    {!started && <details className="kgs-more"><SetupStyles /><summary>Already have a loop?</summary>
      <AttachPanel key={`attach-${threadId}`} threadId={threadId} call={attach} onChanged={onChanged} />
      <TransferPanel key={`move-${threadId}`} threadId={threadId} call={transfer} onChanged={onChanged} />
    </details>}</>;
}

function PredecessorSentence({ predecessor }: { predecessor: Predecessor }) {
  const nav = useBbNavigate();
  const loop = <>Loop <strong>{nameOf(predecessor)}</strong></>;
  const earlier = predecessor.threadId ? <a href={`#thread-${predecessor.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(predecessor.threadId!); }}>an earlier thread</a> : "an earlier thread";
  return predecessor.via === "declared"
    ? <div>{loop}, on {earlier}, declares this thread as the one its work was handed to. It is {predecessor.controlState} and does not supervise this thread.</div>
    : <div>This thread was forked from {earlier}. {loop} supervises that thread ({predecessor.controlState}), not this one.</div>;
}

function ContinueHere({ threadId, surface, predecessor, onChanged, onClose, onOtherHandoffActiveChange }: { threadId: string; surface: Surface; predecessor?: Predecessor; onChanged(): void; onClose?(): void; onOtherHandoffActiveChange?(active: boolean): void }) {
  const open = useContinuing(threadId);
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
  const name = predecessor ? nameOf(predecessor) : "loop";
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

function useThreadOutcome(threadId: string, loops: LoopView[]) {
  const rpc = useRpc<typeof rpcContract>();
  const call = useCallback((input: Parameters<typeof rpc.call<"newThread">>[1]) => rpc.call("newThread", input), [rpc]);
  const start = useCallback((input: { action: "start"; threadId: string }) => rpc.call("setup", input), [rpc]);
  const { outcome } = useOutcome(threadId, call, JSON.stringify(loops.map(l => [l.configPath, l.managedId, l.controlState, l.checkedAt])));
  const setups = loops.filter(l => l.managedThreadId === threadId && l.managedId && !l.imported && (!l.referenceSource || l.referenceSource === "plugin_setup"));
  const loop = setups.length === 1 ? setups[0] : undefined;
  const control = useCallback((action: "pause" | "stop") => loop
    ? rpc.call("control", { configPath: loop.configPath, action, managedId: loop.managedId, expectedThreadId: threadId })
    : Promise.resolve({ ok: false, message: "Status is not loaded yet." }), [rpc, loop, threadId]);
  return { outcome, start, control, loop };
}

const READY_NOT_STARTED = "looptender: ready, not started";
const KEEPING_GOING = "looptender: keeping this going";

function OutOfDate({ at, failed = false }: { at: number; failed?: boolean }) {
  const text = outOfDateNote(at, failed);
  return text ? <div role="status" aria-live="off" aria-label="Status freshness" className="kg-t" style={{ fontSize: 12 }}>{text}</div> : null;
}

const readAtOf = (loop: LoopView) => Date.parse(loop.details?.readAt ?? "") || 0;

function LoopOutOfDate({ loop, completeAt, failed }: { loop: LoopView; completeAt: number; failed: boolean }) {
  return failed || outOfDateNote(completeAt, false) ? null : <OutOfDate at={readAtOf(loop)} />;
}

function observationAge(loop: LoopView): string {
  const at = Date.parse(loop.details?.readAt ?? "");
  const now = Date.now();
  return `Loop snapshot read: ${Number.isFinite(at) && at > 0 && at <= now ? `${Math.floor((now - at) / 1000)}s ago` : "time unavailable"} (not a disk measurement)`;
}
function loopKey(loop: LoopView) { return JSON.stringify([loop.configPath, loop.managedId ?? null, loop.managedHostId ?? null, loop.managedThreadId ?? null]); }

function referenceName(loop: LoopView, loops: LoopView[], references: Map<string, number>) {
  return loops.filter(l => nameOf(l) === nameOf(loop)).length > 1 ? `${nameOf(loop)} · reference ${references.get(loopKey(loop))}` : nameOf(loop);
}

function IdBeside({ loop, loops }: { loop: LoopView; loops: LoopView[] }) {
  const id = idBeside(loop, loops);
  return id ? <span style={{ opacity: 0.7 }}>{id}</span> : null;
}

function ReferenceDetails({ loop, name }: { loop: LoopView; name: string }) {
  return name === nameOf(loop) ? null : <details><summary {...kg}>Configuration reference</summary><code>{loop.configPath}</code><div>Reference numbers identify rows in this plugin session; they are not loop IDs.</div></details>;
}

function detailLines(l: LoopView, reasons: string[]): string[] {
  const said = (prefix: string, reason: string) => reasons.some(r => r.startsWith(reason)) && prefix;
  const dropped = ["Note: ", "Needs you: ", "Disk: ", "Send record: ", "Unreadable record: ", said("Git progress: ", "Checks failing"), said("Git progress: ", "Check failed"), said("Deadline: ", "Deadline reached"), said("Sends: ", "Send limit reached")];
  return describe(l).slice(1).filter(line => !dropped.some(prefix => prefix && line.startsWith(prefix)));
}

const TECHNICAL = ["Reference", "Last explicit CLI menu publication", "CLI menu publication", "Status read:", "Check evidence:", "Daemon answered:", "Plugin build:", "Last check state:", "Build note:"];

function needsPerson(l: LoopView, line: string): boolean {
  const d = l.details;
  if (line === ARCHIVE_UNREADABLE) return true;
  if (line.startsWith("Current target: ")) return d?.targetConfigured === false;
  if (line.startsWith("Daemon: ")) return l.controlState === "enabled" && !!d?.daemon && d.daemon.checkedBy !== "ticks" && d.schedule?.checkedBy !== "ticks" && !d.schedule?.overdue;
  return false;
}

function splitDetails(l: LoopView, reasons: string[], freshness: string) {
  const every = detailLines(l, reasons);
  const all = every.filter(x => !needsPerson(l, x));
  const command = needsResume(l) && l.details?.deadline?.reached !== true && !isWait(l) && heldSentence(l) ? resumeCommand(l) : undefined;
  return { attention: every.filter(x => needsPerson(l, x)), lines: all.filter(x => !TECHNICAL.some(p => x.startsWith(p))), technical: [freshness, observationAge(l), ...all.filter(x => TECHNICAL.some(p => x.startsWith(p)))], command };
}

function BuildFreshness({ loop }: { loop: LoopView }) {
  const f = freshnessToShow(loop.details);
  if (!f) return null;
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

function Attention({ attention, command, padding = "0 12px 4px" }: { attention: string[]; command?: string; padding?: string }) {
  return attention.length || command ? <ul aria-label="Needs you" className="kg-t" style={{ ...plainList, padding, fontSize: 12, overflowWrap: "anywhere" }}>
    {attention.map((line, i) => <li key={i}>{line}</li>)}
    {command && <li>To resume: Needs you in Looptender Studio, or from a terminal outside BB: <code>{command}</code></li>}
  </ul> : null;
}

const openedDetails = new Set<string>();

const selectable = { userSelect: "text", WebkitUserSelect: "text" } as const;

function LoopDetails({ id, loopId, lines, technical, padding = "0 12px 6px" }: { id: string; loopId: string; lines: string[]; technical: string[]; padding?: string }) {
  const [open, setOpen] = useState(() => openedDetails.has(id));
  const toggled = (next: boolean) => {
    if (next) openedDetails.add(id); else openedDetails.delete(id);
    setOpen(next);
  };
  return <details open={open} onToggle={e => toggled(e.currentTarget.open)} className="kg-t" style={{ padding, fontSize: 12 }}><summary {...kg}>Details</summary>
    <ul aria-label="Details" style={{ ...plainList, overflowWrap: "anywhere" }}>
      <li style={selectable}>Loop ID: <span style={selectable}>{loopId}</span></li>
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

function CardLoop({ loop, loops, name, threadId, starting, refresh, failed, created, showName, freshness, completeAt }: { loop: LoopView; loops: LoopView[]; name: string; threadId: string; starting: boolean; refresh(): void; failed: boolean; created: string | null; showName: boolean; freshness: string; completeAt: number }) {
  const split = splitDetails(loop, reasonLines(loop.controlState, loop.note, loop.details, failed, loop.imported), freshness);
  const told = labelOf(loop, loops);
  return <section aria-label={`Loop ${name}`} style={{ overflowWrap: "anywhere", minWidth: 0 }}>
    {(showName || loop.displayName) && <strong style={{ fontSize: 12 }}>{name}<IdBeside loop={loop} loops={loops} /></strong>}
    <ReferenceDetails loop={loop} name={name} />
    <ContextRow icon="Repeat" label={failed ? "looptender: status unavailable (previous snapshot)" : created ?? cardLabel(loop, starting)}
      title={boundedTitle(describe(loop, told).filter(line => !line.startsWith("Note: ")).join("\n"), 800)} trailing={loop.handoffs > 0 ? `${loop.handoffs} handoffs` : undefined}
      action={<>{!failed && created !== KEEPING_GOING && <><StartChecksButton loop={loop} name={told} threadId={threadId} starting={starting} onDone={refresh} /><ToggleButton loop={loop} name={told} threadId={threadId} onDone={refresh} /></>}</>} />
    {!failed && <ObservedRole loop={loop} />}
    {!failed && <BuildFreshness loop={loop} />}
    <LoopOutOfDate loop={loop} completeAt={completeAt} failed={failed} />
    <Reasons loop={loop} failed={failed} />
    <Attention attention={split.attention} command={split.command} />
    <LoopDetails id={`card:${threadId}:${loopKey(loop)}`} loopId={loop.loop} lines={split.lines} technical={split.technical} />
  </section>;
}

function CardRow({ threadId }: { threadId: string }) {
  const rpc = useRpc<typeof rpcContract>();
  const callAttach = useCallback((input: Parameters<typeof rpc.call<"attachment">>[1]) => rpc.call("attachment", input), [rpc]);
  const { loops, references, warnings, attachable, starting, refresh, failed, loaded, freshness, completeAt } = useLoops(threadId);
  const { outcome, start, control, loop } = useThreadOutcome(threadId, loops);
  const created = outcomeLabel(outcome, loop?.controlState, loop?.supervising);
  const [open, setOpen] = useState(false);
  const [otherHandoffActive, setOtherHandoffActive] = useState(false);
  const lineage = useLineage(threadId, loops.map(l => `${loopKey(l)}:${l.controlState}`).join(","));
  const nav = useBbNavigate();
  const childMoreRef = useRef<HTMLDetailsElement>(null);
  const quiet = loaded && !failed && !loops.length && lineage.child;
  const waitingOnLineage = loaded && !failed && !loops.length && lineage.pending;
  const takeOver = usePredecessor(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child);
  const discovered = useAttachable(threadId, loaded && !failed && !loops.length, `${loops.length}`);
  const attachableLoop = attachable ?? discovered.attachable;
  const openContinue = useContinuing(threadId);
  useEndContinuing(threadId, loaded && loops.length > 0 && !openContinue?.handoffActive);
  if (loaded && !failed && !loops.length && !openContinue?.handoffActive && registeredHere(discovered)) return <div>
    <SetupStyles />
    <FocusStyle />
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    <RegisteredLoops threadId={threadId} recognition={discovered.settled ? discovered.recognition : undefined} attachable={attachableLoop} call={callAttach} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />
  </div>;
  if (quiet) return <div>
    <SetupStyles />
    <NamedUnreadable recognition={discovered.recognition} />
    {lineage.coveredBy && <ContextRow icon="Repeat" label={<>Covered by <a href={`#thread-${lineage.coveredBy.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(lineage.coveredBy!.threadId); }}>{lineage.coveredName}</a></>} title="This thread is covered through its parent thread's loop" />}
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
    {takeOver.predecessor && <ContextRow icon="Repeat" label={`looptender: ${nameOf(takeOver.predecessor)} is on an earlier thread`} title={takeOver.predecessor.via === "declared" ? "A held loop declares this thread as the one its work was handed to" : "This thread was forked from a supervised thread; its loop has not been continued here"} />}
    <NamedUnreadable recognition={discovered.recognition} />
    <ContinueHere threadId={threadId} surface="card" predecessor={takeOver.predecessor} onChanged={refresh} onClose={() => setOtherHandoffActive(false)} onOtherHandoffActiveChange={setOtherHandoffActive} />
  </div>;
  return <div>
    <SetupStyles />
    <FocusStyle />
    {loaded && (failed || loops.length > 0) && <OutOfDate at={completeAt} failed={failed} />}
    {failed && <StatusWarning refresh={refresh} />}
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    {loaded && !failed && <NewThreadOutcome threadId={threadId} outcome={outcome} name={loop && loop.loop === outcome.loop ? nameOf(loop) : undefined} controlState={loop?.controlState} supervising={loop?.supervising} start={start} control={control} onChanged={refresh} showLabel={false} />}
    {loaded && !failed && !loops.length && <RegisteredNotice threadId={threadId} recognition={discovered.settled ? discovered.recognition : undefined} attachable={attachableLoop} call={callAttach} recheck={discovered.recheck} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />}
    {!loaded ? <ContextRow icon="Repeat" label="looptender: checking status" /> : !loops.length ? <ContextRow icon="Repeat" label="looptender" action={!failed && <button type="button" className="kgs-chip" {...kg} style={buttonStyle} onClick={() => setOpen(!open)} aria-expanded={open}>Add to Looptender</button>} /> : loops.map(l => <CardLoop key={loopKey(l)} freshness={freshness} completeAt={completeAt} loop={l} loops={loops} name={referenceName(l, loops, references)} threadId={threadId} starting={!!starting?.has(loopKey(l))} refresh={refresh} failed={failed} created={l === loop ? created : null} showName={loops.length > 1} />)}
    {!failed && loops.some(l => l.managedId) && <button type="button" className="kgs-chip" {...kg} style={buttonStyle} onClick={() => setOpen(!open)} aria-expanded={open}>{loops.length > 1 ? "Thread setup" : "Setup"}</button>}
    {open && <div hidden={failed}><ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={() => setOpen(false)} hideStart={created === READY_NOT_STARTED} /></div>}
  </div>;
}

function summaryTitle(loops: LoopView[], starting?: Map<string, StartingEntry>): string {
  return boundedTitle(loops.map(l => [label(l, !!starting?.has(loopKey(l))), ...reasonLines(l.controlState, null, l.details, false, l.imported)].join("\n")).join("\n\n"), 600);
}

const CHIP_BUILD_DIFFERS_STATES = new Set(["looptender: enabled", "looptender: paused", "looptender: awaiting user"]);
function showBuildDiffersOnChip(loop: LoopView, base: string): boolean {
  if (!CHIP_BUILD_DIFFERS_STATES.has(base)) return false;
  const daemonState = loop.details?.daemon?.state;
  return !daemonState || daemonState === "responsive";
}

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
  const discovered = useAttachable(threadId, noLoop, `${loops.length}`);
  const registered = noLoop && registeredHere(discovered) ? registeredChip(discovered.settled ? discovered.recognition : undefined) : undefined;
  if (registered) return <><FocusStyle />
    <button type="button" data-kg="chip" onClick={onToggle} aria-expanded={isExpanded} title={registered.title} style={chipButtonStyle}>
      <span style={chipTextStyle}>{registered.text}</span>
    </button></>;
  if (noLoop && (lineage.pending || takeOver.pending)) return null;
  const childText = noLoop && lineage.child ? (lineage.coveredBy ? `Covered by ${lineage.coveredName}` : "looptender") : undefined;
  const continueText = noLoop && takeOver.predecessor ? `looptender: continue ${nameOf(takeOver.predecessor)} here` : undefined;
  const text = failed ? "looptender: status unavailable" : !loaded ? "looptender: checking status" : loops.length > 1 ? `looptender: ${loops.length} matching loops` : created ?? (only ? chipLabel(only, !!starting?.has(loopKey(only))) : childText ?? continueText ?? "Add to Looptender");
  const baseTitle = failed ? "Status could not be refreshed. Open details to retry." : loops.length ? summaryTitle(loops, starting) : childText ? "This thread is a child; setup is in the details" : takeOver.predecessor ? (takeOver.predecessor.via === "declared" ? `Loop ${nameOf(takeOver.predecessor)} (${takeOver.predecessor.controlState}) declares this thread as the one its work was handed to. Open to continue it here.` : `Loop ${nameOf(takeOver.predecessor)} supervises the thread this one was forked from (${takeOver.predecessor.controlState}). Open to continue it here.`) : "Set up a loop for this thread";
  const chipTitle = `${boundedTitle(baseTitle, 480)}\n\n${freshness}`;
  return <><FocusStyle />
    <button type="button" data-kg="chip" onClick={onToggle} aria-expanded={isExpanded} title={chipTitle}
      style={chipButtonStyle}>
      <span style={chipTextStyle}>{text}</span>
    </button>
    {compactFreshness && <span role="status" aria-live="off" aria-label={`Status freshness: ${freshness}`} title={freshness} className="kg-t" style={{ fontSize: 12, marginLeft: 8, opacity: 0.78, overflowWrap: "anywhere" }}>{compactFreshness}</span>}
    {loops.filter(l => isCheckFailing(l.controlState, l.details, l.imported)).map(l => {
      const prefix = loops.length > 1 ? `${labelOf(l, loops)} · ` : "";
      const chip = checkFailureChip(l.controlState, l.details, failed, l.imported);
      if (!chip) return null;
      const fullSummary = `${prefix}${checkFailureSummary(l.details, failed)}`;
      const fullLine = `${prefix}${checkFailureLine(l.details, failed)}`;
      return <span key={`fail-${loopKey(l)}`} role="status" aria-label={fullSummary} title={boundedTitle(fullLine, 400)} className="kg-t" style={{ display: "inline-flex", alignItems: "center", fontSize: 12, marginLeft: 8, padding: "1px 7px", borderRadius: 999, border: "1px solid rgba(180, 83, 9, 0.55)", overflowWrap: "anywhere" }}>{prefix}{chip}</span>;
    })}
    {loops.filter(l => l.details?.disk).map(l => {
      const prefix = loops.length > 1 ? `${labelOf(l, loops)} · ` : "";
      const fullSummary = `${prefix}${diskSummary(l.details, failed)}`;
      const fullLine = `${prefix}${diskLine(l.details!, failed)}`;
      return <span key={`disk-${loopKey(l)}`} role="status" aria-label={fullSummary} title={boundedTitle(fullLine, 400)} className="kg-t" style={{ display: "inline-flex", alignItems: "center", fontSize: 12, marginLeft: 8, padding: "1px 7px", borderRadius: 999, border: "1px solid rgba(128, 128, 128, 0.35)", overflowWrap: "anywhere" }}>{prefix}{diskChip(l.details, failed)}</span>;
    })}
    </>;
}


function BannerDetails({ threadId, isExpanded, onToggle }: { threadId: string; isExpanded: boolean; onToggle(): void }) {
  const rpc = useRpc<typeof rpcContract>();
  const callAttach = useCallback((input: Parameters<typeof rpc.call<"attachment">>[1]) => rpc.call("attachment", input), [rpc]);
  const { loops, references, warnings, attachable, starting, refresh, failed, loaded, freshness, completeAt } = useLoops(threadId);
  const { outcome, start, control, loop } = useThreadOutcome(threadId, loops);
  const created = outcomeLabel(outcome, loop?.controlState, loop?.supervising);
  const lineage = useLineage(threadId, loops.map(l => `${loopKey(l)}:${l.controlState}`).join(","));
  const nav = useBbNavigate();
  const takeOver = usePredecessor(threadId, loaded && !failed && !loops.length && !lineage.pending && !lineage.child);
  const discovered = useAttachable(threadId, loaded && !failed && !loops.length, `${loops.length}`);
  const attachableLoop = attachable ?? discovered.attachable;
  const [handoffActive, setHandoffActive] = useState(false);
  const [otherHandoffActive, setOtherHandoffActive] = useState(false);
  const openContinue = useContinuing(threadId);
  useEndContinuing(threadId, loaded && loops.length > 0 && !openContinue?.handoffActive);
  if (!isExpanded) return null;
  if (loaded && !failed && !loops.length && !openContinue?.handoffActive && !otherHandoffActive && registeredHere(discovered)) return <div className="kg-banner-body">
    <FocusStyle />
    <SetupStyles />
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    <RegisteredLoops threadId={threadId} recognition={discovered.settled ? discovered.recognition : undefined} attachable={attachableLoop} call={callAttach} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />
  </div>;
  const childNoLoop = loaded && !failed && !loops.length && lineage.child;
  if (loaded && !failed && !loops.length && !openContinue && !otherHandoffActive && (lineage.pending || takeOver.pending)) return null;
  if (loaded && !failed && ((!loops.length && (takeOver.predecessor || openContinue)) || openContinue?.handoffActive || otherHandoffActive)) return <div className="kg-banner-body">
    <FocusStyle />
    <SetupStyles />
    <NamedUnreadable recognition={discovered.recognition} />
    <ContinueHere threadId={threadId} surface="banner" predecessor={takeOver.predecessor} onChanged={refresh} onClose={() => { setOtherHandoffActive(false); onToggle(); }} onOtherHandoffActiveChange={setOtherHandoffActive} />
  </div>;
  if (childNoLoop) return <div className="kg-banner-body">
    <SetupStyles />
    <NamedUnreadable recognition={discovered.recognition} />
    {lineage.coveredBy && <div style={{ padding: "4px 12px", fontSize: 12 }}>Covered by <a href={`#thread-${lineage.coveredBy.threadId}`} onClick={e => { e.preventDefault(); nav.toThread(lineage.coveredBy!.threadId); }}>{lineage.coveredName}</a>, a loop on a parent thread.</div>}
    <details className="kgs-more"><summary>Set up a loop for this thread anyway</summary>
      <ThreadSetup key={threadId} threadId={threadId} onChanged={refresh} onClose={onToggle} hideStart={false} />
    </details>
  </div>;
  return <div className="kg-banner-body">
    <FocusStyle />
    <SetupStyles />
    {loaded && (failed || loops.length > 0) && <OutOfDate at={completeAt} failed={failed} />}
    {failed && <StatusWarning refresh={refresh} />}
    {warnings.length > 0 && <StaleConfigNotice warnings={warnings} />}
    {loaded && !failed && <NewThreadOutcome threadId={threadId} outcome={outcome} name={loop && loop.loop === outcome.loop ? nameOf(loop) : undefined} controlState={loop?.controlState} supervising={loop?.supervising} start={start} control={control} onChanged={refresh} showLabel={false} />}
    {loaded && !failed && !loops.length && <RegisteredNotice threadId={threadId} recognition={discovered.settled ? discovered.recognition : undefined} attachable={attachableLoop} call={callAttach} recheck={discovered.recheck} onAttached={() => { attachableCache.delete(threadId); refresh(); }} />}
    {loops.map(l => {
      const name = referenceName(l, loops, references);
      const isStarting = !!starting?.has(loopKey(l));
      const reasons = reasonLines(l.controlState, l.note, l.details, failed, l.imported);
      const split = splitDetails(l, reasons, freshness);
      return <section key={loopKey(l)} aria-label={`Loop ${name}`} style={{ display: "grid", gap: 8, padding: "4px 12px 8px", fontSize: 12, overflowWrap: "anywhere", minWidth: 0 }}>
        <div className="kg-t" style={{ minWidth: 0, opacity: 0.9 }}>
          {failed && <div>Previous snapshot</div>}
          <div><strong>Loop {name}</strong><IdBeside loop={l} loops={loops} />{loops.length > 1 || failed ? <>: {l === loop ? created ?? label(l, isStarting) : label(l, isStarting)}</> : null}</div>
          {!failed && observedRoleLabel(l.details) && <div>{observedRoleLabel(l.details)}</div>}
          <LoopOutOfDate loop={l} completeAt={completeAt} failed={failed} />
          <ReferenceDetails loop={l} name={name} />
          <BuildFreshness loop={l} />
          {reasons.length > 0 && <ul aria-label="Why" style={{ ...plainList, paddingTop: 4 }}>{reasons.map((line, i) => <li key={i}>{line}</li>)}</ul>}
          <Attention attention={split.attention} command={split.command} padding="4px 0 0" />
        </div>
        {!failed && !(l === loop && created === KEEPING_GOING) && <div className="kg-actions" style={actionsStyle}><StartChecksButton loop={l} name={labelOf(l, loops)} threadId={threadId} starting={isStarting} onDone={refresh} /><ToggleButton loop={l} name={labelOf(l, loops)} threadId={threadId} onDone={refresh} /></div>}
        <LoopDetails id={`banner:${threadId}:${loopKey(l)}`} loopId={l.loop} lines={split.lines} technical={split.technical} padding="0" />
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
  app.composer.customize({
    id: "keepgoing-new-thread",
    scopes: ["new-thread"],
    actions: [{ id: "keep-going", component: ComposerSwitch }],
    banners: [{ id: "keep-going", chrome: "bare", component: ComposerBanner }],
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
    useVisible: () => {
      const kind = useContextKind();
      return kind === "banner";
    },
  });
});
