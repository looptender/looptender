// Puts a thread a person just put under supervision through this plugin
// (Add to Looptender, Continue existing, Continue <loop> here, or the New
// thread screen) into BB's "Looptender" thread section, creating the section
// when it is missing. It moves that one thread and nothing else: never a
// child lane (lanes follow their parent in the sidebar), never a thread a
// person already placed in a section, and never any thread when a loop is
// superseded, paused, completed or removed. looptender never modifies the
// conversation it leaves, and archiving stays a person's action. A failure
// never fails or delays setup, and is reported once per plugin session.

export const SECTION_NAME = "Looptender";

export type Placement = "off" | "child" | "leave" | "assign";

/** The pure decision for one thread. */
export function decidePlacement(input: { enabled: boolean; parentThreadId: string | null; sectionId: string | null; archived: boolean }): Placement {
  if (!input.enabled) return "off";
  if (input.parentThreadId) return "child";
  // Already in a section (a person's choice, or Looptender itself), or archived: left alone.
  if (input.sectionId || input.archived) return "leave";
  return "assign";
}

export interface SectionDeps {
  enabled(): Promise<boolean>;
  thread(threadId: string): Promise<{ parentThreadId: string | null; sectionId: string | null; archived: boolean }>;
  sections(): Promise<{ id: string; name: string; createdAt: number }[]>;
  createSection(name: string): Promise<{ id: string }>;
  assign(threadId: string, sectionId: string): Promise<void>;
  report(message: string): void;
}

export function createThreadPlacer(d: SectionDeps) {
  let reported = false;
  // One section lookup or creation at a time, so two setups at once never
  // create two sections.
  let pending: Promise<string> | undefined;
  const sectionId = (): Promise<string> => {
    pending ??= (async () => {
      const named = (await d.sections()).filter(s => s.name === SECTION_NAME).sort((a, b) => a.createdAt - b.createdAt);
      return named[0]?.id ?? (await d.createSection(SECTION_NAME)).id;
    })().finally(() => { pending = undefined; });
    return pending;
  };
  return {
    /** Never throws; resolves to what was decided, or "failed". */
    place: async (threadId: string): Promise<Placement | "failed"> => {
      try {
        const t = await d.thread(threadId);
        const decision = decidePlacement({ enabled: await d.enabled(), ...t });
        if (decision !== "assign") return decision;
        await d.assign(threadId, await sectionId());
        return "assign";
      } catch (error) {
        if (!reported) {
          reported = true;
          d.report(`Could not put a thread under supervision into the "${SECTION_NAME}" thread section (${error instanceof Error ? error.name : "error"}); its setup is unaffected. Later failures in this plugin session are not reported again.`);
        }
        return "failed";
      }
    },
  };
}
