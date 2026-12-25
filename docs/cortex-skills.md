<a id="offline-cortex-skill-inventory-unreleased"></a>

# Offline Cortex skill inventory

In v0.5.0. Studio reading the `skills/` folders of account logins is from v0.6.0.

`looptender cortex skills inventory` is an explicit, read-only observation of
selected filesystem layouts. It is separate from Cortex memory records and does
not load skills into prompts or supervision. It does not install, synchronize,
copy, move, delete, execute instructions or scripts, contact providers, fetch
sources, or change configuration.

```sh
looptender cortex skills inventory
looptender cortex skills inventory --json
looptender cortex skills inventory --user=false --project /absolute/example/project --json
looptender cortex skills inventory --project /absolute/example/project --private
```

By default it selects these eleven paths relative to the user's home:
`.claude/skills`, `.codex/skills`, `.gemini/skills`,
`.gemini/antigravity-cli/skills`, `.agents/skills`, `.cursor/skills`,
`.grok/skills`, `.gemini/config/skills`, `.gemini/antigravity/skills`,
`.copilot/skills` and `.config/opencode/skills`. `--user=false` excludes
these. Each explicit `--project` adds ten relative layouts below that absolute,
clean directory, up to four projects: `.claude/skills`, `.codex/skills`,
`.gemini/skills`, `.gemini/antigravity-cli/skills`, `.agents/skills`,
`.cursor/skills`, `.grok/skills`, `.github/skills`, `.opencode/skills` and
`.agent/skills`. At least one selection is required. Which harness documents
each path is in [the table below](#discovery-documentation-reviewed).
These layouts are observations, **not a claim that a harness searches
those locations**. There is no implicit current-project selection, ancestor
search, configuration lookup, plugin/cache search or addition of other roots.
Studio's Skills page adds one kind of root this command does not: the `skills/`
subfolder of each account login folder a standard route uses, read with the same
code and labelled by route ([Studio API](studio-api.md#route-folders)).

Two folder names are never entered: `.trash`, where Claude Code moves skills
it stopped syncing, and `.staging`, the temporary copies its sync keeps while
replacing a skill. Neither holds an installed skill. Each one passed over is
listed in the root's `skipped` (with `--private`; otherwise only the
`skippedFolders` count), so it is never silently left out. Other hidden folders,
such as Codex's bundled `.system`, are read like any other folder.

## Output and comparison scope

Text and JSON default to counts, fixed codes and generated aliases, including
errors. `--private` adds paths, directory IDs, supplied names and link targets;
store that output privately. Neither mode outputs skill bodies, descriptions,
raw errors, native file identities or content hashes. Private strings are quoted
in text and escaped in JSON. JSON uses `schemaVersion: 1`.

- `roots` identifies each selected layout, its user/project scope, state and
  coverage. Aliases are local to one invocation, not persistent IDs.
- `candidateObservations` counts reported candidates, including unresolved links
  that may not be installations. `readableInstallations` counts successful
  `SKILL.md` acquisitions, including repeated installation paths/aliases.
- `uniqueFiles` deduplicates acquired device/inode identities across overlapping
  roots and links. `uniqueContents` counts distinct acquired `SKILL.md` bytes.
  Both counts concern readable observations only. No whole-bundle comparison is
  made: resources, scripts and dependencies can differ despite identical headers
  and bodies. An overlapping selection is retained as a separate observation,
  with the same generated file/content alias rather than another unique file.
- `groups` separately reports repeated directory IDs (folder basenames, not
  global harness IDs), supplied frontmatter names, and byte-identical contents.
  `same_file_aliases`, `byte_identical`, `content_difference`, and `unknown`
  distinguish relationships. Unequal bytes do not prove behavioral conflicts or
  version differences. Groups establish no harness precedence or active choice.
- `discovery: not_verified` and `ownership: unknown` apply to every observation.
  **Runtime discovery verification and plugin/provenance ownership attribution
  are deferred capabilities, not completed by this inventory.** Names and YAML
  claims never authenticate ownership, correctness, permission or authority.

An initially absent selected root is `missing`; an enumerated child disappearing
is `changed_during_scan`, with incomplete coverage and exit 1. Later traversal
failures retain the first root-level failure, including depth/entry limits;
with `--private`, `stoppedAt` gives the folder, relative to the root, where
that first failure happened.
Permission refusal is `unreadable`;
unsupported acquisition, unresolved links, malformed metadata and scan limits
remain incomplete rather than empty or absent. Exit 0 means the bounded selected
scope was observed (missing roots are permitted); exit 1 retains the report with
`coverage: incomplete`, or reports a fixed acquisition/output error. Invalid
arguments use the CLI's usage exit code. Invalid arguments emit fixed stderr
codes even with `--json`. Reported counts are lower bounds whenever coverage is
incomplete. `observedEntries` counts retained directory entries, excluding an
oversized directory that could not be listed within the remaining budget.
`complete_selected_scope` never means complete harness coverage or verified use.

## In Looptender Studio

Studio's Skills page reads the same inventory through
[`GET api/v2/skills`](studio-api.md#skills-read-only), grouped by name. That
projection adds each skill's frontmatter `description`, cut to one plain
line, and a 12-digit SHA-256 `digest` of its `SKILL.md`, so differing copies
can be told apart without showing either body. It also always sends skill names,
each skill's `folder` and `location` (folder names relative to a root, long
segments shortened), its `modifiedAt`, and each root's `skipped` and
`stoppedAt`; this command shows names, `skipped` and `stoppedAt` only with
`--private`. Full paths and link
targets are identifiers there and are sent only when the reader asks for
them. The inventory remains read-only. From v0.6.0, a separate
[personal skill document API](studio-api.md#personal-skill-documents) lets a
person read instructions on demand and review creating or editing a direct
personal copy in their local Studio session.

## Acquisition boundary

Native acquisition is implemented for Darwin and Linux only. Other platforms
report `platform_unsupported` without scanning. Each ancestor, selected root and
target component is acquired descriptor-relative with no-follow protection;
lexical containment alone does not authorize a read. FIFOs, sockets, devices and
other special inputs are refused, and file opens are nonblocking. No arbitrary
external link target is statted to establish whether it exists.

A traversal route may follow **one** symlink, including a root or `SKILL.md`
symlink, only when its cleaned textual target is in a selected root. All target
ancestors/components must themselves pass no-follow acquisition. Interior `..`
steps are refused so cleaning cannot erase a symlink component; leading relative
parent steps are allowed only when the resulting target stays in a selected root. A target missing
inside that boundary is `broken_link`; a target outside it is
`external_link_unknown`, whether it exists or not. A second link is
`link_chain_unknown`. Thus common single-link installs into another selected
layout can be observed, while installs into unselected caches remain unresolved.
Selecting a project whose own ancestor is a symlink is refused; this is an
intentional restriction. There is no flag to relax traversal safeguards.

Budgets per invocation: at most 64 selected roots, 2,048 directory entries,
256 file-read attempts, directory traversal depth four below each selected root,
64 KiB per `SKILL.md`, 8 MiB aggregate bytes, 4,096 bytes and 64 components per
selected/acquired path. Reads may consume one extra byte to detect overflow.
A single link may address a deeper target within a selected root, but does not
reset traversal depth. A directory containing `SKILL.md` ends recursion; its
bundled subdirectories are not inventoried. Non-link ordinary asset files are not opened; a link target can be opened to
determine its type, but only a selected `SKILL.md` is read.
A directory listing that exceeds the remaining entry budget is refused as a
whole; other observations remain available with incomplete coverage.

Only a UTF-8 file with a bounded YAML header is eligible for a supplied name.
Headers are capped at 16 KiB; parsed trees at 256 elements and depth eight.
Anchors, aliases, merge keys, duplicate/case-aliased mapping keys and invalid names
are refused as metadata. A missing or unsupported header remains a readable file
observation with incomplete metadata, not a declaration that a harness rejects it.
Other supplied fields do not establish provenance or ownership.

This is not an atomic filesystem snapshot or a wall-clock I/O deadline. File
identity, size and modification-time checks detect some concurrent changes;
in-place changes with restored metadata, inode reuse, directory changes and
renames can evade detection. Repeated observations of one file with differing
bytes are marked `changed_during_scan` and withheld from stable comparisons.
Mounts and hard links are not provenance evidence. No stored-hash change tracking
or historical cache is used.

## Discovery documentation reviewed

Primary documentation was checked **2026-12-03** for the first five layouts and
**2026-12-11** for the rest. Harnesses describe different rules. This table
supplies context, not a runtime discovery result; inventory does not invoke
those harnesses or implement their precedence rules.

| Source | Documented locations relevant to this selection | Not inspected |
| --- | --- | --- |
| [Claude Code skills](https://code.claude.com/docs/en/skills) | Personal `~/.claude/skills` and project `.claude/skills`; skill-folder symlinks are supported. Account skills are downloaded into `~/.claude/skills/synced/`, and skills that stop syncing move to `~/.claude/skills/.trash/`. | Synced skills are read as folders below `~/.claude/skills`; `.trash` is not. Managed (enterprise settings directory), plugin, `--add-dir`, nested-subdirectory and ancestor locations are not inspected. Not evidence of Claude support for `.agents/skills`. |
| [Codex skills](https://learn.chatgpt.com/docs/build-skills) (redirected from the official developer skills page) | User and repository `.agents/skills`, including repository ancestor discovery and skill-folder symlinks. | The `.codex/skills` layout is observed without claiming current documented discovery. Admin locations are omitted; bundled skills are seen only if they sit inside a selected root. |
| [Gemini CLI skills](https://geminicli.com/docs/cli/skills/) | User/workspace `.gemini/skills` and `.agents/skills`; its documentation specifies its own tier/alias precedence. | Extensions, built-ins and active choice. Its precedence is not generalized to other harnesses. |
| [Antigravity skills](https://antigravity.google/docs/skills) | App, CLI and IDE global `~/.gemini/config/skills`; IDE legacy `~/.gemini/antigravity/skills`; CLI-only `~/.gemini/antigravity-cli/skills` and `~/.gemini/skills`; workspace `.agents/skills` with backward-compatible `.agent/skills`. | Plugin skills (`~/.gemini/config/plugins/<plugin>/skills`), parent-folder discovery up to the repository root, and personal skills uploaded for remote agents. |
| [Grok Build (formerly Cursor) skills](https://docs.grok.com/build/agents-window/skills) (redirected from `cursor.com/docs/context/skills`) | Agents Window: user `~/.cursor/skills` and `~/.agents/skills`, project `.cursor/skills` and `.agents/skills`, and the Claude and Codex folders for compatibility. Terminal UI: user `~/.grok/skills` and `~/.agents/skills`, project `.grok/skills`. | Plugin and marketplace skills, built-in skills (no file location is documented), `[skills] paths` configuration, nested `.cursor/skills` folders deeper in a repository, and cloud-synced copies. |
| [GitHub Copilot skills](https://docs.github.com/en/copilot/concepts/agents/about-agent-skills) and [Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-skills) | Personal `~/.copilot/skills` or `~/.agents/skills`; project `.github/skills`, `.claude/skills` or `.agents/skills`. | Locations added with `/skills add`, plugin skills, and skills in a dotfiles repository for cloud sessions. |
| [opencode skills](https://opencode.ai/docs/skills/) | Global `~/.config/opencode/skills`, with `~/.claude/skills` and `~/.agents/skills` for compatibility; project `.opencode/skills`, `.claude/skills` and `.agents/skills`. It skips hidden folders itself. | Ancestor search to the filesystem root, directories and catalogs named in `opencode.json`, built-in skills, and skills shared by a connected Console workspace. |

## Verification and remaining acceptance

Fictional tests cover duplicate names/IDs, byte equality/differences, overlapping
roots and aliases, broken/external/chained links, no-follow ancestors and target
components, replacement races, permissions, special files, malformed metadata,
budgets, project/user scopes, privacy and unchanged source bytes. The macOS race
selector includes the command fixtures and Unix acquisition fixtures. Pure
metadata/comparison tests are portable. Native execution, platform compilation,
full hosted CI and live harness discovery are separate evidence: see the change's
handoff for checks actually run. Live discovery, ownership manifests, whole-bundle
comparison, synchronization, migration, agent consumption and roadmap completion
are not established by these fixtures.
