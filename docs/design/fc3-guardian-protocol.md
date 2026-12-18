# FC3 guardian protocol, revision 1

This local implementation addendum refines the worker lifecycle in
[the frozen FC3 contract](fc3-shared-paths-contract.md). It does not change its
external request/response schemas, fixtures or source-binding encodings. Source
and native acceptance remain required; this document does not qualify a build.

## Supported settlement

Collection supports only the admitted, cooperative pinned Git profile with
helpers, hooks, filters, alternate executables and escaped process groups
excluded. A fresh guardian keeps the owned process-group identity alive until the
parent's final destructive signal. There is one guardian and one fixed Git worker
per command, with no retry or shell. The guardian is the current executable,
selected by the command layer with opening/closing executable identity checks;
no request or saved reference may choose a different helper executable.

A successful command requires an authenticated private terminal record after the
direct Git worker is reaped, a successful final signal to the owned live guardian
group, guardian termination consistent with that signal and one reap, complete
bounded stdout/stderr drainage and closure, and the final command/total deadline
and context checks. Every actual signalling error, including EPERM or ESRCH,
refuses success. Never signal or infer ownership from a numeric group after its
leader is reaped. Unknown worker/guardian/closure outcomes retain scratch and
withhold all results. Known nonzero worker exit codes remain nonzero for the
caller's explicit command semantics.

This predicate establishes the named worker, guardian and observed resources.
It does not prove universal descendant extinction or sandbox a hostile helper.
A residual same-group-child fixture must verify that cleanup reaches the known
child; closed pipes alone are not a substitute. An unsupported escaping helper,
observed anomaly or incomplete lifecycle cannot be promoted to success. The
five-second command and twenty-second total limits include guardian startup and
closure; cleanup allowance cannot extend a successful deadline.

## Entry and ownership

The exact hidden entry is `__shared-paths-guardian`, with no further arguments.
Dispatch it before turn-wrapper setup, normal signal handlers, config loading or
ordinary command handling. Missing/invalid private descriptors refuse without a
Git process. Other platforms refuse before native IO. A direct invocation conveys
no saved-reference, BB membership or host authority.

The parent supplies two anonymous pipes using explicit inherited descriptors:
FD3 is control, read by the guardian; FD4 is status, written by the guardian.
The guardian validates pipe types and that its PID equals its process-group ID,
then marks both descriptors close-on-exec. Git receives neither through
ExtraFiles. It inherits only explicitly null stdin and the bounded stdout/stderr
streams. The guardian closes its stdout/stderr copies immediately after worker
Start, including on failure, so it does not hold worker output open.

The parent starts the current executable with a new process group exactly once,
closes unused pipe ends, registers guardian exit observation, validates READY and
identity, then sends GO. It does not reap until its final destructive group signal
has been issued. Early guardian exit is refusal. On parent loss or watchdog expiry,
an admitted guardian may signal its own group once while it is still the live
leader; this is emergency refusal, never a completion receipt.

### Parent loss during worker start

After GO the watchdog polls control through command preparation, worker start,
wait and terminal reporting. Any further input, EOF, poll failure or expiry
triggers refusal. The guardian checks control and the original deadline
immediately before and after worker Start, including a failed Start. A failed
check prevents terminal reporting. Only the launch path reads control during
these checks so the watchdog cannot consume an unexpected byte first.

The guardian delays its own emergency group signal across Start and those two
checks. Otherwise the signal could kill the guardian before the new worker
joins its group. If the watchdog wins before launch, the worker cannot start.
If Start blocks, the watchdog waits at most one second before signalling anyway.
This cleanup allowance never extends the command deadline or admits a result.
A worker still joining the group at that point can miss the signal.

### Parent refusal after GO

When the parent refuses a command after sending GO and has yet to signal the
group, it closes the control writer first. This lets the guardian handle EOF
through its startup checks. The parent gives the existing one-shot exit watch
up to 100 milliseconds to report guardian exit without reaping. An interrupted
wait uses only the time left until the original cutoff. A failed close, a known
exit or an unusable watch skips the wait. A queue error ends it immediately.

The parent still attempts one final group signal before reaping, even if it
observed exit. Observation and reaping share the existing one-second cleanup
allowance. Nothing in cleanup can admit a result or extend the command deadline.
Before GO there is no worker to wait for. A valid terminal record still triggers
the immediate signal, and a failed signal is never retried.

