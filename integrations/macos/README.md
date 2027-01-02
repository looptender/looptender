# looptender menu preview

Menu app 0.2.0 (source in v0.4.0) displays **looptender Menu** and **Open looptender Panel**; the source after it displays **Open Studio** as its sole panel action (launching `panel --allow-changes --studio`). The app is `LooptenderMenu.app`, with its existing bundle identifier and CLI contract; rebuilding source does not replace a running menu.

An optional native macOS menu-bar item that opens the [looptender panel](../../docs/dock.md) and lists explicitly registered local loops. It can pause, stop and resume a loop, each only after a native confirmation that shows the panel's own review. This is a **development preview**, built separately from the Go executable. It uses AppKit's native status item and menus. It is not installed by Homebrew or `looptender init`.

## Build and open explicitly

Requires macOS 13 or newer, Swift 5.9 or newer, and a trusted looptender executable with `keepgoing panel` and schema-1 `panel list`; pausing, stopping and resuming also need `client review` and `client apply`. CLI v0.2.0 includes those commands; the native menu preview is a separate development build and is not in the release archives. Every command executes the selected binary: choose a binary you trust, not one supplied by loop metadata.

```sh
# Registration is an explicit, separate operation. Use the same registry for both commands.
/path/to/keepgoing registry add -c /private/example-loop/keepgoing.yaml
swift build --package-path integrations/macos
integrations/macos/.build/debug/KeepgoingMenu --executable /path/to/keepgoing
```

