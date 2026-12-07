import { execFile, type ExecFileOptions } from "node:child_process";

export const DEFAULT_PROGRAM = "looptender";
const EARLIER_PROGRAM = "keepgoing";

export function alternateProgram(bin: string): string | null {
  if (bin === DEFAULT_PROGRAM) return EARLIER_PROGRAM;
  if (bin === EARLIER_PROGRAM) return DEFAULT_PROGRAM;
  return null;
}

export function configuredProgram(settings: { looptenderPath?: string; keepgoingPath?: string }): string {
  return settings.looptenderPath?.trim() || settings.keepgoingPath?.trim() || DEFAULT_PROGRAM;
}

export type ExecResult = { error: (Error & { code?: unknown; killed?: boolean }) | null; stdout: string; stderr: string };

export function execProgram(bin: string, args: string[], options: ExecFileOptions & { input?: string }): Promise<ExecResult> {
  const once = (name: string) => new Promise<ExecResult>((resolve) => {
    const { input, ...opts } = options;
    const child = execFile(name, args, { ...opts, encoding: "utf8" }, (error, stdout, stderr) => {
      resolve({ error: error as ExecResult["error"], stdout: String(stdout), stderr: String(stderr) });
    });
    if (input !== undefined) {
      child.stdin?.on("error", () => { });
      child.stdin?.end(input);
    }
  });
  return once(bin).then((r) => {
    const other = alternateProgram(bin);
    return r.error?.code === "ENOENT" && other !== null ? once(other) : r;
  });
}
