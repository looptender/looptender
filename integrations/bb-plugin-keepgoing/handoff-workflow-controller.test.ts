import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import {
  continuityPointersSummary,
  retiredThreadTitle,
  shouldDefaultRenameNew,
} from "./handoff-workflow-contract.ts";
import { checkWorktreesOnHost } from "./handoff-worktree-host.ts";
import {
  CHILD_LIST_LIMIT,
  createHandoffWorkflowController,
  type HandoffWorkflowDependencies,
} from "./handoff-workflow-controller.ts";
import { createSetupController } from "./setup-controller.ts";

const execFileAsync = promisify(execFile);

test("shouldDefaultRenameNew checks generic and Continue-from titles, leaves custom titles unchecked", () => {
  assert.equal(shouldDefaultRenameNew("Continue from Example Loop", "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew("continue from previous work", "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew("New thread", "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew("Untitled", "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew("", "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew(undefined, "Example Loop"), true);
  assert.equal(shouldDefaultRenameNew("Custom Release Coordinator", "Custom Release Coordinator"), false);
  assert.equal(shouldDefaultRenameNew("Continue from Example Loop", ""), false);
});

test("retiredThreadTitle appends (retired) once without duplicating", () => {
  assert.deepEqual(retiredThreadTitle("Release Prep", "fallback"), {
    title: "Release Prep (retired)",
    alreadyRetired: false,
  });
  assert.deepEqual(retiredThreadTitle("Release Prep (retired)", "fallback"), {
    title: "Release Prep (retired)",
    alreadyRetired: true,
  });
  assert.deepEqual(retiredThreadTitle("Release Prep (RETIRED)  ", "fallback"), {
    title: "Release Prep (RETIRED)",
    alreadyRetired: true,
  });
  assert.deepEqual(retiredThreadTitle(null, "Example Loop"), {
    title: "Example Loop (retired)",
    alreadyRetired: false,
  });
});

test("continuityPointersSummary reports pointer-only continuity without exposing raw paths", () => {
  const items = continuityPointersSummary(
    {
      loop: "example-next",
      project: "/private/project/secret-checkout",
      configPath: "/private/example-next/looptender.yaml",
      stateDir: "/private/example-next/state",
      threadId: "thr_example_next",
      provider: "codex",
      limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 },
      decisionsRecord: { path: "/private/secret/decisions.md", source: "inherited", from: "Example Prev" },
      memoryBinding: "declared",
      hasMemoryDir: true,
    },
    {
      configPath: "/private/example-prev/looptender.yaml",
      loop: "example-prev",
      displayName: "Example Prev",
      sameProject: true,
      controlState: "enabled",
      archived: false,
      hasDecisionsRecord: true,
      hasMemoryBinding: true,
      hasMemoryDir: true,
    },
    { decisionsOn: false, carryOver: true },
  );
  assert.equal(items.length, 3);
  const serialized = JSON.stringify(items);
  assert.match(serialized, /Carried over from Example Prev/);
  assert.match(serialized, /Project work register \(loop\.memory\)/);
  assert.match(serialized, /Project memory directory/);
  assert.ok(!serialized.includes("/private/secret/decisions.md"));
  assert.ok(!serialized.includes("/private/project/secret-checkout"));
});

test("checkWorktreesOnHost classifies clean, dirty, timed-out, errored, and non-directory paths fail-closed", async () => {
  const dirClean = await mkdtemp(join(tmpdir(), "looptender-wt-clean-"));
  const dirDirty = await mkdtemp(join(tmpdir(), "looptender-wt-dirty-"));
  const dirTimeout = await mkdtemp(join(tmpdir(), "looptender-wt-timeout-"));
  const dirErr = await mkdtemp(join(tmpdir(), "looptender-wt-err-"));
  const notADir = join(dirClean, "file.txt");
  await writeFile(notADir, "example\n");
  try {
    const res = await checkWorktreesOnHost(
      { paths: [dirClean, dirDirty, dirTimeout, dirErr, notADir, "relative/path"] },
      undefined,
      async (p) => {
        if (p === dirClean) return { code: 0, stdout: "", toplevel: dirClean, timedOut: false };
        if (p === dirDirty) return { code: 0, stdout: " M secret-file.ts\n?? untracked-secret.md\n", toplevel: dirDirty, timedOut: false };
        if (p === dirTimeout) return { code: 1, stdout: "", timedOut: true };
        return { code: 128, stdout: "fatal: not a git repository", timedOut: false };
      },
    );
    const byPath = new Map(res.results.map(r => [r.path, r]));
    assert.deepEqual(byPath.get(dirClean), { path: dirClean, status: "clean", changedFiles: 0 });
    assert.deepEqual(byPath.get(dirDirty), { path: dirDirty, status: "dirty", changedFiles: 2 });
    assert.deepEqual(byPath.get(dirTimeout), { path: dirTimeout, status: "unverified", changedFiles: 0 });
    assert.deepEqual(byPath.get(dirErr), { path: dirErr, status: "unverified", changedFiles: 0 });
    assert.deepEqual(byPath.get(notADir), { path: notADir, status: "unverified", changedFiles: 0 });
    assert.deepEqual(byPath.get("relative/path"), { path: "relative/path", status: "unverified", changedFiles: 0 });
    const text = JSON.stringify(res);
    assert.ok(!text.includes("secret-file.ts"));
    assert.ok(!text.includes("untracked-secret.md"));
    assert.ok(!text.includes("fatal:"));
  } finally {
    await rm(dirClean, { recursive: true, force: true });
    await rm(dirDirty, { recursive: true, force: true });
    await rm(dirTimeout, { recursive: true, force: true });
    await rm(dirErr, { recursive: true, force: true });
  }
});

test("checkWorktreesOnHost runs real git root & status checks, rejecting symlinks and non-root subdirs", async () => {
  const repo = await mkdtemp(join(tmpdir(), "looptender-real-git-"));
  const nonRepo = await mkdtemp(join(tmpdir(), "looptender-non-git-"));
  const linkHolder = await mkdtemp(join(tmpdir(), "looptender-link-holder-"));
  const subdir = join(repo, "nested", "subdir");
  const symlinkToRepo = join(linkHolder, "wt-link");
  try {
    await execFileAsync("git", ["init", repo]);
    await mkdir(subdir, { recursive: true });
    await symlink(repo, symlinkToRepo);

    const cleanRes = await checkWorktreesOnHost({ paths: [repo, subdir, symlinkToRepo, nonRepo] });
    const byPath = new Map(cleanRes.results.map(r => [r.path, r]));
    assert.deepEqual(byPath.get(repo), { path: repo, status: "clean", changedFiles: 0 });
    assert.deepEqual(byPath.get(subdir), { path: subdir, status: "unverified", changedFiles: 0 }, "subdirectory must fail closed");
    assert.deepEqual(byPath.get(symlinkToRepo), { path: symlinkToRepo, status: "unverified", changedFiles: 0 }, "symlink must fail closed");
    assert.deepEqual(byPath.get(nonRepo), { path: nonRepo, status: "unverified", changedFiles: 0 });

    await writeFile(join(repo, "untracked-example.txt"), "example\n");
    const dirtyRes = await checkWorktreesOnHost({ paths: [repo] });
    assert.deepEqual(dirtyRes.results, [{ path: repo, status: "dirty", changedFiles: 1 }]);
    assert.ok(!JSON.stringify(dirtyRes).includes("untracked-example.txt"));
  } finally {
    await rm(repo, { recursive: true, force: true });
    await rm(nonRepo, { recursive: true, force: true });
    await rm(linkHolder, { recursive: true, force: true });
  }
});

function makeDeps(overrides: Partial<HandoffWorkflowDependencies> = {}): {
  deps: HandoffWorkflowDependencies;
  renames: Array<{ threadId: string; title: string }>;
  archives: string[];
} {
  const renames: Array<{ threadId: string; title: string }> = [];
  const archives: string[] = [];
  const deps: HandoffWorkflowDependencies = {
    isLatched: async () => true,
    verifyPredecessor: async () => true,
    threadInfo: async threadId => ({
      id: threadId,
      title: "Example Coordinator",
      titleFallback: null,
      parentThreadId: null,
      environmentId: "env_parent",
      archivedAt: null,
      deletedAt: null,
    }),
    renameThread: async (threadId, title) => { renames.push({ threadId, title }); },
    archiveThread: async threadId => { archives.push(threadId); },
    directChildren: async () => ({ children: [], truncated: false }),
    environment: async id => ({
      id,
      hostId: "host_example",
      status: "ready",
      isGitRepo: true,
      path: `/private/worktrees/${id}`,
    }),
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({ path, status: "clean" as const, changedFiles: 0 })),
    ...overrides,
  };
  return { deps, renames, archives };
}

test("cross-loop abuse prevention: agent on supervised thread cannot rename or archive an unrelated loop's thread", async () => {
  const { deps, renames, archives } = makeDeps();
  const ctrl = createHandoffWorkflowController(deps);

  // 1. Agent with no handoff session / forged ticket is strictly refused.
  for (const action of ["checkPredecessorWorktrees", "renameOldRetired", "archiveOld"] as const) {
    const noMarker = await ctrl.call({
      action,
      threadId: "thr_example_supervised_a",
      predecessorThreadId: "thr_example_unrelated_b",
      predecessorConfigPath: "/private/unrelated-b/looptender.yaml",
    });
    assert.equal(noMarker.ok, false);

    const forged = await ctrl.call({
      action,
      threadId: "thr_example_supervised_a",
      predecessorThreadId: "thr_example_unrelated_b",
      predecessorConfigPath: "/private/unrelated-b/looptender.yaml",
      appForm: { form: "continue", ticket: "forged-ticket" },
    });
    assert.equal(forged.ok, false);
  }

  // 2. Agent with a real latched session for (thr_a <- thr_old_a) STILL cannot target unrelated thr_b or cfg_b!
  const ticketA = ctrl.registerLatchedHandoff({
    threadId: "thr_example_supervised_a",
    predecessorConfigPath: "/private/old-a/looptender.yaml",
    predecessorThreadId: "thr_example_old_a",
  });
  for (const action of ["checkPredecessorWorktrees", "renameOldRetired", "archiveOld"] as const) {
    const wrongPredThread = await ctrl.call({
      action,
      threadId: "thr_example_supervised_a",
      predecessorThreadId: "thr_example_unrelated_b",
      predecessorConfigPath: "/private/old-a/looptender.yaml",
      appForm: { form: "continue", ticket: ticketA },
    });
    assert.equal(wrongPredThread.ok, false);
    assert.match(wrongPredThread.message, /does not match this handoff session/);

    const wrongPredConfig = await ctrl.call({
      action,
      threadId: "thr_example_supervised_a",
      predecessorThreadId: "thr_example_old_a",
      predecessorConfigPath: "/private/unrelated-b/looptender.yaml",
      appForm: { form: "continue", ticket: ticketA },
    });
    assert.equal(wrongPredConfig.ok, false);
    assert.match(wrongPredConfig.message, /does not match this handoff session/);

    // Wrong form marker ("move" instead of "continue") also refused.
    const wrongForm = await ctrl.call({
      action,
      threadId: "thr_example_supervised_a",
      predecessorThreadId: "thr_example_old_a",
      predecessorConfigPath: "/private/old-a/looptender.yaml",
      appForm: { form: "move", ticket: ticketA },
    });
    assert.equal(wrongForm.ok, false);
  }

  assert.equal(renames.length, 0);
  assert.equal(archives.length, 0);
});

test("renameNew refuses missing/forged session, mismatched threadId, and archived or deleted threads", async () => {
  const { deps, renames } = makeDeps();
  const ctrl = createHandoffWorkflowController(deps);

  const noAppForm = await ctrl.call({ action: "renameNew", threadId: "thr_example_victim", title: "Hijacked" });
  assert.equal(noAppForm.ok, false);

  const forged = await ctrl.call({
    action: "renameNew",
    threadId: "thr_example_victim",
    title: "Hijacked",
    appForm: { form: "continue", ticket: "not-real" },
  });
  assert.equal(forged.ok, false);

  const ticket = ctrl.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const wrongThread = await ctrl.call({
    action: "renameNew",
    threadId: "thr_example_victim",
    title: "Hijacked",
    appForm: { form: "continue", ticket },
  });
  assert.equal(wrongThread.ok, false);
  assert.equal(renames.length, 0);

  // Archived thread refused even with valid session.
  const archived = makeDeps({
    threadInfo: async id => ({ id, title: "Old", archivedAt: 1700000000000, deletedAt: null }),
  });
  const ctrlArch = createHandoffWorkflowController(archived.deps);
  const tArch = ctrlArch.registerLatchedHandoff({
    threadId: "thr_example_archived",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resArch = await ctrlArch.call({
    action: "renameNew",
    threadId: "thr_example_archived",
    title: "Should Not Rename",
    appForm: { form: "continue", ticket: tArch },
  });
  assert.equal(resArch.ok, false);
  assert.match(resArch.message, /archived or deleted/);
  assert.equal(archived.renames.length, 0);

  // Deleted thread refused even with valid session.
  const deleted = makeDeps({
    threadInfo: async id => ({ id, title: "Old", archivedAt: null, deletedAt: 1700000000000 }),
  });
  const ctrlDel = createHandoffWorkflowController(deleted.deps);
  const tDel = ctrlDel.registerLatchedHandoff({
    threadId: "thr_example_deleted",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resDel = await ctrlDel.call({
    action: "renameNew",
    threadId: "thr_example_deleted",
    title: "Should Not Rename",
    appForm: { form: "continue", ticket: tDel },
  });
  assert.equal(resDel.ok, false);
  assert.match(resDel.message, /archived or deleted/);
  assert.equal(deleted.renames.length, 0);
});

test("controller refuses renameOldRetired and archiveOld before Step 2 latches or when verifyPredecessor rejects", async () => {
  const notLatched = makeDeps({ isLatched: async () => false });
  const ctrl1 = createHandoffWorkflowController(notLatched.deps);
  const t1 = ctrl1.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });

  const retire = await ctrl1.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: t1 },
  });
  assert.equal(retire.ok, false);
  assert.match(retire.message, /Step 2/);
  assert.equal(notLatched.renames.length, 0);

  const archive = await ctrl1.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: t1 },
  });
  assert.equal(archive.ok, false);
  assert.match(archive.message, /Step 2/);
  assert.equal(notLatched.archives.length, 0);

  const unverified = makeDeps({ verifyPredecessor: async () => false });
  const ctrl2 = createHandoffWorkflowController(unverified.deps);
  const t2 = ctrl2.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  for (const action of ["checkPredecessorWorktrees", "renameOldRetired", "archiveOld"] as const) {
    const res = await ctrl2.call({
      action,
      threadId: "thr_example_new",
      predecessorThreadId: "thr_example_old",
      appForm: { form: "continue", ticket: t2 },
    });
    assert.equal(res.ok, false);
    assert.match(res.message, /direct succession link/);
  }
  assert.equal(unverified.renames.length, 0);
  assert.equal(unverified.archives.length, 0);
});

