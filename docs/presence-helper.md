# Presence helper (Touch ID or password) for local claim grants

macOS only. The helper is in the v0.5.0 source, but the v0.5.0 archives include no helper and name none, so [an archive build refuses every grant](releases/v0.5.0.md). Granting a [local claim](operations.md#local-claim-enrollment-unreleased-macos-and-linux) (enroll, advance, re-enroll), which is done only in the dock or local Studio (`api/v2/approvals`), needs the operating system's device-owner check: Touch ID where the Mac has it, the account password otherwise. `looptender-presence` is the small native program that asks it. Withdraw, reject, pause and stop never ask it. Three other features ask the same helper: [pairing a phone](studio-remote.md#pair-a-phone), [away mode](away-mode.md) (to start at Extended, or when no notice could reach the person) and `looptender cloud`, before it connects, turns sending on or sends more about your loops ([protocol](cloud-protocol.md)). This page covers claim grants.

## What a grant needs

In the dock, a grant goes through only when all of these hold. Anything else refuses and writes nothing.

1. **A person opened the panel window.** The session was opened through the panel's private socket by a process whose environment chain carries no agent identity ([person opener](dock.md), #796), on a panel a person started.
2. **A click on that request.** Review & approve, then confirm, with the single-use form value bound to the session, the loop, the action and the request's content digest. The panel grants only the digest that was clicked.
3. **A fresh, verified confirmation of that digest.** The panel creates a challenge: the digest, a random 256-bit nonce and a random one-time 256-bit key. It runs the helper (see [verification](#how-the-helper-is-verified)) and sends it the challenge. The helper asks LocalAuthentication (`deviceOwnerAuthentication`, with no reuse of an earlier unlock), then replies with the digest, the nonce, the outcome and an HMAC-SHA256 under the key over all three. The panel accepts the reply only when:
   - the digest and nonce are this challenge's;
   - the MAC verifies;
   - the outcome is `confirmed`;
   - it arrives within two minutes;
   - it is the first reply checked against this challenge.

   Any first reply spends the challenge, even a refused one.

**A terminal never grants.** `looptender local enroll --approve DIGEST` refuses enroll, advance and re-enroll with a pointer to the dock, before reading anything else and without asking the check. This is the coordinator's decision of 2026-12-06 ("dock only"): a terminal command an agent can start would put a Touch ID prompt in front of the person for a request they never saw in the dock. Withdrawal still works at a terminal, outside BB and supervised loops, and asks nothing.

The prompt names the action, the principal, the loop's runtime and the first 16 characters of the digest the dock showed.

## What it sees and keeps

The helper runs with only `PATH=/usr/bin:/bin` in its environment and accepts no command-line arguments. It reads one bounded JSON request on standard input (the digest, the nonce, the one-time key and a non-empty, non-whitespace, control-character-free prompt reason of at most 512 characters), enforces a 120-second evaluation timeout (calling `LAContext.invalidate()` on timeout), writes one HMAC-signed reply on standard output and exits with a distinct status code: `0` (`confirmed`), `3` (`cancelled` or timed out), `4` (`unavailable`), `5` (`failed`), `2` (invalid request or unexpected arguments, with no output), or `1` (internal error). It writes no file and no log, and never echoes the one-time key. LocalAuthentication tells it only whether the check succeeded, so no fingerprint data and no password reach the helper or looptender. The challenge, its key and the reply stay in the panel's memory and are not saved. What a grant saves is the claim record it changes, as without the helper.

## Without the helper

A build that does not pin a helper, a non-macOS platform, a missing or linked helper file, a helper writable by other users or owned by another user, a sandbox that refuses process tracing, and a signature or code hash that does not match all refuse the grant. The refusal reads "Granting a local claim needs the operating system's Touch ID or password check, and its helper is not installed or not usable here (*reason*). Nothing was changed. Withdrawing and rejecting still work without it." The dock refuses at Review before showing an Approve button.

Remote Studio follows the build rather than the helper file: a build that pins no helper, or any build off macOS, cannot pair a device, so `studio remote serve` refuses to start while any device is listed as paired ([Studio from your phone](studio-remote.md#pair-a-phone)). A pinned build whose helper file is missing or broken still serves, and only its pairing is refused.

## How the helper is verified

The trust anchor is the helper's **code directory hash (CDHash)**, pinned in the looptender binary at build time (`-ldflags "-X main.presenceHelperCDHashes=<hash>[,<hash>]"`, one per architecture slice). Nothing at runtime (flag, environment, configuration) can add a pin. An empty or malformed pin list trusts nothing. Each time, looptender:

1. Finds `looptender-presence` beside its own executable, after resolving symlinks to that executable. It must be a regular file, not a link, not group- or world-writable, owned by the user or root.
2. Asks `/usr/bin/codesign` (SIP-protected, fixed path) whether the signature is intact and its CDHash is pinned. This is a screen that gives a clear message; it is not the trust decision.
3. Starts the helper **traced** (`PT_TRACE_ME`), so the kernel stops it at its first instruction after exec, before any of its code runs. While it is stopped, `csops` asks the kernel about the code that process is running: the signature must be valid, with the hardened runtime and the hard and kill flags on (so a page that fails validation later kills the helper), and the CDHash pinned. Otherwise the process is killed through the trace (`PT_KILL`) without ever running. Before releasing it, looptender waits until the helper's only thread is asleep in that stop (`proc_pidinfo` reports it waiting): the kernel tells the parent about the stop just before the child goes to sleep, and a release in that gap is lost, which left the helper stuck before its first instruction until the request timed out. A kill sent in that gap is lost the same way, so looptender repeats the kill until the helper has exited and been reaped; the request returns, refused, by its deadline even if the helper has not yet gone. Then it is released (`PT_DETACH`) and sent the challenge with its key. If the stop cannot be read, or the helper does not settle before the request's deadline, it is killed and refused.
4. Runs the helper with an empty environment (only `PATH=/usr/bin:/bin`), in `/`, and reads at most 4 KiB of reply.

The helper is signed with the **hardened runtime** (`--options runtime,kill,hard`), which refuses debugger attachment and injected libraries without an entitlement it does not have. A same-user process therefore cannot alter the check while it runs.

## Threat model: an agent on the same Mac, as the same user

| Attempt | Result |
| --- | --- |
| **Self-approval through the terminal**: run `--approve` from a process detached from BB | Refused for every grant, with no prompt shown (dock only). |
| **Self-approval through the dock**: script the click flow | Reaches the real prompt at most. A grant needs a person's Touch ID or password at the prompt, which names what is granted. Scripted clicks yield no confirmation on their own. |
| **Run the helper itself** and present its "confirmed" reply | The reply is MACed under the agent's own key and nonce. The panel's challenge has a key the agent never sees, so the reply does not verify. |
| **Replay** an earlier confirmed reply | Nonce and MAC belong to the earlier challenge: refused. Re-presenting a reply to the same challenge: refused (single use). Late: refused (two minutes). |
| **Digest swap**: get a confirmation for request A, apply request B | The MAC covers the digest. A genuine confirmation of A does not verify for B, the panel grants only the clicked digest, and the request file is found by content digest. |
| **Spoofed helper**: replace, link or edit `looptender-presence` | A link or a loosened mode is refused by the file screen. A different or edited binary fails the codesign screen. A file swapped in after the screen is stopped at exec and fails the kernel's CDHash check before it runs, so it cannot fork a copy that keeps the pipes, and never sees the key. CI exercises each case against the real built helper. |
| **Relabel** a cancelled reply as confirmed | The MAC covers the outcome: refused. |
| **Wedge** a grant: a binary the kernel refuses during exec can leave the start waiting | The start is bounded by the two-minute deadline and refuses. A wedge only blocks the grant; it never confirms. |

**What this does not establish.**
- **Direct file writes.** A same-user process can still write the loop's `control.json` directly. The [enrollment docs](operations.md#local-claim-enrollment-unreleased-macos-and-linux) already say so. The same holds for [remote Studio](studio-remote.md#pair-a-phone): pairing a phone asks the helper, but the paired-device list it writes is not sealed, so a passkey added to that file directly is trusted. The helper guards the steps that ask it (grants, pairing, away mode and cloud), not the file system.
- **Debugging looptender itself.** looptender is not built with the hardened runtime. A same-user process allowed to debug it (Developer Mode, or root) could alter it, and could equally write `control.json`.
- **What the prompt says.** A person who confirms a prompt they did not read approves it.
- **Trust in the pin.** The pin is only as trustworthy as the looptender binary that carries it.

## Why a separate signed helper, not cgo

| | Separate helper (chosen) | cgo in looptender |
| --- | --- | --- |
| Release builds | Stay `CGO_ENABLED=0`, cross-compiled on Linux as today | Need a macOS runner and the C toolchain for every darwin build |
| Hardened runtime | The helper alone; looptender's existing signing is unchanged | The whole binary, which affects every child process and plugin it runs |
| Spoofing | Must verify the helper's identity (above) | Nothing to spoof, since the check runs in-process |
| Shipping | One extra file beside the binary, and a pin that ties them together | One file |

The verification above is the cost of the separate binary. Being stopped at exec and checked by the kernel makes it race-free, using only `golang.org/x/sys/unix` syscalls, with no cgo.

## Build and packaging

```sh
integrations/macos/scripts/build-presence-helper.sh OUT_DIR      # prints the CDHash
go build -ldflags "-X main.presenceHelperCDHashes=<printed hash>" -o OUT_DIR/looptender ./cmd/looptender
```

The script builds the `looptender-presence` product of the Swift package in `integrations/macos`. It signs the result with the hardened runtime: ad hoc by default, or the Developer ID named in `PRESENCE_SIGN_IDENTITY`. It verifies the signature and prints the CDHash. It installs, runs and prompts nothing.

- **CI.** The macOS leg of *Other checks* runs `swift build` and `swift test` (including `LooptenderPresenceTests`, which exercises request validation, distinct exit codes, timeout invalidation, and HMAC-SHA256 signing without interactive Touch ID), then `build-presence-helper.sh`. It then runs `TestPresenceHelperVerification` against the built helper. The test accepts the pinned helper (including `GET /api/v2/` and `GET /api/v2/approvals` availability checks) and refuses:
  - another pin;
  - a spoofed script that would answer "confirmed", which also never runs;
  - a link or group/world-writable copy;
  - a tampered copy;
  - invalid requests (wrong version, empty or whitespace-only reason, control characters, oversized reason, malformed or uppercase hex in the digest, nonce or key) and unexpected CLI arguments, all exiting `2` without prompting.

  The spoof and the other pin are also refused with the codesign screen bypassed, which shows the check at exec on its own.

  The test never sends a request the helper acts on, so nothing prompts. Its example digest, nonce and key contain hex letters, so an uppercased value really is invalid. Each invalid case must differ from the valid example and fail a copy of the helper's request rules before it is sent. Every request to the real helper goes through a guard that refuses, without sending, any request the helper would accept. A test that needs a request the helper acts on must use a stub evaluator, as `LooptenderPresenceTests` does, and never the built or installed helper.
- **Release (not done in this change).** The release job cross-compiles on Ubuntu. Shipping the helper needs a macOS job before it that:
  1. runs the script once per architecture (or a universal build, pinning both slice hashes);
  2. uploads the helpers and hashes as artifacts.

  The Ubuntu job then adds `-X main.presenceHelperCDHashes=...` to the darwin builds and places `looptender-presence` beside `looptender` in each darwin archive. Until then, released builds pin nothing and refuse every grant.
- **Install.** The helper must sit in the same directory as the resolved looptender executable. A symlinked `looptender` on `PATH` is fine; a symlinked helper is not.

## Remaining acceptance

No automated test asks LocalAuthentication anything. Not yet observed:
- a person confirming and cancelling the real prompt, with Touch ID and with the password;
- the prompt's wording on screen;
- an installed build carrying a pin.

Those need a person on a Mac with a pinned build.
