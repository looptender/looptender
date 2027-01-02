# Telegram remote channel

Design specification and delivery plan, 2026-11-20. This document specifies how a person reaches a device's loops through a personal Telegram bot—starting with redacted alerts and safe remote controls, and optionally extending to threaded chat steering as a lightweight mobile interface.

**Current status:** **TG1** (`internal/telegram` plus `loop.report.format: telegram` in `internal/report`, `internal/config`, and `schema/looptender.schema.json`), **TG2** (`looptender telegram setup|status|test|disconnect`), **TG3** (`looptender telegram poll` outbound `getUpdates` long polling for `/status`, `Pause`, and `Stop` with persisted offsets, staleness cutoffs, and `telegram_pause`/`telegram_stop` incident attribution), and **TG4** (two-step ticketed `Prepare resume` / `Confirm resume` bound to `client prepare-resume` / `client resume` single-use tickets with `telegram_resume` attribution, plus `looptender telegram topics` and automatic per-loop private-chat topic creation with single-DM fallback) are implemented since v0.3.0 and verified with offline HTTP stand-ins and unit tests. Opt-in `doctor --telegram` checks the saved pairing and the token file's form locally without a network request, and says what Telegram answered to the last sends; it does not test delivery. [When notices cannot be sent](#when-notices-cannot-be-sent), `status`, `doctor`, `away status`, Studio and the menu say so (from v0.6.0). Opt-in terminal QR rendering (`telegram setup --qr`) is verified with an independent offline decoder. `looptender telegram service install|status|uninstall` keeps the poller running as a service, and `doctor` says whether a poller runs for a loop that reports to Telegram. **TG5** (opt-in `chat` steering and unified `onboard`) is **planned, not built**, and nothing here has been verified against the live Telegram Bot API.

## Where the architectural line sits

The boundary is **who owns the device**, not macOS versus cloud:

- **Inside the boundary (any device the person owns and signed into):** a laptop, an always-on desktop or Mac mini, a home Linux machine, or a personal cloud virtual machine the person rents and controls. looptender runs on that device as its own [command center](command-center.md), driving the native agent CLIs (`claude`, `codex`, `cursor`, `bb`) and `gh` using the logins the person already created there. Telegram is only a **remote panel** reaching that device over outbound HTTPS.
- **Outside the boundary (a multi-tenant hosted supervisor):** a service operated by someone else that holds users' provider subscription logins or runs shared agent containers on their behalf. As decided in [where the supervisor runs](command-center.md#a-hosted-supervisor), looptender never collects, copies, or intermediates provider credentials.

A person who wants 24/7 Telegram responsiveness while their laptop sleeps can run looptender on an always-on home machine or their own small virtual machine; the device model stays identical.

## Why Telegram (and why not WhatsApp in core)

Telegram fits looptender's outbound-only, local-first model:

- **No inbound port or tunnel:** `getUpdates` long polling works behind NAT and firewalls over outbound HTTPS, with no webhook server, DNS, or TLS certificate to operate.
- **Free, official personal bots:** A person creates a private bot with `@BotFather` in under a minute with no business verification or per-message fees.
- **Private-chat topics (Bot API 9.3/9.4, 2026) and direct topic links (Bot API 10.4, 2026-11-09):** A bot can create forum topics directly inside a 1-on-1 private chat (`createForumTopic`) and link to them (`https://t.me/<bot_username>/<message_thread_id>`), giving each loop its own thread without requiring a separate supergroup.
- **Native controls and streaming:** Inline buttons support `Pause`, `Stop`, and ticketed `Resume`; Bot API 10.1–10.3 rich message drafts (`sendRichMessageDraft` with `can_stop`) support streamed summaries with a stop button if opt-in chat mode is added later. (Bot API 10.4 HTML widgets were restricted for general bots on 2026-11-13 and are deliberately excluded.)

WhatsApp is out of scope for core looptender: the official WhatsApp Cloud API requires Meta Business onboarding, a public HTTPS webhook endpoint, and pre-approved templates outside a 24-hour customer window; unofficial WhatsApp Web bridges depend on reverse-engineered protocols and violate platform terms, conflicting with looptender's safeguard rules. Users who want WhatsApp can run an external bridge behind [Standard Webhooks](configuration.md#report-yield-daemon).

## Modes and privacy boundaries

