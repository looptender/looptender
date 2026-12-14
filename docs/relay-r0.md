# Relay R0: the fixture spike

Unreleased, and not wired to anything. This page records slice R0 of the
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

The client origin is a fixture constant, `https://client.example.test`.
Choosing the real origin and its owner stays with the owner.

## The protocol as built

- **Handshakes:** `Noise_IKpsk2_25519_AESGCM_SHA256` for pairing and
  `Noise_IK_25519_AESGCM_SHA256` for sessions, implemented twice, in Go and in
  JavaScript over WebCrypto, and both checked against the published
  [cacophony](https://github.com/haskell-cryptography/cacophony) vectors for
  those two protocols (public domain, in `internal/relay/testdata`).
- **Prologue:** `looptender-relay/1`, the relay address and the device
  routing ID, separated by zero bytes.
- **Frames:** a two-byte length, the message as JSON and zero padding, so
  each sealed frame is exactly 1, 4 or 16 KiB. Unknown fields and non-zero
  padding are refused.
- **Pairing link:** `v`, `r` (relay), `d` (device), `k` (device static key),
  `p` (pre-shared key, 32 bytes) and `t` (pairing connect token, 16 bytes,
  generated apart from the key), each once.
- **Messages:** `hello`, `pause`, `stop`, `prepare`, `confirm`, `pair-begin`
  and `pair-finish` from the client; `ack` and `options` from the device.
  Pause and stop live at most ten minutes, `prepare` and `confirm` two.
- **Challenge:** SHA-256 over the review digest, the loop, the action, the
  client's static key, the session's handshake hash and a fresh nonce.
- **Passkeys:** the device checks the relying party and origin exactly,
  refuses `crossOrigin` and `topOrigin`, requires user verification and the
  credential and user handle registered for this pairing, and checks the
  counter where non-zero. Each pairing gets its own user handle, and the
  creation options exclude this device's existing credentials.
- **Connect token for the relay:** the client offers the WebSocket
  subprotocols `looptender-relay.v1` and `lt-token.<token>`, so the relay can
  check the token before it accepts the socket. The relay side is the
  `looptender-cloud` pull request.

## Fixtures

Each fixture leaves the device taking no action, and each was checked by
removing the check it relies on and seeing the test fail (18 removals, all
caught).

| Fixture | Test | The check it relies on |
| --- | --- | --- |
| Hostile relay: drop, delay, reorder, repeat, alter, inject, cross-session replay of a frame and of a whole session, an assertion carried into another session | `TestHostileRelay` | Noise nonces, message and challenge lifetimes, the challenge bound to the session |
| Hostile client host: a kept key after revocation and after expiry (pause included), a pairing that expires mid-session, a software credential the pairing did not register, another pairing's credential, no user verification | `TestHostileClientHost` | The paired list's revocation and expiry, the registered credential, user verification |
| Hostile client host: a service worker registered at the origin | `guard.test.mjs` through `TestRelayClientUnitTests` | The client's refusal to run |
| Framing: `crossOrigin`, `topOrigin`, another origin, a related subdomain | `TestFraming`; `guard.test.mjs` for a framed page | The exact origin and cross-origin checks; the client's refusal to run framed |
| A second machine paired from the same client | `TestASecondMachineDoesNotOverwriteTheFirst`, `TestPairingExcludesThisDevicesCredentials` | A user handle per pairing; the exclude list |
| A junk client on the same device socket | `TestAJunkClientOnTheSameDeviceSocket` | A bad frame closes only its own channel |
| A wrong prologue (relay, device, version, none) | `TestWrongPrologue` | The prologue |
| Data in the first handshake message, for a session and for pairing | `TestDataInTheFirstHandshakeMessage` | The empty first message |

Also covered: pairing rules (single use, expiry, a wrong secret, a wrong
typed code, no presence, re-confirmation after expiry), message rules
(lifetimes, a review changed before confirm, the wrong action, a challenge
used twice, a resent pause acting once) and the wire format. The JavaScript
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
| Hibernation on Cloudflare's free plan | Nothing yet; the `looptender-cloud` pull request runs the relay under the local emulator, which does not enforce plan limits | Whether a free account hibernates, and the real duration and request counts |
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
