import { createHash } from "node:crypto";
import { lstat, open, readFile, realpath } from "node:fs/promises";
import { dirname, isAbsolute, join, relative } from "node:path";
import { z } from "zod";
import { attachHostInput, attachHostResult, registryEntry, type RecognizedLoop, type UnreadableLoop } from "./attach-contract.ts";
import { execute, type Execute } from "./setup-host.ts";
import { checkSchema } from "./status-details.ts";

const listing = z.object({ schemaVersion: z.literal(1), operation: z.literal("list"), entries: z.array(registryEntry).max(128) });
const agent = z.object({ adapter: z.literal("bb"), bbThread: z.string(), provider: z.string() });
const status = z.object({
  loop: z.string(), stateDir: z.string(), target: z.literal("primary"), primaryAgent: agent, targetAgent: agent,
  targetConfigured: z.boolean().optional(), redundancy: z.unknown().optional(), routes: z.unknown().optional(),
  controlState: z.string(),
  control: z.object({ ownership: z.object({ threadId: z.string(), generation: z.number().int().positive().safe() }), bbTarget: z.string().optional(), pendingTransfer: z.unknown().optional(), supersededBy: z.unknown().optional() }),
  state: z.object({ failedChecks: z.number().int().nonnegative().optional(), lastCheck: checkSchema.optional() }),
  daemon: z.object({ state: z.string() }).optional(),
  naming: z.unknown().optional(),
  archived: z.unknown().optional(),
});
function displayNameOf(naming: unknown, slug: string): string | undefined {
  const n = typeof naming === "object" && naming !== null ? Reflect.get(naming, "displayName") : undefined;
  if (typeof n !== "string") return undefined;
  const clean = n.replace(/\s+/g, " ").trim().slice(0, 120);
  return clean && clean !== slug ? clean : undefined;
}
const clientStatus = z.object({ schemaVersion: z.literal(1), registrationId: registryEntry.shape.id, outcome: z.literal("available"), issues: z.array(z.string()).length(0), snapshot: z.object({ loop: z.string(), target: z.object({ alias: z.literal("primary"), adapter: z.literal("bb"), bbThread: z.string() }) }) });
const recognitionStatus = z.object({
  registrationId: z.string(),
  snapshot: z.object({
    loop: z.string(), controlState: z.string().optional(),
    target: z.object({ adapter: z.string(), bbThread: z.string().optional() }).passthrough().optional(),
    archived: z.unknown().optional(), naming: z.unknown().optional(),
  }).passthrough().optional(),
}).passthrough();
const fallbackStatus = z.object({
  loop: z.string(), controlState: z.string().optional(),
  primaryAgent: z.object({ bbThread: z.string().optional() }).passthrough().optional(),
  targetAgent: z.object({ bbThread: z.string().optional() }).passthrough().optional(),
  control: z.object({
    bbTarget: z.string().optional(),
    ownership: z.object({ threadId: z.string().optional() }).passthrough().optional(),
    pendingTransfer: z.object({ from: z.string().optional(), to: z.string().optional() }).passthrough().optional(),
  }).passthrough().optional(),
  archived: z.unknown().optional(), naming: z.unknown().optional(),
}).passthrough();
const controlRecord = z.object({
  enabled: z.boolean(), paused: z.boolean().optional(), stop: z.boolean().optional(), awaitingUser: z.boolean().optional(), completed: z.boolean().optional(), supersededBy: z.string().optional(), bbTarget: z.string().optional(),
  ownership: z.object({ threadId: z.string().optional() }).passthrough().optional(),
  pendingTransfer: z.object({ from: z.string().optional(), to: z.string().optional() }).passthrough().optional(),
}).passthrough();
function recordedState(c: z.infer<typeof controlRecord>): UnreadableLoop["state"] | undefined {
  if (c.supersededBy || (c.completed && !c.enabled)) return undefined;
  if (!c.enabled) return "disabled";
  return c.completed ? "completed" : c.stop ? "stopped" : c.awaitingUser ? "awaiting" : c.paused ? "paused" : "enabled";
}
async function missing(path: string) {
  try { await lstat(path); return false; } catch (e) { return (e as NodeJS.ErrnoException).code === "ENOENT"; }
}
async function unreadableEntry(entry: z.infer<typeof registryEntry>, threadId: string): Promise<UnreadableLoop> {
  if (await missing(entry.configPath) && await missing(entry.stateDir)) return { registryId: entry.id, kind: "missing" };
  try {
    const path = join(entry.stateDir, "control.json");
    const info = await lstat(path);
    if (info.isFile() && info.size <= 1 << 20) {
      const c = controlRecord.parse(JSON.parse(await readFile(path, "utf8")));
      const threads = [c.bbTarget, c.ownership?.threadId, c.pendingTransfer?.from, c.pendingTransfer?.to];
      const state = recordedState(c);
      if (state && threads.includes(threadId)) return { registryId: entry.id, kind: "named", loop: entry.loop, state };
    }
  } catch { return { registryId: entry.id, kind: "unknown" }; }
  return { registryId: entry.id, kind: "unknown" };
}
const bad = () => new Error("Registered loop identity or state could not be verified. Inspect the selected registration on its host; nothing was started or resumed.");
function within(root: string, path: string) { const r = relative(root, path); return r === "" || (!r.startsWith("..") && !isAbsolute(r)); }
async function privatePath(path: string, project: string, file: boolean) {
  if (!isAbsolute(path)) throw bad();
  const info = await lstat(path);
  if (info.isSymbolicLink() || (file ? !info.isFile() || info.size > 1 << 20 : !info.isDirectory())) throw bad();
  const resolved = await realpath(path);
  if (within(project, resolved)) throw bad();
  for (let p = file ? dirname(resolved) : resolved; ; p = dirname(p)) {
    try { await lstat(join(p, ".git")); throw bad(); } catch (e) { if ((e as NodeJS.ErrnoException).code !== "ENOENT") throw e; }
    if (dirname(p) === p) break;
  }
  return resolved;
}
async function digest(path: string) {
  const info = await lstat(path);
  if (!info.isFile() || info.size > 1 << 20) throw bad();
  const file = await open(path, "r");
  try {
    const data = Buffer.alloc((1 << 20) + 1);
    let size = 0;
    while (size < data.length) {
      const { bytesRead } = await file.read(data, size, data.length - size, null);
      if (!bytesRead) break;
      size += bytesRead;
    }
    if (size > 1 << 20) throw bad();
    return createHash("sha256").update(data.subarray(0, size)).digest("hex");
  } finally { await file.close(); }
}
export async function attachmentOnHost(raw: z.infer<typeof attachHostInput>, signal?: AbortSignal, run: Execute = execute): Promise<z.infer<typeof attachHostResult>> {
  const { bin, target, registryId, matchThread, excludeConfigPaths } = attachHostInput.parse(raw);
  const list = async () => {
    const r = await run(bin, ["registry", "list", "--private", "--json"], "", target.threadId, signal);
    if (r.code !== 0) throw bad();
    const parsed = listing.parse(r.data);
    if (new Set(parsed.entries.map(e => e.id)).size !== parsed.entries.length || new Set(parsed.entries.map(e => e.configPath)).size !== parsed.entries.length) throw bad();
    return parsed.entries;
  };
  const matches = (a: z.infer<typeof agent>) => a.bbThread === target.threadId && a.provider === target.provider;
  if (matchThread && !registryId) {
    const incomplete = { recognition: { recognized: [], complete: false } };
    let entries: z.infer<typeof registryEntry>[];
    try { entries = await list(); } catch { return incomplete; }
    if (signal?.aborted) return incomplete;
    const hits: { entry: z.infer<typeof registryEntry>; controlState?: string; displayName?: string }[] = [];
    const unreadable: UnreadableLoop[] = [];
    const threadsOf = async (entry: z.infer<typeof registryEntry>): Promise<{ named: boolean; archived: boolean; controlState?: string; displayName?: string } | null> => {
      try {
        const r = await run(bin, ["status", "--json", "-c", entry.configPath], "", target.threadId, signal);
        const p = fallbackStatus.safeParse(r.data);
        if (!p.success || p.data.loop !== entry.loop) return null;
        const d = p.data, c = d.control ?? {};
        const threads = [d.primaryAgent?.bbThread, d.targetAgent?.bbThread, c.bbTarget, c.ownership?.threadId, c.pendingTransfer?.from, c.pendingTransfer?.to];
        const dn = displayNameOf(d.naming, entry.loop);
        return { named: threads.includes(target.threadId), archived: d.archived !== undefined && d.archived !== null, ...(d.controlState ? { controlState: d.controlState.slice(0, 64) } : {}), ...(dn ? { displayName: dn } : {}) };
      } catch { return null; }
    };
    let cursor = 0;
    const worker = async () => {
      while (!signal?.aborted) {
        const entry = entries[cursor++];
        if (!entry) return;
        try {
          const client = await run(bin, ["client", "status", "--id", entry.id, "--offline", "--json"], "", target.threadId, signal);
          const parsed = recognitionStatus.safeParse(client.data);
          if (!parsed.success || parsed.data.registrationId !== entry.id || !parsed.data.snapshot || parsed.data.snapshot.loop !== entry.loop) {
            const seen = await threadsOf(entry);
            if (!seen) unreadable.push(await unreadableEntry(entry, target.threadId));
            else if (seen.named && !seen.archived) hits.push({ entry, ...(seen.controlState ? { controlState: seen.controlState } : {}), ...(seen.displayName ? { displayName: seen.displayName } : {}) });
            continue;
          }
          const snap = parsed.data.snapshot;
          if (snap.target?.adapter !== "bb" || snap.target.bbThread !== target.threadId || snap.archived) continue;
          const dn = displayNameOf(snap.naming, entry.loop);
          hits.push({ entry, ...(snap.controlState ? { controlState: snap.controlState.slice(0, 64) } : {}), ...(dn ? { displayName: dn } : {}) });
        } catch { unreadable.push(await unreadableEntry(entry, target.threadId)); }
      }
    };
    await Promise.all(Array.from({ length: Math.min(4, entries.length) }, worker));
    if (signal?.aborted) return incomplete;
    const excluded = new Set(excludeConfigPaths ?? []);
    const shown = hits.filter(h => !excluded.has(h.entry.configPath)).slice(0, 16);
    let fromStatus: { controlState?: string; displayName?: string } = {};
    const eligibility = async (entry: z.infer<typeof registryEntry>): Promise<RecognizedLoop["reason"] | null> => {
      fromStatus = {};
      try {
        const project = await realpath(target.project);
        try { await privatePath(entry.configPath, project, true); await privatePath(entry.stateDir, project, false); } catch { return "location"; }
        const stateDir = await realpath(entry.stateDir);
        const result = await run(bin, ["status", "--json", "-c", entry.configPath], "", target.threadId, signal);
        if (result.code !== 0) return "unverified";
        const parsed = status.safeParse(result.data);
        if (!parsed.success) {
          const loose = z.object({ redundancy: z.unknown().optional(), routes: z.unknown().optional(), target: z.string().optional() }).passthrough().safeParse(result.data);
          return loose.success && (loose.data.redundancy !== undefined || loose.data.routes !== undefined || (loose.data.target !== undefined && loose.data.target !== "primary")) ? "fallbacks" : "unverified";
        }
        const s = parsed.data;
        if (s.loop !== entry.loop || await realpath(s.stateDir) !== stateDir || s.targetConfigured === false) return "unverified";
        const dn = displayNameOf(s.naming, entry.loop);
        fromStatus = { ...(s.controlState ? { controlState: s.controlState.slice(0, 64) } : {}), ...(dn ? { displayName: dn } : {}) };
        if (s.redundancy !== undefined || s.routes !== undefined) return "fallbacks";
        if (s.control.pendingTransfer !== undefined) return "transfer";
        if (!matches(s.primaryAgent) || !matches(s.targetAgent)) return "provider";
        if ((s.control.bbTarget !== undefined && s.control.bbTarget !== target.threadId) || s.control.ownership.threadId !== target.threadId) return "owner";
        if (s.archived !== undefined || s.controlState === "superseded" || s.control.supersededBy !== undefined) return "unverified";
        return null;
      } catch { return "unverified"; }
    };
    const recognized: RecognizedLoop[] = [];
    let matched: z.infer<typeof attachHostResult>["matched"];
    for (const h of shown) {
      fromStatus = {};
      const reason = hits.length > 1 ? "several" : await eligibility(h.entry);
      const displayName = fromStatus.displayName ?? h.displayName, controlState = fromStatus.controlState ?? h.controlState;
      const base = { registryId: h.entry.id, loop: h.entry.loop, ...(displayName ? { displayName } : {}), ...(controlState ? { controlState } : {}) };
      recognized.push(reason ? { ...base, attachable: false, reason } : { ...base, attachable: true });
      if (!reason) matched = base;
    }
    if (signal?.aborted) return incomplete;
    return { ...(matched ? { matched } : {}), recognition: { recognized, complete: unreadable.length === 0, ...(unreadable.length ? { unreadable } : {}) } };
  }
  const entries = await list();
  if (!registryId) {
    const named: { registryId: string; loop: string; displayName?: string; unreadable?: true }[] = entries.map(e => ({ registryId: e.id, loop: e.loop }));
    let next = 0;
    const nameWorker = async () => {
      while (!signal?.aborted) {
        const at = next++, entry = entries[at];
        if (!entry) return;
        try {
          const client = await run(bin, ["client", "status", "--id", entry.id, "--offline", "--json"], "", target.threadId, signal);
          const parsed = recognitionStatus.safeParse(client.data);
          if (!parsed.success || parsed.data.registrationId !== entry.id || parsed.data.snapshot?.loop !== entry.loop) { named[at] = { ...named[at]!, unreadable: true }; continue; }
          const dn = displayNameOf(parsed.data.snapshot.naming, entry.loop);
          if (dn) named[at] = { ...named[at]!, displayName: dn };
        } catch { named[at] = { ...named[at]!, unreadable: true }; }
      }
    };
    await Promise.all(Array.from({ length: Math.min(4, entries.length) }, nameWorker));
    return { candidates: named };
  }
  const entry = entries.find(e => e.id === registryId);
  if (!entry) throw bad();
  const project = await realpath(target.project);
  await privatePath(entry.configPath, project, true);
  const stateDir = await privatePath(entry.stateDir, project, false);
  const before = await digest(entry.configPath);
  const client = await run(bin, ["client", "status", "--id", registryId, "--offline", "--json"], "", target.threadId, signal);
  const c = clientStatus.parse(client.data);
  if (client.code !== 0 || c.registrationId !== registryId || c.snapshot.loop !== entry.loop || c.snapshot.target.bbThread !== target.threadId) throw bad();
  const result = await run(bin, ["status", "--json", "-c", entry.configPath], "", target.threadId, signal);
  const s = status.parse(result.data);
  if (result.code !== 0 || s.loop !== entry.loop || await realpath(s.stateDir) !== stateDir || !matches(s.primaryAgent) || !matches(s.targetAgent) || s.targetConfigured === false || s.redundancy !== undefined || s.routes !== undefined || s.control.pendingTransfer !== undefined || (s.control.bbTarget !== undefined && s.control.bbTarget !== target.threadId) || s.control.ownership.threadId !== target.threadId) throw bad();
  const fresh = (await list()).find(e => e.id === registryId);
  if (JSON.stringify(fresh) !== JSON.stringify(entry) || await digest(entry.configPath) !== before || signal?.aborted) throw bad();
  return { snapshot: { entry, digest: before, generation: s.control.ownership.generation, state: { controlState: s.controlState, daemonState: s.daemon?.state ?? "unavailable", failedChecks: s.state.failedChecks ?? 0, lastCheck: s.state.lastCheck ?? null } } };
}
