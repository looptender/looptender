import { z } from "zod";
import { REQUEST_CHECK, declarationSchema, type ThreadRequestAnswer } from "./thread-request-contract.ts";

export const AGENT_REQUEST_TOOL = "looptender_ask_for_this_loop";

export const agentRequestParams = z.object({
  request: declarationSchema.describe("complete: all authorized work of the loop is done. await-user: all remaining authorized work needs a person."),
  note: z.string().optional().describe("One or two sentences for the person: what was finished, or the question they have to answer."),
}).strict();
export type AgentRequestParams = z.infer<typeof agentRequestParams>;

export const AGENT_REQUEST_DESCRIPTION = "Ask for the Looptender loop that runs in this thread to be marked complete, or to be held for a person. It only leaves a request: the loop's supervisor records it at its next check or refuses it, and a stop, pause, hold or change wins. It acts for this thread's own loop only and takes no thread or loop name.";

export const AGENT_REQUEST_INSTRUCTIONS = `When a Looptender loop runs in this thread and all its authorized work is done, or all that is left needs a person, and the sandbox refuses looptender complete or looptender await-user, call ${AGENT_REQUEST_TOOL} once. "requested" does not mean recorded: do not say the loop is complete or held until its status shows it. After an unknown outcome, read the status before asking again. Report a refusal to the person; do not work around it.`;

export const AGENT_REQUEST_CALLER = "BB supplied this thread to the plugin's tool. looptender did not check that, and its records say so.";
export const AGENT_REQUEST_LOADING = "Looptender is still loading, so nothing was requested.";
export const AGENT_REQUEST_CHECK = `${REQUEST_CHECK} If that command cannot reach BB, the person can see the request on this thread's card.`;

export function agentRequestResult(answer: ThreadRequestAnswer): { content: { type: "text"; text: string }[]; isError?: true } {
  if (answer.outcome === "requested") return { content: [{ type: "text", text: `${answer.text}\n${AGENT_REQUEST_CHECK} ${AGENT_REQUEST_CALLER}` }] };
  return { content: [{ type: "text", text: answer.text }], isError: true };
}