test("controller renames new thread, retires old thread once, and skips already-retired old thread", async () => {
  const { deps, renames } = makeDeps();
  const ctrl = createHandoffWorkflowController(deps);
  const ticket = ctrl.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const appForm = { form: "continue" as const, ticket };

  const rNew = await ctrl.call({ action: "renameNew", threadId: "thr_example_new", title: "  Example   Coordinator\nNext ", appForm });
  assert.equal(rNew.ok, true);
  assert.equal(rNew.renamedTitle, "Example Coordinator Next");
  assert.deepEqual(renames[0], { threadId: "thr_example_new", title: "Example Coordinator Next" });

  const rOld = await ctrl.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm,
  });
  assert.equal(rOld.ok, true);
  assert.equal(rOld.alreadyRetired, false);
  assert.equal(rOld.renamedTitle, "Example Coordinator (retired)");
  assert.deepEqual(renames[1], { threadId: "thr_example_old", title: "Example Coordinator (retired)" });

  const already = makeDeps({
    threadInfo: async id => ({ id, title: "Example Coordinator (retired)", archivedAt: null, deletedAt: null }),
  });
  const ctrlAlready = createHandoffWorkflowController(already.deps);
  const tAlready = ctrlAlready.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const rSkip = await ctrlAlready.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tAlready },
  });
  assert.equal(rSkip.ok, true);
  assert.equal(rSkip.alreadyRetired, true);
  assert.equal(already.renames.length, 0);
});

