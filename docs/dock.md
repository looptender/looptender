<a id="the-keepgoing-panel-one-page-for-every-loop"></a>

# The looptender panel: one page for every loop

**Display name (v0.3.0).** The panel and dock label themselves as looptender, including browser titles and expired-link pages. Commands use `looptender panel` and `looptender dock` (alongside `keepgoing panel` and `keepgoing dock`). To see a newer build's page, use an updated executable; an older running panel continues serving its own page until restarted. Restarting the panel leaves supervision running.

This guide describes the old panel page, called "classic" here. From v0.6.0 it is gone on macOS and Linux, where [Looptender Studio](design/own-interface.md#retiring-the-panel) replaces it; see [what to use instead](#if-you-used-the-old-page). Windows keeps the page, read-only, through `looptender dock`. The `keepgoing dock` examples below apply to Windows and to released builds through v0.5.0. That command serves a read-only page on this computer only. It shows every [registered](local-clients.md) loop: which ones need you, and for each loop its state, the routes it prefers and the one its records name as current, its lanes, its last check and its limits. Words such as loop, lane and route are defined in the [glossary](glossary.md); where a configuration key is named (`primary`, a fallback's `id`), the configuration word is kept.

```sh
keepgoing registry add -c /private/example-loop/keepgoing.yaml   # once per loop
keepgoing dock
```

```text
The looptender panel is being served, read-only, for this computer only:

  http://127.0.0.1:49152/<token>/

Press Ctrl-C to stop it. Stopping the page leaves supervision running.
```

Open the printed address in a browser on the same computer. Nothing is hosted, there is no account, and the page makes no request to anywhere but the address it was loaded from.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--port N` | `0` (a free port) | Loopback port to listen on. |
| `--refresh 15s` | `15s` | How often the page reads again (`5s` to `10m`). The page states the interval and the time of the last read. A hidden tab makes no request, so it never keeps a panel running; it reads once when shown. A read with no answer after a little under the interval (4 to 30 seconds) counts as a failed read. |
| `--stale-after 30m` | `30m` | Age at which a check or lane listing is shown as stale. Set it above your scheduler interval. |
| `--directory DIR` | the default registry | A non-default private registry, as for `registry` commands. |
| `--offline` | off | Do not ask each loop's local daemon for its next check. |

Exit codes: 0 after an interrupt, 1 if it cannot listen, 2 for invalid flags.

## Landing view and evidence limits

**Migration-review visibility.** A loop's detail includes a **Migration
review** section. It reuses the validated saved summary already read by status:
unfinished, dormant and unresolved declarations, total assignments, predecessor
direct lanes and assignments absent from that historical listing, with the
evidence date and year. The overview keeps unfinished or unavailable reviews
visible beside each loop. It neither adds a needs-you condition nor changes the
loop's state, ordering or available actions. Dormant work can be intentional.

A missing record says **No migration review is saved**; a damaged/unreadable record
says unfinished work is unknown, and a copied runtime/configuration binding is
reported separately. Unavailable evidence never shows zero counts. A valid zero
is a declaration in that saved checklist, not proof of completion. Counts survive
as historical evidence; age never clears them or any hold. Only predecessor
direct lanes were observed; descendants are excluded and current lane activity
is not established by these declarations. The panel refresh makes no additional
BB, provider or Git query, and adds no review ID, assignment text, lane identity,
private path or digest, including with identifiers shown. Inspect or revise the
private record through [transfer reconcile](transfer.md#record-a-migration-review).
This adds no task/goal/hold reconciliation, dispatch or resume capability.
Fictional projection/browser checks do not establish installed-panel or live
migration acceptance.

**Home layout ([#587](https://github.com/looptender/looptender/pull/587),
in v0.4.0).** On a
populated, readable Home view, the concise build/health summary comes first,
followed by **Setup map**, then categorized **Needs attention**. Group/router
summaries and notices follow, then **Loops** and **Recent activity**. An unreadable
registry or empty registration list has its own explicit state instead of a map.
This draft is browser-panel presentation, not a native macOS HOME window or
installed rollout. The header's saved-record read time is not provider freshness;
the build pill links to Versions and distinguishes a label from an embedded
source revision.

The map groups loops/direct-lane summaries, configured routes, and selected
accounts/unbound contexts. Default connectors show current routes; selecting or
focusing an item traces its ordered configured chain and account assignments.
Escape clears selection. **Map / List**, search/category filters and a narrow-
layout list fallback keep the same evidence limits. A configured fallback is not
verified eligibility, and an assigned catalog account is not verified turn
identity or pooled quota. No grandchildren or lane-specific routing is inferred.

Attention separates decisions/bounds, stopped checks, unreadable records and
account-context review; context drift is not quota exhaustion. **Open question**,
**Review deadline** and **Inspect supervision** open details and supported next
steps. Existing reviewed controls retain their startup-caller/permission checks;
a drawer supplies no new authority. Failed/incomplete reads retain attention as
**Unconfirmed** and pause affected actions. Client reconciliation cancels an old
drawer/review when relevant saved issue/target/hold evidence changes. It does not
prove a question was answered merely because a card disappeared.

| Backend gap | What the draft does not deliver |
| --- | --- |
| G9: question identity/revisions | No authoritative question/target/owner revision or direct-question URL contract is added to the feed. Client fingerprints do not replace backend question preflight; a replacement without changed supplied fields remains unverified. |
| G10: external BB resolution | Answering elsewhere does not make this client clear BB's `awaiting_user` hold. A separately authorized structured resolution policy is still needed; independent pause, stop, deadline and manual holds must survive. |
| G11: deadline/completion | Deadline details do not implement panel deadline editing or marking work complete. Existing commands and controls retain their own reviewed effects. |
| G12: recovery | Diagnostics and optional recovery labels do not restart a scheduler or implement recovery policy. Unknown cause stays explicit. |

These are draft source/UI boundaries, not backend acceptance. Optional fixture
fields cannot certify an emitted backend contract. The layout adds no provenance
consumer support, provider collection or automatic dispatch. Browser fixtures do
not establish live BB resolution, native accessibility or installed acceptance.

Under **Loops**, expand a loop to see the direct lanes of its last verified listing, its supervision state, last recorded decision and next known check. Expansion and keyboard focus survive ordinary reads while the page remains open. Choosing another view and returning also preserves expansion; reloading the browser page starts over. The registry's existing order keeps loops needing attention first. The first loop is the first thing in the card; each row shows its last-check age, or explicitly says the last check is unknown. The evidence limits remain: only conversations looptender supervises are shown, with their lanes, and another coordinator appears once a loop is created for it (the page does not look for other conversations); an active state does not prove progress or connectivity; a lane that is not listed does not mean the work is complete; and finished means the loop declared it, which looptender has not verified (the row says so).

Each loop's row labels its target "coordinator" when its last verified listing has lanes (the [glossary](glossary.md)'s role; nothing is renamed), and sums those lanes on one line, people first: "Lanes: 3 waiting · 2 failed · 35 working". A listing kept across a hold or pause says so on that line too. Rows without a listing keep "Lane evidence:" with its reason. When an expanded loop lists more than 8 lanes, the lanes waiting for an answer stay in view and the rest fold into one "Show the other N of M lanes" element, which also keeps its state across reads. The 24-lane cap and the count of lanes not listed are unchanged.

The tree groups existing recorded relationships, not a live inventory of every descendant. All registered loops remain independently listed, including a lane that is also registered; a recorded registration key links that lane to its own loop page. This avoids treating a parent's old observation as the lane's current supervision state. There is no direct link to an unregistered lane, no grandchildren inventory, and no inferred relationship from names. Stale lane evidence is not drawn as current; held evidence says which check supplied it. A held or paused loop's checks do not look at its lanes, so when the hold or pause came after a complete listing in the same run, that listing is shown with its age and marked as not current ("as of the check before it was paused, 3 h ago; not current"), and each lane reads "Was working", "Was waiting for an answer" or "Had failed". When no listing can be shown, the page says why in words ("Unknown: the loop is paused, so its checks do not look at its lanes, and no complete listing was recorded before the pause") rather than a bare "Unknown". Missing and omitted evidence stay explicit. Private lane titles and keys follow the existing **Show identifiers** setting and disappear when it is turned off.

An active observation is not proof of progress, connectivity or healthy provider retries. Neither an absent lane nor an agent's completion declaration establishes verified work acceptance. The tree adds no lane needs-you claim beyond the structured lane state already in the feed, and adds no answer or approval control. The loop's existing needs-you queue remains authoritative for its recorded holds; it is not a complete lane approval inbox.

**Recent activity across loops** merges up to five retained entries per loop and shows the newest eight, with each loop's link, recorded time, outcome and folded-check wording. It is a bounded sample, not a full chronology or a "while you were away" tracker, and the page says so in one plain line: the newest few events from each loop, and, when any loop has pruned history, that older ones are no longer kept. It also says when history or registered loops could not be read, and how many supplied entries were left out. The overview's line under its heading says once that it is not live: it is what each loop's last check recorded, and the header says when it was read. Per-loop retained counts remain on individual loop pages; the overview counts only entries supplied to its sample. The sample may contain routine checks. Inspect an individual loop or use `keepgoing timeline` for more retained history. No transcript, provider-event or network read is added.

The schema, registry/record bounds, identifiers policy, panel startup caller/class, control reviews and authorization are unchanged. No loop, lane, daemon or installed panel is restarted by this view. Fixture/browser evidence is recorded in the review handoff; live supervision, real screen-reader speech, Safari, Firefox and Windows acceptance remain unverified.

## Studio API (version 2)

The panel process also serves the [Studio API](studio-api.md) under the
session path, `api/v2/`: `api/v2/` (what this session may do), `api/v2/snapshot`
(loops, lanes, accounts with usage burn, and what needs you), `api/v2/events`
(the snapshot as server-sent events, first at once and then on each change) and
`api/v2/loops/<key>/prepare|confirm` for pause, stop and resume. It is the same
guard and session. Each action has its own review and permission checks.
Studio also offers [Work](studio-api.md#work-read-only) and, from v0.6.0,
[personal skill documents](studio-api.md#personal-skill-documents).
The Skills inventory never includes file bodies. Opening a document requires
a separate request from a person's local session with full changes enabled
on macOS or Linux.

## Opening it with one command: `keepgoing panel`

In **v0.5.0**, `looptender panel` and `panel --loop NAME` open Studio.
`panel --account ID` and the macOS menu's **Open Account in Panel…** and
**Manage Account in Panel…** open the classic page. The `studio` command
only accepts the `remote` subcommand.

From v0.6.0, `looptender studio` and `looptender panel` open
Studio, including for accounts. The old page is gone on macOS and Linux:
`--classic` is refused, says so and opens nothing. `dock` refuses where
`panel` runs.

### If you used the old page

Run `looptender panel` as before; it opens Studio. For changes other than pause,
stop and resume, run `looptender studio --allow-changes` from your own terminal.

| On the old page | Now |
| --- | --- |
| Overview, Needs you, pause, stop, resume, archive | Studio's Overview and Work |
| Approve or reject a handoff, a local claim or a lane cleanup | Studio's Needs you, with `--allow-changes` |
| Accounts | Studio's Accounts |
| Add, move, turn on or off a route; follow the standard list or keep an own list; [switch-at](fallbacks.md#proactive-quota-switch-switch_at); send allowance; timing | Studio's Routes |
| Remove a route | [`looptender routes remove`](routes.md) or `looptender fallbacks remove` |
| Usage | Studio's [Device activity](#read-device-activity-in-overview) and a loop's [diagnostics](#check-one-loops-diagnostics-outside-classic); [`looptender status`](operations.md#savings-figures) for the rest |
| Versions, replacing a loop's own build, Undo | [`looptender build list`, `replace` and `undo`](operations.md#list-the-builds-in-use) |
| Stop a loop with its lanes, or delete their queued messages | [`looptender stop --lanes`](operations.md#stopping-the-lanes-too), with `--drop-queued` for the messages |
| Notifications | Studio's Settings, and `looptender notify` |

Ten things the old page did have no equal in Studio or at the command line, and
none is planned. They are listed under [jobs with no replacement](design/own-interface.md#jobs-with-no-replacement).

**Old addresses.** An address from an earlier panel stops working when that
panel stops, as before, and shows the expired page. On a panel that is running,
the authenticated root leads to Studio's Overview. The part of an address after
`#`, such as `#/loop/KEY`, never reaches the panel, and Studio does not read it,
so such a link opens Overview rather than that loop. Use
`looptender panel --loop NAME` or `--account ID` for a link to one of them.

**On Windows, Studio is read-only apart from [Ask](windows.md#ask).** From v0.7.0, `looptender studio` and
`looptender panel` serve it there in the terminal that started them, until
Ctrl-C, and open your default browser; see [Studio on Windows](windows.md#studio-on-windows). `status` and
`stop` are refused, because there is no background process. `list` works as
elsewhere, and `looptender dock` still serves the old page. See the [Windows command tests](testing.md#studio-commands-on-windows). The examples below are for v0.6.0.

```sh
keepgoing panel                  # start the panel if needed, and open Looptender Studio
keepgoing panel --loop NAME      # open one loop in Studio (a name, registration ID or key)
keepgoing panel --loop NAME --work  # open Studio's Work page on that loop and its lanes
keepgoing panel --account ID     # open that account in Studio's Accounts page
keepgoing panel --no-open        # print a single-use address and start no browser
keepgoing panel status           # running or not, since when, the port, the idle limit
keepgoing panel stop             # stop the panel's background process
keepgoing panel list [--json]    # every loop and its state in the page's words; starts nothing
```

What happens:

1. If the panel's background process is running, it is reused. Otherwise one is started and the command waits, up to ten seconds, until it answers. Two commands run at the same moment end with one process.
2. The command asks that process, over a private local socket, for an opening. The panel writes a small page into its private directory (mode `0600`, a random name) whose only content sends the browser to an opening address, `http://127.0.0.1:PORT/open/<code>`. The code works once and for 30 seconds.
3. The page is opened with the default web browser, found as the application that handles `http` links: on macOS through LaunchServices, on Linux through `xdg-settings get default-web-browser` and, failing that, the handler for the `http` scheme. It is never opened by whatever application opens `.html` files, which for many people is an editor and would show the page's source. The browser is given the path of that page and nothing else. No address, code or session is in any program's arguments, where other users of the computer could read them. `LOOPTENDER_PANEL_OPENER` names another program to use (also read under its [earlier name](configuration.md#environment-variables)).
   If no browser can be determined, nothing is launched and no launch page is written: the command prints what `--no-open` prints, and says why.
4. The browser loads the page and follows it to the opening address. The panel exchanges the code for a session cookie, deletes the launch page, and sends the browser on to Studio. The launch page is deleted after 30 seconds whether or not it was used. A used or expired address, or a page address whose session has ended, shows a short page that says to run `looptender studio` and has a button that copies the command. On Windows it says to press Enter in the terminal that runs Studio.

`--no-open` prints the opening address instead, for a person who asked for it. The output is a few lines: the address alone on its line, that anyone who can read that terminal can use it until it expires, whether the page can change anything, and the commands for a new link and for closing Studio. They repeat the command and flags you used. What each mode allows is [below](#what-each-mode-allows) and in `looptender studio --help`.

The page's footer begins with the build that serves it (`This page is served by looptender v0.2.0.`, from `versionText`; nothing when a server sends none), then says whether the page can change anything, and that closing it leaves supervision running and times use the browser's time zone. It no longer describes how the page is served; `looptender panel status` says that, and the sections below say when the panel stops.

**When it stops.** The panel's background process stops by itself 30 minutes after the last page stopped reading from it (`--idle`, `1m` to `24h`). A page left open and visible reads every few seconds, so it keeps the panel running for as long as it is shown; a hidden tab does not. `panel status` says "in use" when a page read within the last minute, and otherwise how long is left. Asking for status, the two static files of the expired-link page, and refused requests do not count as use. It also stops on `keepgoing panel stop`. It is never started at login or by any other command. **Starting it, using it, leaving it idle and stopping it never affect supervision**: it reads what the page reads and writes only its own runtime files.

**How a running panel is known.** The panel's process holds a lock (`panel-server.lock`) for as long as it lives; the operating system releases it when the process ends, however it ends. That lock, and nothing else, says whether the panel is running. `panel.json` is there for a person to read and is never relied on: if it is deleted, damaged or replaced while the panel runs, the commands still find the panel through its socket and the panel writes its record back. Files a crash left behind are removed by the next command; nobody is asked to delete a file. A panel process that holds the lock and does not answer (starting, stopping, suspended or stuck) is reported as "running but not answering", never as "not running", and no second one is started beside it. A command waits three seconds for the panel's answer, and the panel ignores a request that reaches it more than two seconds after it was sent, so a stop that was reported as failed is never carried out later.

Two panel processes cannot persist. Each removes only the socket and the record it created itself, so one that is exiting cannot take another's away. Each also checks every few seconds that the lock it holds is still the file at that path; if the lock file was deleted or replaced, it exits, leaving whatever another has put in the directory.

**What the panel's process is started with.** A small fixed environment (a fixed `PATH`, and only `HOME`, the user name, the temporary directory, locale, time zone and the XDG directories from the caller), its private directory as its working directory, the null device for its input and both outputs, and none of the caller's other open files. It keeps no log.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--loop NAME` | none | Open that loop in Studio (`studio/?loop=KEY`). A name shared by two loops is refused; pass the registration ID. |
| `--work` | off | With `--loop NAME`, open `studio/work?loop=KEY`. An older running panel that rejects the Work opening key falls back to that loop in Studio. |
| `--account ID` | none | Open that account on Studio's Accounts page (`studio/accounts?account=HANDLE`), which scrolls to the account's row, marks it and offers sign-in again when available. Studio shows one row per login: entries connected to the same login share the row of the first of them, so an ID or handle of any of those entries opens that row. A saved address keeps working the same way when another entry of its login becomes the row; an account that was removed gets the line for a value the catalog does not know. A value the catalog does not know opens the whole page with "No such account. Showing all accounts."; when Studio lists only the first 32 accounts and the account is past them, the line says it is not among those shown. A running panel from an earlier build cannot open one account: the command then opens Studio's Accounts page, or Studio's Overview on a build older still, and prints that `keepgoing panel stop` and the same command land on the account. |
| `--classic` | refused | The old page is gone on macOS and Linux. The command says so, starts nothing and opens nothing. See [what to use instead](#if-you-used-the-old-page). |
| `--studio` | off | Open Looptender Studio at `studio/` under the session path. It is the default now; the flag is kept so older callers, such as the menu, keep working. |
| `--studio-dir DIR` | none | Serve this directory's Studio files at `studio/` in a panel this command starts, in place of the Studio built into the binary; a running panel keeps its own. Files are read through a root that no path or link can leave; names starting with a dot are not served. Because anything that can write to that directory runs its script in your session, no session on such a panel counts as opened by a person: pause and stop work, resume and other person-only changes are refused. |
| `--no-open` | off | Print the opening address. It still works once, within 30 seconds. |
| `--idle 30m` | `30m` | Idle limit for a panel this command starts. A running panel keeps its own. |
| `--directory DIR` | the default registry | A non-default private registry. A running panel for another registry is refused; stop it first. |
| `--panel-directory DIR` | `looptender/panel` (or `keepgoing/panel` where the tool [already keeps its files](configuration.md#per-user-directories) in a `keepgoing` directory; a panel server already running under the other name is used where it is) in the user state directory (`~/.local/state` or `$XDG_STATE_HOME` on Linux, `~/Library/Application Support` on macOS), beside the [session claims](operations.md#one-loop-per-session) | Where the runtime files below live. |
| `--refresh`, `--stale-after`, `--offline` | as for `dock` | Passed to a panel this command starts. |

**Earlier location.** Builds before v0.2.0 kept the runtime files in `keepgoing/panel` under the user configuration directory, which on Linux is `~/.config`. Only `keepgoing panel` (opening) and `keepgoing panel stop`, using the default directory, act on the old place: a panel server that an earlier build started there is stopped, so it is not left running unseen, and that directory's runtime files and the directory itself are removed, and they say so ("Stopped a panel an earlier build started at …"). After that the old place is not read again. A server there that does not stop is left, and the next of those commands tries again. `panel status` and `panel list` never stop anything: when they find such a server they say "A panel started by an earlier build is running at <old location>; keepgoing panel stop ends it.", and their JSON carries `earlierBuildPanel` with that location. They create nothing at the old place. On macOS both places are the same and nothing moves.

**Runtime files.** They live in one private directory (mode `0700`, never a loop's directory, never inside a Git checkout): `panel-server.lock` and `panel-open.lock`, `panel.sock` (the private socket, created private), `panel.json` (mode `0600`: process ID, port, start time, idle limit, registry directory, version and an instance ID), `clients.json` and `clients.lock` (the clients' version reports, written only by a command given `--client`; see Versions) and, for up to 30 seconds each, launch pages named `open-<random>.html`. Only a launch page holds anything that can open the panel, and only until it is used or expires. If the directory's path is too long for a local socket on this platform the command stops and says so before creating anything; it never falls back to anything weaker.

**`keepgoing panel list --json`** returns `schemaVersion: 1`, `device` (the device's own name, private to the computer; absent when it cannot be read; the text form starts "Loops on laptop:"), `readAt`, `registry`, `complete`, `allClear`, `needsYou`, `unread`, `omitted`, `accountQuotas` (saved quota summaries of the selected accounts: per account an `id` that is the account's handle, not its catalog ID (`panel --account` accepts it), the `label`, `provider` and `summary`; see [accounts](accounts.md#read-selected-context-subscription-quota); private to the computer), `installedBuild` (absent when it has no version) and `loops`, each with `key`, `name`, `state`, `phrase`, `needsYou`, `reason` (the row's one line, in fixed words and never the hold's note), `waiting` (while it waits on something other than its own work: `kind` `asked`, `held`, `limit`, `checks` or `unknown`; `by` `agent`, `person`, `other_thread`, `check` or `unknown`; `since`, and `atLeast` when that is the last control change rather than the hold's own start), `checkedAt` (when its last check ran: the row's facts are as old as that), `supervisor` (`answering`, `not_answering`, `none_recorded` or `not_asked`), `usageBurn` (with the [usage watch](operations.md#warning-before-the-weekly-window-runs-out) on: "At this rate the weekly window is used up in about N h, before it resets." while that holds), `usageLimit` (at a provider usage limit, in codes: `window`, `windowKey`, `model`, `words`, `resetsAt`, `resetPassed`, `observedAt`, `held`, `account` with `handle` (as in `accountQuotas`), `provider` and `match` (`route_account` or `supervisor_directory`), or `accountUnknown` (`bb_directory_unknown` or `no_match`), `otherAccounts` (a count), and `actions` (each a `kind`: `login_bb_directory` or `arm_takeover`); the words behind the codes are said once per list in the top-level `usageLimitWords` (`match`, `accountUnknown`, and `actions` with `text` and a placeholder `command`); see [operations](operations.md#which-limit-which-account-and-what-you-can-do)) and `can` (the changes that fit its control flags, as the page offers them), and `provider` and `model` (the configured labels of its current target), `moved` (`held`, `text`: set while a moved loop has not been checked on its new target; see [operations](operations.md)), `recordedBuild` (the build its last check ran, shortened; absent when unknown) and `buildDiffers` (set when that is not the build answering the list), `lanesRunning` (its Looptender lanes running plus its BB lanes working at its last check; absent at zero), `overdueSince` (the time of its last check) for a loop that needs a person because its [checks have stopped](operations.md#external-schedulers-can-stop-on-their-own); a new value is a new gap. It is built by the code that builds the page, so the words match, and it carries no registration ID, thread ID, path or note. `key` is what `panel --loop` accepts. It exists so that another local program, such as the menu-bar item, can list loops without a second copy of the wording. `panel status --json` carries the footer's `exposure` statement for the same reason, and [`client review` and `client apply`](local-clients.md#reviewed-pause-stop-and-resume-client-review-client-apply) give such a program the page's reviews and changes.

### Access through `keepgoing panel`

From v0.6.0 the authenticated local session root `/s/<segment>/`
redirects to Studio at `/s/<segment>/studio/`. The old page's files and its
`api/v1` reads answer `404`, and its `api/v1` changes answer `403`, in every
panel mode. An opening from an older command, whether for the old page, a loop
or an account, lands in Studio. On Windows the read-only `dock` root `/<token>/`
serves the old page. The authenticated [remote](studio-remote.md) root `/`
redirects to `/studio/`.

Everything under [Access](#access) holds for the panel's process too, with a session in place of the token in the address. Each line is a claim the tests check:

- The server listens on `127.0.0.1` only. Every request must pass the `Host`, `Origin`, fetch-metadata and `GET`/`HEAD` checks before anything else is looked at. No response the server writes carries a cross-origin header, and every one carries the content security policy, `no-store`, `nosniff` and frame denial. (A request too malformed to parse is answered by Go's HTTP library with a bare `400` before the server sees it; that reply has no body of ours and none of these headers.)
- An opening address accepts one more kind of request than the page does: a top-level navigation that began on another site, with no `Origin`. That is what a browser sends when the launch page, a local file, takes it there. A frame, an image, a script or a fetch from another site is refused there as everywhere else.
- An opening code is 256 random bits, compared in constant time, usable once, and dead after 30 seconds whether or not it was used. `HEAD`, refused requests and wrong codes do not spend it. At most 16 can be pending. A used code, an expired code and a code that never existed get the same page.
- An opening can only be created through the private socket. The command checks what the socket answers before using it: only an address of exactly the form above on the server's own port, or the name of a private launch page inside the panel's directory, is accepted.
- The session is a cookie with 256 random bits: `HttpOnly`, `SameSite=Strict`, no expiry (it ends with the browser session, or when the panel stops), scoped to the path `/s/<random segment>/`. Cookies are not separated by port, so the random segment is what keeps a browser from sending it to another local server; the segment alone grants nothing. A request carrying more than one session cookie is refused. At most 16 sessions exist; the oldest is dropped.
- The answer to a good opening address is a page that sets the cookie and sends the browser on, not a redirect. A strict cookie is not sent along a redirect that began on another site, and the launch page counts as one; a navigation started by the server's own page is same-site.
- Neither the opening code nor the session is ever in a program's arguments or environment, or in a log. The server keeps no log.
- Without a valid cookie nothing under `/s/` is served, and nothing is served at any other path except an opening address and two static files the expired-link page needs and which hold nothing private: the stylesheet (`/panel.css`) and its copy-button script (`/expired.js`).
- With a session, `api/v2/` returns what this session may change, and nothing about any loop.
- A panel started with `--read-only` has no write endpoint. Otherwise the [change requests](#changes-from-the-page-keepgoing-panel) have stricter checks of their own, the same in both modes that change loops.

**What this protects against, and what it does not.**

- *Another web page in your browser*, including one that guesses the port: it cannot read the page or its data (no cross-origin access, strict cookie, host and origin checks) and cannot create a session (it has no opening code).
- *Another user of the same computer*: they can connect to the port, and get nothing without a session. They cannot read the private directory, so they cannot read a launch page, reach the socket or see the record. They can list your processes and their arguments; nothing there opens the panel. This has been tested with one user's processes and files only, not with a second operating-system account.
- *`--no-open`*: the address is printed where you asked for it. Anyone who can read that terminal, its scrollback or a recording of it within 30 seconds can use it once.
- *A program running as you*: not protected against, and cannot be. It can read the private directory, ask the socket for an opening, and read looptender's files directly.
- *Someone who can see your browser window*: they see what you see.

## What the page shows

In v0.3.0 and newer, an explicitly superseded loop reads **Superseded** and offers no Resume action. Its retained source holds are not requests to continue it; stop remains available. The declared successor is not registered, activated or reconciled by this action. See [manual successor retirement](transfer.md#retire-an-obsolete-loop-after-a-manual-move).

The page has two levels, so opening it never starts with a list of facts. The page's own footer explains the words it uses (loop, lane, route, account group, check, test, hold).

**Level 1, the picker.** A "needs you" line, a row for the **Routes** view, then one row per loop with its name, a status dot and its state in one phrase: supervising, waiting for you, waiting for a limit to reset, waiting for the network, checks are failing, outside its hours, paused, stopped, finished, off, not checked recently, or unknown. A loop that is on a later route says so in its row ("on its second choice"). Loops that want attention come first. The needs-you line and the Routes row stay in place and only the loop list scrolls, so neither can scroll out of reach. On a phone-width window the picker is the first screen and a pick replaces it, with a link back.

**Needs you.** With nothing picked, the page lists every loop a person should look at:

- A loop whose [checks have stopped](operations.md#external-schedulers-can-stop-on-their-own): enabled, not held, and with no check for longer than the overdue rule allows, with the sentence `status` gives and what to do.
- A loop held for a person, with the reason from the fixed cause recorded when the hold began, how long it has waited, and what to do. A read-only page cannot resume the loop, so the card also gives the command that does, `keepgoing resume -c CONFIG`, with a button to copy it, and says that `keepgoing registry list --private` lists the configuration path that replaces CONFIG (the page never carries paths). The panel resumes from the loop's own page instead (unless it was started with `--read-only`) and does not show the command. The wait is measured from the retained history record of the hold starting; when retention has dropped that record the page says "waiting at least" and counts from the last control change. A loop whose new-conversation move could not be confirmed is listed the same way.
- A loop that could not be read: its control record or check history is unreadable, its registration no longer matches its configuration, a move to another conversation is in progress, or the read was cut off. Whether such a loop is held is unknown, so it is listed as "could not be read" with what to do, never left out.

"Nothing needs you" is shown only when the registry was read, every loop in it was read, and none is held or has stopped checking. Otherwise the line counts what needs you and what could not be read.

The **Loops** list shows each loop’s state and last-check age. Expand a row or open its detail page for recorded reasons, diagnostics and lanes; the overview no longer repeats them in a separate **Worth knowing** section.

**A failed lane.** When a loop's last check lists a lane in error, the loop is not held for it (a failed lane is reported, not held), so it is never under "Needs you". It is not routine either, so a supervising loop is not left to read as all well: its picker row adds "1 lane failed", its row under "Loops" carries a "1 lane failed" tag, its page has the same tag beside its state and says it in the line under its name, and its overview row uses a warning dot instead of green. Only the lanes' recorded status is used, never their text, and only from the last check's own listing: lanes kept from before a hold are not said to have failed now. A Looptender lane (`lanes spawn`) counts from the loop's `lanes.json` when it ended in error within the last 72 hours; an end time in the future does not count.

The note left with a hold, the person's own explanation of why the loop needs them, is shown by default on the needs-you card and on the loop's page, cut to 280 characters. Because a note can contain identifiers, each word shaped like one is replaced by "[hidden]": BB IDs (`thr_…`, `loop_…`, `proj_…`, `env_…`, `host_…`), absolute and home paths, web addresses, email addresses, network (IPv4) addresses with or without a port, and long codes (20 or more characters with both a letter and a digit, as keys, tokens and hashes are). Version numbers, long words and long numbers stay. Only the shape of a word is looked at; nothing is read from the note's meaning and no decision is made from it. When something was hidden the card says so and offers **Show identifiers**, which shows the note whole. The advice line under a note points at it ("See the note left with the hold, and the conversation"), so it never contradicts what the note says. `client status` still withholds notes.

**Level 2, one loop, shown through its routes.** Under the loop's name are short answers:

- **Last decision**: what the last recorded check did and why, in the fixed vocabulary of causes ("Sent nothing: lanes are working", "Sent a wake: the session was idle"), its age, and since when an unbroken run of checks has had that same result. A cause outside the vocabulary is not worded, and free-text reasons are never shown.
- **Hold**: none, or the hold in force (paused, stop requested, held for a person, finished) and for how long. The duration comes from the retained history record of the hold starting; without one it reads "for at least" and counts from the last control change. Off is a state, not a hold.
- **Route**, when the loop is not on its first route: which route it is on and since when, and why ("first choice at a usage limit until Wed 18 Nov"); the loop's row says "on its second route after a usage limit" when the first was left at a limit.

Then the loop's **preferred routes** in order: its first route (`primary`), then each route of the loop's own list in configured order. A route is a model on an account group at an effort level; its title is its model, or the tool and "default model" or "model not configured" when no model is configured, with the account group, effort and how the loop gets onto it (continues in the same conversation, moves to another conversation, starts a new one, runs without a window, runs a command) on the line below. Each route card reads top to bottom:

1. What is recorded against the route, first. Each route the loop moved off says why from the record of that departure alone: the check that moved the loop (with the error class it saw on that route: a usage limit, a failed sign-in, an overloaded provider, the route unreachable, another error) or a retarget command. The newest record wins, so a command that moved the loop after a handoff is what is said. Nothing is inferred from which errors the configuration hands off on. When the history no longer reaches a departure it says the record is no longer retained, and with no record at all that why is not recorded. Only the first route has a reported reset time, kept by the loop's state from the handoff that left it, so only the first route's card says the reset ("the provider reported a reset for …", "… has passed", "no reset time") and what is recorded about going back ("keepgoing returns after that, once a test passes", "a return was last tried …", "no return has been tried yet", "keepgoing has stopped trying to return", "keepgoing will not return by itself: returning is switched off for this loop", or, when state records no handoff because a command moved the loop, "keepgoing will not return by itself: the loop was moved by a command"). A reported reset more than 400 days away is said as "a reset more than a year away; it is not shown", not as no reset. A route whose newest usage reading shows a window used up says that, with its reset.
2. Its readiness, as a sentence tied to its last test: "Ready: passed its test 47 min ago", "Passed its test 8 h ago; a new test is overdue (it is tested every 4 h)", "Sign-in failed when tested 2 h ago", "Not tested yet", "Turned off in its configuration". A test is called overdue only where looptender would run one now; otherwise the card says why none ran: scheduled tests are off, the loop is paused, held, off, stopped, finished, outside its hours or not being checked, the network is down, the route shares the account group of the route the loop is on, which the scheduler does not test, or the day's scheduled tests for it are used up. "Test" is the page's word for what the configuration calls a probe: one small real request.
3. Its usage reading with the reading's age and each window's reset, or "No usage reading" with the reason when a record shows it (this kind of test does not report usage, a passing Codex test does not report usage, it has not been tested yet, it is turned off). Under each window that has not reset, what the recorded readings project for it at its reset, in the words `status` uses ([reading history and projection](fallbacks.md#reading-history-and-projection)), with lengths of time in the page's own style: "60% at reset (3 readings over 12 h)", "Runs out about 2 days 9 h before it resets, at …", "Used up since …", or "Can't project:" with the reason, such as "2 of the 3 readings needed in this window". When a window cannot be projected for want of readings, the card says once, below its windows, "Readings for this route come only from its probes." Today that holds for every route.

The route the loop's records name as current is marked, in one of two ways:

- **In use now**, only when the loop is on with no hold, its last check is recent, and that check recorded this route.
- Otherwise "Current route" with what is recorded: loop held, paused, stopped, finished or off, outside its hours, no recent check, or not confirmed by the last check.

The current route is not tested, so it gets no readiness verdict, only the age of its last test, unless that test recorded a failure. When another loop holds a newer usage reading or test result for the same route, the page shows it, marked as another loop's, so one route does not read differently on different pages.

On the loop page under **Preferred routes**, a panel started with `--allow-changes` outside BB (v0.4.0 UI over the per-loop routes API) identifies Full mode and offers **+ Add route** (reviewed headless CLI route add using an eligible catalog selection, optional BB model listing, order position and recorded limit label), **Manage order** (reviewed `move`, `off`, `on`, and `remove` on its own `fallbacks.yaml`, keeping the active route protected from switch-off), or **Edit standard list** and **Use own list...** when following the standard list. Previews show the chosen route or order change and actionable consequences first, with standard verification and limit boilerplate behind a collapsed disclosure; an unknown or partial save outcome stays marked uncertain across failed or unreadable selected-list reads and is never retried automatically. Reconciliation requires a usable read of the selected loop's list; an unrelated standard-list error does not block an own-list read. Only complete known boilerplate lines are collapsed, so unfamiliar warning suffixes remain visible. In `--read-only`, default Controls mode (`looptender panel`), `looptender dock`, or BB-started panels, the panel states its mode before click and **Enable route editing...** explains how to stop and restart in full mode from Terminal outside BB without simulating unsupported actions or silently changing runtime permissions.

**Terminal commands (advanced)** collects **Add a route to this loop** and **Change the order** in a collapsed disclosure below the interactive bar. The copy commands run nothing and change nothing; each command is for a person to run in Terminal outside BB. The loop's name comes filled in, as `--loop NAME` quoted for a shell by the server (a name too long to show in full gets the placeholder `LOOP_NAME` instead). For a loop with its own list: `looptender fallbacks add --loop NAME` (the guided setup), then `fallbacks check --id ROUTE_ID --exact --loop NAME`, said to be one real request that uses the account's quota, because a new route is used only after a check passes, and `fallbacks handoff on --loop NAME` when automatic handoff is off. Change the order gives `fallbacks move ROUTE_ID --to PLACE --loop NAME`, where place 1 is the next choice after the first; with **Show identifiers** there is one command per route with its ID filled in. For a loop that follows the [standard route list](routes.md) the same blocks give that list's `routes add`, `routes check ROUTE_ID --exact --loop NAME` and `routes move ROUTE_ID --to PLACE`, and say that every loop following the list gets the change; handoff for such a loop is set in its configuration file, which the page says in words. A value the page does not know is a placeholder in capitals with one line saying what to put there. The blocks are not shown when the loop's configuration could not be read.

**Lanes** are listed one per row under the loop's current route, the ones that need a person first: its state (working, waiting for an answer, failed) and "Lane 1", "Lane 2" and so on. looptender records a lane's state, a hashed key and, for a BB thread, the lane's title, but not its thread or which route it is on, and the page says so once under the list. A lane that is itself a registered loop is named and linked. The hashed key appears only with identifiers. The heading keeps the counts and the age of the listing. A listing kept from before a hold or pause says so in the heading and is never shown as current; one kept across a hold that a lane waiting on a person caused reads "as of the check that held it".

**Lane titles.**
- **Source:** a lane's title is the `title` BB reported for that lane in the `bb thread show` reply the check already makes; nothing else of the lane is read, no log and no message.
- **Shown only with "Show identifiers"**, because it is the person's own text and often names a thread or a path. By default a lane row says "title withheld" when one is recorded, so the panel's default is safe for a shared screen.
- **Matched to the listing:** a title is shown only when it was recorded by the same check as the listing shown; otherwise the lane reads as having none.
- **Storage:** titles are kept in a private file, `lane-titles.json` (mode 0600) in the loop's state directory:
  - only for the lanes of the newest complete listing, at most 64, each cut to 120 characters with control characters removed;
  - an incomplete listing leaves the file as it was;
  - a title is not in the run graph, `state.json`, the incident history, `status`, the timeline, `runs`, a report or a webhook, and the macOS menu and `keepgoing panel list` never carry one.
- **No effect on supervision:** no decision reads a title, and removing the file changes only what the panel can show.

**Recent activity** lists the five newest entries of the retained history, newest first, in the same plain words: checks with their action and cause, moves to another route and returns to the first with the route's name, holds, control changes worded from the flags they changed, and reports with their recorded outcome. An unbroken run of identical checks is one line with the count and when it began. A send that returned is shown as sent with "delivery is not confirmed". It says "Showing the newest 5 of 40 events." and, when older history was pruned, "Older ones are no longer kept."; `looptender timeline` (run where the loop's configuration is, or with `-c`) has the rest.

**Checks and limits** gives the last check and its age, the next check, limits used (messages sent, deadline, time without Git progress, new conversations created, and a provider limit with its reset time), and the device. A reached time without Git progress also says what that does: "a check holds the loop for a person and sends nothing. It stays held until a person resumes it. Resume then continues it with a fresh limit of 1 h", with the configured length. The Resume review and Needs you say the same (see [no-progress timeout](operations.md#no-progress-timeout)). On Windows all three, and `status`, name the only Resume that gives a fresh limit there: the one from the paired Telegram chat (see [the limit on Windows](operations.md#the-no-progress-limit-on-windows)). The words follow the device that runs the loop, not the one they are read on. The device is "This computer", with its role from a record (it runs this loop's checks when a check is recorded in the loop's state here, otherwise it holds the loop's records). There is one device, the one running `keepgoing dock`; its hostname is an identifier and is included only with identifiers.

With **Show identifiers** on, the end of **Checks and limits** lists the loop's registration and, when the loop's target is a BB thread, its configured thread with the command that opens it, `bb thread open <thread-id>`, and a **Copy the command** button. The page only copies the text to the clipboard; nothing is sent and nothing is run, and you run the command yourself. The command is built in the page from the thread ID already shown, only when the ID has the form `thr_` followed by letters, digits and underscores. BB documents no link format, so the page makes no link to BB. Where the browser cannot copy, the button is left out and the command stays as selectable text. "Copied" is announced to screen readers. With identifiers off, nothing about the thread is shown, and a loop whose target is not a BB thread shows no command.

**Notices.** The dock report and `panel list --json` carry `notices` (from v0.6.0, Studio's [snapshot](studio-api.md#snapshot) does too, without loop names unless identifiers are on): the one list of events a person is told about, derived in one function (`notices.go`) from what the read found, so the panel page, the macOS menu and anything else that notifies cannot disagree. Each is `{id, kind, severity, loop, name, text, since, group, groupText, endText?}`. It is a list of conditions that are true now, not of things that happened: `id` stays the same for as long as the condition lasts (kind, loop and when it began, or what it is), so a reader makes it edge-triggered by diffing the ids of each read against the ids of the read before it: an id that was not there is new, and an id that is gone is forgotten, so a condition that ends and comes back (a disk that fills again, an install refused again) is new again. A reader must not keep every id it has ever seen. The id never includes the time of the last check, which moves at every check: a usage limit is keyed on its window (`usageLimit.windowKey`) and a coarse twelve-hour bucket of its reset time (the text says the real reset, to the minute; a group's sentence names no time, since loops in a group can reset hours apart), so a reset read seconds or minutes differently at the next check, even across the top of an hour, is the same limit and loops on one window group, a failed lane and a supervisor that does not answer on the loop alone. The first read a reader makes is its baseline and notifies nothing; a later read notifies once for each id it has not seen; an id that disappears ends the condition (`endText`, for a hold lifted). Kinds: `needs_you` (a loop starts needing a person; `urgent` when an agent asked a question), `limit` (a usage limit was hit: until when, or that it moved on to its next route), `supervisor_gone` (nothing answers for a loop that should be supervised; not for stopped, finished, off or paused loops; also when a loop's daemon stopped because its owner changed, for any loop that is not stopped or off), `lane_failed`, `hold` (a hold that is not a request for a person), `install` (a supervisor switched to the installed build, or did not), `disk` (low or critical), `bound` (a deadline or send limit reached), `host` (this computer, not a loop: its login session is unavailable to background processes, or it is overloaded, or its [Telegram notices cannot be sent](telegram.md#when-notices-cannot-be-sent); `loop` is empty, except when one loop reports to Telegram on a device that has no pairing), `app_format` ([an app changed what it sends](operations.md#when-an-app-changes-what-it-sends): one per app and set of changed fields, with the latest version, whatever the number of loops; its `id` is made from the app and those fields, so an update alone is not a new notice; `loop` is empty). The report and `panel list --json` also carry `host`: `{session: {available, keychain, dns, console}, load: {level, load1, cores, perCore, memoryFreePercent}}`. Defaults for a reader that pushes: `needs_you`, `limit`, `supervisor_gone` and `host` (this computer's session or load, which belongs to no loop) on; the others listed but quiet. `text` is one fixed sentence with the loop's display name: never a note, path, thread ID, account or model name. A loop whose only name is a slug that carries a thread ID in disguise (`bb-thr-…`) is "a loop". An archived loop has no notices. Several notices that begin together and share a `group` read as one: `groupText` with `{n}` the count ("5 loops stopped: usage limit."). The list is ordered urgent first, then newest. Nothing here sends anything; delivery is the reader's.

**Notifications on the page.** The Overview has a Notifications area under its lede: the last ten events from `notices`, newest first, with a mark on those not yet seen (**Mark all read** clears them) and the unread count in the page title (`(2) looptender · 3 new`; the parenthesised number is still the loops that need you). The list opens when something new arrives and is never closed for the person. The page keeps the ids it has seen: its first read is a baseline and lists nothing, later reads list each new id once, a hold lifted is listed when a complete read sees it end, and notices that begin together and share a group are one line told by the group's real total. **Notify me when…** chooses the kinds (needs you, a usage limit and a supervisor that stopped answering are on; the rest are listed but quiet). The choices are the shared ones: the panel directory keeps `notify-settings.json` (per-kind on or off, and the browser opt-in) and the menu's heartbeat `menu-notifying.json`, and every read carries them as `notify` (`kinds`, `browser`, `menu.notifying`, `menu.lastRunningAt`), so the page, the macOS menu and later BB push read one set and a reload keeps them. The page saves a choice with `POST api/v1/notify` (`{"kind", "on"}` or `{"browser"}`), available on a read-only panel too because it changes no loop, behind the same guard as any change (host, origin, fetch metadata, JSON, the session) and its own anti-forgery value (`notifyForm` in `api/v1/server`); `looptender panel notify set --kind K --on|--off` and `panel notify heartbeat --notifying=true|false --pid=N` write the same files for the menu; a beat names the menu that wrote it, and a "not notifying" from a menu that is quitting is ignored when another menu has written since, so a relaunch is never retracted by the menu it replaced. Browser notifications are made only after the person clicks **Notify me**, which asks the browser and saves the opt-in; a click on one focuses the page on the loop. While the menu on this computer is notifying (its heartbeat is under six minutes old) the browser stays quiet, since the menu pushes every kind that is on, and the page says so beside the button; the list still fills. Nothing is sent off the computer, and the page stores nothing in the browser (a test holds it to that).

**Build freshness.** Each loop whose daemon answers and reports its build carries `buildFreshness`, in the dock report, `panel list --json`, `status --json` and `client status --json` (top level of `snapshot`), all from one function (`build_freshness.go`); readers show `text`, `detail` and `action` as sent. It is not `runtime.freshness`, which is the age of the last check. The shape: `{"state", "text", "detail"?, "action"?, "command"?, "running"?, "installed"?, "was"?, "now"?, "switchedAt"?}`. `state` is `current`, `updated`, `pending`, `refused`, `different` or `older`. `current` is the version alone; `updated` is `Updated <age>` for 24 hours after the daemon's recorded switch to the installed build (exclusive: at 24 h it reads as current), with `was`, `now` and `switchedAt` set and `detail` `Installed <date time> · was <old> · now <new>`; the age reads `just now` for the first 45 seconds, then `1 min ago`, `3 h ago`, `2 days ago`, worded when the report is built, so a reader never rewords it from `switchedAt`. `pending` is `Update pending · switches at next check` for a daemon that follows installs and runs another build, and `Update pending · waiting` (with the recorded reason) while the switch is only waiting: low disk, the installed build changed at the last moment, or the configuration names another state directory. `refused` is `Not switching to the installed build` when that daemon's last switch to the installed build was refused for good after its build started; `detail` carries the recorded reason, and what is offered depends on the cause (a table in `build_freshness.go`, with no command for any cause it does not know): a restart is offered only where the installed build takes over only from one (it cannot take over a running daemon, or was written over the launch path); for a build older than the loop's state format the action points at the documented stop, restore and start; for a build that does not validate the loop's configuration or cannot be started, no restart is offered, because it would leave the loop with no supervisor. `different` is `Different build from the installed one` for a daemon that will not follow installs, which is all that is said when it is not established which build is newer; `older` is `Older build · restart the supervisor to update` only when both are plain releases and the installed one is the newer (a file time proves nothing: a downgrade, a restore or a copy writes a new one). A replaced loop is never `older` and gets no restart advice. `command` and `action` say what a person does, true for how that supervisor runs, and never a sequence that leaves the loop with no supervisor without saying so in the same sentence. Under a service, and only when the supervisor's own command line shows it is the service's process: its own restart, `launchctl kickstart -k gui/<uid>/<label>` or `systemctl --user restart <unit>`, offered only while the loop is held, because it cancels a check in progress and kills its commands (a held loop's check sends nothing); `daemon-shutdown` is never offered there, because the installed units restart only after a failure (launchd `KeepAlive SuccessfulExit false`, systemd `Restart=on-failure`) and a clean exit would leave it unsupervised. The dock page's `command` names the user ID and service label; `status --json` too; `panel list --json` and `client status --json` carry `gui/<uid>/<service label>` and `<service unit>` instead and point at `looptender service status -c CONFIG`, since the label is a hash of the state directory. Otherwise, for a daemon that reports how it follows installs (it has the command): `looptender daemon-shutdown -c CONFIG`, with the words that until it is started again the loop has no supervisor, and `looptender start --background -c CONFIG` to start it again; for a daemon that reports nothing (it may predate the command): no command, only words to end its process yourself, with the same sentence. For a held, paused, stopped or disabled loop the start-again step is `looptender daemon -c CONFIG` in a terminal left open (it ends with the terminal; `looptender service install` keeps it running), never `start` (which enables the loop), and `action` ends `The loop stays held; this does not resume it.` A daemon that does not answer or reports no build gets no `buildFreshness`. A panel whose own executable is not the file installed at its launch path (their digests differ) is an earlier build than the installed one: it says nothing per loop and its summary is `This panel started before the latest install, so it cannot say which supervisors are on the installed build. Restart it: looptender panel stop, then looptender panel.` The report also carries one summary, `buildFreshness` (`text`, `onIt`, `notOnIt`): `Build v0.2.0 installed 3 h ago · 4 supervisors on it · 1 not on it` (the install time is when the installed build's file was last written; left out when unknown; `notOnIt` counts every supervisor not on the installed build and says nothing about which is newer). The page shows the chip beside each loop in the Overview tree, the text, detail, action and command on the loop's page, and the summary under the Overview's lede, as text: no button restarts, resumes or re-enables a supervisor.

**Which build.** `api/v1/server` carries the build that serves the page as `version` and `versionText`; the page's footer shows `versionText` and the Versions view lists it. A loop's page also says, under its name, which build ran its last check (`build.line`: `last check ran v0.2.0-dev.ccd2310`, or `last check ran … · panel v0.2.0` when it differs from the panel's own, or `version unknown`), shortened to the short commit for a dev build; builds that differ are lengthened until their labels differ. The line says what the last recorded check ran, which a check from another binary can change; it does not say what a supervisor is running now. The label comes from that check's record in the loop's state, or, when the check recorded none, from the newest retained check in its history; a control command's record does not count. Build differences remain visible in the Versions view and loop details; they do not create a need.

- **Same or different:** labels are compared whole. `v0.1.5-dev.26f91db` and `v0.1.5-dev.ab565b1` are two dev builds of one release, and so different builds.
- **"dev":** the label of a build made without a version says nothing about which build it is. When either side is `dev`, whether they are the same build reads "unknown". The same is true when both share one `-dirty` label, which names a commit plus uncommitted changes that can differ.
- **Older or newer:** said only when both labels are plain releases (`vX.Y.Z`), compared by number, so `v0.1.10` is newer than `v0.1.9`. A dev build is never called older or newer.
- **Nothing recorded:** "Which keepgoing build ran its last check is not recorded".

**Versions.** The sidebar footer’s Versions view lists every place a looptender build runs on this computer, as the records say. It never runs a binary to ask its version, and it fetches nothing from the network. The places are:

- this panel;
- each loop's last check, by the label the check recorded;
- each loop's daemon, by the label it reported when the panel asked it;
- each loop's service, as "the same file as this panel" or "a different file". The file is compared by content, as `keepgoing service status` does, and is never run, so its version is not known;
- the BB plugin and the macOS menu, once they report themselves, and the looptender each of them runs.

How the rows are compared:

- **The reference** is the newest plain release among the places seen now (this panel, each loop's last check and daemon) and the client reports of the last seven days. When none is a plain release, the reference is this panel's own build.
- **Labels** follow the rules above: whole labels; `dev` and a shared `-dirty` label are unknown; "older" is said only between two plain releases. A dev or dirty build against a release is "a different build", and which of them is newer is not known.
- **Advice** is given only to a place that is older than the reference, and to a service on a different file when this panel runs the newest release here. Because that file's build is not known, the service's advice is "restart the service, or install it again from this panel's build if its file is older". Advice is never given to move to an older build, or to a build whose order is not known.
- **The picker's count** is of the places known to need something: older than the reference, or a service on a different file. A build whose order is not known is shown but not counted. When every place seen now runs one dev build and the only release is a client's report, the count is zero.
- **The picker's line** is short enough for the narrowest sidebar and is never cut. With one kind of difference it gives the count ("2 places need a look", "3 places on another build", "1 place cannot be compared"); with several it gives one count of the places needing a look ("5 places need a look"). The Versions page keeps the reference build in its lede and says "which of them is newer is not known" on each row that cannot be ordered. "Cannot be compared" covers a `dev` build or a check with no label recorded. Only when every place was compared and none needs a look does it say "All on v0.1.5", or, when the reference is this panel's own build, "All on this build". It never reads as an all-clear while a place cannot be compared. A picker name or line too long for the sidebar is cut with an ellipsis, slides into view while its row is hovered or has keyboard focus (where the browser supports it and motion is not reduced), and is shown whole in the heading of the page the row opens; the full text is the row's accessible name, not a tooltip. The route brief "No standby route is ready; its current route is unaffected" is drawn as a plain notice, because nothing needs a person.
- **This panel's own row** always reads as this panel's own build, whatever its label.
- **The plugin and the menu** are compared with the versions this build expects, never with looptender's own numbers. One newer than that reads "newer than this build expects", with no advice.
- **Reports over seven days old** read "not seen in the last seven days", with the date of the last report in the page's time zone. They count for nothing.
- **No paths.** The view shows no path, of a service's file or of any executable.
- **Loops with nothing recorded** about their builds are named in one line after the list.
- **Archived and stopped loops** keep their rows, which say the loop is archived or stopped and that the row is not counted. They never run a check again, so their last build is not a place to update.

A loop whose daemon runs a different build from the panel, or whose service runs a different file, retains that diagnostic in its detail and version evidence, never as a need. Updating from the page is planned, not built.

**How a client reports itself.** The plugin passes `--client bb-plugin@VERSION` when it calls `keepgoing status`, and the menu passes `--client macos-menu@VERSION` when it calls `keepgoing panel list`; `client status` takes the flag too. The CLI then records, in the panel's private `clients.json`:

- the client's name and version;
- the CLI's own build label;
- when it was seen.

It records one report per client name, the newest, and no path. The rules:

- Nothing is recorded without the flag.
- The panel's directory is never created for it: before a panel has run once on this computer, no report is kept.
- An unchanged report under an hour old is not written again.
- A value the CLI cannot use is ignored.
- Recording never changes the command's output or exit code.
- The file is `0600` and decoded strictly; a damaged file is replaced.
- A CLI from before this flag refuses it with a usage error. The plugin and the menu then ask again without it, and remember that CLI only if that second call succeeds.

**Known limits.** Reports are recorded in the default panel directory. A panel started with `--panel-directory X` reads `X/clients.json`, so it does not see them. The plugin and the menu report only on the calls named above, and appear only once `keepgoing panel` has run once on this computer, since a report is never what creates the panel's directory.

**Usage.** On Windows, choose **Usage** after **Versions** in the picker.
The second line counts this week’s withheld wakes across loops with
readable history. From v0.6.0, incomplete activity records give
a lower bound or “No withheld wakes in the available history this week”.
A gap in session reset records alone leaves that count unchanged.
For allowance readings, open **Routes**.

The page opens with weekly totals for checks that sent nothing, withheld
wakes, messages sent and session resets. With incomplete activity records,
zero recognized messages can mean the available summary contains only
message types this version cannot count.

The page words the `savings` and `contextWindow` values of `status --json` (see [Withheld-check and send counts](operations.md#withheld-check-and-send-counts) and [Context window reading](operations.md#context-window-reading)); it computes no figure of its own. "This week" is their period, the last 7 UTC days, today included. For each loop it says:

- how many checks sent nothing, by reason ("173 checks sent nothing: 150 because the loop is held for a person, 23 because lanes are working");
- how many wakes were withheld, by reason, or "No wakes were withheld this week.";
- how many messages it sent, by kind ("6 messages sent: 3 wakes, 2 nudges, 1 retry"), and that each is a turn looptender added; and how many checks' messages carried the supervision context, when any did;
- the spaced wakes, or "unavailable" when the loop's records hold no count of them;
- under **Estimated token difference against a stated baseline** (formerly "Estimated savings against a baseline"), only an estimate from a supplied [measurement export](#usage-measurement-exports), with its baseline, otherwise unavailable; token savings explicitly unavailable: context size and withheld-check counts do not measure consumption or subscription allowance, and cache reuse/provider accounting are unknown; even an older status producer's numeric estimate is not displayed;
- under **Context window** (BB threads only): the latest reading and its age, the week's lowest and highest, the last readings, each session reset with the size before and after where recorded, and a table of the week's readings by UTC day.

From v0.6.0, a [stall nudge skipped because input is queued](operations.md#bounds-on-repeated-work)
counts toward `max_nudges`. Classic Usage and Studio loop diagnostics
count each skip and the resulting stall hold as checks that sent nothing.
Neither adds a withheld wake or a message. For example, one sent nudge,
two skips and a hold give one message, three silent checks and zero
withheld wakes. Classic can show the reasons for the silent checks.
Studio’s activity breakdown lists only withheld wakes and sends.

An idle check where nothing changed has its own reason. Classic combines
reasons with the same wording and lists up to six groups. Additional
groups count toward “other reasons”. A missing label alone cannot tell
you whether its count was zero. When retention removed
records from inside the week, the page qualifies the affected counts and
explains why. A loop on another agent says it reports no context window size.

From v0.6.0, in classic, device totals count only loops with readable check
history. An empty history counts as zero activity. If the history file is
missing, the page leaves the loop out of the total and shows no reset count.
It can still show context readings and spaced wakes recorded separately.
A complete list of loops can include loops with missing or unreadable history.

The daily activity summary can restore counts of silent checks, withheld
wakes and sends. It contains no session resets. Classic marks each total
separately. When records may be missing, it shows how many it found and
qualifies positive counts with “at least”. Pruning routine checks alone
leaves reset counts intact. When key records have been pruned, even an
older start time cannot rule out a reset saved inside the week. Older
history without control details can also leave resets uncertain.
If a total across loops exceeds the range the device can display, classic
marks that count unavailable and still shows the other totals.

A timer that sends at every check provides the baseline for withheld
wakes. Withholding a wake starts no turn at that check. The page does
not measure how much more slowly context grows or how many tokens a
different timer would use. In an ordinary chat nobody is woken, so
looptender adds messages there. There is no headline savings figure,
money amount or percentage.

With `prompt_goal_on_change`, an unchanged goal can take just one line.
A person runs a session reset. The threshold preview never resets or
compacts a session automatically.

Each loop's page ends with a short block of that loop's three or four sentences (withheld wakes, messages sent, unavailable token savings, the latest context reading) and a link to the Usage page.

The next check is shown only when the loop's own looptender scheduler answers. Otherwise it is unknown and says why: no looptender scheduler is on record for the loop, a recorded one did not answer, or it was not asked. It is never inferred from the cadence of past checks.

Only `keepgoing start` records a scheduler that the panel can ask. A loop whose checks are started by `keepgoing tick` from elsewhere (a BB automation, cron, a service that runs `tick`) has none on record, even while it is checked every few minutes. So that this does not read as "nothing is checking it", the line then says what the loop's state shows of past checks: "Unknown · the last check ran 1 min ago, and recent checks ran about 10 min apart (past checks, not a forecast). No looptender scheduler is on record to say when the next is due." The gap is the overdue rule's usual interval (the second longest of the last five gaps between checks inside the operating window), given once three gaps are recorded, also while the loop is held. Without three gaps the gap is left out; a last check started by a BB automation adds "started by a BB automation" (never its ID). Only a loop never checked (or whose last check is dated ahead of the clock) reads "no looptender scheduler is on record for this loop, and one outside looptender is not visible".

**Routes, across loops.** Every route appears in one list, those at a limit or not ready first, with its readiness, recorded usage and the loops running, paused, on standby or unread on it. Each route's reading keeps its own date, source and windows, and missing readings stay missing; stale windows and older readings keep their own status. No account-wide figure is computed, summed or substituted, and a shared usage context does not identify an account or select a reading for another route. Selected-context subscription quota on Accounts is separate. Each reset is stated by its own window, once. Configuration and probe context do not verify which account or model a BB thread actually uses. Lanes are not attributed to a route in this view.

Throughout:

- **Unknown and stale are shown, never guessed.** A missing record reads "unknown", "none recorded" or "no check recorded". A lane listing the last check did not refresh is labelled stale. A check's age is said in plain words ("Checked; sent nothing · 45 min ago") with no badge: a loop that is on and has no check for longer than `--stale-after` is in its own state, "Not checked recently", and an old check of a paused, stopped or held loop is expected. A usage reading's age is said in plain words ("Read 32 h ago") and is not a warning on its own: a reading older than `--stale-after` gets one amber line, "This reading is 32 h old and was near its limit; it may have changed.", only when it leaves a real question open: a window that had not ended was at 70% to 99% when read, no window that had not ended was used up (100% or more), and the route or account it is shown on is not already at a usage limit. A used-up reading cannot have improved before its reset, which the page already gives ("Used up since …", "Resets in …"), and a place at a limit already says so, so their age stays in the neutral read line. A usage window that has reset since its reading says "That window ended" and is drawn empty, not full; a reading whose windows have all ended carries the neutral label "Windows ended": a reading can be old and still describe current windows, or recent and describe windows that have all ended. The header says when the panel last read its records ("Records read at 12:46 · read again every 15 s"), which is not how new they are; when any usage reading shown is older than `--stale-after`, it adds the age of the oldest ("oldest usage reading 1 day 3 h old"). Readings kept on archived, stopped or finished loops, and on routes only such loops name, are still marked old where they are shown but do not set that age, since nothing reads them again. Every sentence is assembled in Go and the page only shows its times in the browser's time zone (with the year when a time is more than twelve months from the read), so table tests tie each sentence to the record that produces it, and wording that says more than its record fails.
- **No identifiers by default.** Thread IDs, registration IDs, paths, this computer's hostname, lane keys, lane titles and the configuration's names for routes are not in the page by default, and are not in the data it loads. A hold's note is shown by default with each word shaped like an ID, path, web address, email address, network address or long code replaced by "[hidden]" (see Level 1). **Show identifiers** (the header button labelled **Identifiers**; its full name, "Show identifiers, lane titles and notes", is its tooltip and what a screen reader says) adds them and shows notes whole; turning it off hides them at once, without waiting for the next read. Paths of looptender's own files, lane thread IDs, standby thread IDs, account directories, commands, credentials and logins are never included. Account group names from the configuration are shown, and so are the ID and label of an accounts catalog entry a route states, as in the Accounts view.
- Nothing on the page acts. **Read now** reads again; **Pause updates** stops the periodic reading until it is turned off. The header keeps these buttons on one line at every width: when room runs short the status line takes its own row first, past two lines it is cut (its tooltip has it whole), and only on a phone-width window do the buttons show icons alone. A longer status line does not move the buttons or the page.

The page follows the browser's light or dark setting and text size, works with a keyboard, and reflows to a phone-width window. With JavaScript turned off it says that it needs JavaScript, and shows no header buttons and no "Reading…" line, since neither could work. Choosing another view, or the skip link, moves the keyboard focus to the view's heading, marked by the page's focus ring when the keyboard is in use. When it reads again, the keyboard focus, the scroll position and any text being selected stay where they were. A screen reader is told when what needs you changes and when a read fails, not the time of every read. A failed read is said once, when reads start failing, and once more if they keep failing for two minutes, not on every read that fails again. Its notice sits over the foot of the window, so it does not move the page. It stays neutral while the page tries again by itself; after two minutes of failed reads it turns to a warning, says since when reads have failed, and says how to start the command again.

### What a loop waits for, and how fresh it is

Every loop in the report and in `panel list` says what it waits for at the data level, so a reader does not guess it from the words (`waiting`, absent while it waits on nothing):

- **`asked`**: its own thread ran `await-user` (`by: owner_thread`), or a check found it or one of its lanes waiting on a question (`by: check`). Its note says what for. The advice is to read the note and the conversation and do what it asks: resume the loop, or stop it if the note says its work is over.
- **`held`**: a hold saved by a control command: pause, stop or await-user from a terminal (`by: terminal`), a local client such as the menu (`client`), another BB thread (`other_thread`), or its own thread pausing or stopping it (`owner_thread`).
- **`limit`**: a check stopped it at a deadline, the send limit, a no-progress limit, repeated refusals or a restricted account, or it waits out a provider usage limit (`by: check`).
- **`checks`**: its checks have stopped, or its last check failed after the file that runs them was replaced (`by: check`).
- **`unreadable`**: a record it needs cannot be read, so what it waits for is unknown (`by: unknown`).
- **`unknown`**: the records do not say; for example, the hold started before the retained history.

`by` is the role the incident journal records for whoever saved the control change, not proof of who: a person may drive the owning thread, and a client is any local program registered as one. A display should not print it as "you". `reason` is one sentence in fixed words; it never carries the hold's note, a scheduler's name or any other recorded text that can hold an identifier.

`activityAt` (v0.4.0) on client snapshots, Dock loops and `panel list` loops
is separate from freshness: it is the latest saved send, handoff, explicit move
or repository-fingerprint change (excluding the first baseline). It does not
use `checkedAt`, the response's `readAt`, held-back nudges or adjusted stall
clocks. Unknown or future-only evidence omits the field; old known evidence
retains its date. The native menu sorts loops by this value within its existing
status sections, newest first, unknown last, exact loop-key ties. It adds no
activity date labels and retains the tracked-menu safe-rebuild guard. This does
not change the web page's grouping/order or any supervision decision.

A row's facts are as old as its loop's last check (`checkedAt`, and `lastCheck` with its age in the report). `supervisor` is what this read found:
- `answering`: a daemon answered a fresh challenge;
- `not_answering`: a daemon is recorded and did not answer when asked twice;
- `none_recorded`: no daemon is recorded, and an external scheduler may run its checks;
- `not_asked`: an offline read.

A loop is not shown as "Supervising" while the daemon recorded for it does not answer: it reads "Supervisor did not answer just now", with its last check's age.

### The no-progress flag

A loop that keeps being prompted without results is flagged. The flag is built only from recorded facts: the transcript is never read, and no quality is judged. It informs a person and does nothing else. It is never "needs you", never stops "nothing needs you" being said, is never sent in a report or webhook, and never pauses, moves or stops anything.

**Where it shows.**
- The picker: a flagged loop's row says "no progress", and it is listed under "Worth knowing" with the fact that raised the flag.
- The loop's page: a Progress card, and a Progress line under "Checks and limits".
- `keepgoing panel list --json` and the macOS menu carry the same sentence.
- `status` prints it after the label "progress flag:" (a neutral label, since the line may say "Not available"), and `status --json` carries it as `noProgress`. Both come from the same function as the panel, so they cannot disagree.

It is shown only for a loop that is on. An off, stopped or finished loop reads "Not shown: the loop is stopped" (or off, or finished). A flag raised on a loop that is held (paused, or awaiting a person) is what the last check before the hold found, because a held loop is not checked: the page, `panel list --json` and `status` all add "(recorded before the hold; the loop is held (paused), so this is not current)", from one function. `status --json` keeps the sentence as recorded in `noProgress.text`, with the hold in `control`.

**The window** starts when a check last saw the repositories' fingerprint change. This time is recorded in the loop's state as `progressChangedAt` and is never moved by `no_progress_timeout`'s credits for sleep or an outage. When no change has been seen since a check first recorded the repositories, that first record starts the window as a baseline, and the flag says "in at least 3 h". A loop whose state predates this field starts a baseline at its next check. A message or check made by the check that recorded the change counts as after it.

**The facts**, counted in the window:

- **Messages:** each send in the loop's run graph that the adapter returned from. That covers wakes, nudges, re-prompts sent as a prompt, notices to a parent about failed lanes, and the brief sent when the loop moves to another route or back to its first.
  - **Turn retries** count only when the provider accepted them (`retried` or `queued`), and that is read from the check's recorded answer. The run graph records every turn retry as returned, whatever the provider answered, so those attempts are not counted from it.
  - **Not counted:** a send the adapter refused, and a turn retry that sent nothing (`already_queued`, `not_in_error`, `refused`). A turn retry that fell back to a prompt (`nothing_to_retry`, `unsupported`) counts once, as the prompt.
  - **"At least":** a check that recorded a send with no matching attempt in the run graph (its write failed), a send whose result was never saved (`intent`), or a retry whose queueing was unconfirmed makes the count "at least".

  Six raise the flag by default (`progress.flag_after_sends`).
- **Errors and retries:** checks that found the session in error, or whose turn retry the provider accepted. Four raise the flag by default (`progress.flag_after_errors`).
- **Held for a person:** how long the loop was held waiting for a person in the time its history covers, worded "Held for a person for 2 h 10 min of the last 6 h", or "Not held for a person in the last 6 h" when it was not (a pause is a different hold and is not counted). It raises nothing. No "working" time is given, because looptender sees a session only at its checks.

**When the records are short.** The run graph keeps its newest 128 attempts, and the incident history prunes each tier and records the newest pruned time. When either no longer covers the whole window for a fact, that count is "at least N". A lower bound that has reached its threshold still raises the flag. One below it cannot say "clear", so the flag reads "Not enough history to tell: the retained history covers only the last 40 min". Held time is counted only over the covered part, and then says "of the last 40 min, which is as far back as its history covers". A run of identical checks that the history folded into one record counts each check when the whole run is in the window, and is "at least" otherwise.

**Other cases.**
- Without `progress.repositories`: "Not available: no progress source is configured".
- Before any check has recorded the repositories: "Not available: no check has recorded its progress repositories yet".
- **When the flag and the limit disagree.** The flag's start (`progressChangedAt`, in the loop's state) is written only by a check that gets as far as looking at the session. `no_progress_timeout` keeps its own record (`progress.json`), written earlier in each check. A check of a held loop, or one that stops because the limit is reached, ends before the flag's step. So a loop that was held, or reached its limit, before its state first recorded `progressChangedAt` can show "Time without Git progress: 2 days 6 h of 24 h" and no flag. The flag then does not say that no check has recorded the repositories. It says "Not counted yet: checks start this count only once they look at the session, and they do not while the loop is held" (or "…they stop before that while its no-progress limit is reached", or "no check has looked at the session since this count began"), followed, when the limit has a record, by "The time without Git progress under its limits comes from the limit's own record". The timeout excludes credit for sleep, outages, recorded time paused or awaiting a person, and time before a person's Resume renewed the limit. The flag shows elapsed time including those intervals.
- **A loop that counts lanes.** Since v0.5.0. With `progress.lanes`, the limit's row is named "Time without Git or lane progress" and adds what last moved it ("last: a lane finished a turn", or "a Git change or the start of the count"), while an extension is in force how long ago Git last progressed, and the lane extensions used ("lane extensions 1 of 3"); Needs you says "No Git or lane progress within its time limit." or, with the extensions spent, "No Git progress within its time limit, and its lane extensions are spent."; and history labels the hold "no progress within its time limit (Git, and lanes where they count)". The flag does not count lanes: it still counts messages and errors against Git changes only, so a coordinator whose lanes keep the limit extended can show the flag raised. See [lane progress](design/lane-progress.md).
- With the change time ahead of the computer's clock: "Not available: the progress time is ahead of the clock of the computer running Looptender".
- With any record it reads dated after the clock (the clock stepped back): "Not available: some of its records are dated after the clock of the computer running Looptender". No count or span measured to now could be exact then.
- A window under a minute reads "in the last minute".
- With both thresholds at 0, the flag is off.
- Thresholds must be whole numbers from 0 to 1000; `2.5` or `"6"` is refused.
- The flag reads the run graph, then the history, then the loop's state, without a lock, so it is not one snapshot. The state that sets the window is read last. A read made while a check is writing can therefore leave that check's own records out for one refresh, but it cannot make a change look like no change.
- **Rolling back** to a binary from before this flag: it drops `progressChangedAt` when it saves the loop's state, which only means the flag starts a new baseline after upgrading again. It also refuses a configuration that sets `progress.flag_after_sends` or `progress.flag_after_errors` as unknown fields, so remove them first. `examples/looptender.bb.yaml` sets both.

Not in this flag:
- **Lanes:** looptender records a loop's lanes only as counts and hashed keys, with no sends or progress of their own, so a lane cannot be flagged until lanes have their own records.
- **Allowance used:** only the newest usage reading is kept, with no history, so "used since the last change" cannot be computed.

## What it reads, and what it never does

Each read goes through the code paths of commands that already exist, and adds no evidence of its own:

| Shown | Read through |
| --- | --- |
| The list of loops | `registry list` |
| Binding checks, holds, next check | `client status --id` (including its one-second query of the loop's existing local daemon endpoint) |
| Current route, last check, limits, limit wait | `status --json` |
| Lanes | `runs --registry-id` |
| Preferred routes, readiness, usage | `fallbacks list` |
| A route the loop left: when and why | the handoff checks and retarget commands in the retained history `timeline` reads |
| The first route's reported reset, the last return tried | `status --json` (the saved handoff time, reset time and last switch-back attempt) |
| Last decision's cause and run, the hold's start, recent activity | the retained history `timeline` reads |
| Versions: each loop's daemon label | the same daemon query as `client status` |
| Versions: each loop's service file | the service record `service status` reads, and a content comparison of that file with this panel's binary; neither is run |
| Versions: the plugin's and the menu's reports | the panel directory's `clients.json` |
| Usage: what looptender did, and the context window | `status --json` (`savings`, `contextWindow` and optional local `usageMeasurement`, from the same read; no check, probe, usage refresh or model call) |
| Timing: the switch, the reserve, the preview and recent changes | the switch file, the loop's configuration and `timing-reserve-changes.json` as `timing show` reads them, and its recorded readings as `timing preview` replays them |
| Whether the file that runs its checks may be replaced, and a replacement's progress | the loop's private `check-executable.json` and the panel's private replacement receipt, file identity, and (for a live Undo) the backup/target hashes and record schema markers; no binary is run |

It runs no provider, `bb`, scheduler or Git command, starts no daemon and writes no loop record. Build offers probe the existing daemon lock briefly; live Undo offers also verify hashes and record schema markers. Building the Versions view probes whether a panel server's lock is held, to find the panel directory, as `panel status` does; a command given `--client` probes it the same way and takes the short `clients.lock` while it writes its report. Everything is what an earlier check or control command recorded, not a live view of a conversation.

A read belongs to the command, not to the browser request that started it, so a page that reloads mid-read does not cut it short. Each registered configuration is validated once per read and at most four loops are read at once. A read is cut off after 20 seconds; a read that was cut off is marked incomplete, is never reused, lists its unread loops as "could not be read" and cannot say that nothing needs you. A complete read is reused for two seconds so several open tabs do not multiply reads. Every list and text field is capped, each list is sorted by importance before its cap (routes at a limit, then not ready, then in use; departures at a limit first; a used-up usage window is said even when it is past the windows shown), and what a cap leaves out is counted on the page: a name at 120 characters (and 240 bytes), a hold note at 280, 8 fallbacks, 24 lanes, 5 history entries and 4 usage windows per loop, 64 routes and 32 accounts across loops, 16 loops per list on a route, and the registry's own limit of 128 loops. A reply is refused above 8 MiB. The largest registry, 128 loops with every list at its cap and every name at its longest, measured about 5.5 MB with identifiers, and 6.2 MB with names of four-byte characters, with the longest projection sentence in every usage window; tests keep both under 6 MiB. With every loop also at a provider usage limit, the four-byte registry measures about 6.34 MB: the limit's state, detail and waiting reason add about 0.9 KB a loop, so that one case is allowed up to four fifths of the bound (6.4 MiB). `panel list` for the same registry is about 133 KB, under the menu's 1 MiB cap, because each loop's `usageLimit` is codes only.

## Access

- It listens on `127.0.0.1` only, never a wildcard address.
- The address contains a random 256-bit token created for that run. A request without it, or with another, is refused. The token is not stored; a new run prints a new address.
- Requests with a `Host` other than the loopback address and port, a foreign `Origin`, or cross-site fetch metadata are refused, and no cross-origin access is granted. This also covers DNS rebinding. The page answers only to `127.0.0.1` and `localhost` on its own port, so a request that names it any other way, such as a private-network or tailnet name, or a forwarded port with a different number, is refused; reaching it that way will need an explicit setting for the names it may be reached by ([roadmap V5a](roadmap.md#panel-feature-set)), which does not exist yet.
- Only `GET` and `HEAD` are accepted. There is no write endpoint: the page cannot pause, resume, stop, start or configure anything.
- Replies are never cached by the browser and carry a content security policy that allows only the page's own script, style and data endpoint.

The token keeps other local web pages and casual local requests out. It is not protection against another program running as you, which can already read looptender's files. Anyone who can see the address, for example in a shared screen or shell history, can read the page while that run lasts.

## The data endpoint

The page loads everything from `GET /<token>/api/v1/dock` (`?identifiers=1` for the view with identifiers), except the Usage page's detail. It returns `schemaVersion: 1`, `readOnly: true`, `readAt`, `refreshSeconds`, `staleAfterSeconds`, `oldestUsageAgeSeconds` (only when a usage reading shown is older than `staleAfterSeconds`), `registry`, `complete`, `allClear`, `unread`, `needsYou`, `loops`, `routes` and `versions` (the Versions view: `newest`, `reference`, `summary`, `behind`, `lede`, `rows`, `unrecorded` and `clients`; each row has `kind`, `title`, `availability` and `text`, and may have `key`, `label`, `update` and `seen`, never a path). Only this endpoint builds `versions`; `panel list` and `client review` and `apply` do not. Each loop carries its current route, its ordered preferred routes (`chain.entries`, each with a `route` key, `current`, `inUse`, `effort`, `enter`, `source`, readiness, usage and resets, and `catalogAccount`: the [accounts catalog entry the route states](accounts.md#say-which-account-a-route-uses) with its check, or the derived account context of a route that states none, compared with the catalog read once per report; the Accounts view uses it only to say whether a route names each entry, as the card's `routes`: `named`, `none`, or `unknown` when not every loop or fallback was read), `away` when it is not on its first route (when it left, why, the reported reset, and whether returning is on), and its `decision`, `hold`, `device`, `lanes` and `events`; `routes` is the same data grouped by route, with `notes`, `leftBy` and `attention`, so every view is one feed. The report no longer carries `allowances` or `allowancesOmitted`; the page stopped showing the strip it fed, and a reader that still looks for either finds it absent. `schemaVersion` stays 1. A held entry in `needsYou` carries the hold's `note`, masked unless the view has identifiers, with `noteMasked` true when a word was hidden; with identifiers the note is whole and `maskedNote` is the masked text, so the page can hide identifiers at once. `noteWithheld` is no longer set. A held entry also carries `resume`, the command that resumes the loop with its configuration path left as `CONFIG`. Each usage window may carry `projection`, a sentence as parts, and each usage reading `readingsNote`, `old` (true when it is older than `staleAfterSeconds`; its `availability` is `stale` only when every window it describes has reset since), and `needsPerson` with `ageNote` (only for an old reading that was near its limit and not used up or at a limit, as above). Each sentence is sent as parts (`{"t": text}` or `{"at": time, "f": "date"|"datetime"|"clock"}`) that the page joins, showing each time in its own time zone. A route is named by its opaque `route` key; the configuration's name for it (`id`, `named`) is included only with identifiers. Each loop also carries `loopArg`, `--loop` and its registered name quoted for a shell (at most 160 bytes; absent for a longer or clipped name), and its `chain` carries `standard: true` when it follows the standard route list; the page builds its commands to copy from these and adds no command per route. `enter` and `source` use the vocabulary of the planned route lists (`first`, `same_conversation`, `other_conversation`, `new_conversation`, `headless`, `command`; `loop` for the first route and `own` for the rest, until a shared standard list exists). Ages are computed against `readAt` when the report is built, so the page does not depend on the browser's clock or on being opened on the same computer. Consumers must check `schemaVersion`, tolerate added fields, and show an all-clear only when `allClear` is true. An unreadable registry is `registry.availability: unavailable`, never an empty list of loops. The schema is in v0.2.0 and may change before a release.

The report's `usagePicker` is the Usage row's line. The Usage page and each loop page's usage block read `GET /<token>/api/v1/usage`, which takes the same session check and the same refusals as the report, accepts only reads, and is worded by the same read as the report, encoded on its own: a request within two seconds of a read reuses it, and otherwise starts the same read. It returns `schemaVersion: 1`, `readOnly: true`, `readAt`, `complete`, `lede`, `period`, `total`, `mechanism`, `context`, `chat` and `loops`, each with `key`, `name`, `brief`, `did`, `window` and `days` (`day`, `lowest`, `highest`, `last`, `window`, `estimated`), all already worded. Measurement details additionally carry author-supplied opaque stream/provider/model and evidence labels from the private export, never source paths; exporters must use pseudonyms rather than real thread IDs. Each breakdown names at most 6 reasons and sums the rest, each loop lists at most 8 session resets and counts the rest, and the days are the week's; a reply is refused above 2 MiB, and the largest registry with every list at its cap measured about 0.6 MB.

## Changes from the page: `keepgoing panel`

From v0.6.0 the page is Studio, and its requests go to `api/v2`. The
reviews, guards and refusals below are the same ones; where Studio is
stricter or words a review differently, this section says so.

```sh
keepgoing panel                  # pause, stop and resume, each after a review
keepgoing panel --allow-changes  # also routes, send allowances, approvals, archive, account sign-in and quota reads
keepgoing panel --read-only      # nothing that changes a loop
```

Since v0.3.0, the panel `looptender panel` opens lets the page pause, stop and resume one loop at a time (and every loop at once, below), each after its review and confirmation. Before v0.3.0, the panel was read-only unless started with `--allow-changes`, which read to a person as being locked out of their own loops.

<a id="what-each-mode-allows"></a>

**What each mode allows**

| | By default | With `--allow-changes` |
| --- | --- | --- |
| Anyone using the window | Pause or stop loops, end away mode, record `deny` or `interrupt` for an eligible lane | The same, and raise a usage reserve |
| Only a window a person opened | Resume loops, start lanes and coordinators, change the name a coordinator is shown under, change Ask settings, record `approve`, `reply` or `queue` for an eligible lane | The same, and archive and move loops, open their sessions, go away, edit routes, send allowances and timing, approve or reject handoff and local claim requests, review imported memory and account selections, start isolated provider sign-in, read Codex subscription quota or Claude usage (provider freshness unknown), remove accounts from the catalog, and change schedules, skills and settings |

These lane actions require a review and a single-use form. Recording an
action [does not deliver it to the lane](studio-api.md#lane-events-and-actions). Other settings
require `--allow-changes`.

A window counts as a person's when the process that asked for it, and its
parents, carry no BB thread or supervisor marker. A resume is refused for a loop
its own conversation, or anything its supervisor started, asks to clear. Pause,
stop and resume each require a review. To replace a loop's private build or undo
that, run `looptender build replace` or `looptender build undo` from your own
terminal. `looptender studio stop` turns changes off, and `--read-only` opens a
page that cannot change anything.

- **`--allow-changes`** also offers the riskier changes: the [route configuration editor](#configure-routes-in-the-panel), send-allowance and timing edits, account selection review, isolated provider sign-in, subscription-quota reads and, in Studio, approving or rejecting requests and archiving a loop. These stay behind the flag because each does more than set a hold: it edits configuration, settles a request, or runs a provider's own login or quota command. A loop's own build is replaced at the command line only.
- **`--read-only`** opens a panel that cannot change anything. `keepgoing dock` is read-only for good: its token is in its address, which ends up in terminal scrollback and shared screens, and it runs with its terminal's environment, so it would act as whatever BB thread it was started in.
- **Opening it again.** A running server never changes mode while it runs:
  - Opening the panel in a stronger mode than the running one (the default against a `--read-only` panel, or `--allow-changes` against the default) stops it and starts one in that mode, never two at once. A page already open on the old one ends; the command says so.
  - The default against a panel started with `--allow-changes` opens it as it is.
  - From menu 0.4.0, every row of the macOS menu that opens Studio asks for `--allow-changes`, and the menu [asks before it replaces a weaker panel](../integrations/macos/README.md). The command itself does not ask.
  - `--read-only` against a panel that changes loops is refused and asks for `keepgoing panel stop` first: weakening is a deliberate stop. The exception is a person's `--read-only` against an idle panel an agent started: it takes that panel over (see **One caller** below) and starts a read-only panel in its place.
- **One caller.** A panel that changes loops acts as the BB thread that started it, or as a person outside BB, so it opens only for that same caller. Another conversation, or a conversation opening a person's panel, is refused and asked to stop it first. A person opening a panel an agent started takes it over instead, when that panel is idle: the panel itself checks that the process asking is a person's, as the system shows it (see the next point; the caller a client declares is not trusted), and that no change request is being answered and no provider sign-in is running. It then refuses new changes, writes `takeover.json` (when, the stopped panel's instance, start time, mode and build) in its private directory, and stops; the person's own panel starts in its place, the command says so, and a page open on the old panel ends. While an action is in flight, or when the opener is not shown to be a person's, the takeover is refused with the reason and the agent's panel keeps running. A person's panel is never taken over, by anyone. `looptender panel stop` still ends any panel, as before. A process the loop's supervisor started (a headless turn has no BB thread) counts as an agent, and the background panel keeps the supervised-loop marker, so the resume refusal below holds there too.
- **A person opens the window, as the system shows it.** The caller a client declares on the panel's socket is not trusted for what grants authority. When the panel opens a window, it asks the system for the process that connected and reads that process's environment and the environments of its parents run by the same user. A BB thread or supervisor marker anywhere in that chain makes the window an agent's. So does a process that cannot be read, unless another user's process started it: on Linux, the sshd process of an SSH session hides its environment and is started by the root sshd, so a person on SSH (`looptender panel --no-open` with a forwarded port) still opens a person's window. On a panel a person started, an agent's window can still pause and stop and, with `--allow-changes`, raise a usage reserve; it can also end away mode. In Studio it can no longer reject a handoff request or turn timing off: `looptender timing off` still works from any session. Everything else is refused with a message saying why: resume, archive and unarchive, approving or rejecting a handoff request, and with `--allow-changes` routes, send allowances, account selections, sign-in, quota and usage reads, account checks, usage-update choices, removing and reordering accounts. Quota, usage and account checks are included because they run provider requests with the credentials in the panel's environment; what the page already shows stays readable. This is cooperative evidence, not a security boundary. A process that detaches from its agent's process tree (a double fork) leaves the chain. A process started through another user's program (`sudo`, for example) ends it at that program. And when the panel opens in a browser it writes a private launch page holding the person's opening: an agent running as the same user can read that page and redeem the opening before the browser does, and gets a person's window. The opening is single-use, so the person's browser then fails to open and they must ask for a new window. Systems other than macOS and Linux cannot report the connecting process, so every window there counts as an agent's for these actions. A panel an agent started acts with that agent's own authority and opens only for that caller, except that it refuses resume, archive and unarchive for every session.
- **The footer** says which mode the page is in, for how long, and what that exposes: "Pause, stop and resume allowed for 2 h, each after a review: started at 14:02. Anyone using this window can pause, stop or resume loops, as the conversation or person that started this panel could from a terminal; a resume is refused for a loop its own conversation, or anything its supervisor started, asks to clear. …" With `--allow-changes` it names everything that adds. `keepgoing panel status` (`mode`: `read_only`, `controls` or `all`) and `looptender studio --help` say the same. With `--read-only` the page shows no controls at all.

**What was given up by making this the default, and why it is acceptable.** Read-only was the default so that changing a loop from the page was a deliberate act: the page is reached by anyone who can use your browser window, or who uses a `--no-open` address within its 30 seconds. That still holds; now pause, stop and resume are there without a flag. It is acceptable because nothing else changes:
- the page is served on 127.0.0.1 only, behind the per-run token, host, origin and fetch-metadata checks and each change's own anti-forgery value, all unchanged and tested in both modes;
- every change still goes through its review and confirmation, bound to the control record it reviewed;
- the panel's caller is still the one that started it, and a resume is still refused for the loop's own supervised conversation and anything its supervisor started, so an agent cannot use the panel to lift its own hold;
- the riskier changes still need `--allow-changes`;
- nothing is sent to a conversation or coordinator.

Anyone who can run `keepgoing panel` could already run `keepgoing panel --allow-changes`, or `keepgoing resume`, with the same authority.

**Pause all.** On the overview, while any loop can be paused, **Pause all…** reviews every registered loop at once. The review names each loop with a one-line effect ("example-api (Supervising) will be paused.", "example-site is already paused."), up to eight, then "And N more."; then the total ("Pauses 3 of 4 loops; 1 is already paused."), what pausing does, and when the review expires. It never repeats each loop's whole review. Confirming changes each loop on its own, through the same function as a single pause, and only if that loop's control record is still the one reviewed: a loop changed in between is not changed, and the rest are. The result names each loop's outcome, those not changed first, and a partial result never reads as success: "Paused 2 of 3; 1 needs a new review." When a loop's own controls cannot take the pause (a check holds them, or they or the configuration cannot be read), it is [saved outside them](configuration.md#holds-saved-outside-the-controls), and the review and the result name that loop and say why. These loops are always named, also past the first eight.

**Stop all.** Beside it, while any loop can be stopped, **Stop all…** reviews every loop the same way, with each loop's own stop options (as its own stop review would offer them) behind one line each, for example "example-api (Supervising) will be stopped; 2 of its lanes are running." It then says which stops are carried out when you confirm and which at each loop's next check, and offers **Stop the Conversations**, or, when any loop has lanes, **Stop Them and Their Lanes**, which stops the lanes of the loops that have them as each loop's own stop would and the others' conversation alone. Each loop is stopped at once only where its own review said it can be. Deleting messages queued in lanes is never offered for every loop at once: the review counts them and says to stop that loop on its own. Every reviewed stop is saved first; only then are the stops that can be carried out at once carried out, in the time left, so running out of time leaves a stop to the loop's next check and never leaves a loop unsaved. The result says which loops were stopped now and which wait for their next check ("Stopped 2 loops now; stop requested for 1, which its next check carries out."), and, for each loop stopped now with its lanes, whether every lane was reached.

**On a loop's page**, Pause, Stop and Resume appear as the loop's control flags allow: Pause when it is not paused, Stop when no stop is requested, Resume when any hold is set. Each opens a review before anything changes. The review is built from a fresh read and says only what the records support:

- **Pause:** "keepgoing sends it nothing until it is resumed. A check already running finishes. Its route, note, other holds and ownership do not change."
- **Stop:** in v0.2.0 the review offers the stop's options, one button each, in the same words as the menu's ([stop options](local-clients.md#reviewed-pause-stop-and-resume-client-review-client-apply)): **Stop the Conversation**, **Stop It and Its N Lanes** when lanes are running, and **Stop It, Its Lanes and Their N Queued Messages** when messages wait in lanes that have not started; that last one deletes those messages, whose text is not kept, and only it does, ([stopping the lanes too](operations.md#stopping-the-lanes-too)). Either is carried out when you confirm, as a check would carry it out, within the 20 seconds a change is given; what cannot be reached in that time, or a stop that meets a running check, is left to the next check, and the result says so. The v0.2.0 page acts with no BB caller. Since v0.3.0, the startup BB caller, if any, is stopped last when the stop includes it. A confirmation can only choose an option its review offered.
- **Resume:** exactly what it will do, from the same function the resume saves with: which holds it clears (paused, stop requested, waiting for you, finished, and the note left with a hold, whose text is not shown); that it removes the record of a question that was open for a person when the loop was marked finished, when there is one; and that it starts a new error episode, so the re-prompt and nudge counts start over, when the hold was raised because they were spent. It also says that resume does not turn supervision on or start a turn, the loop's current route, and what is known of the next check; if supervision is off, that resume will not turn it on. A resume's own ticket is prepared only when you confirm, so opening a review, or cancelling one, never cancels a resume another client prepared; confirming does, and the review says so.
- **A loop owned by a conversation:** when the loop's records name an owning conversation, the stop and resume reviews say so without naming it: "This loop is supervised for a conversation. Resuming here clears the holds that conversation or keepgoing set; it does not answer any question the conversation asked."
- **The record reviewed:** every fact a review states about the loop's holds and ownership comes from one read of its control record, taken under that record's lock. The confirmation is bound to that record: if it has changed by the time the save runs (a pause from a terminal, a check that held the loop), nothing is changed and the page asks you to review again. This is checked inside the control lock, for all three actions.
- **Expiry:** each review ends with when it expires: 2 minutes for pause and stop, 5 for resume.

Focus starts on Cancel, and Escape cancels. The confirm button names the action and the loop. The outcome is shown in the page and announced, and says only what the save evidence supports:

- **Saved:** "Paused: keepgoing will send nothing; a check already running finishes." "Stop requested: the next check carries it out." "Resumed: holds cleared; the next check decides what to send."
- **Saved outside the controls** (from v0.7.0): "Stop saved outside the loop's own controls, because this loop's own controls cannot be used now. Nothing starts while it is saved there. The next check carries it out." When the configuration cannot be used or names another loop, or the loop's state folder is not known, no check can end the turn, so it says instead: "A turn that is running goes on, and so do its lanes: stop them where they run, for example in BB." The review says the same before you confirm. When the turn was ended at once, the reply says that and also where the stop is saved.
- **Resumed while another loop stays held:** a resume of the loop a file names now does not end [the stop of the loop it named before](operations.md#what-a-stop-holds). The reply names that loop and gives the command that resumes it.
- **Refused:** a resume of a busy loop reads "looptender is in the middle of a check on this loop. Nothing was changed." Any other refusal gives its fixed reason, then "Nothing was changed."
- **Review again:** a loop that changed since the review, or an expired or already-used review, says to review it again.
- **Uncertain:** an unconfirmed save, or a reply that never arrived, reads "keepgoing could not confirm whether … Check its state before doing anything else." A confirmation the panel refuses (a `4xx` answer, which it gives before doing anything) reads "The panel refused this request before doing anything. Nothing was changed."

Nothing is retried by itself; a new attempt is a new review. A saved hold is not the provider acting.

**What runs.** The panel calls the same functions as `client pause|stop` and `client prepare-resume` followed by `client resume` ([registered controls](local-clients.md#registered-pause-and-stop)), in its own process. So a change takes the same locks, makes the same checks and refusals, and records the same history. The released v0.2.0 panel acts with no BB caller, including when opened from BB; it can resume a loop another conversation owns without taking over ownership.

**Caller parity (since v0.3.0):** the panel retains the exact `BB_THREAD_ID` that started the background panel, or no thread when started outside BB. Pause and stop may still place a hold on any registered loop without taking over ownership. Resume checks that retained caller before offering a review and again under the resume locks: an agent cannot resume a loop owned by another conversation; the owning conversation and a person outside BB retain the CLI behavior. The private resume ticket binds the same caller. A stop carried out immediately stops that caller last when it is included, and Stop Every Loop carries out that caller’s own loop last. Later openings of the same caller class reuse the original startup identity, even when another BB thread opens the page; they do not adopt the opener’s thread. Stop the panel and start a new process to change that identity. This is environment-based CLI parity, not human authentication. A resume of a hold looptender raised for a spent allowance starts a new error episode, as `client resume` does. The resume ticket never leaves the server. The history records each change as `panel_pause`, `panel_stop` or `panel_resume`, and the page words it "from the panel". The origin is part of the operation's value, not a separate field, because the history is decoded strictly: a binary from before such a field would refuse the whole history. **An older binary reads these values as "unavailable", and overwrites them on its next write to the history**: it saves the record back with the operation "unavailable" and without a resume's new-episode marker, so that record no longer says the change came from the panel or started an episode; its holds before and after are kept. After upgrading, restart any looptender daemon or scheduled check that still runs an older binary.

**Replacing the build that runs a loop's checks.** In v0.5.0 a person can use the old page with `--allow-changes`; from v0.6.0 only the [build CLI](operations.md#replacing-a-loops-private-build) can replace a loop's own copy of looptender, after a review and confirmation. The file must be inside the directory containing that loop's configuration, after resolving symlinks. Shared installs (`~/go/bin`, `~/.local/bin`, GOBIN, asdf, mise and package trees) are updated with the tool that installed them. A file named by another registered loop is refused, with those loops named. The selected registry and relevant default registries are all checked, with duplicate references collapsed and unreadable registries refused.

- At startup the panel opens its running executable and retains that handle, its SHA-256 and its build label. It copies only from that handle, checking the hash again. Renaming another build over the source path or re-pointing a source symlink cannot change what it installs. If opening or hashing fails, this feature is unavailable.
- Each check privately records its startup-bound executable's path, build label, size, modification time, device, inode and link count in `check-executable.json`. The process retains its executing image and SHA-256 from initialization, verifies that image and pathname before recording, and omits a mismatched record rather than labeling a newly installed file with old running code. Unchanged identity and label cause no rewrite. The offer requires the file still to match that identity. If it changed since its last check, the page says its build is unknown until another check. Dirty or unversioned builds and downgrades are refused.
- **Older builds never write this record.** An existing loop must have its file replaced by hand once with a build that records it before this feature can be used. A check on an older build does not add it.
- Symlinks, hard-linked files, files not owned by the current user, the panel's own file, shared and package-managed files, and a loop with a running daemon or service are refused. The daemon's actual lock is checked even with `--offline`, including a stopped or unresponsive daemon. Windows is refused: Studio starts there from v0.7.0, but nothing on Windows replaces a build. Replace the file by hand when no check is running.
- Build actions are neither offered nor accepted when the panel process has `BB_THREAD_ID`. The background panel retains that startup identity. Change-enabled panel openings must match its immutable startup caller class: a person-started panel refuses agent openings, and an agent-started panel refuses person openings. Missing/old opening or server authority is refused. Automatic legacy-location retirement also refuses an ambiguous or cross-class change-enabled restart. Explicitly stop the panel and start a new process from the intended caller to change that class; existing agent sessions are never promoted. Pause/stop hold authority stays broad; resume and immediate-stop ordering use the retained startup caller described above.
- From v0.6.0 no panel offers a build action, and `keepgoing dock` never did.
- The review alone names source and target paths, shortening a resolved home directory to `~`. Preparation and confirmation bind the loaded configuration to the registered loop name and canonical state directory. Confirmation rereads that binding under the locks after it waits up to **10 seconds** for a running check, holds the tick and daemon locks, and reviews again. A daemon starting during the wait refuses the change.
- The binary, configuration and state (at most 64 MiB) are backed up under the panel's private `build-replacements/<key>/upgrade-backups/<time>/`, not the loop's state directory. The replacement receipt is also private to the panel. The newest three backups plus any older backup needed by a live Undo are retained; failed swaps remove their partial backup.
- The swap creates and flushes a file relative to an opened, verified directory and renames relative to the same directory handle. It rechecks the directory and target identity first. A substituted ancestor cannot redirect the swap. Nothing is downloaded or restarted; the next scheduled check runs the replacement.
- **Undo restores only the binary.** It does not write, remove or restore controls, pause/stop, sends, goals, daemon or service records, check records, or history. Its review says “the file backed up at” the recorded time; it does not infer an old build label. It verifies the backup hash, replacement identity and current hash, and applies the same file, service, daemon and lock refusals as replacement.
- Undo is available for **seven days**. It refuses if a JSON record's format marker differs from the backup, or if formats cannot be checked. The replacement stops contributing to “checks have stopped” after seven days. Nothing rolls back automatically.
- **Manual recovery:** stop checks, the scheduler and any daemon first. Copy the current configuration and state somewhere safe. If the previous binary cannot read the current record formats, restore the binary together with compatible backed-up configuration and state. Restoring the state discards later sends accounting, goals, holds and history, so inspect and reapply needed changes before restarting. The private backup is for this explicit recovery, never automatic state rollback.
- Replacement records `panel_replace_build` in history, without a path or build label. Undo adds no history record. Older builds render unknown operations as unavailable. Build actions remain unavailable through the menu, `client review`/`apply`, and the every-loop endpoint.

**Each change request must pass every one of these checks:**

- Two `POST` requests under the session path: `api/v2/loops/<key>/prepare` returns the review, and `api/v2/loops/<key>/confirm` performs it. The page names a loop only by its key; the panel finds the registration.
- `Host` exactly `127.0.0.1:<port>`, and `Origin` exactly `http://127.0.0.1:<port>`: the only address the session cookie is sent to. `localhost` is refused for changes.
- `Sec-Fetch-Site: same-origin` with a fetch's mode and destination. A browser that sends no fetch metadata can read the page but cannot change anything.
- A body of at most 4 KiB, with its length stated (a chunked body is refused), that names one supported action (`pause`, `stop` or `resume`, and with `--allow-changes` `archive` and `unarchive`): one key, spelled exactly so (JSON field matching in Go ignores case, so this is checked by hand), once.
- Exactly one valid session cookie.
- An anti-forgery header. For prepare it carries a value derived from the session, which only `api/v2/` hands out, and only to a session. For confirm it carries the single-use value the prepare returned. That value is bound to the session, the loop and the action, is spent on its first use whatever the outcome, and expires with its review. At most 32 reviews are pending.
- For `resume`, `archive` and `unarchive`, a person's session on a panel a person started. Any other session gets `403` before a review. `api/v2/` says which a session is as `person`; the page hides those buttons when it is false, and shows a `403` on one of those actions as a plain refusal that says to open the panel from an ordinary terminal outside BB, not as "the panel did not answer". Any other refused review keeps that message and offers to review again.
- `GET` and `HEAD` still never change anything. A panel started with `--read-only` routes no write request at all, and the default panel refuses the changes that need `--allow-changes`. A `POST` it does not route gets `403`, the same answer as a change request that fails a check, so a request without a session cannot tell the modes apart.

**What this does not protect against.** Everything under [what this protects against](#access-through-keepgoing-panel) still holds, with one more consequence: *anyone who can use your browser window, or who uses a `--no-open` address within its 30 seconds, can change loops*, not only read them. Use `--read-only` when you only mean to look, `--allow-changes` only when you mean to, and `keepgoing panel stop` when you are done. A program running as you can change loops anyway, with the same commands.

## Change a send allowance

Open a panel with `looptender panel --allow-changes` outside a supervised thread. In Studio's Routes, choose the loop's send allowance, enter a positive total (for example, 500), and choose **Review allowance**. The review shows the current total, counted attempts and remaining attempts under the proposed total. **Save send allowance** changes only `loop.limits.max_sends`; it does not resume the loop, reset its count, start a provider or restart checks. If the loop is held, Resume remains a separate reviewed action.

This editor cannot remove the limit or set zero. It requires a readable existing send ledger and plain editable YAML; missing counts, aliases, anchors and changed configuration are refused. Attempts made while no allowance was configured were not counted toward this limit. The page does not interpret a missing ledger as zero.

Preparation and confirmation use the panel's existing same-origin/session/anti-forgery guards at `api/v2/routes/{prepare,confirm}`. Confirmation is single-use and binds the registration, loaded configuration, controls, send ledger and requested total. A running check or changed evidence requires another review. Publication holds the tick and control locks, rechecks the configuration and uses a same-directory temporary file. Arbitrary external configuration writers do not participate in these locks; stop such writers before editing. The immutable panel startup caller must be outside a supervised thread; agents cannot use this feature to extend their own allowance.

If a confirmation reply is lost, read the loop and inspect its configuration before making a new review. The page never retries the confirmation. Native menu/client commands do not edit the allowance directly; start the panel with `looptender panel --allow-changes`. Covered by fictional HTTP/browser fixtures; installed and native-platform acceptance remain separate.

## Timing: the switch and the reserve

A loop with a `loop.timing` section shows its **Timing** in Studio's Routes, and on the read-only Windows page (since v0.5.0): the owner's switch for this device (on, off or unreadable), the loop's own setting, its reserve, the last week's [preview](configuration.md#timing) as counts (steps up, down and back, and hours off the first route) and the five newest recorded changes of the switch and the reserve, each with from and to, the kind of caller, whether it came from the panel, and how long ago. What the numbers rest on is in their tooltips. Missing readings read "Can't tell". The view is built from the same records as `looptender timing show` and `timing preview`: the switch file, the loop's configuration, its `timing-reserve-changes.json` and its recorded readings. It runs no probe and writes nothing.

On a panel that allows changes the panel also offers **Turn timing off…** or **Turn timing on…**, and a reserve slider from 0% to 95%, starting at the loop's current reserve, with **Review reserve…**. Each opens the usual review, then a single-use confirmation, at `api/v2/routes/{prepare,confirm}`, and goes through the same review and apply steps as `looptender timing off|on` and `timing set --reserve`: the reserve edit takes the loop's check lock and ownership guards and is refused if the configuration changed since the review. Every timing change in Studio needs `--allow-changes` and a session a person opened on a panel a person started. `looptender timing off` still works from any session. Each change is recorded with the kind of caller and `panel`. Covered by fictional HTTP and page fixtures; no live loop was changed.

## Planned slices

This is the first slice. The rest is not implemented.

1. **Read-only view** (this slice): the picker, needs you, one loop through its routes with its last decision, hold, lanes and recent activity, and routes across loops. A lane's title is recorded privately for a BB thread and shown with identifiers (see above).
2. **Controls**: pause, resume and stop from a loop's page are built ([above](#changes-from-the-page-keepgoing-panel)), through the existing registered commands' own functions. Pause all and stop all are built (below). Still planned: other picker commands. The page will not get its own control logic.
3. **Configuration**, starting with a loop's routes: their order, switching one off or on, and whether the loop follows a shared standard list or has its own; later limits, the usage-switch threshold and which reports are sent. It will be a front end to the existing guided commands (`fallbacks add|move|remove|handoff`, with their `--dry-run --json` previews, confirmation, ownership and transfer guards and comment-preserving edits), never its own logic or its own file writes. The route rows already carry a position and an opaque route key for this. Credentials and logins will never be shown or edited.
4. **Actions on many lanes at once** from the routes view, such as moving every lane on one route to another or changing their effort level. This depends on two things looptender does not have: lanes as first-class records (today it knows a loop's lanes only as counts and hashes, and never changes them), and a group (a coordinator and its lanes) so one action can apply to all members.

A macOS menu-bar preview now opens the panel and lists a row per loop with its state in the page's words, and pauses, stops and resumes a loop after a native confirmation that shows the page's own review; see [its README](../integrations/macos/README.md). It also offers Pause All Loops… and Stop All Loops…, each after one review of every loop. Still planned: commands in it such as new loop, a tray item on other platforms, installation and start at login, and answering permission prompts.

**Remote access** (reading and steering loops from a phone or another computer) is planned and not available. The slice is built so it can be added without a rewrite: all data comes through the one versioned endpoint, the access check is a replaceable layer separate from the network checks, the layout works at phone width, and nothing in the page assumes it runs on the same computer. Remote access will need real authentication of a person or device, transport encryption, and an explicit opt-in before it listens beyond loopback. No control will be exposed remotely before that authentication exists. Do not expose this slice through a tunnel, a reverse proxy or a port forward: the per-run token is not designed for that.

## Verification

`go test ./cmd/looptender -run Dock` covers: the listener's address; refusal of a missing or wrong token, a foreign or rebound host, a foreign origin, cross-site requests and every write method; the report built from a fixture loop in each state, including three loops on their second route (the first route's reset ahead, passed with no return tried, and not reported) and a route whose tool, provider and account group are the same word; a table from each record to the exact phrase shown; that "nothing needs you" requires every loop to have been read; that a read is not tied to a request and an incomplete read is not reused; that only a loop that is on, unheld and recently checked on a route counts as in use; each route a loop left attributed to its own record, with the time of its own hop (a retarget alone, a sign-in failure then a usage limit, a usage limit with a reset then a sign-in failure, a retarget newer than the handoff, pruned history), and no promised return after a command moved the loop; the existing shared-limit note matched on configured probe context; the reset in those notes taken from the limit, else from the usage reading, and "no reset time was reported" only when neither has one; that a test is overdue only where the scheduler would run one (not with scheduled tests off, read through the real reader, and not once the day's tests are used up); a reset more than a year away said as such; that each of five wordings the review named fails a test if reintroduced (a sign-in failure worded as a limit, "this result since" without a matching previous check, lanes from a stale listing, overdue with tests off, and a network wait over a stale check); time, ordinal and route-name rules; withheld identifiers, notes, hostname, lane keys and paths; unchanged registry, configuration and state directories after reads; caps on notes, lanes, history entries and routes, each applied after sorting by importance and counted; the 128-loop maximal registry under 6 MiB, also with four-byte names; and exit on interrupt. All of it uses fictional loops and local files.

`go test ./cmd/looptender -run 'TestVersion|TestBundled|TestClientReports|TestClientFlag'` covers the Versions view and the clients' reports:

- each label against a reference, as exact words, including a dev build against a release and the newest release across labels;
- the plugin and menu comparison, including one newer than this build expects;
- the review's case of dev builds everywhere with an old client report: the old report is not the reference, no dev row is advised, and nothing is advised toward an older build;
- the picker's line, as exact words: all on one build, older releases, builds that cannot be ordered, and places that cannot be compared, never an all-clear while one cannot be compared;
- reports over seven days old;
- one report per client name with no path, refused values, the hour without rewriting, `0600` (not checked on Windows, where Go reports other bits), a damaged or older file replaced, and no directory created;
- `status`, `client status` and `panel list` with `--client` answering exactly as without it, and `pause --client` refused;
- a daemon or service difference under "Worth knowing", never a need;
- the view built only when asked for;
- the daemon's label kept out of status JSON;
- the bundled plugin and menu versions equal to their sources.

The plugin's `client-flag.test.ts` and the menu's `ClientTests` cover each client's flag, the fallback for an older CLI, and that a timeout, another exit code or a failed second call is not taken for a refusal.

The page itself was checked in Chromium against those fixtures (script and results are not committed):

| Check | Result |
| --- | --- |
| Keyboard only: every link and button is a tab stop, in order, with a visible focus ring; nothing focused sits under the top bar, forwards or backwards | Checked at 1280 and 390 px on the overview, a loop, a loop on its second route, and Routes |
| Focus, scroll position and selected text survive a re-read, including focus on the third of several identical links; the skip link keeps the view | Checked |
| "N at a limit or not ready, listed first" opens Routes at the first such route and focuses it | Checked |
| No configuration name for a route in the page or its data by default; route elements carry only the opaque key | Checked on every view |
| Announcements: one polite live region, which changes only when what needs you changes, when reads start failing and if they are still failing after two minutes; the read time is not announced | Checked through the accessibility markup. Real screen-reader speech (VoiceOver) not checked |
| Identifiers: none in the page with the toggle off; hidden at once when turned off while reads fail | Checked |
| Contrast of every text element, light and dark | Checked: lowest 4.8:1 light, 7.05:1 dark |
| Width: no sideways scroll at 320, 390, 768, 1280, 1920 and 2560 px, also with 120-character unbroken names | Checked |
| No loops; a hundred loops; a loop with every optional field missing; unparseable dates; a reply without a refresh interval | Checked by altering the reply in the browser: no error, no malformed text |
| Text size: follows the browser's root size (200%), no sideways scroll | Checked |
| Reduced motion: nothing moves except **Read now**'s icon, which turns slowly while a read runs; colour changes stay | Checked |
| Forced colours: status dots, the current row, pressed header toggles and the badge of the route in use remain visible | Checked |
| The picker in a 600 px tall window: needs-you line, Routes row and the current loop visible; scroll kept across a re-read | Checked |
| Pause updates: no read while paused | Checked |
| A hidden tab makes no request over four refresh intervals and reads once when shown; a read that is accepted and never answered fails after its timeout, shows the failed-read notice, and the next read recovers | Checked headless in Chromium against fixture loops, with `document.hidden` set by script; the same check against the previous page found requests from the hidden tab and a read stuck for good |
| Safari and Firefox; touch hardware; a tab hidden by the browser itself | Not checked |

An independent review of an earlier commit of the read-only page ran its request suite against a 238-entry tree that stayed byte-identical, and the project coordinator served it read-only against two live loops with their files unchanged. Not verified for this page's newer parts: a loop under live supervision, a responsive looptender scheduler's next-check time, and the command executing on Windows (the tests are compiled and vetted there, not run).

To see the page with fictional loops, build the fixture registry into an empty private directory outside any checkout and serve it:

```sh
KEEPGOING_DOCK_SCRATCH=/private/example-scratch go test ./cmd/looptender -run TestDockScratchForScreenshots -count=1
keepgoing dock --directory /private/example-scratch/registry
```

## Accounts

Unreadiness, sign-in, and mode limits appear before click on `#/accounts`:
Accounts clarity cleanup (v0.4.0) shows a pre-click mode bar (`Full mode`,
`Controls mode`, `Read-only mode`, or `Read-only dock`), replaces non-full-mode
dead-end sign-in buttons with management-mode guidance and copyable terminal restart commands, renders mode/device-appropriate sign-in actions independently alongside
retained active, ended, or rejected historical quota without discarding cached
readings or provenance, folds top help and manual CLI footnotes into disclosures, keeps
secondary card identity/model/another-account forms inside nested card details,
and states platform sign-in limits when Full mode lacks connect support on the
host device. No live login flow, backend capability, or native app behavior is
changed by this presentation slice.

**Accounts layout ([#587](https://github.com/looptender/looptender/pull/587),
in v0.4.0).** When selected-account records are
available, Accounts adds a five-category evidence summary, provider/review/saved-
limit filters and **Detailed / Compact** cards. The summary separates saved
readings, provider-freshness-unknown readings, saved limits, ended/missing quota
and context review. These are display categories from supplied evidence, not
verified account capacity or a new provenance consumer. In particular, a local
retrieval/age label does not prove provider measurement freshness. Context review
withholds prior quota; ended windows show current capacity as unknown and keep
historical detail folded. Missing or incompletely read catalogs stay unavailable,
not zero selected accounts. These choices change presentation, not route binding,
polling grants or permission to refresh a provider. Home's saved-account read
also adds no provider refresh; existing authorized collection remains separate.

**Compact cards and the step that clears a card (v0.4.0).** Compact is now
the default density: each card shows its label, provider and plan, the sign-in
line, the saved quota windows (used, remaining, reset) or why quota is unknown
with its age, and one action. The selection kind, the plan's own evidence, the
status's explanation, the route reading and the usage-update state are in the
card's body; the evidence summary is shown in **Detailed**. A card whose
context does not match says which step clears it, as a badge in words: an
unbound selection (status `needs_review`) offers **Review selection…**; a check
recorded in another environment, with the binding holding here, offers **Check
again** (also for Antigravity, where it asks no CLI and records the binding);
quota saved before the selection's latest revision offers **Refresh quota…**;
a selection whose executable, working directory or account directory no
longer exists (after a CLI upgrade, say) refuses both a check and a review, so
its card says **Update needed** and names `looptender accounts update`. A
context mismatch is checked only when the person clicks **Check again**;
opening Accounts never checks it by itself, as before. A compact card keeps a
usage-update state that may need the person (fetch failed, scheduler not
running, paused after a selection change) on the card itself.
Without changes allowed, the card names the `looptender accounts check` or
`looptender accounts usage` command instead. The line that reports check
progress keeps its place whether or not checks run.

The persistent Accounts view (v0.3.0; refined in v0.4.0) is backed by a private selected-context catalog. Refresh reads retained evidence only. Setup/status are explicit CLI operations; sign-in stays with the official provider tool. Names are owner labels, and login, plan, model and route-use evidence remain distinct. Each card says its source and age once when login and plan come from the same check, and says why a value is missing when nothing is wrong (a plan has not been read, the catalog records no model, no route names the entry yet) in neutral text; "Needs you" stays for no login, a failed check and a changed context. One footnote at the end names the check command, `looptender accounts check --id CONNECTION_ID --json`. Under the count, **Add an account** is a closed disclosure (open when there are no accounts) with three cases, each with its `looptender accounts add` command to copy: another subscription of a provider you use (sign in with the provider's tool in a new folder, then `--selection explicit_directory --account-dir FOLDER`), a provider that manages its own login (Grok Build, BB), and an API key, which gets its own entry and is never taken. After the three cases it says once: "This names the account. It does not put it in any loop. To use it, add it to a loop's order." With no accounts the page says, in three sentences, what an account, a route and a loop's order are. The **Routes** view offers the [standard route editor](#configure-routes-in-the-panel), with a concise command-reference link. Each card lists the routes that use it, the loops on each and each route's own reading, with "… allowance was out when read … · resets …" in the summary when any route's reading had a window used up that has not ended (naming the route when there are several), else "Not out when read …". Routes without an explicit catalog binding appear separately under **Routes with unknown accounts**, with each route's own recorded reading. Only registered selections count as selected accounts in the page and sidebar. Configuration contexts, providers, models and groups do not establish distinct subscriptions or match routes to selected accounts; no inferred account match or extra-account naming command is offered for these routes. A loop's page shows a bound route as "on *Label* · assigned by you · identity not verified" and an unbound one as "Not assigned to an account." See [Accounts](accounts.md) for commands, caller/privacy boundaries and unverified live acceptance.

## Configure routes in the panel

From v0.6.0 this is Studio's [Routes](studio-api.md#routes), one change
per review. The old page's own editor, described from **Choose Read current
configuration** on, is in v0.5.0 and earlier: Studio has no batch of several
changes, no Undo and no enrolling of several loops in one review
([jobs with no replacement](design/own-interface.md#jobs-with-no-replacement)).

The Routes editor (v0.3.0) edits the standard preferred-route list.
Open a panel **outside BB** with `looptender panel --allow-changes`. If an
existing panel is read-only or was started by a BB thread, stop it with
`looptender panel stop` outside BB, then open a new panel there with changes
allowed. Reopening a window keeps the running panel's original caller.
`looptender dock` remains read-only. This is the existing environment-based
caller rule, not a new human-authentication mechanism.

Choose **Read current configuration**, then add a route using an existing
Claude Code or Codex catalog selection. The provider comes from that selection.
A catalog association is your statement; it does not verify the account used
by a live thread, model access or available quota. Conversation routes require
an externally managed selection and keep the conversation's existing login.
CLI routes use an inherited or existing-directory selection; executable and
working-directory settings still come from each loop. No credentials are
copied or accounts created.

Enter a supported model and optional effort, or explicitly request **Load models
reported by BB**. That button runs the existing bounded, read-only structured
`bb provider models` listing. Nothing loads automatically, no model is called,
and the listing does not establish an account's access. When unavailable, enter
names from the provider's supported settings. A listed model offers only the
effort levels present in that response; an omitted effort keeps the provider's
default. This form does not set an effort for a headless Codex route; add the route with
`looptender routes add --effort` instead.

Choose whether the route continues a BB conversation, may start a new one at
handoff, or runs a CLI. A new conversation requires explicit route permission;
each loop must already allow it, and existing creation caps, spacing and holds
still apply. Choose which recorded limit the route shares, or supply a new
label after checking the relationship yourself. Labels do not establish
independent subscriptions or quota. Route identifiers are generated internally.

Every add, move, on/off or removal has a review showing the resulting order,
affected following loops, skipped routes and recorded-health warnings. Save
uses the same validated in-process route writer as the CLI, with its private
file rules, locks and history. Reviews expire after two minutes and are single
use, session-bound and tied to the list, account selection and affected loop
configuration. A concurrent change requires a new review. A lost save response
has an unknown outcome; it is never retried automatically. Read the configuration
before preparing another change.

Adding to the standard list does not enroll other loops. Select up to 64 eligible loops per review
under **Loops following this order**, review, then save that separate change.
Each loop keeps its existing handoff setting, holds, budgets, ownership and
conversation-creation opt-in. Each save uses the existing follow-standard
writer and its own lock. This is **not an atomic batch**: a refusal stops the
remaining saves; the result distinguishes changed, refused and unattempted
loops. Earlier successful saves remain. Loops that cannot follow now say why.
A BB-started panel offers no standard-list editor, even if its caller owns a
loop. Loop-specific custom-list editing remains a CLI capability.

The command reference remains in [preferred routes](routes.md).

### Selected-context subscription quota

Accounts cards keep Codex subscription quota separate from configured route
observations and token totals. Page refresh reads the private cache only. A
panel started with `--allow-changes` offers **Refresh subscription quota…**
inside an expanded Codex card. Review and confirm the selected context before
it contacts that CLI. The review is session-bound, expires after two minutes
and is single use. No route, login, model request or loop control is changed.
The same operation is available as `looptender accounts usage --id ACCOUNT_ID`.

Successful readings show their source, original read time, primary/secondary
window percentages and any reported durations/resets. A failed refresh leaves
the earlier reading visible with its original age and a separate failure time;
unknown or absent windows are unavailable, never zero. See the [quota contract
and recovery limits](accounts.md#read-selected-context-subscription-quota).

The macOS menu preserves the complete validated panel-authority disclosure in
its controls confirmation, including combined route-editing and subscription
quota capabilities. It refuses empty, control-containing or over-1024-byte
disclosures instead of truncating authority text. Compact menu metadata keeps
its separate 180-character limit.

### Review an unchanged selection

When a Claude Code or Codex selection needs context review, an expanded Accounts card offers
**Review selection for this panel…** only when changes are allowed. It shows
its existing label, provider, executable, working directory and authentication
selection; these fields are fixed. Confirmation creates a revision bound to
this panel's startup environment, retains startup caller provenance and clears
prior login/plan observations. Earlier quota is invalidated. Authentication may
differ from a terminal; identity is not verified. No provider call, login,
default change, route or loop-control write is part of this action. Quota read
remains a separate review afterward; the review's result offers **Refresh
quota now…** as that next step. From menu 0.4.0, **Manage Account in Studio…** opens that account in Studio with changes allowed (`panel --allow-changes --studio --account ID`). Opening it starts no sign-in.

From v0.6.0 the session- and origin-protected `api/v2/accounts/prepare`
and `/confirm` take this as the fixed `review_selection` action. The bounded single-use ticket
binds the exact catalog revision, startup context/caller and canonical native
path identities. Confirm revalidates under the catalog writer lock and refuses
concurrent checks, drift, expiry and replay. Read-only panels cannot route the
write. Unknown replies never trigger an automatic replay or quota refresh.

### Saved account quota summaries

Accounts now shows compact named quota windows and an expanded saved-evidence
summary shared with the native menu's additive `panel list.accountQuotas`
projection. Codex buckets remain separate; windows show percent used and
remaining, independent resets, source and read age. Credits and individual
limits retain their own units, not invented currency or percentages. Unknown,
partial, ended and failed-refresh states remain visible. Claude saved usage
shows retrieval time and provider freshness unknown: the inspected experimental
reply may be cached or seeded. It never becomes a fresh observation by being
retrieved again. Dated route observations stay separate.
Neither polling surface refreshes a provider by default; in v0.4.0, it can
service explicitly enabled [automatic usage](accounts.md#automatic-selected-context-usage)
from a separately owned background worker; report collection never waits for
provider IO. Explicit review can refresh Codex
or retrieve Claude usage on Darwin arm64, subject to exact native-image and
isolation admission. The additive server `accountQuotaProviders` allowlist names
the enabled providers; when absent, the legacy `accountQuota` capability enables
Codex only. Read-only panels and unsupported platforms offer no provider action. See [source, cache and capability limits](accounts.md#read-selected-context-subscription-quota).

Saved account cards and quota detail use a bounded companion snapshot in
v0.4.0. The main read carries only account availability/count and a
snapshot reference; Accounts loads the matching saved cards without a provider
query or additional polling timer. A first load and a failure are said
explicitly and do not block other pages; a periodic read keeps the previous
cards in place while the next snapshot loads. Earlier-context replies are discarded. The existing main
8 MiB hard ceiling and 6 MiB maximal-fixture guard are unchanged; the companion
and native projections each have a 1 MiB cap. See the
[saved-account read contract](accounts.md#read-selected-context-subscription-quota).

## Page details added after the first panel review

- A loop that status calls `disabled` is "Off" on the page, whatever else is recorded (a finished task, a stop): one word per state, the one `status` uses.
- A long limit wait is shown with the loop's state, not only in the diagnostics, with what `status` says about it: when the reset falls after the loop's deadline, that the loop will be held by the deadline before the wait can end, and for a held loop that the wait is from before the hold. A wait still in effect is tagged "In effect", not "Reached".
- When `status` warns about the standing wake policy (a hand-edited prompt, one not recorded as following updates, or commands that run another program), the loop's page says so, without a path. A loop checked by ticks (by `status`'s rule, `schedule.checkedBy`) says its checks come from a scheduler that is not recorded; the Next check sentence makes that claim only then, so it never contradicts the Checked line.
- The provider line reads "Configured provider: X · model Y" or "model not configured", the same words as the route row. A reached no-progress limit beside a clear flag says the loop is held and the flag is not judged.
- A hold's note hides absolute and home paths (`/`, `~/`, `~name` for another user's home, `C:\` or `C:/`, and a leading `\`), including a path with spaces when each word after the first starts with a capital letter, a digit or a bracket (`C:\Program Files (x86)\App\x.exe`, `/home/u/My Documents/x`); a path with a lower-case word in it (`C:\Documents and Settings\x`) is hidden only up to that word, because hiding more would hide ordinary prose. It also hides a path with `%2F` or `%5C` in it, a relative path that contains `..` or starts with `Users`, `home` or `root` with `/` or `\` between its parts, a `\\server\share` path, web addresses, a user name and password before a host, email addresses, IDs, IPv4 and IPv6 addresses and long codes; another relative path such as `docs/plan.md` or `docs\plan.md` is shown. The page's copy says exactly that.
- The failure banner ("This page could not show the reply it was sent") ends with the next render that works, and at phone widths the page leaves room for it.
- The page's state word is the one `status` prints (`control.File.Summary`: superseded, disabled, stop requested, paused, awaiting user, completed, enabled, in that order), for every combination of the control flags: a loop that is completed and paused is "Paused", and a superseded loop is "Superseded". A disabled loop that also holds a question reads "Off" and is not listed under "Needs you", as `status` calls it disabled; so is a superseded loop ("Superseded"). A loop that is paused and also awaiting a person reads "Paused · also waiting for you" with the reason beside it, stays under "Needs you" and sorts with the loops that need one: the person is still being waited for, so the needs-you counts in the page, `panel list --json` and the menu are what they were for every combination of the control flags (an enabled loop that is not stopped or completed and has a person asked for). One combination keeps the panel's earlier reading: an enabled loop that is completed with an awaiting flag left on (status says "awaiting user") reads "Finished" and asks nothing of the person, because completing clears the flag.
- Every loop page, and the loop's row in the Overview, says how the loop is checked, whatever its holds, as information and never a need: by its looptender daemon, by its daemon run as a service, by ticks from a scheduler not on record, by nothing because its daemon stopped when the loop's owner changed (`stopped`, with a `supervisor_gone` notice), by nothing because its service was refused for good and stopped (`service_stopped`, with the reason and what to do, and a `supervisor_gone` notice), by nothing on record ("Not checked yet" while no check is recorded and the unsupervised alarm has not fired), or unknown (the loop could not be read, its scheduler was not asked, or it did not answer). "Ticks" is decided by the rule `status` uses (`schedule.checkedBy`): no daemon answers, a cadence is known (three or more recorded gaps) and the last check is within the longer of 15 minutes and three times the usual interval; one tick by hand, or a scheduler that stopped, reads "nothing". Each tick runs the build at the path that scheduler calls, and a hold does not stop them; they only observe.
- Additive keys on each loop in `api/v1/dock`: `checkedBy` (`kind`, `text`: how it is checked), `wakePolicy` (a warning about the standing wake policy, absent when there is none), `limitWait.afterDeadline` and `limitWait.note` (the reset falls after the deadline; a held loop's wait predates the hold), and `alsoWaiting` (why a paused loop still waits for a person). An older page ignores them, and the page shows nothing for a server that sends none.
- A paused loop that is still waiting for a person reads as one that needs a person wherever the page and the menu draw state: the picker dot and the loop page's pill use the attention tone, the menu row uses the needs-you symbol, and a failed lane on it is not listed again under "Worth knowing" (it is under "Needs you" already).

### Read device activity in Overview

In local Studio, the last line of Overview counts what this device did in
the last seven days. It loads after the page, and while Overview stays open
it is read again at most every ten minutes. You can leave identifiers hidden
and changes off. The line is absent when there is nothing to count or the
read fails. Studio keeps the counts out of browser storage. Remote Studio
and routine snapshots omit them. In v0.6.0 the counts sit under **Device
activity** and load only when you choose **Read activity**.

The [device report](studio-api.md#device-activity) covers the previous six
UTC dates and today up to the time shown. It counts checks that sent
nothing (**quiet checks**), wakes withheld, messages sent and session resets.
Withheld wakes already count among quiet checks. These totals do not
measure token use, cost or subscription savings. For provider readings,
see **Account usage**.

The **i** gives the dates and how many registered loops contributed. Paused, inactive and archived
loops remain eligible while registered. A readable empty history counts
as zero activity. Studio skips loops it cannot verify and histories it
cannot read. If no loop contributes, there is no line.

Even a counted loop can have gaps. Studio marks affected totals with
“+”, which means at least (v0.6.0 writes “At least” or “0 recorded”). A daily summary can fill gaps in checks and
sends without restoring missing resets, so the reset count can still be
a lower bound.

### Check one loop's diagnostics outside classic

From v0.6.0, in local Studio, open **Settings → Identifiers** and turn on
**Show identifiers in this tab**. Expand **Affected API endpoints** to see
[which requests support identifiers](studio-api.md#settings-and-notices).
Schedules can show work folders and prompt file paths, Routes can request
route and account IDs and Approvals can include handoff details. Away can show file
names and, for a person who can start Away, question text. If you can edit
routes, Studio requests route and account IDs even when the switch is off.
If browser storage is unavailable, the switch can read **Unconfirmed**.
Check your browser’s storage settings, then choose **Withhold identifiers**
and verify that the label changes to **Withheld**.

In **Overview** select a loop, or in
**Work** select its coordinator. Under **Activity and saved PR**, choose
**Read diagnostics**. This also works with changes off.

The drawer shows checks that sent nothing, wakes withheld and messages
sent over seven UTC dates. Withheld wakes already count toward checks
that sent nothing. The drawer also shows the latest available context
reading and a [saved PR summary](#saved-pr-observations).
**Refresh diagnostics** reads the local records again. **Hide** clears
the report. Changing loops or withholding identifiers clears it too.
Studio keeps the report out of browser storage. The identifier choice
lasts for the local session in that tab. Remote Studio omits this read.

**Activity breakdown (from v0.6.0).** Expand this section under **Activity** to see
why wakes were withheld and which types of messages were sent. Opening it
makes no further request. The rows come with the selected loop’s local
report and stay out of routine snapshots, remote Studio and browser storage.

Each group adds up to its total. Studio names up to six reasons for
withholding wakes and groups the rest, including unrecognized reasons,
under **Other reasons**. Queued and retried re-prompts count only under
**Retries**. A send does not tell you whether a turn finished.

Read “At least” on a total and its rows as a lower bound, even without
a history warning. A warning alone can appear when daily summaries
cover the missing checks. Only positive counts have rows. If both totals
are zero or activity is unavailable, the drawer omits the breakdown.
Older versions can show positive totals without rows.

**Daily context readings (from v0.6.0).** With identifiers shown,
**Read diagnostics** also shows daily readings already recorded on
this device for the selected loop’s current BB target. Showing identifiers
alone does not fetch the report. The rows stay out of routine
snapshots, remote Studio and browser storage.

Look for one row per recorded UTC date, oldest first, from six days ago
through today. Studio skips dates without readings. When the columns
do not fit, Studio labels each count under its date.
The latest reading can predate those seven dates. Each row gives the date
and the lowest, highest and last token counts in context. The window
size in tokens comes from the last reading. If the window shrank,
the high can exceed that last window. A day is marked estimated if BB
estimated any reading that day, even if it reported the last one.
These readings show how full the context window was. Adding them up
cannot tell you how many tokens the loop consumed or saved.

**Accounts** shows account usage. To check one loop from the command line,
use that loop's configuration file.

```sh
looptender status -c example.yaml --json
```

Look for `savings.withheldWakes.total` and `savings.sends.total` over the
[reported period](operations.md#savings-figures). Check `availability` and
`text` alongside each total. A missing total does not mean zero. When
`savings.history.partial` is true, a daily rollup may still cover some
counts. Treat a count described as “at least” as a lower bound.
`contextWindow` gives the latest available context reading. These figures
do not measure subscription savings. Keep the full report private.

### Usage measurement exports

The Usage page separates measured provider-counter trends, observed identity-based
avoided actions and estimated differences against controlled baselines. See the
[measurement contract](design/usage-measurement.md) for the bounded private export
format, comparison requirements and unavailable states. Reading the Panel never
collects new provider usage. Subscription-quota savings remain unknown.

With `loop.usage_collection: true`, this page instead reads the private automatic
BB Codex record and labels source, configured primary-thread scope, freshness,
last read outcome and bounded coverage. Imported exports stay intact. Empty or
unsupported sources do not become zero usage, and no baseline estimate is created.

From v0.6.0, `looptender status -c example.yaml` prints the
[same lines](operations.md#savings-figures) for one loop. Studio does not show
them.

### Explicit automatic account usage

Accounts offers **Poll usage…** and **Pause usage updates…** in a panel
with changes allowed. Confirmation authorizes only the reviewed selection;
subsequent model-free reads need no confirmation. A running macOS menu or non-offline panel/
dock process owns a separate worker, elected across processes by a catalog lock.
It polls independently of page reads and tab visibility; collection never waits
for provider IO. The native menu owns one stdin-leased foreground child after an eligible
saved read, so Dock-only usage continues with the panel stopped. App exit/crash,
sleep and Low Power Mode cancel that child; revocation stops selected reads. Panel idle shutdown still stops its worker and is not extended
by usage polling. Status distinguishes enabled, backoff, paused scheduler,
changed-selection (with why the default cannot take over yet) and stopped-after-failed-reads
states (the menu shows the last as a failed fetch). "Updates off" is kept for an off a
person chose; a card that is not running for another reason says what is missing, and a
provider with no usage reader (Grok Build, BB, other) says so and offers no switch. An eligible Codex, Claude Code, or Antigravity account is read by default, about every 15 minutes (about every 5 while a running loop uses it), with the card saying so ("Updates on by default · not started yet" until a worker has run) or saying why not ([usage kept current by default](accounts.md#usage-kept-current-by-default)); **Pause usage updates…** then turns that account off for good. No persistent service is installed
or started either way. The already-running menu owns only its authorized foreground child. See [the complete cadence, lifecycle and evidence
contract](accounts.md#automatic-selected-context-usage).


<a id="saved-pr-observations-unreleased-source"></a>

## Saved PR observations

In v0.5.0.

On the read-only Windows page, a selected loop's “Checks and diagnostics” includes an explicit
[read of saved PR evidence](pr-delivery.md#explicit-selected-loop-panel-read-unreleased).
Identifiers must be shown, and only the read button calls its local endpoint.
The ordinary aggregate does not read delivery caches. Hiding identifiers or
leaving the loop clears the ephemeral display; history remains separate from
run evidence. This is diagnostic-only and works without change permissions.
Older endpoint versions show unsupported. Source fixtures do not establish
installed/live or rendered browser acceptance.

Studio's [Read diagnostics](#check-one-loops-diagnostics-outside-classic)
shows saved checks, the review decision and unresolved threads. It works
even without a repository link. The link itself opens GitHub. To check
the local capture from the command line, use the same loop's configuration.

```sh
looptender runs -c example.yaml --delivery --json
```

Read `loops[0].currentDelivery`. A fresh capture with a matching local
binding appears under `latest`. Older evidence can appear under
`historical`. A loop with no saved record reports `not_recorded`.
Keep the output private. It can identify the repository and PR. The
[capture](pr-delivery.md#reservation-publication-and-cached-status) belongs
to the loop and cannot establish the current remote state or authorize a merge.
