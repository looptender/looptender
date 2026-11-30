// Which existing loop a thread takes over: the thread was made with BB's
// "Continue from" (its `sourceThreadId`), and exactly one loop that can still
// be continued supervises the thread it continues. Structured data only: BB's
// thread metadata and `status --json`'s bound thread, never a title, a hold
// note or transcript text. A child lane (one with a `parentThreadId`) is
// covered through its parent and is never offered a predecessor.
import { z } from "zod";
import type { ContinuationCandidate } from "./setup-contract.ts";

export const predecessorSchema = z.object({
  configPath: z.string().min(1).max(1000),
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(120).optional(),
  controlState: z.string().max(64),
  // The earlier thread the loop is bound to.
  threadId: z.string().min(1).max(200),
});
export type Predecessor = z.infer<typeof predecessorSchema>;

export interface ThreadLinks { parentThreadId: string | null; sourceThreadId: string | null }
/** How many "Continue from" steps back are followed before giving up. */
export const MAX_SOURCE_HOPS = 8;

/** The thread ids this thread continues, nearest first; empty for a child lane or a thread made by hand. */
export async function sourceChain(threadId: string, linksOf: (id: string) => Promise<ThreadLinks>): Promise<string[]> {
  const own = await linksOf(threadId);
  if (own.parentThreadId) return [];
  const seen = new Set([threadId]);
  const chain: string[] = [];
  let id = own.sourceThreadId;
  while (id && !seen.has(id) && chain.length < MAX_SOURCE_HOPS) {
    seen.add(id); chain.push(id);
    if (chain.length === MAX_SOURCE_HOPS) break;
    id = (await linksOf(id)).sourceThreadId;
  }
  return chain;
}

/**
 * The nearest thread in the chain that any loop is bound to decides: one
 * continuable loop there is the predecessor; two or more are ambiguous; a
 * thread whose only loops are archived or were continued elsewhere
 * (`movedThreads`) offers none. Only a thread no loop is bound to is passed
 * over, so an older, unrelated loop is never offered past it.
 */
export function pickPredecessor(chain: string[], candidates: ContinuationCandidate[], movedThreads: readonly string[] = []): Predecessor | undefined {
  for (const id of chain) {
    const any = candidates.filter(c => c.threadId === id);
    const bound = any.filter(c => !c.archived && c.controlState !== "superseded");
    if (bound.length > 1) return undefined;
    const only = bound[0];
    if (!only) { if (any.length || movedThreads.includes(id)) return undefined; continue; }
    return predecessorSchema.parse({ configPath: only.configPath, loop: only.loop, ...(only.displayName ? { displayName: only.displayName } : {}), controlState: only.controlState, threadId: id });
  }
  return undefined;
}
