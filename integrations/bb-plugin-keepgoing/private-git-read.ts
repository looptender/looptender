import { constants } from "node:fs";
import { lstat, mkdir, mkdtemp, open, readdir, realpath, rm, writeFile } from "node:fs/promises";
import { devNull, homedir } from "node:os";
import { basename, dirname, isAbsolute, join, resolve } from "node:path";
import { execProgram, type ExecResult } from "./executable.ts";

export type GitStatusResult = { code: number; stdout: string; toplevel?: string; timedOut: boolean };
export type GitStatusRun = (path: string, signal?: AbortSignal) => Promise<GitStatusResult>;

const TIMEOUT_MS = 10_000;
const TEXT_MAX_BUFFER = 1024 * 1024;
const LISTING_MAX_BUFFER = 256 * 1024 * 1024;
const INDEX_MAX_BYTES = 512 * 1024 * 1024;
export const PATTERNS_MAX_BYTES = 100 * 1024 * 1024;
const MAX_SHARED_INDEXES = 64;
const ABANDONED_MS = 10 * 60 * 1000;
const FOLDER_PREFIX = "read-";
const COMMIT = /^[0-9a-f]{40}([0-9a-f]{24})?$/;

const PLAIN_SETTINGS = new Map([
  ["core.filemode", "fileMode"],
  ["core.symlinks", "symlinks"],
  ["core.ignorecase", "ignoreCase"],
  ["core.precomposeunicode", "precomposeUnicode"],
  ["core.trustctime", "trustCtime"],
  ["core.checkstat", "checkStat"],
  ["core.autocrlf", "autocrlf"],
  ["core.eol", "eol"],
  ["core.longpaths", "longPaths"],
  ["core.sparsecheckout", "sparseCheckout"],
]);
const PATTERN_FILES = [
  { key: "core.excludesfile", setting: "excludesFile", name: "ignore" },
  { key: "core.attributesfile", setting: "attributesFile", name: "attributes" },
];

function quoted(value: string): string {
  return `"${value.replaceAll("\\", "\\\\").replaceAll('"', '\\"').replaceAll("\n", "\\n")}"`;
}

class GitReadFailed extends Error {
  readonly timedOut: boolean;
  constructor(timedOut = false) {
    super("git could not be read");
    this.timedOut = timedOut;
  }
}

function isolatedArgs(args: string[]): string[] {
  return ["-c", "core.fsmonitor=false", "-c", `core.hooksPath=${devNull}`, "-c", "submodule.recurse=false", "-c", "protocol.allow=never", ...args];
}

function readOnlyEnv(extra: Record<string, string> = {}): NodeJS.ProcessEnv {
  const kept = Object.entries(process.env).filter(([name]) => !name.toUpperCase().startsWith("GIT_"));
  return { ...Object.fromEntries(kept), GIT_OPTIONAL_LOCKS: "0", GIT_TERMINAL_PROMPT: "0", GIT_NO_LAZY_FETCH: "1", ...extra };
}

export function privateGitConfig(listing: string): string {
  const core = new Map<string, string>();
  let format = "sha1";
  for (const entry of listing.split("\0")) {
    const at = entry.indexOf("\n");
    const key = at < 0 ? entry : entry.slice(0, at);
    const value = at < 0 ? "true" : entry.slice(at + 1);
    const plain = PLAIN_SETTINGS.get(key);
    if (plain && /^[A-Za-z0-9]*$/.test(value)) core.set(plain, value);
    if (key === "extensions.objectformat") format = value.toLowerCase();
  }
  if (format !== "sha1" && format !== "sha256") throw new GitReadFailed();
  const lines = ["[core]", `repositoryformatversion = ${format === "sha256" ? 1 : 0}`, "bare = false"];
  for (const [name, value] of core) lines.push(`${name} = ${value}`);
  if (format === "sha256") lines.push("[extensions]", "objectFormat = sha256");
  return lines.join("\n") + "\n";
}

async function copyRegular(from: string, to: string, limit = INDEX_MAX_BYTES): Promise<boolean> {
  let source;
  try {
    source = await open(from, constants.O_RDONLY | (constants.O_NOFOLLOW ?? 0) | (constants.O_NONBLOCK ?? 0));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return false;
    throw error;
  }
  try {
    const info = await source.stat();
    if (!info.isFile() || info.size > limit) throw new GitReadFailed();
    await writeFile(to, await source.readFile(), { mode: 0o600, flag: "wx" });
    const target = await open(to, "r+");
    try {
      await target.utimes(info.atime, info.mtime);
    } finally {
      await target.close();
    }
    return true;
  } finally {
    await source.close();
  }
}

export async function copyPatterns(from: string, to: string): Promise<void> {
  try {
    await copyRegular(await realpath(from), to, PATTERNS_MAX_BYTES);
  } catch {
    return;
  }
}

function personalPatterns(name: string): string {
  return join(process.env.XDG_CONFIG_HOME || join(homedir(), ".config"), "git", name);
}

async function clearAbandoned(parent: string): Promise<void> {
  for (const name of await readdir(parent)) {
    if (!name.startsWith(FOLDER_PREFIX)) continue;
    const folder = join(parent, name);
    const info = await lstat(folder).catch(() => null);
    if (info && Date.now() - info.mtimeMs > ABANDONED_MS) await rm(folder, { recursive: true, force: true });
  }
}

