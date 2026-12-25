# Looptender accounts and an online Studio

Status: decided by the owner on 2026-12-13. Questions 1 to 5 and 7 to 10 were
taken as recommended, question 11 was answered "closed", and question 6 was
settled by new AGENTS.md wording ([decisions](#10-decisions)). The prototype
slice is built and tested locally and is not deployed; where it differs from
this design, [the built prototype](#where-the-built-prototype-differs) says
so. No price is set
anywhere in this page: every price is to be decided.

## Where this comes from

The owner, on 2026-12-13, in order:

1. "this might be part of pro - having cloud memory?"
2. Agreed to a split: local use stays open and complete; sync across devices,
   sharing across people and a hosted shared view are the paid layer.
3. "so we add accounts to both tiers with hte studio online"
4. "yea i think we could kick it off - does it make snse for 0.6 or 0.7 or
   something or later?"
5. "we also need a new repo looptender-cloud or something":
   `looptender/looptender-cloud` now exists, private and empty.
6. On running it: "yea jf we uuse a neon db or something it costs susnothign
   tho", then, clarifying, "for the prototype cloud servcie".
7. "yea sounds good" to: `looptender-cloud` stays private while it is a
   prototype; at launch the choice is closed or source-available; the sync
   protocol, the sending client and the field list stay in the public
   repository.

8. On this design at `a72e2b63`: "Agtreee with all"; on question 11, "i
   think the cloud will be hte paid platform so closed" and "also it becomes
   the most vulnerable part of the whole service"; on question 6, "why do we
   need the never commits to repositors line at all seems stupid to lock
   ourselves in".

9. On the review before the public preview: "no outside seurity review
   needed".
10. On first run, no cloud sign-up at install or `init`, one optional offer at
    the end of setup and in Studio settings: "yea bc poeple will want remote
    etc".
11. On question 6, the AGENTS.md wording approved at 11:58Z: "Looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in. It may write its own files (memory and records) to a repository a person has set aside for that purpose."

The remarks in item 8 are why this page has a [security
section](#security-the-hosted-service-is-the-main-attack-surface).

## Summary

- **Local stays whole.** Everything Looptender does on a machine works with no
  account, forever. An account adds things that need a second machine or a
  second person; it never unlocks anything on the first.
- **A Looptender account is not a provider account.** It is a sign-in to
  Looptender's own optional hosted service. Looptender still never creates or
  signs in to a provider account, and the hosted service never holds, pools or
  routes a provider credential or a model request.
- **The first slice is a prototype**, precisely scoped in
  [the prototype](#the-prototype-the-first-slice): GitHub sign-in, one device
  enrolled by a person with the presence check, loop and lane state sent by an
  allow-listed field list, a read-only online Studio for that account, and
  delete-my-data. It runs on free tiers with no payment method on file, in
  `looptender/looptender-cloud`, behind a setting in Looptender that is off by
  default.
- **The online Studio is read-only.** Remote controls already exist over the
  person's own tailnet with passkeys ([Studio from your phone](../studio-remote.md));
  controls through a hosted service are a separate owner decision with a
  higher bar.
- **Memory is end-to-end encrypted when it leaves the machine**, and the first
  way it leaves is to a private git repository the person owns, with no
  account.
- **The hosted service is closed source** and is treated as the most exposed
  part of the whole system: nothing is deployed before an independent
  security review, and nothing the service sends can cause an action on a
  device ([security](#security-the-hosted-service-is-the-main-attack-surface)).
- **Placement:** design now during 0.6; the prototype may start on approval,
  in parallel and for the owner only; repository-backed memory sync in 0.7;
  the field list, the protocol and the account boundary frozen with 0.8; a
  public preview of the free account and the read-only online Studio after
  v0.8.0, versioned as a service apart from local releases; Pro and Team after
  1.0.

## What already exists, and how this fits it

| Exists | Relation to this design |
| --- | --- |
| [Studio from your phone](../studio-remote.md): Studio over the person's tailnet, passkey sign-in, resume with a fresh passkey check | Stays free and needs no account. It remains the path for remote controls. The online Studio does not replace it. |
| [Remote design](remote.md#later-design-only-an-end-to-end-encrypted-relay): an end-to-end encrypted relay, design only | The hosted relay is the later path for controls through a service we run. This design does not build it. |
| [Loops across devices](../devices.md): enrollment, sealed records, a records repository | Device enrollment and sealed records are reused here. The records-repository rule question is the same one memory sync raises. |
| [Studio API](../studio-api.md) snapshot, with identifiers withheld by default | The field list is a strict subset of the default (no `?identifiers=1`) snapshot. |
| [Cortex](../project-work.md#where-cortex-lives): plain files outside any checkout | Memory sync moves those files, sealed. Local Cortex is unchanged. |
| [Open boundary pledge](../../LICENSING.md#open-boundary-pledge) | The tiers below are written to keep it. |
| Roadmap non-goals: "Telemetry" and "A hosted relay, a native mobile app, or a public tunnel by default" | Both stay true for local use. [Section 8](#8-measuring-use) and [section 9](#9-versions) say what wording changes if the preview ships. |
| Glossary: "**Server**, for looptender itself. Nothing is hosted." | Stays true of Looptender itself. The hosted service is a separate thing with its own name; the glossary gains an entry when the preview ships. |

## 1. Tiers

| | No account | Free account | Pro (paid, after 1.0) | Team (paid, after 1.0) |
| --- | --- | --- | --- | --- |
| Supervision, routes, account switching, lanes, schedules, local Studio, Ask, alerts | Everything | Everything | Everything | Everything |
| Cortex: memory, index, search, import, verification | Everything | Everything | Everything | Everything |
| Studio on your phone over your own tailnet | Yes | Yes | Yes | Yes |
| Memory sync through a private git repository you own | Yes (0.7) | Yes | Yes | Yes |
| Online Studio, read-only, your own devices | No | Yes, with caps (devices, push rate) | Higher caps | Per member |
| Hosted memory sync across your devices, end-to-end encrypted | No | No | Yes | Yes |
| Hosted relay for controls from anywhere without a tailnet | No | No | Candidate (separate decision) | Candidate |
| Memory shared across people, with attribution | No | No | No | Yes |
| Signed lane records and the team key list kept in sync ([below](#signed-lane-records-in-a-team)) | Export and verify offline | Same | Same | Yes |
| Shared view of members' loops and lanes | No | No | No | Yes, per loop, opt-in |
| Team key management, audit export, SSO | No | No | No | Candidates |
| Price | Free | Free | To be decided | To be decided |

**The pledge, extended.** Add to the [open boundary pledge](../../LICENSING.md#open-boundary-pledge)
when the preview ships (proposed text):

> **Local is never reduced to sell the cloud.** Everything Looptender does on
> your own machines works with no account and keeps working if the hosted
> service shuts down. Features that need only your machines, including memory
> sync through storage you own, never move behind an account or a payment.
> The hosted service adds what needs our infrastructure: a page we host, sync
> we store, and sharing between people.

**Decided (a), as recommended: four tiers as tabled, free account optional.**

- (b) No free account: online Studio only on Pro. Simpler to run, but there is
  then nothing to learn from before charging, and the owner asked for accounts
  on both tiers.
- (c) A free account that also includes hosted memory sync. Storage then costs
  us per user with no revenue; memory content is the data most worth
  protecting, so it should come after the protocol has been exercised.

## 2. Identity

### What a Looptender account is

A Looptender account is a person's identity on Looptender's hosted service and
nothing else. It is not, and never contains, a provider account.

| | Looptender account | Provider account (Claude Code, Codex, Antigravity, Grok Build) |
| --- | --- | --- |
| Who creates it | The person, on the hosted service, with GitHub | The person, with the provider |
| What it signs in to | The hosted service only | The provider's own tool |
| Where its credential lives | A device token in the OS keychain (or a `0600` file where none exists); a browser session cookie | The provider tool's own store, untouched |
| What Looptender does with it | Sends allow-listed state from a device the person enrolled | Runs the person's installed tool; the account router reads an access token read-only, as today |
| Needed for local use | Never | Yes, as today |

**Proposed AGENTS.md sentence**, added after the paragraph that begins
"keepgoing never extends its own reach":

> A Looptender account is a person's sign-in to Looptender's own optional
> hosted service and never to a provider: Looptender still never creates,
> signs in to or holds a provider account or credential, and the hosted
> service never holds, pools or routes a provider credential or a model
> request. A device sends to that service only after a person turned it on
> there with the presence check, and sends only the documented fields; turning
> it off never asks for anything.

The README's "What it never does" gains the same point in one line when the
preview ships.

### Sign-in method

**Decided (a), as recommended: GitHub sign-in**, OAuth with no scopes beyond the public
profile. The service keeps the GitHub numeric user ID and login and nothing
else from GitHub; it asks for no email or repository scope. A contact address
is optional and typed by the person, for incident and policy notices (planned;
the prototype stores only the GitHub ID and login).

- (b) Email magic links. Needs an email sender, deliverability work and an
  address for every account.
- (c) Passkeys only. Strong, but account recovery needs a second factor we
  would have to run.
- (d) Google sign-in. Fine, but the users are developers who all have GitHub.

GitHub is a third party in every sign-in; the privacy policy says so. Losing
the GitHub account loses the Looptender account; recovery is to sign in with
a new GitHub account and enroll devices again, since the server holds only
replaceable state (see [retention](#retention)).

### First run

Setup never asks for an account. Installing Looptender and running `init`
complete fully with no account and no question about one. At the end of
setup, after the loop is created, one optional line offers it: "See your loops
from any device: sign in with GitHub", with Skip as the default. Superseded
for the prototype by the owner on 2026-12-13: there is no offer at install or
`init`, and a device connects only when a person runs `looptender cloud
connect`. The same offer
is in Studio settings. Skipping is remembered and the offer is never shown
again unprompted; the setting stays where the person can find it. Accepting
leads into the person step below, presence check included, and is refused
from an agent, a BB thread or a supervised session like the rest of it. The
owner's reason for offering it at all: "yea bc poeple will want remote etc":
seeing loops from another device, and later sync, are why people opt in.

### Device enrollment

A device is connected only by a person, with the presence check, consistent
with [enrollment grants need presence](../presence-helper.md): sending data
off the machine is a grant, so it needs a click plus Touch ID or a password;
withdrawing never prompts.

1. In local Studio (a person's session), Settings, **Online Studio: Connect**;
   or `looptender cloud connect` in a terminal. Refused from an agent, a BB
   thread or a supervised session (the existing markers, a cooperative check).
2. The person names the GitHub account they will approve with. The core
   starts an OAuth device flow with the hosted service and shows a code, a
   match code and a link. The person opens the link, signs in with GitHub and
   enters the code; a separate review page shows the match code, the device's
   name, platform and age, and whether it asked from the same network, and
   approves only on a second confirmation.
3. Back on the machine, the core checks that the approving account is the one
   the person named, and otherwise disconnects. It then shows what will be
   sent (the exact payload, [section 3](#3-what-leaves-the-machine)) and the
   account, and asks for the presence check. Only after it passes does the
   core store the device token and turn sending on.
4. The service records the device under the account with its name and the
   time. Recording whether the confirmation was guarded is not built. Where
   the platform has no presence helper (Linux and Windows today), connecting
   is refused in the prototype, as grants are; the unguarded-enrollment rule
   in [devices](../devices.md#enrollment-and-revocation) is the candidate for
   later.

What each check is:

- **Real:** the presence check (Touch ID or the password) on connect, on
  turning sending on and on sending more; approval in a browser signed in to
  the allow-listed GitHub account; the match code and the approving account,
  checked before anything is stored; the service's field list, which bounds
  what it stores whatever a device sends.
- **Cooperative:** refusing connect, turning sending on, sending more and
  pushing when `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or
  `KEEPGOING_SUPERVISED_LOOP` is set. An agent can unset them.
- **Not a guard against a process running as the person.** Such a process
  can read the device's secrets (on macOS a keychain item the same user can
  normally read again without a prompt) and sign pushes itself. The device's
  settings file is sealed with a key derived from those secrets, and no
  command seals a file whose seal does not verify, apart from connecting and
  turning sending on after the presence check; a file changed any other way
  counts as off with masking counts, the most masked level. That catches an edit made without
  computing a new seal, not a process that computes it. What still bounds
  such a process: the service stores only listed fields, a device token
  cannot delete the account or another device, and a new device needs the
  browser approval. A keychain item that needs presence to read is the real
  fix and is not built.

The device token is scoped to one device: it can write that device's state
and read nothing. It cannot read other devices, change the account or send
anything to any device.

### Sign-out, disconnect and deletion

- **Disconnect a device** (local, never prompts): the core revokes its token at
  the service, deletes its state there and deletes the token locally. If the
  service cannot be reached, the token is deleted locally anyway; at the
  service it stays valid until the device is revoked in the online Studio,
  and the client says so.
- **Revoke a device from the online Studio**: the device's next push is
  refused, it turns sending off locally and says so (in the prototype, in
  `looptender cloud status`).
- **Sign out of the online Studio**: ends the browser session only.
- **Delete my account**: in the online Studio only, with a fresh GitHub
  sign-in; a device cannot delete the account, and `looptender cloud
  disconnect` prints where to do it. Deletes the account, its devices and all
  state at once; every device's next push is
  refused and turns sending off. Local use is unaffected.

### Organisations (Team, after 1.0)

**Decided (a), as recommended: organisations of our own**: a Team account owner invites
members by GitHub login; roles are owner and member; leaving or removal ends
access at once. A member's loops appear in the shared view only when that
member shares them, loop by loop.

- (b) Mirror GitHub organisations. Needs the `read:org` scope, ties
  Looptender's membership to GitHub's, and leaks membership changes into
  access silently.

A Team never pools provider accounts. The shared view shows loops and lanes;
it shows no member's provider accounts or usage, so there is no surface that
invites running one person's work on another's subscription
([section 6](#6-provider-terms)).

## 3. What leaves the machine

The payload is built from the Studio snapshot read **without identifiers**
(the default read, the one remote Studio gets), then cut to an allow-list.
A field not on this list is never sent, whatever the snapshot carries. The
list is part of the public protocol, with a JSON schema in the public
repository, and changes only by a reviewed change to that schema.

### Sent (prototype)

| Group | Field | Notes |
| --- | --- | --- |
| Envelope | `schemaVersion`, `pushedAt`, `readAt`, `complete` | |
| Device | `deviceId` | Issued by the service at enrollment, random |
| Device | `deviceName` | Masked by default as "Device 1"; the person-typed name only with names on |
| Device | `build`, `os` (`darwin`, `linux`, `windows`) | |
| Summary | `loops`, `working`, `needsYou`, `atLimit`, `lanes`, `inactive`, `archived` | Counts |
| Loop | `loopRef` | HMAC of the local loop key under a per-device secret that never leaves; stable for that device, unlinkable to anything local. Only loops that are neither archived nor inactive get a row, plus an inactive loop that needs the person; the rest are only counted |
| Loop | `name` | Masked by default as "Loop 3", a number that stays with that loop on the device; the display name only with names on |
| Loop | `state` (enum), `needsYou` (bool), `supervisor` (enum) | |
| Loop | hold `kind`, `waiting`, `by` (codes), `since` | Codes only; the online Studio words them. No reason text |
| Loop | `checkedAt` | |
| Loop | `provider` (enum), `model` (public model ID) | `model` only with names on |
| Loop | `sends.used`, `sends.max` | Absent when absent locally |
| Lane | `number`, `state` (enum), `outcome` (enum), `startedAt`, `settledAt`, `harness` (enum) | The schema allows all of these; the prototype sends `number` and `state`, because the snapshot it reads has no others |
| Lane | `title` | Only with names on; masked as "Lane 2" otherwise |

### Never sent

- Transcripts, prompts, wake text, goal and task text, briefs, replies, loop
  messages, hold notes, pause notes, Ask questions and answers.
- Cortex content of any kind, and memory file names (memory sync is separate,
  and sealed: [section 5](#5-cloud-memory)).
- Provider credentials, tokens, API keys, login files, session IDs, thread IDs,
  provider account labels, account emails, account IDs.
- Repository names, remote URLs, branches, commits, pull request numbers,
  project slugs (unless names are on, and then only the display name, which
  the person can read in the preview).
- Paths of any kind, hostnames, usernames, environment, configuration files,
  report addresses and their secrets, IP addresses known to the core.
- Account usage readings, in the prototype. Per-account windows and burn are a
  candidate field group for later, with accounts labelled "Claude Code ·
  account 1" and never by their names; they are not in the prototype and not
  in any Team view.

The hosted platform sees the connecting IP address of every request, as any
web service does. The application never stores the address itself. It stores
a keyed hash (a 128-bit HMAC under a secret of the service's own, not shared
with any other credential) of the address's network: the IPv4 address, or the
IPv6 `/64`. The hash is kept on each device code, to tell the approval page
whether the browser is on the same network, and in the names of per-network
rate-limit buckets. Device codes are deleted by the first daily retention run
after their 10 minutes end and buckets by the first daily run once their
window began more than a day earlier, so the hash is kept for at most about
two days. Whoever holds the secret can recover an IPv4 address from its hash
by trying every address. The country code the platform supplies is kept on
device codes for as long. The platform's own request logs are covered in the
privacy policy with their retention ([section 7](#7-operating-it)).

### Masking

Three levels, chosen per device, shown in the preview, changeable any time:

1. **Counts only.** Envelope, device and summary groups; no loop rows.
2. **Masked (recommended default).** Loop and lane rows with ordinal names,
   without the model ID.
3. **Names.** Loop display names, lane titles and the device name as written.
   The display name is already the one every surface shows; it can contain a
   project or client name, which is why it is opt-in. The online Studio shows
   the device name stored when the device was approved; turning names on
   later does not rename it.

Alternative: names on by default. Easier to read, but a client name in a loop
title would leave the machine before the person looked.

### Seeing and controlling what is sent

- `looptender cloud preview` prints the exact JSON the next push would send.
- Local Studio, Settings, Online Studio: on or off, the masking level, the last
  push time and result, and **Show last payload**, the exact bytes sent, kept
  locally in a `0600` file and replaced on each push. Not built in the
  prototype, which has the commands instead: `looptender cloud status`,
  `last-payload`, `on`, `off` and `masking`.
- Turning sending off never prompts and stops the next push
  (`looptender cloud off`). On a connected device it then sends one signed
  off note carrying only the off state, once and without retry, so the online
  Studio drops the device's loops and shows it as off (owner, 2026-12-14, "As
  recommended"; see the protocol's off note).
- Nothing pushes on its own: a person runs `looptender cloud push` (once, if
  due) or `looptender cloud run` (checks every minute until stopped); no
  service, daemon or check starts either. They send on change, at most once
  per 5 minutes per device, plus one heartbeat an hour; a payload over 32 KiB is refused locally and not sent.
  The cadence is set by the free-tier budget below.
- The service never sends anything to a device. The device makes outbound
  HTTPS requests and reads only the acknowledgement, a revocation flag and a
  retry-after time. This is what keeps the prototype unable to act on a
  machine.

### Retention

- The service keeps the latest snapshot per device, replaced on each push, and
  the device's last-seen time. No history of states in the prototype.
- A device that has not pushed for 30 days has its snapshot deleted; its
  enrollment stays until revoked.
- Deleting a device or an account deletes its rows at once. The database
  provider's restore history keeps deleted data for its window (6 hours on
  Neon Free, [below](#hosted-footprint-for-the-prototype)); the privacy policy
  states that window.
- Nothing on the service is the only copy of anything: the local machine is
  the record, and a lost database is rebuilt by the next push from each
  device.

### Encryption

- **In transit:** HTTPS only, TLS 1.2 or newer, HSTS on the online Studio.
- **At rest:** the database provider's encryption; Neon states AES-256 at
  rest ([provider facts](#hosted-footprint-for-the-prototype)). The application adds no field encryption to state in the
  prototype.
- **State is readable by the service.** The online Studio is a web page the
  service serves, so end-to-end encryption of state would protect against a
  leaked database but not against the operator, who serves the code that
  would hold the key (the same limit the [remote design](remote.md#threat-model)
  records for a page served through a relay). The protection for state is the
  short allow-list and masking by default.
  Alternative: seal the state payload to keys held in the person's browser
  (for example a passkey-derived key) so the database holds ciphertext. Worth
  it for Team, where a breach would expose many people; not for the prototype.
- **Memory content is end-to-end encrypted, always.** The service, or the git
  host, stores only ciphertext sealed to the person's enrolled devices; no
  online Studio page shows memory content unless a later design puts a key in
  a pinned client. See [section 5](#5-cloud-memory).

## 4. Online Studio

**Read-only first.** The online Studio shows the account's devices, each with
its last-seen time, and per device the summary, the loops with state, hold
kind and age, and the lanes. It has no buttons that act on a loop. A loop that
needs the person shows "Needs you on Device 1" and, where the person has
paired a phone over their tailnet, a link to that Studio (the link is not
built in the prototype).

**Controls from the online Studio stay a separate owner decision.** What it
would take, in order:

1. An inbound path to the device, which the prototype deliberately lacks: the
   end-to-end encrypted relay of the [remote design](remote.md#later-design-only-an-end-to-end-encrypted-relay),
   in which the service forwards sealed frames it cannot read.
2. Studio's code pinned on the device that confirms (an installed app or a
   pinned web app), because a page served by the service could show one
   review and sign another.
3. Presence for anything that acts: a fresh, user-verified passkey assertion
   over the review's digest, verified by the core end to end, as the tailnet
   path does today. Pause and stop with a signed-in session only, since they
   restrict.
4. The audit of every remote action, as in `remote-audit.jsonl`.

Why it stays separate: the owner's named boundary. Answering a waiting loop
was lifted on 2026-12-13 for a person typing in **local** Studio only; the
phone and the board were not named and stay held. A hosted page that can act
on a machine is a phone-and-board path. Pause, stop and resume from a phone
already exist over the tailnet; nothing in this design changes their rules.

Decided (a), as recommended: read-only until the relay and a pinned client exist, then
pause and stop, then resume with a passkey; answering stays held until the
owner lifts it for that surface by name. Alternative: (b) pause and stop from
the online Studio at once, through a queued instruction the device pulls on
its next push. Small to build, but it is a command channel from our service
into every connected machine, which the prototype's no-inbound property is
meant to rule out.

## 5. Cloud memory

### Bring your own repository (open, no account)

The person creates a private git repository only for memory and points a
project's Cortex at it. Looptender seals each memory file to the person's
enrolled devices (the same sealed-record approach as
[devices](../devices.md#where-an-offer-is-published)), commits the ciphertext
and pushes; other devices pull, open and write the plain files into their
local Cortex folder. The git host sees file sizes, times and which device
pushed, never content.

**The rule allows it.** AGENTS.md said Looptender "never edits, commits to, or
merges repositories". The owner questioned the rule ("why do we need the never
commits to repositors line at all seems stupid to lock ourselves in") and
approved new wording on 2026-12-13:

> Looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in. It may write its own files (memory and records) to a repository a person has set aside for that purpose.

A memory repository is such a repository: the person sets it aside only for
memory, and Looptender writes only its own sealed files there. It is refused
if it is a repository an agent works in.

Two steps, so 0.7 can ship the simpler one first:

1. **0.7, no rule change:** Cortex tolerates a folder the person syncs with
   their own tool, git included: the person commits and pushes; Looptender
   only reads and writes files. Documented, with conflict handling below.
   Content is not sealed in this step; the docs say so.
2. **Next, target 0.8:** Looptender commits and pushes sealed memory itself.

Alternative: hosted sync only. Simpler for people without git, but it makes
the first sync path depend on our service and on an account, against the
pledge.

### Hosted sync (Pro, after 1.0)

The same sealed files, stored by the service instead of a git host, with the
same protocol. The service holds ciphertext and per-device public keys only.
Adding a device re-seals the project key to it, done on an existing device
with the presence check.

### Conflicts

A Cortex folder is mostly separate small files, so most concurrent edits touch
different files. The rules:

- One file is the unit. Two devices that change different files never
  conflict.
- Append-only files (records, receipts, logs) merge by union of lines, ordered
  by time and device.
- Two changes to the same non-append file keep both: the later becomes the
  file, the other is written beside it as a conflict copy named with the
  device and time, and `cortex` doctor and local Studio list it for a person.
  Nothing is merged by content and no agent resolves it automatically.
- A deletion against an edit keeps the edit and records the deletion as a
  conflict.

### Attribution

Each change uses the `by` shape proposed for every Cortex write in the
[one-owner-at-a-time design](https://github.com/looptender/looptender/pull/1108):
`kind` (person, loop, lane or unattributed) with the loop, lane, device and
person. This design defines `person` as the Looptender account ID, opaque and
issued by the service, set only for a write from a person's session on a
device connected to that account. A loop or lane writing on a person's device
is recorded as that loop or lane with no `person`: an agent never writes as
the person, and a file edited directly is unattributed. Sync signs the whole
record with the device key, outside `by`, and the service adds nothing to it.
In a Team, a decision record shows which member's session wrote it.

### What Team sharing adds

A project's memory shared with named members: the project key is sealed to
each member's devices; removing a member rotates the key for new writes (old
ciphertext they already held stays readable to them, as with any shared
secret). Shared rules read by every member's agents. Per-person attribution in
the decision record. Who may write which files is a Team setting, read-only by
default for new members.

### Signed lane records in a Team

The [lane records design](https://github.com/looptender/looptender/pull/1118)
(`docs/design/traceweave-support.md`) gives each device one signing key for
the lane records Looptender writes. A Team needs those records and the keys
that verify them to be the same for every member. The owner asked whether this
moves to the cloud to stay in sync for teams; the answer proposed here is that
a Team may sync them through the service, but nothing about verifying them
depends on it.

**What syncs:**

- The publishable form of a lane record: the record bytes and their
  signature, only for records a member chose to publish to the team.
- A **team key list**, which is the team's verifier policy: for each device
  key, the fingerprint (the first 32 hex digits of the SHA-256 of the public
  key, as #1118 shows it), the public key, the member and the device it
  belongs to, the date it was added and, once retired, the date it was retired
  and whether it was retired as compromised. The list is itself a signed
  record, versioned, each version signed by the team owner who changed it.

**What never syncs:** private keys. Each device keeps its own, created there by
its person's explicit step, as #1118 requires; the service never holds, copies
or generates one, and the team key list carries public keys only.

**Who may change the list:**

- A member adds a key for their own device, with the presence check on that
  device, and a team owner approves it with the presence check on theirs. The
  key is in the policy only after both.
- A member may retire their own key at any time without approval; a team owner
  may retire any member's key. Retiring never asks for presence, as
  withdrawing never does.
- Removing a member retires all their keys on the same date.

**A compromised key** is retired with the compromised flag and the date from
which it is distrusted. Every member's device picks up the new list version on
its next sync and Studio marks records signed by that key after that date as
"signed by a key retired as compromised", and before it as signed under the
policy then in force. The service also shows a notice to every member at
their next sign-in. A device that has not synced since does not know; the
offline policy file carries its version and date so a verifier can see how
old it is.

**Offline, with no paid service.** The team key list exports as a policy file
anyone can verify against with the free verifier #1118 names, with no network
and no account. A team that never uses the hosted service can keep the same
file in a repository it owns. Sync is a convenience for keeping the file
current, not a condition of verifying.

**The Traceweave constraint.** A shared store links a team's own records to
each other by design: everyone with access sees which device key signed which
records and when. That is the point of a team store and is acceptable inside
the team; it is also why it must never become a public registry. The team key
list and the synced records are visible to the team's members only, are never
listed, searched or resolved for anyone outside it, and a record leaves the
team only when a member publishes it elsewhere themselves. The key list's
mapping of a key to a member is the team's own statement; a signature still
shows only that the key signed, as #1118 says, not who wrote the work.

## 6. Provider terms

The hosted service must never hold, pool or route a provider credential or a
model request. It has no provider adapter, no outbound connection to any
provider, and no field that carries a credential; a payload with an unknown
field is refused.

The clauses this rests on, from the project's provider terms note of
2026-12-13 (primary text fetched that day; the note is kept in private project
memory, not in this repository):

- Anthropic, Claude Code legal and compliance: "developers may not collect,
  store, or intermediate Claude.ai credentials or session tokens — sign-in to
  a Claude account must complete through Anthropic's own flow"; and
  "Anthropic does not permit third-party developers to offer Claude.ai login
  into their own applications, or to route requests through Free, Pro, Max,
  or Ultra plan credentials on behalf of their users."
- Anthropic, Usage Policy: "Resell, proxy, or otherwise provide access to
  Claude through unauthorized means, including services that route requests
  through consumer subscriptions or misrepresent the product or client being
  used".
- Anthropic, Consumer Terms §2: "You may not share your Account login
  information, Anthropic API key, or Account credentials with anyone else."
- OpenAI, Terms of Use: "You may not share your account credentials or make
  your account available to anyone else"; Usage Policies: "If you operate a
  model-access intermediary platform or other service that enables third
  parties to directly access OpenAI models, you must obtain our prior review
  and approval."
- Google Antigravity terms: "(a) using entitlements or credentials (such as
  OAuth tokens) provided by the Antigravity service directly within
  third-party software, tools, or services outside the official Antigravity
  runtime; […] or (c) sharing, pooling, or reselling individual entitlements
  across multiple users."
- Gemini CLI terms: "Directly accessing the services powering Gemini CLI […]
  using third-party software, tools, or services […] is a violation of
  applicable terms and policies."
- Cursor (Anysphere) terms: no clause on credentials in other clients was
  found. xAI's terms could not be fetched; nothing is stated for Grok Build.

This design does not claim that Looptender or the service complies with any
provider's terms. It says only that the service is built never to touch the
things these clauses name. Team features are designed so that no view invites
using another member's subscription ([organisations](#organisations-team-after-10)).

## 7. Operating it

### Where the code lives

| Public `looptender/looptender` (Sustainable Use License) | Private `looptender/looptender-cloud` |
| --- | --- |
| The sending client: `looptender cloud` commands, the payload builder, masking, the device token store, local Studio's Online Studio settings (not built yet) | The hosted service: API, database schema and migrations, the online Studio pages, abuse limits, deletion jobs, operations runbooks |
| The protocol: `docs/cloud-protocol.md`, which describes every request and response, and the JSON schema of the push body, which is the field list | Deployment configuration for the hosting providers |
| The memory sync record format and its sealing | Nothing that runs on a person's machine |
| Conformance fixtures any server implementation can be tested against (in the prototype the Go-built payloads and signatures live in the private repository's tests; the public one has the fully populated fictional snapshot) | |

Rules for the split:

- Anything that runs on a person's machine stays in the public repository and
  is reproducibly built (the pledge). The private repository holds only what
  runs on our infrastructure.
- The private repository takes the protocol from the public one, never the
  other way round: the prototype keeps a copy of the push schema with the
  public commit and a digest it checks. The public client has no knowledge of the service
  beyond the protocol and a configurable base URL, so a person could point it
  at their own implementation.
- `looptender-cloud` is **closed source**, as a prototype and at launch
  (owner, 2026-12-13: "i think the cloud will be hte paid platform so
  closed"). The client, the protocol and the field list stay public, so what
  leaves a machine can always be read in source. [The license text
  below](#what-the-sustainable-use-license-says-about-hosting) is kept as the
  record of what the decision was weighed against.
- **CI fits the free allowance.** `looptender-cloud` is a private repository
  in the `looptender` organisation, which has no payment method on file.
  GitHub's Actions billing page (read 2026-12-13, no date shown) gives "GitHub
  Free for organizations" included compute of "$12 USD per month", 500 MB of
  artifact storage and 10 GB of cache per repository, and says: "If your
  account does not have a valid payment method on file, usage is blocked once
  you consume the included compute usage." At the page's $0.006 a minute for a
  standard Linux runner that is about 2,000 minutes (our arithmetic). The CI
  is one Linux job (build, tests, type check), path-filtered, with concurrency
  cancelling superseded runs, no matrix and no kept artifacts; deploys come
  from the hosting provider's own integration, not from Actions. When the
  allowance runs out, runs wait for the next month; the answer is never a
  card. The public repository's runs do not draw on it.

### What the Sustainable Use License says about hosting

Quoted from [LICENSE](../../LICENSE), Sustainable Use License Version 1.0, with
no legal opinion:

- Grant: "The licensor grants you a non-exclusive, royalty-free, worldwide,
  non-sublicensable, non-transferable license to use, copy, distribute, make
  available, and prepare derivative works of the software, in each case
  subject to the limitations below."
- Limitations: "You may use or modify the software only for your own internal
  business purposes or for non-commercial or personal use. You may distribute
  the software or provide it to others only if you do so free of charge for
  non-commercial purposes."
- Notices: "You must ensure that anyone who gets a copy of any part of the
  software from you also gets a copy of these terms. If you modify the
  software, you must include in any modified copies of the software a
  prominent notice stating that you have modified the software."
- "These terms do not imply any licenses other than those expressly granted
  in these terms."
- Termination: "If you use the software in violation of these terms, such use
  is not licensed, and your license will automatically terminate." A license
  is reinstated if the violation stops within 30 days of the licensor's
  notice.

What the text does and does not contain, as text:

- The words "host", "hosted", "service" and "network" do not appear in it.
  The grant includes "make available".
- The permitted purposes it names are "your own internal business purposes",
  "non-commercial" use and "personal use".
- Providing the software "to others" is named, with the condition "free of
  charge for non-commercial purposes".
- [LICENSING.md](../../LICENSING.md) reads selling access to Looptender as a
  hosted service as needing a separate commercial agreement, and says it
  "does not add restrictions to or replace the license text".
- [LICENSING.md](../../LICENSING.md#future-versions) also records that "A
  version that has already been published keeps the terms it was published
  under for anyone who received it": publishing `looptender-cloud` under the
  Sustainable Use License could not later be taken back for that version.

### Hosted footprint for the prototype

Two providers, both on free plans, no payment method on either. Facts read
from each provider's own pages on 2026-12-13; dates are those the pages show.

**Database: Neon Free (recommended).** From neon.com/pricing (updated
2026-12-08) and neon.com/docs/introduction/plans (updated 2026-12-11):

| Fact | Quoted |
| --- | --- |
| Card | "The Free plan is permanent (not a trial); no credit card required." |
| Compute | "100 CU-hours/project" a month, autoscaling "Up to 2 CU (8 GB RAM)" |
| Idle | Scale to zero after "5 min inactivity; cannot disable" |
| Storage | "1 GB/project, 20 GB account total" |
| Transfer | "5 GB per project included" a month |
| Restore history | "6 hours (1 GB limit)"; 1 manual snapshot |
| At the limit | "When a Free plan project exceeds its 5 GB monthly public network transfer quota, its compute is suspended and HTTP requests return `HTTP 402`"; compute also suspends at 100 CU-hours until the next period; storage over the limit blocks writes; data is not deleted |
| Regions | AWS only for new projects: us-east-1, us-east-2, us-west-2, eu-central-1, eu-west-2, ap-southeast-1, ap-southeast-2, sa-east-1; "You can no longer create new projects in Azure regions." (docs/introduction/regions, updated 2026-11-21) |
| Encryption | "Neon requires that all connections use SSL/TLS encryption"; "All customer and sensitive data is encrypted using AES-256 encryption at rest." (docs/security/security-overview, updated 2026-12-11) |
| Postgres | "Neon currently supports Postgres 14, 15, 16, 17, 18, and 19. Postgres 18 is the default version for new projects."; no `superuser` login (a `neon_superuser` role instead), only Neon-supported extensions, no tablespaces (version policy updated 2026-12-09, compatibility updated 2026-12-04) |

**API and online Studio: Cloudflare Workers Free (recommended), Vercel Hobby
the alternative.** The owner already uses Vercel, so Vercel was the first
candidate. Its Terms of Service (updated 2026-10-19), section 4 "Hobby Plan",
say: "You shall only use the Services under a Hobby plan for your personal or
non-commercial use." Section 2 of the same terms speaks of "your internal
business or personal purposes"; the two were not reconciled, and the terms
read define neither word. This is the prototype of a service meant to carry
paid tiers, so the recommendation does not rest on Hobby. Whether an
owner-only prototype with no revenue fits that sentence is the owner's reading
([question 3](#10-decisions)); a public preview could not run on
Hobby by those words.

Cloudflare Workers Free, from developers.cloudflare.com (pricing page modified
2026-12-08, limits page 2026-11-25):

| Fact | Quoted |
| --- | --- |
| Included | "100,000 per day" requests, resetting "at midnight UTC"; "10 milliseconds of CPU time per invocation" |
| At the limit | "When a Worker exceeds this limit, Cloudflare returns **Error 1027**."; CPU overruns return "Worker exceeded resource limits" |
| Paid plan | "a minimum charge of $5 USD per month", not taken |
| Commercial use | No restriction found on the pricing or limits pages; Cloudflare's terms were not fetched, so this is unverified |
| Region | Workers run at Cloudflare's edge, near the sender; data rests only in the database's one region |

Vercel Hobby, the alternative, from vercel.com/docs/plans/hobby (updated
2026-11-12), vercel.com/pricing (no date shown) and the fair use guidelines
(updated 2026-11-12):

| Fact | Quoted |
| --- | --- |
| Included | Function invocations "First 1,000,000"; Active CPU "4 CPU-hrs"; Fast Data Transfer "First 100 GB"; CDN requests "First 1,000,000" |
| At the limit | "If you have a free Hobby account, you are limited to the usage caps and cannot purchase additional usage."; "Vercel can pause a Hobby team that exceeds its included usage limits."; "a paused Hobby team doesn't resume on its own when that period ends." |
| Other limits | Functions "300s (5 minutes) default and max"; runtime logs kept "1 hour" |
| Commercial use | "You shall only use the Services under a Hobby plan for your personal or non-commercial use." (Terms of Service §4, updated 2026-10-19) |
| Default function region | Not found on the pages read |

**What happens at a limit.** Nothing bills: neither provider has a payment
method, and both stop rather than charge. When the database suspends, the API
answers `503` with a retry-after; the client keeps its last payload, backs
off to the next midnight UTC and says "online Studio paused by its host
until …" (in the prototype, in `looptender cloud status`). Over the Workers
daily request limit, requests get Error 1027 until midnight UTC; that page is
not JSON, so the client counts it as a failed push and tries again every 5
minutes. On the Vercel alternative
a paused Hobby team does not resume by itself and needs a person, which goes
in the runbook. Local Looptender is unaffected in every case.

**What would exceed free.** The binding limit is Neon compute hours, not
storage. A project scales to zero after 5 minutes idle, so compute runs while
any device has pushed in the last 5 minutes. At the smallest compute size
(assumed 0.25 CU; the pages read give only the maximum, so this is to be
confirmed), always-on compute is about 0.25 × 730 = 182 CU-hours a month,
above the 100 included. So the push cadence above (on change, at most every 5
minutes, plus an hourly heartbeat) and a cap on devices keep compute idle most
of the hour. With the owner's own three devices the estimate is well inside;
with a few dozen active devices pushing at different times, compute would be
awake most of the day and the month's hours would run out. On requests, the worst-case push rate (one every 5 minutes plus hourly
heartbeats) is about 310 a day per device, so Workers' 100,000 a day allows
about 300 devices before page views, and Vercel Hobby's "First 1,000,000"
invocations a month about 100 (some 9,400 a month each). Compute hours run out
long before either. Storage is not close: a snapshot is under 32 KiB,
so 1 GB holds tens of thousands of devices.

**Prototype caps, enforced by the service:** an allow-list of GitHub logins
(the owner and fictional test accounts), 3 devices per account, 1 push per
5 minutes per device with a hard refusal above it, 32 KiB per payload.

**Moving off.** Plain Postgres through a standard driver and standard SQL; no
Neon branching, Data API, Auth or Functions in the application. `pg_dump` and
a connection string move it to any Postgres. The API is a plain HTTP handler over standard
`Request` and `Response` objects, with no platform bindings (no Workers KV,
Durable Objects or D1), so it can move to Node, Deno or a container; the
online Studio is server-rendered pages from the same handler. On Workers the
service is TypeScript, and the contract with the Go client is the public JSON
schema, not shared code. Nothing depends on a provider's
proprietary storage or queue.

**One alternative each.**

- Database: **Supabase Free**: "500 MB database size per project included",
  "5 GB included" egress, "Free projects are paused after 1 week of
  inactivity", "Limit of 2 active projects", automatic backups and PITR "Not
  included" (supabase.com/pricing, no date shown). Its pages did not say what
  happens at the egress limit. Neon is preferred for scale to zero without a
  weekly pause and for its restore window.
- API: **Vercel Hobby**, as tabled above, if the owner reads its terms as
  covering an owner-only prototype. Its Go runtime would let the service share
  the client's Go protocol types; a monthly pause that needs a person to lift
  is harsher than Workers' daily reset.

**What changes at scale.** A paid database plan with a longer restore window
and backups we test; the API on a paid plan or a container host with a spend
cap; a second region only if the privacy policy and users need it; a status
page; per-account rate limits tuned from measured use. Each needs the owner's
word on spending; nothing in this design adds a payment method.

### Production beyond the prototype

The prototype is the owner's and fictional test accounts only. Before anyone
else signs in:

- **A privacy policy and terms of service**, published, naming the data in
  [section 3](#3-what-leaves-the-machine), the providers and their regions,
  the retention, the restore window and how to delete.
- **Data deletion** working end to end, including the restore-history window,
  and a documented way to ask for it without signing in.
- **Backups** of the account and device tables, restored once on a schedule.
  State needs none: devices push it again.
- **Abuse limits:** sign-up rate limits, per-account device and push caps,
  payload validation that refuses unknown fields, and closing accounts that
  send anything else.
- **Incident handling:** a security contact (the existing
  [SECURITY.md](../../SECURITY.md)), a runbook for revoking all device tokens
  at once, rotating the service's signing keys, and notifying affected
  accounts by the contact address they gave; a public incident note for any
  breach.
- **A status line** in local Studio when the service is down, so a person
  knows the online page is stale.

## Security: the hosted service is the main attack surface

The owner, 2026-12-13: "also it becomes the most vulnerable part of the whole
service". It is the one part reachable from the internet by anyone, it holds
every connected person's state in one place, and it is closed source, so
users cannot inspect it. The design therefore rests on one property that does
not depend on the service being honest: **the service can never cause an
action on a device.** Everything below either protects the data the service
holds or limits what a compromised service could do with it.

### Threat model

| Threat | Controls | What remains |
| --- | --- | --- |
| **Account takeover** (a person's GitHub account, or our sign-in flow) | GitHub OAuth with `state` and PKCE, an exact redirect URI, no scopes beyond the public profile; session cookies `__Host-`, `HttpOnly`, `Secure`, `SameSite=Strict`, 12 hours absolute and 30 minutes idle; a fresh GitHub sign-in to delete the account; the prototype's allow-list of logins; the online Studio lists every enrolled device with its platform and last push (a list in local Studio is planned, not built) | Whoever holds the GitHub account sees that account's masked state and can revoke devices or delete the account. They can also approve a device code, so a script run with that account's approval can enroll as a device and push state into it, up to the device cap; the review page's match code, network and country make an unexpected request visible, but do not stop an approval. They cannot act on any device, change what an existing device sends, or read memory content. |
| **A stolen device token** | The token is 256 random bits in the OS keychain; the service stores only its hash. Each push is also signed by a per-device Ed25519 key created at connect, so a copied token alone cannot push. In the prototype the key is stored as an exportable seed in the same keychain item (or file) as the token, so copying that item copies both. The token can write only its own device's snapshot and read nothing. Revocation from the online Studio or locally; last push time and build shown per device | Malware running as the person on that device can do whatever the device can: push false state for that device. It gains nothing on other devices or accounts. |
| **A malicious or compromised service** | It holds only the allow-listed, masked-by-default fields; memory is sealed to devices and unreadable to it; the client refuses everything in [the list below](#what-the-client-refuses-from-the-service) | It can read the state it holds, show false state in the online Studio, serve an altered online Studio page, or stop working. It cannot act on a device, widen what a device sends, or read memory. |
| **Cross-account reads** | Every query takes the account from the session, never from a request parameter; Postgres row-level security on every table as a second layer (standard Postgres, no provider feature); a test that revoking another account's device returns the same 404 as a missing one, and a test per table that row-level security holds across accounts | A bug in both layers at once. |
| **Replay** | Every push carries a per-device sequence number and time, both inside the device signature; the service refuses a sequence not above the last and a time more than 5 minutes off; OAuth `state` and device-flow codes are single use and expire in 10 minutes | A push held back and sent within the 5 minutes, before a newer one, is refused by the sequence check once the newer one lands. |
| **Enumeration** | Random identifiers (version 4 UUIDs, 122 random bits) for accounts and devices, and keyed 128-bit references for loops; the same response for "not found" and "not yours"; no public profile or listing pages; the sign-in allow-list answers the same way for every login; rate limits on sign-in and on the device flow | Timing differences, kept small by doing the same work on both paths. |
| **Supply chain of the service** | Few runtime dependencies (a Postgres driver and little else), a committed lockfile, pinned versions, `npm audit` and registry signature checks in CI (GitHub dependency review needs a paid plan on a private repository); deploys only from the default branch through the hosting provider's integration after a reviewed merge (an owner step, not set up); hardware-key 2FA on the GitHub, Cloudflare and Neon accounts; secrets only in the providers' secret stores, rotated by a runbook; no third-party scripts in the online Studio and a strict Content Security Policy | A compromised provider or a compromised maintainer account. Both are limited by the client's refusals: the worst case is the data the service holds, not the devices. |
| **Abuse of the free tiers** | The prototype's allow-list; per-device push rate and 32 KiB payload cap; per-account device cap; sign-in and device starts limited per network (IPv4 address, IPv6 `/64`, `/56` and `/48`) with no service-wide ceiling one network can fill, and a sign-in start that stores nothing; free plans that stop rather than bill, so abuse costs an outage, never money; a notice to the owner when a limit is near (not built) | A flood spread over many networks can still use up the Workers daily request limit and take the service down until it resets. Accepted for the prototype; local Looptender is unaffected. |

Also in scope: no payload or token is written to any log; the service's own
secrets (database connection string, OAuth client secret, session signing key)
each have a rotation runbook; a "revoke every device token" switch exists for
a breach.

### What the client refuses from the service

The client is public, so these refusals can be read and tested by anyone.

- **No inbound path.** The client only makes outbound HTTPS requests; nothing
  on the device listens for the service.
- **A fixed, tiny response.** A push response may carry only: accepted or not,
  a retry-after time (clamped to between 5 minutes and 24 hours), and a
  revoked flag. Unknown fields are ignored and noted locally; a response over
  4 KiB, a redirect or a non-JSON body is treated as a failed push.
- **Revocation only restricts.** The revoked flag turns sending off and deletes
  the local token. Nothing from the service turns anything on.
- **Nothing configurable from the service.** The base URL, the field list, the
  masking level come only from the local `cloud.json`, the cadence floor from
  constants in the client,
  and the public schema, changed only on the device. A person's commands
  change them, and an agent or another process running as the person can edit
  the file; an edit that breaks its seal turns sending off and is treated as
  masking counts, the most masked level, until a person turns sending on again with the presence
  check. The service cannot
  widen the field list, lower the masking, raise the push rate, enable a
  feature or download code or configuration.
- **No path to supervision.** The client package has no code path to loops,
  holds, routes, accounts, prompts, Cortex or the control record; it reads the
  default snapshot and writes only its own files (`cloud.json`, its status
  file, the last payload and its secrets). A test checks the
  package's imports.
- **Tested against a hostile service.** A fixture service that answers with
  every kind of instruction, oversize bodies, redirects and malformed JSON
  leaves the device's state unchanged apart from the last-push status and,
  for a revocation, sending turned off.

### Independent review before any deployment

Nothing is deployed at a public address, with real data or for the owner
alone, before an independent security review of the prototype: the threat
model above, the service's code and configuration, the client's refusals, and
the providers' account settings. Independent means a reviewer who did not
write or brief the code. Every finding is fixed, or accepted by the owner in
writing, before the deploy. The review is repeated before the public preview,
by a separate lane that took no part in the build; no outside reviewer is
needed (owner, 2026-12-13: "no outside seurity review needed").

## 8. Measuring use

An opt-in account lets the project count, from what the person already chose
to send:

- accounts created and deleted;
- devices enrolled, revoked, and active (pushed in the last 7 and 30 days);
- per active device: the build and OS family, and the loop and lane counts in
  the summary;
- online Studio sign-ins per account per week.

Nothing beyond it: no page analytics or third-party scripts on the online
Studio, no event stream from local use, no counting of installs without an
account, nothing read from the masked names. Aggregates published, if ever,
are counts only. The roadmap non-goal "Telemetry" stays true for Looptender
itself; when the preview ships it is reworded to "Telemetry from local use;
the optional hosted service counts only what a connected device sends."

## 9. Versions

| Slice | Placement | Why |
| --- | --- | --- |
| This design | During 0.6 | Agreed: the owner kicked it off. |
| The prototype | May start the day the owner approves, in parallel, for the owner only; client code unreleased behind an off-by-default setting | It is in a separate repository, needs no local behaviour change while off, and the 0.6 journey does not depend on it. It answers the question that matters before any promise: does a read-only page of your own loops get used? |
| Memory in a folder synced by the person's own tool, git included | 0.7 | No rule change, no account, no service. 0.7 is about platforms and every agent; this is docs, conflict tolerance and tests. |
| Looptender committing sealed memory to a repository set aside for it | Target 0.8 | The rule allows it since 2026-12-13; the sealing and conflict rules are part of what 0.8 freezes. |
| Field list, protocol, account boundary and the AGENTS.md sentence | Settled before v0.8.0 freezes boundaries | Agreed with the coordinator's starting point: a field list that leaves the machine is exactly the kind of promise 0.8 freezes. |
| Free account and read-only online Studio, public preview | After v0.8.0 ships, versioned as a service apart from local releases | Argued against "around 0.8": the preview should ride the frozen field list, not be frozen in the same release that freezes it. It also needs the privacy policy, terms and deletion first. |
| Controls from the online Studio | Not placed; separate owner decision | Needs the relay, a pinned client and the owner lifting the phone-and-board hold by name. |
| Pro (hosted memory sync, higher caps) and Team | After 1.0 | Agreed: paid promises on top of an alpha local core would be promises about moving ground. |

**What would pull anything earlier:**

- The preview before 0.8: the field list and protocol frozen early by the
  owner's decision, the privacy policy and terms published, and the prototype
  run for a month inside free limits.
- Repository memory sync with sealing in 0.7: the owner rewording the rule now.
- Pro before 1.0: the owner deciding paid alpha is acceptable, plus a
  restore-tested backup and a provider plan with a spend cap.

**Proposed roadmap change** (in this pull request): a new section, "Accounts
and online Studio (proposed)", listing the slices above as unchecked items
marked proposed, and the 0.8 row of "Versions up to 1.0" drawing also on "the
cloud field list, protocol and account boundary". Nothing is checked off.

## The prototype: the first slice

Precise enough to start the day it is approved.

**In:**

1. GitHub sign-in on the online Studio, allow-listed logins only.
2. Devices connected by a person (up to three per account):
   `looptender cloud connect` (the end-of-setup offer and local Studio are
   not built; see [first run](#first-run)), device flow, payload preview,
   presence check (macOS only, as grants are today).
3. Loop and lane state pushed per the [field list](#sent-prototype), masked by
   default, on change at most every 5 minutes plus an hourly heartbeat, when a
   person runs `looptender cloud push` or `run`.
4. A read-only online Studio page for the account: devices, last seen,
   summary, loops, lanes.
5. Delete my data: disconnect a device, revoke it online, delete the account.
6. `looptender cloud preview` and `looptender cloud last-payload`.

**Client side** in `looptender/looptender`: a new `cloud.json` (own version
field, `0600`, separate from `state.json`, ignored by older builds) with
`enabled: false` by default; the payload builder as a pure function from the
default snapshot with table tests; the device token in the keychain; no change
to supervision, decisions or `state.json`. Off means no push: the one network
call after it is the single off note `looptender cloud off` sends.

**Service side** in `looptender/looptender-cloud`: the API, the schema, the
page, the caps; one CI job within the free allowance.

**Accepted when:** with the setting off, no request leaves the machine
(tested); the payload builder never emits a field outside the schema
(fixture of a fully populated fictional snapshot, including notes,
identifiers and paths, shows none of them in the output); a connect without
the presence check is refused; an agent or supervised session cannot connect;
revocation and account deletion stop the next push and turn sending off; the
service refuses unknown fields, oversize payloads and pushes above the rate;
at a simulated database suspension the client backs off and says so (in the
prototype, in `looptender cloud status`); the owner signs in on a real phone and sees one real device's masked
loops. Until that last step, live acceptance is recorded as open.

No prompt is added to install or `init`; the [first-run offer](#first-run)
was superseded by the owner's decision of 2026-12-13.

**Deliberately left out:** memory sync of any kind, Teams and organisations,
any remote control or answer, billing and plans, account usage readings,
history of states, Linux and Windows connect (no presence helper yet), email,
a status page, a second region.

**Before it is deployed:** the independent security review in [the
security section](#security-the-hosted-service-is-the-main-attack-surface),
with every finding fixed or accepted by the owner in writing. Building and
testing against local fixtures can start at once; nothing is reachable at a
public address, even for the owner alone, before that review.

**Production would add:** everything in [production beyond the
prototype](#production-beyond-the-prototype).

### Where the built prototype differs

The prototype is built in looptender#1124 and looptender-cloud#1, tested
locally, and not deployed. Where it differs from the sections above:

- **Commands, not local Studio.** Connecting, `on`, `off`, masking, status,
  preview and the last payload are `looptender cloud` commands. Local Studio
  has no Online Studio settings yet, and there is no offer at install or
  `init`.
- **Nothing pushes on its own.** A person runs `looptender cloud push` or
  `run`; no service, daemon or check starts them.
- **Up to three devices per account**, each connected by a person.
- **Fields.** `model` is sent only at names. Lanes carry `number`, `state`
  and `title` (an ordinal unless names are on).
- **A sign-in start stores nothing.** The OAuth state, the PKCE verifier and
  the intent live in a short-lived signed cookie. Sign-ins are counted at the
  callback once the cookie checks out, and device starts when they arrive,
  per IPv4 address and per IPv6 `/64`, `/56` and `/48`, with no service-wide
  ceiling.
- **Addresses.** A keyed hash of the address's network is stored for at most
  about two days ([section 3](#3-what-leaves-the-machine)).
- **Not built:** recording whether a connection was guarded by presence, a
  device list in local Studio, the tailnet link, the notice when a free limit
  is near, the contact address, and a signing key that needs presence to
  read.

## 10. Decisions

Asked most consequential first. The owner, 2026-12-13, on this page at
`a72e2b63`: "Agtreee with all". Questions 1 to 5 and 7 to 10 are decided as
recommended; question 11 is decided as closed; question 6 was settled by the AGENTS.md wording approved the same day.


1. **Decided, as recommended.** **May a device send loop state to our hosted service at all, under the
   AGENTS.md sentence in [section 2](#what-a-looptender-account-is)?**
   Recommended: yes, opt-in per device, person-only with the presence check,
   allow-listed fields, off by default.
2. **Decided, as recommended.** **Is the online Studio read-only until the relay and a pinned client
   exist?** Recommended: yes. Remote controls keep using your tailnet Studio;
   answering from any hosted page stays held until you lift it for that
   surface by name.
3. **Decided, as recommended: Neon Free and Cloudflare Workers Free.**
   **Does the prototype start now, in parallel, for you only, and on which
   host?** Recommended: yes, on Neon Free and Cloudflare Workers Free, no
   payment method, with the caps above. Vercel's terms limit Hobby to
   "personal or non-commercial use"; if you read an owner-only prototype as
   inside that, Vercel Hobby is the alternative. Waiting until after 0.6 ships
   is the other alternative.
4. **Decided, as recommended.** **Default masking: ordinal names ("Loop 3") with real names opt-in per
   device?** Recommended: yes.
5. **Decided, as recommended.** **Memory leaves the machine only end-to-end encrypted, and the first way is
   a repository you own, with no account?** Recommended: yes; 0.7 tolerates a
   folder you sync yourself, and sealed sync by Looptender follows in 0.8.
6. **Decided: reworded.** **Reword "never commits to repositories" to allow
   a repository Looptender writes only its own files to?** The owner
   questioned the rule itself ("why do we need the never commits to
   repositors line at all seems stupid to lock ourselves in") and approved
   this wording on 2026-12-13, now in AGENTS.md, the README, architecture and
   devices: "Looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in. It may write its own files (memory and records) to a repository a person has set aside for that purpose."
7. **Decided, as recommended.** **GitHub sign-in, storing only the GitHub ID and login, contact email
   optional?** Recommended: yes.
8. **Decided, as recommended.** **Public preview after v0.8.0, not with it?** Recommended: after, so it
   rides the frozen field list; the service is versioned apart from local
   releases.
9. **Decided, as recommended.** **Tiers as tabled, with the pledge sentence added to LICENSING.md when the
   preview ships?** Recommended: yes; prices to be decided later.
10. **Decided, as recommended.** **Team organisations of our own, invited by GitHub login, rather than
    mirroring GitHub organisations?** Recommended: ours. Not needed before
    1.0.
11. **Decided: closed.** **At launch, is `looptender-cloud` closed or
    source-available?** Owner: "i think the cloud will be hte paid platform so
    closed", "also it becomes the most vulnerable part of the whole service".

## Not verified

- The prototype ran only locally, against an in-memory Postgres; nothing ran
  on Cloudflare or Neon. Push rates, payload sizes and compute estimates
  are arithmetic from the quoted limits, not measurements.
- Neon's smallest compute size on Free was not found on the pages read; the
  0.25 CU figure is an assumption to confirm.
- Cloudflare's terms were not fetched; "no commercial restriction" means
  none was found on its pricing and limits pages. Vercel's default function
  region on Hobby was not found. Connecting to Neon from a Worker (Neon's
  serverless driver or a TCP socket) was not tried.
- Provider pages change; every figure is as of 2026-12-13 and is read again
  before the prototype starts.
- The presence helper is macOS only and not in the release archives; connect elsewhere waits
  for it.
- Whether a Cortex project folder that is itself a git checkout passes
  Cortex's outside-a-checkout checks was not tested; the 0.7 slice must.
