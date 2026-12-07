export const SECTION_NAME = "Looptender";

export type Placement = "off" | "child" | "leave" | "assign";

export function decidePlacement(input: { enabled: boolean; parentThreadId: string | null; sectionId: string | null; archived: boolean }): Placement {
  if (!input.enabled) return "off";
  if (input.parentThreadId) return "child";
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
  let pending: Promise<string> | undefined;
  const sectionId = (): Promise<string> => {
    pending ??= (async () => {
      const named = (await d.sections()).filter(s => s.name === SECTION_NAME).sort((a, b) => a.createdAt - b.createdAt);
      return named[0]?.id ?? (await d.createSection(SECTION_NAME)).id;
    })().finally(() => { pending = undefined; });
    return pending;
  };
  return {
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
