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
your password. Pairing needs that check; where it is not available, pairing is
refused. Then sign in on the phone at `/sign-in`.

## What a phone can do

| | |
| --- | --- |
| View Studio (overview, accounts, memory) | signed in |
| Pause, stop | signed in |
| Resume | signed in, plus a fresh passkey check for that resume |
| Revoke a paired device, sign out | signed in |
| Grants, pairing, account and route changes | not from a phone |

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

Every remote action is recorded, one JSON line each, in `remote-audit.jsonl`
in Looptender's private `remote` directory: the time, the device, the tailnet
login, the action and loop, and the outcome. No code, cookie, challenge or key
is written there. A pause, stop or resume made from a phone shows in the loop's
history as `studio_remote_pause`, `studio_remote_stop` or `studio_remote_resume`.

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
Not verified yet: a real tailnet, a real certificate and a real phone. The
tests use a software passkey and an in-process test tailnet.
