import { z } from "zod";
import { noteSchema, type SetupResult } from "./setup-contract.ts";
import { DEFAULT_BOUNDS, boundsPhrase, loopName, planBounds, sameBounds, type Bounds } from "./new-thread-contract.ts";
import { labelOf } from "./loop-label.ts";
import { blocksSecondLoop, missingText, notAttachableText, recordedText, supervises, unknownText, unreadableLoops, type Recognition } from "./attach-contract.ts";

export const AGENT_ADD_TOOL = "looptender_add_this_thread";

export const agentAddParams = z.object({
  name: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/).optional().describe("Loop name: lowercase letters, digits and hyphens. Leave it out for one made from the project folder."),
  note: noteSchema.optional().describe("One line the person said about the work, added to the loop's task. Leave it out unless the person gave one."),
}).strict();
export type AgentAddParams = z.infer<typeof agentAddParams>;

export const AGENT_ADD_DESCRIPTION = "Add this BB thread to Looptender when the person asks for it (\"add Looptender\", \"put this under Looptender\"). One call sets up a loop for this thread only, shows it on the thread's card, starts supervision and checks that it is running. If the thread already has a loop it reports it and points the person to the card; it never attaches one or makes a second loop. Do not call it unless the person asked in this conversation.";

export const AGENT_ADD_INSTRUCTIONS = `When the person asks you to add this thread to Looptender (for example "add Looptender"), call ${AGENT_ADD_TOOL} once and report its result in your own words. Do not run looptender init or start for this, and do not change this plugin's settings yourself. Do not call it without the person's request, and do not call it again after an incomplete result: tell the person the command it gave.`;

export type AgentAddOutcome = "added" | "already" | "incomplete" | "refused";
export interface AgentAddResult { outcome: AgentAddOutcome; text: string }

export interface ListedLoop { loop: string; displayName?: string; controlState: string }
export interface AgentAddDependencies {
  allowed(): Promise<boolean>;
  thread(threadId: string): Promise<{ projectId: string; parentThreadId: string | null; archived: boolean }>;
  listed(threadId: string): Promise<{ loops: ListedLoop[]; errors: number }>;
  recognize(threadId: string): Promise<{ attachable?: { registryId: string }; recognition: Recognition }>;
  project(threadId: string): Promise<string>;
  setup(input: { action: "preview" | "create" | "start"; threadId: string; name?: string; ticket?: string; mode?: "conversation"; note?: string; withGoal?: boolean }, bounds: Bounds): Promise<SetupResult>;
  verify(threadId: string): Promise<{ daemon: string; controlState: string; onCard: boolean }>;
  id(): string;
}

const NOT_ALLOWED = "Nothing was changed: adding a thread from chat is turned off on this device. The person can use Add to Looptender on this thread's card.";

