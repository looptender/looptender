# An agent can bring the menu up, and the menu can start at login (design)

Status: **accepted by the owner on 2027-01-02**, every
[question](#questions-for-the-owner) as recommended except the timing in
question 7: the [rule text](#6-proposed-agentsmd-text) is in AGENTS.md with this
acceptance, ahead of the code. **Built so far, in source only:** Start at login
and the setup question, in the menu, `init` and `looptender menu login`
([what it does](../../integrations/macos/README.md#start-at-login)); and
`looptender menu open` and `menu status` for a person, with the offer at the
end of `init` in a person's terminal
([what it does](../../integrations/macos/README.md#opening-the-menu-from-a-terminal));
and Studio's switch in Settings and its question on Overview
([what they do](../../integrations/macos/README.md#start-at-login)).
The limited menu is built for both kinds, with its marker honoured by
`looptender` ([what it does](../../integrations/macos/README.md#a-limited-menu));
as built, the marker also closes the list of commands such a menu may run.
The launch at an agent's request is built, with its limits, the setting, the
quit from the menu and `init` in an agent's session
([what it does](../../integrations/macos/README.md#opening-the-menu-from-an-agents-session));
as built, the setting, the pacing and the quit live in their own record,
`menu-agents.json`, not in `menu-open.json`, and the setting is changed with
`looptender menu agents on|off`.
**Not built:** **Confirm it's you…**, the Studio header words, and a row for
the setting in the menu and in Studio. The page was written on 2027-01-02 against `main` at
`fff563a13` and is kept as accepted; "proposed" and "recommended" below are the
words it was accepted in.

## What this is about

Today a person has to open the Looptender menu app by hand. Two things are
wanted:

1. An agent can ask Looptender to open the menu, above all when `init`
   finishes.
2. A person can turn on **Start at login**, and is asked about it once during
   setup.

**What keeps running is not the menu.** Supervision, the background poller and
the router are user services (launchd on macOS, systemd on Linux). They run
whether or not the menu or Studio is open, and noticing work in a goal folder
or in Notes is done by the poller, by Studio or by a terminal command. The menu
is the person's window onto those services: it shows state, posts notices and
opens Studio. Nothing on this page makes the menu a thing that must run, and
nothing here changes what the services do.

## What the code does today

Read on `main` at `fff563a13`; file names are where to look.

- **How the menu starts.** With no arguments, from an installed
  `builds/<id>/` folder, the menu uses the `looptender` program beside its own
  app after checking the app's `Info.plist`, bundle identifier and signature
  (`integrations/macos/Sources/KeepgoingMenuCore/Launch.swift`). Any argument
  turns that off, and then `--executable` names the program.
- **How it relaunches for an update.** It starts the new build as an ordinary
  child process with the same arguments and the environment it has
  (`start(_:)` in `Sources/KeepgoingMenu/main.swift`). So whatever environment
  the first menu had, every later one keeps.
- **What a menu started from an agent's shell does.** It reads its own
  environment. With `BB_THREAD_ID` or a supervised-loop marker present it shows
  "Launched from a BB thread — relaunch from Finder for full Studio controls"
  and its loop, lane and account rows stop asking for full management
  (`launchEnvironmentWarning` and `fullManagementOpening` in `Menu.swift`).
- **What the menu passes on.** Every `looptender` command the menu runs gets a
  fixed, short environment without the markers (`LocalClient.environment` in
  `Client.swift`).
- **How Studio decides "opened by a person".** The panel reads the markers in
  the environment of the command that opened it and of that command's parent
  processes (`panelCallerKind` in `cmd/looptender/panel.go`,
  `peerChainMarked` in `panel_peer.go`), and a Studio session carries person
  authority only when that caller was a person (`isPersonStudioSession` and
  `nonPersonSessionReason` in `panel_changes.go`). The menu is a parent of the
  command it runs, so a menu that has the markers makes every Studio session
  opened from it a non-person session, even though the command's own
  environment is clean.
- **The services already clear the markers on purpose.** The loop service and
  the router service write `BB_THREAD_ID` (and, for the router, the
  supervised-loop marker) as empty in their launchd files
  (`service_launchd.go`, `router_service.go`). Each is installed only by a step
  a person takes or confirms.
- **`init`** prints a summary and the next command. It does not mention the
  menu.
- **Start at login** does not exist. The menu's README says it is planned, and
  that the menu never reads or changes Open at Login.

The consequence that shapes this design: the markers are the only thing that
tells Looptender an agent is behind a menu, and they travel only by process
inheritance. Any launch that goes through the operating system's app launcher
gives the menu a clean environment and a clean parent. That is what makes the
launch safe from the caller's influence, and it is also exactly how agent
authority would quietly become person authority if nothing else recorded where
the request came from.

## 1. How an agent asks, and who starts the app

### The request

One new command, `looptender menu open`, with no options that name a path, an
argument or an environment value. `init` calls the same code. The caller can
say "open the menu" and nothing more.

Looptender, not the caller, chooses everything:

- **Which app.** Only the menu app in Looptender's own install: the
  `LooptenderMenu.app` in the same `builds/<id>/` folder as the running
  `looptender` program. It is checked the way the menu checks a new build
  before relaunching (readable `Info.plist`, the expected program name and
  bundle identifier, `codesign --verify --deep --strict`). A `looptender` that
  is not in an installed build folder (a development build, a Homebrew
  install, a release archive, none of which carry the menu app) has no menu to
  open and says so.
- **Which arguments.** None for a person's request. Exactly one fixed word,
  `--opened-for-agent`, for an agent's request. There is no `--executable`:
  the menu finds the program beside its own app, as it does when opened from
  Finder. The menu's launch decision is changed to accept that one word and
  still use the installed-build path.
- **Which environment.** None from the caller.

### Three ways to start it, compared

| | Launch Services (`/usr/bin/open`), fixed arguments | A per-user launchd agent the person installed once | A login item |
| --- | --- | --- | --- |
| **Who starts the process** | The system's app launcher, on Looptender's request | launchd, when Looptender asks it to start the installed job | The system, at login only |
| **Environment the menu gets** | The desktop session's own, not the caller's. No marker unless someone put one in the session's environment | What the job file says, plus launchd's defaults. The file can blank the markers, as the two existing services do | The desktop session's own |
| **Parent process** | launchd, not the caller | launchd | launchd |
| **Can the caller choose the program or arguments** | No: Looptender builds the whole command, and passes no `--args` from the caller and no `--env` | No: both are fixed in the installed file | No: there is no request at all |
| **Works before the person has done anything** | Yes | No: the person must install the job first, which is the step this feature is meant to remove | No |
| **Can it open the menu on request, now** | Yes | Yes, once installed | No. It only acts at the next login |
| **One menu only** | The launcher brings forward nothing and starts nothing when the app already runs (without `-n`) | launchd runs one copy of a job, but does not know about a menu the person opened from Finder | Same as Finder |
| **macOS 13 and later** | `open -g` (do not bring to front) exists on every supported version. The menu app already needs macOS 13 | Works. The job is listed in System Settings under Login Items, "Allow in the Background", and the system tells the person a background item was added | `SMAppService.mainApp`, macOS 13 and later. Listed under "Open at Login" |
| **Linux** | Nothing: there is no menu app on Linux | Nothing to start | Nothing to start |
| **Windows** | Nothing: there is no menu or tray app on Windows | Nothing to start | Nothing to start |

**Recommended: Launch Services, with arguments fixed by Looptender.** It is the
only one of the three that works at the end of the very first `init`, it starts
the app the same way a double-click does, and it gives the caller no influence
over what runs. The launchd agent needs a person's install step first, and a
login item cannot answer a request. The login item is the right tool for the
other half of this page ([section 5](#5-start-at-login)).

The exact command is `/usr/bin/open -g <verified app path>` for a person, and
the same with `--args --opened-for-agent` for an agent. Never `-n` (a second
copy), never `-a` (a search by name), never `--env`.

**Linux and Windows.** There is no menu app on either, so `menu open` and the
`init` offer say "There is no menu app on this system. Open Studio with
`looptender panel`." and do nothing. No Linux or Windows equivalent is
proposed.

## 2. Authority

### Why the answer is not "drop the markers"

A launch through the system's launcher drops the markers whether anyone wants
it to or not. If that were all, a menu an agent asked for would be
indistinguishable from one the person opened, every Studio session opened from
it would carry person authority, and the marker checks on Ask, switching,
launches and the rest would have been turned off by asking for a menu first.
Nothing would record that it happened. So the clean environment is kept for
what it is good for (the caller cannot steer the program), and the origin
travels separately, as a fact Looptender itself states: the one fixed word on
the command line, which Looptender writes and the caller cannot add to, remove
or change through `menu open`.

The word is used instead of an environment marker because the menu's update
relaunch already passes its arguments on unchanged, so a menu that updates
itself stays what it was. It is used instead of a file alone because a file
cannot say which start it belongs to.

### What a limited menu may do

Two kinds of menu are limited, in exactly the same way:

- a menu opened at an agent's request, which carries the fixed word; and
- a menu whose own process carries a BB thread or supervisor marker
  (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`),
  which is a menu started from an agent's shell.

Both show the same first line, both offer the same **Confirm it's you…** action
to lift the limit, and both put the same marker on the commands they run. The
build must cover both: the table below, the confirmation and the refusals apply
to either, and a test that passes for one kind must exist for the other.

| It may | It may not, until a person confirms |
| --- | --- |
| Show loops, lanes, accounts, usage and the build line | Open Studio with person authority: every Studio session it opens is a non-person session, refused Ask, switching, launches, account changes, approvals, going away and every other person-only action, each with a reason that names the menu's origin |
| Post notices | Resume a loop or clear a hold |
| Pause and stop, with the usual review (anyone may; stop and pause win) | Turn on Start at login, or change any setting only a person may change |
| End an away state ("I'm back"; anyone may end it) | Answer the setup question: its row is hidden in a limited menu, not shown disabled |
| Open Studio to look and to use loop controls | Relaunch itself into a menu without the word |
| Quit | |

The rule in AGENTS.md lists less than the left column: it names state, notices,
pause, stop and Studio without person authority. Ending an away state and Quit
are also in the table because both are already open to anyone under existing
rules (an away state is ended or lowered by anyone; quitting the menu leaves
supervision alone). Listing them grants nothing.

This is the authority a menu started from a thread has today, with one thing
tightened: today such a menu's **Resume…** acts as a person, because the
command it runs has a clean environment. In a limited menu of either kind,
Resume waits for the confirmation below. That is
[question 3](#questions-for-the-owner).

How it is enforced: a limited menu of either kind gives every `looptender` command it runs one new
marker, `LOOPTENDER_MENU_ORIGIN=agent-request`, and the panel's person check
and the client commands' person checks treat it as they treat the existing
markers. It is a cooperative check like them, not proof of anything: it records
truthfully what Looptender's own command did, and it does not stop some other
program from starting the app another way.

### How the origin is recorded and shown

- **In the menu:** a first line, always visible while it applies:
  "Opened at an agent's request · limited". Below it, one action:
  **Confirm it's you…**
- **In Studio:** a session opened from that menu shows the same words in its
  header, and each refusal says "this Studio session was opened from a menu an
  agent asked for; confirm it's you in the menu, or quit the menu and open it
  yourself".
- **On disk:** one small record in Looptender's state folder, `menu-open.json`,
  written by `menu open` before the launch: the time, whether a person or an
  agent asked, a hash of the caller's marker (never the thread id itself), the
  build, and the outcome (`started`, `already_running`, `refused` with its
  reason, `unknown`). `looptender menu status` prints it. Later it gains
  `confirmed_at` or `quit_from_menu_at`. It holds no path outside the install,
  no thread id and no account name.

No field of `menu-open.json` is ever read to lift the limit or to grant
anything. The limit is lifted only by the presence check inside the running
menu, or by a start that carries no word and no marker. The one refusal that
rests on the record, no agent-requested start after a quit from the menu, is a
cooperative check like the others.

### How the person gets full authority

Either of two ways, both one step:

1. **Confirm it's you…** in the menu runs the presence check Looptender already
   has for grants (Touch ID or the login password, through the presence
   helper). On success the menu drops the limit for the rest of its life,
   records `confirmed_at`, and its next update relaunch leaves the word out. A
   plain click is not enough on purpose: a click can be made by an agent that
   controls the screen.
2. **Quit the menu and open it yourself**, from Finder, Spotlight or the Dock.
   That start has no word and no marker. This always works, including on a
   build without the presence helper, where the menu says "Quit and open
   Looptender yourself for full controls" in place of the confirm action.

The person is never locked out: pause and stop work throughout, a terminal the
person opens has full authority throughout, and Studio opened from that
terminal is unaffected by how the menu was started.

### When a menu is already running

`menu open` starts nothing and changes nothing about the running menu. A menu
the person opened stays a person's menu; an agent's request cannot lower it. A
limited menu stays limited; a person's `menu open` from their own terminal says
"The menu is running, opened at an agent's request. Confirm it's you in the
menu, or quit it and run this again."

## 3. Limits

| Limit | Rule |
| --- | --- |
| **One menu per user session** | Before launching, Looptender reads the menu's own heartbeat record and checks that its process is alive; a running menu means `already_running` and no launch. The launch never asks for a new instance, so the system's launcher is the second guard |
| **No relaunch loop** | An agent's request starts a menu at most once in 10 minutes and 6 times a day on a device. After the menu is quit from its own **Quit** item (recorded as `quit_from_menu_at`, which is what is known: the item was chosen, not who chose it), agent requests are refused until the menu is next opened without the word: a quit from the menu wins. A menu that exits by itself within 10 seconds of an agent-requested start counts as `unknown` and is not followed by another start |
| **A stop or pause is standing** | A request from a supervised session whose loop is stopped, paused or held is refused, read from the loop's control record just before the launch, as `lanes spawn` does. A record that cannot be read refuses. A person's own request is never refused by a loop's state |
| **The person said no** | A device setting, **Let agents open the menu**, on by default ([question 1](#questions-for-the-owner)). Anyone may turn it off; only a person may turn it on |
| **Headless or remote** | Nothing is opened unless the caller is in the desktop session of the user logged in at the screen: launchd reports the session as `Aqua`, the console user is the calling user, and the caller's environment and parents show no SSH session. Otherwise `refused: no desktop session`. A screen-sharing session looks like the desktop and is treated as one |
| **No focus stealing** | `open -g`, and the menu is an accessory app with no Dock icon and no window. A limited menu shows no alert or question at start: a start problem exits quietly and is reported by `menu open`, and the setup question's row is hidden until the limit is lifted or a person starts the menu themselves |
| **Unknown outcome** | After the launch Looptender waits up to 10 seconds for a heartbeat from a new menu process. No heartbeat, or a launcher error it cannot classify, is `unknown`: recorded, counted against the day's cap, printed, and never retried. The person is told to open the menu themselves |
| **No installs** | `menu open` registers nothing, writes no launchd file and does not turn on Start at login |

An away state does not refuse the request: the headless rule already covers a
machine nobody is at, and a menu waiting in the menu bar for the person's
return steals nothing.

**The rule is the floor.** AGENTS.md names fewer limits than this table: it
does not mention the refusal for a session whose loop is stopped, paused or
held, the 10-minute and daily numbers, or the 10-second wait. Each of those is
a further refusal on top of the rule. None of them widens it, and a build may
add refusals of this kind without a rule change but may not drop one the rule
names.

## 4. `init`

The offer comes last, after the summary, and only on macOS with a menu app in
the install and no menu running.

**In a person's own terminal** (interactive, no marker, no agent among the
parents):

```
Open the Looptender menu now? It sits in the menu bar, shows your loops and opens Studio. [Y/n]
```

Yes starts it as a person's menu, with full authority and no word. Then the
setup question of [section 5](#the-setup-question), if it was never answered.
With `--non-interactive`, or when standard input is not a terminal, nothing is
asked or opened and one line is printed: `Menu: not opened. Run looptender menu open.`

**In an agent's session:** nothing is asked, because an agent cannot answer for
the person. `init` requests the menu as an agent and prints one of:

```
Menu: opened at your agent's request, limited. In the menu choose "Confirm it's you…", or quit it and open Looptender yourself, for full controls.
Menu: already running.
Menu: not opened (no desktop session). Open Looptender from Finder when you are at the computer.
Menu: not opened (it was quit from its own menu; agents do not reopen it). Open Looptender from Finder.
Menu: not opened (turned off for agents). Open Looptender from Finder.
Menu: not opened (this install has no menu app). Open Studio with looptender panel.
Menu: the start could not be confirmed and was not retried. Open Looptender from Finder.
Start at login: not asked. Only a person can answer; it is off. Turn it on in the menu or in Studio's Settings.
```

`init --no-menu` skips the request in either kind of session. `--dry-run`
opens nothing. The lines are written for the agent to pass on to the person.

The difference in one sentence: a person's terminal is asked and gets a full
menu; an agent's session is not asked, gets a limited menu that says so, and is
told what only the person can do next.

## 5. Start at login

In scope, as a person's switch that is off until a person says yes. It is
related to the agent launch only in that both end with a menu in the menu bar;
nothing about it gives an agent anything.

### What registers it on macOS

| | Login item through `SMAppService.mainApp` | A per-user launchd agent |
| --- | --- | --- |
| **Who registers** | Only the app itself, while it runs | The `looptender` program, as for the two services |
| **Where the person sees it** | System Settings, General, Login Items, in the **Open at Login** list, by the app's name | The same page, under **Allow in the Background**; for an ad hoc build the item is shown by its program name as from an unidentified developer |
| **What the system tells the person** | A "Login Item Added" notice ([observed](#observed-since-with-a-scratch-app-on-one-mac)) | A "Background Items Added" notice |
| **How it is turned off** | The switch in the menu or Studio, or removing it in System Settings | The switch, or the toggle in System Settings, after which the file remains but does not load |
| **What it leaves behind** | Nothing in the person's Library | A file in `~/Library/LaunchAgents` |
| **How the app is started** | By the system's launcher, as a double-click | As a bare program by launchd; whether the launcher then treats a later `open` as the same running app has to be checked |
| **Across a new build** | The registration belongs to the app at one path. Each install is a new `builds/<id>/` folder with a new ad hoc signature, so the new build must register itself and the old one must unregister | A file that names `<root>/current/…` follows the install with no further step |
| **Ad hoc, unsigned-by-a-developer builds** | No entitlement, team or notarization is needed by the API. Not yet observed for this app: whether an ad hoc build registers without an approval prompt, and whether moving to a new build leaves a second entry | Works for ad hoc builds; this is how the two services run today |
| **Temptation to keep it alive** | None: a login item starts once | `KeepAlive` must stay off, so that Quit stays quit |

**Recommended: the login item, `SMAppService.mainApp`,** because it is the
system's own answer to "open this app when I log in": the person finds it in
the list they expect, under the app's name, and removing it there is the whole
undo. It is adopted only if the one experiment in
[section 7](#not-verified-and-what-would-verify-it) holds on an ad hoc build
across a change of build. If it does not, the fallback is the per-user launchd
agent on the `current` path, with `RunAtLoad`, no `KeepAlive`, the session type
limited to the desktop, and the markers written empty as in the existing
service files. The AGENTS.md sentence below is written to cover either.

With the login item:

- The person's answer is a device setting, `menu.start_at_login`, kept by
  `looptender`. The menu brings the system's registration in line with it each
  time it starts and when the setting changes: registers when the setting is
  on and the system says it is not registered, unregisters when it is off.
  (As built after review: it registers only once, right after a person turns
  the setting on. Later, "on" with no entry means the person removed it, in
  any build, and the menu turns the setting off instead of registering.)
- An update relaunch registers nothing. The system keeps one entry for the
  app's identifier, so the new build finds it listed and leaves it alone;
  re-registering would only repeat the system's notice. (As first written,
  this page had the old build unregister and the new one register; the
  [experiment](#observed-since-with-a-scratch-app-on-one-mac) showed that is
  not needed.)
- When System Settings says the person removed or disabled the item, the menu
  turns the setting off and says so once. The system's list wins; Looptender
  does not put it back.
- Studio's switch changes the setting. When no menu is running to apply it,
  Studio says "Applies the next time you open the menu."
- Turning it on is refused from an agent's session, from a Studio session
  without person authority and from a limited menu. Turning it off is open to
  anyone.
- A menu the system starts at login is a person's menu: the person asked for
  it, it has no word and no marker.
- Start at login starts the menu only. It installs, starts and restarts no
  service, and a menu that is not running changes nothing about supervision.

**Linux and Windows: not offered.** There is no menu app to start. The switch
and the question do not appear there. (The usual places would be an XDG
autostart entry on Linux and the per-user Startup folder on Windows; neither
is proposed until there is something to start.)

### The setup question

Asked once per device, by whichever of three places the person reaches first,
and never by or to an agent:

| Where | When | How |
| --- | --- | --- |
| `init` in a person's terminal | After the offer to open the menu, on macOS with a menu app in the install | A prompt, default No |
| The menu | Its first start by a person | A row at the top with **Yes** and **Not now**; never a window that takes focus |
| Studio | The first Overview in a session with person authority | A card with **Yes** and **Not now** |

The wording, the same everywhere:

```
Start the Looptender menu when you log in to this Mac?
Your loops keep running either way; this only puts the menu in the menu bar for you. You can change it later in the menu or in Studio's Settings. [y/N]
```

- **Default off.** Return, **Not now**, closing the card and any unclear answer
  all mean no.
- **Asked once.** Any answer on any of the three records `asked`, and the other
  two stop asking. The switch stays in the menu ("Start at login") and in
  Studio's Settings.
- **An agent running `init`** is not asked and nothing is recorded as asked, so
  the person still meets the question once. It prints the "Start at login: not
  asked" line from [section 4](#4-init).
- It says "when you log in", not "when the computer starts": a login item runs
  at the person's login, and nothing of the menu runs before that.

### Why not Studio at login

Not offered. Studio is a page that a short-lived panel process serves when
someone asks for it, and that process stops by itself when idle. Starting it at
login would open a browser window nobody asked for at every login, which is the
focus stealing this page rules out, and would leave a process with full local
management running with nobody in front of it. The menu is the thing worth
starting: it is quiet, and Studio is one click from it. What has to be running
all the time already is, in the services.

### Order of work

1. **Start at login and the setup question**, as its own small pull request,
   first. It is a person's switch only, touches no agent path, and the
   experiment it needs is short.
2. **`menu open` for a person and the `init` offer in a person's terminal.**
3. **The agent's request**: the fixed word, the limited menu, the record,
   **Confirm it's you…**, the limits, and `init` in an agent's session.

The AGENTS.md text for all three is in place from the acceptance of this page.
It permits; it builds nothing, and each step is still its own reviewed pull
request.

## 6. Proposed AGENTS.md text

Accepted as written, and in AGENTS.md since the acceptance of this page. One
sentence of the reach rule changed. Nothing else in AGENTS.md changed.

**Before:**

> Two exceptions: turning on subscription switching in Studio may install or repair looptender's router service on the same device, only as an action a person reviews and confirms, which agents, BB threads and supervised sessions are refused; and confirming a coordinator launch in Studio (the fifth case below) may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; nothing else installs or starts looptender.

**After** (the two existing exceptions are word for word as before):

> Four exceptions: turning on subscription switching in Studio may install or repair looptender's router service on the same device, only as an action a person reviews and confirms, which agents, BB threads and supervised sessions are refused; confirming a coordinator launch in Studio (the fifth case below) may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; a person may turn on Start at login for the menu app on macOS, in the menu, in Studio or by answering the setup question that is asked once, which registers only the installed menu app to start at that person's login through the operating system's own facility, is off until a person says yes, is refused from agents, BB threads, supervised sessions and a menu an agent asked for (a cooperative check), and can be turned off by anyone; and on macOS an agent's session may ask Looptender to open the menu app, at the end of `init` or with `menu open`, where Looptender starts only the menu app of its own install through the operating system's app launcher, with no path, argument or environment from the caller, in the background, only in the desktop session of the person logged in at the screen, never a second menu, capped, never retried on an unknown outcome, and not after a person quit the menu or turned this off; nothing else installs or starts looptender.

**Added directly after that sentence:**

> A menu opened at an agent's request says so, is recorded so, and carries no person authority: it shows state and notices, may pause and stop, and opens Studio only as a session that is refused every person-only action, until a person passes the presence check in that menu or quits it and opens it themselves; the origin is a fixed word Looptender itself puts on the menu's command line, a cooperative check and not proof of who asked.

Where the rule says "not after a person quit the menu", what Looptender can
know and records is that the menu's own Quit item was chosen
(`quit_from_menu_at`); the refusal rests on that.

## 7. What was verified, and what was not

### Verified by reading, on `main` at `fff563a13`

- The menu's start decision, its installed-build checks and that any argument
  turns the installed-build path off (`Launch.swift`, top of `main.swift`).
- The update relaunch starts a child process with the same arguments and sets
  no environment of its own, so it inherits the running menu's
  (`start(_:)` in `main.swift`).
- The menu reads the three markers from its own environment, shows a line, and
  stops asking for full management on loop, lane and account rows
  (`Menu.swift`).
- Every command the menu runs gets a fixed environment without the markers
  (`Client.swift`).
- The panel's caller kind comes from the markers in the opening command's
  environment and in its parents' environments, and person-only Studio actions
  need a person's caller and a person's session (`panel.go`, `panel_peer.go`,
  `panel_changes.go`, `studio_api.go`).
- Both launchd service files write the marker values empty (`service_launchd.go`,
  `router_service.go`).
- The menu app needs macOS 13 (`Package.swift`). The presence helper is a
  product of the same package.
- Nothing registers a login item or reads Open at Login today.

### Verified by a read-only check on one Mac (macOS 26)

Read from a shell whose environment carried one of the markers, changing
nothing:

- The shell's own environment had the marker.
- `launchctl getenv BB_THREAD_ID` returned nothing: the desktop session's
  launchd environment does not carry the marker.
- `launchctl managername` printed `Aqua` in that shell. So this check
  tells a desktop session from an SSH or background one; it does not tell an
  agent from a person, and the design does not use it for that.
- The console user was the calling user.

### Observed since, with a scratch app on one Mac

A person ran the login item experiment with a scratch app of its own
identifier, signed only for that computer, in two build folders:

- `SMAppService.mainApp` registered it with no approval prompt.
- macOS posted its own notice, "Login Item Added", saying the app will open
  when the person logs in and where to manage it. A person who turns Start at
  login on sees that notice.
- The status followed the app's identifier, not the build folder: the second
  build read "enabled" before it had registered anything. System Settings
  showed one entry after the registration moved to the second build.
- Unregistering from either build removed the entry.

So a build that finds the entry already listed registers nothing, which also
means moving to a new build posts no second notice. Not observed in that run:
the app being started by a login (no logout was made), and so which build
folder the system starts after an update. Both are a person's check on the
real menu app. The launchd fallback stays designed and unbuilt.

### Not verified, and what would verify it

No menu was started, quit or relaunched, no service was touched, nothing was
built and nothing was registered. Each row is an experiment for the
implementation, in a scratch home with a scratch build and a bundle identifier
of its own, never against a running menu or an installed service.

| Not verified | Experiment |
| --- | --- |
| That an app started with `open` from a shell that has the markers gets none of them and has launchd as its parent. This is the documented behaviour and fits the check above, but no start through the launcher was observed | Start a scratch app that writes its environment and parent to a file, with `open -g` from a shell that has a fictional marker; repeat on macOS 13 |
| That `--args` given to `open` reach a fresh start and are ignored when the app already runs | Same scratch app, both cases |
| That `open -g` of an accessory app takes no focus, and that a second `open` starts no second copy | Same scratch app, with a foreground window open |
| That `SMAppService.mainApp` registers an ad hoc build without an approval prompt, what the person sees in System Settings and as a notice, and what moving to a new build folder with a new ad hoc signature does to the entry (one entry, two, or a stale one) | Register a scratch ad hoc app, move it to a second build folder, log out and in, in a virtual machine |
| That a login-started menu has a clean environment | Same run |
| The launchd-agent fallback: how a bare program started by launchd is treated by a later `open`, and how System Settings names it | A scratch job with a scratch label, in the virtual machine only |
| The presence check from a menu item, answered by a person | A person's check on a real screen; cannot be automated |
| How the first line, the confirm action and the setup row look and read on a screen, and with VoiceOver | A person's check |
| Linux and Windows | Nothing to run: no menu app exists there. The refusal lines are covered by table tests |

When implemented, the change is a process-lifecycle and platform change, so the
[lifecycle and platform review](../testing.md#lifecycle-and-platform-review)
applies: the heartbeat's process identity before it is trusted as "running",
structured outcomes from the launcher and not its words, fixtures that fail
before the fix, and compilation kept apart from native runs and from a person's
live check. Documents to bring in line in the same changes: the menu's
[README](../../integrations/macos/README.md) (which says nothing starts at
login and that Open at Login is never changed), [availability](../availability.md),
the away-mode page's sentence on a menu started from a thread, the README's
setup section, and the AGENTS.md sentence that names the three markers in
brackets (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or
`KEEPGOING_SUPERVISED_LOOP`), which gains `LOOPTENDER_MENU_ORIGIN` in the pull
request that builds the limited menu, since that marker is treated the same
way from then on.

## Questions for the owner

Each has a recommendation; "as recommended" to all is a complete answer.

**Answered on 2027-01-02.** Questions 1, 3 and 5 were answered yes, as
recommended, each by name. Questions 2, 4, 6 and 8 follow their
recommendations. Question 7: the text is accepted as written and went into
AGENTS.md at once, with the acceptance, instead of in parts with each pull
request.

1. **May an agent's `init` open the menu without being asked first?**
   Recommended: yes, with **Let agents open the menu** on by default and a
   switch to turn it off. The other choice is off until the person turns it on
   once, which means the first `init` can only print a line.
2. **Is the limited menu right?** Recommended: as in
   [section 2](#what-a-limited-menu-may-do): look, notices,
   pause, stop, "I'm back", Studio without person authority.
3. **Should Resume wait for the confirmation in a limited menu?** Recommended:
   yes. Today a menu started from a thread can resume as a person; this
   tightens that for the agent-requested menu and for the thread-started one
   alike.
4. **Is the presence check the way to full authority, with quit-and-reopen as
   the other?** Recommended: yes, and no plain-click confirmation.
5. **Start at login through the login item, with the launchd agent only if the
   experiment fails?** Recommended: yes.
6. **The setup question's wording and its three places?** Recommended: as
   written, default No, menu only, no Studio at login.
7. **The AGENTS.md text?** Recommended: as written above, each part landing
   with the pull request that implements it.
8. **The order?** Recommended: Start at login first, then a person's
   `menu open` and `init` offer, then the agent's request.
