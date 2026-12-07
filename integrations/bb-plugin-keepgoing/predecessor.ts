import { z } from "zod";
import type { ContinuationCandidate } from "./setup-contract.ts";

export const predecessorSchema = z.object({
  configPath: z.string().min(1).max(1000),
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(160).optional(),
  controlState: z.string().max(64),
  via: z.enum(["declared", "fork"]),
  threadId: z.string().min(1).max(200).optional(),
});
export type Predecessor = z.infer<typeof predecessorSchema>;

export interface ThreadLinks { parentThreadId: string | null; sourceThreadId: string | null }
export const MAX_SOURCE_HOPS = 8;

export async function lineageOf(threadId: string, linksOf: (id: string) => Promise<ThreadLinks>): Promise<{ child: boolean; chain: string[] }> {
  const own = await linksOf(threadId);
  if (own.parentThreadId) return { child: true, chain: [] };
  const seen = new Set([threadId]);
  const chain: string[] = [];
  let id = own.sourceThreadId;
  while (id && !seen.has(id) && chain.length < MAX_SOURCE_HOPS) {
    seen.add(id); chain.push(id);
    if (chain.length === MAX_SOURCE_HOPS) break;
    id = (await linksOf(id)).sourceThreadId;
  }
  return { child: false, chain };
}

const continuable = (c: ContinuationCandidate) => !c.archived && c.controlState !== "superseded";
const offer = (c: ContinuationCandidate, via: Predecessor["via"], threadId?: string): Predecessor => predecessorSchema.parse({
  configPath: c.configPath, loop: c.loop, ...(c.displayName ? { displayName: c.displayName } : {}), controlState: c.controlState, via, ...(threadId ? { threadId } : {}),
});

export function pickPredecessor(threadId: string, chain: string[], candidates: ContinuationCandidate[], movedThreads: readonly string[] = []): Predecessor | undefined {
  const declared = candidates.filter(c => c.successorThread === threadId && c.threadId !== threadId && continuable(c) && c.controlState !== "enabled");
  if (declared.length > 1) return undefined;
  if (declared[0]) return offer(declared[0], "declared", declared[0].threadId);
  for (const id of chain) {
    const any = candidates.filter(c => c.threadId === id);
    const bound = any.filter(continuable);
    if (bound.length > 1) return undefined;
    const only = bound[0];
    if (!only) { if (any.length || movedThreads.includes(id)) return undefined; continue; }
    return offer(only, "fork", id);
  }
  return undefined;
}
