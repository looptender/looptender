export interface NamedLoop { loop: string; displayName?: string }

export const nameOf = (l: NamedLoop): string => l.displayName ?? l.loop;

export const sharesName = (l: NamedLoop, among: readonly NamedLoop[]): boolean =>
  among.some(o => o.loop !== l.loop && nameOf(o) === nameOf(l));

export const idBeside = (l: NamedLoop, among: readonly NamedLoop[]): string =>
  l.displayName && sharesName(l, among) ? ` (${l.loop})` : "";

export const labelOf = (l: NamedLoop, among: readonly NamedLoop[]): string => `${nameOf(l)}${idBeside(l, among)}`;
