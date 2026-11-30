import { z } from "zod";

/**
 * The app form's marker: a COOPERATIVE caller marker, not a security
 * boundary and not proof of a person.
 *
 * BB tells an RPC handler only that its caller is a "client": a click in
 * BB's app, the `bb` CLI and an agent's `bb plugin rpc call` look the same,
 * and no calling thread is given (SDK 0.6.104, `experimental_caller`). Two
 * of this plugin's actions are a person's in looptender, and the plugin can
 * only carry them out by running looptender with an identity that is not
 * the caller's:
 *
 * - continuing an earlier loop (`setup` preview and create with `succeeds`):
 *   looptender takes a succession only from the earlier loop's owner or a
 *   person, and the plugin runs it with no BB thread identity;
 * - moving a loop to another thread (`transfer` apply and recover): the
 *   plugin runs it as the destination thread taking ownership.
 *
 * The app's own forms send this marker, naming the action and, for the
 * step that changes something, the preview ticket it acts on. A call
 * without it is refused, with where a person does it instead. That stops a
 * caller that does not set out to get round it: an agent that finds the
 * method and calls it as offered. It can be forged, so it is no barrier to
 * a caller that sets out to get round it. What the plugin records is therefore "asked through the BB
 * plugin's app form", never "a person" (`--succeeds-via`, `--via`).
 */
export const appFormSchema = z.object({
  form: z.enum(["continue", "move", "recover"]),
  // The ticket the form acts on: the preview ticket for create and apply,
  // the recovery ticket a saved move was offered for recover.
  ticket: z.string().min(1).max(200).optional(),
}).strict();
export type AppForm = z.infer<typeof appFormSchema>;

/** How a call that reached a person's action was asked for, as looptender records it. */
export const VIA_APP_FORM = "bb-plugin-form" as const;

/** Whether the call carries the app form's marker for this action and, when one is given, this ticket. */
export function fromAppForm(marker: AppForm | undefined, form: AppForm["form"], ticket?: string): boolean {
  if (!marker || marker.form !== form) return false;
  return ticket === undefined || marker.ticket === ticket;
}

const terminal = "From an ordinary terminal, not one BB opened on a thread";

/** What a continue call without the marker is told: a person's action, where it is done instead. */
export function continueByPerson(earlierConfig: string): string {
  return "Continuing an earlier loop is a person's action, taken in the Add to Looptender form in BB's app or from a terminal. " +
    "This call did not come from that form, so nothing was created. " +
    `${terminal}, set up the new loop, then run looptender archive -c ${JSON.stringify(earlierConfig)} --succeeded-by <the new loop's configuration>.`;
}

/** What a move or recovery call without the marker is told. */
export function moveByPerson(config: string, from: string, to: string, recovering: boolean): string {
  const what = recovering ? "Recovering a move" : "Moving a loop to another thread";
  const how = recovering
    ? `run looptender status -c ${JSON.stringify(config)} to see the pending move, then looptender transfer recover -c ${JSON.stringify(config)} --id <its ID>.`
    : `run looptender transfer preview -c ${JSON.stringify(config)} --thread ${to}, then looptender transfer apply -c ${JSON.stringify(config)} --from ${from} --thread ${to}.`;
  return `${what} is a person's action, taken in the looptender card in BB's app or from a terminal. This call did not come from that form, so nothing was moved. ${terminal}, ${how}`;
}

/**
 * Why an earlier loop must not be continued through this plugin at all,
 * marker or not: a new loop starts with fresh limits and counters and none
 * of its holds. Read from the earlier loop's `status --json`, structured
 * fields only. A loop held for a refused or restricted turn, with an
 * unexplained error or outcome, at a loop-wide or usage limit, or awaiting
 * a person stays where it is until a person resolves it.
 */
export const predecessorHolds = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress", "limit_wait", "awaiting_person"] as const;
export type PredecessorHold = (typeof predecessorHolds)[number];

const obj = (v: unknown): Record<string, unknown> | undefined => typeof v === "object" && v !== null && !Array.isArray(v) ? v as Record<string, unknown> : undefined;

/** The first reason the earlier loop cannot be continued here, or null. An unreadable answer is a reason. */
export function predecessorHold(status: unknown): PredecessorHold | null {
  const s = obj(status);
  const control = obj(s?.control), state = obj(s?.state);
  if (!s || !control || typeof s.controlState !== "string") return "unavailable";
  if (Array.isArray(s.unreadable) && s.unreadable.length > 0) return "unavailable";
  const question = obj(control.question)?.kind;
  if (question === "restricted" || (typeof state?.declineHeldTarget === "string" && state.declineHeldTarget !== "")) return "restricted";
  if (question === "refused") return "refused";
  const streak = obj(state?.refusals)?.streak;
  if (typeof streak === "number" && streak > 0) return "refusal_unrecovered";
  if (state?.newThreadIntent != null || (Array.isArray(control.briefHold) && control.briefHold.length > 0)) return "unknown_outcome";
  if (state?.lastState === "error") return "error";
  if (s.deadlineReached === true) return "deadline";
  if (obj(s.sendAllowance)?.reached === true) return "send_limit";
  if (obj(s.noProgress)?.availability === "flagged") return "no_progress";
  if (s.limitWait != null) return "limit_wait";
  if (control.awaitingUser === true || s.controlState === "awaiting user") return "awaiting_person";
  return null;
}

const holdText: Record<PredecessorHold, string> = {
  unavailable: "its status could not be read, so a refused turn, a reached limit or a person's question cannot be ruled out",
  awaiting_person: "it is waiting for a person",
  restricted: "it is held because the provider denied permission for the request or the account",
  refused: "it is held with a question after a long streak of declined turns",
  refusal_unrecovered: "its latest turn was declined and no turn has finished since without a refusal",
  unknown_outcome: "a conversation it was creating, or a brief it was sending, has no recorded outcome",
  error: "its last observed state is an error",
  deadline: "its deadline has passed",
  send_limit: "its send limit is spent",
  no_progress: "its no-progress timeout passed without Git progress",
  limit_wait: "it is waiting out a usage limit",
};

/** What a continue call is told when the earlier loop is held for one of these. Fixed text and the loop's name only. */
export function predecessorHeldMessage(loop: string, hold: PredecessorHold): string {
  return `looptender does not continue loop ${loop} from this plugin: ${holdText[hold]}. A new loop would start with fresh limits and counters and none of its holds. Nothing was created. A person reviews loop ${loop} and resolves it from the looptender panel or a terminal outside BB.`;
}