test("archiveOld hard-blocks on dirty nested grandchildren, dirty archived ready children, and leaks zero paths", async () => {
  // 1. Nested grandchild (depth 2) has dirty worktree + cycle in graph does not infinite-loop.
  const nested = makeDeps({
    directChildren: async parentId => {
      if (parentId === "thr_example_old") {
        return {
          children: [{ id: "thr_example_child_1", title: "Sub-Coordinator", environmentId: "env_child_1", archivedAt: null, deletedAt: null }],
          truncated: false,
        };
      }
      if (parentId === "thr_example_child_1") {
        return {
          children: [
            { id: "thr_example_grandchild_dirty", title: "Nested Worker", environmentId: "env_gc_dirty", archivedAt: null, deletedAt: null },
            // Deliberate cycle back to root to verify cycle protection:
            { id: "thr_example_old", title: "Cycle Root", environmentId: "env_parent", archivedAt: null, deletedAt: null },
          ],
          truncated: false,
        };
      }
      return { children: [], truncated: false };
    },
    environment: async id => ({
      id,
      hostId: "host_example",
      status: "ready",
      isGitRepo: true,
      path: `/private/home/secret-user/worktrees/${id}`,
    }),
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({
      path,
      status: path.includes("env_gc_dirty") ? "dirty" as const : "clean" as const,
      changedFiles: path.includes("env_gc_dirty") ? 5 : 0,
    })),
  });
  const ctrlNested = createHandoffWorkflowController(nested.deps);
  const tNested = ctrlNested.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resNested = await ctrlNested.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tNested },
  });
  assert.equal(resNested.ok, false);
  assert.equal(resNested.archived, false);
  assert.equal(nested.archives.length, 0);
  assert.equal(resNested.worktreeCheck?.verdict, "dirty");
  assert.equal(resNested.worktreeCheck?.checkedWorktrees, 2);
  assert.deepEqual(resNested.worktreeCheck?.dirtyChildren, [
    { threadId: "thr_example_grandchild_dirty", title: "Nested Worker", changedFiles: 5 },
  ]);
  assert.ok(!JSON.stringify(resNested).includes("/private/home/secret-user"));

  // 2. Archived child whose Git worktree is STILL ready & dirty MUST block archival!
  const archivedDirty = makeDeps({
    directChildren: async parentId => parentId === "thr_example_old" ? {
      children: [{ id: "thr_example_arch_dirty", title: "Archived Dirty Lane", environmentId: "env_arch_dirty", archivedAt: 1700000000000, deletedAt: null }],
      truncated: false,
    } : { children: [], truncated: false },
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({ path, status: "dirty" as const, changedFiles: 2 })),
  });
  const ctrlArchDirty = createHandoffWorkflowController(archivedDirty.deps);
  const tArchDirty = ctrlArchDirty.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resArchDirty = await ctrlArchDirty.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tArchDirty },
  });
  assert.equal(resArchDirty.ok, false);
  assert.equal(archivedDirty.archives.length, 0);
  assert.equal(resArchDirty.worktreeCheck?.verdict, "dirty");
  assert.deepEqual(resArchDirty.worktreeCheck?.dirtyChildren, [
    { threadId: "thr_example_arch_dirty", title: "Archived Dirty Lane", changedFiles: 2 },
  ]);
});