If Start is still in progress when the parent falls back to a direct signal,
the worker can miss it. A separate synthetic fixture bypassing collection
observed a worker survive a direct signal during launch. Closing control first
reduces this risk without guaranteeing termination beyond the observed resources.

## Descriptor

Control begins with a four-byte big-endian length followed by that many bytes of
strict UTF-8 JSON, maximum65536 bytes. Apply duplicate decoded-key, unknown-field,
surrogate, numeric and depth refusal from the existing bounded decoder. All fields
below are required and no other fields are allowed:

- `version`: integer1.
- `nonce`:64 lowercase hex characters,32 random bytes chosen for this invocation.
- `budgetMs`: integer1..5000, the remaining parent command allowance. It cannot
  restart or replace the parent's monotonic deadline.
- `operation`: `version`, `config`, `cat-file`, `ancestor`, `tree` or `diff`.
- `scratch`: clean absolute path, at most4096 UTF-8 bytes.
- `repository`: null or exact `{admin,work}`, both clean absolute bounded paths.
- `index`: empty or exactly `scratch/index-N`, N canonical decimal0..31.
- `config`: empty or exactly `scratch/config-N`, N canonical decimal0..31.
- `base`, `head`: empty or40 lowercase hex characters.

Operation shapes are closed:

| Operation | Repository | Index | Config | Base | Head |
| --- | --- | --- | --- | --- | --- |
| version | null | empty | empty | empty | empty |
| config | null | empty | required | empty | empty |
| cat-file | required | required | empty | required | empty |
| ancestor | required | required | empty | required | required |
| tree | required | required | empty | required | empty |
| diff | required | required | empty | required | empty |

The guardian reconstructs only the existing fixed `/usr/bin/git` operation,
protected environment and cwd from these fields, using shared builders. No raw
argv, environment map, shell string or executable selection crosses the channel.
The request digest is SHA-256 of the exact admitted JSON bytes (distinct from the
external tagged binding). Nonce and digest correlate this private invocation;
they do not grant authority to an otherwise untrusted caller.

After READY the parent sends exactly one byte0x47 (GO), once. It keeps control
open. Further bytes, early EOF, malformed GO, or watchdog expiry refuse. No worker
starts before valid GO. After worker completion the guardian writes terminal
status then stays alive waiting for the parent group signal; it does not exit
normally to announce success.

## Status

Status has exactly two fixed76-byte records, READY then terminal. Fields:

| Offset | Length | Value |
| --- | --- | --- |
| 0 | 4 | ASCII `FCG1` |
| 4 | 1 | type1 READY or2 terminal |
| 5 | 1 | kind0 for READY; terminal1 ordinary exit,2 signalled,3 start failure,4 wait/closure failure |
| 6 | 2 | reserved zero bytes |
| 8 | 4 | big-endian code |
| 12 | 32 | decoded nonce |
| 44 | 32 | SHA-256 of exact descriptor bytes |

READY requires kind/code0. Ordinary exit code is0..255. Signalled code is1..31;
failure kinds require code0. Terminal records come only after actual worker Wait,
except an explicit start failure. Invalid combinations, duplicates, wrong order,
wrong nonce/digest, truncated/missing records or extra bytes refuse. Status raw
acquisition allows at most152 bytes; detect overflow before retaining extra data.
The parent drains output throughout and signals the group immediately on a valid
terminal record, before awaiting output EOF. A remaining child may keep output
open. EOF, guardian exit or complete text output never substitutes for terminal
status. Existing1MiB stdout/64KiB stderr acquisition caps remain unchanged.

## Required acceptance

Use actual helper fixtures for normal/nonzero/signalled workers, no-GO/malformed
admission, correlation/framing failures, startup and status-write failures,
parent-control loss, deadlines and premature guardian exit. Prove private IPC is
not inherited by Git. A known residual same-group child must be observed exiting
before guardian reap. Injected EPERM/ESRCH must remain refused despite later exit
and EOF. Controls must expose false success when terminal validation is omitted,
and a surviving child or failure when final cleanup is omitted. Retain the
original failed direct-worker receipt. Only production-path connected collector
golds can qualify collection; test-only process adapters cannot do so.
