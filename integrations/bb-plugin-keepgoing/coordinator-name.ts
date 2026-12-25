import { cleanDisplayName, DISPLAY_NAME_MAX_CHARS, type NamingFacts } from "./setup-contract.ts";

export type { NamingFacts };

export type LoopRole = "coordinator" | "task";

const ID_MAX = 64;
const PROVIDER_MAX = 24;
const ROLE = "Coordinator";
const SEPARATOR = " · ";
const PROVIDER_NAMES: Record<string, string> = {
  "claude-code": "Claude Code",
  claude: "Claude Code",
  codex: "Codex",
  "acp-antigravity": "Antigravity",
  antigravity: "Antigravity",
  cursor: "Grok Build",
  "acp-cursor": "Grok Build",
};

export function providerName(meta: { provider: string; providerLabel?: string } | undefined): string {
  if (!meta) return "";
  const id = meta.provider.trim().toLowerCase();
  if (Object.hasOwn(PROVIDER_NAMES, id)) return PROVIDER_NAMES[id]!;
  return cleanDisplayName(meta.providerLabel) || cleanDisplayName(meta.provider);
}

export function folderName(path: string | undefined): string {
  return (path ?? "").split(/[\\/]+/).filter(Boolean).at(-1) ?? "";
}

export function projectFromName(raw: string | undefined): string {
  const name = cleanDisplayName(raw);
  if (!name) return "";
  if (/\s/.test(name) || /\p{Lu}/u.test(name)) return name;
  const words = name.split(/[-_]+/).filter(Boolean);
  if (!words.length) return name;
  return words.map(capitalized).join(" ");
}

function capitalized(word: string): string {
  const [first = "", ...rest] = [...word];
  const upper = first.toUpperCase();
  return ([...upper].length === 1 ? upper : first) + rest.join("");
}

export function looseKey(raw: string): string {
  return cleanDisplayName(raw).toLowerCase().replace(/[\s_-]+/g, "");
}

export function slugOf(raw: string): string {
  return raw.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
}

export interface ProjectChoice { project: string; source: "remembered" | "bb" | "folder" | "none"; bbProject?: string }

export function proposedProject(facts: NamingFacts | undefined): ProjectChoice {
  const bbProject = cleanDisplayName(facts?.bbProject) || undefined;
  const remembered = cleanDisplayName(facts?.remembered);
  if (remembered) return { project: remembered, source: "remembered", ...(bbProject ? { bbProject } : {}) };
  if (bbProject) return { project: projectFromName(bbProject), source: "bb", bbProject };
  const folder = projectFromName(folderName(facts?.folder));
  if (folder) return { project: folder, source: "folder" };
  return { project: "Project", source: "none" };
}

function fit(project: string, rest: string, max: number): string {
  const room = max - [...rest].length;
  const chars = [...project];
  if (chars.length <= room) return project + rest;
  return chars.slice(0, Math.max(1, room - 1)).join("").trimEnd() + "…" + rest;
}

export function clipProvider(provider: string): string {
  const chars = [...provider];
  if (chars.length <= PROVIDER_MAX) return provider;
  return chars.slice(0, PROVIDER_MAX - 1).join("").trimEnd() + "…";
}

export function coordinatorName(project: string, provider: string, number = 1): string {
  const shown = clipProvider(provider);
  const rest = `${SEPARATOR}${ROLE}${number > 1 ? ` ${number}` : ""}${shown ? ` (${shown})` : ""}`;
  return fit(project, rest, DISPLAY_NAME_MAX_CHARS);
}

export function taskName(project: string, title: string | undefined): string {
  const t = cleanDisplayName(title);
  const rest = `${SEPARATOR}${t && !/^(new thread|untitled)$/i.test(t) ? t : "Task"}`;
  if ([...rest].length >= DISPLAY_NAME_MAX_CHARS - 8) return [...(project + rest)].slice(0, DISPLAY_NAME_MAX_CHARS).join("").trimEnd();
  return fit(project, rest, DISPLAY_NAME_MAX_CHARS);
}

export function projectSlug(project: string, facts: NamingFacts | undefined, random4: string): string {
  const own = slugOf(project) || slugOf(folderName(facts?.folder)) || `project-${random4}`;
  return (facts?.sameNameProjects ?? 0) > 0 ? `${own}-${random4}` : own;
}

function joinId(stem: string, suffix: string): string {
  const room = ID_MAX - suffix.length;
  const cut = stem.slice(0, room).replace(/-+$/g, "") || "loop";
  return `${cut}${suffix}`;
}

