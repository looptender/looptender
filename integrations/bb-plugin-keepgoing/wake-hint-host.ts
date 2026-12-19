import { z } from "zod";
import { execProgram, type ExecResult } from "./executable.ts";
import { wakeHintHostInput, wakeHintVerdictSchema, type WakeHintHostInput, type WakeHintHostOutput } from "./wake-hint-contract.ts";

export const WAKE_HINT_TIMEOUT_MS = 5_000;

export type WakeHintExec = (bin: string, args: string[], signal?: AbortSignal) => Promise<ExecResult>;

const defaultExec: WakeHintExec = (bin, args, signal) =>
  execProgram(bin, args, { timeout: WAKE_HINT_TIMEOUT_MS, maxBuffer: 65_536, ...(signal ? { signal } : {}) });

const hintJsonSchema = z.object({
  verdict: wakeHintVerdictSchema.optional(),
}).passthrough();

const unsupportedHintPattern = /unknown command|unknown subcommand|flag provided but not defined/i;

export function wakeHintArgs(configPath: string, eventId?: string): string[] {
  const args = ["hint", "-c", configPath, "--source", "bb_plugin"];
  if (eventId !== undefined) args.push("--event-id", eventId);
  args.push("--json");
  return args;
}

export async function wakeHintOnHost(
  input: WakeHintHostInput,
  signal?: AbortSignal,
  run: WakeHintExec = defaultExec,
): Promise<WakeHintHostOutput> {
  const parsed = wakeHintHostInput.parse(input);
  const args = wakeHintArgs(parsed.configPath, parsed.eventId);
  try {
    const res = await run(parsed.bin, args, signal);
    if (!res.error) {
      let verdict: z.infer<typeof wakeHintVerdictSchema> | undefined;
      try {
        const parsedJson = hintJsonSchema.safeParse(JSON.parse(res.stdout));
        if (parsedJson.success) verdict = parsedJson.data.verdict;
      } catch { }
      return { ok: true, ...(verdict ? { verdict } : {}) };
    }
    const code = typeof res.error.code === "number" ? res.error.code : 1;
    const unsupported = unsupportedHintPattern.test(res.stderr) || (code === 2 && res.stdout.trim() === "" && !res.error.killed);
    return unsupported ? { ok: false, unsupported: true } : { ok: false };
  } catch {
    return { ok: false };
  }
}
