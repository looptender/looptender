# Looptender lanes on every provider (design)

Status: **decided 2026-12-13; slice 1 in progress.** Built so far: the lane
provider recorded at `lanes enable` with the review, Codex lane routes and their
profile, the handoff folder, and the spent-window refusal
([native lanes](../native-lanes.md)). The supervisor starting a lane the
coordinator requested is built in a second pull request that waits for the
AGENTS.md wording in [section 3](#3-the-safety-boundary). AGENTS.md is not
edited here.

## Decided 2026-12-13

The owner accepted every recommended answer in
[section 5](#questions) ("as recommended"):

1. **Where the lane provider lives:** per loop, recorded at `lanes enable`,
   defaulting to the primary route's provider.
2. **The supervisor starts requested lanes:** yes. The AGENTS.md wording in
   [section 3](#3-the-safety-boundary) is approved in principle only; the
   pull request that edits AGENTS.md shows it to the owner again.
3. **Handoff folder:** yes, `native-lanes/<id>/out/` for every new lane.
4. **Git directory as a writable root:** yes if the trial needs it, shown at
   enable.
5. **No sandbox bypass for lanes:** refuse, with no opt-in in slice 1.
6. **A lane at a limit:** no new work on another account of the same
   provider in slice 1.
7. **Spawn into a spent window:** refuse (exit 75).
8. **Enable shows a review:** yes, y/N, with `--yes` for a script the person
   runs.
9. **Live trial:** yes, once slice 1 is installed. Starting it remains the
   owner's own step.
10. **Order:** Antigravity ACP lanes before Grok Build and the generic ACP
    adapter.

Next: slice 1, Codex lanes for a Codex coordinator.

## Why

`lanes spawn` starts headless Claude Code lanes only
([native lanes](../native-lanes.md), refused in `LaneAgent`,
`internal/nativelane/spawn.go`). Since revision 17 of the owner's shared rules,
lanes follow their coordinator's provider by default. The owner, 2026-12-12, on
a Codex coordinator starting Claude lanes: "hmmm this is a gap", "if it doest
this outside bb its a problem". So today:

- a headless Codex coordinator has no lanes at all (recorded in the adapter
  trial log on 2026-12-12 as "Looptender lanes run Claude routes only, so a
  headless Codex coordinator has no lanes");
- Grok Build and Antigravity coordinators have none either;
- in BB, a Codex coordinator gets lanes only by starting BB threads, which is
  the BB dependency the owner wants gone ("getting off bb is important",
  "decoupling from bb is cool but having feature parity").

The headless Claude Code trial on 2026-12-12 also showed what a lane needs that
the design did not state: a lane could not write its handoff file outside its
worktree (issue #1069), and a lane that could write it did not know the format
(pull request #1077, open). Those lessons are folded into the contract below.

Labels used for evidence:

- **[code]**: present in this repository at `origin/main`, with the file named.
- **[docs]**: stated by the provider's documentation, with the page named.
  Pages fetched on 2026-12-13; several were summarised by the fetch tool
  rather than quoted, and are marked "summarised".
- **[observed]**: seen on this project's machines, with where it is recorded.
- **[unknown]**: not verified by any of the above.

## 1. What a lane needs from a provider CLI

A host-neutral contract. Each part is something Looptender reads or passes
through structured channels only; it never reads a lane's transcript.

| Part | The lane needs | Why |
| --- | --- | --- |
| **L1 Start** | Start a new session non-interactively, with a given working directory (the lane's worktree) and the brief as input, from a process Looptender owns. | `lanes spawn` returns once the turn is confirmed started; an unconfirmed start is `unknown` and held. |
| **L2 Permission profile** | A non-interactive profile set by the person on the route: the worktree writable, the handoff folder writable, Git able to commit in a linked worktree, network as the person chose. A request the profile does not answer must fail that tool call or end the turn in a structured way, never wait for a terminal. | A lane runs unattended. A turn that waits for an approval nobody can give is a stuck slot. |
| **L3 Turn end** | A structured signal that the turn ended, and whether cleanly: an exit status plus a typed result or event. | `settle` classifies a lane from these alone. |
| **L4 Session ID** | A session ID in structured output that resumes the same session later. | Follow-up turns (`lanes tell`) and inspection. |
| **L5 Limit signal** | A usage limit reported as a typed class, ideally with a reset time, distinct from a refusal, a restriction and an unknown error. | A limit holds the lane. An unclassified error stays `unknown` and never triggers anything. |
| **L6 Handoff file** | The lane can write `handoff.json` and `report.md` at a path given in its environment, and is told the format. | The handoff, not the transcript, says what the lane did. |
| **L7 Stop** | Looptender can stop a turn it started. | `lanes stop` (a later slice). |
| **L8 Account** | The route's account is chosen per launch (an environment directory), or the limitation is stated. | A lane uses the account the person configured, and its usage shows under that account. |

### What exists for each provider

Headless Claude Code is the reference: it is the only lane provider today.

| Part | Codex (`codex exec --json`) | Grok Build (ACP) | Antigravity (ACP) | A generic ACP agent |
| --- | --- | --- | --- | --- |
| L1 Start | Runner exists: `codex exec --json [-m M] [-s S] … -`, prompt on stdin, workdir as the process directory [code: `internal/adapter/runner/codex.go`, `codexArgv`]. Lanes refuse it [code: `internal/nativelane/spawn.go`, `LaneAgent`]. | Shared ACP runner, `grok agent --no-leader stdio`, `cwd` on `session/new` [code: `internal/adapter/factory/factory.go`, `GrokACP`]. Not reachable from lanes: lanes start through `runner.New`, which knows only the headless specs [code: `internal/nativelane/spawn.go`, `StartHeadless`; `internal/adapter/runner/spec.go`]. | Shared ACP runner, `agy acp --stdio` [code: `factory.go`]. Two-turn live run on macOS [observed: [Antigravity](../antigravity.md)]. Same lane gap as Grok Build. The provider documents `agy acp` without `--stdio` [docs: antigravity.google/docs/ide/extensions/acp]. | No `adapter: acp` is registered; Antigravity and Grok Build are profiles of the one runner [code: `factory.go`; [loop messages](loop-messages.md)]. `session/new` takes `cwd` and `mcpServers` [docs: agentclientprotocol.com/protocol/session-setup]. |
| L2 Permission profile | Route keys `sandbox`, `extra_args`, `env` [code: `internal/config/agent.go`, `Codex`]. `codex exec` "runs in a read-only sandbox" by default [docs, summarised: learn.chatgpt.com/docs/non-interactive-mode]. `--add-dir` on `exec` adds writable directories [observed: `codex exec --help`, 0.173.0, run offline]. `sandbox_workspace_write.writable_roots` and `.network_access` [docs, summarised: learn.chatgpt.com/docs/config-file/config-reference]. `<writable_root>/.git` "is protected as read-only whether it appears as a directory or file" [docs, summarised: learn.chatgpt.com/docs/agent-approvals-security]. Whether `exec` ever waits for an approval: not stated [unknown]. Git in a linked worktree: see [below](#git-in-a-linked-worktree) [unknown]. | No sandbox or extra-directory setting [code: `Cursor` in `agent.go`]. Ask mode unless always-approve [docs, via [Grok Build ACP](grok-build-acp.md)]; Looptender never sets always-approve [code; [Grok Build](../cursor.md)]. A permission request cancels the turn and holds for a person [code: `antigravity_acp_protocol.go`], but no real `session/request_permission` frame from Grok Build has been seen [observed: [Grok Build ACP](grok-build-acp.md)]. `initialize` advertises no `additionalDirectories` [observed: same]. | `sandbox` and `add_dir` route keys passed as `--sandbox`, `--add-dir` [code: `factory.go`]; both are documented flags of `agy acp` [docs: antigravity.google/docs/ide/extensions/acp]. Modes `default`, `accept-edits`, `auto`, `plan`, set by `session/set_mode`; `default` asks "before edits and commands, per your permission settings" [docs: same]. Looptender sets no mode [code]. Permission requests hold; live holds recorded [observed: [Antigravity](../antigravity.md)]. | `additionalDirectories` on `session/new`, `load` and `resume` when the agent advertises `sessionCapabilities.additionalDirectories` [docs: session-setup]. No permission or sandbox profile field; modes are agent-defined [docs: protocol/v1/session-modes]. `session/request_permission` holds [code, profile-neutral gate]. |
| L3 Turn end | `turn.completed`, `turn.failed`, `error` events plus exit status [code: `ParseCodexEvents`; docs, summarised: non-interactive-mode]. | Prompt result `stopReason` [code]; `end_turn` seen only with a stand-in [observed]. | `stopReason: end_turn`, exit 0 [observed live]. | `end_turn`, `max_tokens`, `max_turn_requests`, `refusal`, `cancelled` [docs: prompt-turn]. |
| L4 Session ID | `thread.started` `thread_id`; exact resume with `codex exec resume ID` [code: `codexSpec`, `ExactResume`]. Resumed sessions keep their saved working directory, roots and sandbox [docs, summarised: non-interactive-mode]. | `session/resume` in the same `GROK_HOME` [observed with a stand-in]. | `session/resume` [observed live]. | `session/load`, or `session/resume` when advertised [docs: session-setup]. |
| L5 Limit signal | Error codes classified [code: `ParseCodexEvents`, `adapter.Classify`]; a failed turn can ask `account/rateLimits/read` through `codex app-server` (no model request) [code: `codexlimits.go`]. The `--json` error fields are not documented [docs: not found]. A real limit in a lane has not been seen [unknown]. | `-32003` on a 429 with a stand-in; reset not in the error [observed: [Grok Build ACP](grok-build-acp.md)]. A real plan-window answer is unknown. | A model-free `/usage` reading before a prompt [code: `antigravity_limits.go`; docs: [Antigravity](../antigravity.md)]. | `-32003` with `data.resetsAt` from the unstable quota extension, read strictly [code: `acp_quota.go`]. Implemented on the Claude and Codex ACP adapters' main branches; released versions unchecked [unknown]. |
| L6 Handoff file | Needs one writable root (below). Not built. | No way to add the folder [observed: no `additionalDirectories`, no flag]. | `--add-dir` could cover it [code exists; effect unverified]. | `additionalDirectories` could cover it, where advertised. |
| L7 Stop | `Stoppable` [code: `codexSpec`]. | Owned process-tree stop [code: shared runner]. | Same [observed live: [Antigravity](../antigravity.md)]. | Same runner, once registered. |
| L8 Account | `CODEX_HOME` per route [code: `codexSpec.AccountEnv`]. Two sessions at once in one `CODEX_HOME` [unknown]. | `GROK_HOME` per account [code: `grok_session_home.go`]. | One login per device: `agy` cannot choose a login per launch [docs: [Antigravity](../antigravity.md)]. | Agent-specific. |
| Usage | Token counts from `turn.completed` [code: `TurnUsage`]. | Not read. | `/usage` reading. | Agent-specific. |

Codex meets L1, L3, L4, L5 (as far as code goes), L7 and L8 today. It needs
L2 and L6, which are the substance of slice 1. The ACP agents need a second
start path in lanes and a stated permission mode before any of it is useful.

### Git in a linked worktree

A lane's worktree is made with `git worktree add`, so its Git directory is
not inside it. By Git's layout, `git add` in the lane writes
`<repo>/.git/worktrees/<name>/index`, and `git commit` writes objects and refs
under `<repo>/.git`. None of these is inside the worktree. Under Codex's
`workspace-write`, with the worktree as the working root and `.git` read-only
inside every writable root, a Codex lane can commit only if one of these holds:

1. Codex treats a linked worktree's Git directory as writable by itself
   [unknown];
2. the repository's Git common directory (`git rev-parse --git-common-dir`)
   is a writable root, and Codex does not apply its `.git` protection to a
   root that is itself a Git directory [unknown].

Claude Code lanes do not meet this, because Claude Code's permission mode is
not an operating-system sandbox. Codex's is. Which case holds for Codex 0.173
is the first thing the [checks](#4-testing-without-provider-requests) and the
live trial must settle; question 4 asks what to do if only case 2 works.

Settled on 2026-12-14 with Codex 0.177.3's own sandbox
([codex-lane-git](codex-lane-git.md#1-what-a-codex-lane-can-do-today)):
neither case holds. Case 1 is false: the linked worktree's Git directory is
not writable. Case 2 is false too: with the common directory as a writable
root, Codex still refuses the worktree's admin folder inside it, so the
commit fails, and the repository's hooks, config and alternates become
writable. Decision 4 therefore cannot do what it was for; that design asks
the owner to replace it.

## 2. The smallest first slice: Codex lanes for a Codex coordinator

A loop whose primary route is `adapter: codex` gets lanes on Codex routes. A
Claude Code coordinator keeps Claude lanes exactly as today. Nothing else in
the lane lifecycle changes: same caps, same records, same settle rules, same
wake.

### Who starts what, and the nested sandbox

A headless Codex coordinator runs its shell commands inside Codex's own
sandbox. On macOS that is a Seatbelt profile, and a process started from
inside it stays inside it. A lane started directly by the coordinator's
`looptender lanes spawn` would therefore inherit the coordinator's sandbox,
not get its own. When the lane's Codex then applies its own sandbox inside
that one, it is expected to fail: running `codex sandbox` inside
`sandbox-exec` on this machine failed with
`sandbox_apply: Operation not permitted` [observed, 2026-12-13, Codex 0.173.0,
no model request]. That is evidence about nesting in general, not a run from a
Codex coordinator, which has not been tried. The adapter trial log also
records a BB Codex coordinator whose sandbox refused writes to loop state
outside its writable roots.

So in slice 1 the coordinator **requests** a lane and the loop's own
supervisor **starts** it:

1. The coordinator runs `looptender lanes spawn …` as today. Inside a
   supervised session for its own loop, the command checks everything it
   checks today (enabled, caps, route, ID, branch, brief), copies the brief and
   writes one spawn request under the loop's state directory. It creates no
   worktree and starts no process. It prints the lane ID and `requested`.
2. The supervisor, started by the person outside any agent sandbox, picks the
   request up at its next check (or at once, when the request can reach the
   running supervisor's local endpoint [unknown inside Codex's sandbox]). Under
   the tick lock it checks the caps again, runs `git worktree add -b`, and
   starts the lane's turn. A request is started at most once. A request it
   cannot confirm started becomes an `unknown` lane: held, counted against
   both caps, never retried.
3. A person at a terminal keeps today's direct path: `lanes spawn` starts the
   lane at once.

This needs only one writable folder for the coordinator (the request
folder), rather than write access to `lanes.json`, the repository's Git
directory and every lane's directory. It also changes the AGENTS.md sentence
that says lanes are "never" started "by a check or the daemon": see
[section 3](#3-the-safety-boundary) and question 2. The alternative, a
coordinator route with no Codex sandbox, is refused (question 5).

### The lane's permission profile

The lane uses the route's own profile as the person configured it, plus
exactly the folders shown at `lanes enable`:

| Setting | Value | From |
| --- | --- | --- |
| Sandbox | `workspace-write`, required | the route; spawn refuses any other value, including none (Codex's default is read-only) |
| Working root | the lane's worktree | Looptender, as for Claude lanes |
| Handoff folder | `<state_dir>/native-lanes/<id>/out/`, added with `--add-dir` on the first `exec`; a resumed session keeps it | Looptender, shown at enable (question 3) |
| Git common directory | added the same way only if [case 2](#git-in-a-linked-worktree) is the one that works | question 4 |
| Network | the route's `sandbox_workspace_write.network_access`; a lane that pushes or opens a pull request needs it on | the person; Looptender never sets it |
| Approvals | whatever `codex exec` applies; Looptender passes no approval option | the route |
| Model, effort, account | the route's `model`, `extra_args`, `CODEX_HOME` | the route |

Today the handoff file sits in `native-lanes/<id>/` beside the turn files
(`run.json`, the output, the exit status, the session) that `settle` reads.
Making that directory writable would let a lane rewrite its own turn record.
So the handoff moves to its own `out/` folder, for every new lane, Claude
lanes included (question 3). That also narrows the Claude Code allow rules
proposed in #1069 to `out/`. `settle` reads `out/handoff.json` and, for a lane
spawned before the change, the old path.

`--add-dir` is used rather than `-c sandbox_workspace_write.writable_roots=…`,
because a `-c` value replaces the list the person may keep in `config.toml`
[unknown whether it merges], while `--add-dir` adds to it [observed: help text
"Additional directories that should be writable alongside the primary
workspace"].

### Caps

Unchanged: `--max-active` and `--max-per-day`, both required; the machine load
check; an unknown start counts against both caps and is held; no spacing
beyond the caps. A pending request counts as running. Lanes on the
coordinator's own account draw on the same Codex usage as the coordinator;
enable says so.

### What `lanes enable` asks the person

From an ordinary terminal, as today (refused in a supervised session or a BB
thread). It now prints what it is enabling and asks before writing:

```text
Lanes for loop example-coordinator
  Lane provider   codex, the coordinator's own
  Routes          primary (codex, example-model), codex-b (codex, example-model)
  Sandbox         workspace-write, network on   (from each route)
  A lane writes   its worktree; its handoff folder; <none or the Git directory>
  Started by      this loop's supervisor, when the coordinator asks
  Caps            2 running, 12 a day
  Never           another provider, sandbox bypass, approval flags
Enable lanes for example-coordinator? [y/N]
```

`--yes` skips the question for a script the person runs. `--provider NAME`
names a lane provider other than the coordinator's; it is printed as "chosen
by you" and is the only way a lane runs on another provider. `lanes.json`
gains the lane provider. Whether its reader accepts an added field or the
record needs version 2 is checked in the slice; an older build that refuses
the new version never opens it.

### How the coordinator learns the result

As for Claude lanes. At each check of the parent loop, `settle` reads the
lane's turn from the runner's exit status and the Codex events
(`turn.completed`, `turn.failed`, `error`), then `out/handoff.json` through the
existing lane handoff check. Running lanes and pending requests count as child
work, so the coordinator is not woken while they run. A finished lane wakes it
once with the fixed line (`Looptender lane docs: settled, outcome complete.
Details: looptender lanes show …`), and `lanes show` gives the reason a
handoff was not accepted (#1077). The brief the lane receives carries the
handoff format (#1077) and the `out/` path.

### Limits

A Codex turn that fails with a usage-limit class settles as `error` with that
class. It is held: never retried, never moved to another route, account or
provider, by Looptender or on Looptender's suggestion. The coordinator's wake
line names the class, and the coordinator reports it. A refusal, a policy
block or an account restriction is the same: held for a person. An
unclassified failure is `unknown` and triggers nothing.

Spawn also refuses, with exit 75, a route whose latest structured reading for
this loop says its window is spent until a time still in the future
(question 7). That stops a coordinator from starting lane after lane into a
spent window. Whether a coordinator may later start new work on another
account of the same provider is left out of slice 1 (question 6).

### Refused in slice 1

- A lane route whose provider is not the loop's lane provider. The lane
  provider is the primary route's provider unless the person named another at
  `lanes enable`.
- A Codex route whose `sandbox` is anything but `workspace-write`, or whose
  `extra_args` carry `--dangerously-bypass-approvals-and-sandbox`,
  `--approve-for-me`, `--trust`, `-s`/`--sandbox`, `--add-dir` or a
  `sandbox_mode` or `writable_roots` override. These would make the lane's
  profile differ from what enable showed.
- Grok Build, Antigravity and other ACP routes: refused with the existing
  "not supported yet" message, naming the provider.
- Everything refused today: a lane spawning lanes, a session spawning for
  another loop, enabling from a supervised session or a BB thread.

## 3. The safety boundary

AGENTS.md today:

> The third is `lanes spawn`, which starts a headless session for a Looptender
> lane: opt-in per loop by a person, capped by running lanes and by lanes per
> day, run only when the coordinator or a person runs the command (never by a
> check or the daemon), and an unknown outcome holds that lane and is never
> retried.

**What it already covers.** It names no provider. A Codex lane started
directly by `lanes spawn` (a person's terminal, or a coordinator whose
process is not sandboxed) is "a headless session for a Looptender lane" and
needs no new wording.

**What it does not cover.** The supervisor starting a lane the coordinator
requested contradicts "never by a check or the daemon". And the lane's added
writable folders touch another rule: keepgoing "does not alter an agent's
permission or safety settings beyond what the person configured". They are
within it only if the person's enable counts as configuring them, which the
wording should say.

**Proposed wording** (not applied):

> The third is `lanes spawn`, which starts a headless session for a Looptender
> lane on the coordinator's own provider, or on another provider a person
> chose for that loop: opt-in per loop by a person, who is shown the lane's
> permission profile when enabling, capped by running lanes and by lanes per
> day, and requested only when the coordinator or a person runs the command.
> The command starts the lane itself, or, when the request comes from a
> supervised session, the loop's supervisor starts it once at its next check;
> no check or daemon starts a lane nobody requested. An unknown outcome holds
> that lane and is never retried, and a lane at a usage limit holds and is
> never moved to another route, account or provider.

And in the permission bullet, after "beyond what the person configured":

> A Looptender lane's only additions are the writable folders shown to the
> person when they enabled lanes.

[Architecture](../architecture.md#rules-that-do-not-bend) says the same in
"Looptender lanes are started only on request" and would change to match in
the pull request that applies this.

## 4. Testing without provider requests

All in CI, no provider contacted:

- **Table tests** for the pure parts: the lane provider rule; the route checks
  (sandbox value, refused `extra_args`); the Codex lane's argument list on a
  first turn and on resume (with `--add-dir` only on the first); `settle` for
  `turn.completed`, `turn.failed` with a limit code, a refusal and an
  unclassified error; the handoff read from `out/` and from the old path.
- **Stand-in programs.** A fake `codex` executable, like the fake Claude Code
  the lane tests already use, that prints `thread.started`, `turn.completed`
  or `turn.failed` events, writes a handoff to `LOOPTENDER_LANE_HANDOFF`, and
  exits with a chosen status. It runs the whole path: a request from a
  supervised-session stand-in, the supervisor starting it once, `settle`, the
  wake line, and a second check that does not start it again. An unconfirmed
  start becomes `unknown` and is held.
- **Failing controls.** The same suite with the provider rule removed, with a
  bypass flag allowed, and with a request started twice, each of which must
  fail.

Run by a lane on this machine, not in CI, under a loopback-only
`sandbox-exec` profile (all outbound network denied except loopback and Unix
sockets, confirmed from the client's own debug log before the first run; a
proxy variable is not enough, because Codex has been seen to bypass it):

- **The real Codex CLI against a local stand-in model server**, as for the
  earlier Codex stand-in checks: that 0.173 accepts the lane's arguments on
  `exec` and on resume, that `thread.started` and `turn.completed` have the
  shapes the parser expects, and that resume keeps the added folder.

What these cannot show, because Codex's own sandbox cannot be applied inside
`sandbox-exec` [observed above]:

- whether the lane can commit in its linked worktree
  ([cases 1 and 2](#git-in-a-linked-worktree));
- whether the handoff write to `out/` is allowed;
- whether a Codex coordinator's request reaches the supervisor;
- what a real usage limit looks like in `exec --json`;
- whether two sessions at once in one `CODEX_HOME` interfere;
- pushing a branch and opening a pull request from the lane.

**Proposed live trial (an owner step).** After slice 1 merges and is
installed (the install needs the owner's word): the existing headless Codex
trial coordinator, with its BB loop paused, one bounded documentation lane,
`--max-active 1 --max-per-day 2`. The owner runs `lanes enable` (reading the
review) and starts the loop; the coordinator writes the brief and requests the
lane. The trial records, against the list above, what was observed, and each
failure goes to the adapter trial log and an issue. The owner is told at each
step: started, each failure, each fix, ended.

## 5. Slices after the first, and questions for the owner

### Slices

1. **Codex lanes for a Codex coordinator** (above).
2. **ACP lanes, Antigravity first.** Lanes start through the adapter factory,
   not only `runner.New`, so the shared ACP runner can run a lane. The handoff
   folder goes in through `--add-dir` (Antigravity) or `additionalDirectories`
   (agents that advertise it). A permission request in a lane settles it as
   `waiting` with blocker `person`: held, announced once, never answered.
   The lane's mode is the person's: `lanes enable` shows it, and a route in
   `default` mode, where every edit asks, is refused for lanes because such a
   lane cannot do anything. Antigravity has one login per device, so its lanes
   share the coordinator's. Opus stays refused.
3. **Grok Build lanes**, once a real `session/request_permission` frame and a
   real limit answer have been observed. Grok Build advertises no
   `additionalDirectories`, so the handoff folder needs another route in
   (asked of the provider, or the lane's worktree carries a handoff path that
   Looptender then reads).
4. **A generic `adapter: acp`**: command, environment and declared
   capabilities, through the same conformance suite as the defined-agent
   adapter.
5. **`lanes stop`, `lanes tell` and per-lane usage for Codex**: the runner
   already stops, resumes and reads token counts.
6. **A lane provider other than the coordinator's**, chosen by the person:
   `lanes enable --provider` from slice 1, then the lane provider field in
   Studio's [new coordinator](studio-new-coordinator.md) form and a lanes
   review in Studio, with presence as for other grants.

### Questions

Each has a recommendation and a one-word default.

1. **Where the lane provider lives.** Record it per loop at `lanes enable`,
   defaulting to the primary route's provider, rather than as a project
   setting? Studio's project setting can fill it later. Recommended: per loop.
   **Default: loop.**
2. **The supervisor starts requested lanes.** When the coordinator runs
   `lanes spawn` from its own supervised session, the loop's supervisor starts
   the lane once at its next check, with the AGENTS.md wording in
   [section 3](#3-the-safety-boundary)? Without it, a sandboxed Codex
   coordinator cannot start a lane that has its own sandbox. Recommended: yes.
   **Default: yes.**
3. **Handoff folder.** Move `handoff.json` and `report.md` to
   `native-lanes/<id>/out/` for every new lane, Claude included, so a lane can
   write nothing that `settle` reads except its handoff? Recommended: yes.
   **Default: yes.**
4. **Git directory as a writable root.** If the trial shows a Codex lane
   cannot commit without it, add the repository's Git common directory as a
   writable root, shown at enable? It lets the lane write any branch and the
   repository's hooks, which run later outside any sandbox. Recommended: yes,
   shown at enable: a Claude lane's Git commands already write that directory,
   with no operating-system sandbox at all.
   **Default: yes.**
5. **No sandbox bypass for lanes.** Refuse Codex lane routes that are not
   `workspace-write` or carry bypass or approval flags, with no opt-in in
   slice 1? Recommended: refuse. **Default: refuse.**
6. **A lane at a limit.** Looptender holds it and never moves it. May the
   coordinator start new work on another account of the same provider while
   that window is spent? Recommended: not in slice 1; take it up with
   same-provider switching for lanes. **Default: no.**
7. **Spawn into a spent window.** Refuse a spawn (exit 75) on a route whose
   latest structured reading says its window is spent? Recommended: yes.
   **Default: yes.**
8. **Enable shows a review.** `lanes enable` prints the review and asks
   y/N, with `--yes` for a script the person runs? Recommended: yes.
   **Default: yes.**
9. **Live trial.** Run the trial in [section 4](#4-testing-without-provider-requests)
   once slice 1 is installed, as the owner's step? Recommended: yes.
   **Default: yes.**
10. **Order.** Antigravity ACP lanes before Grok Build and the generic ACP
    adapter? Antigravity has live runs, `--add-dir` and documented modes;
    Grok Build's permission frame is still unseen. Recommended: Antigravity
    first. **Default: antigravity.**

## Not covered and not verified

- No Codex lane has run. No Codex coordinator has requested one.
- Every Codex documentation statement above marked "summarised" was read
  through a fetch tool's summary, not quoted from the page.
- Whether `codex exec` waits for an approval in any mode, what its `--json`
  error fields are at a real limit, and whether `-c` merges or replaces
  writable roots are not documented where looked.
- Linux and Windows: Codex uses a different sandbox there. Whether a lane
  started inside a sandboxed coordinator inherits it is not known for either.
- Moving a loop with its lanes, lane cleanup and inventory for Codex lanes
  are outside these slices, as for Claude lanes today.
