import type { AttachableLoop } from "./attach-contract.ts";

export type StatusSnapshot<T> = {
  loops: T[]; at: number; attempted: boolean; inflight: boolean; failed: boolean;
  references: Map<string, number>;
  warnings: string[];
  attachable?: AttachableLoop;
};
type Result<T> = { loops: T[]; errors: string[]; warnings?: string[]; attachable?: AttachableLoop };
type Entry<T> = { value: StatusSnapshot<T>; users: number; generation: number; pending: boolean; trailing: boolean; cancelTimeout?: () => void; load?: () => Promise<Result<T>> };
export function createStatusCache<T>(key: (value: T) => string, changed: (id: string, loops: T[], failed: boolean) => void = () => {}, timeoutMs = 12_000) {
  const entries = new Map<string, Entry<T>>();
  const listeners = new Set<() => void>();
  const notify = () => { for (const listener of listeners) listener(); };
  const get = (id: string) => {
    let e = entries.get(id);
    if (!e) { e = { value: { loops: [], at: 0, attempted: false, inflight: false, failed: false, references: new Map(), warnings: [] }, users: 0, generation: 0, pending: false, trailing: false }; entries.set(id, e); }
    return e;
  };
  function start(id: string, e: Entry<T>, followup: boolean) {
    if (!e.load || !e.users || e.pending) return;
    const generation = e.generation;
    e.pending = true; e.trailing = false;
    e.value = { ...e.value, inflight: true }; notify();
    let timedOut = false;
    const timeout = setTimeout(() => {
      timedOut = true;
      if (!e.users || generation !== e.generation) return;
      e.value = { ...e.value, attempted: true, failed: true, attachable: undefined }; changed(id, [], true); notify();
    }, timeoutMs);
    e.cancelTimeout = () => clearTimeout(timeout);
    const skipped = Symbol();
    Promise.resolve().then<Result<T> | typeof skipped>(() => {
      if (!e.users || generation !== e.generation || !e.load) return skipped;
      return e.load();
    }).then(result => {
      if (result === skipped || timedOut || !e.users || generation !== e.generation) return;
      const counts = new Map<string, number>();
      for (const row of result.loops) counts.set(key(row), (counts.get(key(row)) ?? 0) + 1);
      const duplicate = [...counts.values()].some(count => count > 1);
      const admitted = result.loops.filter(row => counts.get(key(row)) === 1);
      const failed = result.errors.length > 0 || duplicate;
      const rows = new Map<string, T>(failed ? e.value.loops.map(x => [key(x), x]) : []);
      for (const row of admitted) rows.set(key(row), row);
      const references = new Map(e.value.references);
      for (const row of rows.values()) if (!references.has(key(row))) references.set(key(row), references.size + 1);
      const warnings = result.warnings ?? [];
      const attachable = !failed && rows.size === 0 ? result.attachable : undefined;
      e.value = { ...e.value, loops: [...rows.values()], at: failed ? e.value.at : Date.now(), attempted: true, failed, references, warnings, attachable };
      changed(id, admitted, failed);
    }, () => {
      if (!e.users || generation !== e.generation) return;
      e.value = { ...e.value, attempted: true, failed: true, attachable: undefined }; changed(id, [], true);
    }).finally(() => {
      clearTimeout(timeout); e.pending = false;
      e.value = { ...e.value, inflight: false };
      const again = e.trailing && e.users > 0 && !followup;
      e.trailing = false;
      if (!e.users) { e.load = undefined; entries.delete(id); }
      notify();
      if (again) start(id, e, true);
    });
  }
  return {
    snapshot: (id: string) => entries.get(id)?.value,
    subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    attach(id: string, load: () => Promise<Result<T>>) {
      const e = get(id); e.users++; e.load = load;
      if (e.users === 1 && e.pending) { e.generation++; e.trailing = true; e.value = { ...e.value, attempted: true, failed: true }; }
      return () => {
        e.users--;
        if (!e.users) { e.generation++; e.trailing = false; e.cancelTimeout?.(); e.load = undefined; if (!e.pending) entries.delete(id); }
      };
    },
    refresh(id: string, force = false) {
      const e = entries.get(id); if (!e || !e.users) return;
      if (e.pending) { if (force) { e.generation++; e.trailing = true; e.value = { ...e.value, failed: true }; notify(); } return; }
      if (!force && e.value.attempted && !e.value.failed && Date.now() - e.value.at < 25_000) return;
      start(id, e, false);
    },
  };
}

export function watchStatusReturn(refresh: () => void, win: Window, doc: Document) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const returned = () => {
    if (doc.visibilityState === "hidden" || timer !== undefined) return;
    timer = setTimeout(() => { timer = undefined; refresh(); }, 250);
  };
  win.addEventListener("focus", returned); win.addEventListener("pageshow", returned); doc.addEventListener("visibilitychange", returned);
  return () => { clearTimeout(timer); win.removeEventListener("focus", returned); win.removeEventListener("pageshow", returned); doc.removeEventListener("visibilitychange", returned); };
}
export function statusAge(at: number, failed: boolean, inflight: boolean, now = Date.now()): string {
  const age = at > 0 && now >= at ? `${Math.floor((now - at) / 1000)}s ago` : "unavailable";
  return `Status: ${failed ? "refresh failed or incomplete" : at && now - at > 25_000 ? "stale snapshot" : at ? "cached snapshot" : "not yet read"}${inflight ? "; refreshing" : ""} · last complete read ${age}`;
}

export function outOfDateNote(at: number, failed: boolean, now = Date.now()): string {
  if (failed && at === 0) return "";
  if (!(at > 0) || now < at) return "This may be out of date: the time of the last update is unknown.";
  const seconds = Math.floor((now - at) / 1000);
  if (!failed && seconds <= 90) return "";
  const age = seconds < 60 ? `${seconds} s` : seconds < 3600 ? `${Math.floor(seconds / 60)} min` : seconds < 86400 ? `${Math.floor(seconds / 3600)} h` : `${Math.floor(seconds / 86400)} d`;
  return `This may be out of date: last updated ${age} ago.`;
}

export function compactStatusFreshness(at: number, failed: boolean, inflight: boolean, now = Date.now()): string {
  const age = at > 0 && now >= at ? `${Math.floor((now - at) / 1000)}s` : "";
  if (failed) {
    return [age ? `Refresh failed (${age} old)` : "Refresh failed", inflight ? "refreshing" : ""].filter(Boolean).join(" · ");
  }
  if (!at) return inflight ? "Refreshing" : "Not yet read";
  if (now < at) return inflight ? "Freshness unavailable · refreshing" : "Freshness unavailable";
  if (now - at > 25_000) return inflight ? `Stale (${age}) · refreshing` : `Stale (${age})`;
  return inflight ? "Refreshing" : "";
}