export function createAgentAdd(d: AgentAddDependencies) {
  const running = new Set<string>();
  const run = async (ctx: { threadId: string; projectId: string }, params: AgentAddParams): Promise<AgentAddResult> => {
    if (!await d.allowed()) return { outcome: "refused", text: NOT_ALLOWED };
    const t = await d.thread(ctx.threadId);
    if (t.projectId !== ctx.projectId || t.archived) return { outcome: "refused", text: "Nothing was changed: this thread could not be confirmed as the one this tool was called from." };
    if (t.parentThreadId !== null) return { outcome: "refused", text: "Nothing was changed: this thread is a lane of another thread, which its parent's loop covers. A person can still set one up for it from the card's \"Set up a loop for this thread anyway\"." };

    const listed = await d.listed(ctx.threadId);
    if (listed.loops.length) {
      const names = listed.loops.map(l => `${labelOf(l, listed.loops)} (${l.controlState})`).join(", ");
      return { outcome: "already", text: `This thread is already supervised by ${names}, and it is on the thread's card. Nothing was created, started or resumed; a hold on it stays until a person resumes it.` };
    }
    if (listed.errors) return { outcome: "refused", text: "Nothing was changed: looptender could not read every loop this plugin knows of, so it cannot rule out that this thread already has one. Run bb looptender status to see which, then try again once it reads." };

    const { recognition } = await d.recognize(ctx.threadId);
    const first = recognition.recognized.find(supervises) ?? recognition.recognized[0];
    if (first) {
      const name = `${first.displayName ?? first.loop}${first.controlState ? ` (${first.controlState})` : ""}`;
      const next = first.attachable ? "A person can attach it with Attach on the thread's card." : `It cannot be attached from the card (${notAttachableText(first.reason)}).`;
      const what = supervises(first) ? "" : " It is not supervising this thread now; a person can set up a new loop from the card, where looptender's own check decides.";
      return { outcome: "already", text: `This thread already has a registered loop, ${name}. ${next}${what} Nothing was created, attached, started or resumed.` };
    }
    const { named, unknown, missing } = unreadableLoops(recognition);
    const blocking = recognition.unreadable?.find(blocksSecondLoop);
    if (blocking) return { outcome: "refused", text: `Nothing was created: the registered loop ${blocking.loop ?? blocking.registryId} is recorded for this thread but could not be read. It ${recordedText(blocking.state)}. A person can check it with looptender client status --id ${blocking.registryId}, then add this thread from its card if no other loop should supervise it.` };
    const unread = `${named.map(l => ` The registered loop ${l.loop ?? l.registryId} is also recorded for this thread but could not be read; it ${recordedText(l.state)}.`).join("")}${unknown.length ? ` ${unknownText(unknown.length)}` : ""}${missing.length ? ` ${missingText(missing.length)}` : ""}${named.length || unknown.length || missing.length ? " A person can inspect one with looptender client status --id <id>; looptender registry list shows the ids." : ""}`;

    const name = params.name ?? loopName(await d.project(ctx.threadId), d.id());
    const preview = await d.setup({ action: "preview", threadId: ctx.threadId, name, mode: "conversation", ...(params.note ? { note: params.note } : {}), withGoal: true }, DEFAULT_BOUNDS);
    if (!preview.ok || !preview.ticket || !preview.plan) return { outcome: "refused", text: `Nothing was created: ${preview.message || "the setup could not be previewed."}` };
    const planned = planBounds(preview.plan.limits);
    if (!planned || !sameBounds(planned, DEFAULT_BOUNDS)) return { outcome: "refused", text: "Nothing was created: the setup did not report the send cap and no-progress timeout it was asked for." };
    const where = `looptender status -c ${JSON.stringify(preview.plan.configPath)}`;
    const created = await d.setup({ action: "create", threadId: ctx.threadId, ticket: preview.ticket, mode: "conversation", ...(params.note ? { note: params.note } : {}), withGoal: true }, DEFAULT_BOUNDS);
    if (created.refused) return { outcome: "refused", text: created.message };
    if (!created.ok || !created.record) return { outcome: "incomplete", text: `Setting up ${name} did not finish, and it was not tried again: ${created.message} A switched-off loop may have been written. Check it with ${where}; to undo it, first run looptender registry remove --id <id> for that loop (looptender registry list shows the id), then delete the directory that holds that file. Nothing was started.` };
    if (!created.canStart) return { outcome: "incomplete", text: `${name} was created and shows on the card, but it was not started: ${created.message} Start it with Start checks on the card once that is resolved, or check it with ${where}.` };
    const started = await d.setup({ action: "start", threadId: ctx.threadId }, DEFAULT_BOUNDS);
    if (started.started !== true) return { outcome: "incomplete", text: `${name} was created and shows on the card, but its start ${started.refused || started.serviceRefused ? `was refused: ${started.message}` : "could not be confirmed, and it was not tried again"}. Check it with ${where} before starting it from the card.` };
    let seen: Awaited<ReturnType<AgentAddDependencies["verify"]>> | undefined;
    try { seen = await d.verify(ctx.threadId); } catch { seen = undefined; }
    if (!seen || seen.daemon !== "responsive" || seen.controlState !== "enabled" || !seen.onCard) return { outcome: "incomplete", text: `${name} was created and started, but the check afterwards did not confirm it${seen ? ` (daemon ${seen.daemon}, control ${seen.controlState}, ${seen.onCard ? "on the card" : "not on the card"})` : ""}. Check it with ${where}; do not start it again.` };
    return { outcome: "added", text: `Added this thread to Looptender as ${name}. Supervision is running (daemon answering, control enabled) and the thread's card shows it. ${boundsPhrase(DEFAULT_BOUNDS)} It uses this thread's own provider and model; no fallbacks were added.${unread}` };
  };
  return {
    async call(ctx: { threadId: string; projectId: string }, params: AgentAddParams): Promise<AgentAddResult> {
      if (running.has(ctx.threadId)) return { outcome: "refused", text: "Adding this thread is already under way; wait for that result. Nothing else was started." };
      running.add(ctx.threadId);
      try { return await run(ctx, params); }
      catch (error) {
        const name = error instanceof Error ? error.name : "";
        return { outcome: "incomplete", text: `Adding this thread did not finish${name === "TimeoutError" || name === "AbortError" ? " (it timed out)" : ""}, and it was not tried again. Run bb looptender status to see whether a loop was created for this thread before doing anything else.` };
      } finally { running.delete(ctx.threadId); }
    },
  };
}
