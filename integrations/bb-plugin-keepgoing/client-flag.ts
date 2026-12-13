import { access, realpath, stat } from "node:fs/promises";
import { constants } from "node:fs";
import { delimiter, isAbsolute, join } from "node:path";

export const PLUGIN_VERSION = "0.6.0";

export const clientArgs = (): string[] => ["--client", `bb-plugin@${PLUGIN_VERSION}`];

export type CallOutcome = { code: number; emptyStdout: boolean; timedOut: boolean };

export const refusesFlag = (o: CallOutcome) => !o.timedOut && o.code === 2 && o.emptyStdout;

const refused = new Set<string>();

async function resolveCli(bin: string, path = process.env.PATH ?? ""): Promise<string | null> {
  const candidates = bin.includes("/") ? [bin] : path.split(delimiter).filter((d) => isAbsolute(d)).map((d) => join(d, bin));
  for (const c of candidates) {
    try {
      await access(c, constants.X_OK);
      return await realpath(c);
    } catch { }
  }
  return null;
}

export async function cliIdentity(bin: string, path?: string): Promise<string> {
  try {
    const file = await resolveCli(bin, path);
    if (file === null) return bin;
    const s = await stat(file);
    return `${file}|${s.size}|${s.mtimeMs}`;
  } catch {
    return bin;
  }
}

export async function withClientFlag<T>(bin: string, call: (extra: string[]) => Promise<T>, outcome: (result: T) => CallOutcome): Promise<T> {
  const id = await cliIdentity(bin);
  if (refused.has(id)) return call([]);
  const first = await call(clientArgs());
  if (!refusesFlag(outcome(first))) return first;
  const second = await call([]);
  const o = outcome(second);
  if (!o.timedOut && o.code === 0) refused.add(id);
  return second;
}

export const forgetRefusals = () => refused.clear();
