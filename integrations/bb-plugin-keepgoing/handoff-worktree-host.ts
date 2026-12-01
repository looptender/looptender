import { lstat, realpath } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { execProgram } from "./executable.ts";
import { worktreeHostInput, worktreeHostResult } from "./handoff-workflow-contract.ts";
import type { z } from "zod";

export type GitStatusRun = (
  path: string,
  signal?: AbortSignal,
) => Promise<{ code: number; stdout: string; toplevel?: string; timedOut: boolean }>;

const GIT_STATUS_TIMEOUT_MS = 10_000;
const GIT_TOPLEVEL_MAX_BUFFER = 64 * 1024;
const GIT_STATUS_MAX_BUFFER = 256 * 1024;

export const defaultGitStatusRun: GitStatusRun = async (path, signal) => {
  const top = await execProgram("git", ["-C", path, "rev-parse", "--show-toplevel"], {
    timeout: GIT_STATUS_TIMEOUT_MS,
    maxBuffer: GIT_TOPLEVEL_MAX_BUFFER,
    ...(signal ? { signal } : {}),
  });
  if (top.error) {
    return {
      code: typeof top.error.code === "number" && top.error.code !== 0 ? top.error.code : 1,
      stdout: "",
      timedOut: top.error.killed === true,
    };
  }
  const toplevel = top.stdout.trim();
  if (!toplevel) {
    return { code: 1, stdout: "", timedOut: false };
  }
  const st = await execProgram("git", ["-C", path, "status", "--porcelain"], {
    timeout: GIT_STATUS_TIMEOUT_MS,
    maxBuffer: GIT_STATUS_MAX_BUFFER,
    ...(signal ? { signal } : {}),
  });
  return {
    code: st.error ? (typeof st.error.code === "number" && st.error.code !== 0 ? st.error.code : 1) : 0,
    stdout: st.stdout,
    toplevel,
    timedOut: !!st.error && st.error.killed === true,
  };
};

/**
 * Inspect each server-verified descendant worktree root with:
 *   1. `lstat` (refusing symlinks and non-directories)
 *   2. `git -C <path> rev-parse --show-toplevel` matching `realpath(path)`
 *      (refusing subdirectories that would walk up to an unrelated parent `.git`)
 *   3. `git -C <path> status --porcelain`
 * Strictly bounded, zero shell interpolation, never returns filenames/diffs/stderr,
 * and fails closed ("unverified") on any error, timeout, symlink, or non-root path.
 */
export async function checkWorktreesOnHost(
  raw: z.infer<typeof worktreeHostInput>,
  signal?: AbortSignal,
  runGit: GitStatusRun = defaultGitStatusRun,
): Promise<z.infer<typeof worktreeHostResult>> {
  const { paths } = worktreeHostInput.parse(raw);
  const results: z.infer<typeof worktreeHostResult>["results"] = [];
  for (const path of paths) {
    if (signal?.aborted) {
      results.push({ path, status: "unverified", changedFiles: 0 });
      continue;
    }
    if (!isAbsolute(path)) {
      results.push({ path, status: "unverified", changedFiles: 0 });
      continue;
    }
    try {
      const lst = await lstat(path);
      if (lst.isSymbolicLink() || !lst.isDirectory()) {
        results.push({ path, status: "unverified", changedFiles: 0 });
        continue;
      }
      const real = await realpath(path);
      const res = await runGit(path, signal);
      if (res.timedOut || res.code !== 0 || !res.toplevel || !isAbsolute(res.toplevel)) {
        results.push({ path, status: "unverified", changedFiles: 0 });
        continue;
      }
      const topReal = await realpath(res.toplevel);
      if (topReal !== real) {
        results.push({ path, status: "unverified", changedFiles: 0 });
        continue;
      }
      const lines = res.stdout.split(/\r?\n/).filter(l => l.trim().length > 0);
      results.push({
        path,
        status: lines.length > 0 ? "dirty" : "clean",
        changedFiles: Math.min(10_000, lines.length),
      });
    } catch {
      results.push({ path, status: "unverified", changedFiles: 0 });
    }
  }
  return worktreeHostResult.parse({ results });
}
