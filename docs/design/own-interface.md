# Looptender Studio: Looptender's own interface

Status: the owner approved building Looptender Studio on 2026-12-07. This page
records the audit behind it, the first slice, the panel's retirement and the
order for remote access. The API is specified in [Studio API](../studio-api.md).
The owner also approved retiring the panel; nothing is removed by this page,
and the removal is one final pull request after the [retirement checks](#retiring-the-panel).

Direction (owner, 2026-12-07): Looptender has its own interface, separate from
every coding harness. Harness adapters stay, above all because they are how
Looptender reads usage and limits and routes work across accounts and
harnesses; harnesses are sources and targets, not Looptender's home. The
interface is minimal. Other tools (the BB plugin, MCP agents) are thin surfaces
over the same API. There is no add-on for each editor
([decided 2027-01-01](vscode.md#decided-2027-01-01)).

## Audit of the current panel

The panel was built from `main` on 2026-12-07 and served read-only against a
registry of 29 loops; its numbers were compared with `panel list --json`,
`status` and `doctor` read in the same minute. Nothing was changed. Findings,
with fictional names:

| # | The panel says | The CLI says |
| --- | --- | --- |
| W1 | A loop named `example-coordinator-antigravity-2` | It runs a Claude thread; `status` shows a different display name and the harness thread a third title. |
| W2 | Routes: "No routes configured yet" | The Overview map on the same load shows 10 routes; each loop page shows its primary. |
| W3 | "Sent nothing: lanes are working" above "Lanes: Unknown" | `status`: child work running. |
| W4 | Every account (6 of 6): "Context review needed", last reading 6 days old | Confirmed by `panel list`: no account has a current usage number; the fix needs a panel started with `--allow-changes`. |
| W5 | "Newest release seen here: v0.3.0"; "14 places need a look" and "33 places run another build" | A v0.4.0 build is installed; the two counts disagree. |
| W6 | "Activity" opens "Usage", which points to Routes for allowances | Routes says there are none. |
| W7 | Offline: "Scheduler did not answer" | It was not asked; `panel list`: answering. |
| W8 | "1 needs you" | A second, inactive loop is also waiting for a person. |
| W9 | No send budget on the loop page | `status`: 141 of 200 sends used. |

Also: two sentences repeated on every account card; amber tiles for
bookkeeping; a connector map that shows wiring but no facts; almost every
action behind "start the panel with `--allow-changes`"; 23 retired loops
listed beside 6 active ones; a separate macOS-only menu. Missing: usage burn
per account and per lane, lanes outside BB, one approvals list, Cortex,
evaluations, handoffs, schedules, and Windows support (`panel` refuses there).

W1–W3, W5, W8 and W9 are projection drift: the panel words its own facts from
the records `status` reads. Studio takes every label and number from the core.

## Architecture

```text
 Looptender Studio (Go module: http.Handler,      thin surfaces: BB plugin,
 embedded templates and assets)                    menu, MCP agents, redacted alerts
            │ in-process Backend interface                 │ HTTP or CLI --json
            ▼                                              ▼
 Looptender core (Go): panel process on 127.0.0.1 · Studio API v2 · CLI · MCP
            │ adapters: observe, send, stop, usage and limits
   BB threads · Claude Code · Codex · Grok Build · Antigravity/ACP · sessionpipe
```

- **One local process.** The panel process serves Studio and the Studio API
  on `127.0.0.1`. Through v0.5.0 it also served the classic page. From v0.6.0,
  `looptender studio` uses that same process and takeover rule.
- **Studio is Go.** `looptender/looptender-studio` is a Go module exporting an
  `http.Handler` with embedded templates and assets. The core imports it and
  mounts it at `/s/<segment>/studio/`, behind the panel's guard and session.
  Studio talks to the core in-process through a `Backend` interface it
  declares, whose payloads are the Studio API's JSON
  ([details](../studio-api.md#looptender-studio-inside-the-core)).
- **One API for everything else.** The MCP server and the remote path
  use the same JSON over HTTP; scripts use the CLI.
- **Guard against the agent, not the person.** Pause and stop from any
  session; resume and approvals only from a person's session, with the OS
  presence check for grants; agents (MCP, CLI) can confirm only pause and
  stop, and can prepare any other review for a person to confirm.
- **Original scope.** No chat or thread views, no file browser, terminals
  or worktrees, no in-process plugin system, no mobile app, no component kit.
  Work now shows [recorded events](../studio-api.md#lane-events-and-actions)
  in a native lane’s Transcript tab when available. BB briefs, reports and
  transcripts stay in BB.

## Slice 1: one screen

Loops, lanes and accounts with state and usage burn, and a Needs-you list
with approve (resume) and pause/stop. Nothing else.

```text
┌ Looptender Studio ──────────────────────────── v0.5.0 · read 4s ago ──┐
│  3 loops │ 2 working │ 1 needs you │ 0 at limit │ 4 lanes            │
├─ NEEDS YOU ───────────────────────────────────────────────────────────┤
│  example-api    asked you     41h    Its own thread asked a person    │
│                                      [Stop]  [Approve…]               │
├─ ACCOUNTS ──── 5h ── week ── burn ──── runs out ── resets ── loops ───┤
│  claude-a      64%   38%    9%/h      in 4h ⚠     2h         2        │
│  codex-a       12%   51%    1%/h      after reset 4d         1        │
│  grok-a         —     —      —         —           —         1  ⓘ     │
├─ LOOPS ─── account ── model ──────── lanes ── last check ── sends ────┤
│  example-api   claude-a  opus-5-5     2 ▸     1m          141/200     │
│    ├ docs page        working                                         │
│    └ review           working                                         │
│  example-docs  codex-a   default      0       4m           20/200     │
│  ▸ inactive (1) · archived (2)                                        │
└───────────────────────────────────────────────────────────────────────┘
```

Usage burn is the main reason to open the screen: several lanes on one
account can use up a weekly window without anyone noticing. Each account row
shows its windows, the rate of use per hour from its recent readings, when the
window runs out at that rate and whether that is before it resets, and how
many loops use it; each loop names its account, so its lanes' share is visible
by account. A lane's own token use is shown only where a harness reports it in
a structured form; today none does, so lane rows carry state, not usage, and
the API says so rather than showing zero.

Numbers and short labels; a caveat goes in a tooltip; amber only in Needs-you
and for a window that runs out before it resets; red only for errors; no
coloured left borders. Approve opens the review the core returns and confirms
it once.

**Core side (this repository):** the Studio API v2 on the panel process
(info, snapshot, event stream, prepare and confirm through the existing
review and person-only checks), Studio mounted at `/s/<segment>/studio/`, and
`--studio-dir` to serve static files there in place of embedded Studio. No `state.json` change. Tests use fictional fixtures.

**Studio side** (`looptender/looptender-studio`): the screen, built against
the contract and recorded fixtures.

## Retiring the panel

The owner approved retiring the panel on 2026-12-07. From now on the panel
gets no new features; fixes only. v0.6.0 removes it on macOS and
Linux; Windows keeps the read-only `dock`. See [what a former user should
use](../dock.md#if-you-used-the-old-page). The comparison below distinguishes v0.5.0
(Studio `1406698971b7`) from v0.6.0. Selected loop diagnostics
first appeared in [Studio #100](https://github.com/looptender/looptender-studio/pull/100)
at `4fff5152`. The [embedded Studio](../../go.mod) also shows
device activity and daily BB context readings. See the open checks under
[Looptender Studio](../roadmap.md#looptender-studio-replacing-the-panel-planned).

| Panel job today | Studio replacement | Slice | Studio now |
| --- | --- | --- | --- |
| Overview: loops, states, counts | the Overview screen's counts and Loops table | 1 | shipped |
| Needs you | the Needs-you list | 1 | shipped |
| Pause, stop, resume (and pause/stop all) | Needs-you and loop actions through `api/v2` prepare/confirm | 1 | shipped, with Pause all… and Stop all… on the Overview (#930) |
| Lanes of each loop | Overview and Work | 1 | v0.5.0: embedded local Studio shows recorded BB lane titles. The API withholds them by default. |
| Account quotas and usage | the Accounts screen with usage burn; every account listed with its provider, "no reading" when there is none | 1 | shipped |
| Opening from the menu | **Open Studio** (`--allow-changes --studio`) | 1 | v0.5.0 opens Studio, but its two account items open classic. From v0.6.0, **Open Account in Studio…** and **Manage Account in Studio…** open Accounts. Every menu row that opens Studio adds `--allow-changes` and asks before replacing a weaker panel. The running-lane count opens Work for that loop. |
| Opening from the CLI | [Opening the panel](../dock.md#opening-it-with-one-command-keepgoing-panel) | 1 | v0.5.0 opens Studio for `panel` and `panel --loop`, classic for `panel --account`. Only `studio remote` exists under `studio`. v0.6.0 adds local `studio`, `status`, `stop` and `list`. Both commands open Studio for accounts and accept `--loop NAME --work`, and refuse `--classic`. |
| Accounts: add, sign in, review selection, check, remove, order | Accounts screen | 2 | v0.5.0 includes reauthentication, quota refresh, ordering and reserves. v0.6.0 adds **Connect account…** and **Remove…**. Opening Accounts starts no sign-in. |
| Account usage updates on and off (`api/v1/account-usage-updates`) | Accounts row | 2 | v0.6.0 adds **Pause polling** and **Keep usage updated**. |
| Saved-accounts snapshot (`api/v1/accounts`) | Studio snapshot | 2 | Studio shows usage and placement. v0.6.0 also reports login and sign-in checks when available. This is a separate view of the catalog. |
| Routes: standard routes, switch thresholds, per-loop route arrangement (the reviewed route forms from #344) | Routes screen | 2 | shipped (#932): ranked standard routes with switch thresholds, reorder, off and on, and each loop's follow-standard or own list. Studio has no remove button: use `looptender routes remove` or `fallbacks remove`. v0.6.0 also [sets and clears switch-at](../fallbacks.md#proactive-quota-switch-switch_at) for a Claude Code or Codex route on a loop's own list ([Studio #143](https://github.com/looptender/looptender-studio/pull/143)). From v0.6.0, [Add route](../studio-api.md#routes) lets a person review and confirm a Claude Code or Codex subscription route for the standard list or a headless loop’s own list. [Offline checks](../testing.md#standard-route-list) cover model names containing a slash on both lists. Installed browser and provider checks remain open |
| Route plan preview (`api/v1/routes/plan`) | the Routes screen's "what if" view, from the same planner | 2 | shipped (#932), read-only |
| Send allowance and timing (switch, reserve) | Routes screen, per loop | 2 | shipped (#932): each loop's send allowance and timing reserve, and the device's timing switch |
| Handoff and local claim approvals (`api/v1/handoff-requests`, `api/v1/local-enrollment`) | Needs-you list, as approvals | 2 | shipped (#936) |
| Enrollment grants (enroll, advance, re-enroll) | the same approvals, each with the OS presence check; withdraw never prompts | 2 | shipped (#936), with the macOS presence helper (#820); no person has confirmed the real prompt |
| Ignoring a loop (`api/v1/loops/ignored`) | a loop action in the detail drawer | 2 | shipped (#930), labelled Archive |
| Showing identifiers on request | a switch in local [Settings](../studio-api.md#settings-and-notices) | 2 | shipped (#928). v0.6.0 explains what can load with identifiers hidden and lists affected API endpoints on request |
| Versions: replace a loop's build, and Undo | [CLI replacement and Undo](../operations.md#replacing-a-loops-private-build) | 2 | v0.6.0 adds `looptender build replace` and `looptender build undo` with the guards and private backups the old page had. Studio has no such action. A run on an active loop remains open. |
| Versions: which build each loop, the BB plugin and the menu runs | [`looptender build list`](../operations.md#list-the-builds-in-use) | S8 | v0.6.0 adds the command, compared row by row with the old page's report on one fixture. Studio shows its own build and, in the loop detail, the build of the last check. |
| Notification choices | Studio settings, one row each | 2 | shipped (#928): each kind of notice and the browser switch are saved |
| Browser notifications: asking permission, showing them and the list of recent notices | Studio Settings, from the snapshot | S8 | From v0.6.0. [Studio #141](https://github.com/looptender/looptender-studio/pull/141) asks for permission when the person selects **Allow in this browser…**, shows new notices while a Studio page is open and lists recent ones. Core serves the notices ([#1503](https://github.com/looptender/looptender/pull/1503)). Not yet seen in a real browser. |
| Loop page: detail, limits, last check, build freshness | a loop detail drawer from the Loops table (state, limits, last check, build) | 2 | shipped: state, reason, route, lanes, wakes, last check, and limits and build freshness (#930) |
| Loop page: assignments | the detail drawer | 2 | shipped (#930) |
| Loop page: saved PR observation (`api/v1/pr-delivery`) | **Activity and saved PR** in Overview or Work | S8 | Shows saved check and review summaries with freshness at read time, even without a [repository link](../testing.md#studio-repository-link). Reading again checks local records without contacting GitHub. |
| Usage page (`api/v1/usage`) device totals | [Device activity](../dock.md#read-device-activity-in-overview) in local Overview | S8 | From v0.6.0. With identifiers hidden, **Read activity** (on main, a last line that loads by itself) shows coverage and seven UTC dates of totals. Checks that sent nothing include withheld wakes. Studio flags gaps in check and send records separately from gaps in reset records. |
| Usage page per loop | The same selected loop's activity | S8 | Shows checks that sent nothing and how many were withheld wakes. From v0.6.0, the optional **Activity breakdown** groups withheld wakes by reason and messages by type. The drawer also shows total sends and the latest available context reading. Counts can be lower bounds or unavailable. The same report shows daily BB context readings when recorded for the current target. |
| Freeing disk used by finished lanes (a filed [lane cleanup](../lane-disk.md#cleanup-a-person-frees-what-the-inventory-lists)) | Needs-you list, as an approval | S8 | From v0.6.0, Studio shows the request and gives the review the old page gave. A [fixture test](../testing.md#lane-cleanup-in-studio) frees only the listed items. Studio shows the total of disk used by lanes while a cleanup request is pending (from v0.6.0, [#1501](https://github.com/looptender/looptender/pull/1501)). |
| Loop page: earlier and later loops of the same work, migration review counts, permission history and the Sessionpipe wake line | the detail drawer | S8 | In the detail drawer (from v0.6.0, [Studio #142](https://github.com/looptender/looptender-studio/pull/142) and [#1501](https://github.com/looptender/looptender/pull/1501)). Studio links the listed loops and calls others "a loop not listed here". |
| Usage page: spaced wakes, individual resets and measurement exports of one loop | [`looptender status`](../operations.md#savings-figures), in full | S8 | Not in Studio. The owner accepted this on 2026-12-25: they are diagnostics for one loop, and `status` shows them. `status` prints measurement exports, and says when reset records may be missing, since [#1506](https://github.com/looptender/looptender/pull/1506) (from v0.6.0), which compares each remaining Usage fact on one fixture. |
| Setup map, router card and terminal commands to copy | none | S8 | Not in Studio. Accepted as deliberate omissions on 2026-12-24 ([D10](../releases/v0.6.0-plan.md#4-decisions-decided-2026-12-24)). |
| Host load and disk notices | one notice line in the screen's header, from the snapshot | 2 | shipped (#928), also on the Settings page |
| A person's panel taking over one an agent started | the same process keeps its takeover rule | 1 | kept |

From v0.6.0 `looptender panel` and `looptender studio` refuse
`--classic` and open nothing. The [authenticated local root](../dock.md#access-through-keepgoing-panel)
leads to Studio. An opening an older command asks for, whether for the old page,
a loop or an account, lands in Studio. An old address that ends in `#/loop/KEY`
or `#/accounts/ID` opens Studio's Overview, because a browser never sends that
part to the panel and Studio does not read it. Windows keeps `looptender dock`.

### Jobs with no replacement

A check of the old page's source against Studio and the command line found these
ten jobs that neither covers. The owner accepted on 2026-12-25 that they go
without a replacement. The source of the
page (`dockui/dock.js`) stays, for Windows, and so does the route editor behind
it (`panel_routes.go`), which nothing serves now.

| What the old page did | Nearest thing now |
| --- | --- |
| Make several route changes in one review and one save | One review per change. Core accepts a whole order at once; Studio's page sends one change |
| Undo a route change for 30 seconds after saving | Make the opposite change |
| Make up to 64 loops follow the standard list in one review | One loop at a time in Studio, or `looptender routes follow-standard` for each |
| One feed of recent activity across all loops | A loop's own activity, or `looptender timeline` for each |
| A "next step" sentence on each thing that needs you | The reason and the actions Studio offers |
| Which loops use or hold each route | Each loop's own route |
| Other routes to pick when two routes share an account near its limit | The warning alone |
| One "inspect supervision" verdict for a loop | The facts in the loop's detail, or `looptender status` |
| Pause this page's updates, and read now | Reload the page |
| A prompt that the page is from an older build | None |

In local Studio, show identifiers in Settings, then choose
[Read diagnostics](../dock.md#check-one-loops-diagnostics-outside-classic)
for one loop. Showing identifiers alone does not fetch the report. It can
include the repository, PR number and short commit ID. Studio keeps it out
of browser storage and clears it when you hide identifiers or change loops.

The [CLI comparisons](../testing.md#classic-diagnostics-outside-studio)
cover selected fields on one loop at a time. The remaining Usage details
(spaced wakes, individual resets and measurement exports) are at the command
line only, which the owner accepted on 2026-12-25.

The S3/S5 tests in [studio_classic_parity_test.go](../../cmd/looptender/studio_classic_parity_test.go)
compare standard and per-loop route additions, loop detail and repository
links on matched fixtures. They leave browser interaction, provider sign-in,
installed builds, macOS menu and VoiceOver, and replacement and Undo on
an active loop unverified. [Windows command tests](../testing.md#studio-commands-on-windows)
cover offline listing and, from v0.7.0, [Studio with Ask](../windows.md#studio-on-windows), otherwise read-only.
Changes from Studio on Windows remain open.

### Status on December 24, 2026

Checked in source and on fictional fixtures against the Studio pinned
then (`f302ef205e94`). The table above also covers the later Studio work that
[#1501](https://github.com/looptender/looptender/pull/1501), [#1502](https://github.com/looptender/looptender/pull/1502) and [#1503](https://github.com/looptender/looptender/pull/1503) brought to Core.
Nothing here was checked on an installed build. For the six items in [#1080](https://github.com/looptender/looptender/issues/1080):

| Item | In source | Still open |
| --- | --- | --- |
| Connect a new account with a label | Done | A person's real provider sign-in and clicks on an installed build |
| Remove an account | Done | Clicks on an installed build |
| Replace a loop's own build, and undo it | Done at the command line | A person's run on an active loop |
| Add a route | Done for Claude Code and Codex on the standard list, and on a headless loop's own list. Both pages refuse a route that continues in a BB conversation; `looptender routes add` covers it | Clicks and a provider check on an installed build |
| Open one account directly | Done | A click in the installed macOS menu |
| A page on Windows | [Studio](../windows.md#studio-on-windows), read-only apart from Ask, from v0.7.0; none in v0.6.0 | Nothing for v0.6.0: [decided](#windows-keep-dock-or-wait-for-studio) that `dock` stays there until v0.7.0 |

The removal is in source. On 2026-12-25 the owner accepted what it takes away: the
ten [jobs with no replacement](#jobs-with-no-replacement), and the remaining Usage
details in Studio, which `looptender status` shows. Browser notifications and
the loop details are in source; a real notification and an installed check are
open.

Two files from `dockui` stay on every platform: `dock.css`, which the opening
page uses, and `expired.js`, which the expired-session page uses. `index.html`,
`dock.js` and `routes-help.html` are built into the Windows program only.

### Windows: keep dock or wait for Studio

**Decided 2026-12-24** ([D1](../releases/v0.6.0-plan.md#4-decisions-decided-2026-12-24)): removing the classic page does
not wait for Studio on Windows. `dock` stays there, read-only, until v0.7.0. The
findings below come from reading the source; nothing was run on Windows for them.

What is left of the old page, and the order for removing it in v0.7.0, is in
[What is left of the old panel](old-panel-removal.md), accepted on 2026-12-27.

In v0.6.0 `looptender panel` and `looptender studio` refuse to open on Windows.
v0.7.0 adds a [Studio](../windows.md#studio-on-windows) that is read-only apart from
Ask and needs none of the first three points below: it runs in the terminal, so
the process whose parents Ask checks is its own. Studio's page has no code tied to one operating
system. The full process, with changes, needs:

- **Caller identity.** The panel cannot read which process opened a window on
  Windows, so it treats every window as opened by an agent. Resume, account,
  route and approval actions would all be refused. This needs a Windows reader
  for the process behind a connection and its parents.
- **A private control channel.** The panel uses a Unix socket and file modes to
  keep other users out. Windows needs access-list checks on the socket and the
  launch file, and a test that the socket works there.
- **Starting in the background.** The panel passes its child a Unix `PATH` and
  drops variables Windows programs need, such as `SystemRoot` and `LOCALAPPDATA`.
- **Honest refusals.** Subscription switching, build replacement, skill editing
  and the presence check do not exist on Windows. Studio must say so.
- **Tests on a Windows runner**, then a person's check on a Windows device.

| Choice | Cost | What people on Windows get in v0.6.0 |
| --- | --- | --- |
| Keep `dock` on Windows | Small. The classic page's files and read-only API stay in the program, about 12,000 lines of page code, and still need fixes. Its write actions and `panel --classic` can still go on macOS and Linux. | The same read-only page as today |
| Wait for Studio on Windows | Large: several pull requests, with caller identity and the private channel each needing a security review. S8 and v0.6.0 wait for them. A read-only Studio is smaller, because it can skip caller identity. | Studio, with some actions refused |

**Decided:** keep `dock` on Windows for v0.6.0. A read-only Studio there in v0.7.0
was a recommendation then, and was accepted on 2026-12-27. The v0.6.0 journey is on macOS and the
[v0.7.0 journey](../releases/v0.5.0-plan.md#6-versions-up-to-10-working-plan) covers Windows, so waiting would
hold the release for a platform it does not promise. The cost is that the old
page is retired on macOS and Linux first, and its code is deleted later.

Beyond classic, v0.5.0 includes Schedules, Cortex memory and a Skills
inventory without file bodies. From v0.6.0, [Work](../studio-api.md#snapshot)
lets you hide or restore settled or failed lanes in All, move coordinators
within a group and reorder lanes within a coordinator. Pending decisions stay visible. The browser saves opaque preferences
for this origin only. They never change supervision. For BB lanes, local embedded Studio
and local snapshots with `?identifiers=1` use `organizeKey` to follow a child
across list changes. Links still use the positional ID. Invalid or duplicate
child references get no key. Redacted, remote and cloud snapshots omit it.

[Personal skill documents](../studio-api.md#personal-skill-documents) on
main require a person's local session with full changes on macOS or Linux.
Agent, remote and cloud sessions cannot read or save documents.
A read must match one visible, regular, singly linked personal file.
Creating or editing a direct personal
`SKILL.md` in the Agents, Codex or Claude Code folders requires review and
confirmation. Nested copies, including synced copies, are read-only.
Project and route copies and paths through symlinks are unavailable.

## Remote access

Reaching your own machine's Studio from anywhere is a first-class goal, and
Studio is the remote path. Telegram is reduced to optional redacted alerts (a
fixed notice with no task, note, path or identifier, and a link to Studio):
its chats are not end-to-end encrypted, so its controls are candidates to
retire and its planned chat mode (TG5) is superseded.

The first slice, over a private network with passkeys, is proposed in
[Studio remote access, slice 1](remote.md).

### Presence-bound approvals

The part of remote access that is designed now is how a person approves from
another device. It is the same wherever the request travels:

1. **Register.** In a local Studio session (a person's session on this
   machine), the person registers a passkey (WebAuthn, platform authenticator,
   user verification required) for each remote device. The core keeps the
   public key, the device name and the registration time; registered devices
   are listed and revocable locally. A device cannot register itself
   remotely.
2. **Prepare.** From the remote device, `prepare` returns the review as
   today, plus a `challenge`: random bytes bound to the review's digest (the
   exact control record and change), the session, the loop key and the
   action, valid for the review's two minutes.
3. **Confirm.** `confirm` must carry a WebAuthn assertion over that challenge
   with the user-verified flag set, from a registered passkey, with a
   signature counter that has moved forward when the authenticator reports
   one (synced passkeys report 0). The core verifies the assertion,
   the RP ID (the configured public host) and that the review is unchanged,
   then applies it once. The session cookie alone never confirms an approval
   from a remote device.
4. **Record.** The control record notes the change with origin
   `studio-remote` and the passkey's device name.

What this guarantees: an agent that goes through Looptender, a stolen cookie,
a relay or a tunnel cannot approve, because none can produce a user-verified
assertion from a registered device. A process running as the person that
writes the registered-device list directly is not stopped; see the
[slice 1 threat model](remote.md#threat-model). What it does not: a page that renders a different review
from the one being signed could mislead the person, so remote control is offered
where Studio's code reaches the device unaltered: over the private network
(step 1 below) or from a pinned client (step 2). Through a third-party tunnel
(step 3) the provider could alter the page, and its documentation says so. Pause and stop need a
signed-in remote session but no fresh assertion, since they only restrict. On
the local machine the OS presence check (Touch ID or password) plays the same
role for grants.

### Reach, in order

1. **Private network.** Free, no infrastructure from us, end-to-end
   encrypted. The core joins the person's tailnet as its own node and serves
   HTTPS there, with `tailscale serve` to a loopback port as the fallback; the
   node's tailnet name is the passkey RP ID. See
   [the transport in slice 1](remote.md#transport).
2. **A Looptender relay**, the "just works" option: the core keeps an outbound
   connection, a device pairs once by scanning a QR code shown in local
   Studio, and the two ends share an end-to-end encrypted channel the relay
   cannot read and holds no keys for. Studio's code must be pinned on the
   device (an installed shell or a pinned installed web app) before the relay
   carries control; until then it carries read-only status. Abuse limits are
   per account: device, connection and bandwidth caps, and forwarding only
   between a core and its own paired devices. A hosted service is Pro under
   the licensing note unless the owner decides otherwise.
3. **The person's own Cloudflare Tunnel or ngrok** works with the same
   public-URL setting and passkeys, documented with its caveat that the
   provider terminates TLS and sees plaintext.

Remote access waits for real authentication, as the roadmap says: nothing is
reachable from another device before passkey approvals work, and nothing is
hosted in slice 1.
