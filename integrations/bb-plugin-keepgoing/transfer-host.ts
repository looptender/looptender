import { publishReference } from "./registry-host.ts";
import { z } from "zod";
import { transferHostInput } from "./transfer-contract.ts";
import { execute, type Execute } from "./setup-host.ts";
import { refusesFlag } from "./client-flag.ts";
export function transferOnHost(input: z.infer<typeof transferHostInput>, signal?: AbortSignal, run: Execute = execute) {
  const { bin, record, destination, operation, recoveryId, via } = transferHostInput.parse(input);
  if (record.hostId !== destination.hostId || record.environmentId !== destination.environmentId || record.projectId !== destination.projectId || record.provider !== destination.provider || record.project !== destination.project || record.threadId === destination.threadId) throw new Error("Unsupported transfer scope");
  const args = ["transfer", operation, "-c", record.configPath, "--json"];
  // A move made here is recorded as asked through the BB plugin, never as a
  // person's: the plugin cannot tell who called it (app-form.ts).
  if (operation !== "preview") args.push("--via", via ?? "bb-plugin");
  if (operation === "recover") {
    if (!recoveryId) throw new Error("Recovery identity required");
    args.push("--id", recoveryId, "--take-over");
  } else {
    args.push("--thread", destination.threadId);
    if (operation === "apply") args.push("--from", record.threadId, "--take-over");
  }
  return run(bin, args, "", destination.threadId, signal).then(async result => {
    // A CLI too old to know --via refuses it as a usage error with nothing
    // printed. Never asked again without it (app-form.ts).
    if (operation !== "preview" && refusesFlag({ code: result.code, emptyStdout: result.emptyStdout ?? false, timedOut: result.timedOut ?? false })) return { code: result.code, data: null, tooOld: true as const };
    const committed = z.object({ outcome: z.literal("applied"), id: z.string().regex(/^move_[0-9a-f]{32}$/), from: z.literal(record.threadId), to: z.literal(destination.threadId), awaitingUser: z.literal(true), ownerGeneration: z.number().int().positive().safe() }).safeParse(result.data);
    if (operation !== "preview" && result.code === 0 && committed.success) return { ...result, registration: await publishReference(bin, record.configPath, destination.threadId, destination.provider, signal, run) };
    return result;
  });
}
