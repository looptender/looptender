# The router answers decisions only to its own front (design)

Status: **proposed.** Nothing here is built. It hardens the private channel
described in [the account router](router.md). It changes no routing rule, no
command a person runs and no permission.

## Today

The front asks the router "which subscription for this request?" over a Unix
socket in a `0700` folder. The router checks that the caller runs as the same
user, then answers. The front is the only part of Looptender that needs a
decision. `router status`, `router retry` and lifting a restriction use the
same socket and need no decision.

## Proposal

The router answers `decide` and `report` only to a caller that proves it is
the front serving this folder.

At each start the front makes a new signing key pair. It keeps the private
key in memory only and writes the public key to `front-decisions.pub` in the
router's folder, the way it writes `front-cert.pem` today. It does this with
or without `--tls`. Then:

1. The front opens a connection and says it wants to ask for a decision.
2. The router sends 32 random bytes, new for every connection.
3. The front signs a fixed label, those bytes and the exact request line with
   its private key, and sends the request with the signature.
4. The router reads the public key from its folder, with the same ownership
   and mode checks as today, verifies the signature and only then decides.

A missing or wrong signature gets the fixed refusal `caller`, with no other
detail, and is counted in the router's status. The user id check stays.

`status`, `retry` and `lift` keep working as they do today. Their answers
carry no login, and the commands that send `retry` and `lift` keep their own
checks for a person.

### Not the certificate's key

The certificate proves the front to sessions; this key proves the front to
the router. They stay separate because they need different lifetimes. A
running session trusts one certificate, so that certificate and its key have
to outlast a front restart, which means keeping the key in a file. Nothing
outside the router reads the decision key, so it can be new at every start
and never be written. The router never accepts a signature by the
certificate's key.

A certificate key kept in a file is as private as that file. What limits its
use is that a program must also hold the front's port, which it can do only
while the front is not running. Letting launchd or systemd hold the listening
socket, choice D in [the router design](router.md), leaves no such gap while
the service is loaded. It is not built. This note recommends it as its own
change, after the proof: it also keeps connections waiting through a front
restart instead of refusing them.

## Why this proof

| Option | For | Against |
| --- | --- | --- |
| **The front signs with a key it holds in memory (recommended)** | No secret on disk, a new key at every start, the same code on macOS and Linux, standard library only | One more public file in the folder, and a new protocol number |
| The front signs with its certificate's key | No second key | That key has to be kept in a file, so the proof is only as private as the file |
| A shared secret in a file | Small change | It is only as private as the file: any process of the user that can read files can read it. It also has to be written, rotated and cleaned up |
| A secret in the keychain | No file | macOS only in practice, can prompt, and is open to other programs of the same user |
| Look up which process is calling and check that it holds the front's port | No secret at all | A different system interface on each platform, and a process number can be reused between the look-up and the answer |
| Accept only a named program | Simple to describe | The front, the router and every command are the same binary, so the name says nothing |

## What it does not do

- It is not a boundary against every program of the same user. A program that
  can write to the router's folder can replace the public key, and one that
  can read the front's memory has its key.
- It does not change who can read the logins in the official tools' own
  stores. The router never owned those and still only reads them.
- It does not change how sessions reach the front. The client secret does
  what it does today.

## Failure and upgrade

Every failure ends where a missing router ends today: the request goes on the
session's own login.

| Case | Result |
| --- | --- |
| New router, front from an earlier build | Refused as another protocol. Requests use their own login until the front is replaced at an idle moment, as in [R5](router.md) |
| Front from this build, earlier router | The same |
| Front restarted | It writes its new public key before it serves. The router reads the key for each new connection, so it needs no restart |
| Public key missing or unreadable | Refused, and `router status` says decisions are refused because the front could not be checked |

During an upgrade, switching between subscriptions can therefore pause until
the front is replaced, which R5 allows to take up to 24 hours. `router status`
should say so in one line.

## Tests

- A signature by the certificate's key is refused.
- The front's own request is decided; the same request without a signature,
  with another key's signature, or with a signature made for an earlier
  connection is refused, and the handler is never called.
- A request changed after signing is refused.
- A front with `--tls` and one without are both answered.
- After a front restart, the new front is answered and the old key is refused.
- `status`, `retry` and `lift` answer as before.
- Each mixed pair of protocol numbers ends on the session's own login.
- The front's import list test still passes.

All of these run on stand-ins on macOS and Linux. The Windows channel is not
built; its named pipe can use the same proof.

## Order of work

1. The proof in the channel and the front, the protocol number, the status
   line and the tests, in one pull request.
2. The private channel row in [the router's security review](router.md#security-review-of-the-local-listener)
   and the upgrade note in `docs/operations.md`, in the same pull request.
3. Separately, the listening socket held by launchd and systemd (choice D).
