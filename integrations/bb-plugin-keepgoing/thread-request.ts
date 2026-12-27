import { execProgram, type ExecResult } from "./executable.ts";
import { EXECUTE_TIMEOUT_MS, maskLine } from "./setup-host.ts";
import { REQUEST_TOO_OLD, REQUEST_UNKNOWN, type ThreadRequest, type ThreadRequestAnswer } from "./thread-request-contract.ts";

export type RunRequest = (bin: string, args: string[], note: string, threadId: string, signal?: AbortSignal) => Promise<ExecResult>;

const runRequest: RunRequest = (bin, args, note, threadId, signal) =>
  execProgram(bin, args, { timeout: EXECUTE_TIMEOUT_MS, maxBuffer: 1 << 20, signal, env: { ...process.env, BB_THREAD_ID: threadId }, input: note });

const NOT_STARTED = new Set<unknown>(["ENOENT", "EACCES", "ENOTDIR"]);
const said = (text: string) => maskLine(text, 900);

export async function threadRequestOnHost(input: ThreadRequest, signal?: AbortSignal, run: RunRequest = runRequest): Promise<ThreadRequestAnswer> {
  const { bin, configPath, declaration, threadId, note } = input;
  const { error, stdout, stderr } = await run(bin, [declaration, "--request", "--via", "bb-plugin", "--note-stdin", "-c", configPath], note, threadId, signal);
  if (!error) return stdout.trim() ? { outcome: "requested", text: said(stdout) } : { outcome: "unknown", text: REQUEST_UNKNOWN };
  if (NOT_STARTED.has(error.code)) return { outcome: "refused", text: "The looptender program could not be started on the loop's device, so nothing was requested." };
  if (error.code === 2 && /flag provided but not defined: -(?:request|via|note-stdin)\b/.test(stderr)) return { outcome: "refused", text: REQUEST_TOO_OLD };
  if (error.code === 2 && /^config: /m.test(stderr)) return { outcome: "refused", text: "looptender could not read the loop's configuration, so nothing was requested." };
  const refusal = stderr.split("\n").find(line => /\bnothing (?:new was )?requested\b/.test(line));
  return refusal ? { outcome: "refused", text: said(refusal) } : { outcome: "unknown", text: REQUEST_UNKNOWN };
}