Telegram Bot API traffic is encrypted in transit to Telegram (TLS), **not end-to-end encrypted**: Telegram's infrastructure can read message bodies and callback payloads. Because of that, the channel separates two explicit modes:

| Mode | Default | What crosses Telegram | What can it do on the device? |
| --- | --- | --- | --- |
| **`alerts`** | Yes | Redacted event summaries only (loop name, event type, recorded cause, route label, time, device label defaulting to `"the computer running Looptender"`, hold/limit counts, and the event's report sentence, which can include a hold's note or reason, the text of a local error and, on completion, the loop's token total and runner-reported cost). A `/status` card also sends a project's name (the repository folder's name, redacted like loop names) when live loops in different projects share a loop name, and the first characters of a loop's registration id when live loops in one project share a name; every button already carries that id. Local filesystem paths in that sentence, the route label and the hold reason are masked before sending: the home directory, thread storage, configuration and other absolute, home, Windows, UNC and file-URL paths become `[path]`, keeping a file's base name when it sits at least two directories deep and ends in a short extension of letters or digits (`[path]/looptender.yaml`). Masking reads only the shape of the text, so an unusual path written in a note may still pass. Never prompts, transcripts, diffs, unmasked file paths, hostnames (unless explicitly set with `--device-label`), or credentials. | Receive alerts; `/status` read-only view; `Pause` and `Stop` holds; `Resume` only through a short-lived single-use ticket bound to the exact hold (`client prepare-resume` / `client resume`). |
| **`chat`** | No (explicit opt-in) | Everything in `alerts`, plus human steering messages sent in a loop's topic and bounded, opt-in summaries of the agent's latest completed turn. Setup states plainly that Telegram servers see this text. | Everything in `alerts`, plus forwarding a human reply in a topic as the next prompt to a held (`await-user`) or idle loop, and starting a new bounded loop for an explicitly allowlisted repository. |

Rules that hold in **both** modes:

- **Structured signals only for supervision.** Neither mode parses Telegram prose or agent output to decide holds, handoffs, retries, or completion. Human messages in `chat` mode are explicit person-initiated actions, never automated supervision logic.
- **Never loosen agent permissions.** Telegram cannot change an agent's sandbox mode, approval policy, or extra CLI arguments, and cannot enroll accounts or modify logins.
- **Local stop always wins.** A local `stop` or `pause` takes precedence; Telegram cannot bypass an active stop or override a refusal/restriction hold without the normal explicit `resume` ticket bound to current evidence.
- **Mandatory bounds for remote starts.** Any loop created from Telegram must carry explicit bounds (`max_sends`, `no_progress_timeout`, or `deadline`) and target only a repository the person pre-registered on that device.
- **Confirming a start is allowed by the rules, and not built.** From 2027-01-02 the project's rules allow one tap in the paired chat, where the person turned that on, to confirm the start review of a goal a person saved into a [folder they chose](design/goal-inbox.md): the standard preset only, a button that carries only a single-use id, and a tap that shows possession of the paired account, not presence. The bounds rule above holds for it: the coordinator launch that review belongs to gives every loop at most 120 wakes and a deadline seven days after the review, and only a project the person enabled on that device can be named. No Telegram message or button starts a loop in any build so far, and what may start the new loop's supervisor after a tap is [not decided](design/goal-start-and-return.md#the-reach-rule-what-starts-the-new-loops-supervisor).

## User setup and onboarding

### Option A — Local zero-infrastructure pairing (implemented in TG2; live verification open)

No third-party setup service is involved; only the person and their device ever hold the bot token:

1. Create a bot via `@BotFather` (`/newbot`), choose a name and username, and copy the token.
2. Run `looptender telegram setup` with the token supplied through its configured environment variable or standard input (`--token-stdin`). Standard input is not a hidden-input prompt. Setup writes the token with `0600` permissions to private state outside the repository. Use the default `alerts` mode; although setup can record `--mode chat --accept-non-e2e`, chat steering remains planned in TG5. Pass `--device-label` if you want a custom label on Telegram alerts instead of the non-identifying `"the computer running Looptender"` default (the OS hostname is never sent automatically); setup says so before it prints the pairing link when no label is given.
3. looptender validates the token with `getMe`, attempts to register the slash menu with `setMyCommands`, and prints a one-time deep link. Add `--qr` to also render that same link locally as a terminal QR (no bot token or additional requests):
   ```text
   https://t.me/example_looptender_bot?start=pair_<nonce>
   ```
   QR output is opt-in and requires ANSI black/white colors plus Unicode half-block characters. Keep the entire code visible without line wrapping; use the printed text link if colors, font or terminal width make scanning unreliable. Encoding failure also leaves the text link available. The QR has the same nonce, authority and expiry as the link; it grants no separate pairing permission. Offline decoding does not establish phone scanning or live Telegram acceptance.
4. The person opens the link in Telegram and taps **Start**. Telegram sends `/start pair_<nonce>` to the bot; looptender reads it via `getUpdates`, verifies the nonce and expiry, rejects non-private chats or bot senders, and persists `pairing.json` locked strictly to that `allowed_user_id` and `allowed_chat_id`.
5. If `getMe` reports `has_topics_enabled: true`, looptender creates one private-chat topic per registered loop (`createForumTopic`) and stores the mapping in private state. Otherwise it uses the single private DM cleanly.

### Pairing, alerts and incoming replies are separate

A successful pairing or received test alert does **not** start the incoming
poller. With the poller off, outgoing alerts can still arrive, but `/status`,
`/help` and phone buttons receive no response. The default `alerts` mode permits
these commands when polling runs; changing to `chat` does not solve missing
replies, and free-form chat steering is not implemented.

After pairing, run `looptender telegram status` locally. Since v0.4.0,
its human-readable output distinguishes an absent poller, an unreadable poll
lock (unknown), and a held lock. A held lock is local activity evidence only:
it does not verify Telegram connectivity, successful replies or service-manager
health. JSON pairing status retains its existing fields and does not report
poller health; it gains `notices` only when notices cannot be sent. `telegram service status` separately reports service-file
presence and the poll lock; an installed file is not proof of a healthy service.

For incoming replies, **the person** runs one of these from their own terminal:

- `looptender telegram poll` for foreground polling.
- `looptender telegram service install` for background polling on macOS
  (launchd per-user background domain) or Linux (systemd user unit).

Use `looptender telegram service status` to inspect background setup. For
custom storage, pass the same `--dir` used for pairing, and pass `--registry`
to poll/service commands for a custom loop registry. Polling and service
installation refuse BB-thread and supervised-session origins. Do not strip
origin markers to bypass these checks.

Keep the device awake and connected, then send a **fresh** `/status` in the
paired private chat. `/help` lists supported commands. Slash-menu registration
during setup is best effort, so a missing menu does not establish failed pairing.
Old queued messages may be rejected as stale. Linux logout persistence requires
lingering; no service can answer while its device is asleep or offline.
Background installation, restart recovery and real phone control acceptance
need separate live verification.

Ongoing alerts also require the loop's `loop.report.format: telegram`
configuration; pairing alone does not change any loop. The standalone
looptender CLI owns this channel; BB is not required to use it.

### The status card on a phone

The card keeps its buttons few and short, so it does not fill the screen:

- **One loop.** The card shows that loop's buttons: **Pause** and
  **Resume…** on one row, **Stop** alone on the next, then **Refresh**. A button
  appears only when its action applies. The labels carry no loop name. When
  there is no **Resume…**, the card says why in fixed words: the loop is
  archived, another loop has taken over its work, its supervision is turned
  off, it is not held, or its status could not be read. A picked card then
  points to **All loops**, and a card in a loop's topic to `/status` in the
  main chat.
- **Several loops.** In the main chat `/status` always answers with the list
  when more than one loop is registered, even when only one could be read in
  time. The card is a numbered list with one button per loop that has an
  action, or that has none because it was superseded or turned off. A button
  is labelled with the loop's number and a shortened name, at most three to a
  row. Tapping one changes the same card to that loop's buttons, with
  **All loops** to go back. Picking is navigation only: the loop's buttons are
  the same Pause, Stop and Resume… controls as before, with the same digest,
  ticket and age checks. A pick is refused unless it comes from a status card
  this bot sent in the main paired chat for this pairing; in a loop's topic the
  card already shows one loop. When live loops in different projects share a
  name, their rows and their picked cards add the project, as away mode names
  it; when live loops in one project share a name, they add the first
  characters of each loop's registration id, enough to tell them apart (the
  buttons already carry the full id). Archived loops and names held by one
  live loop add nothing. A pick names one registration, never a
  name, and a registration the registry lists twice is refused.
- **Order.** Loops waiting for a person come first (held by await-user, or
  with a coordinator start whose outcome is unclear), then the other live
  loops, then archived ones; within each group they are in loop ID order. The
  order is set from each loop's saved control and archive records before the
  limit of 16 is applied, so an archived loop takes no place from a live one.
  If those records cannot all be looked at within 150 ms, the rest count as
  live. A loop whose checks are overdue is marked in its row and is not moved up.
- **Archived loops.** Their row and card say `archived` in place of the hold's
  state, still list the holds, and leave out how fresh the checks are.
  **Pause** and **Resume…** are not offered, since an archived loop is already
  held or turned off and cannot be resumed. **Stop** stays until the loop is stopped: a saved
  stop is still carried out on an archived loop by a daemon that has not exited
  yet or by a scheduler's `tick`
  ([archiving](operations.md#archiving-a-loop)), and ends the agent's running
  turn.
- **Names.** Rows and cards name a loop by its loop ID, as alerts do
  ([naming](project-work.md)), not by its shown name.
- **One live card.** When `/status` (or `/loops`) sends a new card, the poller
  removes the buttons from the card it sent before in that chat or topic and
  leaves its text. If Telegram does not confirm that edit, nothing is retried:
  the old buttons still expire by age and every tap is checked again. A poller
  restart forgets the last card, so after a restart an older card may keep
  its buttons until they expire; every tap on them is still checked.
- **No reply keyboard.** Buttons are always attached to a message; the poller
  never sets a keyboard that replaces the phone's own.
- **Plain text.** A message from the paired user that is not a command, or an
  unknown command, gets one fixed reply pointing to `/help`, at most once a
  minute, so a long paste split over several messages gets one reply. The
  message text is not read or kept. Messages from anyone else stay ignored.

`/help` lists one short line per command.

### Refresh an existing status card

Send `/status` once, then tap **Refresh** on its reply to update that same
message. Repeating `/status` creates another card and takes the buttons off
the previous one. Alerts remain separate messages; there is no timer or
automatic refresh. The incoming poller must be running on an awake, connected
device.

Both the initial card and Refresh use local evidence without challenging the
loop daemon or calling a provider. The existing poll `--offline` flag remains
accepted for compatibility; status cards always skip daemon challenges.
Local disk warnings can include filesystem
measurements. The card shows its update time, per-loop freshness and coverage:
at most 16 registrations are examined, in the order above, with unavailable,
not-examined and length-omitted counts. This is not a complete inventory when
coverage is limited, and does not certify daemon or provider connectivity.
Collection and scope revalidation have a cooperative 500 ms budget; an expired
budget refuses publication. Edits and acknowledgements have separate short
budgets within a three-second attempt. Filesystem stalls are not hard-deadline
cancellable.

The main paired private chat shows this device's configured registry. A mapped
private topic selects its exact registered loop. Unknown or ambiguous topics
are refused; a failed scoped send is never redirected into the main chat.
Refresh requires the original card's matching button and paired identity. It
cannot turn an alert or help message into a status card. Inline, business, guest
and ephemeral message contexts are unsupported.

An old card can refresh read-only status. Its control buttons expire using the
**original message time**, even after edits; send a fresh `/status` for fresh
controls. Existing hold, digest, ticket and confirmation rules still apply.
If a card was deleted, cannot be edited, or no longer matches its loop/topic,
send `/status` for a new card. An unconfirmed edit may already have happened;
there is no automatic retry or replacement message. A later explicit tap can
try again, subject to bounded in-memory pacing. This does not add chat steering,
conversation history or provider-approval access.

### Unified onboarding direction (`looptender onboard`, planned with TG5)

To make "install, connect GitHub and AI accounts, connect Telegram, and get going" one guided sequence on a person's own device without violating credential rules:

1. **Auto-detect** installed CLIs (`claude`, `codex`, `cursor`, `bb`, `gh`) and existing logins using the existing read-only status checks (`doctor` / `accounts`).
2. **1-click native handoffs** for missing sign-ins (`gh auth login` device flow; native provider login handoff already modeled in `panel_account_connect.go`). looptender never reads, copies, or stores provider credentials.
3. **Propose default preferred routes** from the detected accounts and select allowed local repositories with default bounds.
4. **Pair Telegram** via Option A above and optionally install/start the background service (`launchd` / `systemd`).

### Option B — Telegram Managed Bots (undecided)

Bot API 9.6 (2026-04-03) introduced Managed Bots (`can_manage_bots`, `KeyboardButtonRequestManagedBot`, `getManagedBotToken`), which allows a project-operated manager bot to create a user's bot in one confirmation tap without visiting `@BotFather`.

This is **not chosen** for initial delivery because it requires a hosted helper and leaves the manager bot with `getManagedBotToken` / `replaceManagedBotToken` capability on the child bot—placing the project operator inside the user's trust boundary. If reconsidered later, it must remain an explicitly disclosed optional alternative beside Option A, never a requirement.

## Keeping the poller running

Resume, Pause, Stop and `/status` from the phone need `looptender telegram poll` running on the computer; alerts do not. `looptender telegram service install` keeps it running, and only a person runs it: it refuses inside a BB thread or a session looptender supervises, and nothing installs it for them.

- macOS: a launchd job, `dev.looptender.telegram-poll`, in the login domain (`launchctl bootstrap gui/<uid>`), the one loop services use. Its property list stays in `~/Library/LaunchAgents`, launchd restarts the poller when it exits, and launchd loads it again at the next login.
  - **What stops it.** It ends when you log out, or if the login session is lost, and starts again when you log in at the Mac's own screen. After a restart nothing polls until that login. Install refuses, and changes nothing, when you are not logged in there (for example over SSH only).
  - **An install from an earlier version** used the background domain (`user/<uid>`, `LimitLoadToSessionType Background`) so that a lost login session would not end it. On the one Mac checked, on 2026-12-23, that service was not loaded after a restart although its property list was in place. `telegram service status`, `telegram status` and `doctor` say when the service is installed but not loaded, or is still the earlier kind, and give the one `telegram service install` command that fixes it, with the flags the service already had. Install first removes a copy loaded in the background domain and checks that it is gone; if it is not, nothing is written or started, so two copies never run.
  - **Not verified:** a restart with the new property list has not been run on a real Mac. Loop services, which load the same way, did come back in the restart above.
- Linux: a systemd user unit, `looptender-telegram-poll.service`, enabled and started; without lingering (`loginctl enable-linger`) it stops at logout, and install says so.
- `telegram service status` says whether it is installed and whether a poller runs (any poller holding the poll lock, from the service or a terminal); `telegram service uninstall` removes it and leaves the pairing and the token; `--dry-run` shows what install or uninstall would write and run.
- `doctor` adds `telegram.poller` for a loop whose `loop.report.format` is `telegram`, and `doctor --telegram` always: a warning with the command to run when no poller runs. `telegram status` says it too.
- **Which build answers.** A held poll lock proves only that some poller runs. On start, the poller writes `poller-build.json` (0600) in the Telegram folder with its process id, version and executable digest, and removes it on exit. `telegram status`, `telegram service status`, `doctor` and `away status` say the poller runs on the installed build only when that process is alive and its digest matches the installed executable's. Anything else reads as "a different or unknown build", never as answering: a poller that recorded nothing (one started by a build before this one), a record whose process has gone, a poller from another build (older or newer), or an installed executable that cannot be read. Each comes with the one command that restarts it. For the macOS job that is `launchctl kickstart -k gui/$(id -u)/dev.looptender.telegram-poll`, which relaunches it from its own property list with its own flags; only when that file runs a different executable is it `looptender telegram service uninstall && looptender telegram service install` with the file's own `--dir` and `--registry` (install replaces a service file it wrote itself for the same `--dir` and `--registry`; it refuses, changes nothing and says why when the file is anything else or has other settings). A service from an earlier version in the background domain gets `looptender telegram service install` with the same flags instead. For the Linux unit it is `systemctl --user restart looptender-telegram-poll.service`. A poller in a terminal is stopped there and started again, and the advice says to stop it there first. In `away status --json`, `telegramPoller` is `running`, `different_or_unknown`, `not_running` or `unknown`, and `telegramPollerRestart` carries the command.
- **Install after a stop.** On macOS, `telegram service install` stops any job still loaded under its label before starting it from the new file, and launchd finishes stopping a job in the background, as it does after `uninstall`. So a start that fails is tried again, up to five times one second apart. If it still fails, install removes the service file it wrote (only if the file still holds exactly what it wrote), even when that file replaced an earlier one, so it either succeeds or leaves nothing, then says that no Telegram poller is running now and gives the command that brings it back. If that removal fails, the command is `looptender telegram service uninstall && looptender telegram service install` with the same flags.

While the computer sleeps nothing polls. A `/status` that arrives more than 10 minutes after it was sent gets "That message was too old to act on … Send /status again."; a button on a message older than that answers "Expired".

## Away mode

[Away mode](away-mode.md) uses the pairing as its first channel, whether or not
any loop reports to Telegram: the start notice, the digests, the return notice
on `back`, the notices that push at once, and a coordinator's
[urgent question](away-mode.md#an-urgent-question) line. Each carries only the level, the
end, counts and the pairing's device label, never a project, loop name, away id
or anything of a refusal's content. A notice Telegram accepts counts as told,
so a device with no BB push can start away mode without the Touch ID or
password check. With a poller running, the paired user may also
[start, extend, lower and end](away-mode.md#from-telegram) away mode with
`/afk` and `/back`: Quiet or Routine only, for the phone scope saved at the
device, for 12 hours or, with a length such as `/afk --24h`, up to 24. While away,
a BB permission prompt in scope arrives as one message the paired user can
[allow, deny or leave waiting](away-mode.md#permission-prompts-from-the-phone);
the poller handles those taps. Without a poller, nothing answers them, and
`afk` and `away status` say that Telegram is outgoing only.

## When notices cannot be sent

A broken pairing or token is shown where you already look, not only in one
loop's delivery history (from v0.6.0). Looptender decides from the state of the
two saved files, the HTTP status and the Bot API's error code, never from a
description text.

| State (`notices.state`) | Found by | What to do |
|---|---|---|
| `pairing_missing`, `pairing_unreadable` | a token is saved, but `pairing.json` is gone or cannot be read | `looptender telegram setup`, or `telegram disconnect` if you no longer want notices |
| `token_missing`, `token_unreadable`, `token_malformed` | the device is paired, but the saved token is gone, cannot be read or is not a bot token | `looptender telegram setup` |
| `token_not_private` | others can read `token.env`, or this user does not own it | `chmod 600` on the file |
| `token_refused` | the Bot API answered with code 401 or 404 | `looptender telegram setup` with the current token |
| `chat_refused` | the Bot API answered 403, or 400 outside a topic, to a message for the paired chat | start or unblock the bot, then `looptender telegram test` |
| `unreachable` | no connection, no usable answer, or a server error | check the network; the pairing needs no change |
| `unknown` | the record of the last answers cannot be read | `looptender telegram test` |

- **Where.** `looptender status`, `telegram status`, `away status`, `afk`, the
  away summary and a `telegram.notices` finding in `doctor` have a line with
  the fix. Studio's Overview shows it in the notice about this computer, and
  the menu among its notices. Studio's Settings shows it under Notification
  choices, and lists the Telegram channel as off while notices cannot be sent.
- **An outage is not a broken pairing.** `unreachable` says that the pairing
  and token were not refused. `doctor` gives it as a warning, and Studio and
  the menu show it only once it has lasted 10 minutes. An answer without a Bot
  API error code, such as a proxy's 403, counts as unreachable.
- **What is kept.** `notice-faults.json` (0600, in the Telegram folder) holds
  the kind of failure, its times and its codes: no token, chat, name or text.
  It exists only while something is wrong. The next message Telegram accepts
  clears it, and so does `telegram setup` or `disconnect`. A refusal from
  before the token file was last written is ignored.
- **A token in the environment** is judged apart from the saved one, since only
  the process that has it knows it. When it was refused, the text says so.
  `telegram test` with an accepted token clears it. An outage is different: it
  is about the connection and not the token, so the next answer to the saved
  token also ends one that a process with another token recorded. If you keep
  the token only in a supervisor's environment, the saved token still reads as
  missing, and the text says that the sending process may have it.
- **Never set up** is not a fault and shows nothing, unless a loop reports to
  Telegram and its last notice was refused or found no pairing: then `status`,
  Studio and the menu name that loop.
- **Nothing is repaired for you.** Looptender does not pair again, change the
  token or a setting, or send a notice again because of this. While the saved
  pairing or token cannot be used, away notices are counted as not confirmed
  without using the absence's limit, and waiting permission prompts are shown
  as not sent to your phone.

## The token

`telegram setup` never reads a token typed at a terminal, where it would be shown: with standard input on a terminal it refuses and prints a command that reads the token silently and pipes it in. The token file (`token.env`, 0600) is checked at every read: one that group or others can read or write, or that this user does not own, is not used until fixed. On Windows that check is [not made](windows.md#checks-that-are-not-made-on-windows): the token is as private as the folder it is in. `telegram status` and `doctor --telegram` say when `LOOPTENDER_TELEGRAM_BOT_TOKEN` is set and overrides the file.

## Resume from the phone

- `/status` offers **Resume…** only for a held loop that a resume would start again: not for one superseded, disabled or archived, whose card says so instead. It also surfaces redacted flags for observed (`sessionpipe`) targets, active usage-limit waits, explicit waits, overdue checks, and low disk space.
- The review lists each hold it would clear and who set it, in fixed words: a person, the loop's own agent, another BB thread, a local client (the menu, the panel or Telegram), a check by the supervisor, or someone the records do not show (from the incident history). It never carries the hold's note: the note is free text and the Bot API is not end-to-end encrypted; when there is one, the review says to see it on the computer.
- The review's button reads **Confirm resume NAME**, with the loop's name shortened to 16 characters. A loop that was stopped or marked finished takes a second tap instead: the review's **Start again…** button only asks, and a separate message, "This loop was stopped. Start it again?" (or "marked finished"), carries the confirmation on its **Yes, start NAME again** button. The restart confirmation record is written atomically (`0600`) with the ticket's expiry and cleared automatically when expired, superseded, or consumed. An await-user or a pause alone is resumed with one **Confirm resume NAME**.
- When the resume gives the loop [a fresh no-progress limit](operations.md#a-persons-resume-renews-the-no-progress-limit), the review (or the start-again question) says so with the limit's length, and so does the reply after it. Other loop-wide limits stay as they were.
- When a forum topic reply fails with HTTP 400 (for example if the topic was deleted or topics were disabled), the poller falls back to sending the reply to the paired private DM so the response is not dropped.

## What Resume from Telegram proves, and what it does not

Any program running as the computer's owner can already resume a loop (`looptender resume`, or `client prepare-resume` and `client resume` with the environment markers removed: `BB_THREAD_ID` and `LOOPTENDER_SUPERVISED_LOOP` are cooperative markers, not credentials), and can read the bot token in `token.env` and so speak as the bot, including sending a message whose buttons the owner then taps. Resume from Telegram proves two things: the loop's state has not changed since the review (the single-use ticket's binding), and the tap came from the paired Telegram user in the paired chat. It does not prove that no program on the computer helped. Closing that needs an action a person attests to through the operating system (for example a keychain item that requires user presence) or through BB; nothing here does that.

## Threat model and security invariants

| Threat | Mitigation |
| --- | --- |
| **Bot token leaked in error logs or delivery history** | Telegram puts the bot token in the request URL path (`/bot<token>/<method>`). `internal/telegram.Client` strips and replaces all `net/http` and `url.Error` details so the token can never appear in returned errors, logs, or `deliveries.json`. The token is never stored inside `pairing.json`. |
| **Token redirected to a third-party host** | `Client` enforces `https://` (allowing `http://` only for loopback in offline tests) and disables HTTP redirects (`http.ErrUseLastResponse`). |
| **Stranger messaging the bot** | Every inbound update and callback query must match both `allowed_user_id` and `allowed_chat_id` recorded during one-time nonce pairing, and `from.is_bot` must be false. All other updates are silently ignored and never acknowledged with loop details. |
| **Stale button tap after laptop sleep or restart** | `last_update_offset` is persisted atomically before acting; updates older than a bounded staleness window are discarded. `Resume` callbacks carry a short-lived, single-use ticket bound to the exact hold/state snapshot (`client prepare-resume` / `client resume`), so a replayed or delayed tap cannot resume a loop whose state changed. |
| **Lost or compromised phone** | In `alerts` mode, a finder can at most view redacted summaries, pause, stop, or consume a fresh single-use resume ticket. Revoking is one local command (`looptender telegram disconnect`) or `/revoke` in `@BotFather`. |
| **Prompt injection from external repos into chat** | Supervision decisions never read message or transcript text. In `chat` mode, only messages from `allowed_user_id` are accepted; agent turn summaries are bounded plain text, never executed as commands. |
| **Oversized or malformed API responses** | Responses are read through `io.LimitReader` (1 MiB cap) and decoded strictly; transport failures return sanitized errors. |

## Phased delivery plan

Each phase requires offline fixture tests before merge; live Telegram checks are tracked separately and never assumed from fixtures.

- **TG1 — Internal Telegram client, pairing primitives, redacted event formatter, and report format** *(implemented and verified against offline HTTP stand-ins; live Telegram check open)*. Pure Go stdlib Bot API client (`GetMe`, `SendMessage`, `GetUpdates`, `AnswerCallbackQuery`, `SetMyCommands`, `CreateForumTopic`), strict token redaction and redirect refusal, one-time pairing nonce/matcher and atomic `0600` pairing/token state store, redacted event formatter, and outbound `loop.report.format: telegram` in `internal/report` with `deliveries.json` recording.
- **TG2 — Guided local pairing (`looptender telegram setup|status|test|disconnect`)** *(implemented and verified against offline HTTP stand-ins; opt-in terminal QR independently decoded offline; phone scanning and live Telegram check open; local opt-in `doctor --telegram` diagnostics implemented)*. Token prompt into a `0600` secret file, `getMe` check, `setMyCommands`, deep-link `?start=pair_<nonce>` pairing, strict `user_id`/`chat_id` lock, and redacted `status`/`test`/`disconnect`.
- **TG3 — Outbound polling runner: `/status`, `Pause`, and `Stop`** *(implemented via `looptender telegram poll` and verified against offline HTTP stand-ins; a poller under a real launchd or systemd service and the live Telegram check are open)*. Long-poll `getUpdates` under a single-instance lock with atomic offset persistence before acting, staleness cutoffs, read-only `/status` across registered loops, and restrictive `Pause`/`Stop` inline buttons bound to a 64-bit control-digest prefix and routed strictly through `client pause` / `client stop` with `telegram_pause`/`telegram_stop` incident attribution.
- **TG4 — Ticketed `Resume` and private-chat topics per loop** *(implemented and verified against offline HTTP stand-ins; live Telegram check open)*. Bind two-step `Prepare resume` / `Confirm resume` inline buttons to `client prepare-resume` / `client resume` single-use tickets (lossless 47-byte base64url callback payload) with `telegram_resume` incident attribution; map registered loops to private-chat forum topics (`createForumTopic`, `looptender telegram topics [--sync]`, and topic-scoped `/status`) when `has_topics_enabled` is true, with clean fallback to single DM.
- **TG5 — Opt-in `chat` mode and unified `onboard` flow**. Explicit opt-in chat steering in a loop's topic (`await-user` replies, bounded turn summaries), `/new <repo> <goal>` restricted to allowlisted repositories with mandatory bounds and fixed local permission posture, and unified `looptender onboard` connecting detected AI CLIs, GitHub (`gh`), preferred routes, Telegram, and background service.

`telegram topics --sync` requires the poller to be stopped and excludes other topic synchronizations, so saving topic mappings cannot overwrite the poller’s update offset. Read-only `telegram topics` remains available while polling.

### Local diagnostic check

`looptender doctor --telegram --offline` checks the saved pairing, and that the saved token is private and has a bot token's form, without contacting Telegram or showing the token. It adds `telegram.notices` when Telegram refused or could not be reached at the last sends. `--telegram-dir` selects a non-default pairing directory. Missing or invalid local evidence is reported without exposing bot/chat identities; delivery and polling remain unverified. See [local diagnostics](diagnostics.md#local-telegram-setup).

## Terminal QR implementation and offline evidence

`cmd/looptender/telegram_qr.go` renders only the validated pairing deep link, in
memory, with a four-module white quiet zone and explicit black/white ANSI colors.
It has no client, token, storage or control access. The existing text link is
printed before the optional QR, and setup keeps its existing polling and expiry
logic. This does not wire a background service or implement chat steering.

Encoding uses pinned [go-qr v2.7.0](https://github.com/piglig/go-qr/releases/tag/v2.7.0)
(MIT), a pure Go encoder with no external runtime dependencies. This avoids
maintaining QR error correction and mask selection here, at the cost of adding
a runtime module; only terminal glyph rendering is project code. Its license
is reproduced in `THIRD_PARTY_NOTICES`. Tests alone use
[gozxing v0.1.1](https://github.com/makiuchi-d/gozxing/tree/v0.1.1) (Apache-2.0)
as an independent decoder; its `x/xerrors` dependency is also test-only and neither
is linked into the executable. Tests reconstruct pixels from the actual output
glyphs, recover the exact fictional pairing URL, and check default plain output,
QR failure fallback, help/flag handling, token exclusion and unchanged setup
request sequence. These fixtures do not establish scanning from a real terminal
with a phone or live Telegram pairing.
