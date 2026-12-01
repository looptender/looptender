import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import {
  continuityPointersSummary,
  retiredThreadTitle,
  shouldDefaultRenameNew,
} from "./handoff-workflow-contract.ts";
import { checkWorktreesOnHost } from "./handoff-worktree-host.ts";

const execFileAsync = promisify(execFile);
import {
  CHILD_LIST_LIMIT,
  createHandoffWorkflowController,
  type HandoffWorkflowDependencies,
} from "./handoff-workflow-controller.ts";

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
        if (p === dirClean) return { code: 0, stdout: "", timedOut: false };
        if (p === dirDirty) return { code: 0, stdout: " M secret-file.ts\n?? untracked-secret.md\n", timedOut: false };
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

test("controller refuses renameOldRetired and archiveOld before Step 2 latches", async () => {
  const { deps, renames, archives } = makeDeps({ isLatched: async () => false });
  const ctrl = createHandoffWorkflowController(deps);

  const retire = await ctrl.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(retire.ok, false);
  assert.match(retire.message, /Step 2/);
  assert.equal(renames.length, 0);

  const archive = await ctrl.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(archive.ok, false);
  assert.match(archive.message, /Step 2/);
  assert.equal(archives.length, 0);
});

test("controller refuses unverified predecessor on checkPredecessorWorktrees, renameOldRetired, and archiveOld", async () => {
  const { deps, renames, archives } = makeDeps({ verifyPredecessor: async () => false });
  const ctrl = createHandoffWorkflowController(deps);

  for (const action of ["checkPredecessorWorktrees", "renameOldRetired", "archiveOld"] as const) {
    const res = await ctrl.call({
      action,
      threadId: "thr_example_new",
      predecessorThreadId: "thr_example_other",
    });
    assert.equal(res.ok, false);
    assert.match(res.message, /Could not confirm/);
  }
  assert.equal(renames.length, 0);
  assert.equal(archives.length, 0);
});

