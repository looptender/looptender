import { randomUUID } from "node:crypto";
import { fromAppForm } from "./app-form.ts";
import { cleanDisplayName } from "./setup-contract.ts";
import {
  handoffWorkflowInput,
  handoffWorkflowResult,
  retiredThreadTitle,
  type DirtyChildWorktree,
  type HandoffWorkflowInput,
  type HandoffWorkflowResult,
  type WorktreeCheckResult,
} from "./handoff-workflow-contract.ts";

export const CHILD_LIST_LIMIT = 64;
export const DESCENDANT_LIMIT = 64;
const SESSION_TTL_MS = 60 * 60 * 1000;
const MAX_SESSIONS = 64;

export interface WorkflowThreadMeta {
  id: string;
  title?: string | null;
  titleFallback?: string | null;
  parentThreadId?: string | null;
  environmentId?: string | null;
  archivedAt?: string | number | null;
  deletedAt?: string | number | null;
}

export interface WorkflowEnvironmentMeta {
  id: string;
  hostId: string;
  status: string;
  isGitRepo: boolean;
  path?: string | null;
}

export interface LatchedHandoffSessionInput {
  threadId: string;
  predecessorConfigPath: string;
  predecessorThreadId?: string;
}

interface StoredHandoffSession {
  threadId: string;
  predecessorConfigPath: string;
  predecessorThreadId?: string;
  expires: number;
}

export interface HandoffWorkflowDependencies {
  /**
   * True only when `threadId` currently has a saved/attached/active Looptender
   * loop (Step 2 latched). Predecessor mutations refuse when false.
   */
  isLatched(threadId: string): Promise<boolean>;
  /**
   * Verifies live structured succession metadata tying `predecessorThreadId`
   * specifically to `threadId` (e.g. fork lineage, successor's continuedFrom,
   * or predecessor's successorThread / archived.continuedIn). Never accepts
   * mere host-wide candidate/moved membership.
   */
  verifyPredecessor?(threadId: string, predecessorThreadId: string, predecessorConfigPath?: string): Promise<boolean>;
  threadInfo(threadId: string): Promise<WorkflowThreadMeta>;
  renameThread(threadId: string, title: string): Promise<void>;
  archiveThread(threadId: string): Promise<void>;
  /**
   * Direct children of `parentThreadId` (both non-archived AND archived,
   * up to `CHILD_LIST_LIMIT`). Used in a bounded BFS to inspect all
   * descendants (children, grandchildren, etc.).
   */
  directChildren(parentThreadId: string): Promise<{ children: WorkflowThreadMeta[]; truncated: boolean }>;
  environment(environmentId: string): Promise<WorkflowEnvironmentMeta>;
  checkWorktrees(hostId: string, paths: string[]): Promise<Array<{ path: string; status: "clean" | "dirty" | "unverified"; changedFiles: number }>>;
}

function safeTitle(t: WorkflowThreadMeta): string | undefined {
  const cleaned = cleanDisplayName(t.title ?? t.titleFallback);
  return cleaned ? cleaned.slice(0, 120) : undefined;
}

/**
 * Server-side controller for the End-to-End Looptender Handoff Workflow steps:
 *   1. renameNew: rename the new thread (only with an active latched handoff
 *      session + cooperative appForm marker, and never on archived/deleted threads)
 *   4. renameOldRetired: append "(retired)" to the predecessor thread (strictly
 *      bound to the latched handoff session + verified succession link)
 *   5. checkPredecessorWorktrees / archiveOld: hard-gated on latched handoff
 *      session + verified succession link + zero dirty/unverified descendant
 *      worktrees (bounded BFS across children & grandchildren, active & archived;
 *      fails closed on any unreadable/truncated/errored check).
 */
