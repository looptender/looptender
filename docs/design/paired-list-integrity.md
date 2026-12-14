# Paired-device list integrity

Status: proposal for the owner's decision, 2026-12-14. Nothing here is built.
It follows [Studio remote access, slice 1](remote.md), whose threat model now
states the limit this page is about, and it shares a root problem with
[#1138](https://github.com/looptender/looptender/issues/1138).

## The problem

Pairing a phone for remote Studio goes through a local presence check (Touch
ID or the account password, through the [presence helper](../presence-helper.md)).
What pairing produces is an entry in `remote-devices.json`, a plain private
file that the core loads as written when `serve` starts. Nothing ties an entry
to the presence check that should have produced it.

A process running as the person can therefore, without any prompt:

| Change | Effect today | Recorded in the remote audit | Would the person notice |
| --- | --- | --- | --- |
| Add a credential of its own, with user verification set | Signs in, pauses, stops, and confirms resumes, approvals and answers like a paired phone | Sign-in and each action, under the device name the process chose; no `pair-start` or `pair-approve` for that credential | Only by reading `studio remote devices`, where the entry is listed, or by noticing a short credential hash in the audit that no pairing produced |
| Replace a paired credential, keeping its name and ID | Same as above, under the person's own device | As the person's device, with a new credential hash | Yes, the next time the person's phone signs in, which fails |
| Allow another tailnet login in `remote.json` | That login reaches the sign-in page; it still needs a listed credential | Its connections and sign-ins | Only in `studio remote status` |
| Change the relying party host in `remote.json` | `serve` refuses to start when it differs from the tailnet address | Nothing | `serve` fails with a message |
| Delete or rewrite `remote-audit.jsonl` | Studio shows what the file now says | Not recorded | No |
| Edit the list while `serve` runs | None until `serve` restarts: the core keeps the list in memory, and a sign-in or revoke before then overwrites the edit | Nothing | No |

The edit takes effect after `serve` restarts, which ends every remote session.
The reproduction is in `internal/remote/paired_list_test.go`, on scratch state
with a test-only software authenticator.

What this does not change: such a process can already write a loop's
`control.json` directly, as [the presence helper](../presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)
and the [enrollment docs](../operations.md#local-claim-enrollment-unreleased-macos-and-linux)
say. Remote access adds two things on top:

1. **Attribution.** A remote confirmation is recorded as the person's paired
   device. Without a seal, that record shows only that some listed key signed.
2. **Reach that outlives the process.** A planted credential is a key held
   somewhere else. It keeps working after the process that planted it has
   ended or been removed, and the [relay](remote.md#later-design-only-an-end-to-end-encrypted-relay)
   would remove the need for that key's holder to be on the person's tailnet.

The goal is to close both: a remote confirmation counts only for a credential
that a person added at the desk with the presence check, and a revoked
credential stays revoked.

## What any seal must answer

- **The anchor.** A signature over the list proves nothing if the verifier
  reads the public key from a file the same process can replace. The verifier
  needs a key, or a key reference, that a process running as the person
  cannot create, replace or use without the person.
- **Revocation without a prompt.** Removing authority never asks for presence
  ([enrollment grants](../presence-helper.md)). A revoke must not need the
  sealing key, yet deleting a revocation must not bring a credential back.
- **Rollback.** An older, validly sealed list must not replace a newer one.
- **Fields that change on every sign-in.** The signature counter and "last
  used" change without a person present, so they cannot be under a
  presence-gated seal.

## Options

### A. State the limit only

Done in the documentation now: [Studio from your phone](../studio-remote.md#pair-a-phone)
and the slice 1 threat model say the list trusts any process running as the
person. No code and no prompts. Both problems above stay.

### B. A seal any honest build can check, keyed from the person's own secrets

As `cloud.json` does in the [accounts design](accounts-and-online-studio.md):
an HMAC over the list under a key kept in the login keychain (macOS) or a
`0600` file (Linux, Windows), checked on load. An entry added by a program
that edits JSON and does not compute the seal is refused. A process that
reads the key and computes the seal is not stopped. No prompts, every
platform, small. It catches careless and scripted edits, which is most of
what an agent would do by accident, but it is not a guard and must not be
described as one.

### C. A presence-gated key that only Looptender's helper can reach (macOS)

The presence helper already runs as a pinned, hardened, separately signed
binary that a same-user process cannot alter while it runs. Give it a key:

- **Sealing key.** A P-256 key created in the Secure Enclave, non-exportable,
  with a user-presence access control, so each signature needs Touch ID or
  the password. It lives in a keychain access group that only binaries signed
  with Looptender's team identity can use, so another program running as the
  person can neither use it, delete it nor create one under the same name.
  That access group is the anchor; the core asks the helper for the public key
  rather than reading it from a file.
- **Pairing.** The helper's existing presence check becomes the signature: the
  core sends the digest of the new list (credential IDs, public keys, names,
  relying party host, allowed logins, a generation number), the helper
  evaluates presence once and signs it. One prompt, as today.
- **Revocation.** The core asks the helper to record a revoked credential in
  a revocation set kept in the same access group. The helper accepts that
  without presence, because it only removes authority; anyone can ask, and
  the worst outcome is a revoked phone, which is recorded and which the
  person reverses by pairing again. A process running as the person cannot
  remove an entry from that set.
- **Rollback.** The helper keeps the highest generation it has signed; a list
  with a lower generation does not verify.
- **Counters and last used** move to a separate unsealed state file. Rolling
  them back helps only a cloned authenticator, which user verification
  already makes hard; the single-use challenge still carries the weight, as
  the slice 1 threat model says for synced passkeys.
- **Load.** The core verifies the list through the helper when `serve` starts
  and again before each passkey confirmation (one local helper run, no prompt).

Costs and unknowns:

- Keychain access groups and Secure Enclave keys need the data protection
  keychain, which needs the helper signed with a Developer ID and an
  entitlement that may require a provisioning profile, and possibly an app
  bundle instead of a bare executable. Today the helper is ad hoc signed by
  default. This must be confirmed in a spike before anything else (slice 2).
- One prompt on upgrade to seal the existing list, or re-pairing.
- macOS only. Linux and Windows have no presence helper, so pairing there is
  already refused; see slice 1 for what to do with a list found there.

### D. A separate account or system service that owns the list

A list owned by another operating-system user, or by a system service the
person installs, is out of reach of the person's processes on every platform.
It needs an install step with administrator rights, which Looptender does not
take for itself, and a second identity to maintain. Not recommended now;
listed because it is the only route to a real guard on Linux.

## Recommendation

A now (done in the documentation), then C on macOS, with B as a fallback
where C is unavailable, in the slices below. B alone is not worth shipping as
the end state: it would invite a stronger reading than it supports.

## What happens to existing pairings

- **Upgrade.** A list without a valid seal is **unverified**. Its entries may
  sign in and use what a session alone allows (view, pause, stop, revoke, sign
  out); passkey actions (resume, approvals, answers, work replies, queue and
  checkpoint) are refused with a message naming the fix. Local Studio shows
  the list as unverified, with each entry's name, pairing time and short
  credential hash, and offers **Confirm these devices** (one presence check
  for the whole list) or revoking any of them. The core never seals an
  existing list silently, which would bless an entry planted before the
  upgrade.
- **Downgrade.** The sealed list is written with a new version number in the
  same file, so an older build refuses to load it ("written by a newer
  build") and `serve` does not start. Going back means `studio remote forget`
  and pairing again on the older build, which then has today's limit. An older
  build cannot be stopped from trusting a list it can read; a process running
  as the person can always run an older build, which is a stated limit below.

## An unverifiable list

When the seal is missing, does not verify, has a lower generation than the
helper's, or the helper is unavailable:

- Passkey actions are refused. Nothing that acts on a loop's behalf proceeds.
- Sign-in, view, pause, stop, revoke and sign-out still work for listed
  entries: they only restrict, like the stolen-cookie case in slice 1.
- The audit records the verification failure once per `serve` start, and
  local Studio shows it on the Devices page until the person confirms or
  forgets.

## Prompts for the person

| Event | Today | With C |
| --- | --- | --- |
| Pair a device | 1 | 1 (the same check signs) |
| Revoke | 0 | 0 |
| Sign in, pause, stop, resume from a phone | 0 on the computer | 0 on the computer |
| Change allowed tailnet logins | 0 | 1, because they are under the seal |
| Upgrade with paired devices | 0 | 1, once, or re-pair |

## Limits that stay

- A process running as the person can still write `control.json` and act on
  loops directly. The seal protects what a remote confirmation means and stops
  a planted credential from outliving the process; it does not make the
  person's account safe to share with untrusted code.
- A process that replaces Looptender's own executable, runs a modified or
  older build, or debugs Looptender (Developer Mode or root) decides what is
  verified.
- Administrator or root access defeats every option here.
- A person who confirms a prompt without reading it approves it. The pairing
  prompt names the device and the comparison code.
- The audit stays an ordinary file. Making it tamper-evident (a hash chain
  whose head the helper keeps) would show deletion and rewriting, not forged
  appends; it is slice 5 and optional.
- Linux and Windows, under B: only careless edits are caught.

## Relation to #1138

Both need a key that an agent on the same account cannot use without the
person. Here a person is present at every grant (pairing), so a
presence-gated key fits. #1138's signed lane records are mostly written when no
one is present, so the same key does not fit there; a helper-held key without
presence would only show that the helper signed, and any same-user process can
ask the helper to sign. What the two share is the groundwork in slice 2: a
helper signed so that it can hold keys in an access group of its own. One
spike should answer that for both, and #1138 stays parked.

## Slices

1. **No list where pairing is impossible.** On a build or platform without a
   usable presence helper, `serve` refuses a non-empty paired list, since
   pairing could not have produced it there, and says how to forget it. Small,
   no prompts, inside existing rules.
2. **Spike, no product code.** Confirm on a real Mac that a Developer
   ID-signed helper can create and use a Secure Enclave key and a keychain
   item in an access group of its own, whether it needs a provisioning profile
   or an app bundle, and that one presence evaluation covers the signature.
   Confirm that an unsigned program running as the same user is refused each
   use, deletion and creation. Record the result here.
3. **Sealed list.** The new list version, the helper's sign and verify
   operations, unverified handling, upgrade confirmation and downgrade
   refusal. Flip the two tests in `internal/remote/paired_list_test.go` to
   expect refusal.
4. **Helper-held revocations and generation.**
5. **Optional: audit chain.**
6. **Relay.** The relay's paired-client list and pinned origin use the same
   seal before the relay acts on anything.

## Questions for the owner

1. Is option C's cost acceptable: a Developer ID-signed helper with a keychain
   entitlement, possibly an app bundle and a provisioning profile, for macOS
   only? If not, the docs keep the limit (A) and B is not worth adding.
2. On upgrade, should existing pairings be limited to view, pause and stop
   until the person confirms them once with the presence check (recommended),
   or should the person simply pair again?
3. Should the allowed tailnet logins go under the seal, so that changing them
   asks for the presence check (recommended), or stay outside it as a stated
   limit?
4. Should slice 1 (refuse a non-empty list where pairing is impossible) go
   ahead now as a small change?
5. Does the relay wait for slice 3, as the review recommends?
