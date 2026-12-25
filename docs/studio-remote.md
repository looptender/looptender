# Studio from your phone

Open Looptender Studio on your own phone or another computer, over your
tailnet, signed in with a passkey. Remote access is off until you turn it on,
and it is never reachable from the public internet. The design and its threat
model are in [Studio remote access, slice 1](design/remote.md).

You need a Tailscale account, with MagicDNS and HTTPS certificates turned on
for your tailnet, and the Tailscale app on the phone. The computer does not
need the Tailscale app: Looptender joins your tailnet as its own machine.

## Turn it on

Run these from an ordinary terminal, not from an agent's conversation:

```sh
looptender studio remote enable
looptender studio remote serve
```

The first `serve` prints a Tailscale sign-in link. Open it and sign in to your
tailnet; the node then appears as a machine named `looptender-<computer>`.
On a computer without a browser, pass a one-time auth key instead with
`--auth-key-stdin`; Looptender does not keep it. `serve` keeps running and
prints the address, for example `https://looptender-example.example-tailnet.ts.net/`.

Only your own tailnet login may reach the sign-in page. To allow another
login, enable again with `--allow-login`.

`serve` refuses to start while a `TS_` environment variable is set, so nothing
outside Looptender can choose which tailnet the node joins.

## Pair a phone

```sh
looptender studio remote pair --name "Example phone"
```

