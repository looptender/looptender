# Studio remote access, slice 1: private network and passkeys

Status: decided on 2026-12-07; the core is built (see [Studio from your phone](../studio-remote.md) for what works today). It refines
[Remote access in the Studio design](own-interface.md#remote-access) into a
first slice. Every decision at the end was taken as recommended, option (a)
in each case.

Goal: a person who runs Looptender on their own machine opens Studio on their
phone, anywhere, sees their loops and answers what needs them, with the same
guarantee as at the desk: an agent on the machine cannot approve in their
place. Remote is off until the person turns it on, and it never reaches the
public internet.

In glossary terms a phone or another computer that signs in is a
[device](../glossary.md) with the panel role only. Below, "paired device" means
one passkey registered for such a device.

## What slice 1 covers

| Part | In slice 1 |
| --- | --- |
| Pairing | Enable remote, pair a device with a passkey, list and revoke paired devices, from a local person session |
| Transport | HTTPS on the person's tailnet through `tailscale serve`; detection and status of Tailscale; no public exposure |
| Sessions | Passkey sign-in gives a remote session; person-only actions need a fresh passkey check each time |
| Safety | Threat model below, rate limits, an audit record of every remote action |
| Phone layout | Layout A's bottom tabs at 390 px |
| Relay | Design only, at the end of this page |

Not in slice 1: a hosted relay, grants from a remote device, account sign-in
or account changes from a remote device, Ask from a remote device, and several
machines in one view.

## How it fits the core

The core stays on loopback. Studio's local address keeps working exactly as it
does today. Remote adds a **second loopback listener**, the remote listener,
which is the only thing `tailscale serve` forwards to.

- Every request on the remote listener is remote, whoever sends it. A process
  on the machine that connects to it directly is treated like any tailnet
  peer: it needs a passkey session, and a person-only action needs a fresh
  passkey check. This is what makes forged forwarding headers worthless.
- The local one-time open link, the local person session and the local
  presence helper are never available on the remote listener, and a remote
  session cookie is never accepted on the local listener.
- The remote listener serves Studio's pages and the same `api/v2` routes,
  filtered to the actions in the table under [Sessions](#sessions).
- The remote listener starts only while remote is enabled, and stops when it is
  disabled or the core shuts down.

New files, all separate from `state.json` and ignored by older builds, each
with its own version field, mode `0600`, in the core's configuration
directory:

| File | Holds |
| --- | --- |
| `remote.json` | enabled, the remote listener port, the public host name (the passkey relying party), the allowed tailnet logins |
| `remote-devices.json` | for each paired device: its name, credential ID, public key, signature counter, whether the passkey is synced, when it was paired, last used and revoked |
| `remote-audit.jsonl` | one line per remote action, appended, rotated by size |

Sessions and challenges are kept in memory only: restarting the core signs
every remote device out.

Passkey verification and the device registry live in the core. Studio (the
`looptender-studio` module) renders the pairing, sign-in and confirm screens
and calls the browser's WebAuthn API with a little plain JavaScript; it never
decides whether an assertion is valid. The core uses a maintained, standard
Go WebAuthn library (`go-webauthn/webauthn`, BSD-3-Clause) rather than its
own CBOR and signature code; adding it goes through the usual dependency and
notice review.

## Pairing

1. **Enable.** In a local person session, Studio's Devices page shows whether
   Tailscale is present (see [Transport](#transport)). The person turns remote
   on. The core writes `remote.json` with the tailnet host name and the tailnet
   login that owns this machine, and starts the remote listener.
2. **Start pairing.** The person names the device ("Example phone") and
   presses Pair. Local Studio shows a QR code and a link:
   `https://<machine>.<tailnet>.ts.net/pair#<code>`. The code is 128 random
   bits, single use, valid for five minutes, and only one is open at a time.
3. **Create the passkey on the device.** The device opens the link over the
   tailnet. The pairing page asks the browser to create a passkey for the
   public host name with user verification required, resident key preferred
   and attestation `none`. The code travels in the request body, never in a
   URL the browser sends to the core.
4. **Confirm locally.** Local Studio shows the new device's name, the browser
   it reported and a six-character comparison code that both screens display.
   The person checks that they match and presses Add, which asks for the
   local presence check (Touch ID or password). Pairing grants authority, so,
   as for every grant, a click alone is not enough; where the presence helper
   is unavailable, pairing is refused and says why.
5. **Done.** The device is listed. It can now sign in.

A device cannot pair itself from the remote side, and pairing cannot start on
the remote listener.

**List and revoke.** The Devices page lists each paired device with its name,
when it was paired and last used, whether its passkey is synced across the
person's other devices, and its open sessions. Revoke takes effect at once and
ends that device's sessions. Revoking removes authority, so it never asks for
a presence check, and a remote session may revoke any paired device including
itself (for a lost phone, from another one). **Turn remote off** is on the
same page and as `looptender studio remote off` from a terminal: it stops the
remote listener, ends every remote session and keeps the paired devices for
next time.

## Transport

- **Detection.** The core reads `tailscale status --json` (its structured
  output only): whether Tailscale is installed and running, this machine's
  MagicDNS name, whether HTTPS certificates are enabled for the tailnet, and
  the login that owns the machine. Each missing step is shown with the exact
  thing to do. An unreadable answer is "unknown", never "ready".
- **Serving.** The person runs the one command Studio shows, for example:

  ```sh
  tailscale serve --bg --https=443 http://127.0.0.1:47613
  ```

  Tailscale terminates TLS with the tailnet's certificate and forwards to the
  remote listener. Looptender does not run this command itself: exposing the
  machine is the person's act, as installing and starting looptender are.
- **No public exposure.** The core reads `tailscale serve status --json` and
  shows whether the remote listener is served. If the serve configuration
  for that port has Funnel (public internet) on, the remote listener refuses
  every request with a page that says so, until Funnel is off.
- **Who may connect.** `tailscale serve` adds the tailnet login of the person
  connecting. The remote listener refuses a request whose login is not in the
  allowed list, which starts as the machine owner's login. This only narrows
  who reaches the sign-in page on a shared tailnet; it is not trusted for
  anything else, because a local process could set the same header.
- **Host and origin.** The remote listener answers only for the public host
  name, and every state-changing request must carry `Origin:
  https://<public host>`.

## Sessions

**Sign-in.** The sign-in page asks for a passkey assertion with user
verification over a fresh single-use challenge (32 random bytes, two minutes).
The core checks the relying party ID, the origin, the user-verified flag, the
credential against the paired devices (not revoked) and the signature counter.
It then sets a session cookie: `__Host-lt_remote`, `Secure`, `HttpOnly`,
`SameSite=Strict`, path `/`, 256 random bits. The session records the device,
the tailnet login and the time.

A session ends after 30 minutes without a request, 12 hours after sign-in,
when its device is revoked, when remote is turned off, when the core restarts,
or when a request arrives with a different tailnet login from the one it
signed in with.

**What a remote session may do:**

| Action | Remote session alone | Fresh passkey check | Not remote in slice 1 |
| --- | --- | --- | --- |
| View overview, loops, work, accounts, memory, skills | yes | | |
| Pause, stop, reject a handoff request, revoke a device, sign out | yes | | |
| Resume, approve a handoff request, answer a needs-you question | | yes | |
| Grants (enroll, advance, re-enroll) | | | refused |
| Pair a device, turn remote on, account sign-in or changes, routes, send allowance | | | local only |
| Ask | | | off |

Restricting actions need only the session, as they do locally. Every
person-only action needs a **fresh passkey check**: `prepare` returns the
review as it does today plus a challenge bound to the review's digest, the
session, the loop and the action. `confirm` carries a user-verified assertion
over that challenge from the same paired device that signed in. The core
checks it, checks that the review is unchanged, applies the change once, and
discards the challenge whatever the outcome. The session cookie never confirms
a person-only action by itself. This is the remote counterpart of the local
presence check.

Grants stay refused from a remote device even when the local presence helper
exists: the local helper proves presence at the machine, and slice 1 does not
claim more for a phone. Allowing them is a later decision.

## Threat model

| Threat | What stops it | What remains |
| --- | --- | --- |
| An agent on the machine | It cannot open a local person session, so it cannot pair. On the remote listener it has no passkey, so it can neither sign in nor confirm. | It can try sign-ins, which the rate limits slow and the audit records. |
| A stolen session cookie | `HttpOnly`, `Secure`, `__Host-`, short lifetime, bound to the tailnet login. With it alone a thief can view and pause or stop. | Viewing and restricting until the session ends or the device is revoked. No resume, approval or grant. |
| A lost or stolen device | The passkey needs the device's own unlock (user verification). Revoke from local Studio, another paired device or the terminal. | A synced passkey also lives on the person's other devices with the same account; revoking it removes it from all of them for Looptender. |
| Replay | Challenges are single use, expire in two minutes and are bound to the session; an approval challenge is also bound to the review's digest, loop and action. The signature counter must increase when the authenticator uses one. | Many synced passkeys always report a counter of 0; for those the counter adds nothing and the single-use challenge carries the weight. |
| Cross-site request forgery | `SameSite=Strict`, an exact `Origin` check, a per-session form token in every server-rendered form, no state change on GET. | None known. |
| A tailnet peer that is not the person | The allowed-login list, then a passkey. | A peer under the person's own login (for example a shared family machine) reaches the sign-in page; it still needs a paired passkey. |
| Public exposure by mistake | Funnel is detected and the remote listener refuses everything while it is on. | A person who forwards the port some other way is outside slice 1; the documentation says not to. |
| A misleading page | Studio's code reaches the phone over the tailnet's TLS from the core, unaltered. | A browser extension on the phone could alter the page; that is the phone owner's trust boundary. |
| Guessing a pairing code | 128 bits, single use, five minutes, one at a time, and a local presence check to finish. | None known. |

**Rate limits.** Sign-in and pairing: 10 attempts a minute for each tailnet
login and each connection address; after 20 failed assertions in an hour,
remote sign-in stops for 15 minutes and local Studio shows that it did.
Confirms: 30 a minute per session. Open event streams: 4 per session.

**Audit.** Every remote action is recorded in `remote-audit.jsonl`: the UTC
time, the paired device's name, a short hash of its credential ID, the tailnet
login, the action and loop, and the outcome (done, refused with the reason, or
failed). That covers sign-in (and each failure), sign-out, every POST, every
revoke and turning remote on or off. Page views are counted per session rather
than recorded one by one. A change made remotely is also recorded in the
control record with origin `studio-remote` and the device's name. Local Studio
shows the recent audit on the Devices page. The audit never holds a challenge,
cookie, code, key or request body.

## Phone layout

At 390 px wide, Studio uses layout A's phone form: a top bar with the machine
name and a needs-you count, and bottom tabs **Overview · Work · Accounts ·
More**, where More holds Memory, Skills and Devices. Ask is hidden on a remote
session in slice 1.

- Needs-you items are first on Overview. Opening one shows the full review in
  a sheet, with **Confirm with passkey** as the only primary button and
  Reject or Cancel beside it.
- Pause and stop are one tap plus a confirm sheet, with no passkey prompt.
- A remote session shows a small "Remote · Example phone" label in the top
  bar, so the person always knows which mode they are in.
- Touch targets are at least 44 px, the bottom bar respects the safe-area
  inset, and nothing scrolls sideways at 320 px.

## Later, design only: an end-to-end encrypted relay

For a person without Tailscale. Not built in slice 1, and whether it is free
or part of a paid plan is the owner's decision.

- The core keeps one outbound connection to the relay. The relay forwards
  opaque frames between a core and the devices paired with it and nothing
  else, under per-account device, connection and bandwidth caps.
- Pairing is local, as above, by QR code. The code carries the relay address,
  the core's long-term public key and a single-use secret. The device and the
  core then run a mutually authenticated key exchange (X25519 with a
  standard Noise pattern) and talk over an encrypted channel the relay cannot
  read; the relay holds no keys.
- The relay must not be able to change the page the person approves on, so
  control over the relay needs Studio's code pinned on the device (an
  installed app), not loaded from the relay. A browser tab through the relay
  gets read-only status only.
- Passkey checks are unchanged: the core verifies them end to end, with the
  relay's host as the relying party, so approvals still need the person's
  device and its unlock.

## Decisions

Decided on 2026-12-07: option (a) for all ten, as recommended. Studio has no
button that runs `tailscale serve`.

1. **Transport.** (a) `tailscale serve` in front of a second loopback
   listener, recommended: the core never binds a network interface or holds a
   certificate key. (b) The core listens on the Tailscale address with a
   certificate from `tailscale cert`, renewing it itself.
2. **Who runs `tailscale serve`.** (a) Studio shows the exact command and
   checks the result, recommended: exposing the machine stays the person's act.
   (b) A button in a local person session runs it, after a presence check.
3. **Pairing needs the local presence check.** (a) Yes, recommended: adding a
   device grants authority, and the owner's rule is a click plus Touch ID or a
   password; pairing is unavailable where the helper is not. (b) A local person
   session click and the comparison code only.
4. **Synced passkeys.** (a) Accept them and show "synced" on the device,
   recommended: phones' built-in passkeys sync, and refusing them refuses
   most phones. (b) Accept only device-bound passkeys.
5. **Signature counter.** (a) Require an increase only when the authenticator
   reports a non-zero counter, recommended; this corrects "a signature counter
   that has moved forward" in the Studio design, which synced passkeys cannot
   meet. (b) Refuse authenticators that report 0.
6. **Remote actions in slice 1.** (a) As in the table above, recommended:
   view, pause, stop and reject with a session; resume, approve and answer
   with a fresh passkey check; grants refused; account changes, routes,
   pairing and Ask local only. (b) Also allow account and route changes with
   a fresh passkey check.
7. **Session lifetime.** (a) 30 minutes idle, 12 hours absolute, memory only,
   recommended. (b) Longer sessions kept across restarts, which needs a
   persisted session store.
8. **Tailnet login allow-list.** (a) On, starting with the machine owner's
   login, recommended. (b) Off: any tailnet peer may reach the sign-in page.
9. **WebAuthn library.** (a) `go-webauthn/webauthn`, recommended: standard,
   maintained, BSD-3-Clause. (b) Our own verification over the Go standard
   library and a CBOR decoder.
10. **Relay.** Design only in this slice, as above; free or paid is the
    owner's call and is not part of slice 1.

## Acceptance for the build

The build pull requests (core, and Studio for the screens) are accepted when:

- With remote off, nothing listens beyond today's loopback address.
- Pairing works end to end against a fixture authenticator in tests, and is
  refused without the presence check, on the remote listener, with an expired
  or reused code.
- A remote session can pause and stop but cannot resume or approve without a
  fresh assertion; a replayed, expired, wrong-digest, wrong-device or
  not-user-verified assertion is refused; a grant is refused remotely.
- A local person session cookie is refused on the remote listener and the
  other way round; a forged tailnet login header on the remote listener gains
  nothing.
- Funnel on the served port makes the remote listener refuse everything.
- Every remote action appears once in the audit, with nothing secret in it.
- The phone layout passes at 390 px and 320 px in the Studio browser tests.
- A person signs in from a real phone over a real tailnet and approves one
  fictional loop's resume; until then live acceptance is recorded as open.
