import { z } from "zod";

// Whole-command display budget, in UTF-8 bytes. Even worst-case JSON escaping
// is at most 24 KiB before its envelope, within the existing 1 MiB status capture; no transport limit
// is raised. This is not a shell parser or permission to execute the command.
export const FRESHNESS_COMMAND_MAX_BYTES = 4096;
export const commandUnavailableSchema = z.enum(["too_large", "invalid"]);
type CommandUnavailable = z.infer<typeof commandUnavailableSchema>;

export function freshnessCommandProblem(value: unknown): CommandUnavailable | undefined {
  if (typeof value !== "string" || !value.trim() || /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/.test(value)) return "invalid";
  // TextEncoder would replace lone surrogates, so refuse instead of changing bytes.
  for (const character of value) {
    const point = character.codePointAt(0)!;
    if (point >= 0xd800 && point <= 0xdfff) return "invalid";
  }
  if (new TextEncoder().encode(value).byteLength > FRESHNESS_COMMAND_MAX_BYTES) return "too_large";
  return undefined;
}

export const freshnessCommandSchema = z.string().refine(value => freshnessCommandProblem(value) === undefined, "Invalid or oversized whole freshness command");

export function projectFreshnessCommand(value: unknown): { command?: string; commandUnavailable?: CommandUnavailable } {
  if (value === undefined) return {};
  const problem = freshnessCommandProblem(value);
  return problem ? { commandUnavailable: problem } : { command: value as string };
}

export function freshnessCommandGuidance(reason: CommandUnavailable): string {
  const why = reason === "too_large" ? `it exceeds ${FRESHNESS_COMMAND_MAX_BYTES} UTF-8 bytes` : "it is malformed";
  return `Command omitted because ${why}. Inspect looptender status --json for this loop in a terminal and review the complete command before using it.`;
}
