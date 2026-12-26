# Online Studio protocol (prototype)

From v0.6.0, a prototype and off by default. This page is the public contract between a
Looptender device and an online Studio service: what a device sends, how it
proves which device sent it, and the little it reads back. The design and its
decisions are in [accounts and an online Studio](https://github.com/looptender/looptender/pull/1122) (`docs/design/accounts-and-online-studio.md` on that pull request).
The hosted service is closed source; this protocol, the field list and the
sending client are public so that what leaves a machine can always be read in
source.

Nothing here is deployed. The client points at whatever base URL a person
gives `looptender cloud connect`, so anyone can run their own implementation.

## The field list

[`schema/cloud-push.schema.json`](../schema/cloud-push.schema.json) is the
single source of what a device sends. It is embedded in the client, which:

- builds the payload from the Studio snapshot read **without identifiers**,
  copying only listed fields, mapping any value outside a listed set to
  `other` and dropping a model ID, build label or name that does not match its
  pattern; names lose control and format characters (bidirectional overrides
  included), and the schema refuses them;
- checks the encoded bytes against the schema before sending, and refuses to
  send anything that does not pass;
- refuses to load a schema that uses a keyword it does not enforce, leaves an
  object open, or leaves a string or array unbounded;
- refuses a payload over 32 KiB;
- at masking `names`, the only level that sends loop names, sends every
  coordinator under its loop ID, such as `example-app-coordinator`, never its
  display name, so a project's spelling kept on the device does not reach the
  service. Any display name containing ` · Coordinator`, whatever comes before
  or after it and in any case or spacing, counts as a coordinator's; a name
  that only looks like one is sent as its ID too.

The service validates every push against the same schema and refuses unknown
fields. The list changes only by a reviewed change to that file.

| Group | Fields |
| --- | --- |
| Envelope | `schemaVersion` (1), `pushedAt`, `readAt`, `complete` |
| Device | `device.deviceId`, `device.deviceName`, `device.build`, `device.os` |
| Summary | `summary.loops`, `working`, `needsYou`, `atLimit`, `lanes`, `inactive`, `archived` |
| Loop | `loopRef`, `name`, `state`, `needsYou`, `supervisor`, `hold.kind`, `hold.waiting`, `hold.by`, `hold.since`, `checkedAt`, `provider`, `model`, `sends.used`, `sends.max` |
| Lane | `number`, `state`, `outcome`, `startedAt`, `settledAt`, `harness`, `title` |

Times are UTC, to the second, ending in `Z`. `loopRef` is
HMAC-SHA256 of the local loop key under a per-device secret that never leaves
the device, so it is stable for that device and unlinkable to anything local.
The default snapshot has no lane `outcome`, `startedAt`, `settledAt` or
`harness`, so the prototype client never sends them; they are listed so a later
client can, without a schema change.

Archived and inactive loops (stopped, finished or off) are counted in
`summary.inactive` and `summary.archived` but get no loop row, so no
`loopRef`, state or lanes leave the machine for them. The one exception is an
inactive loop that needs the person, which is listed so the page can show it.
An archived loop is never listed.

### Masking

Chosen per device in `cloud.json`, changed only locally:

| Level | Loop rows | Names |
| --- | --- | --- |
| `counts` | none | device shown as `Device 1` |
| `masked` (default) | yes, without `model` | `Device 1`, `Loop 3`, `Lane 2` |
| `names` | yes, with `model` | the device name given at connect, loop display names, except that every coordinator (any name containing ` · Coordinator`) is sent under its loop ID, lane titles where the default snapshot carries them |

A masked loop name keeps its number on that device: the client numbers each
listed loop the first time it is listed and keeps that number in its local
status file, so "Loop 3" stays the same loop when another loop is archived or
stops being listed. A new loop takes the next unused number; a number is not
reused after its loop is gone. `looptender cloud disconnect` forgets the
numbers with the rest of the device's local state.

The model ID is sent only at `names`, because a private deployment or
fine-tune name can identify its owner. Sending more (`counts` to `masked`, or
anything to `names`) is a person's step with the presence check, whether or
not sending is on; sending less never asks.

## Requests

Every request is a `POST` with a JSON body to the base URL plus the path. Every
answer is JSON. Identifiers are random: account and device IDs are
version 4 UUIDs (122 random bits), tokens and device codes 256-bit (unpadded
base64url, 43 characters).

### Connect a device

The person runs `looptender cloud connect --url URL --github LOGIN`, naming
the GitHub account they expect to approve it.

1. `POST /v1/device/start` with `{"platform"}` (`darwin`, `linux` or
   `windows`) and, only at masking `names`, `"name"`, answers
   `{"deviceCode","userCode","matchCode","verificationUri","expiresIn","interval"}`.
   `userCode` is `XXXX-XXXX` and `matchCode` is `NNN-NNN`; `verificationUri`
   must be on the same base URL, or the client stops. The code expires in at
   most 10 minutes and is single use. The client prints the user code and the
   match code.
2. The person opens `verificationUri` in a browser, signs in with GitHub and
   enters the code. The page then shows the device's name (or the number it
   will get), platform, how long ago the code was requested, whether that was
   from the same network as the browser, and the match code, with a warning to
   approve only a code their own terminal printed with the same match code.
   Approving is a second, separate step.