test("controller renames new thread, retires old thread once, and skips already-retired old thread", async () => {
  const { deps, renames } = makeDeps();
  const ctrl = createHandoffWorkflowController(deps);

  const rNew = await ctrl.call({ action: "renameNew", threadId: "thr_example_new", title: "  Example   Coordinator\nNext " });
  assert.equal(rNew.ok, true);
  assert.equal(rNew.renamedTitle, "Example Coordinator Next");
  assert.deepEqual(renames[0], { threadId: "thr_example_new", title: "Example Coordinator Next" });

  const rOld = await ctrl.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(rOld.ok, true);
  assert.equal(rOld.alreadyRetired, false);
  assert.equal(rOld.renamedTitle, "Example Coordinator (retired)");
  assert.deepEqual(renames[1], { threadId: "thr_example_old", title: "Example Coordinator (retired)" });

  const already = makeDeps({
    threadInfo: async id => ({ id, title: "Example Coordinator (retired)", archivedAt: null, deletedAt: null }),
  });
  const ctrlAlready = createHandoffWorkflowController(already.deps);
  const rSkip = await ctrlAlready.call({
    action: "renameOldRetired",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(rSkip.ok, true);
  assert.equal(rSkip.alreadyRetired, true);
  assert.equal(already.renames.length, 0);
});

test("archiveOld hard-blocks when any direct child worktree is dirty and leaks zero filesystem paths", async () => {
  const { deps, archives } = makeDeps({
    directChildren: async () => ({
      children: [
        { id: "thr_example_lane_clean", title: "Docs Lane", environmentId: "env_clean", archivedAt: null, deletedAt: null },
        { id: "thr_example_lane_dirty", title: "Feature Lane", environmentId: "env_dirty", archivedAt: null, deletedAt: null },
      ],
      truncated: false,
    }),
    environment: async id => ({
      id,
      hostId: "host_example",
      status: "ready",
      isGitRepo: true,
      path: `/private/home/secret-user/worktrees/${id}`,
    }),
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({
      path,
      status: path.includes("env_dirty") ? "dirty" as const : "clean" as const,
      changedFiles: path.includes("env_dirty") ? 3 : 0,
    })),
  });
  const ctrl = createHandoffWorkflowController(deps);

  const res = await ctrl.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(res.ok, false);
  assert.equal(res.archived, false);
  assert.equal(archives.length, 0);
  assert.equal(res.worktreeCheck?.verdict, "dirty");
  assert.equal(res.worktreeCheck?.checkedWorktrees, 2);
  assert.deepEqual(res.worktreeCheck?.dirtyChildren, [
    { threadId: "thr_example_lane_dirty", title: "Feature Lane", changedFiles: 3 },
  ]);
  const serialized = JSON.stringify(res);
  assert.ok(!serialized.includes("/private/home/secret-user"), "must never leak private worktree paths");
});

test("archiveOld fails closed on unverified host check, child list error, or truncated child listing", async () => {
  // 1. Host check reports unverified
  const unverified = makeDeps({
    directChildren: async () => ({
      children: [{ id: "thr_example_lane_1", title: "Lane 1", environmentId: "env_1", archivedAt: null, deletedAt: null }],
      truncated: false,
    }),
    checkWorktrees: async (_hostId, paths) => paths.map(path => ({ path, status: "unverified" as const, changedFiles: 0 })),
  });
  const resUnv = await createHandoffWorkflowController(unverified.deps).call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(resUnv.ok, false);
  assert.equal(resUnv.worktreeCheck?.verdict, "unverified");
  assert.equal(unverified.archives.length, 0);

  // 2. Host check throws
  const threw = makeDeps({
    directChildren: async () => ({
      children: [{ id: "thr_example_lane_1", title: "Lane 1", environmentId: "env_1", archivedAt: null, deletedAt: null }],
      truncated: false,
    }),
    checkWorktrees: async () => { throw new Error("host offline /private/path"); },
  });
  const resThrew = await createHandoffWorkflowController(threw.deps).call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(resThrew.ok, false);
  assert.equal(resThrew.worktreeCheck?.verdict, "unverified");
  assert.ok(!JSON.stringify(resThrew).includes("/private/path"));
  assert.equal(threw.archives.length, 0);

  // 3. Direct children list hits cap / truncated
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
  const resTrunc = await createHandoffWorkflowController(truncated.deps).call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(resTrunc.ok, false);
  assert.equal(resTrunc.worktreeCheck?.verdict, "unverified");
  assert.equal(truncated.archives.length, 0);
});

test("archiveOld succeeds when latched, verified, and all direct child worktrees are clean", async () => {
  const { deps, archives } = makeDeps({
    directChildren: async () => ({
      children: [
        { id: "thr_example_lane_1", title: "Clean Lane", environmentId: "env_1", archivedAt: null, deletedAt: null },
        { id: "thr_example_lane_archived", title: "Old Cleaned Lane", environmentId: "env_gone", archivedAt: 1700000000000, deletedAt: null },
      ],
      truncated: false,
    }),
    environment: async id => id === "env_gone"
      ? { id, hostId: "host_example", status: "deleted", isGitRepo: true, path: null }
      : { id, hostId: "host_example", status: "ready", isGitRepo: true, path: "/private/worktrees/env_1" },
  });
  const ctrl = createHandoffWorkflowController(deps);

  const res = await ctrl.call({
    action: "archiveOld",
    threadId: "thr_example_new",
    predecessorThreadId: "thr_example_old",
  });
  assert.equal(res.ok, true);
  assert.equal(res.archived, true);
  assert.equal(res.worktreeCheck?.verdict, "clean");
  assert.equal(res.worktreeCheck?.checkedWorktrees, 1);
  assert.deepEqual(archives, ["thr_example_old"]);
});

test("checkWorktreesOnHost runs real git status --porcelain cleanly without leaking filenames", async () => {
  const repo = await mkdtemp(join(tmpdir(), "looptender-real-git-"));
  const nonRepo = await mkdtemp(join(tmpdir(), "looptender-non-git-"));
  try {
    await execFileAsync("git", ["init", repo]);
    const cleanRes = await checkWorktreesOnHost({ paths: [repo, nonRepo] });
    const byPathClean = new Map(cleanRes.results.map(r => [r.path, r]));
    assert.deepEqual(byPathClean.get(repo), { path: repo, status: "clean", changedFiles: 0 });
    assert.deepEqual(byPathClean.get(nonRepo), { path: nonRepo, status: "unverified", changedFiles: 0 });

    await writeFile(join(repo, "untracked-example.txt"), "example\n");
    const dirtyRes = await checkWorktreesOnHost({ paths: [repo] });
    assert.deepEqual(dirtyRes.results, [{ path: repo, status: "dirty", changedFiles: 1 }]);
    assert.ok(!JSON.stringify(dirtyRes).includes("untracked-example.txt"));
  } finally {
    await rm(repo, { recursive: true, force: true });
    await rm(nonRepo, { recursive: true, force: true });
  }
});
