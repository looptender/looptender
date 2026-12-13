# An end-to-end encrypted relay (design)

Status: **proposed, for the owner's decision.** Nothing here is built and
nothing here changes a rule. It turns the five-bullet sketch in
[remote access, slice 1](remote.md#later-design-only-an-end-to-end-encrypted-relay)
into a design that can be decided slice by slice. It builds on
[accounts and an online Studio](accounts-and-online-studio.md) (decided
2026-12-13), [Studio from your phone](../studio-remote.md) (the tailnet and
passkey path that exists) and [loops across devices](../devices.md) (the relay
role, rules 1 to 9).

## Where this comes from

The owner, 2026-12-13, about the online Studio: "seems like we need encrypted
relay or alot of things? why not?" Controls, approvals from anywhere and any
chat in the online Studio all wait on it.

The owner, 2026-12-14, on Teams: "yea it should be for teams. ofr sure" and
"everyones projects everyones memory". [The Team case](#8-the-team-case)
answers what that needs from the relay and what it does not.

## Summary

- **The question is not the pipe, it is the page.** Carrying sealed frames
  between a phone and a device through a service that cannot read them is
  well understood and small. The hard part is that a page served by the same
  service could show one review and sign another. Everything that acts needs
  a client whose code the relay service cannot change.
- **Recommended shape:** the device keeps one outbound connection to the
  relay; a person pairs a phone or browser with the device locally, with the
  presence check, by QR code; the two run a Noise handshake the relay cannot
  read; every person-only action carries a fresh, user-verified passkey
  assertion over the review digest that the device checks itself, exactly as
  the tailnet path does. The client that acts is a static bundle built from
  the public repository and served from an origin the relay service does not
  control; the online Studio page on the service's own origin stays
  read-only and never holds a relay key.
- **On free plans** this fits on Cloudflare Durable Objects with WebSocket
  hibernation, without touching the database. Polling does not fit: it either
  runs out of daily requests at about a dozen devices or keeps the database
  awake past its monthly compute.
- **Slices, smallest first:** a fixture-only spike; pause and stop; resume
  with a passkey; handoff approvals; answering a waiting loop and the chat
  surface last, each only after the owner lifts its hold by name. No slice
  lets one Team member act on another member's device.
- **Placement, recommended:** decide the design now; fixture-only work may
  start in parallel; nothing deployed or installed before v0.6.0's journey is
  live-verified, the tailnet path's own phone acceptance has passed, and the
  independent security review the accounts design requires.

## 1. What the relay unlocks

"Relay" below is the hosted relay: the relay role of
[loops across devices](../devices.md#the-relay), run by the hosted service
instead of a device the person enrolled. The protocol is the same, so a
person could run their own ([decision 11](#11-decisions)).

| Feature | Needs the relay | Also needs | Held today by |
| --- | --- | --- | --- |
| Pause and stop a loop from anywhere, without a tailnet | Yes | A client paired on the device; the client off the service's origin (decided order: "read-only until the relay and a pinned client exist, then pause and stop") | Accounts decision 2 |
| Live detail beyond the field list (hold question text, a review, lane progress) | Yes | Paired client; text stays sealed end to end | Field list: such text is never pushed |
| Resume a held loop | Yes | Paired client off the service's origin; fresh user-verified passkey assertion over the review digest | Accounts decision 2 |
| Approve or reject a handoff request | Yes | As resume | Same |
| Grants (enroll, advance, re-enroll) | No: refused from any remote device | A later owner decision for remote grants at all | Remote decision 6 |
| Answer a waiting loop (`looptender reply` from away) | Yes | As resume, plus the owner lifting the phone-and-board hold for the relay client by name | [Studio reply](studio-reply.md): phone and board held |
| Read, approve, reply chat surface | Yes | Everything above; the [Work chat surface](studio-work-chat-surface.md) built locally first; transcript text sealed; the owner lifting its hold by name. Answering an agent's own permission prompt stays out (roadmap non-goal) | Same, plus the roadmap non-goal |
| Team actions on another member's loop | Would | Not recommended at all ([section 8](#8-the-team-case)) | Accounts: Team view is read-only |
| Read-only online Studio of your own devices | **No** | The push path that exists (AC1) | — |
| Team shared view of members' loops | **No** | Push path, per-loop sharing; sealing to team keys if chosen | — |
| Memory across your devices or a Team | **No** | Sealed memory sync (repository or hosted) | — |
| Notifications that something needs you | **No** | Existing channels (BB push, the Grok bot) | — |
| Ask from away | Not proposed | Ask stays off remotely | Remote decision 6 |

## 2. Protocol

### Parties and keys

| Party | Holds | Never holds |
| --- | --- | --- |
| Device (runs loops) | A relay static X25519 key pair, created at relay enable with the presence check, private half in the OS keychain; the list of paired clients (static public key, passkey credential, name, allowances); its existing push signing key | Any client private key; any passkey private key |
| Client (phone or browser) | Its own static X25519 key pair, created on the client at pairing, non-extractable where the platform allows; the device's static public key, pinned at pairing; a passkey for the client's relying party | The device's private key |
| Relay (hosted service) | Device and client routing identifiers; a hash of each device's connect token; the device's push public key to authenticate the connection; nothing else | Any static or session key; any plaintext frame |

### Pairing (local, once per client)

1. In a local person session, the person chooses **Pair a client for the
   relay** (or `looptender studio relay pair --name "Example phone"`). Refused
   from an agent, a BB thread or a supervised session (the existing markers,
   cooperative), and refused on any remote path.
2. The device shows a QR code and a link to the client origin with a
   fragment: relay address, device routing ID, the device's static public
   key, and a 128-bit single-use secret valid for five minutes. The fragment
   is never sent over the network.
3. The client creates its static key pair and runs `Noise_IKpsk2_25519_ChaChaPoly_SHA256`
   with the single-use secret as the pre-shared key, through the relay. The
   relay sees ciphertext only; without the secret it cannot complete the
   handshake as either side.
4. Inside that channel the client creates a passkey (user verification
   required, attestation `none`) for the client origin's relying party and
   sends the public key credential.
5. The device shows the client's name, a six-character comparison code
   derived from the handshake hash, and the client shows the same code. The
   person checks they match and confirms with the local presence check, as
   tailnet pairing does. Only then does the device record the client.

A client cannot pair itself from the remote side, the relay cannot pair
anything, and a Looptender account grants no pairing: the device's own list
is the only authority.

### Sessions

- **Device side:** the person starts the connection (`looptender studio relay
  serve`, as `studio remote serve` today; no service, daemon or check starts
  it). It opens one outbound WebSocket over TLS to the relay, authenticated by
  a signature from its push key over a fresh relay nonce. Nothing on the
  device listens.
- **Client side:** the client connects outbound to the relay and names the
  device routing ID. The relay pairs the two sockets and forwards frames.
- **Handshake:** `Noise_IK` each time: the client knows the device's static
  key; the device checks the client's static key against its paired list and
  refuses any other. Fresh ephemeral keys per session give forward secrecy.
- **Frames:** Noise transport messages, padded to fixed sizes (1, 4 or
  16 KiB) so size says less about content. Every application message carries
  a message ID, the loop reference, the action, issue time and expiry.

### Replay, ordering and expiry

- **Within a session:** Noise transport nonces are implicit and strictly
  increasing. A dropped, repeated, reordered or altered frame fails to
  decrypt; the device closes the session and the client reconnects with a
  new handshake. The relay can break a session; it cannot reorder one.
- **Across sessions:** a frame recorded in one session cannot be opened in
  another, because the keys are new.
- **Actions:** every action has an expiry (two minutes for a person-only
  action, ten for pause and stop) and a message ID the device remembers until
  the expiry, so a client resending after a reconnect does not act twice.
  The device answers with an acknowledgement and the outcome; until then the
  client shows "sent, not confirmed", as the devices design requires.
- **Person-only actions** add the tailnet path's two-step `prepare` and
  `confirm` (below), whose challenge is single use.

### Passkey checks end to end

The same check as [remote sessions](remote.md#sessions), moved inside the
sealed channel:

1. `prepare` (sealed) returns the review as today and a 32-byte challenge the
   device generated, bound to: the review digest, the loop, the action, the
   client's static public key and this session's handshake hash. Valid for
   two minutes.
2. The client shows the review and asks its passkey for a user-verified
   assertion over that challenge.
3. `confirm` (sealed) carries the assertion. The device checks the relying
   party ID hash and the origin in `clientDataJSON` against the pinned client
   origin, the user-verified flag, the credential against the one registered
   for this client at pairing, the signature counter where non-zero, that the
   challenge is open and bound to this session, and that the review is
   unchanged. It applies the change once and discards the challenge whatever
   the outcome.

Binding the challenge to the session's handshake hash means an assertion is
worthless in any other session, including one a compromised relay or an
agent on the device might have set up.

### What the relay service can and cannot do

| Can | Cannot |
| --- | --- |
| Drop, delay or refuse any frame or connection; go offline | Read any frame, review, question or answer |
| Break a session (the device closes it on any bad frame) | Forge, alter, reorder or replay a frame so that the device acts |
| See which device and which client talk, when, from which address, and padded sizes | Pair a client, add a passkey or widen a client's allowances |
| Infer that an action happened from timing | Produce a passkey assertion for the client origin |
| Serve a false online Studio page on its own origin, which holds no relay key | Change the code of the client that acts, if that client is not served by it ([section 3](#3-the-pinned-client-problem)) |

Because the relay can drop, every local stop, bound and hold keeps working
without it, and a remote stop is shown as unconfirmed until acknowledged.

## 3. The pinned-client problem

A passkey ceremony signs a challenge; the authenticator never shows the
person what the challenge means. The page shows the review. If the page comes
from the relay service, a compromised service can show "resume Loop 3" and
send `prepare` for "approve handoff on Loop 5", then forward the assertion,
which the device will accept, because it is a valid assertion over a challenge
the device issued to a paired client. The same page also holds the client's
relay key, so it can read everything the channel carries. End-to-end
encryption then protects against a leaked database and a network attacker,
not against whoever controls the code. This is the limit the
[accounts design](accounts-and-online-studio.md#encryption) already records
for state.

| Option | What it protects | Cost | Verdict |
| --- | --- | --- | --- |
| **Installed native app** (code signed, store-reviewed updates) | Code the relay service cannot change; platform keystore; passkeys via associated domains | Two app builds; the Apple developer programme has a yearly fee, against "the owner pays for nothing"; the roadmap lists "a native mobile app" as a non-goal | Strongest; not now |
| **Home-screen web app with a pinned hash** | Nothing real: the browser refetches the service worker from the origin and the origin can replace it; no browser lets a page pin its own code | None | Not a pin; reject |
| **Browser extension** | Store-signed code the relay service cannot change | Desktop browsers only in practice; on iOS an extension needs an app anyway | Useful on desktop only |
| **Device-side confirmation** | Everything: the person confirms at the device | Defeats "from anywhere" | Keeps today's local path; not a relay feature |
| **Restrict-only without a pin** | Bounds the damage: a compromised page can pause and stop, not resume, approve or answer | Pause and stop from a page the service controls means the service can cause an action on a device | A fallback, not recommended as the first slice |
| **Separate-origin static client** (recommended) | A bundle built by CI from the public repository and served from an origin the relay service's code, database and hosting account cannot write, for example GitHub Pages for the public repository; the device pins that origin as the passkey relying party, so even a page on the service's origin cannot obtain an assertion the device accepts | Free; two origins (the online Studio for reading, the client for acting); trust moves to the public repository's review and GitHub's hosting, which is not a pin against whoever can publish the client | Recommended first client |
| **Second channel for the digest** | The device also sends a short digest code of the review to the person's existing notifier (BB push or the Grok bot); the person checks it matches before confirming | No new infrastructure; one more thing to compare | Optional extra for person-only actions |

**Recommendation.** The client that acts is the separate-origin static
client, with its build digest published in each release and shown in local
Studio's list of paired clients. The online Studio page on the service's own
origin stays read-only, holds no relay key and links to the client. All
actions, pause and stop included, go only through the separate client, which
keeps the decided order (a pinned client before any control) without a native
app. An installed app is a later decision that also reverses a roadmap
non-goal.

What this does not claim: if the public repository's deploy or GitHub's
hosting is compromised, the client can lie. That is the same trust a person
places in the release binary they run, and it is separate from the closed,
internet-facing service, which the owner called "the most vulnerable part of
the whole service".

## 4. Threat model

| Threat | What stops it | What remains |
| --- | --- | --- |
| **Compromised relay service** (code, database or hosting account) | No keys; sealed frames; pairing only on the device; passkey relying party pinned to the client origin, which the service cannot serve | Drop, delay, observe metadata, deny service, show a false read-only page |
| **Compromised Looptender account** (the person's GitHub sign-in) | An account grants no pairing and holds no client key; the client key lives only in the person's paired client | Read the push-path state the online Studio already shows; revoke the person's devices from the service (restricts only) |
| **Stolen online Studio session cookie** | It opens nothing on the relay: a channel needs a paired client's private key | As above |
| **Stolen or unlocked paired phone** | Person-only actions need the passkey's user verification; revoke the client from local Studio, another paired client or the terminal (revoke never prompts) | Pause and stop until revoked, as the tailnet path allows a session |
| **Malicious Team member** (or Team owner) | Team membership grants nothing on a device; a device accepts only clients paired on it; a member's client paired to their own device cannot complete a handshake with yours | Sees what was shared with the Team, by design |
| **A compromised agent on the device**, running as the person, trying to act as the person through the relay | It can read the device's relay key and connect as the device, but it cannot complete `Noise_IK` as a paired client (no client private key), so it gets no challenge from the core; if it impersonates the device to the person's client and shows a fake review, any assertion it collects is bound to its own session's handshake hash and to a challenge the core never issued, and the core refuses it; pairing a client of its own needs the local presence check | It can show the person false state over the relay, as it could locally; it can break the relay session; it can act on the device in every way it already could without the relay, but not approve in the person's place |
| **Replay** | Session keys, nonces, single-use challenges, message IDs and expiry | A delayed pause arrives late or not at all; the client shows it unconfirmed |
| **Network attacker** | TLS to the relay, then Noise inside | None beyond the relay's own view |

### What happens to "the service can never cause an action on a device"

Stays true: the service, by itself, still cannot cause any action. Every
action needs a message sealed by a client a person paired on that device with
the presence check, and anything beyond pause and stop also needs that
person's user-verified passkey. What changes: the device now accepts some
actions that arrived *through* the service, so the sentence is no longer
"nothing the service sends can act" but "nothing the service originates can
act". The device keeps an inbound path only in the sense that it reads frames
on a connection it opened.

Proposed wording, for the owner, applied only when slice R1 merges (no
AGENTS.md or README edit in this pull request):

> AGENTS.md, Engineering, new bullet: "The hosted service can never cause an
> action on a device. A device acts on a message that reached it through the
> hosted relay only when the message is sealed by a client a person paired on
> that device with the presence check; anything more than pause or stop also
> needs that person's fresh, user-verified passkey assertion over the
> action's review, checked on the device. The relay can delay, drop or refuse
> such a message, and can neither read, forge nor replay one. The device only
> opens the connection, while a person runs it, and nothing on the device
> listens for the service. Team membership grants no action on another
> member's device."

> README, replacing "and nothing the service answers can act on a loop":
> "and nothing the service sends can act on a loop by itself. A pause, stop or
> approval through the relay comes sealed from a phone or browser you paired
> on the machine, and the machine checks it, including your passkey for
> anything beyond pause and stop."

Two related texts also change with R1, as proposals: the roadmap non-goal "A
hosted relay, a native mobile app, or a public tunnel by default" becomes "A
native mobile app, or a public tunnel by default; the hosted relay is opt-in
per device", and [devices rule 6](../devices.md) ("Nothing remote may clear a
hold set on the device") gains "except a resume or approval from the person's
own paired client with a fresh passkey check, as the tailnet path allows"
([decision 6](#11-decisions)).

## 5. Slices

Each slice is a separate pull request in this repository (device and client)
and in `looptender-cloud` (relay), and each starts only on the owner's word.

| Slice | Adds | Needs before it starts | Verified live when |
| --- | --- | --- | --- |
| **R0 — Fixture spike** | Protocol package (pure framing, pairing and challenge binding with table tests), client bundle, relay under the provider's local emulator; nothing reachable at a public address | This design decided | Not live: hostile-relay fixtures (drop, delay, reorder, repeat, alter, inject, cross-session replay, wrong origin, wrong client) leave the device unchanged except acknowledged actions |
| **R1 — Pause and stop** | Relay pairing, device connection, sealed live status, pause, stop, revoke, audit (`remote-audit.jsonl` with origin `studio-relay`) | R0; AC1's independent security review extended to the relay; v0.6.0 journey verified (recommended); the wording in section 4 approved | The owner, with the tailnet off and the phone on a mobile network, pauses and stops a fictional loop; the device's audit records it; the relay's own records show only sizes and times; revoking the phone ends its sessions at once |
| **R2 — Resume with a passkey** | `prepare` and `confirm` over the relay | R1 live; the tailnet path's own live phone acceptance passed, since R2 reuses its checks | One real resume of a fictional loop from the phone over the relay; one replayed, one expired and one wrong-digest assertion refused live |
| **R3 — Handoff approvals** | Approve and reject a handoff request | R2 live | One fictional handoff request approved and one rejected over the relay; grants still refused |
| **R4 — Answering a waiting loop** | `reply` from the client, delivered by the [reply rules](studio-reply.md) unchanged | R3; the owner lifting the phone-and-board hold **for the relay client** by name | One answer delivered once, quoted, to a fictional waiting loop; refused for an agent's session as today |
| **R5 — Chat surface: read, approve, reply** | The Work chat surface's read and reply over the relay, transcript text sealed | R4; the chat surface built and verified locally; the owner lifting its hold by name | A fictional loop's transcript read and one reply sent from the phone; nothing readable at the relay; permission prompts still not answerable |

No slice adds an action on another member's device.

## 6. Operating it on free plans

Provider facts read on 2026-12-14 from each provider's own pages; dates are
the pages' own.

| Fact | Value | Source |
| --- | --- | --- |
| Workers Free requests | "a daily request limit of 100,000 requests, resetting at midnight UTC"; over it, "Error 1027" (fail closed) or the Worker bypassed (fail open) | [Workers limits](https://developers.cloudflare.com/workers/platform/limits/), 2026-11-25 |
| Workers Free CPU | 10 ms per HTTP request; over it, Error 1102 | Same |
| WebSocket lifetime | "There is no hard limit on duration for HTTP-triggered Workers"; connections open at the end of a runtime update's grace period (up to 20 minutes) are disconnected | Same |
| WebSocket message size | "a size limit of 32 MiB" | [Workers WebSockets](https://developers.cloudflare.com/workers/runtime-apis/websockets/), 2026-11-18 |
| Durable Objects on Free | "Only Durable Objects with SQLite storage backend are available"; "If you exceed any one of the free tier limits, further operations on your Durable Objects may fail with an error" | [Durable Objects limits](https://developers.cloudflare.com/durable-objects/platform/limits/), 2026-11-13 |
| Durable Objects Free allowance | 100,000 requests a day (HTTP, RPC, WebSocket messages, alarms), 13,000 GB-s of duration a day, 5 million rows read and 100,000 written a day, 5 GB stored; reset 00:00 UTC | [Durable Objects pricing](https://developers.cloudflare.com/durable-objects/platform/pricing/), 2026-12-11 |
| WebSocket billing | Creating a connection is one request; "no charge for outgoing WebSocket messages, nor for incoming WebSocket protocol pings"; incoming messages billed at 20:1; `accept()` without hibernation bills duration for the whole connection; auto-responses incur no wall-clock charge | Same |
| Hibernation | "Billable Duration (GB-s) charges do not accrue during hibernation"; timers, alarms and open outbound WebSockets prevent it | [Durable Objects WebSockets](https://developers.cloudflare.com/durable-objects/best-practices/websockets/), 2026-11-18 |
| Workers KV Free writes | 1,000 a day | [Workers pricing](https://developers.cloudflare.com/workers/platform/pricing/), 2026-12-08 |
| Queues Free | 10,000 operations a day, 24-hour retention | [Queues pricing](https://developers.cloudflare.com/queues/platform/pricing/), 2026-10-30 |
| Neon Free compute | 100 CU-hours a month per project; scale to zero after 5 minutes, cannot be disabled; exhausted compute is suspended until the next period | [Neon plans](https://neon.com/docs/introduction/plans), 2026-12-11 |

### Long-lived connections (recommended)

One Durable Object per device holds the device's socket and its clients'
sockets with the Hibernation API, and pairs them. The relay does not touch
Neon: the device's push public key and connect-token hash are copied into the
object's own storage when the person enables the relay, so a connect or a
frame never wakes the database whose compute is the prototype's binding
limit.

Rough budget per device, arithmetic, not measured: one connection a day plus
reconnects after runtime updates and network changes (assume 25 a day), keep
alive by protocol pings or auto-response (free), and frames only while a
client is open. A ten-minute client session at one status frame every five
seconds is about 240 incoming messages both ways, 12 billed requests. Even at
a few hundred billed requests a device a day, the 100,000 shared daily
requests carry a few hundred devices, alongside the push API's roughly 310 a
device a day from the accounts design. Duration is small while hibernating;
without hibernation, 13,000 GB-s a day at the object's 128 MB is about 29
object-hours, roughly one device connected all day, so hibernation is a
requirement, not a tuning.

### Polling (not recommended)

The device would ask the relay for pending frames on a timer. Every 10
seconds is 8,640 requests a device a day, so the 100,000 daily requests carry
about 11 devices; every 60 seconds carries about 69 and makes a pause wait up
to a minute. Queued frames need storage: KV's 1,000 writes a day is too few,
Queues adds 10,000 operations a day, and storing them in Neon keeps compute
awake (about 182 CU-hours a month at the assumed smallest size, against 100).

### What breaks first, and what it costs

- First: the shared 100,000 daily requests (Workers and Durable Objects
  each), if the push API, page views and relay grow together. Over it, the
  relay is down until 00:00 UTC; local supervision, the tailnet path and every
  local stop are unaffected, and clients show actions unconfirmed.
- Second: a reconnect storm after a runtime update, briefly, by design.
- Never: a bill. No payment method exists. Workers Paid starts at "a minimum
  charge of $5 USD per month" (accounts design, Workers pricing), which the
  owner has not approved.
- Portability: the accounts design chose no platform bindings so the service
  could move. Durable Objects is one. The relay module is kept apart from the
  push API, and the protocol does not depend on it, so a relay could be a
  small process on any host later; that host would cost money
  ([decision 5](#11-decisions)).

## 7. Versions

**Why it waited until now.** Slice 1 of remote access chose the person's own
tailnet because it puts no hosted service in the path at all, and recorded
the relay as design only. The accounts design then made "the service can
never cause an action on a device" the property the whole hosted service
rests on, and deliberately left the prototype with no inbound path. The
roadmap lists a hosted relay among its non-goals. And the pinned-client
problem had no free answer: the two answers on record were an installed app
or nothing.

**Where it sits.** The version plan does not place it: "Controls from the
online Studio: not placed; separate owner decision". It belongs with AC
(accounts and online Studio): the relay protocol is part of what v0.8.0
freezes ("the cloud field list, protocol and account boundary"), and the
hosted relay is a Pro or Team candidate in the tiers.

**What it would delay.** Review capacity (it is the most security-sensitive
change in the project and needs an independent review); the owner's live
verification time, which v0.6.0's journey also needs; and the free-plan
request budget the AC1 prototype shares. It delays no local feature
directly: it lives in its own package and repository.

**For starting before v0.6.0's journey is verified:** the owner asked; it is
the only way to reach controls without a tailnet; the protocol decisions are
cheaper before 0.8 freezes the boundary than after; R0 is fixture-only and
touches nothing local.

**Against:** v0.6.0 promises one live-verified journey, and the relay
contributes nothing to it; the tailnet path the relay copies has not itself
been accepted on a real phone yet; any deploy needs the independent review
first; and the owner's time for live checks is the scarcest input.

**Recommended:** decide the design now; R0 may start in parallel as
fixture-only lanes; R1 is built after v0.6.0's journey is verified and
deployed only after the independent review; R2 waits for the tailnet path's
phone acceptance.

## 8. The Team case

The owner: "it should be for teams", "everyones projects everyones memory".

### What a Team view needs, and from where

| Team need | Push path (exists, AC1) | Sealed memory sync | Relay |
| --- | --- | --- | --- |
| See every member's loops and lanes (state, holds, counts) | Yes: the same masked field list, shown per member | — | Not needed |
| See every member's loops with names, privately from the operator | Push sealed to the Team's keys instead of readable by the service (the accounts design's "worth it for Team" alternative); read in the separate client | — | Not needed |
| Every member's project memory | — | Yes: project key sealed to each member's devices | Not needed |
| Live detail of a teammate's loop (a hold's question, a review) | — | — | Would be needed, and is not recommended: it opens a channel from a teammate's client to your device |
| Act on a teammate's loop | — | — | Not recommended at all |

So "everyone's projects, everyone's memory" needs **no relay**. It needs
the push path with per-member sharing and, preferably, sealed state; and
sealed memory sync shared per project. The relay stays per person: each
member acts only on their own devices from their own paired clients.

### Who holds which keys

| Key | Held by | Purpose |
| --- | --- | --- |
| Device relay static key | Each device, private; public half pinned in that device's own paired clients | Relay sessions with its own person's clients |
| Device push signing key | Each device | Signs pushes; authenticates the device's relay connection |
| Device sealing key (X25519) | Each device | Opens memory and Team state sealed to it |
| Client static key and passkey | Each paired client of one person | Acts on that person's devices only |
| Project memory key | Sealed to every device of every member the project is shared with; rotated for new writes when a member leaves | Team memory |
| Team state key (if state is sealed) | Sealed to every member's devices and every member's separate client; rotated when a member leaves | Reading teammates' loops without the operator |
| Lane record signing key | Each device; the Team key list holds public keys only | As decided in the accounts design |
| Team key list signature | The Team owner who changed it | As decided |
| The service | TLS, session-signing and its own secrets only | No private key of any member, device or Team |

### Per-loop opt-in against "everyone's projects"

The accepted design says a member's loops appear in the shared view "only
when that member shares them, loop by loop". Read literally, "everyone's
projects" is a default the member would set, not one the Team sets for them.
This design does not change the rule; it lists the choice as
[decision 9](#11-decisions):

- (a) Recommended: keep the member's opt-in, and let the member set it once
  per project ("share every loop in this project with this Team"), new loops
  included, revocable at any time. "Everyone's projects" happens when every
  member says so for their projects.
- (b) A Team-owner setting that shares every member's loops in a Team
  project by default, members opting out. Closer to the owner's words; it
  sends a member's loop state on someone else's decision, which the accounts
  design's "a device is connected only by a person" avoids.

Memory follows the same line ([decision 10](#11-decisions)): a project's
memory is shared with the Team per project by whoever controls that project's
Cortex; a person's own cross-project rules stay personal unless they share
them.

### Acting on another member's device

Recommended: nothing in the Team view acts on another member's device, not
even pause. A device accepts relay actions only from clients paired on it by
its own person; Team membership pairs nothing and the service cannot pair
anything. A teammate who needs something from a loop uses the Team's usual
channels, and the loop's owner acts. The alternative, a teammate allowed by
the loop's owner to pause that one loop, is restrict-only and small, but it
is the first path by which one person's action reaches another person's
machine, and it would need its own threat model.

## 9. Proposed roadmap items

Proposed, unchecked, under "Accounts and online Studio" (added in this pull
request, marked proposed; nothing checked):

- AC6 (proposed): relay R0 to R3, as in [section 5](#5-slices).
- AC7 (proposed): R4 and R5, each after the owner lifts its hold by name.

## 10. Not verified

- Nothing was built or deployed. Every request and duration figure is
  arithmetic from the quoted limits, not a measurement; R0 and R1 must
  measure them.
- WebSocket hibernation was not tried on a Free account; whether a Worker on
  Free can upgrade and hand a WebSocket to a SQLite-backed Durable Object
  within the 10 ms CPU limit was not tried.
- The maximum WebSocket lifetime on Free is not stated beyond the runtime
  update grace period; how often real disconnects happen was not measured.
- The Durable Objects per-object storage on Free conflicts between pages
  (10 GB in the table, 1 GB in the FAQ); the relay stores almost nothing, so
  this does not bind.
- Whether `setWebSocketAutoResponse` has size limits: not documented on the
  pages read.
- WebCrypto X25519 support and non-extractable key storage on current iOS
  Safari and Android Chrome were not checked; a client without it would need
  a JavaScript implementation, whose key is then extractable by the page.
- A passkey whose relying party is a `github.io` subdomain or a custom domain
  on GitHub Pages was not tried on a phone; passkey sync between a phone's
  browser and the separate origin was not checked.
- Neon's smallest compute size on Free is still the accounts design's
  assumption (0.25 CU).
- Cloudflare's terms were not read for this page.
- The second-channel digest assumes a notifier channel (BB push or the Grok
  bot) is set up for the person; none is today.

## 11. Decisions

Most consequential first. Each gives the recommendation and the alternative.

1. **Build the relay at all, and when?** Recommended: yes; decide the design
   now, R0 fixture-only in parallel, R1 after v0.6.0's journey is verified
   and deployed only after the independent review. Alternative: start R1 now,
   in parallel with 0.6, accepting the review and live-check load.
2. **Which client may act?** Recommended: a static client built from the
   public repository and served from an origin the relay service cannot
   write (GitHub Pages), pinned on the device as the passkey relying party;
   the online Studio page stays read-only. Alternative: an installed native
   app (a yearly store fee, and a roadmap non-goal reversed), or the online
   Studio page itself with no pin (rejected for anything but pause and stop).
3. **Pause and stop only through that client too?** Recommended: yes, which
   keeps the decided order (a pinned client before any control).
   Alternative: allow pause and stop from the online Studio page, so a
   compromised service could pause and stop every connected device.
4. **Transport on free plans?** Recommended: Durable Objects with WebSocket
   hibernation, no database on the relay path. Alternative: polling through
   the Worker, at about 11 devices for 10-second latency.
5. **Accept one platform binding (Durable Objects)?** Recommended: yes,
   isolated in the relay module, with the protocol portable to a small
   process on any host. Alternative: a host of our own, which costs money.
6. **Treat a relay resume or approval like the tailnet path's**, and amend
   devices rule 6 as quoted in [section 4](#what-happens-to-the-service-can-never-cause-an-action-on-a-device)?
   Recommended: yes. Alternative: relay pause and stop only, forever; resume
   stays local or tailnet.
7. **The AGENTS.md and README wording** in section 4, applied when R1 merges?
   Recommended: yes, as quoted. Alternative: different wording before R1
   starts, so lanes build to it.
8. **Free or paid?** Recommended: free for one person's own devices while it
   fits free plans, with per-account caps; the tier decided at the public
   preview. Alternative: Pro only, as the tiers table lists it.
9. **Team sharing default:** (a) recommended, the member shares per project,
   new loops included; (b) a Team-owner default with member opt-out.
10. **Team memory:** recommended, per project, by whoever controls that
    project's Cortex; personal rules stay personal. Alternative: all of a
    member's memory shared with the Team.
11. **Is the relay program itself open?** Recommended: the protocol, the
    device side and the client are public (they must be, for the pin to mean
    anything); the hosted relay stays closed as decided, and a minimal
    self-hostable relay is a later slice. Alternative: protocol public only.
12. **Seal Team state to Team keys?** Recommended: yes for Team, read in the
    separate client. Alternative: the masked, service-readable push, as for
    one person.
13. **Actions on another member's device?** Recommended: none, not even
    pause. Alternative: the loop's owner allows named teammates to pause that
    loop.
14. **Answering and the chat surface over the relay?** Recommended: held, each
    lifted by name when R3 is live. Alternative: lift answering now, so R4
    follows R3 without another decision.
