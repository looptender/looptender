# Paired-device list integrity

Status: decided on 2026-12-14 (see [Decided](#decided-2026-12-14)): questions 2
to 5 as recommended; question 1 accepted in principle and blocked until the
owner has his own Apple developer account. Slice 1 is built (from v0.6.0);
nothing else here is built.
It follows [Studio remote access, slice 1](remote.md), whose threat model
states the limit this page is about. It shares a root problem with
[#1138](https://github.com/looptender/looptender/issues/1138), and away mode's
Unleashed level ([#1161](https://github.com/looptender/looptender/pull/1161))
needs the same mechanism for its own state.

## The problem

Pairing a phone for remote Studio goes through a local presence check (Touch
ID or the account password, through the [presence helper](../presence-helper.md)).
What pairing produces is an entry in `remote-devices.json`, a plain private
file that the core loads as written when `serve` starts. Nothing ties an entry
to the presence check that should have produced it.

A process running as the person can therefore, without any prompt:

| Change | Effect today | Recorded in the remote audit | Would the person notice |
| --- | --- | --- | --- |
| Add a credential of its own, with user verification set | Signs in, views, pauses, stops, and confirms whatever a paired phone confirms with a passkey: a resume, and lane work approvals, replies, queued messages and checkpoints | Sign-in and each action, under the device name the process chose; no `pair-start` or `pair-approve` for that credential | Hardly: `studio remote devices` lists the entry, but it can copy a real name and any date, and the command shows no credential hash |
| Replace a paired credential, keeping its name and ID | Same as above, under the person's own device | As the person's device, with a new credential hash | Yes, the next time the person's phone signs in, which fails |
| Allow another tailnet login in `remote.json` | That login reaches the sign-in page; it still needs a listed credential, and the login must already be on the person's tailnet | Its connections and sign-ins | Only in `studio remote status` |
| Change the relying party host in `remote.json` | `serve` refuses to start when it differs from the tailnet address | Nothing | `serve` fails with a message |
| Delete or rewrite `remote-audit.jsonl` | Studio shows what the file now says | Not recorded | No |
| Edit the list while `serve` runs | None until `serve` restarts: the core keeps the list in memory, and a sign-in or revoke before then overwrites the edit | Nothing | No |

The restart that makes an edit count can be caused by the same process:
`serve`'s person check is cooperative, and the person sees only that remote
sessions ended. The tests in `internal/remote/paired_list_test.go` hold the
documented limit on scratch state with a test-only software authenticator.

What this does not change: such a process can already write a loop's
`control.json` directly, as [the presence helper](../presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)
and the [enrollment docs](../operations.md#local-claim-enrollment-unreleased-macos-and-linux)
say. Remote access adds two things on top:

1. **Attribution.** A remote confirmation is recorded as the person's paired
   device. Without a seal, that record shows only that some listed key signed.
2. **Reach that outlives the process.** A planted credential is a key held
   somewhere else. It keeps working after the process that planted it has
   ended or been removed, from any device that reaches this computer as an
   allowed tailnet login; the [relay](remote.md#later-design-only-an-end-to-end-encrypted-relay)
   would remove that condition.

## What a seal can and cannot achieve

The verifier is the core, which is not hardened and which the person's
processes can replace or re-run. A seal therefore cannot stop a process that
runs its own Looptender:

- **Downgrade.** Write a list in today's format, stop `serve`, and start a
  released older build, which trusts the file as written. The tailnet identity
  in `remote-node-v1/` is readable by the same account, and the person check for
  `serve` is cooperative.
- **A modified build** of this public repository that skips verification.

The scope is therefore: **a quiet, data-only plant becomes one that needs a
substitute `serve` kept running**, which the person is not told about:
`studio remote status` reports only that something is serving, not which
build answers. On the relay path an older build is not enough (see below), but
a modified one that can read the computer's relay key is. That is weaker than "a
same-user process cannot pair". Whether it meets relay decision 7 ("the
paired-client list resists a same-user edit") is a question for the owner.

On the relay path one mitigation does hold: remote resume and approvals over
the relay exist only in builds that require the seal, so the downgrade route
reaches the tailnet path at most, never the relay. A modified build is not
stopped by this.

## What any seal must answer

- **The anchor.** A signature over the list proves nothing if the verifier
  reads the public key from a file the same process can replace. The verifier
  needs a key that a process running as the person cannot create, replace or
  use without the person.
- **The signer's protocol.** A key only the helper can use is still reachable
  by anyone who can run the helper. What the helper agrees to sign, and what
  its prompt says, is the real anchor (see C1 under option C).
- **Revocation without a prompt.** Removing authority never asks for presence
  ([enrollment grants](../presence-helper.md)). A revoke must not need the
  sealing key, yet deleting a revocation must not bring a credential back.
- **Rollback.** An older, validly sealed list must not replace a newer one.
- **Fields that change without a person.** The signature counter, "last used"
  and the passkey's synced flag (backup state) change at every sign-in, so
  they cannot be under a presence-gated seal.
- **More than one record.** Away mode's Unleashed level needs its own state
  sealed the same way, so the helper's operations take a named record, not
  only the paired list.

## Options

### A. State the limit only

Done in the documentation: [Studio from your phone](../studio-remote.md#pair-a-phone)
and the slice 1 threat model say the list trusts any process running as the
person. No code and no prompts. Both problems above stay.

### B. Dropped: a seal keyed from the person's own secrets

An HMAC under a key in the login keychain or a `0600` file, as `cloud.json`
does in the [accounts design](accounts-and-online-studio.md), catches only
edits that do not recompute it. On Linux and Windows pairing is refused, so
slice 1 below already refuses any list there and B has nothing to protect; on
macOS C replaces it. Shipping B would invite a stronger reading than it
supports, so it is not proposed.

### C. A presence-gated key that only Looptender's helper can reach (macOS)

The presence helper already runs as a pinned, hardened, separately signed
binary that a same-user process cannot alter while it runs. Give it a key and
a small store:

- **Sealing key.** A P-256 key created in the Secure Enclave, non-exportable,
  with a user-presence access control (biometry or the account password) and
  `ThisDeviceOnly` protection, never synchronizable. It lives in a
  data protection keychain access group that only binaries signed with
  Looptender's team identity can use; another program calling the keychain
  for that group gets a missing-entitlement error. The core asks the helper
  for the public key rather than reading it from a file.
- **Helper store**, in the same access group, `ThisDeviceOnly`, never
  synchronizable: for each named record, the hash of the sealing public key it
  belongs to, the highest generation the helper has signed under that key, and
  the set of revoked entries.
- **Load.** The core verifies a record through the helper each time it reads
  the file from disk (at `serve` start, and when it reloads), and keeps the
  verified copy in memory; a passkey confirmation checks the in-memory copy,
  which only a verified load or a sealed change replaces.

**C1. The helper's protocol is the anchor.** Entitlements belong to the
binary, not to whoever runs it: any process running as the person can start
`looptender-presence` and ask it to seal. Today a helper reply is worthless
without the core's one-time key; a seal would be valuable to anyone. So:

- The helper exposes exactly three operations on a named record: **sign with
  presence**, **verify**, and **revoke**. There is no delete, reset or
  unsigned write.
- **Sign** takes the previous sealed record and the new one. The helper
  verifies the previous seal and its generation, computes the difference, and
  refuses anything but a valid next generation. A first seal from an empty
  record is accepted only when the store holds nothing for that record under
  the current key; otherwise the previous sealed record must be supplied, so
  deleting the file does not reset a record.
- The helper **composes the prompt itself from the difference** it is about
  to sign: each added device's short credential hash first, then its name
  limited to letters, digits, spaces and a few separators (anything else is
  shown as a replacement mark), and any change to allowed logins, host or
  transport. A device name therefore cannot pass for a different kind of
  prompt. It never shows other text supplied by the caller.
- **Revoke** adds an entry to the helper's revocation set for that record
  without presence: it only removes authority. Anyone can ask, and the worst
  outcome is a revoked phone, which the person reverses by pairing again.
- **The limit that stays:** a person who approves a prompt they did not start
  blesses the plant. The prompt names exactly what is added, which is the most
  the helper can do; a plant timed to race a real pairing still shows a second
  device and hash the person did not expect.

**What is sealed.** Credential IDs, public keys, names, pairing times,
the relying party host, the transport and the allowed logins. In the relay
slice, also each client's static key, the pinned origin and every expiry date,
so a plant cannot extend one. The counter, last used and synced flag move to
an unsealed state file; rolling them back helps only a cloned authenticator,
and the single-use challenge still carries the weight, as slice 1 says for
synced passkeys. `revoked_at` in the list becomes advisory: the helper's
revocation set is authoritative.

**Costs and unknowns.** From Apple's documentation: data protection keychain
access groups come from code-signing entitlements that a provisioning profile
must authorize, which needs an app-like bundle to embed the profile; a bare
command-line tool cannot carry one. The data protection keychain works only in
a user login context, and Secure Enclave keys need a Mac with Touch ID or
Apple silicon. So C needs the helper rebuilt as a small signed bundle with a
Developer ID, a provisioning profile and the entitlement; today it is an ad
hoc signed executable. Not established: whether one presence evaluation
covers both the check and the signature, and whether a same-user process can
roll back the keychain database. Slice 2 answers these.

**Lost key.** A Secure Enclave key never leaves its Mac: it does not survive
Migration Assistant to a new Mac, a reinstall of the system, or a Mac without
a Secure Enclave. Every sealed record then becomes unverified, and the fix is
pairing again. The helper creates a new key only inside sign with presence,
never on its own. The generation and revocation store is bound to the device
the same way and records which key each entry belongs to, so under a new key
each record starts fresh from empty, once, and entries under the old key are
ignored.

### D. A separate account or system service that owns the list

A list owned by another operating-system user, or by a system service the
person installs, is out of reach of the person's processes on every platform.
It needs an install step with administrator rights, which Looptender does not
take for itself, and a second identity to maintain. Not recommended now;
listed because it is the only route to a real guard on Linux.

## Recommendation

A now (done), then C on macOS in the slices below. Linux and Windows keep
the stated limit, with slice 1 refusing a list there.

## What happens to existing pairings

- **Upgrade.** A list without a valid seal is **unverified** (below). The
  recommended fix is **pairing each device again**: the person cannot tell a
  planted entry from a real one, since the name and date are chosen by
  whoever wrote the file and the list shows no hash, so a blanket "confirm
  these devices" would be exactly the prompt a planted entry wants approved.
  Re-pairing a few phones takes minutes. The core never seals an existing
  list silently.
- **Downgrade.** The sealed list is written with a new version number, so an
  older build refuses it ("written by a newer build") and `serve` does not
  start. Going back means `studio remote forget` and pairing again on the
  older build, which then has today's limit. An older build that is handed a
  list in today's format trusts it; that is the downgrade limit above.
- **Builds without a pinned helper** (most development builds) fall under
  slice 1: they refuse any list with an active entry.
- **Builds with a pinned helper that lacks the access group** (an ad hoc
  signed helper) cannot verify a seal, so a list sealed by a release build is
  unverified there.

## An unverified list

When the seal is missing, does not verify, has a lower generation than the
helper's, or the helper or its key is unavailable:

- Its entries may sign in only to **pause, stop, revoke a device and sign
  out**, with the minimum view those need: each loop's name and state, and the
  paired devices. Every other view (lane events, memory, accounts, skills) and
  every passkey action are refused.
- The audit records the verification failure once per load, and local Studio
  shows it on the Devices page with the fix (pair again, or forget).

## Prompts for the person

| Event | Today | With C |
| --- | --- | --- |
| Pair a device | 1 | 1 (the same check signs) |
| Revoke | 0 | 0 |
| Sign in, pause, stop, resume from a phone | 0 on the computer | 0 on the computer |
| Change allowed logins, host or transport | 0 | 1, because they are sealed |
| Upgrade with paired devices | 0 | 1 per device re-paired |
| New Mac, reinstall, lost key | 0 | 1 per device re-paired |

## Limits that stay

- A process running as the person can still write `control.json` and act on
  loops directly. The seal protects what a remote confirmation means and stops
  a planted credential from outliving the process, unless a substitute `serve`
  keeps running; it does not make the person's account safe for untrusted
  code.
- A process that replaces Looptender's executable, runs an older or modified
  build, or debugs Looptender (Developer Mode or root) decides what is
  verified. On the relay path an older build is shut out; a modified one is
  not.
- A person who approves a prompt they did not start blesses what it names.
- `remote-node-v1/`, this computer's own tailnet identity, is outside every option. A
  process that copies it might present this computer's tailnet address from
  elsewhere; this is not verified.
- Administrator or root access defeats every option.
- The audit stays an ordinary file. A hash chain whose head the helper keeps
  would show deletion and rewriting, not forged appends; it is optional (slice
  5).
- Linux and Windows: no seal; slice 1 refuses a list there.

## Relation to #1138 and away mode

Both #1138 and this need a key that an agent on the same account cannot use
without the person. Here a person is present at every grant (pairing), so a
presence-gated key fits. #1138's signed lane records are mostly written when
no one is present, so the same key does not fit there; a helper key without
presence would only show that the helper signed, and anyone can ask the
helper to sign. Away mode's Unleashed level ([#1161](https://github.com/looptender/looptender/pull/1161))
is opened with a presence check and must not be widened by a file edit, so its
state is a second named record under the same three operations. Slice 2's
spike should answer all three; #1138 stays parked.

## Slices

1. **No list where pairing is impossible.** Built, from v0.6.0: `remote.New`
   and `studio remote serve` both refuse. On a build without a pinned
   helper, or on a platform other than macOS, `serve` refuses a list with any
   active entry, since pairing could not have produced it, and says how to
   forget it. The condition is the build and platform, not whether the helper
   works at runtime, so a broken helper file cannot make `serve` refuse; a
   list left by `forget`, with every entry revoked, still loads.
2. **Spike, no product code.** On a real Mac: a Developer ID-signed helper
   bundle with a provisioning profile creates and uses a Secure Enclave key
   and a store item in its own access group; an unsigned program running as
   the same user is refused each use, deletion and creation; one presence
   evaluation covers the signature; and C1 holds: an unsigned caller running
   the real helper cannot obtain a seal without a prompt the helper composed
   from the difference. Steps and the acceptance record are in the
   [spike checklist](paired-list-seal-spike.md); record the result here.
3. **Sealed list.** The new list version, the helper's three operations for
   named records, unverified handling, and downgrade refusal. Flip the tests in
   `internal/remote/paired_list_test.go` to expect refusal. Testing: the core
   talks to the helper through an interface with a fake for unit tests, since
   CI's macOS runners have no Secure Enclave and cannot build the team-signed
   bundle; a person runs a manual acceptance on a real Mac and it is recorded.
4. **Helper-held revocations and generation.**
5. **Optional: audit chain.**
6. **Relay.** The relay's paired-client list, client static keys, pinned
   origin and expiries are sealed. Relay resume and approvals wait for slices
   3, 4 and 6.

## Questions for the owner

1. Is option C's cost acceptable: the helper rebuilt as a signed bundle with a
   Developer ID, a provisioning profile and a keychain entitlement, macOS
   only? If not, the docs keep the limit (A).
2. On upgrade, re-pair every device (recommended) rather than confirm the
   existing list?
3. Seal the allowed logins, host and transport, so changing them asks for
   the presence check (recommended)?
4. Go ahead now with slice 1?
5. Does the scope above meet relay decision 7: a seal turns a quiet,
   data-only plant into one that needs a substitute `serve` kept running, which
   the person is not told about; an older or modified build still bypasses it
   on the tailnet path; on the relay path an older build cannot, because relay
   resume exists only in builds that require the seal, but a modified build
   can?

## Decided (2026-12-14)

The coordinator put the five questions above to the owner, recommending yes
to all five, with question 1 conditional: "it needs the Touch ID helper
rebuilt as a signed bundle, and I haven't checked whether that costs anything
beyond the Apple developer membership you already sign with. If it does, the
answer is no". The owner answered: "As recommended".

- **Question 2:** yes. On upgrade every device is paired again.
- **Question 3:** yes. The allowed logins, host and transport are sealed.
- **Question 4:** yes. Slice 1 goes ahead as its own pull request.
- **Question 5:** yes. The scope stated above meets relay decision 7.
- **Question 1:** accepted in principle, **blocked until the owner has his
  own Apple developer account**. Asked about the membership, he said: "re
  Apple developer I need new acct current one is work one". The account
  available today is his employer's and is not used for Looptender; no
  personal account exists yet, and no paid plan starts without his word.
  Slices that need the team-signed helper bundle (the slice 2 spike and
  slices 3 to 6) wait for that account. Slice 1 needs no signing and goes
  ahead.

Evidence for question 1, gathered read-only on 2026-12-14 (no keychain,
signing identity or Apple account was read):

- **Nothing Looptender ships is Developer ID signed today.**
  - The release workflow (`.github/workflows/release.yml`) builds every
    archive on Ubuntu with `scripts/build-release.sh`, which pins no helper
    and signs nothing. The v0.5.0 assets are the six archives and
    `checksums.txt`, with no `looptender-presence`. The README says the
    archives are not code-signed or notarized.
  - `integrations/macos/scripts/build-presence-helper.sh` signs ad hoc unless
    `PRESENCE_SIGN_IDENTITY` names an identity.
  - On the owner's machine, `codesign -dv` on the installed build's
    `looptender-presence` reports `Signature=adhoc` and `TeamIdentifier=not
    set`, and so does the `looptender` beside it.
  - So no Developer ID, the employer's or any other, signs anything in this
    repository's releases.
- **Apple's documentation** (read 2026-12-14):
  - [Apple Developer Program](https://developer.apple.com/programs/whats-included/):
    "The Apple Developer Program is 99 USD per membership year". Membership
    includes "Certificates, Identifiers & Profiles: Generate the certificates
    and profiles required to sign your apps and enable features like push
    notifications, keychain access, and more."
  - [Developer ID](https://developer.apple.com/support/developer-id/): a
    Developer ID certificate needs the Account Holder role, and "you must be
    an Apple Developer Program member to get new Developer ID certificates".
    It also says "If your application utilizes a Developer ID provisioning
    profile to support advanced capabilities, then that profile is also
    evaluated, both at app installation time and at every app launch."
  - [TN3137 On Mac keychain APIs and implementations](https://developer.apple.com/documentation/technotes/tn3137-on-mac-keychains):
    the access groups "must be authorized by a provisioning profile. Your
    program needs an app-like bundle structure in which to embed that
    profile."
  - [Signing a daemon with a restricted entitlement](https://developer.apple.com/documentation/xcode/signing-a-daemon-with-a-restricted-entitlement):
    wrap the executable "in an app-like structure" to embed the profile.
  - None of these pages names a fee for a Developer ID certificate, a Developer
    ID provisioning profile, a keychain access group or notarization beyond
    the membership. None says they are free either; the only stated price is
    the membership.
- **Reading.** With a membership already held, Apple's pages show no further
  fee. Without one, C costs the 99 USD yearly membership, and by the owner's
  condition the answer to question 1 is no. Not counted as money: building and
  signing the helper needs a macOS release job and the Account Holder's
  signing identity available to it.

The owner's answer above settles the premise: the membership he signs with
is his employer's, so C needs a new personal membership at 99 USD a year,
which waits for his word. Any sentence this design needs in AGENTS.md goes
into the implementation pull request that needs it.