For a non-default registry, pass `--directory /private/example-registry` to the CLI registration and `--registry-directory /private/example-registry` to the menu executable. Executable and directory arguments must be absolute. The preview does not search for binaries, scan for loops, register loops or retain configuration, and it starts at login only when a person turned that on ([Start at login](#start-at-login)). Quitting the menu leaves supervision alone.

### Opening it without arguments

Opened from Finder, with `open`, or with no arguments at all, the menu looks at one place only: the folder its own app is in. When the app's real path is `<root>/builds/<id>/LooptenderMenu.app` (or `KeepgoingMenu.app`), the layout the update check already uses, and a `looptender` program sits in that same build folder, it starts as if given `--executable <root>/builds/<id>/looptender`, after these checks:

- `looptender` beside the app exists, is a file and is runnable;
- the app has a readable `Info.plist` that names the program that is running and the bundle identifier `local.keepgoing.menu-preview`;
- `codesign --verify --deep --strict` passes on the app.

Opened through `<root>/current/LooptenderMenu.app`, the link is followed first, so the build folder is the one `current` led to when it started. Anywhere else (a development build under `.build/`, a copy in Applications, a bare executable), or when a check fails, it shows an alert that says what is missing and the command that starts it, then quits with status 2; the usage line also goes to standard error. Any argument (other than the `-psn_` one Finder may add) turns this off: the arguments are used exactly as before. Nothing else is looked at: no `PATH`, no other folder, no registry and no setting; nothing is registered or remembered, and nothing is set to start at login by opening it. A menu started this way relaunches for an update only when the new build folder has its own `looptender` that passes the same checks; otherwise it keeps running and says why. The checks prove the same as for an update (see [what the checks prove](#updating-the-menu-to-the-installed-build)): the app's seal is intact, and the `looptender` beside it is whatever the install folder holds, which is only as trustworthy as who can write there; no seal covers that program.

The decision (arguments and real path in, what to do out) and the file checks are table-tested with fictional folders (`LaunchTests`). Not testable without the real app: a Finder or `open` start, the alert on a screen, a start after a restart of the Mac, and a relaunch from such a start.

## How the menu is laid out

Narrow, grouped, and quiet about what does not matter. A row is the loop's display name (as the panel shows it, cut at its end at 32 characters, never in the middle) and one short state word. Where it runs, its model, its build and when it was last checked are in the row's submenu, above the choices.

- **Needs you** lists only the loops a person can act on now, each with what it waits for (`Asked you`, `On hold`, `Checks stopped`). **Working** lists the rest that are running (including at a limit, offline or failing). One collapsed item, **Other loops (N)**, holds paused, off, stopped, finished, archived and replaced loops.
- An archived or replaced loop never counts in "N loops need you" or the icon, whatever hold it kept, and never appears in the first two groups.
- **Accounts** is one item with a submenu of all the accounts; only those at or above 80% used (at most two) are shown above it.
- One grey line, "2 supervisors not on the installed build", appears only when that is so. **Recent** is a submenu.
- At the bottom: Pause All, Stop All, Recent, Notify me when, Update automatically, Quit, and the status line. What each control does is unchanged.

## What the menu shows

```text
Open Studio
1 loop needs you
---------------------------------------------
example-api     Waiting for you   >
example-docs    Supervising       >
example-site    Paused            >    Open in Studio
---------------------------------      -------------
Stop the Panel Page   stops by…        Resume…
Quit looptender Menu                   Stop…
---------------------------------
Read 2 min ago
```

- **Open Studio** runs `keepgoing panel --allow-changes --studio`, which starts the panel's background process with changes allowed when none is running (or restarts a weaker running panel, after asking) and opens [Looptender Studio](../../docs/design/own-interface.md) in your browser through a person's session so Accounts (refresh, re-auth, save, reserves), Work new-lane, and Ask confirm actions work out of the box. It is the sole top-level panel action in the menu, is always there, and always tries whatever the menu could read. Under a loop with lanes running (Looptender lanes, and BB lanes working at its last check), one indented line, **N lanes running**, runs `panel --allow-changes --studio --loop KEY --work`, which opens Studio's Work page on that loop; there is no line when none run. A loop's **Open in Studio** runs `panel --allow-changes --studio --loop KEY`, which opens that loop in Studio with looptender v0.5.0 or later (the classic loop page with an earlier one); an account's **Open Account in Studio…** and **Manage Account in Studio…** open Studio's Accounts page. The old panel page is gone from v0.6.0 on macOS.
- **Every row that opens Studio asks for full management.** Open Studio, a loop, its lanes, an account and the count rows all pass `--allow-changes`, so what you can do does not depend on the row you clicked. The menu reads `panel status --json` first. When a panel is running with less access, a confirmation says which access it has (loop controls only, read-only, or unknown), that its open pages will disconnect, and who can make changes; Cancel is the default and leaves it running. A panel you started with `--read-only` is therefore never replaced without your answer. The menu also asks when the status cannot be read. It does not ask when no panel runs or when the running one already has full management. **Clicking a notification** is unchanged: a loop's notice runs `panel --loop KEY`, which asks for loop controls. **A menu started from a BB thread or a supervised loop** is a [limited menu](#a-limited-menu): it says so under Open Studio, and its loops, lanes and accounts ask for loop controls only.
- **N loops need you** appears only when a loop is held for a person, its checks have stopped, or it can't be read ("1 loop needs you, 2 can't be read"). It opens Studio, whose Overview starts with what needs you. The same count sits beside the icon in the menu bar. The icon is plain only when a complete read found that nothing needs a person. It shows `?` when looptender could not be read, when the list of loops could not be read, or when not every loop was read, so none of those is ever taken for "nothing needs you".
- **Build freshness.** When the CLI sends `buildFreshness` in `panel list --json`, a status line above the loops says `Build X installed <when> · N supervisors on it · M not on it`, and a loop whose supervisor is not simply on the installed build says so after its state, in the CLI's words (`Updated 2 h ago`, `Update pending · switches at next check`, `Not switching to the installed build`, `Different build from the installed one`, `Older build · restart the supervisor to update`). Its submenu shows the detail and, the words and, where one is true for that supervisor, the command a person would run, as text. Nothing in the menu restarts, resumes or re-enables a supervisor.
- **One row per registered loop**: its name and its state in the panel's own words, grouped as **Needs you**, **Working** and collapsed **Other loops**. Menu app 0.2.0 sorts newest saved meaningful activity first within each group, with unknown activity last and exact loop-key ties. A row opens the loop's choices, below, whose first is its page (`keepgoing panel --allow-changes --studio --loop KEY`). At most 25 are listed; when there are more, **All N Loops in Studio** opens Studio, which lists them all. A name longer than 32 characters is shortened at the end; the full name is in the row's tooltip and its accessibility label. A loop the panel flags for [no progress](../../docs/dock.md#the-no-progress-flag) adds "· no progress" to its row, as the panel's picker does, and the flag's sentence to its accessibility label; the flag never counts as needing a person.
- **A loop's choices.** When looptender says which changes fit a loop's control flags (`can` in `panel list --json`, as the page offers them), its row opens a submenu: **Open in Studio**, then **Pause…** when it is not paused, **Resume…** when any hold is set, and **Stop…** when no stop is requested, Stop last. A looptender without `can` gives the row of before, which opens the loop's page.
- **Pause All Loops…** appears while looptender says pause can be made to every loop at once (`canAll` in `panel list --json`). It reads one review of every loop (`client review pause --all`) and shows it in a native confirmation: a line per loop, up to eight, then "And N more.", as one block, then the total ("Pauses 3 of 4 loops; 1 is already paused.") and what pausing does. Cancel is the default. Confirming runs `client apply pause --all` once, which pauses each loop on its own and only if its record is the one reviewed. The result is always shown, with each loop's outcome, and a partial result never reads as success: "Paused 2 of 3; 1 needs a new review."
- **Stop All Loops…** works the same way for a stop, while looptender says any loop can be stopped. Its buttons are looptender's options for the whole, in its words: stop the conversations, or, when any loop has lanes, stop them and their lanes (`--lanes`). Each is styled as destructive, and Cancel is the default. Each loop is stopped as its own review offered it: at once only where it can be, its lanes only if it has them. Deleting queued messages is never offered for every loop. The result says which loops were stopped now and which wait for their next check.
- **Pause…, Resume… and Stop…** each read the review with `keepgoing client review ACTION --loop KEY --json`, which changes nothing, and show it in a native confirmation: the review's title, then each of its sentences. The title and the confirming button name the loop by its shown name in place of the loop ID the review ends with; a loop without a shown name keeps its ID there, including one named like a thread ID, which a menu row shows as "A loop". The confirmation's text always ends with a `Loop ID:` line, so two loops that show the same name can be told apart before a change is confirmed. The sentences come from the code that builds the page's review, so the menu and the page say the same. **Cancel is the default** (Return and Escape choose it), and a stop's button is styled as destructive. Confirming runs `keepgoing client apply ACTION --loop KEY --expect VALUE --json` once. The value is one review for one action on one loop: looptender refuses it for any other loop or change, after the review expires (2 minutes, 5 for a resume; the menu does not run it then either), and when the loop's control record has changed since it was reviewed. Then nothing is changed and you are asked to review again. Times in a review are this computer's, with their offset (`06:45 +07`). The result is said in the page's words: a done change on the menu's last line, anything else in an alert. A lost or unreadable reply is "could not confirm", and nothing is sent again by itself. A looptender that could not be started, or that refused the arguments (a different version), is said as nothing having run.
- **Stop.** When looptender lists stop options (`client review stop`, for a loop whose agent has lanes), the confirmation offers one button for each, in looptender's words: stop the conversation; stop it and its lanes; and, only when messages are queued in lanes that have not started, stop it, its lanes and those queued messages, which deletes them and their text (`--drop-queued`, passed for that button alone). Each is carried out at once when looptender says it can be. The menu writes none of those words itself. It offers only the options it fully understands and still shows the review when one is new to it, so a later addition to the options cannot break Stop ([the shape and the rule](../../docs/local-clients.md#reviewed-pause-stop-and-resume-client-review-client-apply)). Without options, a stop stops the conversation only, at the loop's next check, and the review says so.
- **Manage Account in Studio…** appears beside **Open Account in Studio…** for an account with a validated catalog ID. **Open Account in Studio…** opens that account on Studio's Accounts page, scrolled to and marked (`keepgoing panel --allow-changes --studio --account ID`), and asks only before replacing a weaker panel. **Manage Account in Studio…** opens `keepgoing panel --allow-changes --studio --account ID` through the confirmed management launcher when the CLI supplies its valid authority disclosure, to connect, re-authenticate, pause usage updates, or remove an account on Studio's Accounts page; a running panel is reused without an upgrade only when `panel status --json` explicitly reports `mode: "all"`, while controls-only, read-only and missing/unknown legacy modes require confirmation before the current panel is stopped and reopened (open pages disconnect; Cancel remains the default). It does not start sign-in or run a model probe. Existing opted-in usage updating stays independent. Sign-in, usage retrieval and configuration changes still need their own Studio actions and existing reviews. Native quota evidence carries no login/context state, so unavailable quota is never labeled as a disconnected account. An older CLI without account IDs retains ordinary panel navigation. The classic panel remains available only via `looptender panel --classic` in a terminal while being retired.
- **Stop the Panel Page** is there only while the panel's background process is running, and says when it would stop by itself. Choosing it runs `keepgoing panel stop`. It stops the page, never a loop.
- The last line is the only one that cannot be chosen. It says when the list was read, and anything a person should know about that read: no loops registered, not every loop was read, the list could not be read, looptender can't be reached, or the menu and looptender are different versions.

If the panel cannot be opened or stopped, a small alert says so and names the command to run in a terminal; the menu has closed by then, so a line in the menu alone would not be seen.

Everything the earlier preview printed as lines (configured target, timestamps, goal revision, daemon evidence) is gone from the menu: the loop's page in the panel shows it, one choice away.

The state words are not written in this app. They come from `keepgoing panel list --json`, which is built by the code that builds the page, so the menu and the page cannot disagree. A state this build has never heard of is shown with the phrase the CLI gave and a question-mark symbol.

**When it reads.** When the app is started, each time the menu is opened, and once a minute while the app runs. The once-a-minute read **replaces the earlier rule that this preview had no timer**: without it, the count beside the icon could only change when the menu was opened, which is the moment a person no longer needs it. Each read is one `keepgoing panel list --json` and one `keepgoing panel status --json`: local files only by default, and the panel is not started. The running menu can own an explicitly authorized background child;
panel/dock processes participate in the same scheduler election; list collection never waits for it. After three failed reads in a row it slows to one every five minutes until a read succeeds. It does not read on the timer while the Mac is asleep (it reads once on wake) or in Low Power Mode, where it reads only when the menu is opened. One read runs at a time, and the status line says when the last one finished. Quitting the menu leaves supervision and the panel alone.

**Activity ordering (menu app 0.2.0 / CLI v0.4.0).** The CLI supplies optional `activityAt`
from saved loop evidence: the latest actual send timestamp (`lastSentAt`),
handoff, explicit target move, or changed repository fingerprint. The initial
repository baseline is excluded. Check/read times, held-back nudges and
sleep/outage-adjusted progress clocks are not work; the menu never substitutes
its polling time. Old valid activity stays old. Missing, malformed or future
values sort after known dates; equal instants use the exact loop key, independent
of display names and incoming registry order. Older CLIs omit the field, so
all their loops use the deterministic key tie-break within each group. This is
recorded loop activity, not a complete feed of agent or lane events. No activity
dates are added to loop labels, tooltips or accessibility text. This loop
activity ordering does not sort accounts; quota summaries use the active/ended
ordering described below.

**While the menu is open** it is never rebuilt under the pointer: when a read finishes and the rows are the same rows, their text is updated in place; when the rows or their exact loop-key order change, the change waits until nothing is highlighted or the menu has closed. Activity sorting uses this same structural guard; a refresh cannot reorder a highlighted choice. The count beside the icon is always updated.

**Accessibility.** Every row's spoken label says what it is ("example-api, Waiting for you") and its help says what choosing it does ("Opens this loop in Studio."), and the menu-bar item's label includes the count. State is carried by words and a symbol shape, never by colour alone; the symbols are decorative and are not read. Text and symbols use the system's menu colours. Loop names are laid out left to right whatever script they are in. Not yet checked by a person with VoiceOver, with Increase Contrast, or on a real menu's highlighted row.

## Updating the menu to the installed build

The menu compares the build it runs with the one installed now, from the file system only (nothing is fetched). They differ when the path it was started through (argv[0], for example a `current` link) now leads to another file, when the file at that path was replaced, or when it runs from `<root>/builds/<id>/...` and `<root>/current` now points at another build. Then:

- a dot follows the icon, and the icon's spoken label adds "menu update available";
- **Update available: relaunch to use <build>** appears (the build is the directory name under `builds/`, else the app's version). Choosing it relaunches from the installed build;
- one notification, "looptender menu: update available (<build>)", is posted for each installed build and never again for it, even after the menu is restarted. Clicking it does what the menu item does. The menu asks for notification permission where it already did (when started from an app bundle); without permission it relies on the dot and the menu item and does not ask again;
- **Update the menu automatically** (on by default; kept in the app's preferences) relaunches by itself while the menu is closed and no change is being read, confirmed or applied. With it on, the notification above is not posted unless the attempt failed; the new menu says "looptender menu updated to <build>" once instead.

**Quitting is gated twice more, at the moment each step happens.** The menu is idle only when it is closed and nothing is in flight: a change being read, its confirmation window open, a change being applied, and Studio being opened (from the status read to the start) all count, from their first step to their last. The check runs again just before the new menu is started (still idle, and the file about to run has the same real path, size and modification time as the one checked) and again 1.5 seconds later (still idle, and the new menu still running); if the person opened the menu or started something in between, the new menu is stopped, this one keeps running, and the attempt is given back, so it is tried again later. Choosing the update, or clicking its notification, while work is open says "Finish or cancel the open action first" and does nothing. `codesign` runs off the main thread. Turning on **Update the menu automatically** while an update is waiting does not relaunch under the open menu; it happens once the menu is closed. At most three automatic attempts are made in any hour, whatever the builds, so a path rewritten in place cannot be retried without limit. The checks-have-stopped notices already told are handed to the new menu, so a relaunch does not post them again. When `<root>/current` leads to a build with no menu app, the menu says so in a line instead of saying nothing.

**What the checks prove.** `codesign --verify --deep --strict` shows that the bundle's seal is intact (its resources and executable match what was sealed); it does not show who signed it, and these bundles are signed ad hoc, so anyone who can write the bundle can re-seal it. The bundle-identifier and program-name checks catch an app that is not this one by accident, not on purpose. A bare executable outside an app bundle is checked only for being executable. The program that runs is whatever your own install directory holds: only the path the menu was started through and `<root>/current` beside its `builds/<id>` are looked at (and, for a menu [opened without arguments](#opening-it-without-arguments), the `looptender` in the new build folder), and the update is as trustworthy as who can write there. It is integrity, not provenance.

Before quitting, the menu checks the installed program: it must exist and be runnable and, in an app bundle, have a readable `Info.plist` that names that program and this app's bundle identifier, and pass `codesign --verify --deep --strict`. It then starts the new one with the same arguments, and quits only if that one is still running 1.5 seconds later. If a check fails, or the new menu does not stay up, this menu keeps running and says why in its last line (and in an alert when you chose the update). An automatic relaunch is tried once for each installed build, so a failing one never repeats; choosing the item yourself can be tried again. A relaunch registers nothing: while the system already lists the menu under Open at Login, the new build notes that and leaves the entry alone ([Start at login](#start-at-login)); the relaunched menu is an ordinary start of the same program. Not testable without the real app: the relaunch itself, the notification's permission and click, and a login-item start; the decisions and the file checks are tested.

## Opening the menu from a terminal

`looptender menu open` opens the menu app of the same install in the menu bar. It takes no path, argument or environment value: Looptender picks the app beside its own program in `builds/<id>/`, checks it as the menu checks a new build (`Info.plist`, bundle identifier, program name, `codesign --verify --deep --strict`), and asks the system's app launcher to open it in the background (`/usr/bin/open -g`). Those checks show that the app is intact and is the one inside this install; they do not show who made it. It registers nothing and does not turn on Start at login.

- **For a person, a full menu.** From an ordinary terminal with no BB thread or supervisor marker on it or its parents (a cooperative check), it opens the menu as a double-click would. When the menu that is already running is a limited one, it says so and tells you to quit it and run the command again.
- **Never a second menu.** A menu whose heartbeat is fresh and whose process is alive means "already running" and nothing is started; that is checked first, so it is the answer even on an install without the menu app. `menu open` reads the heartbeat and its record only from the user's own Looptender folder, found from the system's user database and not from the environment, and takes no `--panel-directory`.
- **Only at the computer.** Nothing is opened over a remote login, outside the desktop session, or when another user is at the screen.
- **Never retried.** After the launch, Looptender waits up to 10 seconds for a heartbeat from a new menu. Without one it says the start could not be confirmed, and does not try again.
- **The record.** The last request is kept in `menu-open.json` (version 1, beside the notification settings): the time, who asked, the build, and the outcome. A request from an agent's session that starts nothing writes nothing, so it never replaces what a person's request left there. `looptender menu status` prints it and says whether the menu is running; nothing reads it to grant anything. A record written by a newer Looptender is left alone and nothing is opened. A damaged record is also left alone, and the line printed gives its path and says you may delete it.
- **In `init`.** At the end of setup in a person's terminal, on an install with the menu app and no menu running, `init` asks "Open the Looptender menu now?" (Return means no), then the Start at login question if it was never answered. `--no-menu` skips the offer, `--dry-run` opens nothing, and a run that cannot ask prints `Menu: not opened. Run looptender menu open.` In an agent's session `init` asks nothing, because an agent cannot answer for the person: it requests the menu as an agent does (below) and prints the one line that came of it, then says that Start at login was not asked.
- **Linux and Windows.** There is no menu app, and `menu open` says so.

## Opening the menu from an agent's session

From a session that carries a BB thread or supervisor marker, `looptender menu open` (and the end of `init`) asks for the same app of the same install, through the same launcher, with one fixed word added by Looptender, `--opened-for-agent`. The caller still chooses no path, argument or environment value. The menu that opens is a [limited menu](#a-limited-menu): it says it was opened at an agent's request, shows state and notices, pauses and stops, and carries no person authority. The line printed is written for the agent to pass on: "Menu: opened at your agent's request, limited. It is in the menu bar. Quit it and open Looptender yourself for full controls."

Nothing is opened, and a line says why, when:

- **a menu is already running.** Nothing about the running menu changes: a menu you opened stays yours. When you open the menu yourself at the same moment and yours comes first, the agent's request is recorded and printed as "already started by a person", not as a menu opened for the agent.
- **you turned it off.** `looptender menu agents off` stops agents from opening the menu; anyone may run it. `looptender menu agents on` allows it again and is a person's step, refused from an agent's session (a cooperative check). It is on until someone turns it off. `looptender menu agents status` and `looptender menu status` say which.
- **the menu was quit from its own Quit item.** Agents do not reopen it until a menu is next opened by you: from Finder, at login, or with `looptender menu open` in your own terminal. What is recorded is that the item was chosen, not who chose it. The menu records it before it starts to quit and waits up to 5 seconds for that. Only the Quit item is recorded: a force quit, a crash, a logout or a restart is not, and after one of those an agent's session may open the menu again. To keep it closed whatever happens, run `looptender menu agents off`.
- **an earlier start for an agent could not be confirmed.** It is counted, never retried, and agents do not try again until you open the menu yourself.
- **it is too soon.** Agents open the menu at most once in 10 minutes and 6 times a day on a device; a start that could not be confirmed counts, and so does a start dated ahead of the clock, so setting the clock back clears nothing. A start dated ahead is dropped when you run `looptender menu agents on` or open the menu yourself, so you never have to delete the file.
- **the session's loop is not running.** A supervised session whose loop is stopped, paused, waiting for a person, complete or not enabled is refused, read from the loop's control record just before the launch; a record that cannot be read refuses too. Your own request is never refused by a loop's state.
- **nobody is at the computer**, the app fails its checks, or there is no menu app, as for a person.

The setting, the starts of the last day, an unconfirmed start and the quit are kept in `menu-agents.json` (version 1, beside the notification settings), apart from `menu-open.json`, so deleting a damaged record of the last request cannot undo your "off". It holds times, one on/off value and the process id of the menu that was quit; no thread id, path or account name. A file written by a newer Looptender, or a damaged one, is left alone and refuses agents; `menu agents off` may replace a damaged one, `on` may not. **Where the records are.** `menu open`, `menu agents` and `menu quit-recorded` find that folder from the system's user database for the user running them, not from `HOME` or an `XDG_` variable, and take no `--panel-directory`, so nothing in the caller's environment moves the setting, the quit or the counts. When the user database gives no home folder, nothing is opened.

**What setup says.** `init` in your own terminal prints one line when agents may open the menu, naming `looptender menu agents off`; the line an agent's session gets names the same command, on a refusal as well as on an open; `init --json` carries `menuAgents` with `mayOpen`, `turnOff` and the text.

These are cooperative checks: they record truthfully what Looptender's own command did, and do not stop another program from starting the app another way. `menu open` registers nothing, writes no launchd file and does not turn on Start at login.

Confirming in place (**Confirm it's you…**) is not built; quit the limited menu and open Looptender yourself for full controls.

## A limited menu

A menu is limited when it was started from an agent's session (its own process carries `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`, and a variable that is present counts even when it is empty, as it does for `looptender`) or when it was started with the one fixed word `--opened-for-agent`. Both kinds behave the same.

- **What it says.** Under Open Studio: "Opened at an agent's request · limited", then "Quit and open Looptender yourself for full controls".
- **What it does.** It shows loops, lanes, accounts, usage and the build line, posts notices, pauses and stops with the usual review, and opens Studio to look and to use loop controls.
- **What it does not do.** It offers no **Resume…**, shows which notifications are on without changing them, does not ask the Start at login question and cannot turn Start at login on (it can turn it off). Studio opened from it never gets full management, and every Studio session it opens is refused the person-only actions, with the reason "this Studio session was opened from a menu an agent asked for; confirm it's you in the menu, or quit the menu and open it yourself".
- **How that is kept.** A limited menu puts `LOOPTENDER_MENU_ORIGIN=agent-request` on every `looptender` command it runs. With that marker, `looptender` runs only the commands in the table below and refuses every other command, and every other form of these, with one fixed line. The commands it does run treat the marker as they treat a BB thread or supervisor marker: the session is not a person's. A panel started under the marker passes it on to the panel's background process and is never given `--allow-changes`. The background process checks the marker itself too: under it, it serves no full management whatever options it was started with, and gives loop controls at most.

  | Command under the marker | What it is for |
  | --- | --- |
  | `panel list`, `panel status` | reading loops, the setting and the panel's state |
  | `panel` with options only (`--loop`, `--work`, `--account`, `--studio`, …) | opening Studio; `--allow-changes` is dropped |
  | `panel stop` | stops the panel's own background process and nothing of a loop; supervision is not affected |
  | `panel notify heartbeat` | the menu's own heartbeat |
  | `client status` | reading one loop |
  | `client review pause`, `client review stop`, `client apply pause`, `client apply stop` | pause and stop, with their review; resume, archive and unarchive are refused here and again by the client command itself |
  | `registry list` | reading the registered loops |
  | `accounts usage-worker` | the usage reads the menu shows |
  | `menu status` | whether the menu is running |
  | `menu quit-recorded` | the menu's own report that its Quit item was chosen |
  | `menu login status`, `menu login off`, `menu login registered`, `register-failed`, `register-unconfirmed` | reading Start at login, turning it off, and the menu's own reports; `on` and `not-now` are refused here and again by the person check |

  `panel notify set` and every other settings change, `studio`, and all other commands are refused. The list is one table in the source (`menuOriginAllowed`), and a test fails when a command is added to `looptender` without a decision for it.
- **Getting full controls.** Quit the menu and open Looptender yourself, from Finder, Spotlight or the Dock. That start carries no word and no marker. A terminal you open yourself, and Studio opened from it, are never limited by how the menu was started.
- **Updates.** A limited menu that relaunches itself for an update passes its arguments and environment on, so it stays limited.

The marker and the word are cooperative checks, like the BB thread and supervisor markers: they record what Looptender itself did, and they are not proof of who asked. Nothing opens a menu with the word yet: `looptender menu open` still refuses an agent's session. **Confirm it's you…**, which lifts the limit in place with the presence check, is not built.

## Start at login

Off until a person says yes. The setting is one small record the `looptender` program keeps (`menu-login.json`, version 1, beside the notification settings); the menu reads it with every list read and brings the system's Login Items in line with it. Nothing about it changes supervision: your loops keep running whether or not the menu does.

- **The question, once.** A menu started from an installed build by a person shows, under Open Studio, "Start the Looptender menu when you log in to this Mac?" with **Yes, start at login** and **Not now**. Either answer is recorded and the question is not shown again, here or in `looptender init`, which asks the same question once in a person's terminal (Return means no). It is a row in the menu, never a window. A menu started from a BB thread or a supervised loop does not show it.
- **The switch.** **Start at login**, above the update rows, shows on or off and changes it. A menu started from a BB thread or a supervised loop can turn it off but not on; there the row reads "Start at login: off. Open Looptender yourself to turn it on."
- **What macOS shows.** Turning it on registers this app with `SMAppService.mainApp`. macOS posts its own notice, "Login Item Added", and lists the menu under System Settings > General > Login Items & Extensions > Open at Login. No approval prompt was seen for a build signed only for this computer.
- **Turning it off.** The switch, `looptender menu login off` from anywhere, or removing the entry in System Settings. When the entry is removed there, the menu turns its own setting off and says so once; it never puts the entry back. `off` also works when this build cannot read the saved setting (a newer or damaged record): the record is left as it is, the request is noted beside it (`menu-login-off.json`), and the menu removes its entry the next time it runs; the menu shows **Remove this menu from Login Items** for the same step. The note stays for as long as the record cannot be read. A build that can read the record honours a note it finds once (it turns the setting off) and removes it, so an off asked through an older build is not lost; a note written by a newer build is left alone.
- **One registration.** The menu registers only right after a person turns the setting on, which the record marks as pending. The menu clears that mark once macOS lists the entry. From then on, "on" with no entry always means the person removed it, in any build, so the menu turns the setting off and registers nothing.
- **When registering fails.** If macOS refuses, the switch and `looptender menu login status` say "not registered" with the system's error (its kind, `service-management` or `other`, and number) and no longer say on. If macOS accepts but does not list the entry, they say "not confirmed", never "removed". Neither is retried; turn the setting off and on to try again.
- **Across builds.** The system keeps one entry for the app's identifier, not one for each build folder. A menu that finds the entry already listed registers nothing, so moving to a new build posts no second notice, and a new build does not put back an entry the person removed.
- **Where it works.** Only a menu started without arguments from an installed `builds/<id>/` folder registers or shows these rows; a development build started with `--executable` does not. Each of register and unregister is tried once for one run of the menu.
- **In Studio.** Settings has a **Menu** section with the same switch, and Overview asks the question once, both only on macOS and each as a review you confirm. Turning it on and **Not now** need a person's own local Studio session with changes on; a session opened from a BB thread or a supervised loop, one without person authority, one that allows loop controls only, a read-only one and a remote one are refused when the review is prepared and again when it is confirmed. Turning it off is open to any local session that can change something, and an off from a session that is not a person's leaves the question unanswered. A remote session is not shown the setting. When this build cannot read the saved setting, Settings says so and offers no switch; use the menu or `looptender menu login off`. A registration macOS refused or did not list is shown in the menu and by `looptender menu login status`, not in Studio. Details are in the [Studio API](../../docs/studio-api.md#settings-and-notices).
- **From a terminal.** `looptender menu login status` says what is saved; `on` and `not-now` are a person's (refused with a BB thread or supervisor marker in the environment or among the parent processes); `off` is open to anyone. `on` is refused on an install without the menu app. `init --json` carries `menuLogin` (`state: "not_asked"`, with the sentence to pass on) while the question is unanswered, since a run with `--json` never asks; and in a terminal `init` discards input typed before the question.

Observed with a scratch app signed only for one Mac, on one Mac: registration without a prompt, the system's notice, one entry across two build folders, and clean removal. Not observed: the menu actually being started by a login, and which build folder the system starts after an update; both are a person's check on the real app. Studio's switch and Overview card were exercised against a fictional setting in tests and browser tests, not with the real menu. Linux and Windows have no menu app, and the switch, the question and the command say so there.

## Notifications for events

The CLI sends one list of events in `panel list --json` (`notices`; see [the dock guide](../../docs/dock.md)), the same one the panel page reads. The menu keeps the ids it has seen: its first read is a baseline and posts nothing, and a later read posts each new id once. Events that begin together and share a group are one notification (`5 loops stopped: usage limit until Fri 04:00.`); one event's notification opens that loop in the panel, a group's opens the panel. A read that was cut off, failed or came from an older CLI changes nothing.

- **Pushed by default:** a loop needs you (an agent's question is the most urgent), a usage limit is hit, a supervisor stops answering. **Listed but quiet:** a failed lane, a hold set or lifted, an install adopted or refused, a low or critical disk, a deadline or send limit reached. **Notify me when…** turns each kind on or off in the settings the CLI keeps for the menu, the panel and push together (`panel notify set`), so a choice made on the panel page is the same here.
- The menu tells the CLI it runs (`panel notify heartbeat`, after each read and when it quits), so the panel page does not send a second banner for the same event on this computer. Started after being down, it tells once about an urgent question (an agent asked) that began since it last ran, and nothing else of what was already open.
- A group's count is its real total ("5 loops stopped", though one is new).
- **Recent** lists the last ten events, pushed or not, with their age. It is kept in memory: a restart starts empty.
- The words come from the CLI and carry no note text, path, thread ID or account name. The count beside the icon is still the loops that need you, and only that.
- Permission is the one the menu already asks for (when started from an app bundle); without it nothing is posted, nothing is asked again, and Recent still lists the events.

## Notifications when checks stop

When a loop's [checks have stopped](../../docs/operations.md#external-schedulers-can-stop-on-their-own), its row says so and the count beside the icon includes it. The menu can also post a macOS notification, which stays in Notification Center until it is seen. macOS posts notifications only for an app bundle, so this needs the menu built as one:

```sh
integrations/macos/scripts/make-app.sh
integrations/macos/.build/LooptenderMenu.app/Contents/MacOS/LooptenderMenu --executable /path/to/keepgoing
```

The script builds `integrations/macos/.build/LooptenderMenu.app` (bundle identifier `local.keepgoing.menu-preview`, signed ad hoc for this computer), and beside it `KeepgoingMenu.app`, a link to it under the app's earlier name, and does nothing else: it does not install, register, open or start it at login.

**Installing a build elsewhere.** Copy the app and the link together, for example `cp -R integrations/macos/.build/LooptenderMenu.app integrations/macos/.build/KeepgoingMenu.app <destination>/` (BSD `cp -R` and `ditto` copy the link as a link). A copy of the link alone points at nothing: a menu of an earlier build then reports that the build has no menu and does not relaunch, and a login item that names `KeepgoingMenu.app` there finds nothing.

Start it with the command above, with the same arguments as the bare executable. macOS asks once whether it may show notifications; if you decline, none are posted.

The menu's version is kept in one place, [`VERSION`](VERSION). The script writes it into the app as `CFBundleShortVersionString`, and the menu reports it with `--client macos-menu@VERSION` on its regular `panel list` read, for the panel's Versions view. A looptender too old to know the flag answers with a usage error and no output. The menu then reads again without it, and stops sending it to that executable only if that read succeeds; a timeout is never retried. An executable replaced in place (new size or modification time) is given the flag again. Run without the app bundle (`swift run`), the menu has no version and reports none.

- **One per gap.** A loop is told about once for each gap, named by the loop and the time of its last check (`overdueSince` in `panel list --json`). When checks run and then stop again, that is a new gap and a new notification. More than three new gaps in one read are one notification.
- **What it says.** The loop's shown name, or its loop ID when it has none, and when it was last checked, and that the computer may have slept or its scheduler stopped. A loop that is paused, waiting for a person or complete is never overdue, so it is never notified about. No identifiers, reasons or notes: `panel list` carries none.
- **When.** After the reads the menu already makes: when it starts, when it is opened, and once a minute. In Low Power Mode there is no timed read, so a notification waits until the menu is opened.
- **Kept in memory only.** The preview keeps nothing on disk, so quitting and starting it again during a gap that is still open posts that gap once more.
- **Turning it off.** Start the menu with `--no-notifications`, or turn notifications off for keepgoing Menu in System Settings. Run as a bare executable (`.build/debug/KeepgoingMenu`), the menu never asks for or posts notifications and says so once on standard error.
- **Removing it.** Quit the menu and delete the bundle: `rm -rf integrations/macos/.build/LooptenderMenu.app integrations/macos/.build/KeepgoingMenu.app`. System Settings may still list keepgoing Menu under Notifications.

Covered by `NoticesTests` (the one-per-gap rule, its text and decoding) and `TestPanelListGivesTheLastCheckOfAnOverdueLoop`. Not verified: a notification shown on a real screen.

## Bounds and failures

Every subprocess uses a fixed argument array without a shell and a 1 MiB cap per output stream. The menu runs a fixed set of commands, each listed in `MenuBuilder.arguments` with a test, and nothing else:

| Command | Why | Limit |
|---|---|---|
| `keepgoing panel list --json` | read the loops | 25 s (the CLI bounds its own read at 20) |
| `keepgoing panel status --json` | read whether the panel runs | 5 s |
| `keepgoing panel --allow-changes --studio` | open Looptender Studio with full local controls | 20 s |
| `keepgoing panel --allow-changes --studio --loop KEY [--work]` | open a loop, or its lanes, in Studio with full management | 20 s |
| `keepgoing panel [--loop KEY [--work] \| --account ID]` | open a loop from its notification; also a loop, its lanes or an account when the menu was started by an agent | 20 s |
| `keepgoing panel --allow-changes --studio --account ID` | open a specific account in Studio with full management from its submenu | 20 s |
| `keepgoing panel stop` | stop the panel's page | 20 s |
| `keepgoing menu login on\|off\|not-now --from menu`, `off --from system` | save the Start at login answer, or turn the setting off after the entry was removed in System Settings | 20 s |
| `keepgoing menu login registered\|register-unconfirmed --from system`, `register-failed --from system --error KIND:NUMBER` | record what macOS did with the one registration; changes nothing while the setting is off, and never turns it on | 20 s |
| `keepgoing client review pause\|stop\|resume --loop KEY --json` | read a review; changes nothing | 25 s |
| `keepgoing client review pause\|stop --all --json` | read the review of pausing or stopping every loop; changes nothing | 25 s |
| `keepgoing client apply pause\|stop --all --expect KEY=VALUE … [--lanes] --json` | pause or stop each loop of a confirmed review, each only if its record is the one reviewed; `--lanes` for a stop whose option says so | 120 s |
| `keepgoing client apply pause\|stop\|resume --loop KEY --expect VALUE [--lanes] [--immediately] [--drop-queued] --json` | make a confirmed change; `--lanes`, `--immediately` and `--drop-queued` only for a stop, and only when the review offered them; `--drop-queued` only with `--lanes`, for the one option that says so | 25 s |

The only values ever taken from a reply and passed back are a loop's page key and a review's `expect` value (with `--all`, each loop's, as `KEY=VALUE`), each only after it matches its pattern, and a stop option's choice of `--lanes`. There is no command path that enables or takes over a loop; list reads never start the panel. The menu can own one fixed foreground accounts usage-worker child for explicitly authorized usage, elected with panel/dock workers; list collection remains provider-free. **The menu acts as no BB thread:** every command gets the environment the panel gives its own server (a fixed `PATH`, `HOME`, `USER`, `LOGNAME`, `TMPDIR`, `TZ`, the locale and the XDG directories) and nothing else, so `BB_THREAD_ID` never reaches looptender wherever the menu was started, and a resume acts as a person at a terminal outside BB. That also drops `LOOPTENDER_REGISTRY_DIR`, `LOOPTENDER_SESSION_DIR` and `LOOPTENDER_PANEL_OPENER`, and their earlier `KEEPGOING_` names: give a non-default registry with `--registry-directory`, which the menu passes as `--directory` to every command that reads the registry (the list, opening the panel, review and apply), and a panel directory with `--panel-directory`, which it passes to the panel commands. A change is recorded in the loop's history as an ordinary `pause`, `stop` or `resume`. Subprocess errors and stderr are never shown as raw text. A missing binary, malformed reply, timeout or failed read shows one plain line and leaves **Open looptender panel** working. Loop names and review sentences are shown as inert text with control characters removed. New additive JSON fields are tolerated.

`keepgoing panel` starts the panel's background process, for this computer only, which stops by itself when unused; see [the panel](../../docs/dock.md#opening-it-with-one-command-keepgoing-panel). The menu never starts it except when a row that opens the panel is chosen.

These bounds apply to the directly invoked CLI and its output. An arbitrary replacement binary is not sandboxed, and process termination is not a process-tree containment mechanism. Use a trusted looptender binary. The earlier status reader (`client status`) is still in the library and its tests; the menu no longer shows it.

## Verification and remaining work

```sh
swift build --package-path integrations/macos
swift test --package-path integrations/macos
# Standalone fictional management-mode fixture when XCTest is unavailable:
swiftc integrations/macos/Sources/KeepgoingMenuCore/*.swift integrations/macos/Tests/KeepgoingMenuCoreTests/ManagementModeFixture.swift integrations/macos/scripts/ManagementModeSmoke.swift -o /tmp/management-mode-smoke
/tmp/management-mode-smoke
# Provider-free native model execution without XCTest:
swiftc -o /tmp/quota-clock-smoke integrations/macos/Sources/KeepgoingMenuCore/*.swift integrations/macos/scripts/QuotaClockSmoke.swift
/tmp/quota-clock-smoke
# Pass an already-built current Go executable:
python3 integrations/macos/scripts/smoke-contract.py /path/to/keepgoing
```

XCTest requires a toolchain containing that framework, such as full Xcode; some Command Line Tools installations can build the app but cannot run XCTest. macOS CI builds the app and runs the tests plus the contract smoke check. The smoke compiles the reader without XCTest and checks the real Go CLI against an isolated fictional disabled loop, unchanged files and a provider-command trap, including the menu's own read and a stop review (which leaves only the empty control lock file). It then stops the loop as the menu does, review then confirmed apply with a BB thread in the caller's environment, and checks that the stop was saved, no owner was taken, no provider command ran, and the same review applied again is refused. Unit fixtures cover the menu's rows for each kind of read (which rows, which can be chosen, which command each runs), each loop's choices for its flags, every command in the allow-list and the values it refuses, each confirmation (its text, Cancel as the default, which buttons are destructive, the stop with and without lanes, the controls question with the exposure statement), review expiry, the review and apply replies, the scrubbed environment, the count and the failed-read mark, the read schedule and its back-off, the stop row, when an open menu may be updated in place, long names, a hundred loops, unknown states, malformed/version-mismatched replies, inert text, argument separation, output caps and timeouts.

To look at the rows without opening a menu, draw them to a picture:

```sh
integrations/macos/.build/debug/KeepgoingMenu --executable /path/to/keepgoing --render-menu /private/example/menu.png [--dark]
```

This draws the menu-bar item and each row with the fonts, symbols and colours the menu uses. It is a drawing of the rows, not a capture of the screen.

Native build and the real-CLI fixture smoke pass locally. Automated evidence does not establish how the open menu or its confirmations look or read on a real screen (no confirmation was opened and answered by a person; the AppKit code that shows them is built but not run by any test), VoiceOver behavior, Spaces/full-screen behavior, live provider compatibility or secure distribution. No installed loop was used for these fixture checks. App-bundle signing/notarization and distribution remain planned. [Start at login](#start-at-login) is built for the menu, `init` and the command line from the [accepted design](../../docs/design/menu-agent-launch.md); its AppKit rows and the system registration are built but run by no test, and a real login start was not observed. Opening the menu at an agent's request, from the same design, is not built, so the menu is still opened by hand. The existing CLI controls remain available separately; the preview does not add another supervisor.

## License

This preview is part of looptender and is source-available under the [Sustainable Use License 1.0](../../LICENSE); see the [licensing guide](../../LICENSING.md).

## Saved account quota

With a matching CLI (v0.3.0 or v0.4.0), the menu also shows selected Claude/Codex account
rows with saved quota detail in submenus. The same minimized summary powers
Accounts in the web panel: named windows, used/remaining values, independent
reset times, source/read time, stale/ended/partial and failed-refresh evidence.
Credits and individual limits retain provider units. No currency, identity,
account equivalence or access is inferred. Provider measurement time and
freshness are unknown for all current supported providers, even just after a
successful local fetch. Claude/Antigravity replies may contain cached or seeded
usage. Strict decoding binds the provider,
source and timestamp type; contradictory evidence refuses rather than becoming
fresh or zero. Route readings stay separate.

Codex's historical `observedAt` and `fresh`/`stale` wire fields remain compatible:
they describe local retrieval completion and its age, not provider measurement
time or provider freshness. Provenance-aware native source (v0.4.0) accepts
older producers without `summary.provenance`, interpreting their retained times
as local retrieval times with provider time unknown. When provenance is present,
v1 requires exactly `version:1`, a valid `retrievedAt` equal to the historical
local timestamp, and explicit `providerObservedAt:null`. Present null, missing or
unknown keys, unsupported versions, non-null provider time and mismatched times
are rejected, without legacy fallback. Duplicate provenance member names or
keys selecting its enclosing path are rejected before JSON object decoding can
discard them, including equal values and escaped-equivalent key names. A non-null
provider time requires a new reviewed contract. The matching source CLI's
`accounts usage` text labels the
last successful fetch as local retrieval time; JSON retains its historical
fields. These are source contracts, not a claim about an installed build or live
provider acceptance.

Grok Build accounts come in the optional `accountQuotas.grokAccounts`, apart from
`accounts`, because an older menu rejects a list with a provider it does not know
and ignores a field it does not know. A Grok Build account with no saved reading
says **Not reported**.

The additive `panel list --json` field `accountQuotas` is optional: an older CLI
keeps the old loop menu. Each account's `id` there is a handle, not the catalog ID; the menu
passes it back to `panel --account` unchanged, and its shape is the one the
menu already validates (32 lowercase hex). New data is validated before rendering (16 projected
accounts, 41 rows per account, bounded inert text/percent/date/state values);
menus show six accounts and eight quota entries each with explicit counts for more.
In menu app 0.2.0, each account first offers **Open Account in Panel…** (**Open Account in Studio…** in later source);
remaining quota and the reset countdown of its most-used active window appear
beside its name. Accounts with active window readings precede historical-only and unavailable
accounts; active quota entries precede passed windows. Each entry opens
its last reading, countdown and exact reset timestamp (local time plus the
original timestamp). A passed reset stays historical and never assumes a new
allowance. Accounts with no quota say **Quota unavailable** and still open
details; missing usage is not a sign-in diagnosis. Read/retrieval age, older
readings, unknown provider freshness, source and refresh failures stay visible
in account details. Provider freshness remains unknown for all current supported
providers, including Codex.
Ages and countdowns recompute on menu opening and ordinary saved-evidence
reads; they do not add provider polling. Existing menu tracking rules can defer
structural changes until a highlighted menu closes. Window identities include
the full window name and its original source ordinal, so active/history
reordering cannot replace a highlighted window in place; countdown changes for
the same window still update in place. Active remaining-only individual limits
participate in summaries and active-before-history account ordering without
inventing a used percentage. Review usage retrieval in
the account page using a panel with changes allowed; opening it from the menu
does not refresh quota or begin sign-in.
Long menu text is shortened visibly, with complete accessible labels/tooltips.
The existing 180-character generic and 1024-byte authority bounds are unchanged.
Saved quota does not alter loop badges or grant controls. By default list reads
run no provider query; a menu-owned child or non-offline panel/dock worker may service explicitly authorized
[automatic usage](../../docs/accounts.md#automatic-selected-context-usage)
for unchanged selections, using the shared cache. The menu owns one bounded foreground CLI child for explicitly opted-in
selections, including while closed and with the panel process stopped; list/render
paths never wait for provider IO. Quota details show
enabled/backoff/paused state and the next eligible fetch, separately from the
last successful fetch and provider freshness. Panel idle shutdown stops its worker.
Choose **Open Account in Studio…** for Studio's Accounts page, or **Manage Account in Studio…** for reviewed account management (connecting, re-authenticating, pausing usage updates, manual retrieval, **Poll usage…** settings, or removing an account) on Studio's Accounts page. The old panel page is gone. Unsupported or corrupt data never becomes zero quota. Native menu
polling remains saved-evidence only without those explicit grants; rebuilding does not replace or restart a
running menu. See [quota capability limits](../../docs/accounts.md#read-selected-context-subscription-quota).

### Menu-owned automatic usage

The updated CLI adds optional `accountQuotas.workerEligible` to a saved list.
After a successful eligible read, the already-running menu may launch one fixed
`accounts usage-worker --owner-stdin` child. Missing/false capability (including
older CLIs), invalid grants or changed selections start none. The worker checks
grants itself and shares the catalog owner lock, caches, cadence and backoff with
panel/dock workers. It polls with the menu closed and panel process stopped;
opening a menu or view is not the provider-work trigger.

The menu retains a private stdin lease, with fixed bounded startup handshake,
so graceful exit and abrupt app death cancel the child even without AppKit
termination callbacks. Revocation, sleep and Low Power Mode stop it; wake/power
restoration rechecks on a normal saved read. Refused/crashed child launches retry
at most once per five minutes, and child lifetime is capped at 24 hours before
normal renewal. The owner may terminate only its own child after bounded EOF
shutdown grace. Nothing detaches, installs a service or starts at login. A
panel worker remains independent of menu power mode and retains its idle exit.

`MenuUsageWorkerSmoke.swift` uses a compiled fictional child to execute exact
arguments/environment, controller opt-in/dedup/restart/suspend/revoke, graceful
EOF and abrupt-parent-exit checks, without a panel/provider. Go fixtures exercise
owned-worker cancellation during provider IO and menu takeover after panel exit.
The contract smoke runs these alongside native decoding and real CLI fixtures.
Physical sleep/reboot, installed-app update and real provider acceptance remain
unrun; local XCTest availability is reported separately.

### Running menu identity and collection detail

The menu keeps its running version near the top, separate from a transient
action receipt. The row shows the short version (**Menu v0.5.0**, with
**· modified** for a build from modified source); its tooltip holds the full
stamp with the source build. The CLI row shows the short version too
(**CLI v0.5.0**, or **CLI v0.5.0 · preview** for a pre-release or a build with
metadata such as `+main.<commit>`; **CLI development build · preview** when it does not start with a version, as in Studio), with the full build in its tooltip. Packaging embeds `LooptenderSourceRevision` (full Git
revision, or `unknown`) and `LooptenderSourceModified` (Boolean) in Info.plist;
the app captures them once at startup. A moved install link never renames the
already-running source stamp. Missing metadata displays **build unknown**.
The CLI line is its build label from the last saved read, not a claim that it
shares the menu's source revision; failed reads say **CLI build unavailable**.
An installed-menu mismatch is shown separately using the existing local update
comparison. These labels never restart or update anything.

Accounts puts automatic collection state, next eligible fetch, last successful
fetch age/exact time and failed-attempt evidence before quota history. A passed
reset says **Reading out of date**, not that quota replenished. Active structured
remaining/reset values keep their existing semantics and ordering. Provider
freshness unknown remains distinct from retrieval age. Settings absent in older
CLI replies say status unavailable; they do not imply a grant. Actions still
open the scoped Accounts page for reviewed retrieval/settings. A menu redraw
only advances clocks; it never fetches provider data. The deployment and explicit
opt-in prerequisites above remain required.

`MenuIdentitySmoke.swift` exercises startup capture, missing metadata, action
receipt separation, failed CLI and installed mismatch/tracking behavior without
XCTest or runtime state. `QuotaClockSmoke.swift` and `UsageUpdatingSmoke.swift`
cover advancing quota/collection clocks and ordering with fictional evidence.
Swift compilation, standalone fixture execution, hosted XCTest and physical
menu acceptance are separate checks; a rendered fixture is not live acceptance.

### Compact Resume review

Resume keeps its confirmation because it clears the recorded holds and may let
later checks send work. The native review names the loop with the menu's same-key
display name, shows the actual holds cleared, relevant consequences and supplied
next-check timing, and uses Cancel / Resume. It does not start a turn, answer a
conversation's question, enable disabled supervision or extend a deadline.
Recognized route/ticket/review boilerplate is omitted from this primary alert;
unknown consequences remain visible. Expiry, identity, unchanged-control and
single-use checks still run. Refusals, changed/expired reviews and unknown outcomes
remain actionable messages when they occur. This is a presentation change, not
installed or physical accessibility acceptance.
