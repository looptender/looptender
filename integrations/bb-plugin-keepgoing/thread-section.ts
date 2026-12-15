import { proposedProject, type NamingFacts } from "./coordinator-name.ts";

export const SECTION_NAME = "Looptender";

export type SectionMode = "project" | "single";

export type Placement = "off" | "child" | "leave" | "unnamed" | "assign";

export function decidePlacement(input: { enabled: boolean; parentThreadId: string | null; sectionId: string | null; archived: boolean }): Placement {
  if (!input.enabled) return "off";
  if (input.parentThreadId) return "child";
  if (input.sectionId || input.archived) return "leave";
  return "assign";
}

export function sectionName(mode: SectionMode, facts: NamingFacts | undefined): string | undefined {
  if (mode === "single") return SECTION_NAME;
  const choice = proposedProject(facts);
  return choice.source === "none" ? undefined : choice.project;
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
  const creating = new Map<string, Promise<string>>();
  const sectionId = async (name: string): Promise<string> => {
    const existing = matchSection(await d.sections(), name);
    if (existing) return existing;
    const key = sectionKey(name);
    let made = creating.get(key);
    if (!made) {
      made = (async () => matchSection(await d.sections(), name) ?? (await d.createSection(name)).id)().finally(() => { creating.delete(key); });
      creating.set(key, made);
    }
    return made;
  };
  const eligible = async (threadId: string): Promise<{ mode: SectionMode | "off"; decision: Placement }> => {
    const mode = await d.mode();
    const t = await d.thread(threadId);
    return { mode, decision: decidePlacement({ enabled: mode !== "off", ...t }) };
  };
  return {
    place: async (threadId: string): Promise<Placement | "failed"> => {
      try {
        const before = await eligible(threadId);
        if (before.decision !== "assign" || before.mode === "off") return before.decision;
        const name = sectionName(before.mode, before.mode === "project" ? await d.facts(threadId) : undefined);
        if (!name) return "unnamed";
        const id = await sectionId(name);
        const now = await eligible(threadId);
        if (now.decision !== "assign") return now.decision;
        if (now.mode !== before.mode) return "leave";
        await d.assign(threadId, id);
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
