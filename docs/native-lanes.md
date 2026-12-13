# Looptender lanes (unreleased)

A Looptender lane is a git worktree and a headless agent session that
Looptender starts for a loop and records with that loop as its parent. It
works for a coordinator on any harness, not only BB. The design and the
decisions it asks for are in
[docs/design/native-lanes.md](design/native-lanes.md), and lanes on other
providers in [docs/design/lanes-every-provider.md](design/lanes-every-provider.md).
This build runs headless Claude Code and Codex lanes. Lanes follow the
coordinator's provider: a loop whose primary route is Codex gets Codex lanes,
and a Claude Code loop keeps Claude Code lanes.

## Enable, with caps

Spawning is off until a person enables it for the loop, from an ordinary
terminal (it is refused inside a supervised session or a BB thread):

```sh
looptender lanes enable  -c /private/example/looptender.yaml --max-active 2 --max-per-day 12
looptender lanes disable -c /private/example/looptender.yaml
```

Both caps are required. Disabling stops new spawns and keeps existing lanes.

Enable prints a review and asks before writing anything:

```text
Lanes for loop example-coordinator
  Lane provider   codex, the coordinator's own
  Routes          primary (codex, example-model)
  Sandbox         workspace-write, network as each route's Codex configuration sets it
  A lane writes   its worktree; its handoff folder; temporary folders (/tmp, $TMPDIR);
                  and any writable folders your own Codex configuration adds
  Your config     not read by Looptender: its writable roots, MCP servers, trusted projects
                  and profiles apply to every lane on that account
  Started by      lanes spawn, when the coordinator or you run it
  Caps            2 running, 12 a day
  Never           another provider, sandbox bypass, approval flags; a lane at a limit is held
Enable lanes for example-coordinator? [y/N]
```

- Only `y` or `yes` enables lanes. `--yes` skips the question, for a script
  the person runs.
- The lane provider is the primary route's provider and is recorded for the
  loop. `--provider claude-code` or `--provider codex` names another one; the
  review then says "chosen by you", and it is the only way a loop gets lanes
  on a provider other than its coordinator's. A primary route with no
  provider (for example a BB thread with no `provider:`) needs `--provider`.
- Routes on the lane provider that cannot run lanes are listed with the
  reason. Enable refuses when none can.
- A loop enabled by an earlier build has no recorded lane provider and keeps
  Claude Code lanes until a person enables it again.
- Claude Code is the default lane provider and is not recorded. Recording any
  other lane provider, or a lane's session (below), writes the lanes record
  as version 2. From this build every new lane records where its session is
  saved, and a lane that settles records its session ID, so a Claude Code
  loop's record becomes version 2 at its first spawn, or when a lane that was
  running at the upgrade settles. A version 1 record with neither stays
  version 1.
- Rolling back to any earlier build after a loop's record became version 2:
  v0.5.0 and earlier read version 1 only, and builds after v0.5.0 that
  predate the session fields refuse a record carrying them. That build
  cannot read the record, treats the loop's child work as
  unverified and never wakes the loop, and its `lanes enable` and
  `lanes disable` cannot rewrite the record either. Restore that loop's
  `lanes.json` from a backup taken before the upgrade, or install the newer
  build again.

## Spawn

```sh
looptender lanes spawn -c /private/example/looptender.yaml --id docs --route primary \
  --repo /work/example-app --base origin/main --branch lt/docs \
  --prompt-file /private/example/briefs/docs.md
```

- `--route` is `primary` or the ID of an enabled candidate in the loop's
  fallbacks file, on the loop's lane provider (`adapter: claude` or
  `adapter: codex`). The route's account, model, effort, permission mode,
  budget and environment are used as configured. Only its working directory
  becomes the lane's worktree.
