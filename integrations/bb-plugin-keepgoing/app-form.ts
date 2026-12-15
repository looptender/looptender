import { z } from "zod";

export const appFormSchema = z.object({
  form: z.enum(["add", "continue", "move", "recover"]),
  ticket: z.string().min(1).max(200).optional(),
}).strict();
export type AppForm = z.infer<typeof appFormSchema>;

export const VIA_APP_FORM = "bb-plugin-form" as const;

export function fromAppForm(marker: AppForm | undefined, form: AppForm["form"], ticket?: string): boolean {
  if (!marker || marker.form !== form) return false;
  return ticket === undefined || marker.ticket === ticket;
}

const terminal = "From an ordinary terminal, not one BB opened on a thread";

export function continueByPerson(earlierConfig: string): string {
  return "Continuing an earlier loop is a person's action, taken in the Add to Looptender form in BB's app or from a terminal. " +
    "This call did not come from that form, so nothing was created. " +
    `${terminal}, set up the new loop, then run looptender archive -c ${JSON.stringify(earlierConfig)} --succeeded-by <the new loop's configuration>.`;
}

export function moveByPerson(config: string, from: string, to: string, recovering: boolean): string {
  const what = recovering ? "Recovering a move" : "Moving a loop to another thread";
  const how = recovering
    ? `run looptender status -c ${JSON.stringify(config)} to see the pending move, then looptender transfer recover -c ${JSON.stringify(config)} --id <its ID>.`
    : `run looptender transfer preview -c ${JSON.stringify(config)} --thread ${to}, then looptender transfer apply -c ${JSON.stringify(config)} --from ${from} --thread ${to}.`;
  return `${what} is a person's action, taken in the looptender card in BB's app or from a terminal. This call did not come from that form, so nothing was moved. ${terminal}, ${how}`;
}

export const tooOldToContinue = "The looptender on this host did not accept the argument this plugin uses to record that a continuation was asked through the plugin; it is probably older than the plugin. The plugin does not continue a loop without that record, so nothing was created. Install the looptender build that matches this plugin, or continue the loop from an ordinary terminal.";
export const tooOldToMove = "The looptender on this host did not accept the argument this plugin uses to record that a move was asked through the plugin; it is probably older than the plugin. Nothing was moved, and the saved move request was removed. Install the looptender build that matches this plugin, or move the loop from an ordinary terminal.";
export const tooOldToRecover = "The looptender on this host did not accept the argument this plugin uses to record that a move was asked through the plugin; it is probably older than the plugin. Nothing was recovered; the saved move request is kept. Install the looptender build that matches this plugin, or recover the move from an ordinary terminal.";
