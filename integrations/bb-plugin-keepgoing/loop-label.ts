export interface NamedLoop { loop: string; displayName?: string }

export const nameOf = (l: NamedLoop): string => l.displayName ?? l.loop;

export const sharesName = (l: NamedLoop, among: readonly NamedLoop[]): boolean =>
  among.some(o => o.loop !== l.loop && nameOf(o) === nameOf(l));

export const idBeside = (l: NamedLoop, among: readonly NamedLoop[]): string =>
  l.displayName && sharesName(l, among) ? ` (${l.loop})` : "";

export const labelOf = (l: NamedLoop, among: readonly NamedLoop[]): string => `${nameOf(l)}${idBeside(l, among)}`;

export function tellApart<T>(items: readonly T[], label: (item: T) => string, mark: (item: T) => string): string[] {
  const labels = items.map(label);
  return labels.map((text, at) => labels.some((other, i) => i !== at && other === text) ? `${text} · ${mark(items[at]!)}` : text);
}

export function shownNameOf(status: unknown, loop: string): string | undefined {
  const naming = typeof status === "object" && status !== null ? Reflect.get(status, "naming") : undefined;
  const n = typeof naming === "object" && naming !== null ? Reflect.get(naming, "displayName") : undefined;
  if (typeof n !== "string") return undefined;
  const clean = n.replace(/\s+/g, " ").trim().slice(0, 120);
  return clean && clean !== loop ? clean : undefined;
}