- A Codex lane route needs `sandbox: workspace-write`. Any other value, or
  none (Codex's own default is read-only), is refused. The route's
  `extra_args` are refused, in every spelling (`--flag value`,
  `--flag=value`, joined short forms), when they carry:
  `--dangerously-bypass-approvals-and-sandbox`, `--dangerously-bypass-hook-trust`,
  `--approve-for-me`, `--trust`, `-s`/`--sandbox`, `--add-dir`, `-C`/`--cd`,
  `--worktree`, `-p`/`--profile`, `--remote`, `--remote-auth-token-env`,
  `--ignore-rules`, `--ignore-user-config`, `--enable`, `--disable`,
  `-o`/`--output-last-message`, `--cyber-access-program`, and the older
  `--yolo`, `--full-auto` and `-a`/`--ask-for-approval`; or a `-c`/`--config`
  setting whose key starts with `sandbox`, `approval`, `approvals`,
  `auto_review`, `apps`, `profile`, `profiles`, `permissions`,
  `default_permissions`, `features`, `hooks`, `notify`,
  `allow_symlinked_codex_home`, `writable_roots`, `projects` or
  `mcp_servers`. This list covers the route's `extra_args` only. It was
  checked against `codex exec --help` of Codex 0.173.0 and Codex's
  configuration reference on 2026-12-13; a later Codex may add options it
  does not cover. Looptender passes no approval option and never sets network
  access.
- The person's own Codex configuration (`config.toml` and profile files in
  the route's `CODEX_HOME`) is the person's responsibility: Looptender does
  not read it. Its writable roots, network setting, MCP servers (which run
  outside the sandbox), trusted projects and profiles apply to every lane on
  that account. By default a `workspace-write` lane can also write the
  temporary folders (`/tmp` and `$TMPDIR`). Enable says so.
- A Codex lane's first turn adds exactly one writable folder, its handoff
  folder, with `--add-dir`. A resumed session keeps the folders it started
  with.
- Grok Build, Antigravity and other ACP routes are refused as not supported
  yet.
- The brief is copied into the lane's directory.
- The worktree is `<state_dir>/native-lanes/<id>/worktree`, on a new branch
  made with `git worktree add -b`. Looptender never commits, pushes, merges
  or deletes anything there.
- The session is given `LOOPTENDER_LANE_ID` and `LOOPTENDER_LANE_HANDOFF`.
  The lane writes its [handoff document](assignments.md#lane-document-coordinator-import-acknowledgement)
  to that path, with `declaredBy` set to its lane ID. The path is in the
  lane's handoff folder, `<state_dir>/native-lanes/<id>/out/`, apart from the
  turn records a check reads, so a lane that can write its handoff cannot
  rewrite its own turn record. A lane spawned by an earlier build keeps its
  handoff at `native-lanes/<id>/handoff.json`, and a check still reads it
  there. Looptender appends the
  exact schema to the brief it sends: an example object with the lane's ID, the
  rules for each outcome, and the check
  `looptender assignment handoff --draft --file "$LOOPTENDER_LANE_HANDOFF"`.
  Inside the lane, where `LOOPTENDER_LANE_ID` is set, or with `--lane ID`,
  that check applies the rule settlement applies and, on a refusal, prints the
  same reason `lanes show` gives.
  Only the schema's fields are accepted; anything else goes in `report.md`.
- A lane may also write a free-text `report.md` beside the handoff document,
  in the same folder. Looptender never reads it to decide anything. Studio's
  Work page shows it read-only when a person asks for it
  ([Studio API](studio-api.md#work-read-only)).
- Exit 75 means the machine's load, `--max-active` or `--max-per-day` refused
  the spawn, or the loop's latest structured usage-limit reading says the
  route's window is spent until a time still in the future. Try again later. A lane whose turn could not be confirmed started
  is recorded as `unknown`. It holds its slot and is never started again.
- This build has no command that releases an `unknown` lane: `lanes stop`
  comes in slice 2, and `lanes disable` keeps lanes as they are. Until then,
  a person who has checked that the lane's turn is not running (`lanes show`
  names its directory; the runner's `run.json` and `exit` files are there)
  raises the cap from their own terminal, for example
  `looptender lanes enable -c CONFIG --max-active 3 --max-per-day 12`. The
  unknown lane stays in the record as history and keeps counting toward the
  per-day cap for 24 hours. Do not edit `lanes.json` by hand.
- Only the loop's own session (or a person) may spawn for a loop. A lane
  cannot spawn lanes.

## Watch and finish

```sh
looptender lanes list -c /private/example/looptender.yaml [--json]
looptender lanes show -c /private/example/looptender.yaml [--json] docs
```

`lanes spawn`, `lanes list` and `lanes show` give each lane's place in Studio,
as a location rather than a link: `see it in: Studio → Work →
example-coordinator → docs` (`studio` with `--json`), naming the coordinator
as Studio does. Looptender does not print a Studio address: opening Studio
mints a one-time address for the person who runs `looptender panel`, and
nothing here starts it. A coordinator that starts lanes, or is asked about
them, lists them with their state and that place; the finished-lanes notice
in its wake says so in one sentence. This is guidance only and grants
nothing.

### A lane's session

Each lane records two things about its agent session, both from structured
sources only:

- **Where the session is saved** (`sessionHome`), decided when the lane is
  spawned from the environment its turn gets: `route` when the route's own
  `env` sets `CLAUDE_CONFIG_DIR` (Claude Code) or `CODEX_HOME` (Codex),
  `environment` when the route does not and the environment `lanes spawn`
  ran in does, `default` otherwise. Never the folder's path or an account
  name.
- **The session ID** (`sessionId`), recorded when the turn ends, from the
  runner's structured output: Claude Code's final `session_id`, or Codex's
  `thread.started` `thread_id`. Never read from transcript text. A lane that
  ended without one (a crash, or an earlier build) says `session: not
  recorded`.

For a settled lane with a session, `lanes show` prints a terminal command
that resumes it in its worktree (`resume` with `--json`), for example
`cd '<worktree>' && claude --resume <id>` or `... && codex resume <id>`.
When the session is not in the provider's default folder it says to set the
same `CLAUDE_CONFIG_DIR` or `CODEX_HOME` first. Looptender never runs that
command, and does not see or record anything a resumed session does. Studio
shows the same ID and command in a lane's detail, locally only. Whether
`codex resume` finds a session that `codex exec` started has not been checked
live.

`status` shows one `lanes:` line for a loop that has lanes.

At every check of the parent loop, running lanes count as child work, so the
coordinator is not woken or nudged while they run. A lane whose turn has
ended is recorded from structured fields only:

| Turn | Handoff | State |
| --- | --- | --- |
| ended cleanly | valid | `settled`, with its outcome |
| ended cleanly | missing or invalid | `no_handoff` |
| ended with an error | any | `error`, with the error class |

For a Codex lane the turn is read from the runner's exit status and Codex's
`turn.completed`, `turn.failed` and `error` events. A lane that ends at a
usage limit, a refusal, a policy block or an account restriction settles as
`error` with that class and is held: it is never started again and never moved
to another route, account or provider. An unclassified failure is `unknown`
and triggers nothing.

For a `no_handoff` lane, `lanes show` reads the handoff file again and adds
`handoff not accepted:` (`handoffNotAccepted` with `--json`) and the reason, for example a missing file, missing required fields, fields the schema
does not define (by name), or a `declaredBy` that is not the lane's ID, with
the path it read (`handoffRead` with `--json`): the `out/` folder, or the
earlier `handoff.json` when only that exists. "No handoff file was written"
means neither exists. The reason never quotes field values.

A turn ending is not completion. The coordinator is woken once for finished
lanes it has not been told about, under the same conditions as any idle wake:
inside the window, nothing queued, the minimum wake interval kept. Every hold,
pause and stop still wins. The wake carries one fixed line per lane, never
the lane's output:

```text
Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c /private/example/looptender.yaml docs
```

A send the agent did not accept is tried again at later wakes, up to
`loop.errors.max_reprompts` times.

## Not yet

A Codex coordinator that runs inside Codex's own sandbox cannot start a lane
with this build: a lane started from inside that sandbox would inherit it,
and the coordinator cannot write the lanes record outside its writable roots.
Having the loop's supervisor start a lane the coordinator requested is the
next part of this slice, and waits for the owner's AGENTS.md wording. Until
then a person at a terminal, or a coordinator that is not sandboxed, spawns
Codex lanes.

Not verified for Codex, because Codex's own sandbox cannot run inside the
loopback-only test sandbox: whether a lane can commit in its linked worktree
(its Git directory is outside the worktree; if not, the repository's Git
common directory may be added as a writable root, shown at enable), whether
its handoff write is allowed, what a real usage limit looks like in `exec
--json`, whether two sessions in one `CODEX_HOME` interfere, and pushing from
a lane. These wait for the owner's live trial.

ACP routes, `lanes stop`, follow-up turns, native lanes in `lanes
inventory` and `lanes cleanup`, moving lanes with a loop, opening a lane in a
provider's app, and a lane's transcript are later slices. Studio's Work page
lists native lanes read-only, and says "No transcript recorded for this lane"
instead of offering a reply that would reach no one. The menu shows "N lanes
running" under each coordinator with running lanes (Looptender lanes and BB
lanes working at its last check), which opens Studio's Work page on it; a
Looptender lane that ended in error in the last 72 hours (so a Friday
failure still shows on Monday; an end time in the future does not count)
raises the same "has a failed lane" notice as a BB lane. Every check in this repository uses stand-in agents. No real Codex lane has
run.