3. `POST /v1/device/poll` with `{"deviceCode"}` answers `{"status"}`:
   `pending`, `denied`, `expired`, or once only `approved` with `deviceId`,
   `token` and `login`, the GitHub login that approved it. The client polls at
   `interval` (5 to 60 seconds).
4. If `login` is not the account the person named (compared without case),
   the client sends `POST /v1/device/disconnect` with the token, stores nothing
   and says which account approved it. Otherwise it shows that account and a
   short summary of what the next push would send (the counts, how many loops
   and lanes are listed, the field groups and what is masked; the full JSON with
   `--show-payload`), and asks for the Touch ID or password check over the
   payload's SHA-256 digest, with the account in the prompt. The request to
   answer the window, and how long it stays open (2 minutes), is the last line
   printed before the window opens. If
   the check does not pass, the client disconnects the same way and stores
   nothing.
5. `POST /v1/device/key` with `Authorization: Bearer <token>` and
   `{"publicKey","proof"}` binds the device's Ed25519 public key (raw, base64url).
   `proof` signs `looptender-cloud-key-v1\n<deviceId>\n<publicKey>`. The
   service binds a key once, only within 10 minutes of approval; a device with
   no key cannot push.
6. Only then does the client store the token, the signing key and the loop
   secret (macOS keychain, item `looptender-cloud`; elsewhere a `0600` file, which on Windows has
   [its folder's permissions](windows.md#who-can-read-looptenders-files))
   and set `enabled: true`, sealing `cloud.json` (below).

### Push

`POST /v1/push` with the payload as the body and three headers:

- `Authorization: Bearer <token>`
- `Looptender-Seq: <n>`, a decimal number above the device's last one. The
  client sends the larger of its last sequence plus one and the current time
  in milliseconds since 1970, so a lost `cloud-status.json` does not leave
  every later push refused
- `Looptender-Signature`: Ed25519 over
  `looptender-cloud-push-v1\n<deviceId>\n<n>\n<hex SHA-256 of the body>`,
  base64url

The service refuses: an unknown or revoked token, a device with no bound key,
a bad signature, a sequence not above the last, a `pushedAt` more than 5
minutes from its clock, a `deviceId` that is not the token's device, a body
over 32 KiB or outside the field list, and a push less than 5 minutes after
the device's last accepted one.

The answer carries at most three fields:

| Field | Meaning to the client |
| --- | --- |
| `accepted` | `true` with HTTP 200: the push is recorded |
| `retryAfter` | seconds; clamped to between 5 minutes and 24 hours |
| `revoked` | `true`: turn sending off and delete the local secrets |

HTTP 503 or 402 means the host has paused the service; the client waits at
least until the next midnight UTC and says "Online Studio paused by its host
until …" in `looptender cloud status`.

### Off note

`looptender cloud off` first turns sending off and saves that, then sends one
note so the online Studio stops showing the device's last state.
`POST /v1/device/off` carries the same three headers as a push, signed under
its own context, `looptender-cloud-off-v1\n<deviceId>\n<n>\n<hex SHA-256 of
the body>`, with a sequence above the device's last. The body is exactly
`{"schemaVersion":1,"offAt":"<UTC time>"}`: nothing about loops, lanes or the
device beyond the off state.

The service refuses the same things as for a push (an unknown token, no bound
key, a bad signature, a sequence not above the last, an `offAt` more than 5
minutes from its clock) and any other body. It is not held to the 5-minute
push floor. On an accepted note it deletes the device's stored state and marks
the device off; the page shows it as Off with the time. The next accepted push
clears the mark.

The note is sent only from a device whose `cloud.json` is sealed and which
still has its secrets. It waits at most 5 seconds and is never retried: if it
does not land, sending is still off, the command says the online Studio could
not be told, and running `looptender cloud off` again sends another note. An
answer of `revoked` deletes the local secrets, as after a push.

### Disconnect

`POST /v1/device/disconnect` with the bearer token deletes that device and its
state, and nothing else. The client deletes its local secrets whether or not
the service answers.

A device token can never delete the account or another device. Deleting the
account, its devices and all state happens only in a signed-in browser, after
a GitHub sign-in from the last 5 minutes; `looptender cloud disconnect` prints
where.

## What the client refuses from the service

- **No inbound path.** The client only makes outbound HTTPS requests (plain
  HTTP only to a service on the same machine, for testing). Nothing listens.
- **A fixed, tiny answer.** A redirect, an answer over 4 KiB, a non-JSON
  content type, malformed JSON or a non-object body is a failed request, retried
  no sooner than 5 minutes later. Redirects are never followed. Unknown fields
  are ignored, and their names, never their values, are noted in the local
  status.
- **Revocation only restricts.** Nothing the service answers turns anything on.
- **Nothing configurable from the service.** The base URL, the field list, the
  masking level and the cadence come only from `cloud.json` and the schema.
- **No path to supervision.** `internal/cloud` imports only the standard library
  and the embedded schema; a test fails if it imports anything else. It writes
  only its own files.

The tests in `internal/cloud` run each refusal against a hostile stand-in
service that answers with instructions to enable, unmask, widen the field list,
change the address, stop or pause loops, clear holds, change routes or write
Cortex, and with redirects, oversize, mis-typed and malformed bodies. Each case
checks that the loop, control, route and Cortex files are byte-for-byte
unchanged, that `cloud.json` is unchanged except for revocation turning sending
off, and that a redirect target is never reached. Each refusal has a failing
control.

## Local files

All in the user configuration directory's `cloud/` folder, mode `0600`,
separate from every loop's `state.json`; older builds ignore them. On Windows
Looptender sets no mode: the files have [their folder's permissions](windows.md#who-can-read-looptenders-files).

| File | Written by | Holds |
| --- | --- | --- |
| `cloud.json` | a person's command; revocation only to turn sending off | `version` (1), `enabled` (default `false`), `baseURL`, `masking`, `deviceId`, `deviceName`, `githubLogin`, `connectedAt`, `seal` |
| `cloud-status.json` | each push attempt | sequence number, last attempt and push times, result, a note, retry time, ignored field names |
| `last-payload.json` | each push attempt | the exact bytes sent |
| `device-secret` | connect (off macOS only) | token, signing key seed, loop secret |

With `enabled: false`, no push leaves the machine and the snapshot is not
read. Turning sending off sends one [off note](#off-note), after the setting is
saved, and `disconnect` sends its own request. Inside the 5-minute floor, a push reads neither the secrets nor the
snapshot.

`seal` is an HMAC over the other fields under a key derived from the device's
loop secret. Every `cloud` command that writes `cloud.json` checks the
existing seal first. A file whose seal does not verify counts as off with
masking `counts`:

- `push` and `run` send nothing, write it back with `enabled: false` and
  masking `counts`, unsealed, and say so;
- `off` and `masking` write it unsealed with `enabled: false`; `masking`
  compares the new level with `counts`, so `masked` or `names` is sending more
  and is refused in agents and asks a person for the check;
- `status` shows it as off and names the change.

Only `connect` and `on`, which show the payload and ask for the check, write
a sealed file with sending on. Over a file whose seal does not verify, `on`
starts from off and masking `counts` and trusts neither the edited masking
nor the edited address: the person types the service address again with
`looptender cloud on --url URL`, and widens the masking afterwards with
`masking`, which asks again. Over a sealed file, `on` keeps its masking and
address, and refuses `--url` with any other address; the address changes only
with `connect`.

## What is a real check and what is cooperative

- **Real:** the presence check (Touch ID or the password) on connect, `on`
  and sending more; approval in a browser signed in to the allow-listed GitHub
  account; the match code and the approving account checked before anything
  is stored; the service's field list, which bounds what it stores whatever a
  device sends.
- **Cooperative:** the refusal of `connect`, `on`, sending more, `push` and
  `run` when `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or
  `KEEPGOING_SUPERVISED_LOOP` is set. An agent can unset them.
- **Not a guard against a process running as you.** Such a process can read
  the keychain item or `device-secret` (on macOS the item is created by
  `/usr/bin/security` and is normally readable again by the same user without
  a prompt), recompute the seal, and sign pushes itself. The seal catches an
  edit made without computing a new seal, because no `cloud` command seals a
  file whose seal does not verify, apart from `connect` and `on` after the
  check; it does not catch a process that computes the seal itself. What still bounds
  it: the service stores only listed fields, a device token cannot delete the
  account or other devices, and connecting a new device needs the browser
  approval. A keychain item that needs presence to read is the real fix and is
  not built.

## Cadence

On change at most once every 5 minutes, plus a heartbeat every hour when
nothing changed. A change is any difference in the payload apart from its two
times. `looptender cloud push` sends once if due; `looptender cloud run` checks
every minute until interrupted. Nothing starts either on its own: no service,
daemon or check runs them.

## Commands

| Command | Who | Asks for the check |
| --- | --- | --- |
| `status`, `preview`, `last-payload` | anyone | no |
| `connect --url URL --github LOGIN [--name] [--masking] [--show-payload]` | a person (refused with `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP` set, a cooperative check) | yes, macOS only |
| `on [--url URL] [--show-payload]` | a person; `--url` is needed only after `cloud.json` was changed outside the commands | yes |
| `masking` towards sending more | a person | yes, whether or not sending is on |
| `masking` towards sending less, `off`, `disconnect` | anyone; over a `cloud.json` changed outside the commands they leave sending off and the file unsealed; `off` on a connected device also sends one [off note](#off-note) | never |
| `push`, `run` | a person; sends only what a person turned on, and only with a sealed `cloud.json` | no |

Connect is never offered at install or `init`: a device connects only when a
person runs `looptender cloud connect`.

`connect`, `on` and `masking` towards sending more show the summary described
under connect, then ask. When the check does not pass they say why: the
window was cancelled, the check did not succeed, Touch ID and the password
are not available, or the window was not answered within 2 minutes. A service
that cannot be reached is reported as such. `push` and `run` report each
result as a sentence: sent and accepted, nothing sent and why (sending off,
nothing changed, the last attempt under 5 minutes ago, waiting after the
service's last answer), or not sent with the service's reason and the next
try.