async function checkedOutSubmodules(listing: string, top: string): Promise<string[]> {
  const found: string[] = [];
  for (const entry of listing.split("\0")) {
    if (!entry.startsWith("160000 ")) continue;
    const path = join(top, entry.slice(entry.indexOf("\t") + 1));
    if (await lstat(join(path, ".git")).then(() => true, () => false)) found.push(path);
  }
  return found;
}

export function privateGitStatus(dataDir: string): GitStatusRun {
  return async (path, signal) => {
    const deadline = Date.now() + TIMEOUT_MS;
    try {
      const { toplevel, stdout, submodules } = await readStatus(dataDir, path, deadline, signal);
      const changes = [stdout];
      for (const waiting = [...submodules]; waiting.length > 0;) {
        const submodule = waiting.shift()!;
        const inner = await readStatus(dataDir, submodule, deadline, signal);
        if (await realpath(inner.toplevel) !== await realpath(submodule)) throw new GitReadFailed();
        changes.push(inner.stdout);
        waiting.push(...inner.submodules);
      }
      return { code: 0, stdout: changes.join(""), toplevel, timedOut: false };
    } catch (error) {
      return { code: 1, stdout: "", timedOut: error instanceof GitReadFailed && error.timedOut };
    }
  };
}

async function readStatus(dataDir: string, path: string, deadline: number, signal?: AbortSignal): Promise<{ toplevel: string; stdout: string; submodules: string[] }> {
  const git = async (args: string[], env: NodeJS.ProcessEnv, maxBuffer: number): Promise<string> => {
    const timeout = deadline - Date.now();
    if (timeout <= 0) throw new GitReadFailed(true);
    const result: ExecResult = await execProgram("git", isolatedArgs(["-C", path, ...args]), { timeout, maxBuffer, env, ...(signal ? { signal } : {}) });
    if (result.error) throw new GitReadFailed(result.error.killed === true && Date.now() >= deadline);
    return result.stdout;
  };
  const ask = async (...args: string[]) => (await git(["rev-parse", ...args], readOnlyEnv(), TEXT_MAX_BUFFER)).replace(/\r?\n$/, "");
  const place = async (name: string) => resolve(path, await ask("--git-path", name));
  let folder = "";
  try {
    const toplevel = await ask("--show-toplevel");
    if (!toplevel || !isAbsolute(toplevel)) throw new GitReadFailed();
    const commit = await ask("--verify", "--quiet", "HEAD").catch(() => "");
    const listing = await git(["config", "--list", "-z"], readOnlyEnv(), TEXT_MAX_BUFFER);
    let config = privateGitConfig(listing);
    const [objects, index, exclude, attributes] = await Promise.all(["objects", "index", "info/exclude", "info/attributes"].map(place)) as [string, string, string, string];
    const parent = join(dataDir, "git-reads");
    await mkdir(parent, { recursive: true, mode: 0o700 });
    await clearAbandoned(parent);
    folder = await mkdtemp(join(parent, FOLDER_PREFIX));
    await mkdir(join(folder, "refs"), { mode: 0o700 });
    await mkdir(join(folder, "info"), { mode: 0o700 });
    await writeFile(join(folder, "HEAD"), COMMIT.test(commit) ? `${commit}\n` : "ref: refs/heads/main\n", { mode: 0o600 });
    config += "[core]\n";
    for (const { key, setting, name } of PATTERN_FILES) {
      const copy = join(folder, "info", `personal-${name}`);
      const given = listing.split("\0").some(entry => entry.startsWith(`${key}\n`));
      const from = given ? (await git(["config", "-z", "--type=path", "--get", key], readOnlyEnv(), TEXT_MAX_BUFFER)).split("\0")[0] : personalPatterns(name);
      if (from) await copyPatterns(resolve(toplevel, from), copy);
      config += `${setting} = ${quoted(copy)}\n`;
    }
    await writeFile(join(folder, "config"), config, { mode: 0o600 });
    await copyPatterns(exclude, join(folder, "info", "exclude"));
    await copyPatterns(attributes, join(folder, "info", "attributes"));
    const shared = (await readdir(dirname(index))).filter(name => name.startsWith("sharedindex."));
    if (shared.length > MAX_SHARED_INDEXES) throw new GitReadFailed();
    for (const name of shared) await copyRegular(join(dirname(index), name), join(folder, basename(name)));
    await copyRegular(index, join(folder, "index"));
    const env = readOnlyEnv({
      GIT_DIR: folder,
      GIT_WORK_TREE: toplevel,
      GIT_OBJECT_DIRECTORY: objects,
      GIT_CONFIG_GLOBAL: devNull,
      GIT_CONFIG_NOSYSTEM: "1",
    });
    const stdout = await git(["status", "--porcelain", "--ignore-submodules=dirty"], env, LISTING_MAX_BUFFER);
    const submodules = await checkedOutSubmodules(await git(["ls-files", "--stage", "-z"], env, LISTING_MAX_BUFFER), toplevel);
    return { toplevel, stdout, submodules };
  } finally {
    if (folder) await rm(folder, { recursive: true, force: true }).catch(() => undefined);
  }
}
