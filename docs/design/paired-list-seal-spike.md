# Paired-list seal: spike checklist and acceptance record

Status: not run. Blocked until the owner has his own Apple developer account
(see [Decided](paired-list-integrity.md#decided-2026-12-14)). This is slice 2
of [Paired-device list integrity](paired-list-integrity.md): it proves, on a
real Mac, that option C works at all before any product code is written. If a
step fails, the design changes first; nothing from the spike ships.

## Ground rules

- **A person runs the signing.** The Developer ID certificate, the
  provisioning profile and the Apple account belong to the owner. An agent
  never holds, reads or uses them; it may prepare the spike's source and read
  the results the person records.
- **Scratch state only.** A fictional record (for example a list naming
  "Example phone"), a scratch state directory, and an access group used only
  by the spike. Never the person's real paired list, tailnet, Studio or
  release builds.
- **Spike code is throwaway.** A separate bundle identifier and access group
  from anything Looptender ships. Nothing is added to the release workflow.
- **Every step records its evidence**: the command or action, the exit status
  and error codes, the number of prompts seen, and the prompt's text. A step
  that was not run says so and why.

## What the spike builds

1. A spike helper as an app-like bundle (`Contents/MacOS/<executable>`,
   `Contents/Info.plist`, `Contents/embedded.provisionprofile`), signed with
   the hardened runtime and a Developer ID, with a `keychain-access-groups`
   entitlement for one spike group, authorized by a Developer ID provisioning
   profile.
2. In it, the three operations from [option C](paired-list-integrity.md#c-a-presence-gated-key-that-only-looptenders-helper-can-reach-macos)
   on named records: **sign with presence**, **verify**, **revoke**, and
   nothing else. Sign takes the previous sealed record and the new one,
   verifies the previous seal and generation, and composes the prompt from
   the difference.
3. An **unsigned probe**: an ad hoc signed program, run as the same user, that
   calls the keychain directly and also runs the spike helper with requests of
   its own choosing.

## Steps and what each must show

| # | Step | Must show |
| --- | --- | --- |
| 1 | Bundle shape | `codesign -d --entitlements -` on the bundle lists the spike access group with the team prefix; `codesign --verify --strict` passes; the helper starts from inside the bundle when run as a command, with standard input and output working. |
| 2 | Key creation | The first sign with presence creates a Secure Enclave P-256 key with a user-presence access control, `ThisDeviceOnly`, in the spike group. No other operation creates a key. An attempt to export the private key fails. |
| 3 | One prompt per seal | A sign with presence shows exactly one prompt, and that one evaluation covers both the presence check and the signature. Record how the evaluation is reused, or that two prompts appear (a design change). |
| 4 | Prompt content | The prompt shows each added credential's short hash first, then its name restricted to letters, digits, spaces and the allowed separators (a name with other characters shows replacement marks), then any change to logins, host or transport, and no other text. |
| 5 | Store item | The generation, the revocation set and the hash of the sealing public key are kept in one item in the spike group, `ThisDeviceOnly` and not synchronizable. |
| 6 | Probe against the keychain | The unsigned probe, calling the keychain APIs for the spike group, is refused when it tries to use the key, read the store, delete the key or the store, and create a key or store item under the same names. Record each status code (expected: missing entitlement). |
| 7 | Probe against the helper (C1) | The unsigned probe runs the real spike helper: (a) a request carrying prompt text of its own: the prompt shows only the composed difference; (b) a sign request without the previous sealed record while the store holds one: refused, with no prompt; (c) a sign request with a generation other than the next: refused, with no prompt; (d) any delete or reset request: not an operation; (e) revoke: accepted without a prompt, and the probe cannot remove the revoked entry afterwards; (f) verify: answers without a prompt. The probe obtains no seal without a prompt the helper composed. |
| 8 | Rollback of the record | Replacing the sealed record file with an older sealed version fails verification (lower generation than the store). |
| 9 | Rollback of the keychain | Whether a process running as the person can restore an older copy of the data protection keychain database and so roll back the store. Record what was tried and what happened; if it works, it is a stated limit. |
| 10 | New key | After the key is gone (simulated by a fresh spike group or another Mac), existing sealed records do not verify; a first seal from an empty record is accepted once under the new key; a second "first seal" is refused. |
| 11 | Two named records | Seals for two record names (for example `remote-devices` and `away-mode`) are independent: revoking or advancing one does not change the other. |
| 12 | Context limits | Behaviour when the helper runs outside a login session (an SSH session, a launchd daemon): expected refusal because the data protection keychain is unavailable. |
| 13 | Hardware limits | Behaviour on a Mac without a Secure Enclave, if one is available; otherwise "not run". |

## Acceptance record

Copy this block into the design's slice 2 entry when the spike is run.

```text
Spike run: <date, UTC>
Run by: <the person>; agent role: <none | prepared source | read results>
Mac: <model, chip>, macOS <version>; Xcode <version>
Bundle: <spike bundle identifier>; access group: <spike group, team prefix redacted or public team ID>
Profile: Developer ID provisioning profile, expires <date>
Steps (pass | fail | not run, with evidence):
  1 bundle shape:
  2 key creation:
  3 one prompt per seal (prompts seen: N):
  4 prompt content (text as shown, fictional names only):
  5 store item:
  6 probe against the keychain (status codes):
  7 probe against the helper, a to f:
  8 rollback of the record:
  9 rollback of the keychain:
  10 new key:
  11 two named records:
  12 context limits:
  13 hardware limits:
Outcome: <approach confirmed | design changes needed: ...>
Cost observed beyond the membership: <none | ...>
```

## After the spike

If every step from 1 to 8, 10 and 11 passes, slice 3 may start, and the helper
protocol in the design stands. If any of them fails, the design is updated and
reviewed again before any product code. Steps 9, 12 and 13 decide what goes
into the stated limits.
