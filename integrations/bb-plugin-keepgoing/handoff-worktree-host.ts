import { stat } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { execProgram } from "./executable.ts";
import { worktreeHostInput, worktreeHostResult } from "./handoff-workflow-contract.ts";
import type { z } from "zod";

export type GitStatusRun = (path: string, signal?: AbortSignal) => Promise<{ code: number; stdout: string; timedOut: boolean }>;

const GIT_STATUS_TIMEOUT_MS = 10_000;
const GIT_STATUS_MAX_BUFFER = 256 * 1024;

export const defaultGitStatusRun: GitStatusRun = (path, signal) =>
  execProgram("git", ["-C", path, "status", "--porcelain"], {
    timeout: GIT_STATUS_TIMEOUT_MS,
    maxBuffer: GIT_STATUS_MAX_BUFFER,
    ...(signal ? { signal } : {}),
  }).then(({ error, stdout }) => ({
    code: error ? (typeof error.code === "number" && error.code !== 0 ? error.code : 1) : 0,
    stdout,
    timedOut: !!error && error.killed === true,
  }));

/**
 * Inspect each server-verified child worktree path with `git -C <path> status --porcelain`.
 * Strictly bounded, zero shell interpolation, never returns filenames/diffs/stderr,
 * and fails closed ("unverified") on any error, timeout, or non-directory path.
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
      const st = await stat(path);
      if (!st.isDirectory()) {
        results.push({ path, status: "unverified", changedFiles: 0 });
        continue;
      }
      const res = await runGit(path, signal);
      if (res.timedOut || res.code !== 0) {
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