test("archiveOld fails closed on unverified host check, child list error, or truncated descendant listing", async () => {
  const unverified = makeDeps({
    directChildren: async parentId => parentId === "thr_example_old" ? {
      children: [{ id: "thr_example_lane_1", title: "Lane 1", environmentId: "env_1", archivedAt: null, deletedAt: null }],
      truncated: false,
    } : { children: [], truncated: false },
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({ path, status: "unverified" as const, changedFiles: 0 })),
  });
  const ctrlUnv = createHandoffWorkflowController(unverified.deps);
  const tUnv = ctrlUnv.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resUnv = await ctrlUnv.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tUnv },
  });
  assert.equal(resUnv.ok, false);
  assert.equal(resUnv.worktreeCheck?.verdict, "unverified");
  assert.equal(unverified.archives.length, 0);

  const threw = makeDeps({
    directChildren: async parentId => parentId === "thr_example_old" ? {
      children: [{ id: "thr_example_lane_1", title: "Lane 1", environmentId: "env_1", archivedAt: null, deletedAt: null }],
      truncated: false,
    } : { children: [], truncated: false },
    checkWorktrees: async () => { throw new Error("host offline /private/path"); },
  });
  const ctrlThrew = createHandoffWorkflowController(threw.deps);
  const tThrew = ctrlThrew.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resThrew = await ctrlThrew.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tThrew },
  });
  assert.equal(resThrew.ok, false);
  assert.equal(resThrew.worktreeCheck?.verdict, "unverified");
  assert.ok(!JSON.stringify(resThrew).includes("/private/path"));
  assert.equal(threw.archives.length, 0);

  const truncated = makeDeps({
    directChildren: async () => ({
      children: Array.from({ length: CHILD_LIST_LIMIT }, (_, i) => ({
        id: `thr_example_lane_${i}`,
        title: `Lane ${i}`,
        environmentId: `env_${i}`,
        archivedAt: null,
        deletedAt: null,
      })),
      truncated: true,
    }),
  });
  const ctrlTrunc = createHandoffWorkflowController(truncated.deps);
  const tTrunc = ctrlTrunc.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });
  const resTrunc = await ctrlTrunc.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket: tTrunc },
  });
  assert.equal(resTrunc.ok, false);
  assert.equal(resTrunc.worktreeCheck?.verdict, "unverified");
  assert.equal(truncated.archives.length, 0);
});

