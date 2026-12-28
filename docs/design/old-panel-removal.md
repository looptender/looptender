# What is left of the old panel, and what Studio needs before it can go (design)

Status: **accepted by the owner on 2026-12-27**, every
[question](#questions-for-the-owner) as recommended. The page was written on
2026-12-25 and is kept as accepted. [#1571](https://github.com/looptender/looptender/pull/1571)
and [#1579](https://github.com/looptender/looptender/pull/1579), merged since,
start [Studio on Windows](../windows.md#studio-on-windows), so what the page says
about Windows describes the program before them.
This page removes and changes nothing. It lists what is left of the old panel page on main at `8fbfe32f7`, what
Looptender Studio lacks before the rest can be deleted, and an order of small
pull requests.

Owner direction, 2026-12-12: only Studio should open, and the old panel must
go. Before anything is deleted, list what the old panel does that Studio does
not, so nothing a person relies on is lost. The v0.7.0 plan (2026-12-25) says:
finish Windows, with Studio there, then remove the last of the old panel.

The earlier steps are recorded in
[Retiring the panel](own-interface.md#retiring-the-panel): the old page is
already gone on macOS and Linux
([#1518](https://github.com/looptender/looptender/pull/1518)), and the owner
accepted ten [jobs with no replacement](own-interface.md#jobs-with-no-replacement)
on 2026-12-25.

## In short

- **On macOS and Linux no command, menu item or link opens the old page.**
  Every opening lands in Studio. What is left there is wording: the menu, the
  BB plugin, two small pages and the command name still say "panel".
- **On Windows the old page is the only page.** `looptender dock` serves it,
  read-only. Studio and `looptender panel` refuse to start there.
- **Most of the old page's Go code is not old.** Studio reads through the same
  reader and several of the same handlers. About 770 lines of Go and 10,500
  lines of page files become dead when `dock` goes. The rest stays and should
  be renamed later, not deleted.
- **Studio's request handlers already pass on a Windows runner.** What Windows
  lacks is the process around them: the private control channel, the
  background start and reading who opened a session.

## Questions for the owner

Each has a recommendation. The plan [below](#staged-removal-plan) assumes the
recommended answers.

1. **How does Studio run on Windows in v0.7.0?**
   - A. A read-only Studio that runs in the terminal, as `dock` does today:
     one loopback address with a per-run token, stopped with Ctrl-C, no
     background process and no changes.
   - B. The full panel process, with pause, stop, resume and the reviewed
     changes. It needs the private control channel, the background start and
     caller identity on Windows, and a security review of each.

   **Recommendation: A in v0.7.0, B later.** A gives people on Windows what
   `dock` gives them now, in Studio, and lets the old page be deleted. It
   skips the three parts that need a security review. Pause and stop stay at
   the command line there (`looptender pause`, `looptender stop`), as today.
2. **Does the acceptance of the ten jobs with no replacement, and of the
   omissions decided in [D10](../releases/v0.6.0-plan.md#4-decisions-decided-2026-12-24), cover Windows too?** On Windows a person still
   has those jobs' read-only parts today: the setup map, the feed of recent
   activity across loops, which loops use each route, the Versions page and
   the full Usage page. **Recommendation: yes.** The same command-line
   replacements exist on Windows (`status`, `timeline`, `build list`); see
   [what was not verified](#what-was-not-verified).
3. **What happens to `looptender dock`?** **Recommendation:** in the release
   that brings Studio to Windows, `dock` opens that Studio and says the old
   page is gone. One release later it is refused with one line naming
   `looptender studio`, as `--classic` is today. It is not removed from the
   command list before 1.0, so an old note or script gets an answer and not
   "unknown command".
4. **Does the word "panel" go too?** The menu, the BB plugin, the expired-link
   page and several messages call Studio "the looptender panel" or "the Panel
   Page". That wording is how the two were mistaken for each other.
   **Recommendation:** every text a person reads says Studio. `looptender
   panel` keeps working as a second name for `looptender studio`, without
   being advertised, because released menus and plugins call it. The
   glossary's Panel entry is rewritten to name Studio.
5. **Should a running panel from an older build be replaced?** A panel
   process that an older build started keeps serving the pages built into it,
   and a newer `looptender panel` reuses it without comparing builds. A panel
   from v0.5.0 or earlier still has the old page. **Recommendation:** when
   the running panel's build differs from the command's, the command stops it
   and starts its own, under the existing rule for replacing a panel (the
   same caller, or a read-only panel). Where that rule refuses, it says so
   and names `looptender panel stop`.
6. **What is the check before the page files are deleted?**
   **Recommendation:** the Windows tests in step 2 pass on the hosted Windows
   runner, and a person opens the read-only Studio once on a Windows device
   with a fictional loop. Deletion waits for both. The second is a person's
   step.
7. **May `docs/dock.md` be split?** It is 1,092 lines titled "The looptender
   panel". It mixes the old page with sections about Studio that other pages
   link to. **Recommendation:** move the Studio sections to a new
   `docs/studio.md`, keep a short `docs/dock.md` that says where each old
   section went so links keep working, and delete the description of the old
   page.

## 1. Every way to reach the old panel today

Read from the source on main at `8fbfe32f7`.

### Openings that still show the old page

| Way in | Where | What a person gets |
| --- | --- | --- |
| `looptender dock` on Windows | `cmd/looptender/main.go:437`, `cmd/looptender/dock.go:54`, help line at `cmd/looptender/main.go:117` | The old page, read-only, at `http://127.0.0.1:PORT/TOKEN/` (`dock.go:189`). The port is free-chosen or set with `--port` (`dock.go:62`). On macOS and Linux the command is refused (`dock.go:55`, text at `dock.go:52`). |
| The page files in the Windows program | `cmd/looptender/dock_page_windows.go:8` embeds `dockui/index.html`, `dock.js` and `routes-help.html`; `cmd/looptender/dock_page_other.go:10` embeds nothing elsewhere | Served only by `dock` (`dock.go:257` to `dock.go:264`). |
| The old report addresses under `dock` | `api/v1/dock` and `api/v1/server` (`dock.go:47`, `dock.go:49`), `api/v1/usage` (`dock_usage_page.go:12`), `api/v1/saved-accounts` (`dock_account_snapshot.go:12`), `api/v1/pr-delivery` (`dock_pr_delivery.go:15`), `api/routes/plan` and `api/v1/routes/plan` (`dock_route_plan.go:31`) | JSON for the old page. Reads only; the one `POST` is the route plan preview. |
| A panel process an older build started | `cmd/looptender/panel.go:1237` reuses a running panel without comparing builds; notices at `panel.go:626` and `panel.go:628`; [operations](../operations.md) describes a panel left from v0.4.0 | A panel from v0.5.0 or earlier still serves its own old page, to a tab left open or to an older command. It ends when stopped or 30 minutes after its last read. Not run for this page: read from the source. |
| Windows pointers to `dock` | `cmd/looptender/panel.go:96` (the refusal of `panel` and `studio` on Windows), `README.md:63`, `docs/windows.md:91`, `docs/dock.md:7` | Each tells a person on Windows to run `dock`. |

There is no service definition for the panel or the dock. Neither is started
at login or by another command, and `packaging/` does not mention either.
There is no Windows menu or tray app in this repository: `integrations/` holds
the BB plugin and the macOS menu only.

### Openings that land in Studio but still say "panel"

None of these shows the old page. They are listed because the wording is what
a person sees.

| Where | File and line | What it says or runs |
| --- | --- | --- |
| macOS menu, top action | `integrations/macos/Sources/KeepgoingMenuCore/Menu.swift:362` | **Open Studio**, running `panel --allow-changes --studio` (`Menu.swift:527`). |
| macOS menu, account rows | `integrations/macos/Sources/KeepgoingMenuCore/Quota.swift:217`, `Quota.swift:220` | **Open Account in Studio…** and **Manage Account in Studio…**, running `panel --account ID` with or without `--allow-changes --studio` (`Menu.swift:529` to `Menu.swift:531`). |
| macOS menu, loop rows | `Menu.swift:532` to `Menu.swift:535` | `panel --loop KEY`, with `--work` for the lane count. |
| macOS menu, plain opening | `Menu.swift:173`, `Menu.swift:528` | The `openPanel` command, `panel` with no flags. No menu row uses it now; tests keep it. |
| macOS menu, stop row | `Menu.swift:451` | **Stop the Panel Page**. |
| macOS menu, confirmations and alerts | `integrations/macos/Sources/KeepgoingMenuCore/Controls.swift:233` to `Controls.swift:260`; `integrations/macos/Sources/KeepgoingMenu/main.swift:510`, `main.swift:521`, `main.swift:559` to `main.swift:562` | "Restart the panel for management?", "The looptender panel could not be opened", "Run keepgoing panel stop". |
| BB plugin, held loop | `integrations/bb-plugin-keepgoing/held-card.tsx:3`, `held-card.tsx:27`, `held-card.tsx:37` | "looptender panel --studio, opened outside BB"; "Turn it on from the looptender panel". |
| BB plugin, other text | `attach-banner.tsx:125`, `server.ts:206`, `setup-contract.ts:171`, `setup-controller.ts:208`, `setup-controller.ts:269`, `app.tsx:611` (this one says Studio) | "the looptender panel on its device"; "Waiting for your approval in Looptender's panel". Text only: the plugin has no link that opens a page. |
| BB plugin docs and skill | `integrations/bb-plugin-keepgoing/README.md:7`, `README.md:93`, `README.md:313`; `skills/keepgoing/references/continuation-handoff.md:253` | The README names "the looptender panel's Versions view", which no longer exists on macOS and Linux, and "the looptender panel" for resuming. The skill names `looptender panel --studio`. |
| `looptender panel` | `cmd/looptender/main.go:439`, `cmd/looptender/panel.go:662`, help at `main.go:118` | Opens Studio. `--studio` is accepted and ignored (`panel.go:692`). |
| `--classic` | `panel.go:695`, `panel.go:720`, text at `panel.go:624` | Refused; nothing opens. |
| Opening keys from older commands | `cmd/looptender/panel_server.go:33`, `panel_server.go:166`, `panel_server.go:184` | A `classic` key, a loop key or an account key from an older command opens Studio. |
| The session root and old bookmarks | `cmd/looptender/panel_removed_page_test.go:29` proves the root leads to Studio and every old address answers 404 or "refused" | An address ending in `#/loop/KEY` opens Studio's Overview. |
| The expired-link page | `cmd/looptender/panel_server.go:35` to `panel_server.go:62` | "This link to the looptender panel has expired", styled by the old page's `dock.css` (`panel_server.go:505`, `cmd/looptender/dock.go:37`). |
| The opening page | `panel_server.go:72` | "Opening looptender", same style sheet. |
| `looptender lanes cleanup` help | `cmd/looptender/main.go:94` | "for a person to approve in the panel". |

### Documents

| Document | Lines | What it says |
| --- | --- | --- |
| `README.md` | 63, 151 | Windows uses `dock`; the Studio row of the guide table is labelled "Panel" and links to `docs/dock.md`. |
| `docs/dock.md` | all 1,092 | The guide to the old page, with Studio sections mixed in. Line 7 says where it still applies. |
| `docs/windows.md` | 91 | Studio and `panel` refuse; use `dock`. |
| `docs/glossary.md` | 33 | Panel: "the working word for the place a person looks and acts", "referred to as the dock". |
| `docs/architecture.md` | 526 to 532 | "Dock page": the three layers and the reader. |
| `docs/accounts.md` | 1193, 1614 | An older menu item that opened the old page; the web report served by `dock` on Windows only. |
| `docs/studio-api.md` | 11, 2930 to 2942 | `api/v1` is gone from the panel; `dock` still serves it. |
| `docs/availability.md` | 32 | The Panel page row. |
| `docs/overview.md` | 117 | Menu wording by release. |
| `docs/testing.md` | 913 to 937, 1134 to 1158 | The removal tests and the "classic" comparisons. |
| `docs/routes.md` | 248 | Nothing serves the old route API. |
| `docs/roadmap.md` | 1169 to 1174, 1188 to 1193 | S8 and the dock's first slices. |
| `docs/install.md` | 113 | Uninstalling: `looptender panel stop`. |
| `docs/design/own-interface.md` | 124 to 275 | The retirement record this page continues. |

Release notes and plans under `docs/releases/` and `CHANGELOG.md` describe
past releases and stay as written.

## 2. What the old page does, against Studio

The old page as `dock` serves it on Windows today, view by view. "Studio" is
the Studio pinned in `go.mod`, which has eight pages: Overview, Work, Accounts,
Routes, Memory, Skills, Schedules and Settings. **Only old** marks what Studio
does not have. On Windows none of the Studio column exists yet.

| Old page | Studio | Where in Studio, or instead |
| --- | --- | --- |
| Home: counts of loops, working, needing a person, at a limit | Yes | Overview |
| Home: Needs you list with cause and time waited | Yes | Overview, Needs you |
| Home: a "next step" sentence on each item | **Only old** | The reason and the actions offered. Accepted 2026-12-25 |
| Home: setup map, router card, commands to copy | **Only old** | None. Accepted 2026-12-24 (D10) |
| Home: one feed of recent activity across loops | **Only old** | `looptender timeline` per loop. Accepted 2026-12-25 |
| Picker: every loop with a one-phrase state | Yes | Overview's Loops table; Work |
| Loop: state, last decision, hold, routes, lanes, device, recent history | Yes | Loop detail in Overview or Work |
| Loop: limits, last check, build freshness, assignments | Yes | Loop detail |
| Loop: earlier and later loops, migration review, permission history, Sessionpipe wake line | Yes | Loop detail |
| Loop: saved PR observation, read on request | Yes | Activity and saved PR |
| Loop: one "inspect supervision" verdict | **Only old** | The facts in the loop detail, or `looptender status`. Accepted 2026-12-25 |
| Routes: standard list and each loop's list, with recorded limits | Yes | Routes |
| Routes: which loops use or hold each route | **Only old** | Each loop's own route. Accepted 2026-12-25 |
| Routes: plan preview ("what if") | Yes | Routes |
| Routes: the help page (`routes-help.html`) | **Only old** | [Routes](../routes.md) in the docs |
| Accounts: one card per account with usage windows and age | Yes | Accounts |
| Accounts: warning when two routes share an account near its limit | Yes | Accounts |
| Accounts: other routes to pick for that warning | **Only old** | The warning alone. Accepted 2026-12-25 |
| Versions: the build each loop, the BB plugin and the menu runs | **Only old** as a page | `looptender build list`. Studio shows its own build and the build of a loop's last check |
| Activity: device totals for seven days | Yes | Device activity in Overview |
| Activity: one loop's checks, withheld wakes and sends by type | Yes | The loop's activity, with the optional breakdown |
| Activity: spaced wakes, individual resets, measurement exports | **Only old** | `looptender status`. Accepted 2026-12-25 |
| Header: Read now, Pause updates | **Only old** | Reload the page. Accepted 2026-12-25 |
| Header: show identifiers, lane titles and notes | Yes | Settings |
| Header: build label, and a prompt when the page is from an older build | Partly | Studio shows its build. The prompt is **only old**. Accepted 2026-12-25 |
| Browser notifications and the list of recent notices | Yes | Settings |
| Host load and disk notices | Yes | The header line; Settings |
| Footer: "What these words mean" | **Only old** | [Glossary](../glossary.md) in the docs. Not raised before this page |

The old page's files also hold its controls: pause, stop and resume; account
sign-in, checks, order and removal; the route editor with several changes in
one review, the 30-second Undo and the 64-loop review; send allowance; timing;
handoff, claim and cleanup approvals; and replacing a loop's build. **No
command reaches them now.** `dock` offers no change, and the panel process no
longer serves the page. Studio has each of them except the three route-editor
extras and build replacement, which is `looptender build replace` and
`looptender build undo`; see the
[retirement table](own-interface.md#retiring-the-panel).

Two rows are new here: the routes help page and the footer's word list. Both
are covered by the docs, and neither holds anything a person cannot read
elsewhere.

## 3. Windows: what Studio needs

### What is built

- **Studio's pages have no code tied to one operating system.** The pinned
  Studio module has no build constraint and no check of the operating system
  outside its tests.
- **The handlers behind Studio compile and pass on Windows.** Of 101 Studio
  test files in `cmd/looptender`, 83 are not limited to macOS and Linux, and of
  36 panel test files, 31. They build a panel handler in memory and send it
  requests. The weekly [Windows full suite](../../.github/workflows/windows-suite.yml)
  runs them; its
  [run on `6d14ee8d2`](https://github.com/looptender/looptender/actions/runs/51740790995)
  passed all four jobs (command, scenario, supervise, packages).
- **The reader is shared and runs on Windows.** `dock` uses the same
  `dockReader` as the panel and Studio.
- **`looptender studio list` and `panel list` work on Windows**, and the
  refusals are tested there
  ([Studio commands on Windows](../testing.md#studio-commands-on-windows)).

### What is missing

| Missing | In the source | Needed for |
| --- | --- | --- |
| The panel refuses to start | `cmd/looptender/panel.go:94`, used at `panel.go:716`, `panel.go:863`, `panel.go:933` and `cmd/looptender/panel_browser.go:77` | A and B |
| A way to serve Studio without the panel process | Studio is mounted only on the panel handler (`cmd/looptender/studio_embed.go:27`, `cmd/looptender/panel_server.go:749`); `dock` has its own handler with a per-run token (`cmd/looptender/dock.go:228`) | A |
| Opening the default browser | `panel_browser.go:76` refuses on Windows | B. A prints the address, as `dock` does |
| The private control channel | A Unix socket created under a restricted umask (`panel_server.go:624`, `cmd/looptender/panel_unix.go:11`), with file-mode checks skipped on Windows (`panel.go:272`, `panel.go:543`, `panel_server.go:634`) | B. Needs access-list checks on the socket, the record and the launch page |
| Starting in the background | The child gets a fixed Unix `PATH` and none of `SystemRoot`, `LOCALAPPDATA` or `USERPROFILE` (`panel.go:431`) | B |
| Reading who opened a session | `cmd/looptender/panel_peer_other.go:12` returns no process, so every session counts as an agent's (`cmd/looptender/panel_peer.go:18`): pause and stop only, and every person-only change refused | B |
| Honest refusals in Studio | Skill documents (`cmd/looptender/studio_skill_documents_other.go:5`), the skills guard (`cmd/looptender/studio_skills_guard_other.go`), subscription switching, local claim approval and the presence check do not exist on Windows ([Windows](../windows.md#not-supported-on-windows)) | A and B: Studio must say so and offer no dead button |

Option A is a read-only Studio on the `dock` model: the foreground command
listens on a loopback address, puts a per-run token in the path, mounts
Studio's pages with no change handler, and stops on Ctrl-C. It needs the first,
second and last rows. It does not need the control channel, the background
start or caller identity, because it accepts no change and starts nothing.

### What CI covers on Windows today

- **Every pull request**, three hosted `windows-2022` jobs in
  [`checks.yml`](../../.github/workflows/checks.yml) run named tests. For
  this subject: the saved PR observation read (`TestDockPRDelivery`), two
  tests of the old page (`TestDockServerRefusesWithoutTokenCrossOriginAndWrites`,
  `TestDockPageHasNoExternalReferences`), six tests of the `studio` command
  (help, `remote`, the `--classic` refusal, offline `list`, the Windows
  refusal and its wording), `TestStudioProviderSwitch` and
  `TestStudioDeviceActivityRechecks`. A pull request that changes only the old
  page's three files also runs the Windows job (`scripts/ci-plan.py:172`).
- **Weekly and on request**, the full suite above runs every Go test on
  Windows.
- **Not covered:** nothing loads the old page or Studio in a browser on
  Windows. The test that runs the old page's script against every loop state
  (`TestDockPageRendersEveryLoopStateWithoutAnException`) runs on Linux.

### What was not verified

Nothing was run on a Windows machine for this page. In particular:

- that `looptender dock` starts and its page loads in a browser on Windows;
- that `status`, `timeline` and `build list` print what question 2 relies on
  there (the tests pass on the runner; no person has read the output);
- whether a Unix socket and a lock file behave on Windows as the panel needs,
  and what access list the files get;
- how Studio's pages look in the browsers people use on Windows;
- that an older panel left running behaves as section 1 says. That row was
  read from the source and not tried with an older build.

## 4. What would be deleted

Sizes are lines on main at `8fbfe32f7`. The Go figures come from following
references between top-level declarations with a script, starting from
`main` with the `dock` command, the old route editor and the old page's
handler taken out. A compiler did not check them. The deleting pull request
confirms them by building for macOS, Linux and Windows.

| What | Size | What depends on it |
| --- | --- | --- |
| `cmd/looptender/dockui/dock.js`, `index.html`, `routes-help.html` | 10,409 + 57 + 47 lines | Only `dock` on Windows, and tests that read the files |
| `cmd/looptender/dockui/dock.css`, `expired.js` | 1,533 + 19 lines | **Stay.** The expired-link and opening pages use them. Most of the style sheet is for the old page and can be cut to what those two pages use |
| `cmd/looptender/panel_routes.go`: the old route editor | about 455 of 892 lines | No page calls it. `cmd/looptender/panel_changes.go:329` still routes its address, and `TestPanelNoLongerServesTheOldPage` shows a request to it is refused. The rest of the file is shared with Studio's Add route |
| `cmd/looptender/dock.go`: the command, the token and the page handler | about 145 of 744 lines | The reader, the guard and the server type stay: Studio and `panel list` use them (`cmd/looptender/panel_server.go:749`, `cmd/looptender/studio_api.go:1014`, `studio_api.go:1032`) |
| `cmd/looptender/dock_route_plan.go`: the HTTP side of the plan preview | about 135 of 1,027 lines | The planner stays: Studio's "what if" uses it |
| `dock_page_windows.go`, `dock_page_other.go`, and the old addresses in `dock_account_snapshot.go`, `dock_pr_delivery.go`, `dock_usage_page.go` | about 35 lines | Nothing else |
| Go tests that name those declarations | about 2,900 lines in 42 tests, mostly `panel_routes_test.go`, `panel_routes_add_test.go`, `panel_routes_loop_test.go` and the "classic" comparisons | The comparisons (`studio_classic_parity_test.go`, `classic_*_test.go`) exist to prove Studio matches the old page. They go with it |
| Go tests that send requests to the old handler or read the page files | to be sorted test by test; the 37 files that do either hold about 11,900 lines, of which `dock_test.go` is 2,235 | Many also test the shared reader and must be kept, moved to Studio's addresses |
| `tools/panel-*-browser-fixture` (six folders) | 875 lines | `docs/testing.md:2812` names one |
| CI: the old page's steps in `checks.yml` (lines 113 to 118, 241 to 247, 881 to 885), the `dockui` scope in `scripts/ci-plan.py`, and `modern-web-guidance.yml`, which scans `dockui` | about 60 lines | `scripts/ci-plan-test.py`, `scripts/ci-workflow-test.py` |
| `docs/dock.md` | most of 1,092 lines | Links from 23 other files, the README among them; see question 7 |

What stays, and why it matters: `dock_view.go`, `dock_route_view.go`,
`dock_usage_page.go`, `dock_pr_delivery*.go`, `panel_server.go`,
`panel_changes.go` and the other `dock_` and `panel_` files are the reader and
the process Studio runs on, about 16,000 lines without tests. They keep their
names in this plan. Renaming them is a separate change with no effect on a
person, and is not proposed here.

## Staged removal plan

Each pull request is safe to ship alone. Nothing is deleted before the step
that replaces it has shipped.

| # | Pull request | Proof that nothing a person relies on is lost |
| --- | --- | --- |
| 1 | **Words.** Every text a person reads says Studio: the menu's stop row, confirmations and alerts; the BB plugin's messages; the expired-link and opening pages; command help. No behaviour changes. (Question 4.) | The menu's and plugin's own tests with the new text. A new Go test fails if the expired-link page, the opening page or the help of `panel`, `studio` and `dock` calls Studio a panel. `TestEveryPanelOpeningLandsOnStudio` still passes. |
| 2 | **Read-only Studio on Windows.** `looptender studio --read-only` runs in the terminal there. `dock` and the old page are unchanged. (Question 1.) | New tests in the per-pull-request Windows job: the page and each of Studio's eight pages answer; every `POST` is refused; no token, another origin or a cross-site request is refused; no page refers to another host. A comparison on one fixture: Studio's snapshot and the old report name the same loops, states and needs-you count. Studio offers no button for a job Windows lacks. |
| 3 | **A person's check on Windows.** No code. (Question 6.) | A person runs step 2's command on a Windows device against fictional loops and records what they saw in the evidence matrix. |
| 4 | **`dock` opens Studio.** On Windows `dock` serves the read-only Studio and prints one line saying the old page is gone. The old page's files stay in the program, unserved, so undoing this step is one small change. Docs: README, `docs/windows.md`. (Question 3.) | A Windows test: `dock`'s address leads to Studio, and every old address answers 404. `TestDockPageHasNoExternalReferences` moves to Studio's pages. |
| 5 | **Replace an older running panel.** (Question 5.) | Tests with a fictional panel record from another build: the same caller gets a new panel; another caller is refused with the stop command; a read-only panel is replaced. The takeover tests still pass. |
| 6 | **Delete the page.** Remove `dock.js`, `index.html`, `routes-help.html`, the two `dock_page_*.go` files, the old handler and its addresses, and the six fixture tools. Cut `dock.css` to what the two small pages use. | `TestOnlyWindowsCarriesTheOldPageFiles` becomes "no platform carries them" and fails before the change. The program builds for macOS, Linux and Windows. The tests of the shared reader pass after moving to Studio's addresses. |
| 7 | **Delete the old route editor and the comparisons.** Remove the dead part of `panel_routes.go`, its tests, and the "classic" comparison tests, which have nothing left to compare with. | `TestStudioChangesKeepEveryRequestCheck` and Studio's route tests pass unchanged. A check for unused declarations finds none of the removed names. |
| 8 | **CI.** Remove the old page's steps, the `dockui` scope and the scan of `dockui`. | The CI planner's own tests (`scripts/ci-plan-test.py`, `scripts/ci-workflow-test.py`), with a passing case and a failing control on real CI. |
| 9 | **Docs.** Split `docs/dock.md` (question 7), rewrite the glossary's Panel entry and the architecture page's "Dock page", and close S8 in the roadmap after the [capability and documentation review](../testing.md#capability-and-documentation-review). | Every link into `docs/dock.md` resolves. The review's record in the pull request. |
| 10 | **Refuse `dock`.** One release after step 4. | A test on each platform: `dock` exits with the one-line refusal and starts nothing. |

Steps 1 and 5 do not depend on Windows and can start at once. Steps 2 to 4
are the Windows work. Steps 6 to 9 follow step 4 in a release. Option B, the
full panel process on Windows, is separate work after this plan and needs its
own design for the control channel and caller identity.

Each step reaches a person's device only through an install they approve.
None changes supervision: Studio, the panel and `dock` are ways of looking and
of asking for reviewed changes, and closing any of them leaves loops running.
