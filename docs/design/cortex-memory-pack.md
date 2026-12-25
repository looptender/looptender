# Cortex memory pack (first slice in source)

Status: design note for a [roadmap entry](../roadmap.md#cortex-memory-pack-in-progress).
The [first slice](#first-slice) is in unreleased source: the built-in pack's
`AGENTS.md` entries, with [`cortex pack preview` and `cortex pack apply`](../cortex-pack.md).
Everything else here is planned. No record schema has changed.

A memory pack is an optional starter set of rules and working practices that a
new project can take when it sets up Cortex, or later. It saves each project
from rediscovering the same lessons, and it is never applied without the
person saying yes. Every entry is its own choice, and an entry that is not
suggested stays out unless the person picks it.

## First slice

Built: the built-in pack, a preview, and a choice for each `agents-md` entry,
as a separate command. These entries need no Cortex record, so the record
schema stays as it is.

- **One preselected entry.** Only `prove-ci-changes` is suggested.
  `no-code-comments`, `no-ai-attribution`, `docs-upkeep` and
  `consumer-copy-without-version-status` are offered and off by default.
- **How an edit is found.** The section's opening marker carries the pack name,
  version and a digest of the section. The section must match, byte for byte
  apart from line endings, what this pack version writes for those entries.
  Anything else is a conflict. No state is kept outside the file.
- **Offered at init.** `cortex init` ends by running `cortex pack apply` in a
  terminal, unless `--no-pack` is given or the section is already there.
- **Left for later.** The line pointing agents at Cortex, moving an entry between homes, `cortex` entries and their schema
  change, file and URL sources, updates between versions, and removal.

## Two homes: AGENTS.md and Cortex

A pack holds two kinds of rule, and each goes where it is read best.

| Kind of rule | Home | Why |
| --- | --- | --- |
| Rules about the codebase that every contributor's agent should follow: no code comments, prove CI changes, formatting | `AGENTS.md` in the repository | Committed and public, so every contributor gets the same rules, and agent tools that read `AGENTS.md` load it automatically |
| Personal and workflow rules, decisions and obligations: read memory before tool history, timestamps in UTC, where a lane stops | Cortex memory | Private, typed and superseded rather than edited away; never committed |

`AGENTS.md` is loaded at the start of every session, so every line in it costs
context on every turn. The pack writes a short section there with only the code
conventions the person chose. A later slice also offers one line that points
agents at Cortex, as a choice like any other:

```text
Project memory: before searching conversation history, read the Cortex memory this project names (or run `looptender cortex recall`).
```

Everything else stays in Cortex.

## What is in a pack

A pack is one versioned file: a header and a list of entries.

- **Header.** Pack name, version, and a digest of the entries.
- **Entries.** Each entry is a typed [Cortex record](../cortex-records.md) with a
  target: `cortex` or `agents-md`. An `agents-md` entry also carries the exact
  line it would add to `AGENTS.md`.

Each record carries provenance kind `pack`, with a `sourceRef` of the form
`pack:<name>@<version>#<entry id>`, so a reader can always tell a pack rule from
one the project recorded itself. Record IDs are namespaced by the pack
(`pack.default.no-code-comments`), so they never collide with project records.
Today's record schema has neither a `pack` provenance kind nor a kind for a
standing practice; adding them is a schema version change that older readers
refuse, and it is part of the first implementation step.

A pack record grants nothing. Like every Cortex record it is
`unverified_supplied_claim` with `grantsPermission: false`. It is advice an agent
reads, not a control looptender enforces.

### Starter entries for the built-in pack

Written generically, for any project:

| Entry | Target | Preselected | Rule |
| --- | --- | --- | --- |
| `no-code-comments` | `agents-md` | No | Do not add comments to new or changed code; use clear names and small functions, and put explanations in docs or the pull request. Toolchain directives are allowed. Stale comments mislead agents. |
| `prove-ci-changes` | `agents-md` | Yes | Prove a CI change on real CI with a passing case and a failing control before trusting it. |
| `no-ai-attribution` | `agents-md` | No | No AI trailer, footer or credit in commits, pull requests, comments or release notes. |
| `consumer-copy-without-version-status` | `agents-md` | No | README, site and repository description say what the project is, its goal, features and key details; version-by-version status belongs in the roadmap. |
| `docs-upkeep` | `agents-md` | No | Every few merged pull requests, check the roadmap, setup guides and privacy statements against the source, and correct or remove what is out of date in a reviewed pull request. |
| `memory-before-tool-history` | `cortex` | Not decided | Read project memory before searching conversation or tool history; history supplements memory, it does not replace it. |
| `timestamps-in-utc` | `cortex` | Not decided | Write timestamps in UTC from the system clock; never guess or use local time. |
| `author-lanes-stop-at-green-pr` | `cortex` | Not decided | An author lane stops at an open pull request with green checks and reports; merging is a separate, reviewed step. |

The split between homes is a default. At init the person chooses each entry and
can move it to the other home. A preselected entry is only a suggested answer:
it is still shown, and nothing is written until the person confirms.

## Opt-in at init, or later

The `cortex pack` command is built, and `looptender cortex init` offers the
built `agents-md` entries through it. Each waits for a clear yes or no to each entry.
Before writing, both show a preview:

- the pack name, version, digest and source;
- every entry it would add, grouped by home;
- the exact lines it would add to `AGENTS.md`, as a diff.

Nothing is applied silently. Without a terminal to ask, no entry is taken unless
a flag names it.

### Writing AGENTS.md

The pack adds its own section, marked so a later update can find it, and never
changes text outside it:

- If `AGENTS.md` does not exist, the preview shows the new file and the person
  chooses whether to create it.
- If it exists, the section is appended. Existing text is never rewritten,
  reordered or removed.
- If a section from the same pack is already there, init proposes an update
  instead (see below).
- The file is a working-tree change for the person to review and commit.
  looptender never commits, pushes or opens a pull request.

### Where a pack comes from

The person chooses the source:

| Source | Rule |
| --- | --- |
| Built-in default | Shipped with the release; its version and digest are shown in the preview |
| A file | A local path; its digest is shown in the preview |
| A URL | Fetched only when the person names it, and only with a digest pin (`sha256:…`); a mismatch refuses and writes nothing |

No source is fetched on a schedule or in the background, and looptender sends
nothing about which pack or entries a project uses.

## Updates

A newer pack version never changes a project by itself. Comparing it with the
installed version produces proposals, one per changed, added or removed entry,
in the same shape as the [manual feedback workflow](../cortex-records.md#manual-feedback-workflow-unreleased-source):
the person accepts or rejects each one.

- **Local edits win.** If the person edited, moved or removed a pack entry, the
  update for that entry is shown as a conflict and is never applied on its own.
- **Pack records never overwrite project records.** A pack record supersedes a
  project record only when the person explicitly accepts that, which records a
  `supersedes` relation; until then both stay visible.
- **AGENTS.md follows the same rule.** An accepted change edits only the pack's
  own section, and only if that section still matches what the pack wrote. If
  the person changed it, the update is shown as a conflict.
- **Removing a pack** is a proposal too, with the same preview. Its Cortex
  records are marked superseded, not deleted, so the record of what the project
  followed stays readable. Its `AGENTS.md` section is removed only if it still
  matches what the pack wrote; if the person changed it, removal is shown as a
  conflict and the section stays. Project records are untouched.

## Later

- **Community and team packs.** Shareable packs a person or team publishes and
  others pin by digest. Signing is a candidate once digest pinning is in use.
- **Team packs in a paid edition.** These fit the [open boundary pledge](../../LICENSING.md#open-boundary-pledge):
  the pack format, local install, preview and update path stay in the open local
  runtime; a paid layer would add hosted distribution and team management
  around it, through public interfaces.

## Acceptance for the implementation

The first slice covers the `AGENTS.md` item, and the no-terminal and
nothing-without-a-yes items for `cortex pack apply` and the offer in
`cortex init`. The rest stays open.

- The schema change for the `pack` provenance kind and the practice kind, with
  fixture tests that an older reader refuses the new version.
- `cortex init` and `cortex pack apply` with yes, no and no terminal; a control showing that nothing is
  written without a yes.
- `AGENTS.md`: created, appended to, left unchanged outside the pack section, and
  a conflict when the person edited that section.
- A URL source with a matching digest, a mismatched digest (refused) and no
  digest (refused).
- An update where a locally edited entry is a conflict and a project record is
  not superseded without acceptance.
- Removing a pack: its records are marked superseded and stay readable, an
  unchanged pack section is removed from `AGENTS.md`, and a person-edited one is
  a conflict that stays.
- Fictional packs and projects only.
