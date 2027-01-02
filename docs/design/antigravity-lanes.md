# Antigravity lanes

Coordinator routes and the lane path are built and tested with stand-ins. A person can review and enable lanes. Starts still await the live trial.

Lanes on Antigravity are slice 2 of [lanes on every provider](lanes-every-provider.md#slices) and of [ACP lanes](acp-lanes.md#5-slices), and those pages hold the decisions. Today `lanes spawn` refuses to start the route pending that trial ([native lanes](../native-lanes.md)). This note checks those decisions against the installed `agy 1.6.5` and records the remaining work.

## Already decided

- A lane starts through the adapter factory, on the same ACP runner a coordinator uses, with its files under `native-lanes/<id>/`.
- The handoff folder is added with `--add-dir`.
- A permission request in a lane settles it as `waiting` with blocker `person`: held, announced once, never answered.
- The lane's mode is the person's. `lanes enable` shows it, and a route whose every edit asks is refused for lanes.
- Antigravity has one login per device, so lanes share the coordinator's. Opus stays refused.
- A lane at a usage limit holds and is never moved to another route.

## What `agy 1.6.5` shows

From `agy acp --help` and sandboxed stand-in runs on macOS arm64, 2026-12-30: scratch home, a fictional API key, no non-loopback network, no real login, no prompt sent.

| Question | Answer |
| --- | --- |
| Does `agy acp` take `--add-dir`? | Yes, repeatable. A process started with it answered `initialize` and `session/new` as usual. |
| Is there a per-session way to add a folder? | `initialize` advertises `sessionCapabilities.additionalDirectories`, and `session/new` with `additionalDirectories` was accepted. |
| Which modes exist? | `session/new` returns three: `default` ("Ask before edits and commands, per your permission settings"), `accept-edits` ("Approve file edits in the workspace without asking") and `plan`. A new session is in `default`. |
| Can a client set the mode? | Yes: `session/set_config_option` with `configId: "mode"`. The reply echoes `mode: accept-edits`, and a `current_mode_update` and a `config_option_update` follow. An unknown value is refused with `-32602`. |
| Can two `agy acp` processes use one login at once? | Two processes in one home each opened a new conversation while the other was open, and both resumed the same conversation at once, with no error. No prompt was sent in either. |
| Other flags | `--sandbox` (already a route key), `--process-per-session`, and `--dangerously-skip-permissions`, which Looptender must never pass. |

## What that changes

1. **The person chooses the mode.** The [route setting](../antigravity.md#permission-mode) applies to coordinators today. A lane must have an explicit mode that lets it edit.
2. **`accept-edits` covers edits, not commands.** By its description a lane in `accept-edits` still asks before a command, unless the person's own `agy` permission rules allow it. A lane that runs a test would then hold as waiting on a person. That is the decided behaviour, but it limits what an Antigravity lane can finish alone, and `lanes enable` says so.
3. **The handoff folder has two ways in.** The decided `--add-dir` works at process start and the factory already builds it from `add_dir`. `additionalDirectories` on `session/new` also exists, but only for a new session. The flag is simpler and applies to resumed turns too.
4. **Sharing one login looks possible, not proven.** Opening and resuming at once works. Two turns reaching the model at once, and what that does to the shared usage window, were not run.

## Slices

1. Built for coordinators. Looptender checks the configured mode after each open, before sending a prompt.
2. Built behind the start check. The lane uses the coordinator's ACP runner with its own worktree and handoff folder. Settlement saves the ACP session UUID in the existing lane record.
3. Tested with stand-ins. Permission requests and form questions take precedence over a handoff. The lane settles as `waiting`. The notice and lane views read the blocker from the runner's permission record. A spent usage window defers the start with exit 75. A limit during the turn holds the lane.
4. Built. The [enable review](../native-lanes.md#antigravity-lane-review) shows the mode, folders, command permissions and shared allowance.

## What stays unknown without a real turn

- Whether `accept-edits` lets a lane write in the folder added with `--add-dir`, or only in its working directory.
- Whether a command in `accept-edits` asks, and whether that request reaches the client as `session/request_permission`.
- Whether two turns at once on one login work, and how they draw on the usage window.
- Whether `--process-per-session` or `--sandbox` changes any of this.
- Anything on Linux or Windows.

## Chosen

1. Only the person sets `antigravity.mode` on a route.
2. Lanes will require `accept-edits` at first. Read-only lanes can come later.
3. Keep refusing Antigravity in `lanes spawn` until one real lane turn edits a file and writes its handoff. Ask the owner before that turn.