export function coordinatorId(stem: string, number: number, taken: ReadonlySet<string>): string {
  const role = `-coordinator${number > 1 ? `-${number}` : ""}`;
  const first = joinId(stem, role);
  if (!taken.has(first)) return first;
  for (let run = 2; run < 1000; run++) {
    const candidate = joinId(stem, `${role}-r${run}`);
    if (!taken.has(candidate)) return candidate;
  }
  return joinId(stem, `${role}-r${Date.now() % 100000}`);
}

export function taskId(stem: string, random4: string, taken: ReadonlySet<string>): string {
  const first = joinId(stem, `-${random4}`);
  if (!taken.has(first)) return first;
  for (let n = 2; n < 1000; n++) {
    const candidate = joinId(stem, `-${random4}-${n}`);
    if (!taken.has(candidate)) return candidate;
  }
  return first;
}

export interface ParsedName { project: string; number: number; provider: string }
const RULE = /^(.+?) · Coordinator(?: (\d{1,3}))? \(([^()]+)\)$/;

export function parseCoordinatorName(raw: string | undefined): ParsedName | undefined {
  const m = cleanDisplayName(raw).match(RULE);
  if (!m) return undefined;
  const number = m[2] ? Number(m[2]) : 1;
  if (number < 1) return undefined;
  return { project: m[1]!.trim(), number, provider: m[3]!.trim() };
}

export interface KnownLoop { loop: string; displayName?: string; sameProject: boolean; live: boolean }

export function takenNumbers(project: string, loops: readonly KnownLoop[]): Set<number> {
  const out = new Set<number>();
  for (const l of loops) {
    if (!l.live || !l.sameProject) continue;
    const parsed = parseCoordinatorName(l.displayName);
    if (parsed && sameProject(parsed.project, project, cleanDisplayName(l.displayName))) out.add(parsed.number);
  }
  return out;
}

export function lowestFree(taken: ReadonlySet<number>): number {
  let n = 1;
  while (taken.has(n)) n++;
  return n;
}

export interface Proposal { name: string; id: string; project: ProjectChoice; number: number; provider: string }

export function proposeCoordinator(input: { facts: NamingFacts | undefined; provider: string; loops: readonly KnownLoop[]; random4: string; project?: string }): Proposal {
  const choice = input.project ? { ...proposedProject(input.facts), project: input.project } : proposedProject(input.facts);
  const number = lowestFree(takenNumbers(choice.project, input.loops));
  const ids = new Set(input.loops.map(l => l.loop));
  const id = coordinatorId(projectSlug(choice.project, input.facts, input.random4), number, ids);
  return { name: coordinatorName(choice.project, input.provider, number), id, project: choice, number, provider: input.provider };
}

export function proposeTask(input: { facts: NamingFacts | undefined; title: string | undefined; loops: readonly KnownLoop[]; random4: string }): { name: string; id: string } {
  const choice = proposedProject(input.facts);
  const ids = new Set(input.loops.map(l => l.loop));
  return { name: taskName(choice.project, input.title), id: taskId(projectSlug(choice.project, input.facts, input.random4), input.random4, ids) };
}

export function proposeSuccessor(predecessor: { loop: string; displayName?: string }, provider: string, loops: readonly { loop: string }[]): { name: string; id: string } | undefined {
  const parsed = parseCoordinatorName(predecessor.displayName);
  if (!parsed) return undefined;
  const taken = new Set([...loops.map(l => l.loop), predecessor.loop]);
  const name = coordinatorName(parsed.project, provider || parsed.provider, parsed.number);
  const stem = predecessor.loop.replace(/-r\d+$/, "");
  const role = stem.match(/^(.*?)(-coordinator(?:-\d+)?)$/);
  const project = slugOf(parsed.project);
  if (!role && project) return { name, id: coordinatorId(project, parsed.number, taken) };
  const base = role ? role[1]! : stem;
  const kept = role ? role[2]! : "";
  for (let run = 2; run < 1000; run++) {
    const id = joinId(base, `${kept}-r${run}`);
    if (!taken.has(id)) return { name, id };
  }
  return undefined;
}

export type NameIssue =
  | { kind: "separator"; found: string }
  | { kind: "project"; found: string; expected: string; source: ProjectChoice["source"]; bbProject?: string }
  | { kind: "role"; found?: string }
  | { kind: "provider"; found?: string; expected: string }
  | { kind: "number"; number: number };

function distance(a: string, b: string): number {
  const row = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    let prev = row[0]!;
    row[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const cur = row[j]!;
      row[j] = Math.min(row[j]! + 1, row[j - 1]! + 1, prev + (a[i - 1] === b[j - 1] ? 0 : 1));
      prev = cur;
    }
  }
  return row[b.length]!;
}

const RULE_FROM_END = /^(.+) · Coordinator(?: (\d{1,3}))? \(([^()]+)\)$/;

