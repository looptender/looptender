// Which existing loop a thread takes over, from structured data only, never a
// title, a hold note, a prompt or transcript text:
//
// - declared: a held loop names this thread as the one its work was handed to
//   (`looptender successor`, `status --json` successorThread). This covers
//   BB's "Hand off to new thread", whose only link is prompt text.
// - fork: the thread is a fork (BB's `sourceThreadId`), and a loop that can
//   still be continued supervises the thread it was forked from.
//
// Exactly one loop is offered or none. A child lane (one with a
// `parentThreadId`) is covered through its parent and is never offered one.
import { z } from "zod";
import type { ContinuationCandidate } from "./setup-contract.ts";

export const predecessorSchema = z.object({
  configPath: z.string().min(1).max(1000),
  loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/),
  displayName: z.string().max(120).optional(),
  controlState: z.string().max(64),
  // How the link is known: the loop's own declaration, or a BB fork.
  via: z.enum(["declared", "fork"]),
  // The earlier thread the loop is bound to, when it is a BB loop.
  threadId: z.string().min(1).max(200).optional(),
});
export type Predecessor = z.infer<typeof predecessorSchema>;

export interface ThreadLinks { parentThreadId: string | null; sourceThreadId: string | null }
/** How many fork steps back are followed before giving up. */
export const MAX_SOURCE_HOPS = 8;

/** Whether the thread is a child lane, and the threads it was forked from, nearest first. */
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

/**
 * A declaration decides first: exactly one held, continuable loop naming this
 * thread is the predecessor, and two or more offer none (the fork chain is
 * not consulted then). Without one, the nearest forked-from thread that any
 * loop is bound to decides: one continuable loop there is the predecessor;
 * two or more are ambiguous; a thread whose only loops are archived or were
 * continued elsewhere (`movedThreads`) offers none. Only a thread no loop is
 * bound to is passed over, so an older, unrelated loop is never offered past it.
 */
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
