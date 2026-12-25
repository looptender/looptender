# Relay R0: the fixture spike

In the source from v0.6.0, and not wired to anything. This page records slice R0 of the
[relay design](design/relay.md#5-slices): the protocol, the client bundle and
the fixtures, built and tested with no relay deployed, no account, no domain
and no site. No loop can be paused, stopped or resumed by this code: the
device engine only records what it would have done.

## Where the code is

| Part | Where | Public |
| --- | --- | --- |
| Protocol and device engine | `internal/relay` in this repository (Go, standard library plus the WebAuthn library the tailnet path already uses) | Yes |
| Client bundle | `web/relay-client` in this repository (plain JavaScript modules over WebCrypto, no dependencies, no build step) | Yes |
| Relay under the local emulator | `looptender-cloud`, a separate pull request | No, as decided |

The client origin is a fixture constant, `https://client.example.test`, and
so is the relay host, `relay.example.test`: the page's Content Security
Policy allows connections to that host only, and the client refuses a
pairing link that names another relay. Choosing the real origin, the relay
host and their owner stays with the owner.

## The protocol as built

- **Handshakes:** `Noise_IKpsk2_25519_AESGCM_SHA256` for pairing and
  `Noise_IK_25519_AESGCM_SHA256` for sessions, implemented twice, in Go and in
  JavaScript over WebCrypto, and both checked against the published
  [cacophony](https://github.com/haskell-cryptography/cacophony) vectors for
  those two protocols (public domain, in `internal/relay/testdata`).
- **Prologue:** `looptender-relay/1`, the relay address and the device
  routing ID, separated by zero bytes.
- **Frames:** a two-byte length, the message as JSON and zero padding, so
  each sealed frame is exactly 1, 4 or 16 KiB. The device refuses a
  transport frame of any other size before decrypting it. Both the Go device
  and the JavaScript client refuse unknown fields and non-zero padding.
- **No rekeying.** A session keeps the keys from its handshake until it
  ends. With a 64-bit nonce and sessions of minutes this is not a limit; both
  implementations refuse to use the last nonce rather than wrap.
- **Pairing link:** `v`, `r` (relay), `d` (device), `k` (device static key),
  `p` (pre-shared key, 32 bytes) and `t` (pairing connect token, 16 bytes,
  generated apart from the key), each once.
- **Messages:** `hello`, `pause`, `stop`, `prepare`, `confirm`, `pair-begin`
  and `pair-finish` from the client; `ack` and `options` from the device.
  Pause and stop live at most ten minutes, `prepare` and `confirm` two.
- **Challenge:** SHA-256 over the review digest, the loop, the action, the
  client's static key, the session's handshake hash and a fresh nonce.
- **Passkeys:** the device checks the relying party and origin exactly,
  refuses `crossOrigin` and `topOrigin`, at pairing and at every
  confirmation, requires user verification and the credential and user
  handle registered for this pairing, and requires the signature counter to
  rise unless it stays zero (synced passkeys report zero). Each challenge is
  used once, so a passkey whose counter stays zero still approves once. Each
  pairing gets its own user handle, the creation options exclude this
  device's existing credentials, and a credential this device already holds
  is refused at pairing.
- **Duplicates and names:** message IDs are remembered per client, so one
  client cannot mark another's message as a duplicate. Revoking and
  re-confirming name a client by its static key, not its display name, which
  need not be unique.
- **Pairing messages** have no lifetime or duplicate check of their own;
  the five-minute pairing window, the single `pair-begin` and the typed code
  bound them.
- **Connect token for the relay:** the client offers the WebSocket
  subprotocols `looptender-relay.v1` and `lt-token.<token>`, so the relay can
  check the token before it accepts the socket. The relay side is the
  `looptender-cloud` pull request.

## Fixtures

Each fixture leaves the device taking no action, and each was checked by
removing the check it relies on and seeing a test fail. The removals, all
caught, each run against `go test ./internal/relay` (which runs the
JavaScript tests too):

- Go device, sessions: cross-origin allowed at confirm; user verification
  not required at confirm; data allowed in the first message; revoked or
  expired keys allowed at the handshake; expiry not checked during a
  session; a bad frame closing every channel; the prologue ignored; the
  challenge not bound to the session; message lifetimes not checked
  (all of them at once); confirm lifetime and challenge expiry not checked
  (both together); message IDs not remembered; the review digest not rechecked at
  confirm; a challenge kept after use; the signature counter not checked;
  revoke leaving open sessions; duplicates counted across clients;
  re-confirm by name; revoke by name; transport frames not size-capped.
- Go device, pairing: one user handle for every pairing; no exclude list;
  the pairing link reusable; the typed code not compared; a wrong code
  keeping the pairing; `pair-begin` repeatable; a credential this device
  already holds re-registered; cross-origin allowed at pairing; user
  verification not required at pairing; re-confirmation without presence.
- JavaScript client: a framed page allowed; a service worker allowed;
  unknown fields accepted; the last nonce reused; a pairing link to another
  relay accepted; the Content Security Policy allowing any `wss:` host.

Not caught, and why: changing the top-origin mode to Auto, at pairing or at
confirmation. With cross-origin refused, go-webauthn v0.18.2 refuses
`crossOrigin` before it reads the mode, and refuses a `topOrigin` without
`crossOrigin` in every mode, so the mode is unreachable. Covered by another
check, with no fixture of its own: the credential ID check at confirm (the
signature fails), the user-handle check, the confirm client binding (the
handshake hash), the digest in the challenge (the stored binding), confirm
lifetime and challenge expiry each alone (each covers the other), and the
device's refusal of unknown fields.

| Fixture | Test | The check it relies on |
| --- | --- | --- |
| Hostile relay: drop, delay, reorder, repeat, alter, inject, cross-session replay of a frame and of a whole session, an assertion carried into another session | `TestHostileRelay` | Noise nonces, message and challenge lifetimes, the challenge bound to the session |
| Hostile client host: a kept key after revocation and after expiry (pause included), a pairing that expires mid-session, a software credential the pairing did not register, another pairing's credential, no user verification | `TestHostileClientHost` | The paired list's revocation and expiry, the registered credential, user verification |
| Hostile client host: a passkey whose counter stays zero, reusing one approval under a new message ID; a counter that stays or goes back | `TestAPasskeyWhoseCounterStaysZeroApprovesOnce`, `TestTheSignatureCounterMustRise` | Each challenge used once; the counter rule |
| Hostile client host: a credential this device already holds, offered at pairing | `TestPairingRefusesACredentialThisDeviceAlreadyHolds` | The duplicate-credential refusal |
| Hostile client host: a service worker registered at the origin | `guard.test.mjs` through `TestRelayClientUnitTests` | The client's refusal to run |
| Framing: `crossOrigin`, `topOrigin` (another site's and the client's own), another origin, a related subdomain, at confirmation; the same and no user verification at pairing | `TestFraming`, `TestPairingRefusesAFramedOrUnverifiedCredential`; `guard.test.mjs` for a framed page | The exact origin and cross-origin checks; user verification; the client's refusal to run framed |
| A second machine paired from the same client | `TestASecondMachineDoesNotOverwriteTheFirst`, `TestPairingExcludesThisDevicesCredentials` | A user handle per pairing; the exclude list |
| A junk client on the same device socket | `TestAJunkClientOnTheSameDeviceSocket` | A bad frame closes only its own channel |
| A wrong prologue (relay, device, version, none) | `TestWrongPrologue` | The prologue |
| Data in the first handshake message, for a session and for pairing | `TestDataInTheFirstHandshakeMessage` | The empty first message |
| A transport frame of an unpadded size; all-zero keys | `TestATransportFrameOfAnUnpaddedSizeIsRefusedBeforeDecryption`, `TestLowOrderKeysAreRefused`, `noise.test.mjs` | The size check; the X25519 refusal of low-order points in both runtimes |

Also covered: pairing rules (single use, expiry, a wrong secret, a wrong
typed code ending the pairing, `pair-begin` once, no presence, re-confirmation
after expiry and only with presence, revoke ending open sessions at once,
revoke and re-confirm by key), message rules
(lifetimes, a review changed before confirm, the wrong action, a challenge
used twice, a resent pause acting once, duplicates per client) and the wire
format. The JavaScript
client pairs, pauses and confirms a resume against the Go device in
`TestTheJavaScriptClientPairsPausesAndConfirms`, and the comparison code it
shows matches the device's.

## What the spike found

- **The pairing pre-shared key is not checked by the first message.** In
  `IKpsk2` the key enters at the second message, so the device cannot tell a
  wrong secret from the first message alone and answers it. The device
  therefore claims the single-use pairing on the first valid transport frame,
  not on the first message; otherwise anyone holding the device's static key
  could spend the link. This matches the design's rule that a client is
  authenticated only from its first valid transport frame.
- **A software key made by a hostile page at pairing is trusted**, as the
  design says: attestation `none` gives the device no way to tell.
  `TestKnownLimitASoftwareKeyRegisteredAtPairingIsTrusted` pins that limit so
  a change to it is noticed; expiry and revocation are what bound it.
- **The page does not keep the client's key yet.** Keeping it, and the iOS
  home-screen flow, belong to R1.

## The three untried assumptions

| Assumption | What R0 shows | What it cannot show |
| --- | --- | --- |
| Hibernation on Cloudflare's free plan | In the `looptender-cloud` pull request, sockets, channels and their state survive Miniflare evicting the relay's object with hibernation, and the relay uses no timer or alarm that would keep it awake | Whether a free account hibernates, and the real duration and request counts; the emulator enforces no plan limits |
| X25519 in phone browsers | The client's whole handshake runs on WebCrypto alone (X25519, AES-GCM, HMAC, SHA-256) in Node 22 and passes the published vectors and the cross-language test | Any phone browser: Safari on iOS and Chrome on Android were not run |
| Passkeys at a static-host origin | The device's checks, with a software authenticator in tests | A real authenticator, a `github.io` relying party, passkey sync, and the iOS storage behaviour |

## What still needs a real phone

- Creating and using a passkey for the client origin on iOS and Android,
  with user verification, and whether it syncs.
- WebCrypto X25519 and AES-GCM in Safari on iOS and Chrome on Android.
- Whether a home-screen web app keeps its storage apart from Safari's, and
  the camera route for the pairing link inside it.
- The page itself in a phone browser: the framed and service-worker refusals
  and the pairing screens.

## Running the tests

```sh
go test ./internal/relay
node --test web/relay-client/test/*.test.mjs
```

The Go tests run the JavaScript tests too when `node` is on the path, and
fail when it is missing on CI.
