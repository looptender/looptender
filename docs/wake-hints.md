# Wake hints

`looptender hint` is a single, payload-free entry point for external signals (such as a headless session exit, a BB plugin notice, a local hook, a manual CLI call, or an external scheduler) to record that a loop may need a check, and optionally run one bounded check under the loop's normal supervision rules.

## Command

```sh
looptender hint -c /path/to/looptender.yaml \
  --source hook \
  [--event-id ID] \
  [--expires RFC3339] \
  [--check] \
  [--min-interval 15s] \
  [--json]

looptender hint -c /path/to/looptender.yaml --stats [--json]
```

- `-c FILE`: loop configuration file (same default resolution as `looptender tick`).
- `--source SOURCE` (required): one of the five allowlisted sources:
  - `headless_exit`
  - `bb_plugin`
  - `hook`
  - `cli`
  - `scheduler`
- `--event-id ID` (optional): deduplication key, at most 64 characters matching `[A-Za-z0-9._:-]+`.
- `--expires RFC3339` (optional): UTC expiry timestamp. If the current time is at or after `--expires`, the hint returns verdict `expired` without writing `wake-hint.json` or running a check.
- `--check` (optional): when the recorded verdict is `run`, runs **one** normal loop check through the same lock, ownership, loaded-configuration, stop, pause, hold, and send-limit rules as `looptender tick`. When the verdict is `coalesced`, `rate_limited`, `duplicate`, or `expired`, no check runs.
- `--min-interval DURATION` (optional): minimum spacing between triggered checks. Defaults to `15s`; values below `1s` are refused.
- `--stats` (optional, read-only): prints per-source counters and hint-to-check delay summary from `wake-hint.json` without creating or modifying any file. Requires no `--source` and cannot be combined with `--source`, `--event-id`, `--expires`, or `--check`.
- `--json` (optional): emits one machine-readable JSON object with the loop name, verdict, source, pending/coalesced state, `recorded`, `checked`, and (when `--check` ran) `checkExitCode` and `checkResult` (or, with `--stats`, the read-only summary and bounded recent delay samples).

## Payload-free guarantee

Wake hints carry no prompt, message, transcript, or free-form text:

- `--source` accepts only the five enum values listed above.
- `--event-id` accepts only `[A-Za-z0-9._:-]+` up to 64 bytes.
- Positional arguments and unknown flags are rejected with exit code `2`.
- `wake-hint.json` is decoded with unknown fields rejected, so arbitrary payloads cannot be smuggled through the sidecar file.

## Verdicts, coalescing, and rate limits

Every hint evaluation returns one of five explicit verdicts:

| Verdict | Meaning | Writes `wake-hint.json` | Runs `--check` |
| --- | --- | --- | --- |
| `run` | Accepted and within rate limits; eligible to trigger one check | Yes | Yes (if `--check`) |
| `coalesced` | Another hint is already pending; `coalescedCount` increments and `lastSource` updates | Yes | No |
| `rate_limited` | Within `--min-interval` of `lastTriggeredAt` or at the hourly trigger cap (`60/hour` default, `240/hour` hard ceiling); recorded as pending with `retryAfter` | Yes | No |
| `duplicate` | `--event-id` is already in the bounded `seenEventIds` ring (up to 64 entries); `coalescedCount` is unchanged | No | No |
| `expired` | Current time is at or past `--expires` | No | No |

Rate-limit trigger timestamps are pruned to a rolling 1-hour window. Once a trigger ages past 1 hour and the minimum interval has elapsed, new hints are eligible to return `run` again.

## Storage and fail-closed behavior

- State is persisted in `<loop state dir>/wake-hint.json` (`version: 1`) with private `0600` permissions using atomic file replacement, serialized by `<loop state dir>/wake-hint.lock`.
- Storing wake-hint state in its own sidecar keeps the build-adoption state format unchanged.
- If `wake-hint.json` is unreadable, symlinked, has an unsupported version, or contains corrupt/unknown JSON, `looptender hint` fails closed with exit code `1` and does not run a check.
- A wake hint never weakens any hold or control: `stop`, `pause`, `disable`, `complete`, `await-user`, and send limits retain full precedence during `--check`.

## Headless turn-exit hints (E2)