test("archiveOld counts unique worktrees and succeeds when all descendants are verified clean", async () => {
  const { deps, archives } = makeDeps({
    directChildren: async parentId => parentId === "thr_example_old" ? {
      children: [
        { id: "thr_example_lane_1", title: "Clean Lane 1", environmentId: "env_shared", archivedAt: null, deletedAt: null },
        { id: "thr_example_lane_2", title: "Clean Lane 2", environmentId: "env_shared", archivedAt: null, deletedAt: null },
        { id: "thr_example_lane_archived", title: "Old Cleaned Lane", environmentId: "env_gone", archivedAt: 1700000000000, deletedAt: null },
      ],
      truncated: false,
    } : { children: [], truncated: false },
    environment: async id => id === "env_gone"
      ? { id, hostId: "host_example", status: "deleted", isGitRepo: true, path: null }
      : { id, hostId: "host_example", status: "ready", isGitRepo: true, path: "/private/worktrees/shared" },
  });
  const ctrl = createHandoffWorkflowController(deps);
  const ticket = ctrl.registerLatchedHandoff({
    threadId: "thr_example_new",
    predecessorConfigPath: "/private/old/looptender.yaml",
    predecessorThreadId: "thr_example_old",
  });

  const res = await ctrl.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
    appForm: { form: "continue", ticket },
  });
  assert.equal(res.ok, true);
  assert.equal(res.archived, true);
  assert.equal(res.worktreeCheck?.verdict, "clean");
  assert.equal(res.worktreeCheck?.checkedWorktrees, 1, "shared worktree path should count once");
  assert.deepEqual(archives, ["thr_example_old"]);
});

