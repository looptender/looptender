# Antigravity lanes: what is decided, what `agy 1.6.5` shows, what is open

Status: design note, 2026-12-30. Nothing here is built. Questions at the end.

Lanes on Antigravity are slice 2 of [lanes on every provider](lanes-every-provider.md#slices) and of [ACP lanes](acp-lanes.md#5-slices), and those pages hold the decisions. Today `lanes spawn` refuses the route as not supported ([native lanes](../native-lanes.md)). This note checks those decisions against the installed `agy 1.6.5` and lists what a first pull request needs.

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

1. **A lane needs a mode, and the route has no key for one.** A new session starts in `default`, where every edit asks, so every lane turn that edits would end in a permission request and hold. `antigravity` routes have `model`, `effort`, `sandbox`, `add_dir` and `agent`, but no mode. The decision "the lane's mode is the person's" therefore needs a route key, `antigravity.mode`, that a person sets, `lanes enable` shows, and the runner sets with `session/set_config_option` after each open and checks from the echo, exactly as it does for the model. Looptender never chooses a mode by itself: a route without the key keeps `agy`'s own default, and such a route is refused for lanes.
2. **`accept-edits` covers edits, not commands.** By its description a lane in `accept-edits` still asks before a command, unless the person's own `agy` permission rules allow it. A lane that runs a test would then hold as waiting on a person. That is the decided behaviour, but it limits what an Antigravity lane can finish alone, and `lanes enable` should say so.
3. **The handoff folder has two ways in.** The decided `--add-dir` works at process start and the factory already builds it from `add_dir`. `additionalDirectories` on `session/new` also exists, but only for a new session. The flag is simpler and applies to resumed turns too.
4. **Sharing one login looks possible, not proven.** Opening and resuming at once works. Two turns reaching the model at once, and what that does to the shared usage window, were not run.

## A first pull request

1. `antigravity.mode` for any Antigravity route: an optional key, limited to the values the agent advertises, set and checked after each open, refused when the agent does not echo it. Useful for a coordinator too, and independent of lanes.
2. Lanes: accept an Antigravity route with `mode: accept-edits` in the lane route checks, build the lane's agent with the worktree as its working directory and the handoff folder in `add_dir`, start and settle through the ACP runner, and write the ACP session identity into the lane record.
3. A permission request, or a question sent as an ACP form once that hold is built, settles the lane as `waiting` on a person. A spent usage reading refuses `lanes spawn` with exit 75; a limit during a turn holds the lane.
4. `lanes enable` shows the mode, the added folder, that commands still ask, and that lanes spend the coordinator's Antigravity allowance.

## What stays unknown without a real turn

- Whether `accept-edits` lets a lane write in the folder added with `--add-dir`, or only in its working directory.
- Whether a command in `accept-edits` asks, and whether that request reaches the client as `session/request_permission`.
- Whether two turns at once on one login work, and how they draw on the usage window.
- Whether `--process-per-session` or `--sandbox` changes any of this.
- Anything on Linux or Windows.

## Questions

1. Add `antigravity.mode` as a person-set route key, set through `session/set_config_option`? Recommended: yes; it is the person's configuration, shown at `lanes enable`, and nothing else can make a lane edit.
2. Should lanes require `accept-edits`, or also allow `plan` for a read-only lane? Recommended: require `accept-edits` first; a read-only lane can come later.
3. May Antigravity lanes land fixture-tested and stay refused by `lanes spawn` until one live lane turn on the real account shows an edit and a handoff? Recommended: yes, keep the refusal until that turn; unlike a hold, a lane that silently cannot write its handoff wastes a turn of a small allowance.
