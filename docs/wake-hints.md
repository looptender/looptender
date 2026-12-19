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
- `--json` (optional): emits one machine-readable JSON object with the loop name, verdict, source, pending/coalesced state, `recorded`, `checked`, and (when `--check` ran) `checkExitCode` and `checkResult`.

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

## Verification status

This capability is **fixture-tested only** (unit table tests in `internal/wakehint` and CLI/fixture tests in `cmd/looptender/hint_test.go`). Live integration with external OS schedulers, BB plugin emitters, and daemon-side pending-hint consumption is deferred to follow-on work.
