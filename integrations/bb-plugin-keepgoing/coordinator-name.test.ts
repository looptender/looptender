import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { coordinatorName, issueText, nameIssues, parseCoordinatorName, projectPart, proposeCoordinator, proposedProject, proposeSuccessor, proposeTask, providerName, random4, taskName, type KnownLoop, type NamingFacts } from "./coordinator-name.ts";

const table = JSON.parse(readFileSync(new URL("./coordinator-names.fixture.json", import.meta.url), "utf8")) as {
  projects: { facts: NamingFacts; project: string; source: string }[];
  coordinators: { facts: NamingFacts; provider: string; loops: KnownLoop[]; name: string; id: string }[];
  successors: { predecessor: { loop: string; displayName?: string }; provider: string; loops: { loop: string }[]; name: string | null; id: string | null }[];
  issues: { typed: string; kinds: string[]; taken?: number[]; bbProject?: string; provider?: string }[];
};

test("the project part comes from a remembered spelling, then BB's project name, then the folder", () => {
  for (const row of table.projects) {
    const got = proposedProject(row.facts);
    assert.deepEqual([got.project, got.source], [row.project, row.source], JSON.stringify(row.facts));
  }
});

test("a coordinator's name and ID follow the rule, with -2 for a second live coordinator and -r2 for a taken ID", () => {
  for (const row of table.coordinators) {
    const got = proposeCoordinator({ facts: row.facts, provider: providerName({ provider: row.provider }), loops: row.loops, random4: "ab12" });
    assert.deepEqual([got.name, got.id], [row.name, row.id], JSON.stringify(row));
  }
});

test("a successor keeps the project and number, takes this thread's provider, and gets the next -r ID", () => {
  for (const row of table.successors) {
    const got = proposeSuccessor(row.predecessor, row.provider, row.loops);
    assert.deepEqual(got ? [got.name, got.id] : [null, null], [row.name, row.id], JSON.stringify(row));
  }
});

test("each difference from the rule is named, and spelling alone is not one", () => {
  for (const row of table.issues) {
    const project = proposedProject({ bbProject: row.bbProject ?? "example-notes", lane: false });
    const got = nameIssues(row.typed, { project, provider: row.provider ?? "Codex", taken: new Set(row.taken ?? []) }).map(i => i.kind).sort();
    assert.deepEqual(got, [...row.kinds].sort(), row.typed);
  }
});

test("issue texts name the fact they compare with", () => {
  const project = proposedProject({ bbProject: "example-notes", lane: false });
  const texts = nameIssues("Example Nots - Coordinator", { project, provider: "Codex", taken: new Set() }).map(issueText);
  assert.deepEqual(texts, [
    "The separator is “-”, not “·”.",
    "Project is “Example Nots”; BB’s project is “example-notes”, so “Example Notes”.",
    "The provider is missing; this thread runs on Codex.",
  ]);
});

test("long project names are shortened and the role and provider are kept", () => {
  const long = "A".repeat(120);
  const name = coordinatorName(long, "Claude Code", 2);
  assert.ok([...name].length <= 80);
  assert.ok(name.endsWith(" · Coordinator 2 (Claude Code)"));
  const facts = { bbProject: "x".repeat(90), lane: false };
  const got = proposeCoordinator({ facts, provider: "Codex", loops: [], random4: "ab12" });
  assert.ok(got.id.length <= 64 && got.id.endsWith("-coordinator"), got.id);
  assert.deepEqual(parseCoordinatorName(got.name)?.provider, "Codex");
  const wide = coordinatorName(long, "P".repeat(80), 999);
  assert.ok([...wide].length <= 80, wide);
  assert.equal(parseCoordinatorName(wide)?.number, 999);
});

test("a name equal to the rule's own proposal fits for any project the rule names", () => {
  for (const bbProject of ["Harbor - Docs", "A | B", "Example · Notes", "A".repeat(120), "tideTables"]) {
    for (const provider of ["Codex", "Example Agent With A Remarkably Long Provider Label"]) {
      const project = proposedProject({ bbProject, lane: false });
      const name = coordinatorName(project.project, provider);
      assert.deepEqual(nameIssues(name, { project, provider, taken: new Set() }), [], name);
      if (!name.includes("…")) assert.equal(projectPart(name), project.project);
    }
  }
});

test("a task loop is named project · title, and its ID is the project and four characters", () => {
  const got = proposeTask({ facts: { bbProject: "harbor-docs", lane: true }, title: "Link checker", loops: [], random4: "k3x9" });
  assert.deepEqual(got, { name: "Harbor Docs · Link checker", id: "harbor-docs-k3x9" });
  assert.equal(taskName("Harbor Docs", "New thread"), "Harbor Docs · Task");
  assert.ok([...taskName("Harbor Docs", "y".repeat(200))].length <= 80);
});

test("provider names for known providers, other providers by BB's label", () => {
  assert.equal(providerName({ provider: "claude-code" }), "Claude Code");
  assert.equal(providerName({ provider: "acp-example", providerLabel: "Example Agent" }), "Example Agent");
  assert.equal(providerName({ provider: "acp-example" }), "acp-example");
});

test("the project part of a typed name and four random characters", () => {
  assert.equal(projectPart("Example Nots - Coordinator"), "Example Nots");
  assert.equal(projectPart("Field Notes · Coordinator (Codex)"), "Field Notes");
  assert.equal(projectPart("Harbor - Docs · Coordinator (Codex)"), "Harbor - Docs");
  assert.match(random4(), /^[a-z0-9]{4}$/);
});

test("a new loop's ID holds the project and the role, never a provider or model", async () => {
  const { loopName } = await import("./new-thread-contract.ts");
  const word = /(^|-)(claude|codex|antigravity|cursor|grok|gemini|gpt|opus|sonnet|haiku|neon|zed)(-|$)/;
  const facts: NamingFacts = { bbProject: "example-notes", lane: false };
  const ids: string[] = table.coordinators.map(row => row.id);
  for (const provider of ["claude-code", "codex", "acp-antigravity", "cursor", "acp-zed"]) {
    const shown = providerName({ provider, providerLabel: "Zed" });
    const first = proposeCoordinator({ facts, provider: shown, loops: [], random4: "ab12" });
    assert.equal(first.id, "example-notes-coordinator", provider);
    const live: KnownLoop[] = [{ loop: first.id, displayName: first.name, sameProject: true, live: true }];
    assert.equal(proposeCoordinator({ facts, provider: shown, loops: live, random4: "ab12" }).id, "example-notes-coordinator-2", provider);
    assert.equal(proposeCoordinator({ facts, provider: shown, loops: [{ ...live[0]!, live: false }], random4: "ab12" }).id, "example-notes-coordinator-r2", provider);
    const moved = proposeSuccessor({ loop: "example-notes-coordinator-antigravity-2", displayName: "Example Notes · Coordinator (Antigravity)" }, shown, []);
    assert.equal(moved?.id, "example-notes-coordinator", provider);
    ids.push(first.id, moved!.id, proposeTask({ facts, title: "Fix the build (Claude Opus)", loops: [], random4: "ab12" }).id);
  }
  ids.push(loopName("/projects/example-notes", "ab12-0000"));
  for (const id of ids) assert.doesNotMatch(id, word, id);
  assert.equal(proposeCoordinator({ facts: { bbProject: "codex-tools", lane: false }, provider: "Codex", loops: [], random4: "ab12" }).id, "codex-tools-coordinator");
});
