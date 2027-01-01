import { lstat, realpath } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { worktreeHostInput, worktreeHostResult } from "./handoff-workflow-contract.ts";
import type { GitStatusRun } from "./private-git-read.ts";
import type { z } from "zod";

export async function checkWorktreesOnHost(
  raw: z.infer<typeof worktreeHostInput>,
  signal: AbortSignal | undefined,
  runGit: GitStatusRun,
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
