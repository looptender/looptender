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
- Storing wake-hint state in its own sidecar keeps `state.json` (`adoptStateFormat = 11`) unchanged.
- If `wake-hint.json` is unreadable, symlinked, has an unsupported version, or contains corrupt/unknown JSON, `looptender hint` fails closed with exit code `1` and does not run a check.
- A wake hint never weakens any hold or control: `stop`, `pause`, `disable`, `complete`, `await-user`, and send limits retain full precedence during `--check`.

## Headless turn-exit hints (E2)

When Looptender's detached turn wrapper finishes a headless Claude Code or Codex turn inside a loop state directory (`<stateDir>/targets/<target>` with an existing `state.json` or `control.json`), it records a best-effort, payload-free wake hint immediately **after** the turn's `exit` file is durably published and the turn lock is released:

- `source` is `headless_exit`.
- `eventId` is `"headless-exit:"` followed by an opaque SHA-256 turn digest derived only from the turn's stop key and start timestamp (no prompt, transcript, stdout, stderr, or filesystem path).
- Any error writing `wake-hint.json` is ignored so the wrapper's exit code, `exit` file, and turn outcome are never altered.
- If the runner directory is not inside a loop state directory, no wake hint is written.

## Daemon early wakeup on pending hints

During its inter-tick wait loop, the daemon checks for a pending wake hint via `wakehint.ConsumePending` strictly **after** checking context cancellation, scheduled deadline, and control/reply/claim changes:

- If `wake-hint.json` does not exist, the check returns immediately without acquiring a lock or writing any file.
- Stop, pause, disable, complete, await-user, and superseded controls always win: a pending wake hint never wakes a held or inactive loop early.
- When the loop is active and both the minimum interval (`15s` default) and hourly cap (`60/hour` default) allow a trigger, the pending hint is atomically consumed (`pending: false`, `coalescedCount: 0`, trigger timestamp recorded) and the daemon breaks its wait early to run a normal check.
- When still inside cooldown or at the hourly cap, the hint stays `pending: true` and the daemon continues waiting without tight-looping.
- If `wake-hint.json` is corrupt or unreadable, the daemon logs a warning once per wait and falls back to its normal scheduled interval.

## Hint-to-check delay metrics (E6)

`wake-hint.json` carries an optional, backwards-compatible `metrics` block (legacy v1 files without `metrics` continue to load cleanly) with strictly payload-free counters and bounded recent delay samples:

- `bySource`: per-allowlisted-source counters for `recorded`, `triggered`, `coalesced`, `duplicated`, `rateLimited`, and `expired` verdicts.
- `recentDelays`: bounded ring of at most 32 `{source, receivedAt, triggeredAt, delayMs}` entries (`delayMs` clamped `>= 0`), recorded atomically whenever `RecordAndConsume` or `ConsumePending` triggers a check from a pending hint (`firstPendingAt` / `receivedAt` to check trigger).
- `Summary()` computes total counts, per-source totals, and `min`/`median`/`max` `delayMs` with no raw event IDs, transcripts, prompts, or paths.
- Inspect read-only metrics with `looptender hint -c <config> --stats [--json]`. When `wake-hint.json` does not exist yet, `--stats` reports `present=false` without creating the state directory, lock, or sidecar file.

## Verification status

This capability is **fixture-tested only** (unit table tests in `internal/wakehint/wakehint_test.go`, E6 metrics and adversarial fixtures for lost, duplicated, forged/malformed, and 100-hint stormed inputs in `internal/wakehint/e6_metrics_test.go`, CLI and `--stats` tests in `cmd/looptender/hint_test.go`, detached stand-in runner tests in `internal/adapter/runner/wake_hint_test.go`, and daemon wait + latency-gain fixtures in `cmd/looptender/daemon_wake_hint_test.go`). Live integration with external OS schedulers, BB plugin emitters, and live provider sessions is deferred to follow-on work.
