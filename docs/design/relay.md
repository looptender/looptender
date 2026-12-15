# An end-to-end encrypted relay (design)

Status: **decided by the owner on 2026-12-14**, all 18 decisions as
recommended ([decided](#decided-2026-12-14)). Nothing here is built, and
nothing here changes a rule: any AGENTS.md or README sentence it proposes
goes into the implementation pull request that needs it. It turns the five-bullet sketch in
[remote access, slice 1](remote.md#later-design-only-an-end-to-end-encrypted-relay)
into a design that can be decided slice by slice. It builds on
[accounts and an online Studio](accounts-and-online-studio.md) (decided
2026-12-13), [Studio from your phone](../studio-remote.md) (the tailnet and
passkey path that exists) and [loops across devices](../devices.md) (the relay
role, rules 1 to 9). Revised after an independent review of the first draft;
[what the review changed](#what-the-independent-review-changed) lists each
finding and where it is answered.

## Decided (2026-12-14)

The coordinator put the 18 decisions below to the owner on 2026-12-14,
recommending all of them as recommended, and noting that Team sharing is
each member's choice per project and that the client is separate-origin,
which is weaker than pinned. The owner answered: "As recommended".

Each decision below is therefore taken as recommended. The AGENTS.md and
README wording in [section 4](#what-happens-to-the-service-can-never-cause-an-action-on-a-device)
stays a proposal: it is not added in this pull request, and goes, quoted in
full to the coordinator first, into the implementation pull request that
needs it. The fixture-only spike (R0) starts on its own brief.

## The decisions, as the owner read them

Each line: what it is, then the recommendation, which was taken.
"Reviewer differed" marks where the independent review answered the first
draft differently, and says where the design landed. The full text is in
[section 11](#11-decisions).

1. Build the relay, and when.
   Yes: design now, a fixture spike next, pause and stop after v0.6.0's journey is verified, deployed only after the security review.
2. Which page may act. *Reviewer differed; landed on the reviewer's position.*
   A static client from the public repository on a dedicated, single-purpose site the hosted service cannot publish to.
3. Accept that "separate-origin" client in place of the "pinned client" asked for earlier.
   Yes, with its limit written into AGENTS.md; a real pin means a native app, which costs a yearly fee.
4. Pause and stop only through that client.
   Yes: the online Studio page stays read-only.
5. How the relay runs on free plans.
   Cloudflare Durable Objects with hibernation, status sent only on change, connections capped.
6. The free budget the relay shares with the online Studio.
   Accept it for now, with a relay cap and an off switch; a separate account only after reading Cloudflare's terms.
7. Resume and approvals over the relay. *Reviewer differed; landed on the reviewer's position.*
   Only after the paired-device lists resist a same-user edit, on the tailnet path too; until then pause and stop only.
8. The AGENTS.md and README wording. *Reviewer differed; landed on the reviewer's position.*
   Settle the quoted wording before work starts, including that whoever publishes the client can mislead.
9. Pairing expiry.
   90 days; after that the phone can do nothing, pause included, until re-confirmed at the machine.
10. Installing the client on iPhone.
    Add it to the home screen before pairing, because Safari deletes the key after a quiet week.
11. Free or paid.
    Free for your own devices while it fits free plans; the tier decided at the public preview.
12. GitHub Pages for a paid feature. *Raised by the reviewer.*
    Read GitHub's Pages terms before the relay joins a paid tier; move hosts if they do not fit.
13. Team sharing default.
    Each member shares per project, new loops included; the Team owner cannot share for them.
14. Team memory. *Reviewer differed; landed on the reviewer's position.*
    Shared per project, every write signed, and nothing another member wrote reaches your agents until you accept it.
15. Is the relay one open protocol.
    Yes: one protocol for a hosted relay or your own; the protocol, device side and client public, the hosted relay closed.
16. Seal Team state from the operator. *Reviewer differed; landed on the reviewer's position.*
    Only once Team devices are on a list signed by owner and member, with the owner's fingerprint checked in person or by call.
17. Actions on another member's machine.
    None, not even pause.
18. Answering and chat over the relay.
    Held; each lifted by name when approvals over the relay are live.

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
  service could show one review and sign another, and that whoever serves the
  page that pairs a phone can keep a copy of what it pairs. Everything that
  acts needs a client whose code the relay service cannot change, and the
  design has to say plainly who can change it instead.
- **Recommended shape:** the device keeps one outbound connection to the
  relay; a person pairs a phone or browser with the device locally, with the
  presence check, by QR code and a typed code; the two run a Noise handshake
  the relay cannot read; every person-only action carries a fresh,
  user-verified passkey assertion over the review digest that the device
  checks itself, as the tailnet path does. The client that acts is a static
  bundle built from the public repository and served from a **dedicated,
  single-purpose origin** that neither the relay service nor any other
  project can write. It is a *separate-origin* client, not a pinned one:
  whoever can publish that origin can change it, and the design says so.
  The online Studio page on the service's own origin stays read-only and
  never holds a relay key.
- **On free plans** this fits on Cloudflare Durable Objects with WebSocket
  hibernation, without touching the database on any connect or frame, if
  status is sent on change only and every socket is capped. Polling does not
  fit.
- **Slices, smallest first:** a fixture-only spike; pause and stop; resume
  with a passkey; handoff approvals; answering a waiting loop and the chat
  surface last, each only after the owner lifts its hold by name. No slice
  lets one Team member act on another member's device through the relay, and
  shared Team rules reach another member's agents only after that member
  accepts them.
- **Placement, recommended:** decide the design now, including the
  [before any code](#before-any-code) list; fixture-only work may start
  after that; nothing deployed or installed before v0.6.0's journey is
  live-verified, the tailnet path's own phone acceptance has passed, and the
  independent security review the accounts design requires.

## 1. What the relay unlocks

"Relay" below is the hosted relay: the relay role of
[loops across devices](../devices.md#the-relay), run by the hosted service
instead of a device the person enrolled. They are **one protocol**: roadmap
H8 (a relay device a person enrolled) and the proposed AC6 (the hosted relay)
differ only in who runs the relay, so a person could run their own
([decision 15](#11-decisions)).

| Feature | Needs the relay | Also needs | Held today by |
| --- | --- | --- | --- |
| Pause and stop a loop from anywhere, without a tailnet | Yes | A client paired on the device, served from the dedicated client origin (the accounts design's decided order is "read-only until the relay and a pinned client exist, then pause and stop"; whether a separate-origin client counts is [decision 3](#11-decisions)) | Accounts decision 2 |
| Live detail beyond the field list (hold question text, a review, lane progress) | Yes | Paired client; text stays sealed end to end; a slice of its own after R1 | Field list: such text is never pushed |
| Resume a held loop | Yes | Paired client; fresh user-verified passkey assertion over the review digest; the paired lists sealed against a same-user edit (a precondition) | Accounts decision 2 |
| Approve or reject a handoff request | Yes | As resume | Same |
| Grants (enroll, advance, re-enroll) | No: refused from any remote device | A later owner decision for remote grants at all | Remote decision 6 |
| Answer a waiting loop (`looptender reply` from away) | Yes | As resume, plus the owner lifting the phone-and-board hold for the relay client by name | [Studio reply](studio-reply.md): phone and board held |
| Read, approve, reply chat surface | Yes | Everything above; the [Work chat surface](studio-work-chat-surface.md) built locally first; transcript text sealed; the owner lifting its hold by name. Answering an agent's own permission prompt stays out (roadmap non-goal) | Same, plus the roadmap non-goal |
| Team actions on another member's loop | Would | Not recommended at all ([section 8](#8-the-team-case)) | Accounts: Team view is read-only |
| Read-only online Studio of your own devices | **No** | The push path that exists (AC1) | — |
| Team shared view of members' loops | **No** | Push path, per-loop sharing; sealing to Team keys once device keys are attested | — |
| Memory across your devices or a Team | **No** | Sealed memory sync (repository or hosted), with attested keys and signed writes for a Team | — |
| Notifications that something needs you | **No** | Existing channels (BB push, the Grok bot) | — |
| Ask from away | Not proposed | Ask stays off remotely | Remote decision 6 |

## 2. Protocol

### Parties and keys

| Party | Holds | Never holds |
| --- | --- | --- |
| Device (runs loops) | A relay static X25519 key pair, created at relay enable with the presence check, private half in the OS keychain; the list of paired clients (static public key, passkey credential, user handle, name, paired date, expiry, last connection and last action); its existing push signing key | Any client private key; any passkey private key |
| Client (phone or browser) | Its own static X25519 key pair, created on the client at pairing as a non-extractable WebCrypto key in the client origin's storage; the device's static public key, pinned at pairing; a passkey for the client origin's relying party, one per pairing | The device's private key |
| Relay (hosted service) | Device and client routing identifiers; a hash of each device's connect token and of each paired client's connect token; the device's push public key; per-account counters | Any static or session key; any plaintext frame; any network address beyond the keyed, short-lived hash the accounts design already keeps |
| Client origin's host | The client's code | Anything per person: it serves the same static files to everyone |

The client origin is a **release constant** in the device build, not a
setting, so neither the service nor a process editing configuration can point
the device at another origin.

### How the key agreement is authenticated

By the QR code. It carries the device's static public key and a single-use
pre-shared key, and travels by the camera, never through the relay. After
pairing, `Noise_IK` authenticates both static keys in every session. The
typed comparison code guards against a QR photographed and raced by someone
else. The passkey adds user verification for person-only actions; it
authenticates nothing against whoever serves the client page, which is why
[section 3](#3-the-client-that-acts) exists.

### Pairing (local, once per client)

1. In a local person session, the person chooses **Pair a client for the
   relay** (or `looptender studio relay pair --name "Example phone"`). Refused
   from an agent, a BB thread or a supervised session (the existing markers,
   cooperative), and refused on any remote path.
2. The device shows a QR code and a link to the client origin with a
   fragment: protocol version, relay address, device routing ID, the device's
   static public key, a 128-bit single-use secret valid for five minutes, and
   a separate single-use **pairing connect token**, generated independently
   of the secret. The device registers the token's hash with its relay object
   before it shows the QR, so the relay admits the pairing client's socket;
   the relay sees the token, never the secret. The token expires with the
   secret and is deleted at the first use. The fragment is never sent over
   the network.
3. The client creates its static key pair and runs
   `Noise_IKpsk2_25519_AESGCM_SHA256` with the single-use secret as the
   pre-shared key, through the relay. AES-GCM, not ChaCha20-Poly1305, because
   WebCrypto offers AES-GCM and X25519 but no ChaCha; no cipher code of our
   own runs in the client.
4. Inside that channel the client creates a passkey: user verification
   required, attestation `none`, a **user handle unique to this pairing** (so
   pairing a second machine does not overwrite the first: WebAuthn replaces a
   discoverable credential with the same relying party and user handle),
   `excludeCredentials` listing this device's existing credentials, and a
   credential name that names the device.
5. The client shows a six-character code derived from the handshake hash.
   The person **types it** into the device, as tailnet pairing does today,
   and confirms with the local presence check. Only then does the device
   record the client, with a pairing date and an expiry, and register the
   client's own connect token with its relay object in place of the pairing
   token.

A client cannot pair itself from the remote side, the relay cannot pair
anything, and a Looptender account grants no pairing.

**Pairings expire.** Proposed: 90 days, after which the client can do
nothing, pause and stop included, until the person re-confirms it at the
device with the presence check ([decision 9](#11-decisions)). So a client
key kept by a compromised host loses every power at expiry even if nobody
revokes it. The cost: a phone not re-confirmed in time cannot pause a loop
from away; local Studio shows each client's expiry ahead of time. There is no other
re-key path: a lost phone, a reinstalled device or a lost client key means
pairing again in person. Rotating the device's relay key re-pairs every
client.

**The paired list must resist a same-user edit.** Today the tailnet path's
paired-device list is plain JSON at `0600` with no seal
(`internal/remote/files.go`, `LoadDevices` and `SaveDevices`). A process
running as the person can append its own credential, a software key that
claims user verification, and then confirm resumes as the person. The relay
removes the need for a tailnet, so it makes that gap reachable from anywhere.
So this is a **precondition of any resume or approval over the relay**: the
paired lists of both paths are sealed with a key that needs the presence
check to use, verified on every load, and a list that fails the check counts
as empty for person-only actions (pause and stop still work). Until that is
built, the relay carries pause and stop only, and the same-user limit is
stated in the documentation as the accounts design states it for
`cloud.json`: it is already true of the tailnet path today
([decision 7](#11-decisions)).

### Sessions

- **Device side:** the person starts the connection (`looptender studio relay
  serve`, as `studio remote serve` today). No service, daemon or check starts
  it, so a sleeping or closed laptop has no remote control. That will create
  pressure to install a service; AGENTS.md forbids Looptender installing or
  starting itself, so a relay service would be its own owner decision, not a
  quiet follow-up. The device opens one outbound WebSocket over TLS to the
  relay, authenticated by a signature from its push key over a fresh relay
  nonce. Nothing on the device listens.
- **Client side:** the client connects outbound to the relay with its
  routing ID and connect token (registered by the device at pairing, so the
  relay can refuse a stranger before it accepts the socket), and names the
  device routing ID.
- **Isolation:** each client has its own socket at the relay and its own
  channel ID on the device's socket. A bad frame closes that client's channel
  only; a junk client cannot break another client's session or the device's
  connection.
- **Handshake:** `Noise_IK_25519_AESGCM_SHA256` each session, with a
  **prologue** binding the protocol name and version, the relay address and
  the device routing ID, so a frame from another protocol version, relay or
  device fails, and a future version cannot be downgraded silently. The
  client's first handshake message carries **no action or data**: its
  payload is replayable and, to anyone holding the device's static key
  (which a process running as the person can read), forgeable. The device
  treats the client as authenticated only from its first valid transport
  frame.
- **Frames:** Noise transport messages, padded to fixed sizes (1, 4 or
  16 KiB). Every application message carries a message ID, the loop
  reference, the action, issue time and expiry.
- **What R1 carries:** status within the [field list](accounts-and-online-studio.md#sent-prototype),
  sent on change only, plus pause, stop and their acknowledgements. Hold text,
  reviews and lane detail are a later slice.

### Paired phone masking (decided 2026-12-15)

The device's [masking level](../cloud-protocol.md#masking) limits both
what a paired phone can see and which loops it can control, even though
the relay cannot read the sealed status. At `counts`, the phone sees
counts only. There are no loop references to select, and neither **Pause all**
nor **Stop all** is available. The device must enforce the current level
on every request, including requests from an already connected phone.

### Replay, ordering and expiry

- **Within a session:** Noise transport nonces are implicit and strictly
  increasing. A dropped, repeated, reordered or altered frame fails to
  decrypt; the device closes that channel and the client reconnects with a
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
3. `confirm` (sealed) carries the assertion. The device checks: the relying
   party ID hash and the origin in `clientDataJSON` against the client origin
   constant, **exactly** (no related origins); `crossOrigin` absent or false
   and **no `topOrigin`**, so an assertion made inside a frame on another
   page is refused; the user-verified flag; the credential against the one
   registered for this pairing; the signature counter where non-zero; that
   the pairing has not expired; that the challenge is open and bound to this
   session; and that the review is unchanged. It applies the change once and
   discards the challenge whatever the outcome.
4. The device records every action that arrived by the relay, naming the
   client, in the audit and as a local notification, and sends the same
   notice through the person's notifier channel (BB push or the Grok bot)
   where one is set up. The person is away from the machine by definition,
   so without a notifier the notice is seen only on return; with one, a
   client the person did not pair shows itself the first time it acts.

Binding the challenge to the session's handshake hash means an assertion is
worthless in any other session, including one a compromised relay or an
agent on the device might have set up.

### What the relay service can and cannot do

| Can | Cannot |
| --- | --- |
| Drop, delay or refuse any frame or connection; go offline | Read any frame, review, question or answer |
| Break a session (the device closes it on any bad frame) | Forge, alter, reorder or replay a frame so that the device acts |
| See which device and which client talk, when, and padded sizes; see each connection's address while it is open, and so where a phone is over time | Pair a client, add a passkey or widen a client's allowances |
| Infer that an action happened from timing | Produce a passkey assertion for the client origin |
| Serve a false online Studio page on its own origin, which holds no relay key and which the client refuses to be framed by | Change the client's code, while the client origin is one the service cannot publish to ([section 3](#3-the-client-that-acts)) |

The relay stores no address; rate limits use the keyed network hash the
accounts design defines, kept at most about two days. Because the relay can
drop, every local stop, bound and hold keeps working without it, and a
remote stop is shown as unconfirmed until acknowledged.

## 3. The client that acts

A passkey ceremony signs a challenge; the authenticator never shows the
person what the challenge means. The page shows the review. If the page comes
from the relay service, a compromised service can show "resume Loop 3" and
send `prepare` for "approve handoff on Loop 5", then forward the assertion,
which the device will accept. The same page also holds the client's relay
key, so it can read everything the channel carries. End-to-end encryption
then protects against a leaked database and a network attacker, not against
whoever controls the code. This is the limit the
[accounts design](accounts-and-online-studio.md#encryption) already records
for state.

| Option | What it protects | Cost | Verdict |
| --- | --- | --- | --- |
| **Installed native app** (code signed, store-reviewed updates) | Code neither the relay service nor a web host can change; platform keystore; passkeys via associated domains | Two app builds; the Apple developer programme has a yearly fee, against "the owner pays for nothing"; the roadmap lists "a native mobile app" as a non-goal | Strongest, and the only real pin; not now |
| **Home-screen web app with a pinned hash** | Nothing real: no browser lets a page pin its own code | None | Not a pin; reject |
| **Browser extension** | Store-signed code | Desktop browsers only in practice | Desktop only |
| **Device-side confirmation** | Everything | Defeats "from anywhere" | Keeps today's local path |
| **Restrict-only from the service's own page** | Bounds the damage to pause and stop | The service could then pause and stop every connected device | Rejected |
| **Dedicated separate-origin static client** (recommended) | Code the relay service, its database, its Cloudflare account and every other Looptender project cannot publish | Free; two origins; trust moves to whoever can publish the client origin | Recommended first client |
| **Second channel for the digest** | The device also sends a short digest code of the review to the person's notifier; the person compares before confirming | One more thing to compare | Optional extra |

### What "dedicated" has to mean

An origin shared with anything else is not separate. On GitHub Pages every
project site of an owner is served at `https://<owner>.github.io/<repo>`, one
origin per owner; `github.io` is on the Public Suffix List, so the passkey
relying party would be `<owner>.github.io`, shared too. The `looptender`
organisation has five repositories today, two private, and any one that
publishes Pages, or any workflow or action holding `pages: write` in one,
could run script at that origin, use the stored client key and request
passkey assertions that pass the device's origin check. So:

- **A GitHub owner of its own** that hosts only the client, from one
  repository, deploying only through a protected environment from that
  repository's default branch after review. No other repository and no
  third-party action with `pages: write` in it.
- **No custom domain whose DNS sits in the account that runs the service.**
  Control of DNS plus an automated certificate is control of the origin. A
  custom domain is allowed only on DNS the service's account cannot change.
- **The origin is a release constant** in the device build ([above](#parties-and-keys)).
- **No service worker.** A worker installed during a compromise of the host
  may keep serving after the host is fixed (a reading of the Service Workers
  update algorithm, not tested), and GitHub Pages offers no documented way to
  clear site data. The client registers none. Its check for a registered
  worker catches only a stale, harmless one: a malicious worker serves its
  own bundle and skips the check. On iOS the home-screen install recommended
  below exempts the origin from WebKit's seven-day deletion, and that
  exemption covers worker registrations too, so a worker planted during a
  compromise lasts longer there. Once a worker controls the page, the only
  remedy is the incident runbook: revoke every pairing made or used in the
  affected window and re-pair at the device.
- **No framing.** The client refuses to run inside a frame, and the device
  refuses `crossOrigin` and `topOrigin` assertions ([section 2](#passkey-checks-end-to-end)).
  A meta tag cannot set `frame-ancestors`, and whether Pages can set response
  headers is not settled, so the client's own check and the device's check
  carry it.
- **The build digest is information, not evidence.** The release notes list
  it and the client shows it, but the device cannot observe what bundle a
  phone loaded and a malicious bundle reports whatever it likes.

### What a compromise of the client host does

Named plainly, because it outlasts the compromise. A malicious bundle served
while a phone pairs can keep the client's private key, and can register a
software key pair in place of a real passkey with the user-verified flag
forged; attestation `none` gives the device no way to tell. That leaves a
client able to pause, stop, resume and approve until it expires or is
revoked, after the host is fixed, with nothing to alert the person except the
notice each relay action raises, which reaches them away from the machine
only through a notifier channel ([section 2](#passkey-checks-end-to-end)).
What bounds it: pairing needs the person at the device with the presence
check, so only pairings made during the compromise are affected; pairings
expire; local Studio lists each client with its pairing date, last connection
and last action; and the incident runbook revokes every client paired in the
affected window. A bundle served later to an already-paired client can use
that client's key and request assertions while the person uses it, until the
host is fixed.

### iOS storage

WebKit deletes script-writable storage, IndexedDB included, after seven days
of Safari use without interaction on the site; home-screen web apps are
exempt. A client used from Safari would lose its key after a quiet week and
could be re-paired only at the device. Recommended: on iOS the client is
installed to the home screen first and pairing is done from inside it, by
scanning the QR with the page's camera access or entering the fragment by
hand. Whether Safari and a home-screen app share storage, and whether the
camera route works there, are R0 questions ([decision 10](#11-decisions)).

### Recommendation

The client that acts is the dedicated separate-origin static client. The
online Studio page on the service's own origin stays read-only, holds no
relay key and links to the client. All actions, pause and stop included, go
only through that client. The accounts design and the remote design both
asked for a *pinned* client, meaning an installed app or a pinned web app;
this is a substitute, and the owner should accept or refuse the substitution
by name ([decision 3](#11-decisions)). An installed app is a later decision
that also reverses a roadmap non-goal.

If the relay becomes part of a paid tier, GitHub's Pages limits say Pages
"is not intended for or allowed to be used as a free web-hosting service to
run your online business" (as quoted by the independent review; not re-read
for this page). Hosting the client of a paid feature there needs reading
against those terms before it ships ([decision 12](#11-decisions)).

## 4. Threat model

| Threat | What stops it | What remains |
| --- | --- | --- |
| **Compromised relay service** (code, database or hosting account) | No keys; sealed frames; pairing only on the device; the client origin is one the service cannot publish and the device checks it exactly | Drop, delay, observe metadata and addresses, deny service, show a false read-only page |
| **Compromised client host** (the dedicated origin) | Pairing needs the person at the device; pairings expire; per-action local notification; list and revoke by pairing date | Pairings made during the compromise stay usable after the fix until expiry or revocation; a paired client used during the compromise can be driven by the bundle ([section 3](#what-a-compromise-of-the-client-host-does)) |
| **Framing and overlay** by the service's page or any other | The client refuses to run framed; the device refuses `crossOrigin` and `topOrigin` assertions | None known |
| **Compromised Looptender account** (the person's GitHub sign-in) | An account grants no pairing and holds no client key | Read the push-path state the online Studio shows; revoke the person's devices at the service (restricts only) |
| **Stolen online Studio session cookie** | It opens nothing on the relay: a channel needs a paired client's private key | As above |
| **Stolen or unlocked paired phone** | Person-only actions need the passkey's user verification; revoke from local Studio, another paired client or the terminal | Pause and stop until revoked. Revoke never prompts, so the thief can also revoke the person's other clients and lock them out remotely until they are back at the device |
| **Malicious Team member** (or Team owner) | Team membership grants nothing on a device; a device accepts only clients paired on it | Sees what was shared, by design; shared rules reach other members' agents only after each accepts them ([section 8](#8-the-team-case)) |
| **A process running as the person on the device** (a compromised agent) | It cannot complete a session as a paired client, so it gets no challenge from the core, and any assertion it phishes is bound to another session; it gets nothing from the first handshake message, which carries no action | Until the paired list is sealed with a presence-gated key, it can append a software credential and confirm as the person, on the tailnet path today and on the relay; it can show false state and break sessions; it can do everything on the device it already could |
| **Replay** | Session keys, nonces, single-use challenges, message IDs and expiry | A delayed pause arrives late or not at all; the client shows it unconfirmed |
| **Network attacker** | TLS to the relay, then Noise inside | None beyond the relay's own view |

### What happens to "the service can never cause an action on a device"

Stays true: the service, by itself, still cannot cause any action. What
changes: the device now accepts some actions that arrived *through* the
service, sealed by a client a person paired. The guarantee then rests on two
parties, not one: the relay service, which can do nothing, and whoever can
publish the client origin, who can lie to a person using the client. The
rule should name both.

Proposed wording, for the owner, to settle **before R1 starts** so lanes
build to it ([decision 8](#11-decisions)); no AGENTS.md or README edit in
this pull request:

> AGENTS.md, Engineering, new bullet: "The hosted service can never cause an
> action on a device. A device acts on a message that reached it through the
> hosted relay only when the message is sealed by a client a person paired on
> that device, at the device, with the presence check; anything more than
> pause or stop also needs that person's fresh, user-verified passkey
> assertion over the action's review, checked on the device. The relay can
> delay, drop or refuse such a message and can neither read, forge nor replay
> one. The client's code comes from a dedicated origin the hosted service
> cannot publish to; whoever can publish that origin can mislead a person
> using the client, and a pairing made while it was compromised stays usable
> until it expires or is revoked. The device only opens the connection, while
> a person runs it, and nothing on the device listens for the service. Team
> membership grants no action on another member's device."

> README, replacing "and nothing the service answers can act on a loop":
> "and nothing the service sends can act on a loop by itself. A pause, stop or
> approval through the relay comes sealed from a phone or browser you paired
> at the machine, and the machine checks it, including your passkey for
> anything beyond pause and stop."

Related texts, also proposals: the roadmap non-goal "A hosted relay, a
native mobile app, or a public tunnel by default" becomes "A native mobile
app, or a public tunnel by default; the hosted relay is opt-in per device".
[Devices rule 6](../devices.md) ("Nothing remote may clear a hold set on the
device") **already conflicts with the shipped tailnet resume**; the amendment
covers both paths: "Nothing remote may clear a hold set on the device, except
a resume or approval from a client the person paired at the device, with a
fresh, user-verified passkey check, over the tailnet path or the relay"
([decision 7](#11-decisions)).

## 5. Slices

See the [R1 security review](relay-r1-review.md) for the checks before wiring pause and stop.

Each slice is a separate pull request in this repository (device and client)
and in `looptender-cloud` (relay), and each starts only on the owner's word.

### Before any code

These are design changes, settled in this page before R0, because R0 bakes
in the relying party and the wire format:

1. The client origin and its owner, and that it is a release constant.
2. The service-worker and framing policy, pairing expiry, and the pairing
   list with dates.
3. Team key attestation and signed writes, if the Team case is to follow the
   same protocol.
4. Sealing or scoping the paired lists of both paths.
5. The protocol details now in section 2: `topOrigin` and `crossOrigin`
   refusal, a user handle per pairing, the prologue, an empty first message,
   per-client isolation, AES-GCM.
6. The iOS install and storage flow.
7. The budget, abuse and revocation-propagation plan in section 6.
8. The AGENTS.md and README wording.

| Slice | Adds | Needs before it starts | Verified live when |
| --- | --- | --- | --- |
| **R0 — Fixture spike** | Protocol package (pure framing, pairing and challenge binding with table tests), client bundle, relay under the provider's local emulator; nothing reachable at a public address | This design decided, including the list above | Not live. Fixtures: a hostile relay (drop, delay, reorder, repeat, alter, inject, cross-session replay); a hostile client host (kept key, software credential claiming user verification, service worker present); framing (`crossOrigin`, `topOrigin`); a second machine paired from the same client without overwriting the first; a junk client on the same device socket; a wrong prologue; data in the first handshake message. Each leaves the device unchanged except acknowledged actions. Also answers the iOS storage questions on a real phone |
| **R1 — Pause and stop** | Relay pairing, device connection, status within the field list on change, pause, stop, revoke, list with pairing dates, per-action local notification, audit (`remote-audit.jsonl` with origin `studio-relay`) | R0; AC1's independent security review extended to the relay and the client origin; v0.6.0 journey verified (recommended); the wording in section 4 approved | The owner, with the tailnet off and the phone on a mobile network, pauses and stops a fictional loop; the device's audit and notification record it; the relay's records show only sizes and times; revoking the phone ends its sessions at once |
| **R2 — Resume with a passkey** | `prepare` and `confirm` over the relay | R1 live; the tailnet path's own live phone acceptance passed; the paired lists sealed with a presence-gated key | One real resume of a fictional loop from the phone; one replayed, one expired, one wrong-digest and one framed assertion refused live |
| **R3 — Handoff approvals** | Approve and reject a handoff request | R2 live | One fictional handoff request approved and one rejected; grants still refused |
| **R4 — Answering a waiting loop** | `reply` from the client, delivered by the [reply rules](studio-reply.md) unchanged; accepted only from a paired client with a fresh passkey check, since the relay carries no session markers to refuse an agent by | R3; the owner lifting the phone-and-board hold **for the relay client** by name | One answer delivered once, quoted, to a fictional waiting loop |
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
Neon on a connect or a frame: the device's push public key, its connect-token
hash and its paired clients' connect-token hashes live in the object's own
storage.

**Duration binds first, not requests.** An object wakes for every incoming
message. A ten-minute client session with a status frame every five seconds
keeps the object awake throughout: at 128 MB that is about 75 GB-s, so the
13,000 GB-s a day carry about 170 such sessions in total, across everyone.
Requests for the same session are small (about 240 messages, 12 billed). So
status is sent **on change only**, and an idle open client costs nothing.
Without hibernation, 13,000 GB-s a day is about 29 object-hours: roughly one
device connected all day. Hibernation is a requirement.

**Abuse.** No per-object connection or message cap is documented, and at the
20:1 ratio about two million junk messages on one socket would spend the
day's 100,000 Durable Object requests. The free WAF rate-limiting rule counts
HTTP requests, not WebSocket messages. So the relay:

- checks a client's connect token against the device's registered clients
  **before** accepting the socket, so a stranger with a routing ID gets one
  refused request, never a socket. That is protection for the device, not
  for the budget: each refused upgrade still spends a Workers request and,
  since the token hashes live in the object, a Durable Object request, so a
  flood of refused upgrades can still exhaust both, as the accounts design
  already accepts for the push API;
- caps messages per socket per minute and per object per day, and closes a
  socket on its first oversize or malformed frame (the relay cannot check
  the cryptography, only size, rate and shape);
- caps open sockets per device and per account;
- has a switch that turns the relay off without touching the push API.

**The shared budget.** The relay, the push API and the read-only online
Studio share one account's daily requests, so a relay flood takes the other
two down until 00:00 UTC. Options: accept it for the owner-only stage;
reserve a share by refusing relay connections past a daily count the relay
keeps; or run the relay in a separate free Cloudflare account, which isolates
failure but needs Cloudflare's terms read first, since it could read as
splitting usage to stay under free limits ([decision 6](#11-decisions)).

**Caps, revocation and deletion without the database on the relay path.**
The per-account caps of [decision 11](#11-decisions) need counting across
devices, so one object per account holds the account's relay device list and
counters, and each device object asks it on connect (one request). The
account object, not the database, is what the relay obeys:

- **Revoking a client** is done on the device (local Studio, the terminal or
  another paired client). The device removes it from its sealed list, which
  is what ends its authority, and tells its own object over its connection
  to drop the client's connect-token hash and close its socket. No database
  call.
- **Revoking a device or turning its relay off from the online Studio** calls
  the account object first, which closes the device's and its clients'
  sockets and deletes the stored hashes, and then writes the database. If the
  database is suspended at a free limit, the relay revocation still takes
  effect; the database catches up when it returns.
- **Deleting an account** deletes every relay object's storage in the same
  step as the database rows, objects first; the accounts design's "deletes
  all state at once" covers object storage from R1.

The database is touched only on those person actions, never per connect or
frame.

### Polling (not recommended)

The device would ask the relay for pending frames on a timer. Every 10
seconds is 8,640 requests a device a day, so the 100,000 daily requests carry
about 11 devices; every 60 seconds carries about 69 and makes a pause wait up
to a minute. Queued frames need storage: KV's 1,000 writes a day is too few,
Queues adds 10,000 operations a day, and storing them in Neon keeps compute
awake (about 182 CU-hours a month at the assumed smallest size, against 100).

### What breaks first, and what it costs

- First: the 13,000 GB-s of daily Durable Object duration, if status is sent
  on a timer or many sessions are open; then the shared daily requests, by
  growth or abuse. Over either, the relay is down until 00:00 UTC; local
  supervision, the tailnet path and every local stop are unaffected, and
  clients show actions unconfirmed.
- Second: a reconnect burst after a runtime update, briefly, by design.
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
verification time, which v0.6.0's journey also needs; the free-plan budget
the AC1 prototype shares; and the paired-list sealing, which R2 needs on both
paths. It delays no local feature directly: it lives in its own package and
repository.

**For starting before v0.6.0's journey is verified:** the owner asked; it is
the only way to reach controls without a tailnet; the protocol decisions are
cheaper before 0.8 freezes the boundary than after; R0 is fixture-only and
touches nothing local.

**Against:** v0.6.0 promises one live-verified journey, and the relay
contributes nothing to it; the tailnet path the relay copies has not itself
been accepted on a real phone yet, and its paired list is not sealed; any
deploy needs the independent review first; and the owner's time for live
checks is the scarcest input.

**Recommended:** decide the design and the [before any code](#before-any-code)
list now; R0 may start after that as fixture-only lanes; R1 is built after
v0.6.0's journey is verified and deployed only after the independent review;
R2 waits for the tailnet path's phone acceptance and the sealed paired lists.

## 8. The Team case

The owner: "it should be for teams", "everyones projects everyones memory".

### What a Team view needs, and from where

| Team need | Push path (exists, AC1) | Sealed memory sync | Relay |
| --- | --- | --- | --- |
| See every member's loops and lanes (state, holds, counts) | Yes: the same masked field list, shown per member | — | Not needed |
| See every member's loops with names, privately from the operator | Push sealed to the Team's keys, read in the separate client, once member device keys are attested (below) | — | Not needed |
| Every member's project memory | — | Yes: project key sealed to each member's attested devices, every write signed | Not needed |
| Live detail of a teammate's loop (a hold's question, a review) | — | — | Would be needed, and is not recommended: it opens a channel from a teammate's client to your device |
| Act on a teammate's loop | — | — | Not recommended at all |

So "everyone's projects, everyone's memory" needs **no relay**. It needs the
push path with per-member sharing, and sealed memory sync shared per project
with attested keys and signed writes. The relay stays per person: each member
acts only on their own devices from their own paired clients.

### Whose keys, and who vouches for them

Sealing to "every member's devices" is only as good as the list of those
devices. If the list comes from the service, the service can add a key of its
own and read every Team's memory and state; so can anyone who takes over a
member's GitHub account, since the accounts design lets such a person enroll
a device through the device flow. That would break "memory content is
end-to-end encrypted, always". So member sealing keys get the same treatment
the accounts design gives lane signing keys:

- **A Team device list**, signed and versioned like the Team key list: each
  device's sealing public key and signing public key, the member, the date
  added and, once retired, the date and whether it was compromised.
- **Adding a device** needs the member's presence check on that device and a
  Team owner's approval with the presence check on theirs. A device enrolled
  at the service is not in the list until both.
- **Each entry is signed twice:** by the Team owner, and by the member, with
  the new device's own key for the member's first device or with an existing
  listed device of that member after that. A Team owner alone cannot list a
  device of their own under another member's name and then write as that
  member.
- **The root of trust is checked out of band.** Members verify the list
  against the Team owner's key, and that key never comes from the service on
  trust: when someone joins, the joining member and the Team owner compare
  the owner key's fingerprint by a channel the service does not carry (in
  person, a call, or a message they already trust), and the same comparison
  of the member device's fingerprint is made when a member device is added.
  Without it the service could substitute the owner's key and sign a list of
  its own, which is the same attack one level up. The accounts design's Team
  key list for lane records has the same gap and takes the same fix.
- **Members verify the list** on their own devices before sealing anything to
  it; a device not on the signed list is never sealed to, whatever the
  service says.
- **Every memory write is signed** by the writing member's device signing
  key, inside the sealed record. A symmetric project key gives
  confidentiality, not authorship: without signatures any key holder could
  write as another member.
- **Writes under a retired key** are refused from the retirement date.
- **Rotation:** when a member leaves or a device is retired, the Team owner's
  device creates a new project key and seals it to the remaining listed
  devices, at the removal, before the next write. The removed member keeps
  what they already held, as with any shared secret.

| Key | Held by | Purpose |
| --- | --- | --- |
| Device relay static key | Each device, private; public half pinned in that device's own paired clients | Relay sessions with its own person's clients |
| Device push signing key | Each device | Signs pushes; authenticates the device's relay connection |
| Device sealing key (X25519) and memory signing key | Each device, private; public halves in the signed Team device list | Opens Team memory and state; signs each memory write |
| Client static key and passkey | Each paired client of one person | Acts on that person's devices only |
| Project memory key | Sealed to every listed device of every member the project is shared with; rotated by the Team owner's device on removal | Team memory |
| Team state key (if state is sealed) | Sealed to every listed device and to members' separate clients; rotated as above | Reading teammates' loops without the operator |
| Lane record signing key | Each device; the Team key list holds public keys only | As decided in the accounts design |
| Team device list and key list signatures | The Team owner's device that changed them, with the presence check, and for each entry also the member's own device; the owner key's fingerprint compared out of band at joining | Who vouches for every key above |
| The service | TLS, session-signing and its own secrets only | No private key of any member, device or Team |

### Shared rules are an action channel

The accepted design says "Shared rules read by every member's agents". One
member's write then becomes an instruction to the agents on every other
member's devices. That is a way for one member to affect another member's
machine without the relay. Recommended: a shared rule or other instruction
file written by another member is staged on each receiving device, like
[`cortex import`](onboarding-context-import.md), and reaches that member's
agents only after that member accepts it in Studio or the CLI. That is not
limited to files named as rules: agents also read decisions, records and
anything else Cortex points them to, so any shared text an agent loads
automatically is an instruction channel. Recommended: everything another
member writes is staged as shared and unaccepted, shown with its signed
author, readable by the person, and kept out of every automatic load (wakes,
`cortex recall`, obligations, briefs) until the receiving member accepts it,
file by file or by trusting that author for that project. "Nothing in the
Team view acts on another member's device" is true of the relay; for memory
it holds only with this acceptance step.

### Per-loop opt-in against "everyone's projects"

The accepted design says a member's loops appear in the shared view "only
when that member shares them, loop by loop". Read literally, "everyone's
projects" is a default the member would set, not one the Team sets for them.
This design does not change the rule; it lists the choice as
[decision 13](#11-decisions):

- (a) Recommended: keep the member's opt-in, and let the member set it once
  per project ("share every loop in this project with this Team"), new loops
  included, revocable at any time. "Everyone's projects" happens when every
  member says so for their projects.
- (b) A Team-owner setting that shares every member's loops in a Team
  project by default, members opting out. Closer to the owner's words; it
  sends a member's loop state on someone else's decision, which the accounts
  design's "a device is connected only by a person" avoids.

Memory follows the same line ([decision 14](#11-decisions)): a project's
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

- AC6 (proposed): relay R0 to R3, as in [section 5](#5-slices), on the same
  protocol as H8.
- AC7 (proposed): R4 and R5, each after the owner lifts its hold by name.

## 10. Not verified

- Nothing was built or deployed. Every request and duration figure is
  arithmetic from the quoted limits, not a measurement; R0 and R1 must
  measure them.
- Whether WebSocket hibernation is explicitly available on Free: Free has
  SQLite-backed Durable Objects and the pages read put no plan gate on
  hibernation, but none says Free. Durable Object CPU on Free is unsettled
  (10 ms on the Workers page, 30 s on the Durable Objects page). Whether the
  Workers and Durable Objects free request pools are separate, and whether
  requests the WAF blocks count against Workers, were not settled.
- The maximum WebSocket lifetime on Free is not stated beyond the runtime
  update grace period; real disconnect rates were not measured.
- The Durable Objects per-object storage on Free conflicts between pages
  (10 GB in the table, 1 GB in the FAQ); the relay stores almost nothing.
- Whether `setWebSocketAutoResponse` has size limits: not documented on the
  pages read.
- WebCrypto X25519 support on phone browsers: the independent review read
  MDN's compatibility data as Safari 17, Chrome 133 and Firefox 130; not
  re-checked here or tried on a phone. A non-extractable key still lets any
  script at the origin use it.
- Passkeys at a dedicated `github.io` owner origin: a valid relying party ID,
  not tried on a phone.
- Whether GitHub Pages can set response headers; whether a service worker
  outlives a fixed host (a reading of the specification only); whether iOS
  home-screen apps share storage with Safari; whether GitHub's Pages terms
  allow the client of a paid feature. The Pages quote in section 3 is from
  the independent review and was not re-read here.
- Neon's smallest compute size on Free is still the accounts design's
  assumption (0.25 CU).
- Cloudflare's terms were not read, which matters for a separate relay
  account.
- The second-channel digest assumes a notifier channel (BB push or the Grok
  bot) is set up for the person; none is today.

## 11. Decisions

Most consequential first. Each gives the recommendation and the
alternative. The owner took every recommendation on 2026-12-14 ("As
recommended", [decided](#decided-2026-12-14)), after the independent review
had found the first draft not ready as written and confirmed the revision.
Where the review answered the first draft differently (its decisions 2, 6,
7, 10 and 12, now 2, 7, 8, 14 and 16), both positions are shown; it took no
position on free or paid (first draft 8, now 11) and flagged the Pages terms
(now 12). The review agreed with the first draft's 1, 3, 4, 5, 9, 11, 13
and 14 (now 1, 4, 5, 13, 15, 17 and 18; the first draft's 4 and 5 are merged
into 5), adding the abuse controls and the duration correction to the
transport decision.

1. **Build the relay at all, and when?** Recommended: yes; decide this design
   and the before-any-code list now, R0 fixture-only after that, R1 after
   v0.6.0's journey is verified and deployed only after the independent
   review. Alternative: start R1 now, in parallel with 0.6.
2. **Which client may act?** (First draft's decision 2.) The first draft
   recommended a static client on GitHub Pages. The independent review: not
   "GitHub Pages" as written, because every Pages site of an owner shares one
   origin; use a dedicated single-purpose owner and origin, no custom domain
   on the service's DNS, the origin a release constant, no service worker,
   framed use refused, and call it separate-origin, not pinned.
   **Recommended: the review's position**, as section 3 now specifies.
   Alternative: an installed native app (a yearly store fee, and a roadmap
   non-goal reversed).
3. **Accept the separate-origin client in place of the "pinned client"** the
   accounts and remote designs asked for, by name? Recommended: yes, with the
   limit in the AGENTS.md wording. Alternative: keep "pinned" literal, which
   means an installed app before any control.
4. **Pause and stop only through that client too?** Recommended: yes.
   Alternative: allow them from the online Studio page, so a compromised
   service could pause and stop every connected device.
5. **Transport on free plans?** Recommended: Durable Objects with WebSocket
   hibernation, status on change only, the connect check before accept and
   the caps in section 6, one platform binding isolated in the relay module.
   Alternative: polling through the Worker, at about 11 devices for
   10-second latency, or a host of our own, which costs money.
6. **The shared free budget?** Recommended: accept it for the owner-only
   stage, with a relay share cap and an off switch. Alternative: a separate
   free account for the relay, after reading Cloudflare's terms.
7. **Relay resume and approvals, and devices rule 6.** (First draft's
   decision 6.) The first draft: yes, treat them like the tailnet path's and
   amend rule 6. The independent review: yes, but only after the paired list
   resists a same-user edit, and the amendment must cover the tailnet path
   too. **Recommended: the review's position.** Sealed paired lists on both
   paths are a precondition of any resume or approval over the relay; until
   then the relay carries pause and stop only; rule 6 is amended as quoted in
   section 4, which also resolves its conflict with the shipped tailnet
   resume. Alternative: pause and stop over the relay forever; resume stays
   local or tailnet.
8. **AGENTS.md and README wording.** (First draft's decision 7.) The first
   draft: apply the quoted wording when R1 merges. The independent review:
   settle it before R1 starts, so lanes build to it, with the client-host
   limit stated. **Recommended: the review's position**; the wording in
   section 4 now names that limit. Alternative: apply it when R1 merges.
9. **Pairing expiry?** Recommended: 90 days, after which the client can do
   nothing, pause and stop included, until re-confirmed at the device, so a
   kept client key loses every power at expiry. Alternative: pause and stop
   continue after expiry until revoked, which leaves a kept key that
   restriction-only power for good; or no expiry, revocation only.
10. **iOS install flow?** Recommended: home-screen install first, pairing from
    inside it, decided by R0's phone check. Alternative: Safari tabs, with a
    re-pair at the device after a quiet week.
11. **Free or paid?** Recommended: free for one person's own devices while it
    fits free plans, with per-account caps; the tier decided at the public
    preview. Alternative: Pro only, as the tiers table lists it.
12. **GitHub Pages for a paid tier's client.** (Raised against the first
    draft's decision 8.) The independent review took no position on free or
    paid but flagged that GitHub's Pages limits exclude running an online
    business. Recommended: read GitHub's Pages terms before the relay joins
    any paid tier, and move the client to another free static host whose DNS
    the service does not control if they do not fit. Alternative: decide the
    host now.
13. **Team sharing default:** (a) recommended, the member shares per project,
    new loops included; (b) a Team-owner default with member opt-out.
14. **Team memory.** (First draft's decision 10.) The first draft: per
    project, personal rules stay personal. The independent review: as
    recommended, plus signed writes and local acceptance of shared rules.
    **Recommended: the review's position**: per project, by whoever controls
    that project's Cortex, every write signed by the writing device, and
    nothing another member wrote reaches any automatic agent load (rules,
    decisions, records, recall, wakes, briefs) until the receiving member
    accepts it. The review's follow-up made that memory scope a precondition.
    Alternative: all of a member's memory shared, applied on arrival.
15. **Is the relay program itself open, and one protocol with H8?**
    Recommended: one protocol; the protocol, the device side and the client
    are public; the hosted relay stays closed as decided, and a minimal
    self-hostable relay is a later slice. Alternative: protocol public only.
16. **Seal Team state to Team keys?** (First draft's decision 12.) The first
    draft: yes, read in the separate client. The independent review: not
    until member device sealing keys are attested; until then sealing
    protects only against a leaked database and puts a Team key at the client
    origin. **Recommended: the review's position**: not until the signed Team
    device list exists, with each entry signed by the owner and the member and
    the owner key's fingerprint compared out of band (a precondition the
    review's follow-up added), then yes. Alternative: the masked, service-readable
    push, as for one person.
17. **Actions on another member's device?** Recommended: none, not even
    pause. Alternative: the loop's owner allows named teammates to pause that
    loop.
18. **Answering and the chat surface over the relay?** Recommended: held,
    each lifted by name when R3 is live. Alternative: lift answering now, so
    R4 follows R3 without another decision.

## What the independent review changed

An independent review of the first draft (head `e33d281a`) found the
protocol core sound against the relay service and the design not ready as
written. Each finding and where it is answered:

| Finding | Answer |
| --- | --- |
| H1: a `github.io` origin is shared by every Pages site of the owner; a custom domain on the service's DNS returns the client to the service | [What "dedicated" has to mean](#what-dedicated-has-to-mean); origin a release constant; decision 2 |
| H2: a client-host compromise during pairing persists after the fix; service workers may too | [What a compromise of the client host does](#what-a-compromise-of-the-client-host-does); no service worker; pairing expiry; per-action notification; decision 9 |
| H3: Team sealing keys unattested; group key gives no authorship; shared rules drive other members' agents | [Whose keys, and who vouches for them](#whose-keys-and-who-vouches-for-them); [shared rules](#shared-rules-are-an-action-channel); decisions 14 and 16 |
| I1: the paired list is unsealed JSON a same-user process can extend, on the tailnet path today | [Pairing](#pairing-local-once-per-client); threat model; decision 7 |
| M1: framing and `topOrigin` | [Passkey checks](#passkey-checks-end-to-end); no framing |
| M2: iOS deletes storage after seven quiet days | [iOS storage](#ios-storage); decision 10 |
| M3: duration binds before requests; abuse | [Section 6](#long-lived-connections-recommended); decisions 5 and 6 |
| M4: one user handle overwrites credentials across devices | Pairing step 4 |
| M5: prologue, empty first message, per-client isolation, no ChaCha in WebCrypto | [Sessions](#sessions); AES-GCM |
| M6: caps, revocation and deletion reaching the objects | Section 6, "Caps, revocation and deletion without the database on the relay path" |
| M7: a build digest is not evidence | Section 3, information only |
| M8: "pinned" substitution, AGENTS wording, rule 6 conflict, H8 and AC6 one protocol, R4 marker wording | Decisions 3, 7, 8 and 15; R4 row |
| M9: GitHub Pages terms for a paid tier | Decision 12 |
| L1 to L6: addresses, lock-out by a stolen phone, no re-key, `serve` only while run, typed code, R1's status scope | Section 2 and the threat model |

The reviewer confirmed that revision and raised eight smaller items, answered
as follows:

| Item | Answer |
| --- | --- |
| 1: the pairing client has no connect token | Pairing step 2: a separate single-use pairing connect token in the fragment, registered with the relay object before the QR shows |
| 2: the service-worker check protects nothing against a malicious worker; the iOS exemption lengthens a planted one | Section 3: stated; the incident runbook is the only remedy |
| 3: the device notification is unseen by a person who is away | Section 2: also sent through the person's notifier channel |
| 4: the Team root of trust, and an owner listing a device under a member's name | Section 8: out-of-band fingerprint comparison; each entry also signed by the member |
| 5: any shared text an agent loads is an instruction channel | Section 8: nothing another member wrote reaches an automatic load until accepted |
| 6: pause and stop outlive expiry | Pairing expiry now ends everything until re-confirmed |
| 7: refused upgrades still spend budget | Section 6: stated |
| 8: the M6 row named the wrong heading | Fixed |