Open the link it prints on the phone, within five minutes, and create the
passkey (Face ID, a fingerprint or the phone's code). The phone shows a
six-character code. Type it into the terminal, then confirm with Touch ID or
your password. Pairing through Looptender needs that check; where it is not
available, pairing is refused. Then sign in on the phone at `/sign-in`.

Only a macOS build that carries the presence helper's hash can pair: one you
build locally as described in [Build and packaging](presence-helper.md#build-and-packaging).
Release archives, Homebrew and `go install` builds carry no hash today, and
no build off macOS can pair, so remote Studio with paired devices needs that
local build. A build that cannot pair also refuses to `serve` while any
device is listed as paired, and `studio remote status` says so. Running the
build that paired them again keeps them; otherwise revoke each listed device
with `looptender studio remote revoke <id>`, or run
`looptender studio remote forget`. A list whose devices are all revoked still
loads. The check depends on how Looptender was built and where it runs, not
on whether the helper file is present at the time.

The check guards Looptender's pairing step, not the files it writes. The
paired-device list, `remote.json` and the audit are ordinary private files,
so a program running under your account can change them without the check:
add a passkey of its own, change which tailnet logins are allowed, or rewrite
the audit. A passkey added that way can sign in and confirm anything a paired
phone confirms with a passkey, such as a resume, and the audit names whatever
device name the program chose. Such a program could equally change a loop's
control record directly, as the [presence helper](presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)
notes, so remote access does not widen what it can do on this computer; what
it adds is a way to act later, from any device that can reach this computer
on your tailnet as an allowed login, recorded as one of your devices.
`looptender studio remote devices` lists every entry, but an added one can
copy a real name and any date, and a replaced passkey does not show there at
all: it shows when your own phone can no longer sign in. Run remote only on an
account where you trust what runs.

## What a phone can do

| | |
| --- | --- |
| View Studio: overview, accounts, memory, routes, schedules, settings and notices | signed in |
| Open a Looptender lane: its recorded transcript, code changes, and route and account details | signed in |
| Pause, stop | signed in |
| Deny a lane's request, interrupt a lane | signed in |
| Resume | signed in, plus a fresh passkey check for that resume |
| Approve a lane's request, reply to a lane, queue a message, or **Checkpoint & handoff**, which can start a successor lane | signed in, plus a fresh passkey check for that action |
| Revoke a paired device, sign out | signed in |
| Grants, pairing, away mode, new lanes and coordinators, and account, route, schedule and settings changes | not from a phone |

Lane actions are recorded for the lane; [recording one does not deliver it](studio-api.md#lane-events-and-actions)
to the session.

A phone sees loop names. Studio's snapshot never sends it this computer's name
or a hold note, and notices say "A loop". The machine's tailnet name and address
do include the computer's name. Text that looks like a known kind of secret is
removed from a lane's transcript, but the rest is shown, and so are its code
changes, so both can contain private names and paths.

A session ends after 30 minutes without use, after 12 hours, when its device
is revoked, when remote is turned off and when `serve` stops.

## Devices, audit and turning it off

```sh
looptender studio remote devices
looptender studio remote revoke <id>
looptender studio remote status
looptender studio remote off
looptender studio remote forget
```

`off` stops serving and ends every session; paired devices stay paired.
`forget` also signs the node out of your tailnet, deletes its state and
revokes every paired device. You can remove the node in your tailnet's admin
console at any time too.

Every remote action is recorded, refusals included: also a request refused
while sign-in is paused after repeated failures, a refused read of approvals
or away mode, and a confirmation that could not begin. If a record cannot be
written, the action is not undone; `studio remote status` then says how many
records were lost since serving started and when the latest was. In v0.6.0
and earlier those three refusals were not recorded, and a record that could
not be written was dropped without a notice. Each record is one JSON line in `remote-audit.jsonl`
in Looptender's private `remote` directory: the time, the device, the tailnet
login, the action and loop, the outcome and, for a refusal, the reason. Pairing,
sign-in, revoking and confirming also record a short hash that identifies the
passkey. No code, cookie, challenge or passkey is written there.

Repeated refusals are counted, so that a device that keeps retrying does not
fill the audit. The first refusal is written at once. Further ones in the next
minute with the same reason, tailnet login, device and passkey hash are
counted, and the count is written as one more record whose `repeated` field
says how many refusals it stands for, not counting the first. That record is
written when the minute ends, before the next record of something else from
that login, or when serving stops. Its time is when it was written. If the
counted refusals were of different actions, its action is `several`; if they
were for different loops, it names none. Only the first of them is then
recorded with its own action and loop. A record without `repeated` stands for
one event, and a reader that does not know the field can ignore it. Only
refusals are counted this way: everything else has its own record.

At most 64 combinations of reason and caller are counted at a time. When one
more arrives, the oldest combination's count is written and its minute ends
early, so nothing goes uncounted, but a repeat of it is written at once again.
Counts not yet written are lost if serving is killed or the device loses
power, at most a minute's worth. A count that cannot be written is one lost
record in `studio remote status`, however many refusals it stood for.

At 1 MiB the file
is renamed to `remote-audit.jsonl.1`, which replaces the one before it. The audit
is not protected against a program running under your account, which can delete or
rewrite it. A pause, stop or resume made
from a phone shows in the loop's history as `studio_remote_pause`,
`studio_remote_stop` or `studio_remote_resume`.

## What the node stores and sends

This covers Looptender's own tailnet node, the default transport.

- **Stored.** The node's keys, login, certificate and a small buffer of its own
  log lines, in Looptender's private `remote-node-v1` directory. The Tailscale
  library can also keep a copy of your tailnet's network map there (your other
  machines, their addresses and owners); Looptender turns that off.
- **Listening.** HTTPS on the node's tailnet address, and one UDP port on this
  computer per address family for encrypted tailnet traffic. Newer Tailscale
  versions can open up to 16 sockets on that port on Linux; Looptender keeps
  one.
- **Sent to Tailscale.** What the node needs to join and reach your tailnet.
  The Tailscale library can also upload the node's own diagnostic log to
  `log.tailscale.com`. Looptender turns that off before it starts the node, and
  has no setting to turn it on (from v0.6.0; v0.5.0 uploads the log).

Turning the uploads off has two costs:

- Tailscale support cannot see this node's logs, so it may not be able to help
  with a problem in it. The node tells your tailnet that it has opted out.
- A tailnet whose admin turned on Tailscale's network flow logs requires every
  machine to upload logs. The node cannot run there, and `serve` stops and says
  so. Use [`--transport serve`](#using-tailscale-serve-instead) on such a
  tailnet.

Your own Tailscale app, which `--transport serve` uses, is not affected. It
keeps its own log settings.

An older Looptender build can go on using a node that a newer build has run: it
stays signed in as the same machine.

## Using `tailscale serve` instead

If you prefer the Tailscale app on the computer to serve Studio:

```sh
looptender studio remote enable --transport serve
looptender studio remote serve
tailscale serve --bg --https=443 http://127.0.0.1:47613
```

Looptender never runs `tailscale serve` itself. It refuses every remote
request while Funnel is on for that address.

## Limits today

Handoff requests and needs-you answers are not yet available from a phone;
neither are Studio's local Devices screen or the phone layout with bottom tabs.
The paired-device list, the settings and the audit are not sealed, so
Looptender trusts whatever a program running under your account writes to
them (see [Pair a phone](#pair-a-phone)).
Not verified yet: a real tailnet, a real certificate and a real phone. The
tests use a software passkey and an in-process test tailnet.
