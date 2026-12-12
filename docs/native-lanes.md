# Looptender lanes (unreleased)

A Looptender lane is a git worktree and a headless agent session that
Looptender starts for a loop and records with that loop as its parent. It
works for a coordinator on any harness, not only BB. The design and the
decisions it asks for are in
[docs/design/native-lanes.md](design/native-lanes.md). This build runs
headless Claude Code lanes only.

## Enable, with caps

Spawning is off until a person enables it for the loop, from an ordinary
terminal (it is refused inside a supervised session or a BB thread):

```sh
looptender lanes enable  -c /private/example/looptender.yaml --max-active 2 --max-per-day 12
looptender lanes disable -c /private/example/looptender.yaml
```

Both caps are required. Disabling stops new spawns and keeps existing lanes.

## Spawn

```sh
looptender lanes spawn -c /private/example/looptender.yaml --id docs --route primary \
  --repo /work/example-app --base origin/main --branch lt/docs \
  --prompt-file /private/example/briefs/docs.md
```

- `--route` is `primary` or the ID of an enabled candidate in the loop's
  fallbacks file, with `adapter: claude`. The route's account, model, effort,
  permission mode, budget and environment are used as configured. Only its
  working directory becomes the lane's worktree.
- The brief is copied into the lane's directory.
- The worktree is `<state_dir>/native-lanes/<id>/worktree`, on a new branch
  made with `git worktree add -b`. Looptender never commits, pushes, merges
  or deletes anything there.
- The session is given `LOOPTENDER_LANE_ID` and `LOOPTENDER_LANE_HANDOFF`.
  The lane writes its [handoff document](assignments.md#lane-document-coordinator-import-acknowledgement)
  to that path, with `declaredBy` set to its lane ID. Looptender appends the
  exact schema to the brief it sends: an example object with the lane's ID, the
  rules for each outcome, and the check
  `looptender assignment handoff --draft --file "$LOOPTENDER_LANE_HANDOFF"`.
  Inside the lane, where `LOOPTENDER_LANE_ID` is set, or with `--lane ID`,
  that check applies the rule settlement applies and, on a refusal, prints the
  same reason `lanes show` gives.
  Only the schema's fields are accepted; anything else goes in `report.md`.
- A lane may also write a free-text `report.md` beside the handoff document,
  in the same directory. Looptender never reads it to decide anything. Studio's
  Work page shows it read-only when a person asks for it
  ([Studio API](studio-api.md#work-read-only)).
- Exit 75 means the machine's load, `--max-active` or `--max-per-day` refused
  the spawn. Try again later. A lane whose turn could not be confirmed started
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

`status` shows one `lanes:` line for a loop that has lanes.

At every check of the parent loop, running lanes count as child work, so the
coordinator is not woken or nudged while they run. A lane whose turn has
ended is recorded from structured fields only:

| Turn | Handoff | State |
| --- | --- | --- |
| ended cleanly | valid | `settled`, with its outcome |
| ended cleanly | missing or invalid | `no_handoff` |
| ended with an error | any | `error`, with the error class |

For a `no_handoff` lane, `lanes show` reads the handoff file again and adds
`handoff not accepted:` (`handoffNotAccepted` with `--json`) and the reason, for example a missing file, missing required fields, fields the schema
does not define (by name), or a `declaredBy` that is not the lane's ID. The
reason never quotes field values.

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

Codex and ACP routes, `lanes stop`, follow-up turns, native lanes in `lanes
inventory` and `lanes cleanup`, moving lanes with a loop, and the panel are
later slices. Studio's Work page lists native lanes read-only. Every check so far uses stand-in agents. No real Claude Code run
in a worktree has been verified.
