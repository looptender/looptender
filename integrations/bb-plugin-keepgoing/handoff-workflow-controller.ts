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

export interface HandoffWorkflowDependencies {
  /**
   * True only when `threadId` currently has a saved/attached/active Looptender
   * loop (Step 2 latched). Predecessor mutations refuse when false.
   */
  isLatched(threadId: string): Promise<boolean>;
  /**
   * Optional verification that `predecessorThreadId` is genuinely the earlier
   * thread being handed off from (via BB lineage or the predecessor loop's
   * bound thread), preventing arbitrary thread targeting.
   */
  verifyPredecessor?(threadId: string, predecessorThreadId: string, predecessorConfigPath?: string): Promise<boolean>;
  threadInfo(threadId: string): Promise<WorkflowThreadMeta>;
  renameThread(threadId: string, title: string): Promise<void>;
  archiveThread(threadId: string): Promise<void>;
  /** Direct children of `parentThreadId` (up to `CHILD_LIST_LIMIT`). */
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
 *   1. renameNew: rename the new thread cleanly
 *   4. renameOldRetired: append "(retired)" to the predecessor thread (strictly after latch)
 *   5. checkPredecessorWorktrees / archiveOld: hard-gated on latch AND zero dirty
 *      direct child worktrees (fails closed on any unreadable/truncated/errored check).
 */
export function createHandoffWorkflowController(d: HandoffWorkflowDependencies) {
  const inspectChildWorktrees = async (predecessorThreadId: string): Promise<WorktreeCheckResult> => {
    let listed: { children: WorkflowThreadMeta[]; truncated: boolean };
    try {
      listed = await d.directChildren(predecessorThreadId);
    } catch {
      return {
        verdict: "unverified",
        checkedWorktrees: 0,
        dirtyChildren: [],
        reason: "Could not list direct child threads of the earlier thread; archival blocked to protect uncommitted work.",
      };
    }
    if (listed.truncated || listed.children.length >= CHILD_LIST_LIMIT) {
      return {
        verdict: "unverified",
        checkedWorktrees: 0,
        dirtyChildren: [],
        reason: `Earlier thread has ${CHILD_LIST_LIMIT}+ child threads (listing capped); inspect child worktrees manually before archiving.`,
      };
    }

    const activeChildren = listed.children.filter(c => !c.deletedAt && c.environmentId);
    if (activeChildren.length === 0) {
      return { verdict: "clean", checkedWorktrees: 0, dirtyChildren: [] };
    }

    // Group non-deleted child Git worktrees by hostId so each host runs one bounded check.
    const byHost = new Map<string, Array<{ child: WorkflowThreadMeta; path: string }>>();
    for (const child of activeChildren) {
      let env: WorkflowEnvironmentMeta;
      try {
        env = await d.environment(child.environmentId!);
      } catch {
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: "Could not inspect a child thread's worktree environment; archival blocked to protect uncommitted work.",
        };
      }
      if (!env.isGitRepo) continue;
      if (!env.path || !env.hostId || env.status !== "ready") {
        // An already-archived child whose environment was cleaned up is not a live worktree.
        if (child.archivedAt) continue;
        return {
          verdict: "unverified",
          checkedWorktrees: 0,
          dirtyChildren: [],
          reason: "A child thread's Git worktree is not ready or its path is unavailable; archival blocked to protect uncommitted work.",
        };
      }
      const list = byHost.get(env.hostId) ?? [];
      list.push({ child, path: env.path });
      byHost.set(env.hostId, list);
    }

    const dirtyChildren: DirtyChildWorktree[] = [];
    let checkedWorktrees = 0;
    let unverifiedCount = 0;

    for (const [hostId, items] of byHost.entries()) {
      const uniquePaths = [...new Set(items.map(i => i.path))];
      let results: Array<{ path: string; status: "clean" | "dirty" | "unverified"; changedFiles: number }>;
      try {
        results = await d.checkWorktrees(hostId, uniquePaths);
      } catch {
        return {
          verdict: "unverified",
          checkedWorktrees,
          dirtyChildren: dirtyChildren.slice(0, 32),
          reason: "Host Git status check failed for child worktrees; archival blocked to protect uncommitted work.",
        };
      }
      const byPath = new Map(results.map(r => [r.path, r]));
      for (const { child, path } of items) {
        const res = byPath.get(path);
        if (!res || res.status === "unverified") {
          unverifiedCount++;
          continue;
        }
        checkedWorktrees++;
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

    if (dirtyChildren.length > 0) {
      return {
        verdict: "dirty",
        checkedWorktrees,
        dirtyChildren: dirtyChildren.slice(0, 32),
        reason: `${dirtyChildren.length} child worktree${dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`,
      };
    }
    if (unverifiedCount > 0) {
      return {
        verdict: "unverified",
        checkedWorktrees,
        dirtyChildren: [],
        reason: `${unverifiedCount} child worktree${unverifiedCount === 1 ? "" : "s"} could not be verified clean; archival blocked.`,
      };
    }
    return { verdict: "clean", checkedWorktrees, dirtyChildren: [] };
  };

  const call = async (raw: HandoffWorkflowInput): Promise<HandoffWorkflowResult> => {
    const input = handoffWorkflowInput.parse(raw);

    if (input.action === "renameNew") {
      const cleaned = cleanDisplayName(input.title);
      if (!cleaned) {
        return handoffWorkflowResult.parse({ ok: false, message: "Enter a printable thread title before renaming." });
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

    if (d.verifyPredecessor) {
      let verified = false;
      try {
        verified = await d.verifyPredecessor(input.threadId, input.predecessorThreadId, input.predecessorConfigPath);
      } catch {
        verified = false;
      }
      if (!verified) {
        return handoffWorkflowResult.parse({
          ok: false,
          message: "Could not confirm that the selected earlier thread belongs to this handoff. Nothing was changed.",
        });
      }
    }

    if (input.action === "checkPredecessorWorktrees") {
      const check = await inspectChildWorktrees(input.predecessorThreadId);
      const message = check.verdict === "clean"
        ? (check.checkedWorktrees === 0
            ? "No active child worktrees found on the earlier thread; safe to archive."
            : `All ${check.checkedWorktrees} child worktree${check.checkedWorktrees === 1 ? "" : "s"} verified clean; safe to archive.`)
        : check.verdict === "dirty"
          ? `Archival blocked: ${check.dirtyChildren.length} child worktree${check.dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`
          : `Archival blocked: ${check.reason ?? "child worktrees could not be verified clean."}`;
      return handoffWorkflowResult.parse({
        ok: check.verdict === "clean",
        worktreeCheck: check,
        message,
      });
    }

    // Hard server-side latch gate: NEVER modify or archive the predecessor thread
    // until the new thread actually has a latched Looptender loop!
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

    // action === "archiveOld": hard-gated on latch (checked above) AND clean child worktrees!
    const check = await inspectChildWorktrees(input.predecessorThreadId);
    if (check.verdict !== "clean") {
      const msg = check.verdict === "dirty"
        ? `Refused to archive earlier thread: ${check.dirtyChildren.length} child worktree${check.dirtyChildren.length === 1 ? " has" : "s have"} uncommitted or untracked changes.`
        : `Refused to archive earlier thread: ${check.reason ?? "child worktrees could not be verified clean."}`;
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
          ? "Verified no dirty child worktrees and archived the earlier thread."
          : `Verified all ${check.checkedWorktrees} child worktree${check.checkedWorktrees === 1 ? "" : "s"} clean and archived the earlier thread.`,
      });
    } catch {
      return handoffWorkflowResult.parse({
        ok: false,
        archived: false,
        worktreeCheck: check,
        message: "Child worktrees were clean, but BB could not archive the earlier thread. Archive it manually when ready.",
      });
    }
  };

  return { call };
}
