import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { chmod, mkdir, mkdtemp, readdir, readFile, realpath, rm, stat, symlink, utimes, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, type TestContext } from "node:test";
import { promisify } from "node:util";
import { checkWorktreesOnHost } from "./handoff-worktree-host.ts";
import { privateGitConfig, privateGitStatus } from "./private-git-read.ts";

const exec = promisify(execFile);
const git = (repo: string, ...args: string[]) =>
  exec("git", ["-C", repo, "-c", "user.name=Example", "-c", "user.email=example@example.com", "-c", "commit.gpgsign=false", ...args]);

async function example(t: TestContext) {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-git-read-")));
  t.after(() => rm(root, { recursive: true, force: true }));
  const repo = join(root, "example-app"), data = join(root, "data"), marks = join(root, "marks");
  for (const dir of [repo, data, marks]) await mkdir(dir);
  await git(repo, "init", "-q");
  await writeFile(join(repo, "notes.txt"), "example\n");
  await git(repo, "add", ".");
  await git(repo, "commit", "-qm", "example");
  const read = async (path = repo) => (await checkWorktreesOnHost({ paths: [path] }, undefined, privateGitStatus(data))).results[0]!;
  return { root, repo, data, marks, read };
}

test("the worktree check uses none of the repository's programs and writes nothing there", { skip: process.platform === "win32" }, async t => {
  const { repo, data, marks, read } = await example(t);
  const mark = (name: string) => `: > '${join(marks, name)}'`;
  await git(repo, "config", "core.fsmonitor", mark("monitor"));
  await git(repo, "config", "filter.example.clean", `${mark("filter")}; cat`);
  await writeFile(join(repo, ".git", "info", "attributes"), "notes.txt filter=example\n");
  const hooks = join(repo, ".git", "hooks");
  await mkdir(hooks, { recursive: true });
  await writeFile(join(hooks, "post-index-change"), `#!/bin/sh\n${mark("hook")}\n`);
  await chmod(join(hooks, "post-index-change"), 0o700);
  const past = new Date(Date.now() - 3_600_000);
  await utimes(join(repo, "notes.txt"), past, past);
  await git(repo, "status", "--porcelain");
  assert.deepEqual((await readdir(marks)).sort(), ["filter", "hook", "monitor"], "plain git uses the example settings");
  for (const name of await readdir(marks)) await rm(join(marks, name));
  await utimes(join(repo, "notes.txt"), new Date(past.getTime() - 60_000), new Date(past.getTime() - 60_000));
  const before = await stat(join(repo, ".git", "index"));

  assert.deepEqual(await read(), { path: repo, status: "clean", changedFiles: 0 });
  await writeFile(join(repo, "notes.txt"), "edited\n");
  await writeFile(join(repo, "new.txt"), "new\n");
  assert.deepEqual(await read(), { path: repo, status: "dirty", changedFiles: 2 });
  assert.deepEqual(await readdir(marks), []);
  const after = await stat(join(repo, ".git", "index"));
  assert.deepEqual([after.mtimeMs, after.size, after.ino], [before.mtimeMs, before.size, before.ino]);
  assert.deepEqual(await readdir(join(data, "git-reads")), []);
});

test("the worktree check follows the repository's ignore and line-ending patterns", async t => {
  const { repo, read } = await example(t);
  await writeFile(join(repo, ".git", "info", "exclude"), "local.txt\n");
  await writeFile(join(repo, "local.txt"), "local\n");
  await writeFile(join(repo, ".git", "info", "attributes"), "*.txt eol=crlf\n");
  await rm(join(repo, "notes.txt"));
  await git(repo, "checkout", "-q", "--", "notes.txt");
  assert.equal(await readFile(join(repo, "notes.txt"), "utf8"), "example\r\n");
  const past = new Date(Date.now() - 3_600_000);
  await utimes(join(repo, "notes.txt"), past, past);
  assert.equal((await read()).status, "clean");
});

test("the worktree check reads linked worktrees, split indexes and a repository without a commit", async t => {
  const { root, repo, read } = await example(t);
  const lane = join(root, "example lane");
  await git(repo, "worktree", "add", "-q", "--detach", lane);
  await git(lane, "update-index", "--split-index");
  assert.equal((await read(lane)).status, "clean");
  await rm(join(lane, "notes.txt"));
  assert.deepEqual(await read(lane), { path: lane, status: "dirty", changedFiles: 1 });
  const empty = join(root, "empty");
  await exec("git", ["init", "-q", empty]);
  assert.equal((await read(empty)).status, "clean");
});

test("changes inside a checked-out submodule count, without its programs", { skip: process.platform === "win32" }, async t => {
  const { repo, marks, read } = await example(t);
  const lib = join(repo, "lib");
  await mkdir(lib);
  await git(lib, "init", "-q");
  await writeFile(join(lib, "lib.txt"), "example\n");
  await git(lib, "add", ".");
  await git(lib, "commit", "-qm", "example library");
  await git(repo, "add", "lib");
  await git(repo, "commit", "-qm", "add the example library");
  await git(lib, "config", "core.fsmonitor", `: > '${join(marks, "monitor")}'`);
  assert.equal((await read()).status, "clean");
  await writeFile(join(lib, "lib.txt"), "edited\n");
  await writeFile(join(lib, "new.txt"), "new\n");
  await writeFile(join(repo, "notes.txt"), "edited\n");
  assert.deepEqual(await read(), { path: repo, status: "dirty", changedFiles: 3 });
  assert.deepEqual(await readdir(marks), []);
  await writeFile(join(lib, ".git", "HEAD"), "not a repository\n");
  assert.equal((await read()).status, "unverified");
});

test("an index that is not a regular file is unverified", { skip: process.platform === "win32" }, async t => {
  const { root, repo, read } = await example(t);
  await rm(join(repo, ".git", "index"));
  await symlink(join(root, "elsewhere"), join(repo, ".git", "index"));
  assert.equal((await read()).status, "unverified");
});

test("a pattern file that is a named pipe does not stall the worktree check", { skip: process.platform === "win32" }, async t => {
  const { root, repo, read } = await example(t);
  const pipe = join(root, "pipe");
  await exec("mkfifo", [pipe]);
  await git(repo, "config", "core.excludesFile", pipe);
  await git(repo, "config", "core.attributesFile", pipe);
  await rm(join(repo, ".git", "info", "exclude"), { force: true });
  await exec("mkfifo", [join(repo, ".git", "info", "exclude")]);
  assert.equal((await read()).status, "clean");
});

test("the worktree check follows an ignore file the settings name", async t => {
  const { root, repo, read } = await example(t);
  await writeFile(join(root, "patterns"), "local.txt\n");
  await writeFile(join(repo, "local.txt"), "local\n");
  assert.equal((await read()).status, "dirty");
  await git(repo, "config", "core.excludesFile", join(root, "patterns"));
  assert.equal((await read()).status, "clean");
});

test("the private settings keep only plain values", () => {
  const config = privateGitConfig(["core.filemode\nfalse", "core.eol\nlf\n[filter \"example\"]", "core.excludesfile\n~/a \"b\"", "filter.example.clean\nexample", "core.fsmonitor\nexample", "include.path\nexample", ""].join("\0"));
  assert.equal(config, '[core]\nrepositoryformatversion = 0\nbare = false\nfileMode = false\n');
  assert.throws(() => privateGitConfig("extensions.objectformat\nexample\0"));
});
