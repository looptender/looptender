import { z } from "zod";

export const MAX_NOTE_BYTES = 8 << 10;
export const REQUEST_THREAD = /^thr_[A-Za-z0-9_-]{1,128}$/;
export const declarationSchema = z.enum(["complete", "await-user"]);
export type Declaration = z.infer<typeof declarationSchema>;
export const requestViaSchema = z.enum(["bb-plugin", "bb-plugin-tool"]);
export type RequestVia = z.infer<typeof requestViaSchema>;

export const threadRequestInput = z.object({
  bin: z.string().min(1).max(4096),
  configPath: z.string().min(1).max(4096),
  declaration: declarationSchema,
  via: requestViaSchema,
  threadId: z.string().regex(REQUEST_THREAD),
  note: z.string().max(MAX_NOTE_BYTES),
});
export type ThreadRequest = z.infer<typeof threadRequestInput>;
export const threadRequestAnswer = z.object({ outcome: z.enum(["requested", "refused", "unknown"]), text: z.string().min(1).max(1000) });
export type ThreadRequestAnswer = z.infer<typeof threadRequestAnswer>;

export const REQUEST_USAGE = "Usage: bb looptender complete [--note TEXT] | bb looptender await-user [--note TEXT]\nEach asks for the loop that runs in this thread, and takes no loop name.";
export const REQUEST_CALLER = "BB does not confirm which thread ran this command, and looptender's records say so.";
export const REQUEST_CHECK = "Check it with bb looptender status.";
export const REQUEST_UNKNOWN = "The outcome is unknown: no answer came back that says whether a request was left. It was not tried again. Run bb looptender status and read this loop's line before asking again.";
export const REQUEST_TOO_OLD = "The looptender on the loop's device is too old to take a request from a BB thread, so nothing was requested. Update it to v0.7.0 or later. The plugin does not run the direct command instead.";
export const REQUEST_NO_THREAD = "BB named no thread for this command, so nothing was requested. It works only inside the BB thread the loop runs in. A person can run looptender complete or looptender await-user for the loop from an ordinary terminal.";
export const REQUEST_NO_LOOP = "No loop this plugin knows runs in this thread now, so nothing was requested. A lane, an earlier thread after a handoff, and a thread whose loop now runs elsewhere cannot ask. If the thread's card offers Attach for a registered loop, a person can attach it there first.";
export const REQUEST_SEVERAL = "More than one loop this plugin knows runs in this thread, so nothing was requested. A person can run the command for the right loop from an ordinary terminal.";
export const REQUEST_UNREADABLE = "Not every loop this plugin knows could be read, so it cannot tell which one runs in this thread, and nothing was requested. Run bb looptender status, then ask again, or tell the person.";

export function parseRequestNote(args: string[]): string | null {
  if (args.length === 0) return "";
  if (args.length === 2 && args[0] === "--note") return args[1]!;
  if (args.length === 1 && args[0]!.startsWith("--note=")) return args[0]!.slice("--note=".length);
  return null;
}
