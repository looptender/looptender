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
 * Whether a held earlier loop may be continued is looptender's decision,
 * not this plugin's: `init --succeeds` judges it (the succession guard)
 * under the earlier loop's locks, at the preview and again at creation, and
 * reports a refusal in structured form (setup-contract.ts). The plugin
 * shows that refusal and never passes the person's override.
 */

/**
 * A looptender older than this plugin does not know --succeeds-via or
 * --via, and refuses them as a usage error. The plugin never retries
 * without them: that would record the continuation as a person's, or the
 * move as an unattributed one. It says so instead.
 */
export const tooOldToContinue = "The looptender on this host did not accept the argument this plugin uses to record that a continuation was asked through the plugin; it is probably older than the plugin. The plugin does not continue a loop without that record, so nothing was created. Install the looptender build that matches this plugin, or continue the loop from an ordinary terminal.";
export const tooOldToMove = "The looptender on this host did not accept the argument this plugin uses to record that a move was asked through the plugin; it is probably older than the plugin. Nothing was moved, and the saved move request was removed. Install the looptender build that matches this plugin, or move the loop from an ordinary terminal.";
export const tooOldToRecover = "The looptender on this host did not accept the argument this plugin uses to record that a move was asked through the plugin; it is probably older than the plugin. Nothing was recovered; the saved move request is kept. Install the looptender build that matches this plugin, or recover the move from an ordinary terminal.";
