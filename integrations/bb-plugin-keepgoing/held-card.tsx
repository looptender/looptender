import type { LoopView } from "./server";

const WHERE = "in Looptender Studio's Needs you list (looptender panel --studio, opened outside BB), or from a terminal outside BB with looptender resume";

const WAIT_FOR: Record<string, string> = { "host-session": "the login session", network: "the network", time: "a time", "limit-reset": "a usage-limit reset" };
export const waitFor = (until: string): string => WAIT_FOR[until.split(":")[0]!] ?? "a condition";

export const isObserved = (loop: LoopView): boolean => !!loop.details?.observed || loop.details?.targetAdapter === "sessionpipe";

export function heldSentence(loop: LoopView): string | null {
  if (loop.details?.deadline?.reached === true && loop.controlState !== "enabled") return "Deadline reached. Review loop.limits.deadline in this loop's configuration before resuming. Resume cannot change the deadline; existing holds remain.";
  if (loop.details?.wait && loop.controlState === "awaiting user") return `Waiting for ${waitFor(loop.details.wait.until)}. It carries on by itself; nothing to do.`;
  if (isObserved(loop)) {
    const wakes = !!loop.details?.observedWakes;
    switch (loop.controlState) {
      case "enabled": return null;
      case "awaiting user": return wakes
        ? `Held for you. Resume checking (nothing is sent by resuming; idle wakes continue afterwards) ${WHERE}.`
        : `Held for you. Resume checking (nothing is sent) ${WHERE}.`;
      case "paused": return wakes
        ? `Paused. Resume checking (idle wakes continue afterwards) ${WHERE}.`
        : `Paused. Resume checking (nothing is sent) ${WHERE}.`;
      case "stop requested": return wakes
        ? `Stop requested (checking ends; session is left alone). Resume checking ${WHERE}.`
        : `Stop requested (checking ends; session is left alone). Resume checking (nothing is sent) ${WHERE}.`;
      case "completed": return `Completion declared for this loop. Project and current thread work are not verified; new messages do not clear this hold. Review the configured task, routes, limits and other holds before a person resumes checking ${WHERE}; resume clears other holds too.`;
      case "disabled": return "Switched off. Turn it on from the looptender panel (looptender panel), or from a terminal outside BB with looptender enable.";
      default: return wakes ? `Held. Resume checking ${WHERE}.` : `Held. Resume checking (nothing is sent) ${WHERE}.`;
    }
  }
  switch (loop.controlState) {
    case "enabled": return null;
    case "awaiting user": return `Held for you. Resume it ${WHERE}.`;
    case "paused": return `Paused. Resume it ${WHERE}.`;
    case "stop requested": return `Stop requested. It stays stopped until a person resumes it ${WHERE}; resuming lifts the stop.`;
    case "completed": return `Completion declared for this loop. Project and current thread work are not verified; new messages do not clear this hold. Review the configured task, routes, limits and other holds before a person resumes it ${WHERE}; resume clears other holds too.`;
    case "disabled": return "Switched off. Turn it on from the looptender panel (looptender panel), or from a terminal outside BB with looptender enable.";
    default: return `Held. Resume it ${WHERE}.`;
  }
}

export const isWait = (loop: LoopView): boolean => !!loop.details?.wait && loop.controlState === "awaiting user";

export const resumeCommand = (loop: LoopView): string => `looptender resume -c ${JSON.stringify(loop.configPath)}`;

export function phoneResumeUrl(_loop: LoopView): string | undefined {
  return undefined;
}

export const isHttps = (url: string | undefined): url is string => { try { return !!url && new URL(url).protocol === "https:"; } catch { return false; } };

export function PhoneResumeLink({ loop, url = phoneResumeUrl(loop) }: { loop: LoopView; url?: string }) {
  return isHttps(url) ? <a data-kg="link" href={url} target="_blank" rel="noreferrer noopener" className="kg-t">Resume from your phone</a> : null;
}
