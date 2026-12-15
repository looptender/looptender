# Security review before wiring relay pause and stop

**Keep R1 disconnected.** The [R0 fixtures](../relay-r0.md) establish how
two endpoints exchange sealed messages. R1 would let a phone change a real
loop and see real status. The device must decide whether to act, on which
loop, and what result it can report. A successful exchange alone answers
none of those questions.

This review uses the public tree at `256e8c2f`. The device and client code
is unchanged since #1171 merged as `67ca5671`.
It extends the [online Studio review scope](accounts-and-online-studio.md#independent-review-before-any-deployment)
to the [relay](relay.md#4-threat-model) and the client publisher. It grants
no authority to implement, publish or deploy. The checks below describe
evidence to require from R1. No production wiring or hosting configuration
has been verified here.

## Before connecting a control

Follow the [slice order](relay.md#5-slices). First verify the v0.6.0 journey,
obtain independent review of this assessment and record who owns the
dedicated client origin and relay address. Establish the phone behaviour
below at the chosen origin under separate authorization. Keep the online
Studio read-only for loops.

Settle the [proposed wording in section 4](relay.md#what-happens-to-the-service-can-never-cause-an-action-on-a-device)
with the owner before R1 starts. The following statements need agreement.

- **AGENTS.md, Engineering.** The service alone cannot act. The device
  accepts only sealed messages from a client paired locally with presence.
  Anything beyond pause and stop needs fresh passkey verification of the
  reviewed action on the device. The relay can delay, drop or refuse
  messages but cannot read, forge or replay them successfully. The client
  publisher is separate and can mislead people. Pairings made during a
  compromise last until expiry or revocation. The person starts the
  outbound connection. Nothing listens locally for the service. Team
  membership grants no control.
- **README.** Replace the absolute statement about service replies with
  the distinction between a service acting alone and a device verifying
  a paired client's sealed request, including the passkey rule.
- **Roadmap and devices rule 6.** The relay is opt-in per device. The
  proposed exception for clearing a hold requires a paired client and a
  fresh user-verified passkey assertion. R1 grants no such exception.

Settle the corresponding service rules and threat model separately in
the private repository before wiring.

Three differences between the fixture and a real device determine where
to place the checks.

1. **Which actions exist.** [Device.handle](../../internal/relay/device.go)
   accepts `prepare` and `confirm` as well as `pause` and `stop`.
   [The client library](../../web/relay-client/client.js) exercises those
   later actions too. Give R1 its own device-side allowlist before dispatch.
   Separate pairing, session setup, status and revocation from loop controls.
   The only loop mutations are pause and stop. Reject an unknown kind,
   fields inconsistent with the kind, and every later action before a
   review, challenge or write. Exercise this through the real receiver with
   a paired test client, even when no button offers the action.
2. **Which loop.** R0 checks for a nonempty loop string. Resolve an opaque
   reference on the device against the current permitted set at the point
   of use. Never accept a path, display name, ordinal or account claim as a
   selector. Test duplicate names, a stale view after removal or replacement,
   a reference from another device and a change of masking during a session.
   Each must leave every unintended loop untouched. Under
   [counts masking](../cloud-protocol.md#masking) there are no loop rows
   and therefore no references with which to select a loop.
3. **What succeeded.** R0 appends an in-memory action and returns
   `OutcomeDone`. Its duplicate map also lives in memory. Use the local
   control path with its existing locking and stop precedence. Bind a
   request to the paired key, message ID, target and action through expiry.
   Preserve the result across reconnect and restart. A conflicting reuse
   must fail. After an interrupted write with an unknown result, reconcile
   against local state or show it as unconfirmed. Never repeat it blindly.
   Test a lost acknowledgement, a restart on either side of the write,
   local stop racing pause, and a later local resume before a delayed
   duplicate. Check the saved control and audit, not just the reply.

### Owner decision on masking

Masking limits what the hosted service sees in a push. Relay status is
sealed to the paired phone, so applying the same limit to the phone's view
and controls is a separate decision. Until decided, apply the same masking
to the phone. At counts only, show counts, offer no loop controls and
reject previously visible references on the device. Device-wide **Pause
all** and **Stop all** could work without references, but would affect
loops the person cannot inspect. Leave both unavailable unless explicitly
approved. Test the transition to counts with an already connected phone.

## Threats at the device and phone

Test names prefixed with `TestR1` below describe proposed acceptance tests.

### A compromised relay or network path

The relay can interrupt, delay and observe traffic. It may lie on the
online page. Keep the device connection outbound over TLS, started only
while a person runs it. No listener, automatic start or dependency on
the relay for local controls. A fresh, purpose-bound device signature and
a client's connect token admit sockets only. Neither authorizes an action.

Keep [Noise](../../internal/relay/noise.go) bound to protocol version, relay
and routing ID. Require the empty first message and a valid transport frame
before sending status or acting. Repeat the cases from `TestWrongPrologue`,
`TestDataInTheFirstHandshakeMessage`, `TestHostileRelay` and
`TestAJunkClientOnTheSameDeviceSocket` through the integrated transport.
Verify a bad channel cannot close another, delayed controls expire within
ten minutes of issue, and an unavailable relay cannot block local stop.
Match the sealed acknowledgement to the outstanding request. On loss,
show “sent, not confirmed” and mark cached status stale.

A relay can withhold status while keeping the socket open. Include the
device's observation time inside every sealed status frame. Show the age
on the phone, updating it locally even when nothing changes. A socket
event must never refresh that age. Show unknown freshness for implausible
clock skew. In `TestR1WithheldStatus`, hold back an update, advance the
phone clock with the connection open and then deliver the delayed frame.
Verify that age reflects observation time even on arrival. Keep status
traffic limited to changes.

### A photographed pairing link or an interrupted pairing

Only a local person can enable or pair. Refuse remote, BB and supervised
requests. The session markers are cooperative. Keep the device private key
in the OS keychain. Register only the hash of the independent single-use
connect token before displaying the link. Keep the pairing secret inside
the fragment and local handshake. Clear the fragment promptly and keep
it out of history, diagnostics, referrers and error text.

Require the five-minute window, typed comparison code, local presence
and unique passkey handle per pairing. Recheck expiry and pending identity
when presence returns. In R0, `ConfirmPairing` reads the clock before the
presence call. Test a prompt left open past expiry, cancellation, two
simultaneous attempts, a wrong code, and interruption between local save
and token registration. No incomplete pairing may act. A failed or
uncertain exchange must not silently create fresh authority.

### A presence prompt blocking revocation

R0 calls the presence callback under the device lock in both
`ConfirmPairing` and `Reconfirm`. Run every person prompt outside that
lock. Revocation must never wait for a prompt. After reacquiring the lock,
check the identity, expiry and revocation state again before committing.
In `TestR1PresenceDoesNotBlockRevokeOrPause`, block each callback in
turn. Revoke one client and pause a fictional loop from another. Both
must finish before the prompt returns. A late confirmation must neither
restore a revoked client nor accept a superseded pairing.

### A compromised publisher, framed page or persistent service worker

The [page](../../web/relay-client/app.js) generates a key for a pairing
exchange. It does not yet persist it. Before trusting a stored key, verify
the [dedicated origin](relay.md#what-dedicated-has-to-mean) has a single
publisher, reviewed releases from a protected branch and no other project
able to publish there. Check DNS, recovery access and publishing permissions
are outside the hosted service's control. Fix the exact origin, relying
party and relay destination in reviewed releases. Require the restrictive
[page policy](../../web/relay-client/index.html), no third-party resources
and no service worker.

Exercise the [page refusals](../../web/relay-client/guard.js) in a frame
and with a registered worker. Verify the device independently rejects
wrong origins, `crossOrigin` and `topOrigin` at registration. Pause and stop
have no fresh assertion. A page guard cannot restrain a publisher who can
replace that guard. A changed bundle can use a stored non-extractable key,
and a hostile bundle at pairing can keep a key and supply a software
credential. R0 records that limit in
`TestKnownLimitASoftwareKeyRegisteredAtPairingIsTrusted`.

Rehearse loss of publisher trust. Stop distribution, identify pairings
made or used during the affected window, revoke them at the device, clear
affected site data and restore trusted delivery before pairing again.
If the window is unknown, treat all pairings as affected. A displayed
build digest cannot prove what code ran.

On real iOS Safari and Android Chrome, verify X25519, AES-GCM, passkey
creation and user verification, sync behaviour, key persistence after
relaunch and pairing a second device. On iOS install to the home screen
first, scan inside it and check storage isolation from Safari. Loss of
storage requires local pairing again. Never silently recover a key from
the service.

### A stolen phone or a process running as the local user

An unlocked paired phone can pause, stop and revoke other clients. Show
pairing dates, expiry, last connection and last action locally. Identify
clients by key even when names collide. Enforce the 90-day expiry during
open sessions and on reconnect. Only local presence can extend it.
Revocation needs no prompt. Persist it, end every affected session and
reject queued work before relying on relay cleanup. Test simultaneous
revoke and dispatch, a disconnected relay and restart with the old key.

Provide a local **Revoke all relay clients** operation that needs neither
presence nor a connection. In `TestR1LocalRecoveryAfterLockout`, disconnect
the relay, revoke all locally and restart the device process. Restore the
connection and verify every old key is refused. Pair a fresh client at
the device with presence and verify only that client can act.

### A paired client flooding the device

Enforce a device-side action rate per paired key across all its sessions.
The relay is untrusted and cannot enforce this for the device. Reject
excess requests before control writes and bound the record of refusals.
Audit each accepted action. Combine repeated rate-limit notices for the
same key into one summary per window with a count, keeping each accepted
action's notification. In `TestR1ClientActionRate`, exceed the limit across
two sockets and reconnect. Check the write, audit and notification counts,
that another client can still pause, that local stop and revocation remain
available, and that the limit resets when the window ends.

The unsealed list cannot prove that every entry came from a person.
Document the same-user limit for R1. Keep resume and approvals unreachable
until both pairing paths implement the [presence-gated seal](paired-list-integrity.md)
and verify the lists on every load. A passing [spike](paired-list-seal-spike.md)
alone is insufficient. R2 also needs live R1 and tailnet phone acceptance.
Handoff approvals wait for live R2. No relay slice grants team controls.

## Threats at the service boundary

| Threat | Required behaviour and evidence |
| --- | --- |
| Stolen sign-in or browser session, malicious team member | Derive ownership from the authenticated session or device. Check it on every registration, lookup, revocation and deletion. Preserve the existing browser protections. Exercise two fictional accounts with overlapping labels. Neither may affect the other's sockets or records. A stolen session may still expose that account's push data and restrict its access. It can never pair or authorize a loop action. |
| Revocation or deletion interrupted across stores | Follow [the service order](relay.md#long-lived-connections-recommended). Block new admissions, close sockets and erase relay authority before database completion. Interrupt each step, including an in-flight registration and a database outage. Reconcile without reopening access, report partial deletion honestly and verify all records are gone after recovery. A compromised relay may ignore its own switch, so local revocation remains essential. |
| More status than the person chose | Send only changes within the [push field list](../cloud-protocol.md), sealed to an authenticated client. Compare the decoded result at each masking level with the allowed fields. Include archived loops and a changed local setting. Exclude prompts, hold text, accounts, paths, credentials and raw Studio snapshots. Verify no status before authentication, after expiry or after revocation. |
| Secrets or metadata in logs | Inspect synthetic errors, upgrade headers, traces and retention settings across the whole path. Never log tokens, fragments, payloads or raw addresses. The relay sees addresses in transit, routing relationships, timing and padded sizes. Limit retained network identifiers to the design's short-lived keyed hashes. Record these limits even when every frame is sealed. |
| Resource exhaustion | Validate admission before accepting sockets. Bound frames, queues, message rates, concurrent sockets per device and account, and daily usage. Check concurrent admissions, malformed traffic, idle hibernation, wake and the relay-only off switch. Measure duration and requests under an authorized free-plan trial. Rejected upgrades still cost requests and shared quota exhaustion can take the online page down. Local operation must continue. |

## Evidence before deployment and after activation

Before deployment, an independent reviewer who neither wrote nor briefed
the implementation must inspect the exact device, client and service
revisions, their configuration and publishing permissions. Record each
finding, its fix and retest, or explicit written owner acceptance. Keep
private evidence with the private implementation. Check that turning the
relay off leaves push and local controls usable. Deployment requires a
separate owner decision.

After authorized activation, use a fictional loop with the tailnet off and
a phone on mobile data. Pause and stop it, verify the actual saved states,
and compare each result with the device's `remote-audit.jsonl` entry
(origin `studio-relay`), local notification and configured notifier.
Exercise an unavailable notifier and a failed audit write. Surface missing
evidence without repeating the action. Inspect relay records for metadata
only. Revoke the phone while connected and verify immediate loss of access,
including after reconnect. Record build identities, dates, observed results
and gaps without identifiers or message contents. Until then R1 remains
unverified.