When Looptender's detached turn wrapper finishes a headless Claude Code or Codex turn, or a turn over ACP (Antigravity, Grok Build and any other ACP agent; from v0.7.0), inside a loop state directory (`<stateDir>/targets/<target>` with an existing `state.json` or `control.json`), it records a best-effort, payload-free wake hint immediately **after** the turn's `exit` file is durably published and the turn lock is released:

- `source` is `headless_exit`.
- `eventId` is `"headless-exit:"` followed by an opaque SHA-256 turn digest derived only from the turn's stop key and start timestamp, or for ACP from the turn's random identifier (no prompt, transcript, stdout, stderr, or filesystem path).
- Any error writing `wake-hint.json` is ignored so the wrapper's exit code, `exit` file, and turn outcome are never altered.
- If the runner directory is not inside a loop state directory, no wake hint is written.

## BB plugin event forwarding (E3)

The BB plugin (`integrations/bb-plugin-keepgoing/server.ts`, `wake-hint-forwarder.ts`, `wake-hint-host.ts`) listens for four BB lifecycle events and forwards payload-free wake hints to matching supervised loops:

- Forwarded events: `turn.failed`, `thread.failed`, `thread.idle`, and `interaction.pending`.
- Command shape: runs `looptender hint -c <configPath> --source bb_plugin --event-id <safeId> --json` (never `--check`, 5-second timeout, 64 KiB output cap) locally or through the BB host RPC.
- Payload-free and hashed IDs: all event payload text is dropped; `<safeId>` is `bb:<event>:<16-hex>` (a truncated SHA-256 of the event name, thread ID, and per-event nonce, matching `^[A-Za-z0-9._:-]{1,64}$`).
- Coalescing and quiet failure: concurrent bursts are coalesced per thread during target resolution and per loop config path while a hint call is in flight, in-flight calls abort on plugin disposal, and host errors, timeouts, or older `looptender` binaries without `hint` fail quietly without altering BB thread state or loop controls.
- Verification status: fixture-tested only; live BB host and E2 daemon verification remains open.

## Daemon early wakeup on pending hints

During its inter-tick wait loop, the daemon checks for a pending wake hint via `wakehint.ConsumePending` strictly **after** checking context cancellation, scheduled deadline, and control/reply/claim changes:

