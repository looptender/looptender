import { z } from "zod";
import { recordSchema, targetSchema } from "./setup-contract.ts";
import { checkSchema } from "./status-details.ts";
const registryId = z.string().regex(/^loop_[0-9a-f]{32}$/);
export const attachInput = z.object({
  action: z.enum(["list", "preview", "attach", "inspect"]), threadId: z.string().min(1).max(200),
  registryId: registryId.optional(), ticket: z.string().max(200).optional(),
}).strict();
export const attachmentState = z.object({
  controlState: z.string(), daemonState: z.string(), failedChecks: z.number().int().nonnegative(),
  lastCheck: checkSchema.nullable(),
});
export type AttachmentState = z.infer<typeof attachmentState>;
export function attachmentEvidence(s: AttachmentState): string {
  const prefix = `Controls: ${s.controlState}. Daemon: ${s.daemonState} (response only). `;
  if (s.failedChecks > 0 || s.lastCheck?.outcome === "failed" || s.lastCheck?.outcome === "error") return prefix + "Checks are failing; operational supervision is not established. Inspect host diagnostics.";
  if (!s.lastCheck) return prefix + "No check is recorded; operational supervision is not established.";
  return prefix + `Last recorded check: ${s.lastCheck.action}, ${s.lastCheck.outcome}${s.lastCheck.dryRun ? " (dry run)" : ""}. This snapshot does not certify current supervision or provider health.`;
}
export const attachResult = z.object({
  ok: z.boolean(), message: z.string(), attached: z.boolean().optional(), ticket: z.string().optional(),
  candidates: z.array(z.object({ registryId, loop: z.string(), displayName: z.string().max(120).optional(), unreadable: z.literal(true).optional() })).max(128).optional(),
  record: recordSchema.optional(), state: attachmentState.optional(),
});
export type AttachResult = z.infer<typeof attachResult>;
export const registryEntry = z.object({ id: registryId, loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/), configPath: z.string().min(1).max(4096), stateDir: z.string().min(1).max(4096) });
export const attachSnapshot = z.object({
  entry: registryEntry, digest: z.string().regex(/^[0-9a-f]{64}$/),
  generation: z.number().int().positive().safe(), state: attachmentState,
});
export type AttachSnapshot = z.infer<typeof attachSnapshot>;
export const attachableLoopSchema = z.object({
  registryId,
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(120).optional(),
  controlState: z.string().max(64).optional(),
});
export type AttachableLoop = z.infer<typeof attachableLoopSchema>;
export const notAttachableReasons = ["several", "fallbacks", "owner", "transfer", "location", "provider", "unverified"] as const;
export const recognizedLoopSchema = z.object({
  registryId,
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(120).optional(),
  controlState: z.string().max(64).optional(),
  attachable: z.boolean(),
  reason: z.enum(notAttachableReasons).optional(),
});
export type RecognizedLoop = z.infer<typeof recognizedLoopSchema>;
export const unreadableLoopSchema = z.object({
  registryId,
  kind: z.enum(["named", "missing", "unknown"]),
  state: z.enum(["enabled", "paused", "stopped", "awaiting", "disabled", "completed"]).optional(),
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/).optional(),
});
export type UnreadableLoop = z.infer<typeof unreadableLoopSchema>;
export const recognitionSchema = z.object({
  recognized: z.array(recognizedLoopSchema).max(16),
  complete: z.boolean(),
  unreadable: z.array(unreadableLoopSchema).max(128).optional(),
  unchecked: z.enum(["not_git", "host", "environment", "thread"]).optional(),
});
const notSupervising = new Set(["disabled", "stop requested", "stopped", "superseded"]);
export function supervises(l: RecognizedLoop): boolean {
  return !l.controlState || !notSupervising.has(l.controlState);
}
export function blockingLoops(r: Recognition | undefined): RecognizedLoop[] {
  return (r?.recognized ?? []).filter(supervises);
}
export function uncheckedText(u: Recognition["unchecked"]): string {
  switch (u) {
    case "not_git": return "this thread's workspace is not a Git repository";
    case "host": return "this thread's host is not connected";
    case "environment": return "this thread's environment is not ready";
    default: return "this thread could not be confirmed";
  }
}
export function unreadableLoops(r: Recognition | undefined): { named: UnreadableLoop[]; unknown: UnreadableLoop[]; missing: UnreadableLoop[] } {
  const all = r?.unreadable ?? [];
  const finished = (l: UnreadableLoop) => l.kind === "named" && l.state === "completed";
  return { named: all.filter(l => l.kind === "named" && !finished(l)), unknown: all.filter(l => l.kind === "unknown" || finished(l)), missing: all.filter(l => l.kind === "missing") };
}
export function blocksSecondLoop(l: UnreadableLoop): boolean {
  return l.kind === "named" && l.state !== "disabled";
}
export function recordedText(state: UnreadableLoop["state"]): string {
  const held = { paused: "is paused", stopped: "is stopped", awaiting: "is waiting for a person", disabled: "is switched off", completed: "is completed" };
  return !state || state === "enabled" ? "may still supervise this thread" : `${held[state]}, so it is not supervising this thread now`;
}
export function unknownText(n: number): string {
  return n === 1 ? "1 registered loop on this device could not be read. It could be for this thread." : `${n} registered loops on this device could not be read. One of them could be for this thread.`;
}
export function missingText(n: number): string {
  return n === 1 ? "1 registered loop on this device has no files left, so it cannot act on this thread." : `${n} registered loops on this device have no files left, so none can act on this thread.`;
}
export type Recognition = z.infer<typeof recognitionSchema>;
export function notAttachableText(reason: RecognizedLoop["reason"]): string {
  switch (reason) {
    case "several": return "more than one registered loop names this thread, so none is attached automatically";
    case "fallbacks": return "it has fallbacks or follows a route list, which this panel does not attach";
    case "owner": return "its owner is another thread";
    case "transfer": return "a transfer of it is pending";
    case "location": return "its files are not in a private location outside the project";
    case "provider": return "it was set up for another provider on this thread";
    default: return "its registration could not be verified";
  }
}
export const attachHostInput = z.object({
  bin: z.string().min(1).max(4096),
  target: targetSchema,
  registryId: registryId.optional(),
  matchThread: z.literal(true).optional(),
  excludeConfigPaths: z.array(z.string().min(1).max(4096)).max(128).optional(),
}).strict();
export const attachHostResult = z.object({
  candidates: attachResult.shape.candidates,
  snapshot: attachSnapshot.optional(),
  matched: attachableLoopSchema.optional(),
  recognition: recognitionSchema.optional(),
});
