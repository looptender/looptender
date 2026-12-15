import { proposedProject, type NamingFacts } from "./coordinator-name.ts";

export const SECTION_NAME = "Looptender";

export type SectionMode = "project" | "single";

export type Placement = "off" | "child" | "leave" | "assign";

export function decidePlacement(input: { enabled: boolean; parentThreadId: string | null; sectionId: string | null; archived: boolean }): Placement {
  if (!input.enabled) return "off";
  if (input.parentThreadId) return "child";
  if (input.sectionId || input.archived) return "leave";
  return "assign";
}

export function sectionName(mode: SectionMode, facts: NamingFacts | undefined): string {
  if (mode === "single") return SECTION_NAME;
  const choice = proposedProject(facts);
  return choice.source === "none" ? SECTION_NAME : choice.project;
}

export function sectionKey(name: string): string {
  return name.toLowerCase().replace(/[\s-]+/g, "");
}

export interface SectionInfo { id: string; name: string; createdAt: number }

export function matchSection(sections: readonly SectionInfo[], name: string): string | undefined {
  const oldest = [...sections].sort((a, b) => a.createdAt - b.createdAt);
  return oldest.find(s => s.name === name)?.id ?? oldest.find(s => sectionKey(s.name) === sectionKey(name))?.id;
}

export interface SectionDeps {
  mode(): Promise<SectionMode | "off">;
  thread(threadId: string): Promise<{ parentThreadId: string | null; sectionId: string | null; archived: boolean }>;
  facts(threadId: string): Promise<NamingFacts | undefined>;
  sections(): Promise<SectionInfo[]>;
  createSection(name: string): Promise<{ id: string }>;
  assign(threadId: string, sectionId: string): Promise<void>;
  report(message: string): void;
}

export function createThreadPlacer(d: SectionDeps) {
  let reported = false;
  const pending = new Map<string, Promise<string>>();
  const sectionId = (name: string): Promise<string> => {
    const key = sectionKey(name);
    let found = pending.get(key);
    if (!found) {
      found = (async () => matchSection(await d.sections(), name) ?? (await d.createSection(name)).id)().finally(() => { pending.delete(key); });
      pending.set(key, found);
    }
    return found;
  };
  return {
    place: async (threadId: string): Promise<Placement | "failed"> => {
      try {
        const mode = await d.mode();
        const t = await d.thread(threadId);
        const decision = decidePlacement({ enabled: mode !== "off", ...t });
        if (decision !== "assign" || mode === "off") return decision;
        const name = sectionName(mode, mode === "project" ? await d.facts(threadId) : undefined);
        await d.assign(threadId, await sectionId(name));
        return "assign";
      } catch (error) {
        if (!reported) {
          reported = true;
          d.report(`Could not put a thread under supervision into its sidebar section (${error instanceof Error ? error.name : "error"}); its setup is unaffected. Later failures in this plugin session are not reported again.`);
        }
        return "failed";
      }
    },
  };
}