test("setup controller issues bound handoffTicket on Dock approval that authorizes only that exact predecessor", async () => {
  const sampleReqId = "hreq_0123456789abcdef0123456789abcdef";
  const target = { threadId: "thr_example_next", provider: "codex", projectId: "proj_example", environmentId: "env_example", hostId: "host_example", project: "/projects/example" };
  const wf = makeDeps();
  const wfCtrl = createHandoffWorkflowController(wf.deps);
  const setupCtrl = createSetupController({
    target: async () => target,
    binary: async () => "looptender",
    records: async () => [],
    save: async () => {},
    guard: async () => {},
    init: async () => ({ refused: { code: "predecessor_held", otherLoop: "example-prev", successionHold: "paused" } }),
    standardRoutes: async () => false,
    command: async () => ({ code: 0, data: null }),
    continuationCandidates: async () => [
      { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", controlState: "paused", archived: false, sameProject: true, threadId: "thr_example_old" },
    ],
    handoffRequestCreate: async () => ({
      request: { id: sampleReqId, status: "pending", predecessorLoop: "example-prev", targetLoop: "example-next" },
    }),
    handoffRequestStatus: async () => ({
      request: { id: sampleReqId, status: "approved", predecessorLoop: "example-prev", targetLoop: "example-next", createdLoop: "example-next" },
    }),
    onHandoffLatched: s => wfCtrl.registerLatchedHandoff(s),
    changed: () => {},
  });

  const filed = await setupCtrl.call({
    action: "requestApproval",
    threadId: target.threadId,
    name: "example-next",
    task: "Continue task",
    succeeds: "/private/example-prev/looptender.yaml",
    appForm: { form: "continue" },
  });
  assert.equal(filed.ok, true);
  assert.equal(filed.handoffTicket, undefined, "pending request must not issue a latched ticket");

  const approved = await setupCtrl.call({
    action: "approvalStatus",
    threadId: target.threadId,
    requestId: sampleReqId,
  });
  assert.equal(approved.ok, true);
  assert.ok(approved.handoffTicket, "approved Dock handoff must issue a bound handoffTicket");

  // Unrelated predecessor refused even with the valid approved ticket!
  const refused = await wfCtrl.call({
    action: "archiveOld",
    threadId: target.threadId,
    predecessorThreadId: "thr_example_unrelated",
    appForm: { form: "continue", ticket: approved.handoffTicket },
  });
  assert.equal(refused.ok, false);
  assert.equal(wf.archives.length, 0);

  // Exact predecessor succeeds!
  const ok = await wfCtrl.call({
    action: "archiveOld",
    threadId: target.threadId,
    predecessorThreadId: "thr_example_old",
    predecessorConfigPath: "/private/example-prev/looptender.yaml",
    appForm: { form: "continue", ticket: approved.handoffTicket },
  });
  assert.equal(ok.ok, true);
  assert.deepEqual(wf.archives, ["thr_example_old"]);
});