- If `wake-hint.json` does not exist, the check returns immediately without acquiring a lock or writing any file.
- Stop, pause, disable, complete, await-user, and superseded controls always win: a pending wake hint never wakes a held or inactive loop early.
- When the loop is active and both the minimum interval (`15s` default) and hourly cap (`60/hour` default) allow a trigger, the pending hint is atomically consumed (`pending: false`, `coalescedCount: 0`, trigger timestamp recorded) and the daemon breaks its wait early to run a normal check.
- From v0.7.0, five short turns in a row that changed nothing Looptender can see turn early checks off: the hint stays `pending: true` and the daemon checks at its ordinary interval until a longer turn or a change ([when early checks stop](operations.md#when-early-checks-stop)).
- When still inside cooldown or at the hourly cap, the hint stays `pending: true` and the daemon continues waiting without tight-looping.
- If `wake-hint.json` is corrupt or unreadable, the daemon logs a warning once per wait and falls back to its normal scheduled interval.

## Hint-to-check delay metrics (E6)

`wake-hint.json` carries an optional, backwards-compatible `metrics` block (legacy v1 files without `metrics` continue to load cleanly) with strictly payload-free counters and bounded recent delay samples:

- `bySource`: per-allowlisted-source counters for `recorded`, `triggered`, `coalesced`, `duplicated`, `rateLimited`, and `expired` verdicts.
- `recentDelays`: bounded ring of at most 32 `{source, receivedAt, triggeredAt, delayMs}` entries (`delayMs` clamped `>= 0`), recorded atomically whenever `RecordAndConsume` or `ConsumePending` triggers a check from a pending hint (`firstPendingAt` / `receivedAt` to check trigger).
- `Summary()` computes total counts, per-source totals, and `min`/`median`/`max` `delayMs` with no raw event IDs, transcripts, prompts, or paths.
- Inspect read-only metrics with `looptender hint -c <config> --stats [--json]`. When `wake-hint.json` does not exist yet, `--stats` reports `present=false` without creating the state directory, lock, or sidecar file.

## Without a resident daemon (E7)

You do not need a resident `looptender daemon` process to act on wake hints quickly. Linux `systemd` user units and macOS `launchd` LaunchAgents can wake on a file change or a local Unix domain socket connection, run **one bounded check**, and exit.

Looptender never installs, enables, or starts these units, and never enables systemd lingering on its own. Copy and edit the fictional paths (`example-loop`, `/home/example`, `/Users/example`) manually.

### Keep the periodic schedule as the safety net

Event-driven activation is an accelerator, not a replacement for the loop's ordinary schedule. Always keep a periodic schedule running alongside the wake-hint unit (for example, [`examples/schedulers/crontab.txt`](../examples/schedulers/crontab.txt) on Linux or [`examples/schedulers/launchd.plist`](../examples/schedulers/launchd.plist) with `StartInterval` on macOS).

- If a hint is missed, coalesced, or rate-limited, the loop loses at most one normal scheduled interval.
- Running a periodic check and a hint-triggered check for the same loop is safe: `looptender tick` acquires the loop's tick lock and exits `75` without acting when another check is already running.

### Why these triggers do not self-loop

Choosing the right command for each trigger mechanism is critical to avoid an infinite re-trigger loop:

- **Path watchers (`PathChanged=` / `WatchPaths`) must invoke `looptender tick`, never `looptender hint --check`.** Emitters such as headless turn exit (E2) or `looptender hint --source ...` (without `--check`) atomically replace `<loop state dir>/wake-hint.json`. `looptender tick` only reads and writes loop state (`state.json`) and never writes `wake-hint.json`, so it cannot re-trigger the path watcher. Invoking `looptender hint --check` from a path watcher would rewrite `wake-hint.json` on every run and immediately re-trigger itself.
- **Socket activators (`.socket` / `Sockets`) safely invoke `looptender hint --source hook --check`.** The trigger is a local connection to a separate Unix domain socket, not a write to `wake-hint.json`. Both examples configure the service manager to `accept()` each connection before spawning the oneshot process (`Accept=yes` on systemd; `inetdCompatibility` with `Wait=false` on launchd), so the listening socket queue is drained cleanly when `looptender hint` exits even though `looptender hint` never calls `accept()` or reads stdin.

### Linux: systemd user units

Two patterns are provided under `examples/schedulers/`:

1. **Path-activated (watches `wake-hint.json`):**
   - [`examples/schedulers/looptender-hint@.path`](../examples/schedulers/looptender-hint@.path)
   - [`examples/schedulers/looptender-hint@.service`](../examples/schedulers/looptender-hint@.service)

   Install and enable manually (replace `example-loop` with your loop name):

   ```sh
   install -d -m 0700 ~/.config/systemd/user
   install -m 0600 examples/schedulers/looptender-hint@.path \
     examples/schedulers/looptender-hint@.service \
     ~/.config/systemd/user/
   systemctl --user daemon-reload
   systemctl --user enable --now looptender-hint@example-loop.path
   ```

   Remove:

   ```sh
   systemctl --user disable --now looptender-hint@example-loop.path
   rm -f ~/.config/systemd/user/looptender-hint@.path \
     ~/.config/systemd/user/looptender-hint@.service
   systemctl --user daemon-reload
   ```

   While `looptender-hint@example-loop.service` (`Type=oneshot`) is running, systemd does not start a second concurrent instance. `StartLimitIntervalSec=60` and `StartLimitBurst=4` bound bursts, and `SuccessExitStatus=75` treats a lock-skipped or yielded tick as clean.

2. **Socket-activated (explicit local Unix socket trigger):**
   - [`examples/schedulers/looptender-hint-example-loop.socket`](../examples/schedulers/looptender-hint-example-loop.socket)
   - [`examples/schedulers/looptender-hint-example-loop@.service`](../examples/schedulers/looptender-hint-example-loop@.service)

   With `Accept=yes`, systemd spawns a per-connection template instance (`<name>@<connection>.service`), so the socket unit itself is a per-loop unit rather than a template. Copy both files to `~/.config/systemd/user/` (mode `0600`), replace `example-loop` and `/home/example/...` with your loop name and config path, then enable the socket:

   ```sh
   systemctl --user daemon-reload
   systemctl --user enable --now looptender-hint-example-loop.socket
   ```

   Trigger one bounded check by connecting and closing the private socket (for example with `socat /dev/null UNIX-CONNECT:"$XDG_RUNTIME_DIR/looptender/example-loop/wake-hint.sock"`). `MaxConnections=1` serializes activations, `StartLimitIntervalSec=60` / `StartLimitBurst=4` bounds bursts, and `looptender hint --source hook --check` enforces `--min-interval` (`15s` default) and the hourly cap (`60/hour` default) while recording E6 delay metrics.

   Remove:

   ```sh
   systemctl --user disable --now looptender-hint-example-loop.socket
   rm -f ~/.config/systemd/user/looptender-hint-example-loop.socket \
     ~/.config/systemd/user/looptender-hint-example-loop@.service
   systemctl --user daemon-reload
   ```

### macOS: launchd user LaunchAgents

Two LaunchAgent plists are provided under `examples/schedulers/`:

1. **Socket-activated (`Sockets` + `inetdCompatibility`):**
   - [`examples/schedulers/looptender-hint.launchd.plist`](../examples/schedulers/looptender-hint.launchd.plist)

   Listens on a private `0600` Unix domain socket (`SockPathMode` `384`, which is octal `0600` in decimal) inside a `0700` loop state directory, with `inetdCompatibility` `Wait=false` so launchd accepts each connection before running `looptender hint -c ... --source hook --check`. `ThrottleInterval` (`15`) and `looptender hint --check` rate-limit bursts.

   Ensure the parent state directory exists with mode `0700`, copy the plist to `~/Library/LaunchAgents/` (mode `0600`), replace the fictional paths, and load it alongside your periodic [`launchd.plist`](../examples/schedulers/launchd.plist):

   ```sh
   mkdir -m 0700 -p /Users/example/.local/state/agent-loops/example-loop
   install -m 0600 examples/schedulers/looptender-hint.launchd.plist \
     ~/Library/LaunchAgents/com.example.looptender.hint.example-loop.plist
   launchctl bootstrap "gui/$(id -u)" \
     ~/Library/LaunchAgents/com.example.looptender.hint.example-loop.plist
   ```

   Remove:

   ```sh
   launchctl bootout "gui/$(id -u)/com.example.looptender.hint.example-loop"
   rm -f ~/Library/LaunchAgents/com.example.looptender.hint.example-loop.plist
   ```

2. **Path-watching (`WatchPaths` on `wake-hint.json`):**
   - [`examples/schedulers/looptender-hint-watch.launchd.plist`](../examples/schedulers/looptender-hint-watch.launchd.plist)

   Watches `<loop state dir>/wake-hint.json` with `ThrottleInterval` `15` and invokes `looptender tick` (never `looptender hint --check`), pairing directly with headless turn-exit hints (E2) and the periodic [`launchd.plist`](../examples/schedulers/launchd.plist) safety net. Install and remove with the same `launchctl bootstrap` / `launchctl bootout` commands using label `com.example.looptender.hint-watch.example-loop`.

### Security and privacy bounds

- **Private permissions:** keep the loop state directory and socket directory at `0700`, and keep `wake-hint.json`, the Unix domain socket (`SocketMode=0600` / `SockPathMode` `384`), and installed unit/plist files at `0600`.
- **Payload-free trigger:** no bytes written to a wake-hint socket are ever read or interpreted (`StandardInput=null` on systemd; `looptender hint` ignores stdin and rejects positional arguments).
- **Controls keep full precedence:** a hint-triggered check runs through the same supervision path as `looptender tick`; `stop`, `pause`, `disable`, `complete`, `await-user`, ownership checks, and `max_sends` still take full precedence.

## Verification status

This capability is **fixture-tested only** (unit table tests in `internal/wakehint/wakehint_test.go`, E6 metrics and adversarial fixtures for lost, duplicated, forged/malformed, and 100-hint stormed inputs in `internal/wakehint/e6_metrics_test.go`, CLI and `--stats` tests in `cmd/looptender/hint_test.go`, detached stand-in runner tests in `internal/adapter/runner/wake_hint_test.go`, BB plugin forwarder/host unit fixtures in `integrations/bb-plugin-keepgoing/`, and daemon wait + latency-gain fixtures in `cmd/looptender/daemon_wake_hint_test.go`). The non-resident systemd and launchd examples (E7) are **syntax/lint-verified only** (`plutil -lint` on macOS and static unit/link checks); live systemd and launchd activation across login, logout, and reboot, as well as live BB plugin emitters and provider sessions, remain unverified.