export function createHandoffWorkflowController(d: HandoffWorkflowDependencies) {
  const sessions = new Map<string, StoredHandoffSession>();

  const purgeExpired = (now = Date.now()) => {
    for (const [k, v] of sessions) {
      if (v.expires < now) sessions.delete(k);
    }
  };

  const registerLatchedHandoff = (session: LatchedHandoffSessionInput): string => {
    const now = Date.now();
    purgeExpired(now);
    if (sessions.size >= MAX_SESSIONS) {
      const oldest = sessions.keys().next().value;
      if (oldest) sessions.delete(oldest);
    }
    const ticket = randomUUID();
    sessions.set(ticket, {
      threadId: session.threadId,
      predecessorConfigPath: session.predecessorConfigPath,
      ...(session.predecessorThreadId ? { predecessorThreadId: session.predecessorThreadId } : {}),
      expires: now + SESSION_TTL_MS,
    });
    return ticket;
  };

  const requireSession = (input: HandoffWorkflowInput): { session: StoredHandoffSession } | { refused: HandoffWorkflowResult } => {
    const ticket = input.appForm?.ticket;
    if (!ticket || !fromAppForm(input.appForm, "continue", ticket)) {
      return {
        refused: handoffWorkflowResult.parse({
          ok: false,
          message: "This handoff workflow step is only available through the Looptender handoff form after Step 2 latches. Nothing was changed.",
        }),
      };
    }
    purgeExpired();
    const session = sessions.get(ticket);
    if (!session || session.threadId !== input.threadId) {
      return {
        refused: handoffWorkflowResult.parse({
          ok: false,
          message: "No active latched handoff session matches this thread. Complete Step 2 in the Looptender handoff form first; nothing was changed.",
        }),
      };
    }
    return { session };
  };

  const inspectChildWorktrees = async (predecessorThreadId: string): Promise<WorktreeCheckResult> => {
    // Bounded BFS over all descendants (children, grandchildren, etc.),
    // covering both non-archived and archived threads with cycle detection.
    const visited = new Set<string>([predecessorThreadId]);
    const queue: string[] = [predecessorThreadId];
    const descendants: WorkflowThreadMeta[] = [];

    while (queue.length > 0) {
      const parentId = queue.shift()!;
      let listed: { children: WorkflowThreadMeta[]; truncated: boolean };
      try {
        listed = await d.directChildren(parentId);
      } catch {
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: "Could not list descendant threads of the earlier thread; archival blocked to protect uncommitted work.",
        };
      }
      if (listed.truncated || listed.children.length >= CHILD_LIST_LIMIT) {
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: `Earlier thread has ${CHILD_LIST_LIMIT}+ descendant threads (listing capped); inspect descendant worktrees manually before archiving.`,
        };
      }
      for (const child of listed.children) {
        if (visited.has(child.id)) continue;
        visited.add(child.id);
        if (descendants.length >= DESCENDANT_LIMIT) {
          return {
            verdict: "unverified",
            checkedWorktrees: 0,
            dirtyChildren: [],
            reason: `Earlier thread has ${DESCENDANT_LIMIT}+ descendant threads (listing capped); inspect descendant worktrees manually before archiving.`,
          };
        }
        descendants.push(child);
        queue.push(child.id);
      }
    }

    const withEnv = descendants.filter(c => !c.deletedAt && c.environmentId);
    if (withEnv.length === 0) {
      return { verdict: "clean", checkedWorktrees: 0, dirtyChildren: [] };
    }

    // Group non-deleted descendant Git worktrees by hostId so each host runs one bounded check.
    const byHost = new Map<string, Array<{ child: WorkflowThreadMeta; path: string }>>();
    for (const child of withEnv) {
      let env: WorkflowEnvironmentMeta;
      try {
        env = await d.environment(child.environmentId!);
      } catch {
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: "Could not inspect a descendant thread's worktree environment; archival blocked to protect uncommitted work.",
        };
      }
      if (!env.isGitRepo) continue;
      if (!env.path || !env.hostId || env.status !== "ready") {
        // An already-archived descendant whose environment was cleaned up is not a live worktree.
        if (child.archivedAt) continue;
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: "A descendant thread's Git worktree is not ready or its path is unavailable; archival blocked to protect uncommitted work.",
        };
      }
      const list = byHost.get(env.hostId) ?? [];
      list.push({ child, path: env.path });
      byHost.set(env.hostId, list);
    }

    const dirtyChildren: DirtyChildWorktree[] = [];
    const checkedUnique = new Set<string>();
    let unverifiedCount = 0;

    for (const [hostId, items] of byHost.entries()) {
      const uniquePaths = [...new Set(items.map(i => i.path))];
      let results: Array<{ path: string; status: "clean" | "dirty" | "unverified"; changedFiles: number }>;
      try {
        results = await d.checkWorktrees(hostId, uniquePaths);
      } catch {
        return {
          verdict: "unverified",
          checkedWorktrees: Math.min(DESCENDANT_LIMIT, checkedUnique.size),
          dirtyChildren: dirtyChildren.slice(0, 32),
          reason: "Host Git status check failed for descendant worktrees; archival blocked to protect uncommitted work.",
        };
      }
      const byPath = new Map(results.map(r => [r.path, r]));
      for (const { child, path } of items) {
        const res = byPath.get(path);
        if (!res || res.status === "unverified") {
          unverifiedCount++;
          continue;
        }
        checkedUnique.add(`${hostId}\0${path}`);
        if (res.status === "dirty") {
          const title = safeTitle(child);
          dirtyChildren.push({
            threadId: child.id,
            ...(title ? { title } : {}),
            changedFiles: Math.max(1, res.changedFiles),
          });
        }
      }
    }

    const checkedWorktrees = Math.min(DESCENDANT_LIMIT, checkedUnique.size);

    if (dirtyChildren.length > 0) {
      return {
        verdict: "dirty",
        checkedWorktrees,
        dirtyChildren: dirtyChildren.slice(0, 32),
        reason: `${dirtyChildren.length} descendant worktree${dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`,
      };
    }
    if (unverifiedCount > 0) {
      return {
        verdict: "unverified",
        checkedWorktrees,
        dirtyChildren: [],
        reason: `${unverifiedCount} descendant worktree${unverifiedCount === 1 ? "" : "s"} could not be verified clean; archival blocked.`,
      };
    }
    return { verdict: "clean", checkedWorktrees, dirtyChildren: [] };
  };

  const call = async (raw: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    const input = handoffWorkflowInput.parse(raw);

    const auth = requireSession(input);
    if ("refused" in auth) return auth.refused;
    const { session } = auth;

    if (input.action === "renameNew") {
      const cleaned = cleanDisplayName(input.title);
      if (!cleaned) {
        return handoffWorkflowResult.parse({ ok: false, message: "Enter a printable thread title before renaming." });
      }
      let info: WorkflowThreadMeta;
      try {
        info = await d.threadInfo(input.threadId);
      } catch {
        return handoffWorkflowResult.parse({ ok: false, message: "Could not read this thread's metadata; nothing was renamed." });
      }
      if (info.archivedAt || info.deletedAt) {
        return handoffWorkflowResult.parse({ ok: false, message: "Refused to rename an archived or deleted thread." });
      }
      try {
        await d.renameThread(input.threadId, cleaned);
        return handoffWorkflowResult.parse({
          ok: true,
          renamedTitle: cleaned,
          message: `Renamed this thread to "${cleaned}".`,
        });
      } catch {
        return handoffWorkflowResult.parse({ ok: false, message: "Could not rename this thread via BB; rename it manually if needed." });
      }
    }

    if (input.predecessorThreadId === input.threadId) {
      return handoffWorkflowResult.parse({
        ok: false,
        message: "Refused: predecessor thread matches the current thread. Nothing was changed.",
      });
    }

    // Bind predecessor target strictly to the latched handoff session.
    if (input.predecessorConfigPath !== undefined && input.predecessorConfigPath !== session.predecessorConfigPath) {
      return handoffWorkflowResult.parse({
        ok: false,
        message: "Refused: earlier loop configuration does not match this handoff session. Nothing was changed.",
      });
    }
    if (session.predecessorThreadId !== undefined && input.predecessorThreadId !== session.predecessorThreadId) {
      return handoffWorkflowResult.parse({
        ok: false,
        message: "Refused: earlier thread does not match this handoff session. Nothing was changed.",
      });
    }

    // Hard server-side latch gate: NEVER inspect/modify/archive the predecessor
    // unless the new thread actually has a latched Looptender loop!
    let latched = false;
    try {
      latched = await d.isLatched(input.threadId);
    } catch {
      latched = false;
    }
    if (!latched) {
      return handoffWorkflowResult.parse({
        ok: false,
        message: "Complete Step 2 (latch Looptender on this thread) before retiring or archiving the earlier thread.",
      });
    }

    if (d.verifyPredecessor) {
      let verified = false;
      try {
        verified = await d.verifyPredecessor(input.threadId, input.predecessorThreadId, session.predecessorConfigPath);
      } catch {
        verified = false;
      }
      if (!verified) {
        return handoffWorkflowResult.parse({
          ok: false,
          message: "Could not confirm a direct succession link from the selected earlier thread to this thread. Nothing was changed.",
        });
      }
    } else if (session.predecessorThreadId === undefined) {
      return handoffWorkflowResult.parse({
        ok: false,
        message: "Could not confirm the earlier thread for this handoff session. Nothing was changed.",
      });
    }

    if (input.action === "checkPredecessorWorktrees") {
      const check = await inspectChildWorktrees(input.predecessorThreadId);
      const message = check.verdict === "clean"
        ? (check.checkedWorktrees === 0
            ? "No active descendant worktrees found on the earlier thread; safe to archive."
            : `All ${check.checkedWorktrees} descendant worktree${check.checkedWorktrees === 1 ? "" : "s"} verified clean; safe to archive.`)
        : check.verdict === "dirty"
          ? `Archival blocked: ${check.dirtyChildren.length} descendant worktree${check.dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`
          : `Archival blocked: ${check.reason ?? "descendant worktrees could not be verified clean."}`;
      return handoffWorkflowResult.parse({
        ok: check.verdict === "clean",
        worktreeCheck: check,
        message,
      });
    }

    if (input.action === "renameOldRetired") {
      let info: WorkflowThreadMeta;
      try {
        info = await d.threadInfo(input.predecessorThreadId);
      } catch {
        return handoffWorkflowResult.parse({ ok: false, message: "Could not read the earlier thread's metadata; nothing was renamed." });
      }
      if (info.deletedAt) {
        return handoffWorkflowResult.parse({ ok: false, message: "Earlier thread is deleted; skipped renaming." });
      }
      const { title, alreadyRetired } = retiredThreadTitle(info.title ?? info.titleFallback, input.fallbackTitle ?? "Previous thread");
      if (alreadyRetired) {
        return handoffWorkflowResult.parse({
          ok: true,
          alreadyRetired: true,
          renamedTitle: title,
          message: `Earlier thread is already titled "${title}".`,
        });
      }
      try {
        await d.renameThread(input.predecessorThreadId, title);
        return handoffWorkflowResult.parse({
          ok: true,
          alreadyRetired: false,
          renamedTitle: title,
          message: `Renamed earlier thread to "${title}".`,
        });
      } catch {
        return handoffWorkflowResult.parse({ ok: false, message: "Could not rename the earlier thread; rename it manually if needed." });
      }
    }

    // action === "archiveOld": hard-gated on session + latch + verified link + clean descendant worktrees!
    const check = await inspectChildWorktrees(input.predecessorThreadId);
    if (check.verdict !== "clean") {
      const msg = check.verdict === "dirty"
        ? `Refused to archive earlier thread: ${check.dirtyChildren.length} descendant worktree${check.dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`
        : `Refused to archive earlier thread: ${check.reason ?? "descendant worktrees could not be verified clean."}`;
      return handoffWorkflowResult.parse({
        ok: false,
        archived: false,
        worktreeCheck: check,
        message: msg,
      });
    }
    try {
      const info = await d.threadInfo(input.predecessorThreadId);
      if (info.archivedAt) {
        return handoffWorkflowResult.parse({
          ok: true,
          archived: true,
          worktreeCheck: check,
          message: "Earlier thread is already archived.",
        });
      }
      await d.archiveThread(input.predecessorThreadId);
      return handoffWorkflowResult.parse({
        ok: true,
        archived: true,
        worktreeCheck: check,
        message: check.checkedWorktrees === 0
          ? "Verified no dirty descendant worktrees and archived the earlier thread."
          : `Verified all ${check.checkedWorktrees} descendant worktree${check.checkedWorktrees === 1 ? "" : "s"} clean and archived the earlier thread.`,
      });
    } catch {
      return handoffWorkflowResult.parse({
        ok: false,
        archived: false,
        worktreeCheck: check,
        message: "Descendant worktrees were clean, but BB could not archive the earlier thread. Archive it manually when ready.",
      });
    }
  };

  return {
    call,
    registerLatchedHandoff,
    dispose: () => { sessions.clear(); },
  };
}
