# The router answers decisions only to its own front (design)

Status: **proposed, waiting for the owner's answer.** Nothing here is built.
It hardens the front's port and the private channel described in
[the account router](router.md). It changes no routing rule and no permission.

## Question for the owner

**Accept the in-memory signing key as designed, yes or no?** The front makes
the key at each start, never writes the private half, and signs each request
for a decision; the router answers no one else.

Recommendation: **yes.** It puts no new secret on disk, and any failure leaves
a request on the session's own login. The cost is that switching between
subscriptions can pause for up to 24 hours during the upgrade that brings it.
With no, the router keeps checking only that the caller is the same user.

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

A certificate key kept in a file is as private as that file. A program that
uses it must also hold the front's port, which it can do only while the front
is not running. The next section closes that gap while the service is loaded.

## The service manager holds the port

Choice D in [the router design](router.md) says launchd or systemd holds the
front's listening socket. The service definitions do not do that today: the
front opens the port itself, so the port is free whenever the front is down.
This is a separate change from the proof and comes first.

**Behaviour**

- The service manager opens `127.0.0.1:<port>` when the service is loaded and
  keeps it open while the front restarts. New connections wait for the next
  front instead of being refused.
- The front uses the socket it was given, after checking that it is a
  listening TCP socket on exactly the loopback address and port it was
  started for. If the service definition promises a socket and none arrives,
  or it is a different one, the front exits with an error. It never opens the
  port itself in that case, so a broken setup is visible.
- Started by hand, outside a service, the front opens the port itself as
  today.
- `router service status` says whether the service manager or the front holds
  the port.

**Linux.** A `.socket` user unit with `ListenStream=127.0.0.1:<port>`, and the
front's service requiring it. The front reads `LISTEN_PID` and `LISTEN_FDS`
and takes file descriptor 3; this needs the standard library only. Reaching a
start limit can put the socket unit in a failed state, which frees the port,
so the limits of both units have to be set and tested together.

**macOS.** A `Sockets` entry in the front's launchd job. A job normally
collects its socket with `launch_activate_socket`, a system library call, and
the release build is made without cgo. Two ways to try, in this order:

1. launchd's `inetdCompatibility` with `Wait` true, which hands the listening
   socket over as standard input and needs no library call. Whether it works
   together with `KeepAlive` and `RunAtLoad` is not verified.
2. Calling `launch_activate_socket` without cgo, as the Go runtime calls other
   system functions. It needs a small assembly stub for each architecture.

If neither holds in a release-style build, macOS keeps today's behaviour and
the documentation says so.

**Moving an installed service.** `router service install` stops the front,
loads the socket, then starts the front, at the idle moment described in R5.
The port is free for that short step. If another program holds the port, the
install fails and names the port. Removing the service releases it.

**What it does not cover.** The port is free before the service is loaded,
after it is removed or unloaded, and after a logout where the service does not
outlive one. Any program of the same user that may control its services can
unload it.

**Tests**

- With the front killed, a second program cannot open the port, and a
  connection made meanwhile is answered by the next front.
- The front refuses a missing socket, a socket on another port and one that
  is not on loopback.
- A front that fails repeatedly leaves the port held on both systems.
- Install over a running front from an earlier build, and remove.

The service cases need a real launchd and a real systemd, so they run on
hosted runners or a disposable machine, never against an installed service.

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

1. The service manager holds the port, with `router service status`, the
   install step, the tests, and the matching text in `docs/design/router.md`
   and `docs/operations.md`.
2. The proof in the channel and the front, the protocol number, the status
   line and the tests, with the private channel row in
   [the router's security review](router.md#security-review-of-the-local-listener)
   and the upgrade note in `docs/operations.md`.