function sameProject(found: string, expected: string, whole: string): boolean {
  if (looseKey(found) === looseKey(expected)) return true;
  if (!found.endsWith("…") || !whole.startsWith(found)) return false;
  return fit(expected, whole.slice(found.length), DISPLAY_NAME_MAX_CHARS) === whole;
}

function sameProvider(found: string, expected: string): boolean {
  return looseKey(found) === looseKey(expected) || found.trim() === clipProvider(expected);
}

function numberIssue(raw: string | undefined, taken: ReadonlySet<number>): NameIssue | undefined {
  const n = raw ? Number(raw) : 1;
  if (n < 1 || taken.has(n)) return { kind: "number", number: n };
  return undefined;
}

export function nameIssues(typed: string, expected: { project: ProjectChoice; provider: string; taken: ReadonlySet<number> }): NameIssue[] {
  const name = cleanDisplayName(typed);
  const issues: NameIssue[] = [];
  const whole = name.match(RULE_FROM_END);
  if (whole && sameProject(whole[1]!.trim(), expected.project.project, name)) {
    const number = numberIssue(whole[2], expected.taken);
    if (number) issues.push(number);
    if (!sameProvider(whole[3]!, expected.provider)) issues.push({ kind: "provider", found: whole[3]!.trim(), expected: expected.provider });
    return issues;
  }
  const dot = name.indexOf(SEPARATOR);
  const other = name.match(/\s+([-—–|:])\s+/);
  let head = name;
  let rest = "";
  if (dot >= 0 && (!other || other.index! > dot)) {
    head = name.slice(0, dot);
    rest = name.slice(dot + SEPARATOR.length);
  } else if (other) {
    issues.push({ kind: "separator", found: other[1]! });
    head = name.slice(0, other.index);
    rest = name.slice(other.index! + other[0].length);
  }
  if (!sameProject(head.trim(), expected.project.project, name)) {
    issues.push({ kind: "project", found: head.trim(), expected: expected.project.project, source: expected.project.source, ...(expected.project.bbProject ? { bbProject: expected.project.bbProject } : {}) });
  }
  const paren = rest.match(/\s*\(([^()]*)\)\s*$/);
  const middle = (paren ? rest.slice(0, paren.index) : rest).trim();
  const role = middle.match(/^(\S+)(?:\s+(\d{1,3}))?$/);
  if (!role) {
    issues.push(middle ? { kind: "role", found: middle } : { kind: "role" });
  } else if (role[1] !== ROLE) {
    issues.push(distance(role[1]!.toLowerCase(), ROLE.toLowerCase()) <= 3 ? { kind: "role", found: role[1]! } : { kind: "role" });
  } else {
    const number = numberIssue(role[2], expected.taken);
    if (number) issues.push(number);
  }
  if (!paren || !paren[1]!.trim()) issues.push({ kind: "provider", expected: expected.provider });
  else if (!sameProvider(paren[1]!, expected.provider)) issues.push({ kind: "provider", found: paren[1]!.trim(), expected: expected.provider });
  return issues;
}

export function issueText(issue: NameIssue): string {
  switch (issue.kind) {
    case "separator": return `The separator is “${issue.found}”, not “·”.`;
    case "project": {
      const where = issue.source === "remembered" ? "the name you confirmed for this project is" : issue.source === "bb" ? `BB’s project is “${issue.bbProject ?? issue.expected}”, so` : issue.source === "folder" ? "the project folder gives" : "the proposed project is";
      return `Project is “${issue.found || "missing"}”; ${where} “${issue.expected}”.`;
    }
    case "role": return issue.found ? `The role is “${issue.found}”, not “Coordinator”.` : "The role “Coordinator” is missing.";
    case "provider": return issue.found ? `The provider is “${issue.found}”; this thread runs on ${issue.expected}.` : `The provider is missing; this thread runs on ${issue.expected}.`;
    case "number": return issue.number === 1 ? "A live coordinator of this project already has this name; the next free number is proposed." : `Coordinator ${issue.number} is already taken by a live coordinator.`;
  }
}

export function projectPart(typed: string): string {
  const name = cleanDisplayName(typed);
  const whole = name.match(RULE_FROM_END);
  if (whole) return whole[1]!.trim();
  const dot = name.indexOf(SEPARATOR);
  const other = name.match(/\s+[-—–|:]\s+/);
  const at = dot >= 0 && (!other || other.index! > dot) ? dot : other ? other.index! : -1;
  return (at >= 0 ? name.slice(0, at) : name).trim();
}

export function random4(): string {
  const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789";
  const bytes = new Uint8Array(4);
  globalThis.crypto.getRandomValues(bytes);
  return [...bytes].map(b => alphabet[b % alphabet.length]).join("");
}
