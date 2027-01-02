# Studio API, version 2

The local API that Looptender Studio, the MCP server and, later,
Studio's remote path all use. Bodies are JSON and described by
[studio-api.schema.json](studio-api.schema.json) (JSON Schema 2020-12). No
surface gets a resource, field or word the others cannot get. The core
produces every label and value; surfaces lay them out.

Status: version 2, schema 2. Served by the panel process (`looptender panel`,
or `looptender studio` from v0.6.0) on `127.0.0.1` only. The older
`api/v1/*` endpoints are gone from the panel from v0.6.0; `dock` still
serves its read-only ones on Windows. `panel list --json` is unchanged.

## Where it is served

Everything sits under the panel's session path, `/s/<segment>/`, which only a
browser session opened through `looptender panel` can reach:

| Path | What |
| --- | --- |
| `/s/<segment>/api/v2/` | `Info` |
| `/s/<segment>/api/v2/snapshot` | `Snapshot` |
| `/s/<segment>/api/v2/activity` | [Device activity](#device-activity) in local Studio |
| `/s/<segment>/api/v2/limits/plan` | what each coordinator does when a limit hits ([below](#when-a-limit-hits)) |
| `/s/<segment>/api/v2/limits/setup` | the lists, accounts and models for changing fallbacks, for a person's local session ([below](#setting-fallbacks)) |
| `/s/<segment>/api/v2/limits/prepare`, `/confirm` | `POST`: review a whole list of fallbacks for one or more coordinators, then save it once |
| `/s/<segment>/api/v2/limits/check/prepare`, `/confirm` | `POST`: say how many small real requests checking the steps sends, then send them once |
| `/s/<segment>/api/v2/events` | server-sent events (below) |
| `/s/<segment>/api/v2/loops/<key>/prepare` | `POST`: prepare a loop change (`pause`, `stop`, `resume`, `archive`/`ignore`, `unarchive`/`unignore`, `follow_standard`, `own`, `move`, `open_pause`, `open_session`, `open_hand_back`), or a bulk change on `<key> = all` (`pause`, `stop`); returns a review |
| `/s/<segment>/api/v2/loops/<key>/confirm` | `POST`: carry out a reviewed loop or bulk (`all`) change, once |
| `/s/<segment>/api/v2/accounts/prepare` | `POST`: prepare an Accounts routing, personal reserve, quota refresh, usage-update toggle (`pause_usage_updates`, `keep_usage_updated`), re-authentication, new-account sign-in (`connect_another_account`), or catalog removal (`remove`) action, returns a review |
| `/s/<segment>/api/v2/accounts/confirm` | `POST`: carry out a reviewed Accounts action, once |
| `/s/<segment>/api/v2/accounts/refresh` | `POST`: one-click read-only quota refresh for one account (strictly local person-only) |
| `/s/<segment>/api/v2/accounts/check` | `POST`: one-click sign-in check for one account: runs the provider's own status command and records which login answered (strictly local person-only) |
| `/s/<segment>/api/v2/accounts/reauth/status` | `POST`: inspect an owned local re-authentication attempt started by `reauth` |
| `/s/<segment>/api/v2/accounts/reauth/cancel` | `POST`: cancel an owned local re-authentication attempt started by `reauth` |
| `/s/<segment>/api/v2/accounts/connect/status` | `POST`: inspect an owned local new-account sign-in attempt started by `connect_another_account` |
| `/s/<segment>/api/v2/accounts/connect/cancel` | `POST`: cancel an owned local new-account sign-in attempt started by `connect_another_account` |
| `/s/<segment>/api/v2/memory/…` | read-only memory documents ([below](#memory-read-only)) |
| `/s/<segment>/api/v2/work/<key>/diagnostics?identifiers=1` | selected loop’s [local diagnostics](#loop-diagnostics) on request |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>` | one Looptender lane, read-only ([below](#work-read-only)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/report` | the lane's own `report.md`, on request |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/diff` | bounded read-only lane diff, file list, cached PR status, and lane quota/reserve header ([below](#work-read-only)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/events` | paginated canonical per-lane event log and pending requests (`?after=<seq>&limit=<n>`) ([below](#lane-events-and-actions)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/events/stream` | server-sent event stream of new canonical lane events ([below](#lane-events-and-actions)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/prepare` | `POST`: prepare a reviewed lane action (`approve`, `deny`, `reply`, `queue`, or `interrupt`), returns a preview ([below](#lane-events-and-actions)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/confirm` | `POST`: carry out a reviewed lane action, once ([below](#lane-events-and-actions)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/checkpoint/prepare` | `POST`: prepare a turn-boundary checkpoint & handoff preview ([below](#turn-boundary-checkpoint--handoff)) |
| `/s/<segment>/api/v2/work/<key>/lanes/<lane>/checkpoint/confirm` | `POST`: record the checkpoint artifact and perform the bounded handoff, once ([below](#turn-boundary-checkpoint--handoff)) |
| `/s/<segment>/api/v2/work/new/options?parent=<key>` | `GET`: the coordinator's own repositories with their local branches, for the New lane pickers ([below](#starting-a-lane-from-work)) |
| `/s/<segment>/api/v2/work/new/prepare` | `POST`: prepare a bounded native lane launch, returns a review ([below](#starting-a-lane-from-work)) |
| `/s/<segment>/api/v2/work/new/confirm` | `POST`: carry out a reviewed lane launch, once |
| `/s/<segment>/api/v2/work/new/coordinator/options` | `GET`: projects, routes, accounts, peers, report default and today's launches, for starting a coordinator ([below](#starting-a-coordinator-from-work)) |
| `/s/<segment>/api/v2/work/new/coordinator/prepare` | `POST`: prepare a coordinator launch, returns a review with its first message |
| `/s/<segment>/api/v2/work/new/coordinator/confirm` | `POST`: carry out a reviewed coordinator launch, once |
| `/s/<segment>/api/v2/work/new/coordinator/names[?archived=1]` | `GET`: coordinators whose shown name would change under the naming rule ([below](#tidying-coordinator-names)) |
| `/s/<segment>/api/v2/work/new/coordinator/names/rename` | `POST`: show one coordinator under its proposed name |
| `/s/<segment>/api/v2/work/new/coordinator/names/undo` | `POST`: put back the name a rename replaced |
| `/s/<segment>/api/v2/skills` | read-only installed skills inventory ([below](#skills-read-only)) |
| `/s/<segment>/api/v2/skills/{read,prepare,confirm}` | [Personal skill documents](#personal-skill-documents), local POST only |
| `/s/<segment>/api/v2/schedules` | owned schedules with computed next runs, last run, caps and hold status ([below](#schedules)) |
| `/s/<segment>/api/v2/schedules/prepare` | `POST`: prepare enabling or disabling an existing owned schedule, returns a review ([below](#schedules)) |
| `/s/<segment>/api/v2/schedules/confirm` | `POST`: carry out a reviewed schedule enable or disable, once ([below](#schedules)) |
| `/s/<segment>/api/v2/schedules/add/options` | `GET`: routes, folders, limits and the executor's state, for adding a schedule ([below](#adding-a-schedule)) |
| `/s/<segment>/api/v2/schedules/add/prepare` | `POST`: prepare a new agent schedule, returns an exact review and saves nothing |
| `/s/<segment>/api/v2/schedules/add/confirm` | `POST`: save a reviewed schedule, disabled, once |
| `/s/<segment>/api/v2/memory-imports/prepare` | `POST`: prepare accepting or rejecting an imported memory proposal, accepting the rest of a run, or asking a loop for a context import; returns a review ([below](#imported-memory)) |
| `/s/<segment>/api/v2/memory-imports/confirm` | `POST`: carry out a reviewed import action, once |
| `/s/<segment>/api/v2/settings` | `GET`: host load/disk notice summary, notification choices and configured outbound channels, and per-session identifiers metadata ([below](#settings-and-notices)) |
| `/s/<segment>/api/v2/settings/prepare` | `POST`: prepare a local person-only notification preference change (`set_notification_kind`, `set_browser_notifications`, `set_quiet_notifications`) or a change to the menu's Start at login setting (`set_menu_start_at_login`, `answer_menu_start_at_login_not_now`), returns a review |
| `/s/<segment>/api/v2/settings/confirm` | `POST`: carry out a reviewed settings change, once |
| `/s/<segment>/api/v2/approvals` | `GET`: pending handoff approvals and local-claim / enrollment grant requests with OS presence status ([below](#approvals)) |
| `/s/<segment>/api/v2/approvals/prepare` | `POST`: prepare a strictly local person-only approval or rejection (`handoff` or `local_claim`), returns a review |
| `/s/<segment>/api/v2/approvals/confirm` | `POST`: carry out a reviewed approval or rejection, once (with OS presence verification for grants) |
| `/s/<segment>/api/v2/routes` | standard routes, switch thresholds, per-loop route arrangement, send allowance and timing ([below](#routes)) |
| `/s/<segment>/api/v2/routes/preview` | read-only "what if" failover plan preview from the route planner ([below](#routes)) |
| `/s/<segment>/api/v2/routes/prepare` | `POST`: prepare a reviewed route arrangement, switch threshold, send allowance, or timing change ([below](#routes)) |
| `/s/<segment>/api/v2/routes/confirm` | `POST`: carry out a reviewed route, threshold, send allowance, or timing change, once ([below](#routes)) |
| `/s/<segment>/studio/` | Looptender Studio (below) |

Studio's pages call the API with relative URLs (`../api/v2/snapshot` from
`/s/<segment>/studio/`), so they never need to know the segment.

## Request guard

Every request passes the panel's guard before any handler: `Host` must be
`127.0.0.1:<port>` or `localhost:<port>`; a browser request must be
same-origin (`Sec-Fetch-Site` of `same-origin` or `none`, and an `Origin`, when
sent, equal to the page's own); `GET` and `HEAD` only, except the `POST` paths
listed above, which add their own stricter check and a form value. Responses carry
`no-store`, `nosniff`, frame denial and a content security policy, and never a
cross-origin header. The session is an `HttpOnly`, `SameSite=Strict` cookie
scoped to `/s/<segment>/`, obtained once from the one-time opening address.

## Info

`GET api/v2/` returns:

```json
{
  "schemaVersion": 2,
  "build": "v0.5.0",
  "changes": "controls",
  "person": true,
  "presence": false,
  "form": "…"
}
```

- `changes`: `off` (a `--read-only` panel), `controls` (the default:
  pause, stop, resume, and starting lanes and coordinators), `all` (a panel started with `--allow-changes`) or
  `remote` (a session through `looptender studio remote`).
- `person`: whether this session was opened by a person (no agent identity on
  the opening process), which resume needs on a panel a person started.
- `presence`: whether an OS presence check (Touch ID or password) is available
  for grants.
- `form`: the session's value for the `X-Keepgoing-Form` header of a
  `prepare` locally (or `X-Looptender-Form` on authenticated remote sessions
  via `looptender studio remote`); absent when `changes` is `off`.
- `nonPersonReason`: when `person` is `false` on a non-read-only panel, a
  plain-language explanation of why the session does not carry person
  authority (such as a BB thread or supervised loop environment) and how to
  reopen Studio from a plain terminal or Finder; never includes thread IDs or
  secrets.
- `ask`: present only for a person's own session on a panel a person
  started: `state` is `off`, `no_route`, `ready`, `answering` or `at_limit`,
  and `route` names the first route as model and account, for example
  `Haiku 5.5 · Example A`. See [Ask](#ask).
- `askUnavailableReason`: when `ask` is absent because the session is
  non-person or read-only, a plain-language explanation of why Ask is
  unavailable and how to reopen Studio.

## Snapshot

`GET api/v2/snapshot` returns one read of everything Studio shows:

```json
{
  "schemaVersion": 2,
  "readAt": "2026-12-07T09:00:00Z",
  "complete": true,
  "build": "v0.5.0",
  "summary": { "loops": 3, "working": 2, "needsYou": 1, "atLimit": 0,
               "lanes": 4, "inactive": 1, "archived": 2 },
  "needsYou": [
    { "key": "k1", "loop": "example-api", "kind": "waiting", "waiting": "asked",
      "by": "agent", "reason": "Its own thread asked for a person",
      "since": "2026-12-05T16:00:00Z", "actions": ["resume", "stop"] }
  ],
  "loops": [
    { "key": "k1", "name": "example-api", "state": "waiting_for_you",
      "phrase": "Waiting for you", "reason": "…", "needsYou": true,
      "provider": "claude-code", "providerName": "Claude Code",
      "model": "claude-opus-5-5",
      "checkedAt": "2026-12-07T08:59:00Z", "supervisor": "answering",
      "can": ["resume", "stop"],
      "sends": { "used": 141, "max": 200 },
      "lanes": { "availability": "available", "omitted": 0,
                 "usage": "not_reported",
                 "items": [ { "number": 1, "state": "working", "phrase": "Working",
                              "title": "docs page" },
                            { "number": 2, "state": "failed", "phrase": "Failed",
                              "reason": "Its conversation reported an error at the loop's last check." } ] },
      "account": "claude-a", "accountBasis": "stated",
      "usageBurn": "At this rate the weekly window is used up in about 4 h, before it resets.",
      "inactive": false, "archived": false }
  ],
  "accounts": {
    "state": "available", "complete": true,
    "items": [
      { "id": "a1", "label": "claude-a", "provider": "claude-code",
        "providerName": "Claude Code",
        "state": "reported", "text": "…", "freshness": "fresh",
        "observedAt": "2026-12-07T08:58:00Z",
        "loops": ["example-api"],
        "warning": "2 loops share this account and its weekly window runs out before it resets.",
        "windows": [
          { "name": "5h", "kind": "five_hour", "usedPercent": 64,
            "resetsAt": "2026-12-07T11:00:00Z",
            "burn": { "state": "projected", "percentPerHour": 9.0,
                      "exhaustsAt": "2026-12-07T13:00:00Z", "beforeReset": false } },
          { "name": "week", "kind": "weekly", "usedPercent": 38,
            "resetsAt": "2026-12-10T00:00:00Z",
            "burn": { "state": "projected", "percentPerHour": 1.2,
                      "exhaustsAt": "2026-12-09T12:00:00Z", "beforeReset": true } } ] }
    ]
  },
  "work": {
    "availability": "available", "usage": "not_reported",
    "pullRequests": "not_looked_up",
    "items": [
      { "loop": "k1", "omitted": 0,
        "lanes": [
          { "id": "docs-page", "kind": "native", "name": "docs-page",
            "harness": "claude-code",
            "state": "settled", "phrase": "Settled", "outcome": "complete",
            "startedAt": "2026-12-07T08:00:00Z", "settledAt": "2026-12-07T08:40:00Z" },
          { "id": "bb-1", "kind": "bb", "name": "docs page", "harness": "bb",
            "state": "working", "phrase": "Working" } ] }
    ]
  }
}
```

Rules:

- `name` is the loop's one display name, the same on every surface.
- `internalName` is the loop's own name, the one the CLI takes; `project` is
  the project its first repository names, when known, and is withheld like
  `repository` while identifiers are off; `nameSource` says where
  `name` came from (`slug` when it is only the internal name). Studio builds a
  `Project · Role` title from these and shows `internalName` only in a loop's
  detail.
- Missing evidence is never a zero: `sends` is absent when the loop has no
  send bound or it could not be read; `usedPercent` is absent without a
  reading; `lanes.availability` is `available`, `partial`, `stale`,
  `unavailable` or `none`.
- `account` names the saved account Studio counts the loop toward.
  `accountBasis` explains how Studio chose it, with values `stated` (the route names it), `observed` (a BB
  thread's directory was observed within a day) or `assumed` (the only saved
  account for that provider, with nothing stated or observed). `account` is
  absent when none of these holds. An observed directory alone cannot establish
  the login or whose limits apply. `accountNote` gives a person the words when
  the account is only assumed, or when an observed directory differs from the
  account the route names ([accounts](accounts.md#which-account-a-bb-route-is-observed-on)
  covers how directories are observed). It never names a path.
- **Hold note.** An entry in `needsYou` for a loop held for a person may
  carry the note stored with that hold in the loop's control record: the text
  given to `looptender await-user --note`, never transcript or prompt text. A note only reaches
  Studio while the loop is in `needsYou`; a paused loop is not listed there,
  so the note given to `pause --note` does not reach Studio. It is sent only
  with `?identifiers=1`, as `note` (whole, at most 280 characters, the same
  clip as the panel); `noteMasked` is true when a word in it is shaped like an
  identifier, and `maskedNote` is then the text with each such word read as
  `[hidden]`. Default reads (remote Studio, Ask, API reads without
  `?identifiers=1`, and their live updates) carry no note text, only
  `noteWithheld: true` when a note exists. Nothing is decided from a note.
  - **Local Studio shows the note as written.** It reads with identifiers, and
    the person at their own machine must be able to read what the loop is
    asking, so it shows `note`, not `maskedNote`.
  - **What masking does not hide.** Masking is shape-based. It hides `thr_`,
    `loop_`, `proj_`, `env_` and `host_` IDs, absolute and home paths, web and
    email addresses, IPv4 addresses and long letter-and-digit codes. It does
    not hide short secrets or passwords, digits-only codes, bare hostnames,
    `org/repo` names, or people's and account names. Withholding, not
    masking, is what keeps a note from remote Studio, Ask and default reads;
    anyone who can see the local Studio screen can read it. Do not put
    secrets in a hold note.
- `needsYou[].actions` and `loops[].can` list the changes the loop's control
  record allows now. Whether this session may carry them out is decided at
  `prepare` (resume needs a person's session on a panel a person started).
- **Device name.** From v0.6.0. `device` is the name of the device these loops
  run on, at most 120 characters, sent only to a local read with
  `?identifiers=1`. It is absent on every remote read, in what Ask reads, and
  when the name cannot be read.
- **To review.** `toReview` lists loops worth a look that are not waiting for
  anyone. It is left out when empty. Each item has `key`, `loop`, `kind`,
  `reason` and, for `wake_limit`, `thresholdPercent`:

  ```json
  "toReview": [
    { "key": "k2", "loop": "example-docs", "kind": "wake_limit",
      "reason": "It is close to its wake limit (186/200).",
      "thresholdPercent": 90 }
  ]
  ```

  - `wake_limit`, the only kind so far, is a loop whose `sends.used` is at 90%
    or more of `sends.max`. This is the one place the threshold is set. An
    inactive or archived loop, or one without `sends`, is not listed.
  - It informs only. It changes no cap, control, wake or send, and is not part
    of `needsYou`, `summary.needsYou` or `loops[].needsYou`. A loop that is
    also held is in both lists, for two separate reasons.
  - Approvals stay in `needsYou`, because they wait for a person. Studio's own
    To review list shows them beside these items.
  - Studio shows this list on Overview as served and works nothing out from
    `sends`, so with an older core it lists no loop near its wake limit. The
    field is in the [schema](studio-api.schema.json).
- `state` values are the panel's existing loop states (`supervising`,
  `waiting_for_you`, `paused`, `waiting_on_limit`, `not_checked_recently`,
  `off`, `finished`, `archived` and the others listed in the schema). Surfaces
  colour by `needsYou` and by the state groups in the schema, never by
  parsing text.
- **Whether a reading is current.** Each account carries `updates`, which says
  whether automatic usage updates are keeping its reading current: `state` is
  `running`, `starting`, `retrying`, `not_running`, `off` (a person turned
  them off), `none` (the provider has no free reading) or `unknown`; with a
  fixed `reason` code, a few-word `label` (`program missing`, `review needed`,
  `menu and panel closed`), the full sentence in `text`, and either the
  Accounts `action` that fixes it or, where Studio has none, `fix`: one
  sentence saying what the person does. Actions are `use_current_program`
  (a missing Claude Code or Codex program; for Codex, offered when a
  standalone or Homebrew Codex launcher is found, with no signature or version check;
  for Claude Code, offered only when the installed launcher
  names a version the usage reader supports that carries Anthropic's code
  signature; the signature is checked once per build, keyed by the file's
  path, device, inode, size and modification and change times, and while
  that check has not finished the row says so instead of offering it),
  `review_selection` (needs review), `keep_usage_updated` (turned off, paused
  after a selection change, or stopped after failed reads that waiting could
  heal), `check_sign_in`
  (sign-in not checked or the check failed) and `reauth` (not signed in, where
  isolated sign-in is available), each person-only through `prepare` and
  `confirm`. Reasons with only a `fix`: a lapsed login the CLI reports no
  quota for, not signed in without isolated sign-in, the menu and panel
  closed, unreadable settings, an installed Claude Code older than the
  usage reader supports or whose version could not be read, and a stop that turning updates on again cannot heal
  (a program the reader does not run, Claude Code refusing an isolated read
  because of a managed hook policy, the environment the menu or panel runs
  in, or a session it did not confirm as isolated, a login that is not a subscription, or an answer this looptender cannot
  read). `stale` is true when a saved
  reading is not being kept current: its updates are not `running`,
  `starting` or `retrying`, or it is older than three default update
  intervals (45 minutes). This is the one place the threshold is set. A
  surface shows a stale reading faded, with its age, and draws no "used up"
  or "runs out" verdict from it.
- **Usage burn.** Each account window carries `burn`: `state` is `projected`,
  `exhausted`, `stable`, `not_enough_readings` or `unavailable`; with
  `projected`, `percentPerHour` is the rate from recent readings, `exhaustsAt`
  when the window runs out at that rate, and `beforeReset` whether that comes
  before `resetsAt`. A window's `name` says what it is, in title case:
  `5h`, `Week`, `Month`, or a model family and kind such as `Gemini 5h`,
  `Other week` (Antigravity's third-party models) or `Opus week`. A provider's
  own name is used, title-cased, only for a window that is none of these.
  Names come from the provider's bucket when it has one (Claude Code,
  Antigravity), else from the window's kind or duration. Codex reports no
  model family, so its windows are named by duration only. A Codex window
  read without a duration keeps Codex's own name, `Primary` or `Secondary`:
  Codex does not say which of the two is shorter, so Looptender does not
  guess. Windows that get the same name are merged, keeping the most
  constrained (preferring non-ended windows, higher `usedPercent`, then
  earlier `resetsAt`); for Codex this merges the 5h, or the weekly, windows
  of several limit buckets into one. Windows are listed tightest first, by
  the same order. Ask's weekly room counts only windows of kind `weekly`
  that are not a per-model week (`Opus week`, `Sonnet week`, `Apps week`,
  `Other week`), as before these names.
  `loops` names the loops that use the account and `warning` is set when
  several share a window that is running out. A loop names its `account`
  (absent when unknown; when an active, non-archived loop has no explicit
  attribution and there is exactly one saved account for its canonical
  provider, Studio attributes the loop to that account for display) and, with
  the usage watch on, carries `usageBurn`. `lanes.usage` is `not_reported`
  while no harness reports a lane's own use in a structured form; a later
  schema adds per-lane figures where one does, never estimated ones.
- **Billing and metered spend.** `routeBilling` lists each route's basis
  (`subscription`, `metered` or `local`) by `position`, 0 for the first route.
  `metered`, present for a loop with metered routes, a turn to answer or a spend
  record that cannot be read, has the UTC day's estimated spend for the loop and
  for each route, with the `holdCode` when no turn starts. `estimatedSpentUsd`
  is absent when the record could not be read (`spendUnreadable`): a surface
  says so and never draws 0. With `turnsUnknown`, `turnsRunning` or
  `turnsCleared` the amount is a lower bound and is shown as "at least". With
  `turnsPriceGuessed` or `turnsPriceNotReported` it may be under the real bill;
  with `turnsVersionNotChecked` or `turnsTotalNotConfirmed` it may be too high,
  so "at least" is wrong. A turn in `turnsToAnswer` with an `estimatedCostUsd`
  says the same with `priceBasis` and `costCounted`; it is a plain estimate only
  with `list` and `first_turn` or `difference`. Two newer `costCounted` values,
  `full_version_failed_on_device` and `difference_checked_on_device`, come from
  this device's [own version check](api-routes.md#check-the-installed-claude-code-yourself);
  a surface that does not know them treats them as `full_total_not_confirmed`,
  as the schema says. Route
  ids and the full `hold` need identifiers on. See
  [API routes](api-routes.md#where-the-spend-is-shown).
- **Names.** `provider` is the identifier (`claude-code`, `codex`,
  `antigravity`, `cursor`); `providerName` is what a surface shows ("Claude
  Code", "Codex", "Antigravity", "Grok Build"). Every saved account is listed,
  with or without a reading. An account of `cursor` whose label is the old
  default name ("Cursor") is labelled "Grok Build"; any other label is the
  person's own and is shown as saved. When a background or manual quota refresh
  fails, an account entry also carries `failedRefreshAt` and `failedRefreshText`
  alongside any prior cached windows.
- **Lanes.** `lanes.availability` is `available` for the loop's last check,
  `stale` when the list was recorded before the loop was held (its lanes may
  have finished since), `unavailable` when it could not be read and `none`
  without lanes. A lane's `title` is its conversation's recorded title (falling
  back to the linked loop name when untitled). `GET api/v2/snapshot` and
  `GET api/v2/events` withhold lane titles and native lane `route` names by
  default and include them when `?identifiers=1` is passed; the embedded local
  Studio on loopback requests `identifiers=true` so local Studio displays
  recorded lane titles and native lane routes, while Ask reads with
  `identifiers=false` and never receives them. `reason` is a short fixed
  sentence for a lane that failed, waits for an answer, has an unrecognised status or comes from a stale list.
  Surfaces may fold failed lanes and lanes of a `stale` list behind a count.
- **Host notice.** When host or disk readings are present, `Snapshot` carries
  an additive `host` object (`level`: `ok`, `warning`, `critical`, or `unknown`;
  optional concise `message` notice line; `session`; `load` with `level`,
  `load1`, `cores`, `perCore`, optional `memoryFreePercent`, `deferAt`, and
  `deferred`; `disk` with `level`, `availableBytes`, `totalBytes`,
  `lowVolumes`, `criticalVolumes`, and `message`; and `notices`). `message` is
  empty when `level` is `ok` or `unknown`. `notices` and `message` also carry
  one fixed sentence, at `level` `warning` or above, when this device's
  [Telegram notices cannot be sent](telegram.md#when-notices-cannot-be-sent),
  or when Telegram has been unreachable for 10 minutes. The settings document's
  `host` leaves that sentence out and carries it as `notifications.problem`. No filesystem paths, hostnames, or
  secrets are included.
- **Notices.** `notices` (from v0.6.0) is the [list `panel list` and the
  macOS menu read](dock.md#what-the-page-shows), most severe first, then newest first,
  at most 64. It is `[]` when there are none; an older core leaves it out. The
  embedded Studio uses it for browser notifications and the recent notices in
  Settings. Each entry has `id`, `kind`, `severity`, `text`, `since`, `group`,
  `groupText`, `loop` when it is about a loop and `endText` when its end is
  worth a line.
  - **Names.** `name` is sent, and the sentences name the loop, only with
    `?identifiers=1` on this device. Every other read, and every remote read,
    leaves `name` out and says "A loop" in `text` and `endText`. The other
    fields are the same either way and carry no name, path or thread ID. A loop
    named only after its thread is "A loop" on every read. A signed-in remote
    session reads `GET /api/v2/snapshot`, always without identifiers.
  - **`id` lasts as long as the condition**, so a reader finds a new notice by
    comparing two reads. `kind` is one of the kinds in
    [Settings](#settings-and-notices).
  - **`since` can be the time of the read or of the last check** when the start
    of a condition is not recorded, as for an overloaded device.
  - No transcript, prompt or hold note text is sent.
- No paths, transcript text, prompt text, thread IDs or hold notes on default
  reads; a hold note is sent only with `?identifiers=1` (above).
- **Loop detail fields (S5).** Each loop in `loops` may also carry additive
  detail fields:
  - `limits`: configured loop bounds (`label`, `phrase`, optional `used`, `max`,
    `reached`, `unknown`, `effect`), covering send allowances, deadlines,
    no-progress timeouts, new-conversation caps, and configured context handoff
    thresholds; unknown bounds set `unknown: true` and never substitute zero.
  - `buildFreshness`: daemon build vs installed build (`state`, `text`,
    optional `detail`, `running`, `installed`, `switchedAt`), with private
    host service commands stripped.
  - `assignments`: active assignment summary (`availability`, optional
    `coverage`, `revision`, `observedAt`, `recordedAt`, `counts`, `text`).
  - `ignored`: `true` when the loop is archived/ignored (omitted otherwise).
  - `selfResumed`: the last time the thread that owns the loop cleared a hold
    of its own with `looptender resume` ([self-resume](operations.md#the-owning-thread-can-clear-its-own-hold)),
    as distinct from a person's resume: `by` (`owner_thread`), `hold`
    (`transfer` or `owner_request`), `generation`, `at`, `text`, and `thread`
    only with identifiers. Omitted when it never has.
  - `unknownError` (unreleased): the open question about an
    [error Looptender does not know](operations.md#an-error-looptender-does-not-know),
    only while the loop waits for a person. `question` (its id), `raisedAt`,
    `routeText` and `usageText` (words for a person), `looksLikeALimit` and
    `answers` (`as_limit`, `try_again`, `leave_held`), with optional
    `httpStatus`, `exitCode`, `usageNotRead`,
    `usedPercent` and `resetsAt`, all from structured fields. `route`,
    `usageWindow`, `category` and `code` are sent only with identifiers.
    `as_limit` is left out once the shown reset has passed, and always for a
    remote session and in the cloud snapshot, which cannot give that answer.
  - `repository`: local `?identifiers=1` and local embedded Studio only
    (`path`, optional `paths` when multiple repositories are tracked, and
    optional GitHub `url` when `pr_backlog.repo` is configured as a valid
    `owner/repo` slug). Completely withheld on default `GET api/v2/snapshot`,
    `GET api/v2/events`, Ask snapshots, and remote Studio snapshots/SSE streams.
- Lists are capped; `omitted` says how many were left out.

- **Loop history and wake (from v0.6.0).** Each loop may also carry these. They
  come from what the page's report already reads, with no new scan, file or
  network read, and are the same with and without `?identifiers=1`, locally and
  remotely. Each is absent when there is nothing to say; an older core omits
  them all.
  - `lineage`: `count`, how many earlier loops are in the chain, and `from`,
    the key of the loop directly before this one. Absent when the loop
    continues none or its succession was cancelled.
  - `continuedIn`: on an archived loop that a later loop continues, that
    loop's `key` and `at`, when the succession archived it.
  - `migrationReview`: `availability` (`available`, `unavailable`,
    `binding_changed`), `text`, and with `available` also `observedAt` and
    `counts`, from the saved
    [migration review](transfer.md#record-a-migration-review). It is historical and does not say which
    lanes work now. The core leaves it out when no review is saved, so it never
    sends `not_recorded`.
  - `permissionHistory`: `permission_observed` or `unavailable`, for a current
    or last headless turn.
  - `sessionpipeWake`: `text`, and for a wake still being answered `since` and
    `forSeconds` in whole minutes, so a running wake changes the snapshot at
    most once a minute; for a held one `held`, `outcome`, `code` and `until`
    (a wake answered by a copy has `outcome: "copy"` and no `until`); for one
    not sent because the chat is not listening `outcome: "not_sent"` and
    `code`, without `held`. A
    `code` Looptender does not know is sent as `other`
    ([one wake at a time](sessionpipe.md)).
  - `carryOn` (from v0.7.0): what a person can do while an observed session is
    at a usage limit: `state` (`ready`, `needs_setup` or `routes_spent`), `text`,
    `resetsAt` when known, `hasBrief`, and with identifiers also `command`, which
    a person runs themselves
    ([carry on at a limit](native-lanes.md#carry-on-at-a-limit)).

  `lineage` and `continuedIn` carry keys only, never a loop's name, thread or
  path, and the loop a key names may not be in `loops`. No `text` carries a
  name, path or id.
- **Lane disk (from v0.6.0).** `laneDisk` is on the snapshot itself while a
  [lane cleanup](lane-disk.md#in-the-panel) request is pending: `usedBytes`,
  `reclaimableBytes`, the same as words in `used` and `reclaimable`, `loops`
  (how many loops the total covers) and `measuredAt`, the oldest measurement in
  it. It is added up from the pending requests, is not a live reading, and
  carries no path. Absent when none is pending.

- **Work.** `work.items` has one entry per loop that is not archived, with
  `loop` set to its `loops[].key`. Its lanes are the loop's Looptender lanes
  from its lane record (`kind` `native`, `state` `running`, `settled`,
  `no_handoff`, `error` or `unknown`, `outcome` from a valid handoff,
  `errorClass` for an error) and its BB child lanes (`kind` `bb`, `id`
  `bb-<number>`, `name` the lane's title, or `Lane <number>` when the title
  is withheld or there is none; never a `#<number>` prefix). Repository and
  branch names are always withheld (branch names can carry conversation IDs);
  native lane `route` names and BB lane titles are withheld on default API
  reads and included when `?identifiers=1` is passed (and on embedded local
  Studio). `api/v2/work/<key>/lanes/<lane>` still withholds `route`.
  `availability` is `partial` when some loop's lane record could not be
  read and `unavailable` when the registry could not. `usage` stays
  `not_reported` and `pullRequests` stays `not_looked_up` until later schemas
  add structured figures; surfaces show a dash, never a zero.
- **Local BB display preferences.** Embedded local Studio and local snapshots
  with `?identifiers=1` may include `work.items[].lanes[].organizeKey` on BB
  lanes. The opaque key is `bb-` followed by 24 lowercase hexadecimal digits
  derived from a domain-separated SHA-256 hash of the loop key and child
  reference. It follows the child through reordering, title and state changes.
  A stale listing keeps its stale status. A different child at the same
  position gets a different key. Keep using the positional `id` for selection
  and links. If the key is absent, skip saving preferences for that row.
  It is omitted for missing, invalid or duplicate child references, invalid
  loop keys, native lanes, redacted reads, remote Studio and cloud snapshots.
  It grants no control over a lane.
- **Organizing Work.** In All, hide failed or settled lanes or restore them.
  Pending decisions stay visible and Needs you still lists every match.
  Move a coordinator within its group or a lane within its coordinator.
  These preferences use opaque keys in browser storage for this origin.
  Changing the order leaves execution, routing and supervision unchanged.
- **Work order and recency.** Each work item carries `group` (`live`,
  `paused` or `handed_off`) and its `groupLabel` ("Live", "Paused or idle",
  "Handed off"). `handed_off` is a loop whose control record says it was superseded,
  or that another registered loop records as continuing it (an uncancelled
  succession); `paused` is a paused, stopped, off, finished or inactive loop;
  everything else is `live`, including a loop waiting for a person.
  `lastActiveAt` is the loop's latest recorded activity (a send, a handoff, a
  move or observed progress), never a check time, and is absent when none is
  recorded. Items are ordered by group (live, paused, handed off), then by
  `lastActiveAt`, newest first, with unknown last. Each lane carries `lastAt`
  and `lastBasis`: `settled` or `started` for a Looptender lane, and `listed`
  for a BB lane, which is the time of the check that recorded the lane list,
  because Looptender holds no per-lane time for BB lanes. A BB lane from a
  list recorded before the loop was held is `stale: true`: it may have
  finished, been retried or been archived since, and Looptender cannot tell
  without a later check. A BB lane's `reason` is the same short fixed sentence
  as in `loops[].lanes`. `quiet` is set on an item or lane whose time is older
  than `work.quietAfterSeconds` (one day), and on a paused or handed-off item
  with no recorded activity, but never on a loop that needs a person or on a
  lane from a current list whose state needs one (`error`, `unknown`,
  `no_handoff` or `failed`); it is the only rule for de-emphasising a row.
  Surfaces may hide stale lanes behind a filter, but still count them and say
  how many are hidden.

## When a limit hits

`GET api/v2/limits/plan` serves the record that
[`looptender limits plan --json`](fallbacks.md#see-what-happens-when-a-limit-hits)
prints: for each coordinator what it runs now, its fallbacks in order, whether
each step is ready, what moves it and what does not, the caps, the last moves,
and what to fix. The shape is
[`limits-plan-v1.schema.json`](schemas/limits-plan-v1.schema.json), with a
fictional [example](examples/limits-plan.json). It is its own schema, not part
of `studio-api.schema.json`.

Reading it checks nothing with a provider, sends nothing and writes nothing.
What moves next, and whether anything moves, comes from the code a check runs
(`supervise.AtLimit`), so spacing, holds, spending ceilings, working hours, a
person in the session and an open refusal count here as they do there. `ready`
is true only for a step that would take over if the steps before it did not.
Loops that are off, completed or archived are named in `notShown.loops`.
Unknown usage is left out, never sent as 0. With `identifiers=1`, local Studio
also gets step ids, the default list's revision, account handles, the project
and a hold's note. Remote Studio serves the same path and never gets any of
those, whatever it asks for. A thread id or a path is never in it.

### Setting fallbacks

Only a person's local Studio session can use these. A BB thread, a supervised
session and a read-only Studio get 403; remote Studio does not serve them.

`GET api/v2/limits/setup` returns `{schemaVersion, readAt, identifiers,
default, loops, accounts}`:

- `default`: `{state: ok|missing|unreadable, can, text?, steps}`.
- `loops[]`: `{key, title, stateText, list: default|own|none, can, text?,
  other?, permission?, goBack?, steps}`. `can: false` comes with the reason in `text`.
  `goBack` is `{by: automatic|person, chosen, can, text?}`: who takes it back
  after the reset, whether that was chosen, and whether it could go back by
  itself, with the reason and the fix in `text` when not. Propose `automatic`
  for a coordinator with no list when `chosen` is false and `can` is true.
- `steps[]`: a step as `prepare` takes it, with `modelName`, `providerName` and
  `accountLabel`. Every step is listed, switched-off ones too. A step has a
  `permission` only when it differs from the coordinator's. A step of the
  default list always has its `kind`, and the same model is listed once for each
  kind; send it back with the step. A follower lists only the steps it can use.
- `accounts[]`: `{account?, label, provider, providerName, models: [{id, name,
  efforts}]}`. A provider with no saved account has one entry without
  `account`. Models come from BB when it is installed, and from Codex's own
  list otherwise. Claude Code has no such list, so without BB these are the
  models used on this device and the ones Ask offers.

With `identifiers=1` it adds account handles, asks BB for each conversation's
current permission and lists models. Without it, those are left out.

`POST api/v2/limits/prepare`, with the `X-Keepgoing-Form` header, takes
`{loops, steps, default?}`, or `{loops, change, default?}` for one change to
each one's own list, or `{loops, useDefault: true}` to give coordinators
the default list again. `goBack` (`automatic` or `person`) can be added to each
of these, or sent alone with `loops` to change only that; it needs `loops`,
because the default list cannot hold it. Left out, a saved choice stays, and a
coordinator that gets its first list goes back by itself. `change` is `{op: add_first|add_last|add_before|remove,
steps, before?}`, with `before: {provider, model?}` for `add_before`. A model
that is already in a list is moved, not added twice; every other step stays as
it is. A step is `{provider, model, effort?, account?, kind?,
permission?, network?, folders?, lanes?, switchAt?, off?}`. `lanes` is `{keep: true}` or `{model,
effort?}`; left out, lanes follow where they can. A step without `permission`
gets the one the coordinator has now, but never more than the list it replaces
allowed (the lowest in the list when it is new; the same for lanes). The same
model on the same account and kind is the same step and keeps its permission,
also when its effort changes. A new step is refused until a permission is chosen
when a step that may only read, or may not use every tool, leaves the list. `text` says when that is lower than now. More is
saved only with `permission`, which also covers that step's lanes, and `text`
says so. `network` (true or false, headless Codex only) and `folders`
(`coordinator` or `none`, headless only) choose network access and extra folders
for a step; left out, the same rule holds for them, and `text` says when a step
gets less than the coordinator. `text` also names the ones each headless step
has, and `looptender limits set` as the place to change them, except with full
permission, which includes both. Neither can be sent with `default: true`, and
the setup read does not list them. `useDefault`
is refused when the default list allows more than the coordinator has now or than
its own list did. A new headless step gets the coordinator's `extra_args` except
those that may allow more than the list had or that Looptender does not know;
`text` names them. A headless step already in the list whose
own settings match none of the three keeps them. `account` left out keeps the
step's account, and `usual` means the coordinator's own. A step of the default
list without `kind` keeps the one it has there; when it is there in more than
one, the request is refused. Coordinators that share one list file are refused
unless all of them are in `loops` and get the same steps. The answer is `{schemaVersion,
confirmation?, expiresAt?, preview}`:

- `lead`: the list, when it ends up the same for everyone.
- `steps[]`: `{provider, providerName, modelName, effort?, accountLabel?, off?,
  starts?}` in order. `starts` is there when the same model is in the list in
  more than one way, such as "in a new conversation"; show it on the row. Show the provider of each one. Empty when a `change` gives
  coordinators different lists.
- `loops[]`: `{key, title, change: changed|same|refused, before, after, text,
  changes, goBack?, other?}`. `goBack` is `{before?, after, text}`: show `text`,
  one sentence on what happens after the reset, for every coordinator that is
  not refused. `before` is left out when it had no list. When saving changes it, the same sentence is in `changes` too; show it
  once. `changes` has one sentence for each change of a step's
  account, permission, kind, lanes or moving on early, for an effort it loses
  and for a change in how it switches the model, and one for the account a new
  step was given. It is always
  there, may be empty, and `text` does not repeat it. `other: true` is a loop that is not a coordinator. They come last;
  list them under their own heading.
- `notes`: what holds for every coordinator, such as where lanes stay. With
  `default: true` that includes the ones that follow the default list. What
  differs, such as the permission of lanes, is in each one's `text`, also in
  `default.loops`, and so is a step of the default list that one does not get,
  with the reason.
- `allows[]`: `{code, title, text}`, what saving allows. `new_conversation`,
  `full_permission` and `auto_permission`.
- `default`: `{change, before, after, changes, text, followers, loops}`, always
  there, so a page can
  offer to change that list too. It is saved only with `default: true`.
- `can`: whether there is something to save. Without it there is no
  `confirmation`.

`POST api/v2/limits/confirm` takes `{confirmation}` once and returns
`{results: [{key?, title, outcome: saved|unchanged|refused|unknown, text}],
summary, check?}`. A coordinator that changed since the review stops the whole
save with 409 `changed`; a used or old review is 409 `expired`. `check` says
how many requests checking would send.

`POST api/v2/limits/check/prepare` takes `{loops}` and answers `{confirmation,
loops, requests, text}`. `check/confirm` sends one small real request for each
step and returns a result for each coordinator: `passed`, `failed` or
`unknown`. When the steps are no longer the ones that were counted it sends
nothing and answers 409 `changed`.

An error is `{error, code}`; 422 `refused` has a sentence a person can act on.

## Events

`GET api/v2/events` is a server-sent event stream:

- `event: snapshot`, `data:` a `Snapshot`, sent at once and again whenever
  the snapshot changes. The server reads at the panel's refresh interval
  (15 seconds by default) while at least one stream is open, and sends only
  when something other than `readAt` changed.
- A comment line (`: keep-alive`) every 25 seconds.
- `retry: 5000`. A client reconnects by itself; there is no event ID to
  resume from, because the first frame is always the whole snapshot.

A stream keeps the panel process from stopping for idleness, as an open page
does today.

## Changes

Two steps, the same review and rules as the panel's existing changes.

1. `POST api/v2/loops/<key>/prepare` with header `X-Keepgoing-Form: <Info.form>`
   and body `{"action": "pause"}` (`pause`, `stop`, `resume`, `archive`,
   `unarchive`, or the aliases `ignore` / `unignore`). Pass `<key> = all` with
   `{"action": "pause"}` or `{"action": "stop"}` to review pausing or stopping
   every eligible loop at once. Returns `{"schemaVersion": 2, "preview": Preview}`
   or, when refused, `{"schemaVersion": 2, "result": Result}`.
2. `POST api/v2/loops/<key>/confirm` with header
   `X-Keepgoing-Form: <Preview.form>` and the same body (for `stop`, optional
   `"lanes": true|false` when offered by the preview). Returns
   `{"schemaVersion": 2, "result": Result}`.

`Preview` has `action`, `key`, `title`, `lines` (each line a list of parts:
`{ "t": "text" }`, or a time `{ "at": "…", "f": "clock" }` that the page formats),
`confirm` (the button's words), `form` (single use) and `expiresAt` (two
minutes). `caveats`, when present, lists the positions in `lines` (from 0)
of the lines that are a caveat: a risk the person takes on, or something
Looptender could not check. Stop and pause reviews never carry caveat marks:
those controls must stay frictionless, and their limits are stated in their
first lines, always in view. Core marks a caveat where it writes the line, and
Studio says how many are still below on a short screen. Lines in `details` are
never counted. Today the caveats are the plan-terms line when turning on
subscription switching, "Not checked: it is your statement" and "Older
looptender builds refuse the accounts file" when marking a default login, the
warnings of a route change, a held occurrence when enabling a schedule, a way
to open a session that nobody has tried, "Account identity is not verified"
when reviewing an account selection, and route-reference or incomplete-registry
warnings when removing an account from the catalog. `Result` has `outcome` (`done`, `refused`, `review_again`,
`succeeded`, `failed`, `unavailable`, `uncertain`), `text`, `retry` when a
fresh review may succeed, and `code` for the refusals this document names.

**Treat an error as a limit (unreleased).** While a loop's `unknownError.answers`
has `as_limit`, `prepare` also takes
`{"action": "resume", "asLimit": "<unknownError.question>"}`. The first line of
the review says what the next check does when that is known: it steps down to a
named model, moves to a named route (with its account, and "billed per use" for
a metered one), or waits for a reset, sent as a time part. Otherwise one line
names these and the fourth outcome: it tries again on the same route. The same
line starts with the stop or pause the answer also ends, and says when
supervision is off and nothing happens until it is enabled. The next lines say that
the error counts as a limit once, that the counts of re-prompts and nudges start
over, and that no new BB thread is created; the general lines about resuming are
left out here. The loop's `reason` is one sentence while `unknownError` is sent,
which has the usage. `confirm` takes `{"action":
"resume"}` as usual; the question stays with the form, and `asLimit` there is
refused with `400`. If the question was closed or replaced, at `prepare` or
`confirm`, `result.outcome` is `refused` and `result.code` is
`question_changed`; if it does not offer this answer, `as_limit_not_offered`;
if the reset it showed has passed, `window_reset`; if the answer could not be
saved, `as_limit_unsaved`. Nothing is changed in any of these cases. While this
question is open, the review of a plain `resume` is titled and confirmed as
"Try again". It follows the rules for `resume` below, and
a remote session cannot send it (`400`).

Stop and pause reviews from `api/v2` have exactly two `lines`, so that they are
in view on a short phone screen: what a stop does to a running turn and that
the review cannot confirm it, or what a pause withholds; then that nothing is
sent until a person resumes, and what happens to running turns and lanes. The
loop's current state, the changed-record note, the expiry and, for `all`, the
list of loops are in `details`. `confirm` is "Stop" or "Pause"; `title` names
the loop.

Confirming a stop of one loop carries it out at once where the current route's
agent can be stopped mid-turn and can be reached: the running turn is cut off,
an edit in progress may be left half done, and the loop's lanes keep running unless you chose them.
`confirm` takes no extra field for this; the review decides it, and its first
line says "Confirming cuts off a running turn". Where it cannot act at once,
the first line names the next check instead, or says that the turn is not cut
off. If a check is running when a person confirms, the stop is left to that
check or the next one and `result.text` says so. `result.outcome` is
`uncertain` when the stop was saved but looptender could not confirm that the
turn was cut off. What a stop does to each agent is in
[operations](operations.md#what-a-stop-does-to-a-running-turn).

"Stop all" from `api/v2` follows the same rule for each loop, so it stops headless
loops on confirming as well as BB loops.

The earlier panel (`api/v1`), the menu and the CLI keep their own wording.

A stop or pause that a loop's own controls cannot take is
[saved outside them](configuration.md#holds-saved-outside-the-controls), for one
loop and for `all`: when a check holds the controls, when they or the
configuration cannot be read, or when looptender does not know the loop's state
folder. The review says so and why. For one loop `result.outcome` is `done`; for `all` it
is `partial` when a running turn may go on, because the state folder is not known
or the configuration cannot be used. Such a loop
has `pause` and `stop` in `can` until that hold is saved, and its `reason` then
says which one is. A page needs no change for this: it shows `lines`, `details`,
`can` and `reason` as sent.

A loop held by a saved hold that cannot be read has `state` `waiting_for_you`
and `phrase` `Held`, and no `resume` in `can`. Its `reason` names the file and
the command that ends this; without identifiers it gives the file's name and says
to run `looptender status`.

A review of `all` says first, in the same two lines, how many loops are left
out: those "under local control", which only their own coordinator changes. They
are named first in `details` and again in `result.lines`, `result.text` repeats
the count, and `result.outcome` is then `partial`, never `done`. Loops whose
hold is saved outside their controls are named next in `details`, however many
there are. Loops already held or archived are not counted as left
out. An observed loop is described as no longer checked, never as stopped.
Queued lane messages that BB may still run are in the second line, and the
first says when no supervisor is answering, because the next check may then not
come. A loop checked by ticks from a scheduler outside looptender does not get
that warning; its review says when that scheduler last checked it. When a
Looptender lane's state is unknown or its record cannot be read, the review
says the lanes could not all be read, never that none is running. Every refusal
that confirming can return is either foreseen by the review of `all`, which
leaves that loop out, or comes from a change after the review; a test reads the
refusals from the code and fails on one that is neither.

Who may do what:

| Action | Any session | A person's session on a panel a person started |
| --- | --- | --- |
| pause, stop (single loop or `all`) | yes | yes |
| resume ("approve" in the Needs-you list) | no | yes |
| archive / unarchive (`ignore` / `unignore`) | no | yes |

`archive` / `unarchive` (`ignore` / `unignore`) reuse the existing archive
plumbing (`archive.json`), require `--allow-changes` (`Info.changes: "all"`), a
local person-opened Studio session (`person: true`), and the `X-Keepgoing-Form`
CSRF header, and return `403` on controls-only, read-only, BB-thread,
supervised-loop, `--studio-dir`, and remote Studio sessions. Bulk `pause` and
`stop` on `all` follow the same remote session policy as single-loop `pause` and
`stop` (authenticated remote session plus `X-Looptender-Form`, audited to
`remote-audit.jsonl`, available on both `/api/v2/loops/all/...` and
`/api/loops/all/...`).

A review of pausing on `all` may carry `"only": ["<loop key>", ...]`, one to
sixteen different loop keys: the review then shows and pauses only those
loops, under the title "Pause N loops?", and is refused when a key is not a
loop. `only` is read on the review of `pause` alone; any other action with it,
a list on one loop's review and a list on a confirm are `400`. The confirm
pauses what the review showed.

A resume is refused, as `client resume` refuses it, for a loop whose own
conversation, or anything its supervisor started, asks to clear its hold. A
local resume from a session no person opened, or on a panel a BB thread or a
supervised process started, returns `403` before any review, whoever owns the
loop. A loop held after `transfer apply` is listed in Needs you with `resume`;
that click is the one step a person takes to start it on its new thread. The
confirm is refused if the loop's control record changed since the review.
Handoff approvals, local-claim withdrawals, and enrollment grants use
`api/v2/approvals/prepare` and `confirm` ([below](#approvals)); grants keep
failing closed when no verified OS user-presence helper is available.

### Accounts default routing, loop pin, and personal usage reserves

With `--allow-changes` (`Info.changes: "all"`), Studio API v2 also supports
Accounts-first default routing ([accounts](accounts.md), [routes](routes.md))
controls through the same two-step `prepare` / `confirm` flow and single-use
`X-Keepgoing-Form`:

- **Snapshot fields.** `accounts.defaultRouteOrder` reports whether the
  Accounts priority order is linked to `routes.yaml`, and
  `accounts.routeOrderLoops` how many live loops follow the default route
  order (zero means the link orders nothing any loop uses);
  `accounts.defaultRoutes` lists the default route order as loops use it,
  which is `routes.yaml` as written, never a projection: `rank`, `account`
  (the bound account's handle, absent when the route names none),
  `provider`, `providerName`, `model`, `effort`, `enter` and `off`, and no
  route ids. `accounts.holds` lists what a refusal holds on this device until
  a person clears it, and is absent when nothing is held: `scope` (`provider`
  or `account`), `provider`, `providerName`, `account` (the refused account's
  handle, never its catalog id; absent when the route stated none),
  `accountLabel` (`an account no longer listed` once it has left the catalog), `since`, `signal` (the structured code and
  HTTP status), `severalRefused`, `setBy` (`signal` or `person`, account holds
  only), `loops` (active loops whose current route is held; archived and
  inactive loops are left out), `can` (`clear`, `narrow`) and `narrowBlocked`
  (why narrowing is not offered). `accounts.holdsUnread` is `true` when a hold
  record could not be read; loops hold then, and `holds` may be incomplete. While
  account switching is off, a held account is never named as the next account;
  while it is on, next is the router's own answer, which these holds do not
  change.
  `accounts.defaultRoutesDiffer` is `true` when the link is on
  and the linked account order would give a different order. That happens
  after `looptender accounts order` (which saves only the account order),
  after `routes move`, or when the link was turned on without the order being
  written. Nothing is written until a person reviews and confirms a
  `set_account_order`, which writes the projection; `accounts.items` appear
  in the saved order with optional `reservePercent` (0–50 in 5% steps) and
  `canReauth` (boolean computed with the same isolation, environment,
  executable, and provider eligibility checks that `reauth` prepare uses —
  `true` only when Looptender can launch isolated sign-in for that account, and
  `false` for inherited or unsupported providers such as `antigravity` or
  `cursor`) and `defaultLogin` (true on the account a person marked as the
  default Claude Code login; their statement, not checked), with
  `defaultLoginHeldAt` when the provider refused a session on the default
  login (held until a person lifts it; the marked account is not restricted by
  it) and `defaultLoginHeldUnsaved` while that hold is not saved yet, and
  `defaultLoginReadingsDisagree`, `true` when the router finds the default
  login's readings and this account's
  [too far apart](design/router.md#when-the-readings-disagree) to be one
  subscription (left out otherwise, while switching is off and when the router
  does not answer; a hint that changes nothing), and
  optional `login`, what the last account check recorded about the entry's
  login (`state` `checked`, `same_as` or `changed`, `text`, `sameAs` labels,
  `checkedAt`, `changedFrom`; absent until a check records a login, which only
  Claude Code checks do; a sign-in made after `checkedAt` shows only after the
  next check; no email or organisation is sent), and optional `signInCheck`
  (`outcome` `failed` or `uncertain`, `text`, `at`), the entry's most recent
  account check, for ten minutes after it ran, when it recorded no login: the
  provider reported none, or did not say whether or which account; it is
  derived from the saved check, so a reload or a second window shows it
  too; each loop carries optional `routeMode` (`standard`, `own`, `none`)
  and `routeCan` (`follow_standard`, `own`), optional `atLimit` (what the loop
  does at a usage limit: `kind` `next`, `waits`, `holds` (holds for a person:
  `why` `new_thread_cap` or `new_thread_pending`), `held` (paused or awaiting
  a person) or `stopped` (`why` `completed` or `disabled` when that is the
  reason); `why` for a wait (`handoff_off`, `no_list`, `list_empty`,
  `list_unreadable`, `all_off`, `not_usable_here`, `same_group`, `none_ready`,
  `too_few_ready`); for `next` the `route` as provider and model, `routeId`
  only with identifiers, `otherProvider`, `newConversation`, and `early`
  (`switch_at` or `reserve`) with `earlyAt` when it moves before the limit,
  given only while a fresh usage reading for the route exists; `router` only
  when subscription switching is on and serves the login folder the loop's
  session uses; a short `text` and a `detail` sentence. It is computed by
  `decide.NextAtLimit`, which runs the supervisor's own decision on the
  loop's resolved route list, recorded route checks, `errors.failover_on`,
  `errors.wait_if_reset_within`, the new-thread cap and any unconfirmed
  new-thread attempt, `switch_at`, the reserve of the account its
  configuration names, and its controls, never from conversation text. A new
  BB thread is never named `next` while the cap is spent or an attempt is
  unconfirmed. It is absent for archived and inactive loops and when route
  checks cannot be read), and for a person's move to
  another route ([design](design/person-move.md#in-studio)) optional `moveTo`
  (the routes a move would be allowed to now, each `id` and `mode`:
  `new_thread`, `in_place` or `own_session`; only with identifiers, and absent
  for an ignored or inactive loop and whenever the review would refuse),
  `moveToProvider` (`true` when the loop's first and current routes are BB
  threads on its own route list, so `move_to_options` and `move_to` can offer
  another provider; only with identifiers), `personMoves` (`used`, `max`,
  `renewals`, and `unreadable` when the count cannot be read, so moves that
  start a thread are refused until a person renews it; absent for an ignored
  or inactive loop),
  `moveWaiting` (`requestedAt`, `text`, `drop` — `expired`, `stopped`, `held`
  or `inactive` when the next check will not act on it — and, with identifiers,
  `route` and `from`) and `moveOutcome` (`outcome` — `moved`, `not_moved`,
  `held`, `failed` or `refused` — a fixed `reason` code, a fixed `text`
  sentence with no identifiers, `at`, and with identifiers `route`; shown for a
  day). A headless loop's session ([open a loop's session](open-session.md))
  is not in the snapshot: Studio's own server reads it only while that loop's
  detail is open, with `state` (`saved`, `missing`, `unavailable`), `turn`
  (`running`, `not_running`, `never_run`, `unknown`, read from the runner's
  turn lock), `held`, `hold`, `personOpen`, `canPause`, `provider`,
  `unsupported` (a fixed sentence), `rule`, `ways` (each `id`, `label`,
  `kind`, `tried`, `evidence`, `allowed`, `launch`, `doc`, optional
  `defaultLoginOnly`, `withheld`, `note` and `setup`, and with identifiers
  `command` while the way is allowed) and, with identifiers, `id` (the saved
  resume ID). `accounts.switching` (absent on
  Windows, and where the router has no directory or no subscription is saved) is
  subscription switching at a limit: `on`, `available` (a router service is
  recorded), `provider` and `providerName` (the one provider it switches
  within, Claude Code; no other provider's accounts are covered), `accounts`
  (how many of that provider's accounts it switches between), `text` (what it covers and its order, what is missing to turn it
  on, or that turning it on also installs or repairs the router service) and `problems` (subscriptions the router cannot read,
  a router that is not answering, or a front that belongs to another router folder or does not say which
  it serves). `accounts.providers` has one entry per
  provider: `switch` (`studio` where Studio can turn subscription switching on,
  Claude Code; `cli_only` where only `router on --codex-home` can, Codex;
  `none` elsewhere, and `none` for every provider on a build where router
  switching is not available, such as Windows), `inUse` (account ids, empty when unknown), `inUseBasis`
  (`router`, `loops`, `loops_and_router` or `unknown`), `servedByRouter` (the router's
  last answer, one of `inUse`), `next` and `nextState` (`account`, `none`
  or `unknown`), `nextBasis` (`router` for the router's own answer, `order` for the
  first account with room in the person's order), `skipped` (used-up account ids passed over, still in their
  place), `unknown` (the provider's loops whose account is unknown: `loop`, `reason`, the
  code `accounts use --json` gives such as `read_pending`, `bb_unreachable` or `no_entry`,
  a short `label` and a `detail` sentence), `noLoops` (true only when every loop was
  read and none runs on that provider) and `text` (with the age of each observation and of the router's answer, or the
  reasons counted when nothing is in use). An account in use or next carries `use` (`in_use` or
  `next`); the order of `items` is the person's and never changes for it. See
  [in use and next](accounts.md#in-use-and-next-on-studios-accounts-page).
- **`POST api/v2/accounts/prepare` and `confirm`:**
  - `{"action": "set_subscription_switching", "enabled": true|false}` —
    person-only. `prepare` is refused when the core runs inside a BB thread or
    a supervised session, and so is `confirm` when turning on. `prepare` lists
    what changes and changes nothing: turning on first installs or repairs the
    router service when it is missing, broken, set up without TLS, does not answer or runs a
    replaced binary (naming install or repair, the executable, the loopback
    address and the accounts catalog), then points the Claude Code settings at
    the local router; turning off points them back at the provider's own
    address and leaves the service installed. `prepare` is refused when
    switching is already in that state, cannot be turned on, the recorded
    service has its own upstream, the port is held by another program, or the
    core is a build inside a Git checkout or Go's build cache. `confirm` asks for a review again when
    any value it would act on changed since `prepare`: the subscriptions, their
    order, the settings file, install or repair, the executable, the port or
    the catalog. A setup that fails or does not answer is taken down again, and
    a failed repair puts the previous service back. It never touches a running
    session.
    When this computer's default Claude Code login is not an account and
    adding it would make at least two subscriptions, `prepare` returns
    `result.outcome` `needs_default_login` instead of `refused`, before it
    counts subscriptions. When that login is an account but not in the
    router's set, and adding it would make at least two in the set, it returns
    `needs_router_set`. Neither text names a terminal command. For
    `needs_default_login`, `result.text` is the one-line question, `result.lines`
    has two entries (`Login folder: <path>`, then a note that no sign-in check
    runs), and `result.choices` lists the Claude Code accounts with a login
    folder of their own (`id`, `label`) that the person can pick as the
    default login. While either step is missing, `accounts.switching.text` is
    a short state, `Off · 1 step left: name the default login` or
    `Off · 1 step left: add <account> to the router's set`.
  - `{"action": "add_default_login", "label": "<name>"}`,
    `{"action": "add_default_login", "account": "<id>"}` and
    `{"action": "add_to_router_set"}`: person-only, with the same refusals as
    turning switching on. With `label`, `add_default_login` adds a Claude Code
    entry with selection `inherited` under that name, reading no credential.
    With `account`, it adds no entry: it marks that listed account
    (`defaultLogin` in the catalog) as the subscription the default login is
    signed in to, so switching treats the two as one subscription. Only an
    account from `result.choices` is taken, never both `label` and `account`,
    and never while another account is marked or an `inherited` Claude Code
    account exists. Either form adds the account to the router's set when the
    router keeps one. `add_to_router_set` adds the existing default-login
    account to the set. Each is refused when switching no longer needs it.
    `add_default_login` returns `name_refused` for a name that is empty, over
    120 bytes, padded with spaces or taken, and `refused` (naming the setting
    or variable, never its value) when a login setting or variable can choose
    that login. When the entry is added or marked but the router's set cannot
    be written, `confirm` returns `added_not_in_set`. `label` and `account`
    are accepted only on `add_default_login` `prepare`. None of them turns
    switching on.
  - `{"action": "set_default_login"}`,
    `{"action": "set_default_login", "account": "<id or handle>"}` and
    `{"action": "clear_default_login", "account": "<id or handle>"}`:
    person-only, refused inside a BB thread or a supervised session, and only
    while an account is marked. Without `account`, `set_default_login` changes
    nothing and returns `result.outcome` `choose_default_login` with the
    question, the same two `lines` and `choices` (the other Claude Code
    accounts with a login folder of their own). With `account`, it moves the
    mark to that account; `clear_default_login` names the marked account and
    removes the mark, writing the lowest accounts-file schema the remaining
    accounts need. Both ask for a review again when the mark or any account
    changed since `prepare`. Clearing while switching is on leaves sessions on
    the default login without switching until it is named again.
  - `{"action": "set_default_route_order", "enabled": true|false}` — person-only;
    toggles `account-routing.json` and, when enabling, previews and projects the
    current account order onto `routes.yaml` for bound routes.
  - `{"action": "set_account_order", "ids": [...]}` — person-only; saves
    `display-order.json` and, while `defaultRouteOrder` is enabled, atomically
    previews and updates `routes.yaml` with affected following loops listed.
  - `{"action": "set_account_reserve", "account": "<handle>", "reservePercent": 0..50}` —
    saves per-account personal usage reserves (5% steps) in
    `account-reserves.json` with a bounded 20-entry audit trail; lowering a
    reserve is person-only, while raising is permitted in `--allow-changes` mode.
    `confirm` applies the change only if, under the reserves lock, the reserve
    is still the value `prepare` read; otherwise it returns `review_again` and
    changes nothing. Studio's Accounts page calls `prepare` and then `confirm`
    when the person lets go of the slider, with no dialog, one save at a time
    per account, and never confirms a review that a newer value replaced. It
    does the same for `set_account_order` while `defaultRouteOrder` is off;
    while it is on, reordering opens the review.
    Turn-boundary personal reserve enforcement is merged in supervision (`#913`,
    fixture-tested).
  - `{"action": "refresh_quota", "account": "<handle>"}` — strictly local
    person-only; `prepare` returns a short one-sentence `preview.summary`
    naming the account and CLI context, the concise reviewed CLI context line
    in `preview.lines`, and longer caveats in `preview.details`, and `confirm`
    (`{"action": "refresh_quota"}`) runs the existing reviewed quota-read flow
    once for that selection.
  - **`POST api/v2/accounts/refresh`:** accepts `{"account": "<handle>"}` with
    `X-Keepgoing-Form: <Info.form>` and runs the same read-only, model-free
    quota refresh in one click without a `prepare` / `confirm` modal. Strictly
    local person-only with `--allow-changes`, subject to the same `403` / `404`
    / `400` guards as `refresh_quota` below.
  - **`POST api/v2/accounts/check`:** accepts `{"account": "<handle>"}` with
    `X-Keepgoing-Form: <Info.form>` and runs the same check as
    `check_sign_in` in one click, without a `prepare` / `confirm` review: the
    provider's own status command, once, in this Studio's environment. It
    signs nothing in or out, reads no credential and refreshes no quota; for
    Claude Code it records a fingerprint of the login that answered. The
    result is `done` only when the provider reported a login and, for Claude
    Code, that login was recorded; `failed` when the provider reports no
    login; `uncertain` when it did not say whether, or which account; nothing
    is recorded in either case. Strictly local person-only with
    `--allow-changes`, with the same `403` / `404` / `400` guards as
    `accounts/refresh`.
  - `{"action": "review_selection", "account": "<handle>"}` — strictly local
    person-only; `prepare` returns the same review the panel shows (the
    selection is rebound, unchanged, to this Studio's startup environment; no
    provider is queried), and `confirm` (`{"action": "review_selection"}`)
    publishes a new selection revision once. It fixes `needs_review`. It does
    not fix `program_missing`: when the selected program is gone, `prepare` is
    refused; use `use_current_program`.
  - `{"action": "use_current_program", "account": "<handle>"}` — strictly
    local person-only, Claude Code and Codex only. For Codex, `prepare` finds
    the standalone launcher (a `codex` link on this Studio's `PATH`, or
    `~/.local/bin/codex`, that goes through `current` in
    `.codex/packages/standalone`, or Homebrew's own `bin/codex` link to its
    cask, in its default prefixes) and checks no signature or minimum
    version, and the preview shows where the program and launcher are; the
    rest is the same. For Claude Code, it finds the
    launcher (a `claude` link on this Studio's `PATH`, or
    `~/.local/bin/claude`) and offers it only when the build it names is one
    the usage reader would run: a supported version carrying Anthropic's code
    signature. Otherwise it is refused and names the build, or says that the
    version could not be read. A selection that
    names a versioned file in the standard layout follows the launcher on its
    own and is not `program_missing`, so this is for a program outside that
    layout.
    `confirm` uses the program the review named, or asks for a new review.
    For Claude Code the preview is path-free: the old program's version,
    whether it is still installed, and the launcher's current version. `confirm`
    (`{"action": "use_current_program"}`) makes the same change as
    `looptender accounts update --cli` with the launcher, pinned to the
    reviewed revision: provider, label, mode, account directory and working
    directory stay, the selection is rebound to this Studio's environment,
    and the sign-in check then runs once. No login, credential read or model
    request. Later Claude Code updates are followed through the launcher.
  - `{"action": "clear_account_hold", "account": "<account>"}`,
    `{"action": "clear_provider_restriction", "provider": "<provider>"}` and
    `{"action": "narrow_provider_restriction", "provider": "<provider>", "account": "<account>"}`:
    strictly local person-only (`403` otherwise). They act on an entry of
    `accounts.holds`, with `provider` and `account` as it gives them, make the
    same change as `looptender accounts clear-hold`,
    `clear-restriction` and `narrow-restriction --account`, and resume no
    loop. `prepare` changes nothing and names the loops that wait. An account
    that is no longer in the catalog can still be cleared. `prepare` is
    refused while either hold record cannot be read, and narrowing is refused
    whenever `can` does not list `narrow`. `confirm` carries only the action.
    It compares the hold with the reviewed one under the record's lock and
    returns `review_again`, changing nothing, when the hold is gone, was
    recorded again or names other evidence or accounts.
  - `{"action": "keep_usage_updated", "account": "<handle>"}` — strictly local
    person-only; the panel's **Poll usage…** grant for this
    selection. It also restarts updates that stopped after failed reads,
    unless the stop is one that cannot heal; then it is not offered. Any
    usage read for the account that works clears a stop of either kind.
  - `{"action": "pause_usage_updates", "account": "<handle>"}` — strictly local
    person-only; reuses the panel's **Pause polling…** review and guards.
    `prepare` writes nothing, explains that automatic usage updates (including
    default-on updates) are turned off until re-enabled while saved evidence
    retains its original timestamps, and returns a single-use 2-minute review
    token (`confirm: "Pause usage updates"`). `confirm`
    (`{"action": "pause_usage_updates"}`) updates private polling state to
    pause automatic updates for the account while leaving saved quota evidence
    and timestamps intact; re-enabling via `keep_usage_updated` continues to
    work cleanly. Studio UI wiring is adopted from v0.6.0
    (fixture/E2E-tested); live browser click-through acceptance remains open.
  - `{"action": "check_sign_in", "account": "<handle>"}` — strictly local
    person-only; runs the provider's own status command once (the panel's
    check), recording whether it reports a login.
  - `{"action": "reauth", "account": "<handle>"}` — strictly local person-only;
    `prepare` returns a short one-sentence `preview.summary` naming the account
    and CLI context, the concise reviewed CLI context line in `preview.lines`,
    longer caveats in `preview.details`, and `preview.attemptId`, and `confirm`
    (`{"action": "reauth"}`) starts the existing isolated provider sign-in flow
    and returns both `result` and `connect` (`id`, `accountId`, `provider`,
    `state`, `expiresAt`, optional `authorizationUrl` for Codex, and optional
    `signInURL`). `connect.signInURL` is the provider's sign-in address, held
    in memory only while `state` is `waiting` (cleared on completion,
    cancellation, or expiry, and never written to logs, audit files, or disk).
    For Codex it is the `authUrl` the app server returns. For Claude Code, the
    sign-in runs with a private stand-in for the system `open` command first on
    its `PATH`, so no browser opens by itself; the address Claude Code hands to
    that command (a validated `claude.com` or `claude.ai` authorize address
    whose return is `http://localhost:<port>/callback`, with that port
    listening in the started Claude Code process) becomes `signInURL`. One
    address is accepted per attempt; another write fails the attempt with
    `reason` `sign_in_address_rejected` and clears `signInURL`. Confirming a
    new `reauth` for the same account cancels a waiting one (`reason`
    `superseded`).
    Both addresses return to the local sign-in process, so they work in any
    browser or browser profile on the same computer. After a verified sign-in
    the account's sign-in is checked once and, where a model-free usage read
    exists, its usage is read once, so default usage updates can start without
    another click. Poll or cancel
    the owned attempt with `POST api/v2/accounts/reauth/status` or `POST
    api/v2/accounts/reauth/cancel` carrying `X-Keepgoing-Form: <Info.form>` and
    `{"account": "<handle>", "attemptId": "<id>"}`.
  - `{"action": "connect_another_account", "provider": "<codex|claude-code>", "label": "<label>"}` —
    strictly local person-only; starts the isolated provider sign-in flow to add
    a new `explicit_directory` account with the reviewed label. `prepare` checks
    provider eligibility (`codex` on macOS/Linux, `claude-code` on macOS arm64;
    `antigravity` and other providers are refused), environment isolation, label
    validity (plain text up to 120 UTF-8 bytes, no leading/trailing spaces,
    case-insensitively unique, and within the catalog entry limit), and CLI
    digest admission (reusing an eligible catalog entry for that provider as a
    template when present, or discovering the provider CLI on `PATH` otherwise).
    The Studio form trims the label before measuring its UTF-8 length. If it
    exceeds 120 bytes, the form keeps the input for editing and sends no
    prepare request. Direct API callers must supply the trimmed label.
    When the catalog already holds an account for that provider, `preview.lines`
    includes a caveat noting that account identity is not verified as distinct
    and that plan terms apply to each subscription. `confirm`
    (`{"action": "connect_another_account"}`) re-verifies selection and label
    availability, acquires the selection check guard, enforces the 10-minute
    attempt lifetime and per-panel attempt cap, and returns both `result` and
    `connect` (`id`, `accountId`, `provider`, `state`, `expiresAt`, optional
    `authorizationUrl` for Codex, optional `signInURL`, and `connectedAccountId`
    once `state` reaches `connected`). Poll or cancel the owned attempt with
    `POST api/v2/accounts/connect/status` or
    `POST api/v2/accounts/connect/cancel` carrying `X-Keepgoing-Form: <Info.form>`
    and `{"provider": "<codex|claude-code>", "attemptId": "<id>"}`. Attempts
    started by `reauth` cannot be inspected or cancelled through `connect/*`.
    `GET api/v2/snapshot` exposes `accounts.connectProviders` with the
    providers eligible on this device (`codex` on macOS/Linux, `claude-code` on
    macOS arm64; omitted when unavailable), which Studio uses to offer the
    **Connect account…** action. Studio UI wiring is adopted from v0.6.0
    (fixture/E2E-tested); live browser click-through and live acceptance
    against a real provider sign-in remain open.
  - `{"action": "remove", "account": "<handle>"}` — strictly local person-only;
    reuses the panel's catalog-removal review and guards. `prepare` writes
    nothing, explains that only the catalog entry in `accounts.json` is removed
    while provider credentials, sign-ins, config directories, and files on disk
    stay untouched, marks any registered loop route references (or an
    incomplete registry read) as a caveat, and binds the 2-minute single-use
    review token to the entry's exact revision. `confirm`
    (`{"action": "remove"}`) acquires the account's check guard (refusing while
    a check or quota refresh is running), verifies the revision under the
    catalog lock (refusing with `retry: true` if the entry changed since
    `prepare`), removes only the catalog entry, and leaves loop configurations
    and credential files untouched. Studio UI wiring is adopted from v0.6.0
    (fixture/E2E-tested); live browser click-through acceptance remains
    open.
  - **Guards for `refresh`, `refresh_quota`, `review_selection`, `use_current_program`, `keep_usage_updated`, `pause_usage_updates`, `check_sign_in`, `reauth`, `connect_another_account`, and `remove`:** never auto-run on
    `GET`; `refresh`, `prepare`, `confirm`, `reauth/status`, `reauth/cancel`,
    `connect/status`, and `connect/cancel`
    return `403` with an actionable plain-text explanation for any non-person
    session (BB thread, supervised loop, `--studio-dir`, read-only, or
    controls-only panel) and for any remote Studio request (`POST
    /api/v2/accounts/...` returns `403` on the remote listener). An unknown
    account returns `404`. A missing or mismatched `X-Keepgoing-Form` header on
    `refresh`, `prepare`, `reauth/status`, `reauth/cancel`, `connect/status`,
    or `connect/cancel` returns `403`; a
    reused, expired, cross-session, or mismatched-action token on `confirm`
    returns `outcome: "review_again"`.
- **`POST api/v2/loops/<key>/prepare` and `confirm`:**
  - `{"action": "own"}` and `{"action": "follow_standard"}` — person-only;
    switches a loop between its own `fallbacks.yaml` and `loop.routes: standard`
    using the existing `routes own` / `routes follow-standard` rules.
  - `{"action": "move", "route": "<candidate id>"}` — person-only, local
    only; asks the loop to move to one of its enabled fallback routes on its
    next check ([design](design/person-move.md)). The review states the route
    it leaves, whether a new BB thread is started (with the loop's count and
    cap), the thread is switched in place or the route's own session is
    briefed, and that the move is dropped if stop, pause or a hold comes first
    or it waits more than 30 minutes. When a move is already waiting, the
    review says it replaces it. Conditions the panel can see now (stop,
    pause, hold, an observed-only current route, unknown or disabled route,
    already there, a declined route, a
    conversation creation with an unknown outcome, the new-thread cap and
    spacing) refuse the review with the reason and "Nothing was asked.";
    `confirm` checks them again and returns `review_again` if the loop's
    route, the target's mode, the number of BB threads the loop has started
    or the move already waiting changed. Confirm writes `move-request.json` in
    the loop's state directory and nothing else. `primary` is not a target,
    and any other field, an empty route or one over 128 bytes is a `400`.
  - `{"action": "open_pause"}` — person-only, local only; pauses a headless
    loop with the fixed note that a person has its session open, so it does
    not wake while they have it open ([open a loop's session](open-session.md)).
    A running turn is not stopped. Only a loop that is not held and has no note
    of its own is paused; a loop already held is refused with "already" and
    opens on that hold, and a loop with a note is refused, so nothing is
    overwritten.
  - `{"action": "open_hand_back"}` — person-only, local only; lifts only the
    pause and note `open_pause` added, while the note is still that fixed
    note. Any other hold stays and the result names it. Refused when there is
    nothing to hand back.
  - `{"action": "open_session", "way": "<way id>"}` — person-only, local
    only; opens the loop's saved session in a provider's app (`claude-desktop`
    or `codex-app`, each only when the runner recorded the session in the
    default config folder) on this computer. Studio never opens a terminal: a
    terminal way is refused with "copy the command". Every way lets a person
    type, so a way is allowed only while the loop is held and no turn is
    running; one whose `allowed` is false is refused with its note. The review
    repeats the way's evidence when it is unverified; `confirm` checks again
    and returns `review_again` if the saved session changed. Any other field,
    or a way id outside the provider table, is a `400`.
  - `{"action": "move_to_options"}` — person-only, local only, `prepare`
    only; replies with `moveChoices`: the loop's `current` provider, model and
    reasoning, and `providers` (`claude-code`, `codex`), each `available`
    when BB's model list could be read, with `models` (`id`, `name`,
    `default`, `efforts`). Refused for a loop whose first route is not a BB
    thread or that follows the standard route list. Writes nothing.
  - `{"action": "move_to", "provider": "codex", "model": "<id>",
    "reasoning": "<effort>", "permissionMode": "accept-edits"}` — person-only,
    local only; moves a BB loop to a new BB thread on another provider
    ([design](design/person-move.md#moving-to-another-provider-in-bb)). The
    review names the route it adds (or the existing one it uses), that the
    thread is started in the same BB project and environment with the
    handoff brief as its first message, that a person's move does not count
    toward `max_new_threads` but toward its own `max_person_threads` (with
    how many are used), keeps the hour's spacing and the unknown-outcome
    hold, and the ordinary move lines. Confirm runs the move's check again
    with the planned route and writes nothing if it refuses; otherwise it
    issues the move (a grant in the panel's state directory, then
    `move-request.json`), then writes the route, and withdraws the move if
    the route write fails. Refused while the loop's current route is not a
    BB thread. `permissionMode` defaults to `accept-edits`; any other field,
    an unknown provider or an unlisted model or effort is a `400` or a
    refusal.
  - `{"action": "renew_person_moves"}` — person-only, local only; sets the
    count of threads started by a person's move back to 0 (and replaces a
    count that cannot be read). The review gives the count and the cap;
    confirm returns `review_again` if the count changed. Any other field is
    a `400`.

Remote devices (via `looptender studio remote`, off by default; see
[Studio from your phone](studio-remote.md)): session-only actions (`pause`,
`stop`, `work-deny`, `work-interrupt`) require an authenticated remote session;
step-up actions (`resume`, `work-approve`, `work-reply`, `work-queue`,
`work-checkpoint`) add a `challenge` on `prepare` bound to the review's digest,
session, target and action, and `confirm` must carry a user-verified WebAuthn
assertion over it from a passkey registered in a local session. Grants, pairing,
account and route changes, and launching new lanes are refused remotely. See
[presence-bound approvals](design/own-interface.md#presence-bound-approvals).

## Memory (read-only)

The documents behind the Memory page of Looptender Studio. The panel serves
them from the existing Cortex code: search reads and ranks files as
`cortex recall --query` does, typed records are read from files of up to 2 MiB
and evaluated as `cortex records` evaluates them, and `due` uses `cortex due`
at a wake. What could not be read is
[said, not left out silently](#records-that-could-not-be-read). Nothing here
adds search or writes.

All six are `GET` only, behind the same guard and session as the rest of
`api/v2`; a `POST` to any of them is a `405`. None writes, and none returns transcript text or prompt
text or a host path of its own; `file` is a name within the store, and
`memory/shared` passes on paths written in the rules text, shortened as
described under [Shared rules](#shared-rules).

Which store: the core collects every distinct Cortex memory directory named
across registered loops, including one whose folder is absent now, derives a deterministic slug (deduped
with `-2`, `-3`, …) and display name, and never returns host paths.
`GET api/v2/memory/index` includes `store.slug` and `stores` (`[{slug, name},
…]`) so Studio can switch between project memory stores. Every memory path
accepts `?project=<slug>` (or `?slug=<slug>`), defaulting to the first project
in sorted slug order when omitted. An unknown or invalid slug returns `404`
("No such memory store."); when no loop names a store, every memory
path except `memory/shared` returns `404` ("No memory store is named.").
Studio's due badge reads the default store. It is hidden when that read says
there is no store, or no such store, and shows "?" when the read failed. Ask's
memory tools read the default (first sorted) store when multiple projects
exist.
[Not there, or not read](#not-there-or-not-read) says when a store cannot be
read instead.

Record ids follow `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$` (`memoryRecordId` in
the schema). A request for `record/<id>` with any other id, including one
containing `/` or starting with `.`, is a `404` and never reaches the file
system, so `..` cannot name a file outside the store.

| Path | Document | What |
| --- | --- | --- |
| `/s/<segment>/api/v2/memory/index` | `memoryIndex` | the store's name, record count and reach, and the `MEMORY.md` index lines |
| `/s/<segment>/api/v2/memory/recall?q=…` | `memoryRecall` | records ranked as `cortex recall` ranks them, with kind, status (`current` or `superseded`), summary, file and time |
| `/s/<segment>/api/v2/memory/due` | `memoryDue` | obligations as `cortex due` lists them: `state` `due` or `upcoming`, a short `label`, the `trigger` in words, and the `actions` a person could confirm; `firedAt` is in the schema but this build never sends it, because the core records no fire time |
| `/s/<segment>/api/v2/memory/decisions` | `memoryDecisions` | the most recent current decisions, newest first |
| `/s/<segment>/api/v2/memory/record/<id>` | `memoryRecord` | one record: claim, the person's words, provenance (source, time, author, file, digest), what it supersedes, what supersedes it, and related records |
| `/s/<segment>/api/v2/memory/shared` | `memoryShared` | the shared owner rules beside the Cortex projects folder, one entry per numbered rule, with the revision, the file's modification time and each project's latest read receipt ([below](#shared-rules)) |
| `/s/<segment>/api/v2/memory/imports` | `memoryImports` | context imports for the project: each run's state and counts, each proposal of a run still being reviewed, and each of the project's loops with whether it can take an import request ([below](#imported-memory)) |

### Not there, or not read

Studio drops what it showed when the core says a thing is not there, and keeps
it, marked as not current, when a read failed. The core therefore gives one of
these answers, always as a `404`, only after it read everything that could
hold the thing:

| Text | Meaning |
| --- | --- |
| `No memory store is named.` | every registered loop was read and none names a store |
| `No such memory store.` | every registered loop was read and none names this store, or the slug is not a valid one |
| `No such record.` | the store has no record or searchable note with this id |
| `No shared rules file.` | the folder was reached and the file is not in it |
| `No such lane.` | the loop is not registered, its lane records were read and this lane is not in them, or the key or lane id is not a valid one |

Studio compares these texts exactly. They are part of the contract, listed
together in `cmd/looptender/studio_answers.go`, and a test pins them. For a
store that is not there, the Memory page shows one line saying so, with a link
to Memory when other stores are named. For the shared rules file it says that
there is none, and for a lane that Looptender has no record of it now. It
offers no **Try again** for any of these. A lane's report follows the same rule
with its own two texts ([a lane's files](#a-lanes-files)).

A failed read is a `503` with its own text: `The memory store cannot be
read.`, `The shared rules file cannot be read safely.` or `The lane record
cannot be read.` None names a path. For memory stores:

- A named store whose folder is absent or cannot be used is a failed read: a
  person linked it and has not unlinked it. It stays in `stores` and keeps its
  slug.
- The link is in the loop's state folder, so a store is still read when the
  loop's configuration cannot be. `memory/imports` needs the configuration and
  answers that the store cannot be read.
- When a loop's link cannot be read, or a loop has no link and a configuration
  that cannot be read, a store that is not found "cannot be read". Stores named
  by other loops still answer by slug.
- The default is the first named store, whether or not it can be read, so
  another project's memory never takes its place while its folder is away. When
  a link is there but cannot be read, any store could be the first, and the
  default cannot be read either. A loop with no link does not block the
  default: otherwise one registration left behind by a deleted folder would
  close it for every project.

What the store holds: each Markdown note without a `cortex-record` fence is
one record (a note that only mentions the word stays a note), with the id of
its path inside the store (`/` becomes `.`, `.md` dropped, so
`notes/preferred-routes.md` is `notes.preferred-routes`). When that id is
already a typed record's id or an earlier note's (`a.b.md` and `a/b.md`), the
later note gets the first free `-2`, `-3`, … suffix, in path order, so no note
or record hides another. Its front matter `name`, `description` and `type`
give its title, summary and kind (`note` when there is no type), and its
file's modification time gives its time. Each typed
`cortex-record` is one record with its own id; a `person_decision` is shown
with kind `decision`, and a record is `superseded` when its status says so or
a later record supersedes it. `decisions` lists current `person_decision`
records. `due` lists open obligations that fire at a wake as `due`, and open
obligations that fire on a path or command as `upcoming`. Index lines are the
`MEMORY.md` links that name a note inside the store; links elsewhere are left
out.

Example `memory/index`:

```json
{
  "schemaVersion": 2,
  "readAt": "2026-12-07T09:00:00Z",
  "store": { "name": "example-project", "records": 7, "reach": "loopback" },
  "file": "MEMORY.md",
  "entries": [
    { "id": "calm-by-default", "title": "Calm by default", "line": "owner 2026-12-01: brand blue for facts; amber only when you must act" }
  ],
  "omitted": 0
}
```

- `store.reach` is `loopback` while memory can only be read on the device
  itself. A remote read would need a passkey sign-in and would say `remote`.
- An unknown record id is a `404`. A `q` longer than 200 bytes may be cut on a
  character boundary.
- Lists are capped; `omitted` says how many were left out.
- `actions` on a due item (`resolve`, `defer`) are listed, not offered: there
  is no `POST` for them. Until the core has a person-confirmed action for a
  memory change, Studio shows them as "confirm on your device" and changes
  nothing.

### Records that could not be read

`memory/index`, `memory/recall` and `memory/decisions` carry `unread` when
something was left out, and omit it when everything was read:

```json
{
  "unread": [
    {
      "code": "unsupported_schema",
      "project": "example-invoices",
      "files": 3,
      "refusedFiles": 1,
      "file": "later.md",
      "recordsLeftOut": true,
      "text": "Records in example-invoices are not shown: 1 of its 3 record files cannot be read, \"later.md\" (unsupported_schema: a record uses a record version this build does not read; a newer Looptender may read it). Decisions, due items, search and the record count leave out all of this project's records, because an unread record could replace one of them."
    }
  ]
}
```

| `code` | When | Effect |
| --- | --- | --- |
| a [record refusal code](cortex-records.md), such as `unsupported_schema` or `malformed_json` | the record check refuses a record, or the records as one set (more than 32 record files, for example) | `recordsLeftOut` is `true` |
| `memory_scan_incomplete` | a file or folder could not be read, a file is over 2 MiB, or there are more than 512 memory files | `recordsLeftOut` is `true` |
| `byte_limit` | files over 256 KiB, or past the 8 MiB that search reads in total | `recordsLeftOut` is `false`: their typed records are still read and counted, but `recall` does not search the files, and `index` does not count or list the plain notes among them |

- With `recordsLeftOut`, every typed record of the project is left out, not
  only the unread one. The unread record may supersede or conflict with any
  other, so showing the rest could present a superseded decision as current.
  Plain notes are still listed, searched and counted, so `store.records` is
  then a count of notes only.
- `files` is how many files are affected: all the project's record files when
  a refusal leaves them out, otherwise the files that were not read. It is
  absent when unknown. `refusedFiles` is how many of them are refused on their
  own for this code, and `file` names the first, inside the store; both are
  absent when each file is valid alone. The number of unread records is not
  given, because reading stops at the first one refused.
- `text` is a complete sentence to show as it is.
- `memory/due` answers `503` with the same text when records are left out, and
  so does `memory/record/<id>` for an id that is no note.
- Studio's Memory page shows a short line above the search box for each thing
  left out, with `text` under **Details**. When records are left out, the page
  counts notes only and says that decisions are not shown and records were not
  searched. A `byte_limit` notice on `recall` is shown under the results.
- `unread` is in the [schema](studio-api.schema.json). An older core omits it.
- A read that fails outright is a different case. Studio then names the list it
  could not read, shows the error text with **Try again**, and never says that
  the list is empty. After an earlier good read it keeps that index, due,
  decisions, imports or shared rules list, marked "Not current", in its own
  process memory until it stops. An answer that says a thing
  [is not there](#not-there-or-not-read) is no failed read: Studio says so and
  drops the list it kept.

The `cortex` commands are unchanged: they refuse the whole input.

### Imported memory

`memory/imports` reads a project's [context imports](cortex-import.md) from
its staging folder and the loops' `context-import.json` records. It writes
nothing. It computes the check itself on every read and never reads a check
or review file from the staging folder; review decisions come from the
person's own record outside it. A run's `state` is `requested`, `writing`
(carried, the conversation has until the loop's next wake), `not_sent` (the
loop moved to another conversation before the wake), `not_written`,
`to_review` or `reviewed`. Items are listed only for runs in state
`to_review`. An item's `state` is `to_review`,
`accepted`, `rejected` or `check_rejected`; a `check_rejected` item carries
only reason codes, never the proposal's text. `loops[].refusal` is the reason
a loop cannot take a request now (one import already pending, the daily cap,
no conversation, or Windows, where imports are
[not supported](cortex-import.md#asking-for-it)).

While a run is `to_review`, the document also has `unread` when the check did
not compare its proposals with all of project memory. The entries have the
shape described [above](#memory-read-only), with `code` `memory_scan_incomplete`,
`byte_limit` or `file_limit` and `recordsLeftOut` `false`. With
`memory_scan_incomplete`, `prepare` and `confirm` refuse to accept anything and
say why; rejecting works. The accept review's lines carry the same `text`.
Studio shows `unread` above the list and offers no **Accept** with
`memory_scan_incomplete`. See
[When not all memory was read](cortex-import.md#when-not-all-memory-was-read).

A person's local Studio session changes imports through
`memory-imports/prepare` and `memory-imports/confirm`, like
[schedules](#schedules):

1. `POST api/v2/memory-imports/prepare` with `X-Keepgoing-Form: <Info.form>`
   and a `memoryImportActionRequest`: `{"action": "accept"|"reject",
   "project", "run", "name"}`, `{"action": "accept-remaining", "project",
   "run"}` or `{"action": "request", "project", "loop"}`. Any other field, or
   a field that does not belong to the action, is a `400`. The reply is a
   review or a `refused` result.
2. `POST api/v2/memory-imports/confirm` with `X-Keepgoing-Form:
   <Preview.form>` and the same body. The single-use form is bound to the
   session, the request and a 2-minute expiry, and to the content digest of
   every record the review showed, which the review's lines include with the
   record as it would be written. When any record changed, the reply is
   `review_again` and nothing changes; accepting writes exactly the records
   that were shown.

Both refuse with `403` a read-only panel, a controls-only panel, a BB thread
or supervised loop caller, a session that is not a person's, and a remote
device. `POST api/v2/memory/imports` is a `405`, like the rest of
`memory/`. Accepting writes the record rebuilt from the proposal's parsed
fields into the memory directory and never overwrites a note; proposals
linked by `supersedes` or `conflictsWith` are accepted or rejected together; the `MEMORY.md` index line is returned in the result's
text, not written.

### Shared rules

The rules a person keeps for every project live in one file,
`shared/memory/RULES.md`, beside the Cortex `projects/` folder (on macOS and
Linux, `~/.config/looptender/shared/memory/RULES.md` by default, under
`$XDG_CONFIG_HOME` when set, next to `LOOPTENDER_CORTEX_ROOT` when set, or in
Application Support on macOS when the Cortex registry lives there).
`memory/shared` reads it read-only, with the same reader as `cortex recall`:
no symbolic link from the Cortex root's parent folder down to the file
(folders above it are resolved first, as for `cortex recall`), a regular
file, at most 256 KiB. It ignores `?project=`. Any Studio session can read
it, and so can a device signed in through `looptender studio remote`; no
Ask tool reads it.

- `title` is the first `# ` heading; `revision` and `revisedOn` come from a
  `Revision: <n> — <YYYY-MM-DD>` line; `intro` is the text before the first
  rule or `##` heading.
- Each line `<n>. **<title>** <text>` starts a rule; the rule runs to the next
  rule or heading. `summary` is its first sentence. At most 64 rules are
  sent; `omitted` counts the rest.
- In the intro and the rules, a path inside the folder that holds `projects/`
  and `shared/` loses that folder (`projects/example/memory/notes.md`), and
  any other path inside the home folder starts with `~/` instead. Other
  absolute paths, outside the home folder, are sent as written.
- The title and each rule's title are cut at 200 bytes, the revision at 32,
  and the intro and each rule's text at 4096, on a character boundary.
- `receipts` is present when the first project store, in slug order, that
  holds a readable `shared-owner-rules-record.md` has one. Each line
  `- <revision> — <project> <thread id> — <YYYY-MM-DD>…` (the thread id
  optional) is a receipt; the
  document keeps each project's latest and drops thread ids.
- No file is a `404` ("No shared rules file."). A file that cannot be read
  safely (a symbolic link on the path, even to a folder that is gone, not a
  regular file, or over 256 KiB) is a `503` ("The shared rules file cannot be
  read safely."). So is a Cortex folder that cannot be used, or one set with
  `LOOPTENDER_CORTEX_ROOT` that is absent.
- The file does not belong to a project, so `memory/shared` answers even when
  no loop names a memory store; the "No memory store is named." rule above
  applies to the other five paths. Receipts then are left out.
- On macOS this is the folder `shared-rules set` allows
  (`~/Library/Application Support/looptender/shared/memory/`) only when the
  Cortex registry lives in Application Support; otherwise Studio shows a
  different file from the one a loop names.

On `memory/index` and `memory/record`, links to the file are marked instead
of shown as paths; `recall`, `decisions` and `due` summaries keep the path as
written. The `MEMORY.md` line
that links to the shared rules file is left out of `entries` and sent as
`sharedRules` (`{title, line}`) on `memory/index`. A record whose claim or the
person's words name the file gets `sharedRules: true`, and the path (or a
Markdown link to it) reads `shared/memory/RULES.md`, which Studio turns into a
link to its Shared view.

This is a Studio read of Cortex memory. It is separate from the per-loop
[shared rules record](shared-rules-record.md) pointer, which supervision still
never opens.

In-process, a core that serves these also implements Studio's optional
`MemoryBackend` interface (`MemoryIndex`, `MemoryRecall(q)`, `MemoryDue`,
`MemoryDecisions`, `MemoryRecord(id)`) and `MemorySharedBackend`
(`MemoryShared`), each returning the document's JSON.

## Device activity

From v0.6.0, `GET api/v2/activity` reads the current device's
registered loops in a local Studio session, including read-only
sessions. It takes no query parameters. Identifiers can stay hidden.
Remote Studio, shared snapshots, events and cloud reports omit this read.
Read it after the page has loaded, at most every ten minutes while Overview
is open. Do not save its result in browser storage.

The `deviceActivity` response (schema 2, at most 512 bytes) covers the
seven UTC dates from midnight at `from` through `readAt`. Show both
`counted` and `registered`. Paused, inactive and archived loops remain in
scope while registered. An absent or unreadable history contributes
nothing to either `counted` or the totals. A valid empty history counts.
Zero registrations means an empty inventory. When `counted` is zero,
`counts` is absent and totals are unavailable.

Otherwise `counts` contains checks that sent nothing (`silent`), wakes
withheld (`withheld`, a subset of silent checks), messages sent (`sent`)
and session resets (`resets`). With `activityPartial`, the first three
counts are lower bounds. With `resetsPartial`, the reset count is a lower
bound. Describe partial zeros as zero recorded. A saved daily summary can
restore activity counts even when some reset records are missing. These
figures cannot establish token use, cost or savings.

The read checks the registered name and resolved state folder against
the loop configuration. It skips invalid bindings, unreadable control
records, pending transfers and mismatched BB targets. It reads recorded
history independently of whether a route can currently run. It never
needs to load a fallback list or contact a provider. The response contains
no individual loop, account, route, prompt or context details.

One scan runs at a time. A busy scan, a registry that changes or cannot be
reconfirmed, or a changed contributing binding returns 409. An
unavailable initial inventory, expired
scan or unsafe count returns 503. Show no totals then, and wait at least a
minute before another read. Checks before
and after reading are point-in-time observations. Files can change
between checks. The 20-second budget is checked between entries and phases
and cannot interrupt a filesystem call already in progress.

## Loop diagnostics

`GET api/v2/work/<key>/diagnostics?identifiers=1` reads one registered
loop in a local session, including a read-only session. The key is the
snapshot's opaque loop key. Request this only when the person chooses to
read diagnostics with identifiers shown. Clear the result when the
selection or identifier setting changes. Discard late replies. No
diagnostic body goes into the snapshot, event stream or browser storage.

The `loopDiagnostics` response contains `schemaVersion` 2, `loop`, `readAt`,
`usage` and `pr`. It is limited to 16 KiB. The two readings share a clock
and a selection. They are separate reads of local records.

- `usage` gives the UTC period, checks that sent nothing (`silent`), wakes
  withheld (`withheld`), messages sent (`sent`), the context reading and a
  history note. Keep the qualifiers on each count. Occupancy alone cannot
  establish consumption or savings. The response excludes usage exports,
  other loops, account details and prompt text. The usage reader accepts
  only regular files and refuses final links. It limits state to 1 MiB,
  recorded history to 512 KiB, activity totals to 256 KiB and the saved
  route to 64 KiB. Missing history gives unavailable counts. A recorded
  empty history gives zeros. If either the silent check total or the
  message total from retained checks exceeds the native integer range,
  activity is unavailable. Context stays independent.
- Optional `usage.breakdown` explains positive totals. Its `withheld` and
  `sent` arrays each add up to the matching count. A withheld wake is
  already included in `silent`. Each row has a unique `kind` within its
  array and a positive `count` formatted like a daily token count.
  Keep the matching total’s “At least” qualifier on every row, even when
  the history note is empty. A note alone does not imply partial counts.
  Use exact integers when adding rows.
  - Show up to six named reasons in decreasing count order, breaking
    ties by ascending kind. A final `other` row combines remaining
    reasons and those outside the schema’s fixed list.
  - Sends follow this order when present — `wake`, `nudge`, `reprompt`,
    `turn_retry`, `handoff`, `switch_back`. Queued and retried re-prompts
    count as retries only. The counts do not establish completed turns.
  - An empty array means that total is zero in the available records.
    Omit the object when both totals are zero or activity is unavailable.
    Older versions omit it even for positive totals.
- Optional `usage.days` gives context occupancy for the current BB target.
  Keep the latest reading even when it predates the period. If the latest
  reading lacks its token count, window size, timestamp or estimate flag,
  show context as unavailable and omit daily rows. An explicit zero token
  count and a false estimate flag are valid. A missing array can also
  mean an older core. Display up to seven recorded UTC
  dates, oldest first, with no rows for gaps. Core skips duplicate dates,
  dates outside the period, incomplete readings and inconsistent ranges.
  Each `day` label (such as `Mon 4 Mar`) accompanies four comma-grouped
  token counts as strings. The `grouped-token-count` format caps each
  count at `9,223,372,036,854,775,807`, the signed 64-bit maximum.
  The shared contract checker enforces this limit. Clients whose validators
  ignore custom formats must check the range using exact integers.
  The `lowest`, `highest` and `last` readings can be zero. The positive
  `window` gives the last reading’s window size and can be smaller than
  an earlier high. A true `estimated` means at least one reading that day
  was estimated. Otherwise this flag is absent. Check history gaps do
  not qualify these readings.
- `pr` summarizes the [saved observation](pr-delivery.md#explicit-selected-loop-panel-read-unreleased).
  The repository and decimal PR number come from the saved binding,
  independently of the loop's repository link. Keep `number` as a string.
  An absent record (`not_recorded`) differs from an unreadable record
  (`unavailable`). Only `cached` has a `latest` capture. Keep up to two
  `historical` captures separate even when their freshness at read was
  `fresh`. Each summary gives the capture time, freshness at read, short
  head ID when known, head checks and review evidence. The saved decision
  and the count of latest reviews requesting changes can differ when a
  reviewer comments again after requesting changes. This request
  neither contacts GitHub nor determines readiness or permission to merge.

The local handler requires exactly `identifiers=1` and shares the
saved PR reader's single-request limit. A busy reader, missing or ambiguous
key, or changed binding returns 409. Unavailable inputs can return 503.
No partial response is returned on a failed binding recheck. An older
core may return 404. Remote sessions have no such route.

## Work (read-only)

The documents behind a lane's detail on Studio's Work page. The read endpoints
are `GET` only, behind the same guard and session as the rest of `api/v2`; a
`POST` is a `405`. Only Looptender lanes (`kind` `native`) have them; any other
lane, an unknown loop key or lane id, or a malformed one is a `404` with
"No such lane.". A malformed key or id never reaches the file system. When the
loop registry, the loop's configuration, its lane records or its state folder
cannot be read, the answer is a `503` with "The lane record cannot be read."
([why](#not-there-or-not-read)). Files are opened inside
the lanes directory only, and a symbolic link is not followed.

| Path | Document | What |
| --- | --- | --- |
| `work/<key>/lanes/<lane>` | `laneDoc` | the lane as in the snapshot, its brief (`prompt.md`) by state, size and `sha256` digest, never its text, and its report (`report.md`) and transcript (`events.jsonl`), by state and size only ([states](#a-lanes-files)); locally with `?identifiers=1`, also the lane's session ([below](#a-lanes-session)) |
| `work/<key>/lanes/<lane>/report` | `laneReport` | the lane's own `report.md`, read-only, up to 64 KiB; `truncated` says when it was cut on a character boundary. A missing report is a `404`, and one that cannot be read is a `503` ([texts](#a-lanes-files)) |
| `work/<key>/lanes/<lane>/diff` | `laneDiff` | bounded read-only unified diff, changed file list with `+/-` stats, branch/base/ahead/behind/dirty status, cached PR delivery summary, and lane header (provider, account label, model, quota windows and personal reserve status) |

### A lane's files

`brief`, `report` and `transcript` in `laneDoc` each have a `state`:

| `state` | Meaning |
| --- | --- |
| `available` | the file was opened |
| `missing` | the lane's folder was reached and the file is not in it |
| `unreadable` | anything else: no permission, a symbolic link in place of the file or its folder, not a regular file, a lane folder that is gone, or a file over its limit |

A brief over 256 KiB or a transcript over 8 MiB is `unreadable` with `bytes`,
its size; every other `unreadable` file has no `bytes`. A report over 64 KiB
stays `available`, because the report document cuts it and says so in
`truncated`.

The requests that read these files agree with the state:

- `report` answers `404` with "This lane has no report.md yet." only for
  `missing`, and `503` with "This lane's report.md cannot be read." for
  `unreadable`. A lane may write its report to its `out` folder or its own
  folder. When `out` cannot be read, the report is `unreadable`, even if the
  other place has one.
- `events` answers with an empty list for a `missing` transcript. For an
  `unreadable` one, `events`, the start of `events/stream`, and preparing an
  action or a checkpoint answer `503` with "This lane's event log could not be
  read." A transcript that opens but holds a damaged line is `available`.
  `events` and preparing `approve`, `deny` or a checkpoint then give the same
  `503`; the stream stays open and sends nothing, and the other actions fail
  when they are confirmed.
- `diff` reads the lane's worktree, not these files. When Git's answer is not
  available, whether the worktree is absent or cannot be read, `diffError` is
  "worktree unavailable" and the empty `files` and `diff` say nothing about
  the lane's changes. A diff over its limit is cut and says so in `truncated`.

None of these answers names a path or carries the system's error text.

### A lane's session

A local request with `?identifiers=1`, and Studio's own in-process reader,
get three more `lane` fields: `sessionId`, the session ID the lane's runner
reported in its structured output; `sessionHome`, where it is saved
(`default`, `route` or `environment`; never a path); and, for a settled lane
with a session, `resume` (`command`, a terminal command that resumes it in its
worktree, and `note` when the session is not in the default folder). They come
from the lane record ([Looptender lanes](native-lanes.md#a-lanes-session)).
The snapshot omits these session fields. Remote lane detail withholds them
and the lane’s route even with `?identifiers=1`. `transcript` is
in every lane document: `missing` means nothing records this lane's
transcript, and Studio then offers no reply, queue or interrupt.

Studio fetches the report on request. Opening a Looptender lane automatically
requests the diff, even with identifiers hidden or the transcript missing.
In a person’s eligible local session or an authenticated remote session,
the browser can receive code changes, branch and cached PR details, the
lane’s route and a matched account’s ID and label before **Diff & PR** is
selected. The route and quota header can appear above the transcript.
Neither the diff nor the report is in `api/v2/snapshot`. Supervision uses
neither to make decisions.

Rules for `work/<key>/lanes/<lane>/diff`:

- **Person-only local or authenticated remote session.** Local requests require
  a person's own Studio session (`403` for a `--read-only` panel, BB thread or
  supervised caller, `--studio-dir`, or non-person opening). Remote requests
  require an authenticated remote passkey session (`__Host-lt_remote`). `POST`
  is `405`.
- **Strictly read-only and bounded.** Git commands run with
  `--no-optional-locks` and `GIT_OPTIONAL_LOCKS=0`, never writing to the
  worktree or repository, never running `git fetch` or `git merge-tree`, and
  bounded by subprocess timeouts (5 s per command, 10 s total), diff size
  (256 KiB and 2000 lines, setting `truncated: true` when cut), and file list
  count (200 files, setting `filesTruncated: true` and `omittedFiles` when cut).
  Working files are compared through a short-lived private Git folder of
  Looptender's own, so repository hooks, file-system monitors, content filters
  and external diff settings are not used. A filtered file (Git LFS, for
  example) is shown as changed only when its size or time differs from what
  Git recorded at checkout; its diff then shows the file's content, not the
  filter's result. A submodule's recorded commit is shown when it changes;
  uncommitted changes inside a submodule are not.
- **Symlink and path containment.** The lane's worktree path must stay inside
  the lane's own directory (`native-lanes/<lane>`), must not traverse a
  symlink, and must match `git rev-parse --show-toplevel`; containment
  violations return `403` without exposing host paths.
- **No network calls on page load.** `pr` reads only the loop's existing cached
  `pr-delivery.json` observation (`status: "not_tracked"` when absent), never
  querying GitHub on request. `header` combines the lane's resolved route
  (provider, model, effort) with the matched account's cached quota windows and
  personal reserve (`reserveStatus`: `ok`, `near_reserve`, `at_reserve`,
  `not_set`, or `unknown`), never guessing when usage is unreported. When an
  account has an opt-in personal usage reserve (`reservePercent > 0`) and
  `reserveStatus` is `at_reserve` (and the lane is not in a `refused` or
  `restricted` error class), both `diff.header` and `laneDoc.checkpoint` set
  `suggestCheckpoint: true` with an informational `suggestReason` banner; this
  never triggers an automatic checkpoint or handoff.

### Turn-boundary Checkpoint & Handoff

Two-step, person-confirmed checkpoint and handoff at a clean turn boundary
(Work Chat Surface Slice 3, Decision #5):

1. `POST api/v2/work/<key>/lanes/<lane>/checkpoint/prepare` with
   `X-Keepgoing-Form: <Info.form>` (locally) and JSON body
   `{"route": "<destination route>", "note": "<optional short note>", "spawnSuccessor": false|true, "successorId": "...", "successorBranch": "..."}`.
   Returns `{"schemaVersion": 2, "preview": ..., "form": "<single-use token>"}`
   (plus `passkey: true`, `challenge`, and WebAuthn `options` remotely) showing
   the bounded `packet` (recent redacted `worklog` event summaries, bounded
   `workdiff` Git status/file stats, Cortex memory pointer without host paths,
   destination route/account, and explicit `carryOver` lines).
   `preview.strongerRoute` and `preview.strongerRouteWarning` are present when
   the successor needs the stronger route confirmation below.
2. `POST api/v2/work/<key>/lanes/<lane>/checkpoint/confirm` with
   `X-Keepgoing-Form: <Info.form>` (locally) and JSON body
   `{"form": "<Preview.form>"}` (plus `confirmStrongerRoute: true` when the
   review asked for it, and `challenge` and WebAuthn `credential`
   remotely). Records the mode-`0600` checkpoint artifact in
   `native-lanes/<lane>/checkpoints.jsonl` and a `"checkpoint"` action record in
   `actions.jsonl`, and when `spawnSuccessor: true`, spawns one bounded
   successor native lane via `internal/nativelane` using the checkpoint summary
   as its brief.

Rules:

- **Turn-boundary only.** Both `prepare` and `confirm` refuse any lane that is
  mid-turn, mid-tool-call, has a pending permission or question request, is in
  `unknown` state, or ended with a provider refusal/account restriction
  (`refused` / `restricted`). `prepare` returns `409 Conflict` with
  `result.outcome: "refused"`; if new activity or a turn starts between
  `prepare` and `confirm`, `confirm` returns `outcome: "review_again"` and
  writes nothing.
- **Explicit person confirmation and remote passkey step-up.** Local requests
  require a person's own local Studio session and matching `X-Keepgoing-Form`
  header (`403` for read-only, BB thread, supervised loop, `--studio-dir`,
  non-person session, or CSRF mismatch). Remote requests require an
  authenticated remote session plus a fresh WebAuthn passkey assertion bound to
  the checkpoint packet digest, `<key>/<lane>`, and policy action
  `work-checkpoint` (`403` without a valid assertion). Every remote checkpoint
  attempt appends one metadata-only entry to `remote-audit.jsonl` with no
  transcript prose, note prose, or secrets; repeated refusals are
  [counted in one entry](studio-remote.md#devices-audit-and-turning-it-off).
- **Stronger route confirmation (Work decision 6).** With `spawnSuccessor: true`
  the successor's route is compared with the parent loop's route, not the
  source lane's, by the same rule as [a new lane](#starting-a-lane-from-work).
  When it is stronger, or that rule asks because it cannot compare the two
  (a model it does not recognise, only one route naming a model, or a Codex
  effort it cannot read), `prepare`
  sets `preview.strongerRoute: true` with `preview.strongerRouteWarning`, and `confirm` refuses, locally and remotely,
  unless `confirmStrongerRoute: true` is sent; nothing is recorded or started.
  If the parent's route changed since the review so that the successor now needs
  it, `confirm` returns `review_again`. A checkpoint without a successor starts
  nothing and does not ask. Studio's review shows the warning with an unticked
  checkbox, keeps Confirm disabled until it is ticked, and sends
  `confirmStrongerRoute` only when it asked.
- **Bounded handoff and unknown outcomes.** Destination routes must be enabled
  routes configured on the loop or in `routes.yaml`. A metered route never
  starts a successor lane. With `spawnSuccessor`, `prepare` also refuses
  (`400`) a route the loop's lane provider or lane Git setting does not allow,
  by the check the lane start itself makes. `confirm` checks again before it
  records anything and returns `review_again` if the settings changed.
  With `spawnSuccessor`, a route the loop's usage-limit record says is spent is
  refused with its reset time, by `prepare` (`409`) and again by `confirm`
  (`refused`, nothing recorded or started). So is any route while
  [that record cannot be read](operations.md#which-limit-which-account-and-what-you-can-do).
  This is the check a new lane makes; a checkpoint without a successor is not
  refused.
  `GET api/v2/routes` says which routes can, as [`startsLane`](#routes). When `spawnSuccessor` is
  enabled, parent loop holds, `lanes enable`, `max-active`, `max-per-day`,
  record limits, and load admission are enforced; an unconfirmed successor start
  holds the successor lane as `unknown`, marks the checkpoint `uncertain`, and
  is never retried. `internal/decide` and `internal/supervise` never import
  `internal/workcheckpoint`, `internal/worklog`, or `internal/workdiff`.

### Lane events and actions

Canonical per-lane event streaming and person-confirmed lane actions backed by
`internal/worklog` (Work Chat Surface Slice 1). Fixture-tested adapters cover
ACP, Claude Code, Codex, Grok Build, and `raw.fallback` (live Codex and Grok
Build stream verification remain open):

- `GET api/v2/work/<key>/lanes/<lane>/events?after=<seq>&limit=<n>` returns
  paginated canonical events from `native-lanes/<lane>/events.jsonl` (mode
  `0600`), `lastSeq`, `hasMore`, and currently open `pending` permission or
  question requests.
- `GET api/v2/work/<key>/lanes/<lane>/events/stream` streams new canonical
  events as server-sent events, counting against the open-stream limit.
- `POST api/v2/work/<key>/lanes/<lane>/prepare` and `confirm` carry out
  two-step reviewed lane actions (`approve`, `deny`, `reply`, `queue`, or
  `interrupt`) with a preview and a single-use form.
  Every local action requires a writable panel session and a matching
  `X-Keepgoing-Form` token. `approve`, `reply` and `queue` also require a person's own
  Studio session, while `deny` and `interrupt` are permitted from any writable
  local session. Remotely, `deny` and `interrupt` require an authenticated
  remote session while `approve`, `reply`, and `queue` require a fresh WebAuthn
  passkey assertion bound to the action digest and target, with one
  metadata-only entry written to `remote-audit.jsonl`. `internal/decide` and
  `internal/supervise` never import `internal/worklog` or `internal/workdiff`.
- When you confirm one of these actions, Studio records the action in
  `actions.jsonl` and adds the corresponding event to the lane’s existing
  `events.jsonl`. Recording an action does not deliver it to the lane’s
  session. `lanes spawn` does not copy runner output into the event log.
  If preparation finds no transcript, it refuses the action (`400`). If the
  transcript is there but [cannot be read](#a-lanes-files), the answer is a
  `503` that says so. If confirmation finds either when it checks again, it
  fails (`500`). Both checks happen before recording. The check and the write
  are separate, so a concurrent removal can still race the write.

### Starting a lane from Work

Two-step, person-only local Studio launch backed by `internal/nativelane`,
with one read before it:

0. `GET api/v2/work/new/options?parent=<key>` fills the dialog's pickers. It
   returns `{"schemaVersion": 2, "parent", "repositories": [...], "lanes",
   "hold"}`. `repositories` lists only the repositories the parent already
   tracks, the same list `prepare` accepts, each with `path`, `name` (the
   folder name), `defaultBase`, `current` (the checked-out branch, when there
   is one), `bases` (at most 200 local and `origin/` branches, `defaultBase`
   first, then by most recent commit; `basesTruncated` when cut) and
   `unreadable` with a plain reason when the folder is gone or git cannot read
   it. When Git reports a target for `origin/HEAD`, `defaultBase` is that
   branch. If the target does not exactly match a listed, supported ref,
   `unreadable` explains why there is no default. Without a reported target,
   the first available choice is `origin/main`, `origin/master`, `main` or
   `master`, then the first remaining origin or local branch, then
   `origin/main` if none are listed. The API preserves Unicode whitespace
   in branch names, including in a supplied `base`. Only an omitted or empty
   `base` requests the default. Branches are read with local `git for-each-ref` and
   `git symbolic-ref` only, with optional locks off, a 5 second timeout and no
   network. `lanes` carries whether lanes are on and the running and daily
   caps; `hold` is the parent's hold reason, empty when it may start a lane.
   It returns `404` with a plain line for an unknown parent and `403` for any
   session `prepare` would refuse, including every remote Studio request.

   In **New lane**, changing coordinators clears the previous repository
   and ref. Studio disables **Review launch…** while it loads the new options,
   keeps paths and refs typed during the wait even if the request fails, and
   ignores late replies for earlier selections.

   **Repository** and **Start from** each accept one line. Studio sends
   typed paths and refs unchanged, including leading and trailing whitespace.
   It preselects a base only when the repository's nonempty `defaultBase`
   exactly matches an entry in `bases`. When Studio lists repositories, you
   can leave **Start from** empty only for the exact path of a repository
   with a listed default. Even an extra trailing slash means you must choose
   or type a ref. Without a list, including when the request fails, type
   the path and either enter a ref or leave **Start from** empty to ask
   the API for its default.

1. `POST api/v2/work/new/prepare` with `X-Keepgoing-Form: <Info.form>` and a
   JSON body (`kind` `"lane"` (default), `parent` loop key, optional `id`,
   `repo` tracked by the parent loop, optional `base` defaulting to the
   repository's `defaultBase` as above, `branch`, optional `route` defaulting to the standard route
   list in Accounts priority order or naming an explicit loop/standard route,
   and `brief` up to 64 KiB). Returns `{"schemaVersion": 2, "preview": ...}` or
   `{"schemaVersion": 2, "result": ...}`. A refusal caused by one input
   names it in `result.field` (`parent`, `repo`, `base`, `branch`, `id`,
   `brief` or `route`), so Studio shows the reason beside that field.
2. `POST api/v2/work/new/confirm` with `X-Keepgoing-Form: <Preview.form>` and
   `{"action": "launch_lane", "confirmStrongerRoute": false|true}`. Returns
   `{"schemaVersion": 2, "result": ...}` with `outcome` (`done`, `refused`,
   `review_again`, `uncertain`, `failed`) and, when recorded, the `lane`.

Rules:

- **Strictly person-only local Studio.** Both `prepare` and `confirm` return
  `403` for a `--read-only` panel, a panel started by a BB thread or supervised
  loop, a session not opened by a person (including `--studio-dir`), a missing
  or mismatched `X-Keepgoing-Form` token on `prepare`, and any remote Studio
  request (`POST /api/v2/work/...` returns `403` on the remote listener).
- **Native-lane bounds and holds.** The parent loop must be registered, not
  archived, not held (paused, stopped, awaiting a person, disabled, completed,
  superseded, or waiting on a rate limit), and opted in via
  `looptender lanes enable`. Running (`max-active`), daily (`max-per-day`),
  record, and load-admission bounds are enforced; cross-project repositories
  outside the parent's tracked list are refused.
- **Spent routes.** `prepare` refuses a route the parent's usage-limit record
  says is spent, with its reset time and `field: "route"`, and `confirm` checks
  again before it starts anything. Both refuse any route while
  [that record cannot be read](operations.md#which-limit-which-account-and-what-you-can-do).
  The check and its words are the checkpoint's. A spent default route is
  refused, not replaced; choose another.
- **Lane settings.** `prepare` refuses a `route` the parent's lane provider or
  lane Git setting does not allow, or a metered one, with the reason and
  `field: "route"`, by the check the lane start itself makes. The reason is
  in plain words, as in the checkpoint review; the terminal keeps its own
  text. Without a
  `route` it takes the first enabled headless Claude Code route of the
  standard list these settings allow, then the parent's first route; when none
  is allowed it says so and starts nothing. It does not choose the parent's
  other routes by itself: name one. `confirm` checks the settings again and
  returns `review_again` if they no longer allow the route.
- **Stronger route confirmation (Work decision 6).** When the chosen lane route
  uses a stronger model tier or higher effort than the parent loop, `prepare`
  sets `preview.strongerRoute: true` with `preview.strongerRouteWarning` and a
  warning line. `confirm` refuses unless `confirmStrongerRoute: true` is sent.
  Claude models rank Fable, Opus, Sonnet, Haiku, strongest first. The same
  fields ask for confirmation when both routes name a Claude model, the names
  differ and one is not recognised; the warning then says Looptender cannot
  tell which is stronger. They also ask when both routes use the same provider
  and exactly one names a model; the warning then says Looptender cannot compare
  them and which one names no model. A loop attached to a BB thread names none
  unless its configuration sets one. When neither names a model, only effort is
  compared, so the same route never asks. Routes on different providers are not
  compared when either names no model.
  A Codex route's effort is the route's own `effort` or, without one, the
  `model_reasoning_effort` in `extra_args`. When either route is on Codex and
  effort decides the comparison, they also ask if the two efforts differ and
  one is not stated, is not on the effort scale, or cannot be read beside the
  other `extra_args` (a profile, for example). A Claude Code route that states
  no effort does not ask.
- **Freshness and unknown outcomes.** `confirm` returns `review_again` if the
  token is expired, reused, belongs to another session, or if the parent's
  control record, native-lane caps, lane settings, repositories, or resolved
  route changed since `prepare`. If the headless turn cannot be confirmed started, the lane
  stays `unknown`, holds its slot, is never retried, and `confirm` returns
  `outcome: "uncertain"`. Each confirmed attempt writes one entry to
  `native-lanes/work-launches.json` (version 1) without raw session tokens or
  brief prose. `kind: "coordinator"` on these lane endpoints returns
  `outcome: "refused"`; a coordinator starts through the endpoints below.

### Starting a coordinator from Work

The fifth case in AGENTS.md: the first session of a new loop whose first route
is a headless Claude Code route, started only when a person confirms a review
in their own local Studio session (from v0.6.0; Studio's page for it is New
coordinator on Work). The rules also allow a review prepared from a goal a
person saved into a [folder they chose](design/goal-inbox.md), confirmed in
Studio, a terminal, by a click on the menu app or its notification, or in the
paired Telegram chat where a person turned that on; that is not built, and no
endpoint here serves it. Since 2026-12-22 (owner direction) that first route is
either a standard route or a signed-in account with a model and effort, used
for that coordinator only. The page's **Runs on** picker lists both, so it
needs no standard route when an account can be used. The account fields are in
the [schema](studio-api.schema.json).

0. `GET api/v2/work/new/coordinator/options` returns `{"schemaVersion",
   "projects", "routes", "accounts", "unavailableAccounts", "peers",
   "telegram", "report", "presets", "launches", "hold"}`. `projects` are the repositories registered in Cortex, each with
   `path`, `slug`, `agreement` (the working agreement's status), `preset` and
   the names of its live `coordinators`. `routes` are the enabled headless
   Claude Code routes; a route's `account` is a catalog ID, and that account's
   name is the `name` beside the same `id` in `accounts` or
   `unavailableAccounts`. `accounts` is always an array, in catalog order, of the
   accounts a headless Claude Code session can start on now, each
   `{"id", "name", "provider", "models": [{"id", "name"}], "defaultModel",
   "efforts", "defaultEffort"}`; an older core omits the field. A Claude Code
   account that is not a subscription, is not known to be signed in, needs a review
   on Accounts, or has lost its folder is in `unavailableAccounts` instead,
   also always an array, as `{"id", "name", "reason"}`. `reason` is one plain
   sentence without the name, a path or an address, and `prepare` refuses that
   account with the same sentence. Accounts of other providers are in neither.
   `models` is BB's Claude Code list, as in Routes' add form, without models
   that report lacking one of the three efforts; when that list cannot be read
   within 3 seconds or is empty, it is the list Ask offers. Neither checks
   the account's access to a model. `efforts` are `low`, `medium` and `high`.
   `peers` are the live coordinators the new one may be
   allowed to message. `report` is `telegram` when a Telegram chat is paired
   on this device, its token is usable and Telegram has not refused either,
   otherwise `off`. `presets` are
   `standard` and `local`; Hands-off is not offered until the OS presence check
   exists. `launches` is `{"today", "maxPerDay"}` and `hold` says why none can
   start now (another launch running, the day's cap reached, or a launch record
   that cannot be read).
1. `POST api/v2/work/new/coordinator/prepare` with `X-Keepgoing-Form:
   <Info.form>` and `{"project", "route", "account", "model", "effort",
   "agreement", "goal", "lanes", "talksTo", "report", "toolchains", "slice"}`
   (unknown fields return `400`). Give either `route`, or `account` with
   `model` and `effort` from the options; with neither, the first enabled
   standard route is used. Both `route` and `account` are refused at `account`.
   Returns `{"schemaVersion", "preview"}` or `{"schemaVersion", "result"}`; a
   refusal names its input in `result.field` (`project`, `route`,
   `account`, `model`, `effort`, `agreement`, `goal`, `toolchains`, `talksTo`, `report` or `slice`).
2. `POST api/v2/work/new/coordinator/confirm` with `X-Keepgoing-Form:
   <Preview.form>` and `{"action": "launch_coordinator"}`. Returns
   `{"schemaVersion", "result"}` with `outcome` (`done`, `refused`,
   `review_again`, `failed`, `uncertain`). `loop` names the new loop; a
   `refused` or `review_again` result may leave it out.

What the review shows, and what the launch is limited to:

- **An account launch.** The preview has `route` empty and `account`, `model`
  and `effort` set; for a route launch those three are empty. Its review says
  "Starts one headless Claude Code session on ACCOUNT NAME (MODEL, EFFORT),
  for this coordinator only. The standard routes stay as they are."
  A route launch's review names the route and, when the route is tied to an
  account in the accounts list, that account.
  The new loop gets exactly that account's folder (none for an account that
  uses the inherited login), model and effort, and the standard route list and
  other loops are not written. `confirm` reads the account again: one that was
  revised, removed, signed out or lost its folder, or a model no longer
  offered, returns `review_again`. The launch record names the account's
  catalog ID.
- **Project and base.** The project must be the top folder of a Git checkout
  with a commit and no uncommitted changes to tracked files. Give its full
  path. In **New coordinator**, **Another folder…** rejects a typed path
  with line breaks or leading or trailing whitespace (including U+0085
  and U+FEFF) before requesting a review. Spaces within the path are fine.
  Studio sends the chosen or typed path unchanged. The API refuses line
  breaks and leading or trailing whitespace in either `project` or its
  resolved target.
  The base follows the same rule as for lanes. The API reads the exact
  local ref and shows its commit and time in the review.
- **No fetch, no driver.** Every Git call a coordinator launch makes,
  including the setup's own progress fingerprint of the new worktree, goes
  through one helper (`internal/gitexec`) that drops every `GIT_*` variable it
  inherits, sets `GIT_ALLOW_PROTOCOL` to a name no transport has,
  `GIT_NO_LAZY_FETCH=1`, `GIT_NO_REPLACE_OBJECTS=1` and `protocol.allow=never`,
  and ignores the person's global and system Git settings, so no call can
  reach another repository; a test fails if the launch code starts a program
  any other way. Ordinary loops' progress checks are unchanged by this. The
  launch reads the repository's own settings by name only, never their values,
  and is refused, with the reason, when they define any filter driver, a hooks
  folder, a file-system monitor, an external diff, text-conversion or merge
  driver, an include of another settings file, a separate work tree, a trace
  target, any submodule setting, separate settings for each worktree
  (`extensions.worktreeConfig`, since a sibling worktree's own settings are
  not checked), or mark the repository as a partial clone. It is also refused
  when the repository has submodules: a submodule folder in its Git folder,
  a `.gitmodules` file in the checkout, or any gitlink (a tracked nested
  repository, registered or not) in the index or the base commit, read from
  the index and tree listings without entering the nested repository. It is
  refused too when the repository borrows objects from another repository
  (alternates) or has grafts. For a linked worktree, Studio checks the exact
  folder reported by `git rev-parse --git-common-dir`, including any trailing
  spaces in its name. The clean check ignores submodules and untracked files,
  so no launch Git call enters a nested repository. Names are compared as Git compares
  them: section and key in any case. Every Git call runs with hooks pointed at
  a folder that does not exist, the file-system monitor, submodule recursion,
  signature display, automatic maintenance and the pager off, so no filter,
  hook or external driver can run; a file a filter such as Git LFS would have
  expanded is left as its pointer. An edit made in the same second Git last
  recorded the file, and that keeps its size, can be missed by the clean
  check: the launch then starts from the base commit and the edit stays where
  it is, in the project's checkout. The coordinator works in a detached
  worktree of that commit at
  `~/.config/looptender/coordinators/<loop>/worktree`, beside the loop's
  setup folder `…/<loop>/setup`. These sit under `~/.config` (or
  `XDG_CONFIG_HOME`) because a Claude Code permission rule cannot name a path
  with a space, such as macOS `Application Support`; a project or memory
  folder whose path a rule cannot name is refused at `project`. The
  folders from the home folder down to the loop's folder must be real
  folders, not links, outside every Git checkout and not overlapping the
  project. Prepare and confirm check this, and the launch creates the loop's
  folder exclusively, relative to the checked `coordinators` folder opened
  without following links.
- **Name.** The loop is named by the coordinator naming rule
  (`Project · Coordinator (Claude Code)`); when the project already has a live
  coordinator the new one is `Coordinator 2` and needs a one-line `slice`
  (at most 200 bytes) naming its share of the work.
- **Working agreement.** A project new to Cortex gets the chosen preset
  (`standard` by default, or `local`) and goal, recorded as answered from
  Studio. A project with a confirmed agreement keeps it; asking for another
  preset or goal is refused, and an unconfirmed one is refused until a person
  confirms it with `looptender project agreement set`. After setup, `confirm`
  reads the agreement again and goes on only if it is confirmed and equal to
  the one reviewed.
- **Permissions.** The session runs in permission mode accept edits. It may
  run looptender, git, gh when present, and the commands of the toolchains
  whose marker files are in the base commit's root, each by the name and path
  the review shows (`commands` and `commandPaths` are aligned, entry for
  entry); a toolchain not found there is refused, since adding one would
  loosen the standard preset. Its edit tools may write its worktree, the
  project's Cortex memory folder, its own briefs folder, and its lanes'
  handoff and report files. The commands it may run run with the person's own
  access; the review says so. Before anything is enabled, `confirm` compares
  what `init` wrote with the review: the whole Claude Code route (program,
  working folder, model, effort, permission mode, every argument and the
  environment) must equal the one built from the review, lanes must get only
  their own folders, the wake cap and deadline must match, there must be no
  fallback, failover or report the review did not show, and the
  configuration may carry no key beyond a fixed list. A difference starts
  nothing.
- **Lanes, messages and reports.** With `lanes`, lanes are turned on for the
  new loop with 2 running and 6 a day. The review then says that Looptender
  adds no network limit to them: unless the route's own Claude Code settings
  do, lanes can reach any network address, and may reach the local services
  of the person's user, including the account's stored logins and
  Looptender's own router. A launch starts Claude Code lanes only, so the
  review has no Codex wording. `talksTo` lists live coordinators the
  new one may message, and that may message it, both directions recorded as
  allowed by a person. A coordinator that is stopped, completed, archived or
  superseded is not live; each peer is checked again, by key, name and loop,
  just before its messages are allowed. `report` is `telegram` only where Telegram is set up;
  otherwise reports are off.
- **Caps and the record.** Launches are one at a time per device and at most
  6 in 24 hours; every launch counts, whatever its outcome. Each is written to
  `coordinator-launches/launches.json` in Looptender's state folder (version
  1, mode `0600`, at most 200 entries), with its steps and outcome and no
  first message or session token. The record's folder is opened once from the
  home folder down without following any link, and the lock and history are
  opened relative to it, also without following links, the history replaced
  through an exclusive temporary file. A missing file is an empty history; a
  record that is not version 1, has an entry without an id, time or outcome,
  or a lock, history or folder that is a link refuses every launch. The loop gets 120 sends and a 7 day
  deadline.
- **First message.** `preview.firstMessage` is the whole first wake as
  Looptender composes it: the standing instructions every loop's wake carries,
  then the task from a fixed template (read the project's Cortex memory and
  working agreement, run `looptender status` and start no lanes or project
  work until it is supervised, work in the detached worktree and never commit
  to or push the default branch, the lanes and messages allowed, the slice,
  and the working agreement's items). It is part of the review's digest, and
  `confirm` checks that the written `prompt.md` and the wake composed from the
  new loop equal it before starting. Notices Looptender adds to a later wake
  (lanes, usage, away) are not part of it. The working agreement is not repeated
  while the task carries the current one; a later change is
  [added to the wake](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes).
- **Confirm.** The review is single-use and lasts two minutes. `confirm`
  counts the day's launches again and plans again; anything that changed (the
  base commit, a peer that stopped, the agreement, the folders, the commands)
  returns `review_again`. It then registers the project in Cortex if needed,
  creates the worktree, sets up the loop as `init --role coordinator` does,
  adds it to Studio's registry, turns on lanes and messages, and hands the
  supervisor to the service manager (launchd or systemd) as `start` from a BB
  thread does. Unlike that path, a Studio launch never falls back to a
  detached process: no service manager, or a dispatch whose outcome is
  unclear, ends the start. A failed step returns `failed`, starts nothing and
  keeps the steps done. The loop is held for a person just before the start is
  asked for, and only an acknowledged start lifts that hold, so a panel that
  stops in between leaves the loop held. If the hold cannot be written,
  nothing is started (`failed`). A start whose outcome is unknown, or whose
  hold cannot be lifted, keeps the hold (`uncertain`) and is never retried.
  `done` means the service manager took the supervisor and it acknowledged
  starting, not that the first turn has run.
- **An unclear start stays listed.** The snapshot shows such a loop as
  `waiting_for_you` with the phrase `Start unclear`, an entry in `needsYou`
  and the group `live` on Work, never as off, supervising or inactive. It is
  read from the launch record, the hold and the control record, so it is the
  same after the panel restarts, and also covers a launch that was cut short
  after the loop was listed. The reason says whether supervision was ever
  turned on and what is safe to do. If it was not, `resume` is not offered,
  because a resume starts nothing: a person runs `looptender start` from an
  ordinary terminal, then resumes the loop if it is held. It ends when a person
  resumes a loop that is on, or stops, finishes, turns off or archives it.
  While the launch is still running the phrase is `Starting` and nothing is
  asked of the person.
- **Person-only.** All three endpoints return `403` for a read-only panel, a
  panel started by a BB thread or supervised loop, a session not opened by a
  person and every remote Studio request; `prepare` also needs the form token.

In-process, the core also implements Studio's optional `WorkBackend`
interface (`WorkLane(loop, lane)`, `WorkReport(loop, lane)`), each returning
the document's JSON.

### Tidying coordinator names

A person's local session only: a remote device, a BB thread's Studio and a
supervised session's Studio are refused with 403, as for starting work. Like
starting a coordinator, it is available in the default session that otherwise
allows only pause, stop and resume; it needs no `--allow-changes`. The list is
the one `looptender names` prints
([operations](operations.md#one-name-per-line-of-work)).

0. `GET api/v2/work/new/coordinator/names` returns `{"schemaVersion", "rows",
   "archivedLeftOut"?, "unreadableLoops"?, "includesArchived"?}`. Each row has
   `key` (the loop's dock key), `loop`, `current` (the name shown now),
   `origin` (`set at setup or by hand`, `carried over from the loop it
   continues`, `taken from the BB thread's title`, or `the loop's ID`),
   `chosen` (a person set the name on purpose) and `archived`, and then
   either of:
   - `proposed`: the rule's name, offered for a rename;
   - `blocked`: why no name is offered. No project is confirmed: no role is
     recorded and the current name (for a name taken from the thread's
     title, the title shown now) does not give one. The role was recorded
     without a project and number, and the name does not give them. The
     provider is unknown. The coordinator's number is already shown for
     another live loop of the same project, whatever its provider (a clipped
     project name counts as any longer spelling it starts). The
     proposed name is already shown for another loop, archived ones
     included. Another listed loop would get the same number in the same
     project. Or the state folder is inside a Git checkout or reached through
     a link.

   A row with either may also carry, after a rename, `undo` (the name an undo
   would show now, computed the way every surface shows names, with the
   current thread title and route), `renameId` (`r` and 16 hexadecimal digits)
   and `renamed` (when). A row with none of `proposed` and `blocked` is listed
   only for its undo.

   No row is marked for change; a client starts with nothing ticked. Archived
   loops are only counted unless `?archived=1` is given.
1. `POST …/names/rename` with `X-Keepgoing-Form: <Info.form>` and
   `{"key", "from", "to"}`, where `from` and `to` are the row's `current` and
   `proposed`. `POST …/names/undo` takes `{"key", "rename"}`, where `rename`
   is the row's `renameId`. Unknown fields are refused with 400. Both return
   the list as in step 0 with `result`: `{"outcome": "done" | "refused",
   "text", "key"?, "name"?}`, where `name` is the name now shown. A rename
   whose names differ from the loop's now is `refused` and changes nothing. An
   undo is refused unless its rename is the loop's latest and the name record
   is still exactly what that rename wrote.

A rename writes only the loop's display-name record. It keeps the record it
replaced, with the rename's id, for undo, and holds a lock file
(`display-name.lock`) in the state folder while it checks and writes; every
other writer of the display name takes the same lock. The state folder is
opened one component at a time without following links, checked from the
opened folder and its real parents to be outside any Git checkout, before and
again after the lock is taken, and written only through that opened folder.
Windows has no such check, so there every row that would have a `proposed` name
is `blocked` instead, and a rename or undo is `refused`. The loop's name,
ID, configuration, control and state, its BB thread and title, away scopes, the
phone scope and message pairs are untouched, and nothing is sent to the loop.

## Skills (read-only)

`GET api/v2/skills` is the document behind Studio's Skills page: the agent
skills installed in each harness's skill folder, grouped by name. The panel
reads them with the [skill inventory](cortex-skills.md) code that `looptender
cortex skills inventory` uses, over its
[user and project layouts](cortex-skills.md) (eleven folders in your home, such
as `~/.claude/skills`, `~/.cursor/skills` and `~/.copilot/skills`, and ten in
each of up to four projects from the Cortex project registry, in slug order).
`harness` names the tool that documents each folder: Claude Code, Codex,
Gemini, Antigravity, Grok Build, Copilot, opencode, or Agents for the shared
`.agents/skills`.

It also reads the skills a switched route loads (`scope: "route"`, [below](#route-folders)).

```json
{
  "schemaVersion": 2, "readAt": "2026-12-07T09:00:00Z",
  "coverage": "complete_selected_scope", "discovery": "not_verified",
  "ownership": "unknown", "comparison": "skill_md_bytes_only",
  "identifiers": false,
  "roots": [ { "harness": "Claude Code", "scope": "user",
               "folder": "~/.claude/skills", "state": "observed", "skills": 3,
               "skipped": [".trash"] },
             { "harness": "Codex", "scope": "project", "project": "example-app",
               "folder": "example-app/.codex/skills", "state": "missing",
               "skills": 0 } ],
  "skills": [
    { "name": "deploy", "nameDeclared": true, "duplicate": true,
      "conflict": true, "broken": 0,
      "installations": [
        { "harness": "Claude Code", "scope": "user", "state": "observed",
          "folder": "~/.claude/skills", "location": "~/.claude/skills",
          "description": "Ship the example app to staging.",
          "digest": "sha256:3f2a9c0d41be" },
        { "harness": "Agents", "scope": "user", "state": "observed",
          "folder": "~/.agents/skills", "location": "~/.agents/skills",
          "description": "Ship the example app to staging.",
          "digest": "sha256:91c4e07a2d55" } ] }
  ],
  "omitted": 0
}
```

Rules:

- **Never a body.** Each installation's `SKILL.md` is untrusted text. The
  document carries its frontmatter `name`, its `description` as one plain line
  of at most 280 characters, and `digest`, the first 12 hex digits of the
  SHA-256 of its `SKILL.md` bytes, which is enough to tell two copies apart.
  Nothing else from a skill's files is returned.
- **Groups.** Installations are grouped by the declared `name`. One without a
  readable name is grouped by its folder name with `nameDeclared: false`.
  `duplicate` means more than one installation; `conflict` means their
  `SKILL.md` bytes differ (it proves nothing about behaviour); `broken` counts
  installations whose link points at nothing (`state` `broken_link`). A link
  that leaves the selected folders (`external_link_unknown`) or was not
  followed (`link_chain_unknown`) is not counted: its target may well exist.
- **Paths are identifiers.** `path` (with the home directory written `~`) and
  `linkTarget` (resolved and limited as [below](#route-folders)) are sent only for `?identifiers=1`, the same rule as lane
  titles and the panel's data; Studio asks for them once it can show
  identifiers (roadmap S6). Without them, `harness`, `scope` and `project`
  say where a skill lives, and `folder` names the skills folder the way a
  person knows it: `~/` plus the harness folder for your own skills
  (`~/.claude/skills`), or the project name plus the harness folder for a
  project's (`example-app/.claude/skills`). `folder` is always sent; it shows
  no more than `harness`, `scope` and `project` already do.
- **Every folder is accounted for.** Each root carries `skills`, how many
  skill folders were found in it, so an empty folder (`observed`, `skills: 0`)
  is told apart from one that does not exist (`missing`) and from one that was
  not fully read (any other `state`). For a partial read, `stoppedAt` is the
  folder, relative to the root, where reading stopped. `skipped` lists the
  folders passed over on purpose (`.trash` and `.staging`, see
  [the inventory](cortex-skills.md)).
- **Each copy has its own label.** `location` is `folder` plus the subfolders
  between it and the skill (`~/.claude/skills/synced/0a1b2c3d…`), and is unique
  within a group: a path segment longer than 20 characters is cut to its first
  8 and `…`, and if two labels still match, the later one gets ` (2)`, ` (3)`
  and so on. `stoppedAt` and `skipped` are shortened the same way.
- `modifiedAt` is when a readable copy's `SKILL.md` was last modified, as read
  with its bytes; it is absent for a copy that could not be read.
- `discovery: not_verified` and `ownership: unknown` hold for every entry:
  being in a folder does not prove a harness loads the skill.
- Read-only: a `POST` is refused. Nothing here installs, moves, copies, syncs,
  deletes or enables a skill.
- At most 200 groups; `omitted` counts the rest.

### Route folders

A route that runs with its own login folder (`account_dir` in `routes.yaml`,
passed as `CLAUDE_CONFIG_DIR` or `CODEX_HOME`) loads the skills in that
folder's `skills/` instead of `~/.claude/skills` or `~/.codex/skills`. The
document adds one root per such folder, after the user and project roots:

```json
{ "harness": "Claude Code", "scope": "route", "folder": "Routes 2, 4 · skills",
  "state": "observed", "skills": 26, "defaultFolder": "~/.claude/skills",
  "routes": [ { "rank": 2, "providerName": "Claude Code",
                "model": "example-large", "effort": "medium" },
              { "rank": 4, "providerName": "Claude Code",
                "model": "example-small" } ] }
```

- **Which folders.** An enabled standard route (`routes.yaml`, Claude Code or
  Codex; a disabled route is left out) whose `account_dir` is the folder of an `explicit_directory` account in the
  accounts catalog, and that folder is inside the accounts directory, resolved
  the same way Ask and Accounts resolve it. Routes on the same folder share one
  root. At most 16 folders; `routeFoldersOmitted` counts the rest. If the
  accounts folder, the catalog or `routes.yaml` cannot be read,
  `routeFoldersProblem` says which (`accounts_directory_unavailable`,
  `catalog_unreadable` or `routes_unreadable`), no route folder is read, and
  `coverage` is `incomplete`; Studio shows "Route folders unavailable". A
  missing `routes.yaml` is not a problem: there are no routes to read. Antigravity
  and Grok Build accounts are not read: Antigravity has no per-account folder,
  and standard routes are Claude Code or Codex only (a Grok Build login
  folder is used only from a loop's own list).
- **Only `skills/`.** The only root is `<account folder>/skills`, read by the
  same inventory code, caps and link rules as every other root. Nothing else
  in the account folder is opened, listed or examined: no credentials,
  settings or sessions. A link inside `skills/` is followed only into one of
  the selected skills folders; a link to anything else in the account folder
  is reported as `external_link_unknown` and not opened.
- **Labelled by route.** `folder` is `Route <rank> · skills` (or
  `Routes 2, 4 · skills`), ranks as on the Routes page. `routes` lists each
  route's `rank`, `providerName`, `model` and `effort`; its `id` is added only
  with `?identifiers=1`. The account's name and id are never sent. Route roots
  and their copies carry no `path` or `linkTarget`, even with identifiers,
  and with identifiers a `path` or `linkTarget` from any other folder is never
  the text as written. It is the location the copy really resolves to: its
  `SKILL.md`, or for `linkTarget` the folder if the file cannot be reached. That
  location is found by walking the path from `/` one name at a time with open
  folder handles, never following a link implicitly: `..` is taken from where
  a link really leads, the text is not cleaned first, and `~` stands for the
  home folder. The accounts directory, and each account folder the catalog
  lists inside it, is recognised by its device and inode, read for each
  request, not by its name, so another spelling or view of it (letter case,
  either Unicode normalisation form, a macOS firmlink under
  `/System/Volumes/Data`, a Linux bind mount) is refused the same way. The walk
  stops at the first folder with one of those identities, before looking at
  anything in it; a text comparison of the name is only an extra early
  refusal. The identities are read again just before the response is
  returned, and if any has changed, every `path` and `linkTarget` in that
  response is withheld. Each folder
  is checked to be the one just looked up when it is opened, so a folder swapped
  in between is refused. A location is sent only when it exists and lies
  outside the accounts directory. It is withheld in every other case: a dangling
  link (even one to a folder outside the accounts directory, a loss accepted to
  keep this rule simple), a location that cannot be resolved or passes more
  than 16 links, anything inside the accounts directory, and a copy the
  inventory marked `unsafe_path`. If the identity of the accounts directory or
  of a listed account folder cannot be read, or the catalog cannot be read,
  every `path` and `linkTarget` is withheld. A folder that was
  never there has nothing to protect: with no accounts directory, paths outside
  it are sent as usual.
  Studio also remembers, in memory only, the identity of every accounts
  directory and listed account folder it has seen. Each inventory read adds to
  this, with or without identifiers. If one is later moved or replaced, a path
  into its new place is still withheld, and unrelated paths are sent as usual.
  Restarting Studio forgets all of it: a folder moved before the first
  inventory read of the new process is not recognised, and a path into it is
  sent, account folder name included, until the folder is back in its place.
  A copy, including a move to another disk, has a new identity and is not
  recognised either. One more accepted limit: an account folder that the
  catalog does not list, reached through a Linux bind mount outside the
  accounts directory, is not recognised, so a location inside it is still
  shown. On a filesystem that reuses inode numbers, a new folder
  can take a deleted account folder's identity, and its paths are then withheld
  until Studio restarts. Nothing inside the
  accounts directory is examined to decide, so a link that passes through an
  account folder is withheld even when it leads back out. On Windows, where the
  inventory itself is not available, every `path` and `linkTarget` is withheld.
- **Compared with the default folder.** `defaultFolder` is the folder the
  same harness loads without a login folder (`~/.claude/skills` or
  `~/.codex/skills`). Studio compares the two by skill name and digest.
- **Route copies count like any copy.** A skill in a route folder is one more
  installation of its group, so it counts toward `duplicate` ("In Several
  Folders") and, when its bytes differ, `conflict` ("Differ"), and toward the
  "folders found" count.

In-process, a core that serves this also implements Studio's optional
`SkillsBackend` interface, `Skills(ctx, identifiers bool)`, returning the
same inventory without the session-specific `documents` flag.

### Personal skill documents

From v0.6.0, tested with fictional files only. On macOS and Linux,
local `GET api/v2/skills` adds `documents: true` for a person's session with
`changes: "all"`. Treat an absent flag as unavailable. The inventory stays
body-free. The three POSTs below require the same local session, origin and
JSON headers as other panel changes. Agent, remote and cloud sessions have
no access. Use `X-Keepgoing-Form` with the form from Info for read and prepare.

- `api/v2/skills/read` takes `name` from the group and `location` and `digest`
  exactly as displayed for one installation. A fresh inventory must match
  one visible copy. Success returns `schemaVersion: 1`, `content` (the full
  file), `revision` (an opaque SHA-256 revision), `editable` and an optional
  `reason`. Render content as untrusted text. Keep it out of logs and storage.
  Only regular, singly linked personal files can be read. Nested copies,
  including synced copies, are read-only. Project and route copies and
  paths through symbolic links are unavailable. So is any path inside an
  accounts directory or account folder that Studio
  [remembers](#route-folders), even after it was moved: if one is moved to
  `~/.claude`, for example, its skills cannot be read, created or edited here
  until Studio restarts.
- `api/v2/skills/prepare` takes `action`, `name` and the full new `content`.
  For `create`, also send `folder`, one of `~/.agents/skills`,
  `~/.codex/skills` or `~/.claude/skills`. The skill directory must be new.
  For `edit`, instead send the original `location`, `digest` and `revision`.
  Only direct `<name>/SKILL.md` copies in those three folders are editable.
  The preview identifies the destination and size. Show the proposed text
  alongside it for review.
- `api/v2/skills/confirm` takes the same fields and values as prepare, with
  `preview.form` in the header. The single-use review binds the session,
  destination, current revision and proposed bytes. Core rechecks the target
  before publishing a private file in the same directory. Creation never
  replaces an existing file. A failed creation may leave empty directories.
  Editing uses atomic rename. Avoid concurrent external writes between the
  final check and rename. Refresh the inventory after saving.

Saves require UTF-8 Markdown up to 64 KiB with scanner-valid YAML frontmatter
(up to 16 KiB), a matching `name`, a nonempty string `description` and
instructions after the closing delimiter. Use up to 64 lowercase ASCII
letters or digits with single hyphens between words. The names `synced` and
`managed` are reserved. Requests reject NUL and the replacement character.
Read requests allow 4 KiB. Prepare and confirm allow 392 KiB of JSON for
escaped text. Reviews and results use the standard schema 2 change reply,
including result errors for unavailable copies and stale reviews. Malformed
requests and failed access checks can return HTTP errors. Responses use
`no-store`. These operations never run, install, sync, delete or enable skills.

## Settings and notices

`GET api/v2/settings` returns the host load and disk notice summary, Studio's
notification choices and configured outbound channels, and the session's
identifiers metadata (roadmap S6). It is available locally and on authenticated
remote Studio sessions (`remote: true`, `canEdit: false`). A direct `POST` to
`api/v2/settings` returns `405` locally and `403` remotely.

- **Host load and disk notice (`host`).** Structured host session, load/memory
  (`hostcheck` + `admission`), and disk-space (`diskspace`) readings plus a
  single concise `message` notice line when a warning or critical condition is
  active. Never includes filesystem paths, hostnames, or secrets.
- **Notification choices (`notifications`).**
  - `browser` (bool), `quiet` (bool, true when all non-`needs_you` notice kinds
    are off), `menu` (`notifying`, `lastRunningAt`), and `kinds` (each notice
    kind's `kind`, `label`, `enabled`, and `defaultOn` from
    `notify-settings.json`).
  - `channels`: read-only summary of configured outbound notification channels
    across active registered loops (`loop.report`) and local Telegram pairing
    (`name`, `preset`, `scheme`, `scope`, optional `loop` display name,
    optional `mode`, `enabled`, `events`; capped at 64 with `omitted`). The
    device's Telegram channel stays listed with `enabled: false` while its
    saved pairing or token cannot be used or was refused.
  - `problem`: the same fixed sentence the snapshot's host notice has while
    Telegram notices cannot be sent or Telegram has been unreachable for 10
    minutes; absent otherwise.
  - Never
    returns webhook URLs, tokens, secret environment variable names or values,
    secret file paths, chat IDs, user IDs, usernames, or thread IDs.
- **Identifiers preference metadata (`identifiers`).** Reports whether
  identifiers are currently `shown` for the request (`?identifiers=1`),
  `defaultShown` (`false` for API and remote reads), `canRequest` (`true`
  locally, `false` on remote Studio sessions), `queryParam` (`"identifiers=1"`
  locally, omitted remotely),
  `appliesTo` (locally `api/v2/snapshot`, `api/v2/events`, `api/v2/skills`,
  `api/v2/schedules`, `api/v2/routes`, `api/v2/routes/preview`, `api/v2/approvals`,
  `api/v2/away`, `api/v2/work/<key>/diagnostics` and
  [lane detail](#a-lanes-session) (`api/v2/work/<key>/lanes/<lane>`), empty
  remotely), and a `withheldSummary`.
  The list describes API support. Local Studio already requests identifiers
  for its snapshot, events and lane detail. Its Skills inventory omits full
  file paths.
  Turning on the switch allows [loop diagnostics](#loop-diagnostics) on
  request. It also affects Schedules (work and prompt paths), Routes
  (account and route IDs), Approvals (handoff details) and Away (file names
  and, for a person who can start Away, question text). When you can edit
  routes, Studio requests route and account IDs even with identifiers hidden.
  **Checkpoint & handoff** requests them too, to list the routes by name.
  With the switch on, recent notices and browser notifications name their
  loops; with it off they say "A loop".
  With the switch on, Studio also shows this device's name when the snapshot
  has [`device`](#snapshot).
  Studio stores a digest of the API path in tab session storage when enabled.
  A new session path or an old unscoped preference starts withheld.
  Settings omits secrets, tokens and webhook URLs. Neither the snapshot nor
  `api/v2/events` includes lane transcript text, even with `?identifiers=1`.
  Separate [native lane event requests](#lane-events-and-actions) can return
  recorded text by page or stream in local and authenticated remote sessions
  without that parameter. [Opening the lane](#a-lanes-session) also requests
  its diff independently of this switch. BB transcripts stay in BB.
- **Reviewed local notification updates (`POST api/v2/settings/prepare` and
  `confirm`).**
  - `{"action": "set_notification_kind", "kind": "<kind>", "enabled": true|false}`
  - `{"action": "set_browser_notifications", "enabled": true|false}`
  - `{"action": "set_quiet_notifications", "enabled": true|false}`
  - **Guards:** strictly local person-only with `--allow-changes`
    (`Info.changes: "all"`, `canEdit: true`); returns `403` on `--read-only`,
    controls-only panels (without `--allow-changes`), non-person sessions, BB
    threads, supervised loops, `--studio-dir`, and remote Studio; requires
    matching `X-Keepgoing-Form` on `prepare` (`403` on mismatch), strict JSON
    decoding (`400` on unknown fields), and a single-use session-bound
    `Preview.form` token on `confirm` bound to a digest of
    `notify-settings.json` (`outcome: "review_again"` on reuse, expiry,
    cross-session use, or concurrent modification).
- **Start at login (`menuLogin`).** Present on macOS in a local session,
  absent on other systems and in remote Studio. `offered` is always `true`
  when present; `startAtLogin` is the saved setting; `asked` is whether a
  person has answered the setup question; `problem` is a fixed sentence when
  this build cannot read the saved setting, and Studio then offers no switch;
  `canTurnOff` is `true` when this session may turn the setting off, which is
  any local session whose Studio allows changes or loop controls, and absent
  with a `problem` or in a read-only session. Whether the menu registered
  with macOS is not in this document; the menu and
  `looptender menu login status` say it.
- **Reviewed Start at login updates (`POST api/v2/settings/prepare` and
  `confirm`).**
  - `{"action": "set_menu_start_at_login", "enabled": true|false}`
  - `{"action": "answer_menu_start_at_login_not_now"}` (no other field)
  - `confirm` takes `{"action": "<the same action>"}` and the review's
    `Preview.form`, like the notification updates, and is bound to the
    setting as it was at `prepare` (`outcome: "review_again"` on reuse,
    expiry, another action, or a setting that changed in between).
  - **Guards:** turning it on and answering "not now" have the notification
    updates' guards, checked at `prepare` and again at `confirm`: `403` for a
    session without person authority, a Studio opened from a BB thread or a
    supervised loop, a controls-only or read-only Studio, and remote Studio.
    Turning it off (`"enabled": false`) is accepted from any local session
    whose Studio allows changes or loop controls, and at `confirm` only with
    an off review that same session prepared; read-only and remote Studio
    are refused. An off from a session that is not a person's turns the
    setting off and leaves `asked` as it was.
  - **Refused with a result, nothing changed:** a system with no menu app
    (`outcome: "refused"`), a saved setting this build cannot read, and
    turning it on in an install that has no menu app, checked at `prepare`
    and again at `confirm`.
  - The person check is the one Studio uses for its other person-only
    changes: how the Studio process was started and which session opened
    the page. It is cooperative, not proof of a person.

## Schedules

[Owned schedules](design/owned-schedules.md) served from the local
`schedules/schedules.json` store without creating files or running jobs on
`GET`.

- `GET api/v2/schedules` returns the executor state (`recent`, `not_running`,
  or `never_ran`), `lastPass`, device-wide `caps` (`maxConcurrent: 1`,
  `minSpacingMinutes: 15`, `maxPerDay: 96`, `runningOnDevice`), and up to 200
  owned schedules (`omitted` counts any beyond the cap). Each schedule carries
  its `id`, `name`, `enabled`, `state` (`enabled`, `disabled`, `running`,
  `held`, or `revision_changed`), `revision`, `currentRevision`,
  `enabledRevision`, `revisionChanged`, `trigger` (cron/timezone or
  every/anchor plus `summary`), computed `nextRunAt`, `nextRunBasis`, up to 3
  upcoming `nextRuns`, `lastRun`, `active`, `hold`, per-schedule `caps`
  (`runsLast24h`, `maxPerDay`, `atDailyCap`), `target` (provider,
  providerName, model, effort, and — only when `?identifiers=1` on a local
  session — `route`, `workdir` and `promptFile` with `~` shortening), and
  `can` (`enable`, `disable`). A command schedule (a job that runs a fixed
  Looptender command and starts no agent) has an empty `target` in this
  version, and Studio does not offer `enable` for it: `prepare` refuses, and
  a person enables it from a terminal with `looptender schedule enable`.
  While a schedule's [route is refused](design/owned-schedules.md#which-routes-a-schedule-may-use)
  (switched off, metered or with unreadable account settings, for example), `definitionError` is one fixed
  sentence with the reason, sent with or without identifiers. `enable` is not
  offered, and an enabled schedule keeps its `state` with `nextRunBasis`
  `unavailable` and no `nextRunAt`. A run the executor refused is a `lastRun`
  with `state` `skipped` and the reason code in `reason`.
  `disable` works as for any schedule, and is offered only while a schedule
  is enabled; a run requested on a disabled schedule is cancelled with
  `looptender schedule disable`.
- **Redaction and privacy.** `GET api/v2/schedules` defaults to
  `identifiers: false`, withholding `target.route`, `target.workdir`,
  `target.promptFile`, occurrence IDs (`lastRun.id`, `active.id`,
  `hold.occurrenceId`), and raw resolution error strings. Remote requests to
  `GET /api/v2/schedules` always force `identifiers: false` even if
  `?identifiers=1` is passed. This list never returns prompt file contents or
  account directories. `POST api/v2/schedules` returns `405` locally and `403`
  remotely.
- **Strictly local person-only enable/disable.**
  1. `POST api/v2/schedules/prepare` with `X-Keepgoing-Form: <Info.form>` and
     JSON body `{"action": "enable"|"disable", "id": "<schedule id>"}` (plus
     optional `"revision"` on `enable`). Returns `{"schemaVersion": 2,
     "preview": ...}` or `{"schemaVersion": 2, "result": ...}` (`unchanged`,
     `refused`, or `review_again`). An unknown schedule returns `404`. When
     the executor state is not `recent`, an `enable` preview says in `lines`
     that the schedule will not fire until an executor runs (or, while a run is
     recorded as going, that it fires only while one runs), and adds a line,
     marked in `caveats`, with the executor sentence and command that
     [adding](#adding-a-schedule) reports. The `done` result's `text` says the
     same, read again at confirm.
  2. `POST api/v2/schedules/confirm` with `X-Keepgoing-Form: <Preview.form>`
     and the same `{"action": ..., "id": ...}` body. The single-use token is
     bound to schedule ID, action, session, and a 2-minute expiry; any
     mismatch, reuse, expiry, or schedule definition drift since `prepare`
     returns `outcome: "review_again"` and changes nothing.
- **Guards.** Both `prepare` and `confirm` return `403` with a plain-text
  refusal reason for a `--read-only` panel, a controls-only panel (requires
  `--allow-changes`), a BB thread or supervised loop caller, a non-person
  session (including `--studio-dir`), a missing or mismatched
  `X-Keepgoing-Form` header on `prepare`, and any remote Studio request
  (`POST /api/v2/schedules/...` returns `403` and writes a metadata-only audit
  entry).

### Adding a schedule

For agent schedules only, by a person's local Studio session that may make
changes ([design](design/owned-schedules.md#adding-from-studio)). Studio's page
for it is **Add schedule** on Schedules. The shapes are in the
[schema](studio-api.schema.json).

0. `GET api/v2/schedules/add/options` returns `{"schemaVersion", "routes",
   "unavailableRoutes", "folders", "limits", "executor", "problem"}`. `routes`
   are the standard routes a schedule can use (`id`, `provider`,
   `providerName`, `model`, `effort`, `account`); `unavailableRoutes` give an
   `id` and a `reason`. `folders` are the registered Cortex projects that exist
   (`path`, `name`); any other full path may be given. `limits` holds the
   bounds and defaults. `executor` is `state` (`recent`, `not_running`,
   `never_ran`), `lastPass`, a sentence to show (`text`) and the `command` that
   starts one. `problem` (`code`, `text`) is present when nothing can be added.
1. `POST api/v2/schedules/add/prepare` with `X-Keepgoing-Form: <Info.form>` and
   `{"name", "route", "workdir", "promptText" | "promptFile", "trigger",
   "missed", "timeout"}`. `trigger` is `{"kind": "cron", "cron", "timezone"}`
   or `{"kind": "every", "every", "anchor"}`. Returns a `preview` with the
   schedule's `id`, `revision`, `lines`, `caveats`, `route`, `workdir`,
   `prompt` (`source` `typed` with its `text`, or `file`; always `file`,
   `bytes` and `sha256`), `trigger`, `nextRuns` (three, as if enabled now),
   `missed`, `timeout`, `caps`, `enabled` (always `false`), `executor`, `form`
   and `expiresAt` (10 minutes).
2. `POST api/v2/schedules/add/confirm` with `X-Keepgoing-Form: <Preview.form>`
   and `{"action": "add_schedule", "id": "<Preview.id>"}`.

A `result` has `outcome`, `code`, `text`, and where they apply `field`,
`retry`, `id`, `revision` and `executor`:

| `outcome` | `code` | Meaning |
| --- | --- | --- |
| `done` | `added` | Saved, disabled. |
| `done` | `already_added` | A repeated confirm: that schedule is already saved and nothing was added. |
| `refused` | `name_invalid`, `route_unavailable`, `workdir_invalid`, `prompt_invalid`, `trigger_invalid`, `timezone_invalid`, `missed_invalid`, `timeout_invalid` | The entry named by `field` cannot be used. |
| `refused` | `routes_unreadable`, `store_unavailable`, `too_many_schedules`, `review_unavailable` | Nothing can be added now. The most Studio adds up to is 200 schedules, the most it lists. |
| `review_again` | `review_gone`, `definition_changed` | The review expired, was used or does not match; or the route, folder or prompt changed. |
| `failed` | `prompt_not_saved`, `schedule_not_saved` | Nothing was added. |
| `uncertain` | `save_uncertain` | It is not known whether `id` was saved. Look for it in the list before adding it again. |

`problem.code` is `no_usable_route`, `routes_unreadable`, `store_unavailable`
or `too_many_schedules`. All three requests return `403` with a plain-text
reason for a `--read-only` or controls-only panel, a BB thread or supervised
caller, a session that is not a person's, and any remote request; `prepare`
also for a wrong form value or a body over the limit. A malformed body or an
unknown field returns `400`.

In-process, the core also provides `Schedules(ctx, identifiers bool)` returning
the same JSON (with `identifiers` forced `false` remotely).

## Routes

Standard routes, switch thresholds, per-loop route arrangement, send allowance,
timing (device switch and per-loop reserve), and read-only "what if" plan
previews, served from the existing `routes.yaml`, loop configs, `fallbacks.yaml`,
send ledgers, timing switch/reserve records, and `internal/routeplan` planner
without side effects on `GET`.

- `GET api/v2/routes` returns `timingSwitch` (`state`: `on`, `off`, or
  `unreadable`; `off`, `can`, `history`), `standard` (`state`, `revision`,
  `defaultRouteOrder`, `redundancy`, `routes` with `rank`, `provider`,
  `providerName`, `model`, `effort`, `enter`, `accountLabel`, `switchAt`,
  `disabled`, plus `followers`, `can`, `canReason`), and up to 200 registered
  `loops` (`omitted` counts any beyond the cap). Each loop carries `key`,
  `name`, `mode` (`standard`, `own`, or `none`), `revision`, `handoff`,
  `allowsNewConversation`, `first` (primary route with optional `switchAt`),
  `routes` (candidates in order with `rank`, `provider`, `providerName`,
  `model`, `effort`, `enter`, `source`, `switchAt`, `current`, `notInList`,
  `disabled`, `healthy`, `lastCheck`), `skipped`, `redundancy`, `warnings`,
  `sendAllowance` (`configured`, `used`, `max`, `remaining`, `unreadable`,
  and, since v0.5.0, `reserve`, `holdingIdleWakes`, `renewals`, `renewedBy`,
  `renewedAt` and `lifetime`; see
  [renewing the send allowance](design/send-allowance-renewal.md)),
  `timing` (`switch`, `own`, `active`, `reservePercent`, `reserve`, `preview`,
  `changes`), `can` and, from v0.6.0, `addReason`. From v0.6.0: `can` lists
  `add` for a headless Claude Code or Codex loop with its own list or none;
  otherwise `addReason` says why not (`follows_standard`: give it its own list
  first; `conversation_loop`: a BB thread's account is BB's per project, so
  only the router moves it between subscriptions; `tool_unsupported`;
  `configuration_unavailable`; `ownership_or_transfer`: another device owns
  the loop or it is being transferred). From v0.6.0, `addAccounts` lists the
  subscription Claude Code and Codex accounts a route can name, in the
  Accounts order: `account` (the same handle as the Accounts snapshot's
  `items[].id`), `label`, `provider`, `providerName`, `selection`
  (`inherited` or `explicit_directory`), `enter` (`headless`) and `limit`
  (the limit label the default route order's routes on that account already
  use, absent when none does or without `identifiers=1`, like every limit
  label; Studio pre-fills it).
  `addAccountsOmitted` counts the accounts the catalog records as metered or
  local, which Studio does not offer: those routes are added with
  `looptender routes add --billing` for now.
  From v0.6.0, `addEfforts` says which efforts a new route may set: one entry
  for each provider in `addAccounts`, with `provider`, `efforts` (lowest first)
  and an optional `models`, each `id`, `name`, `default` and `efforts` as in
  `moveChoices.providers[].models`. It applies to the default route order and
  to a loop's own list. `efforts` are exactly the levels `prepare` accepts for
  that provider now, without those above the owner's effort ceiling, and are
  empty when the ceiling cannot be read. A model in `models` offers only its
  own `efforts`; for any other model, offer the provider's. `models` is what
  BB reports, is not a check of the account's access, and `prepare` does not
  enforce it. Only a local read with `identifiers=1` asks BB, in the
  background and at most once every ten minutes, so `models` is absent on the
  first read, without BB, and remotely. An older core omits `addEfforts`: then
  offer an effort only for a Claude Code route on the default route order.
- **`startsLane` (from v0.6.0).** An optional boolean on each `standard.routes`
  row, each loop's `first` and each row of a loop's `routes`: whether
  [checkpoint `prepare`](#turn-boundary-checkpoint--handoff) with
  `spawnSuccessor: true` accepts that route for a successor lane. Both call the
  same code, so they give the same answer for the same configuration.
  - `false` means `prepare` refuses the route: a conversation route, a disabled
    or metered one, an agent this build runs no lanes on, a Codex route whose
    sandbox or extra arguments a lane may not have, or a standard route that is
    not headless Claude Code. On a loop's rows it also means the loop's lane
    settings refuse the route: another lane provider, or lane Git that cannot
    be set up for it. The reason is not given here; `prepare` states it.
  - Absent means it could not be worked out, for example when the loop's
    configuration is not the one registered, when its lanes record cannot be
    read, or when the route's ID would reach a standard route of the same name
    because the loop's own is off. It is not a `false`.
  - A `standard.routes` row is shared by every loop, so it answers for the
    route alone and never for a loop's lane settings: `prepare` can still
    refuse it on a loop whose lanes run on another provider. When a loop
    has an enabled route with the same ID, `prepare` uses the loop's, so that
    loop's row is the one that counts.
  - While lanes are off, a loop's rows answer for the route alone, because its
    lane settings are chosen when lanes are enabled.
  - The loop's holds, whether lanes are enabled, their caps and machine load
    are not part of the answer; `prepare` judges them.
  - It is served remotely too, as the bare answer: no argument, path or reason.
  - Studio's **Checkpoint & handoff** offers only the routes marked `true` when
    a successor lane is asked for. It keeps a row without the field and leaves
    that decision to `prepare`.
- `GET api/v2/routes/preview` evaluates the pure failover planner
  (`internal/routeplan`) with zero side effects. Accepts query parameters
  `scope` (`standard` or `loop`), `ladder` (`standard`), `loop` (`<key>`),
  `limited` (comma-separated 1-based ranks or route IDs), `host` (`chat` or
  `headless`), and `identifiers=1` (local only). Invalid parameters return
  `400`; an unknown loop returns `404`.
- **Redaction and privacy.** Both `GET api/v2/routes` and
  `GET api/v2/routes/preview` default to `identifiers: false`, withholding
  route IDs, account handles, quota group names, probe models, current target
  IDs, and route-ID warnings while preserving 1-based ranks, providers, models,
  thresholds, send allowance, and timing. Passing `?identifiers=1` on a local
  session includes route identifiers; remote requests to `GET /api/v2/routes`
  and `GET /api/v2/routes/preview` always force `identifiers: false`. Host
  paths and BB thread IDs are never returned. `POST api/v2/routes` and
  `POST api/v2/routes/preview` return `405` locally and `403` remotely.
- **Strictly local person-only reviewed changes.**
  1. `POST api/v2/routes/prepare` with `X-Keepgoing-Form: <Info.form>` and JSON
     body for one of:
     - `{"action": "ladder", "loop": "<optional key>", "order": [...], "disabled": [...], "switchAt": {"<id>": 0..1}, "expectedRevision": "..."}`
     - `{"action": "add", "account": "<handle>", "model": "example-model", "limit": "example-group", "behavior": "headless", "at": 1}` (from v0.6.0; see below)
     - `{"action": "move", "loop": "<optional key>", "id": "<route id>", "to": <1-based position>}`
     - `{"action": "off"|"on"|"remove", "loop": "<optional key>", "id": "<route id>"}`
       For `off` and `on` on a loop's own list, `"rank": <place, 2 or more>`
       with `"model": "<model>"` may stand in for `id`, which an Ask card's
       body does: the review is for the step at that place, and answers
       `review_again` when the list is not the loop's own, cannot be read, or
       has another model there. `rank` is read with no other action, and never
       beside `id`.
     - `{"action": "follow_standard"|"own", "loop": "<key>"}`
     - `{"action": "set_send_allowance", "loop": "<key>", "allowance": <positive integer>}`.
       With `"lowerOnly": true`, which an Ask card's body carries, the review
       is refused when the number is above the allowance the loop has at that
       moment. `lowerOnly` takes no other value and is read only with this
       action.
     - `{"action": "timing_off"|"timing_on"}`
     - `{"action": "set_timing_reserve", "loop": "<key>", "reserve": <0..99>}`
     Returns `{"schemaVersion": 2, "preview": ...}` or `{"schemaVersion": 2,
     "result": ...}` (`unchanged`, `refused`, or `409` with `conflict` when
     `expectedRevision` is stale). An unknown loop returns `404`.
  2. `POST api/v2/routes/confirm` with `X-Keepgoing-Form: <Preview.form>` and
     `{"action": "<action>", "loop": "<optional key>"}`. The single-use token
     is bound to action, loop key, session, and a 2-minute expiry; any
     mismatch, reuse, expiry, or underlying config drift since `prepare`
     returns `outcome: "review_again"` (or `409` `conflict` for stale
     `expectedRevision`) and changes nothing.
- **Adding a route (from v0.6.0).** Without `loop`, `add` adds a route to the
  standard list and creates it if missing. The review shows the order before
  and after the addition and how many following loops gain the route.
  With `loop`, it adds a headless route to that loop's own list. A loop that follows the standard
  list must take its own list first. Studio refuses BB loops.
  The route ID is generated. The optional `at` is a one-based
  position. Omit it to append. Embedded Studio checks model, effort, limit
  label and `at` before requesting a review. Both forms accept model names
  containing a slash, such as `example-org/example-model`, up to 128 UTF-8
  bytes. The forms still reject slashes in effort and limit labels.
  Review does not verify model access with the provider.
  On either list, set `behavior` to `headless` and omit `newConversation`
  or set it to `false`. A value of `true` is
  refused before preview. An optional `effort` is accepted on either list for
  a Claude Code or Codex route, one of `addEfforts`; the refusal of any other
  is the sentence `looptender routes add` gives. The review shows the effort
  that will be written, and `confirm` answers `review_again` if the owner's
  effort ceiling no longer allows it. Studio requires an inherited or
  existing-directory subscription account. It refuses accounts whose folder holds an API key.
  Use `looptender routes add` for conversation routes or metered or local
  accounts on the standard list.
  The review names the route being added and its place, the order before and
  the order after as two lines (provider, model, effort and the route's
  account, no route IDs), and the billing the route is saved with
  (subscription). An account whose label is the provider's name is not
  repeated. When routes already on the same account use a different limit
  label, the review's `summary` starts with "Warning:" and says so, before
  the lines: different labels record separate limits.
  The review's `preview` also carries `loopsAtLimit` (from v0.6.0): one row for
  each loop that gains the route, with `key`, `loop` (its name) and either
  `atLimit`, what the loop would do at a usage limit with the reviewed list
  saved, or `problem` with a `text` sentence. `atLimit` has the shape of a
  snapshot loop's `atLimit`, never with `routeId`, and comes from the same
  code, reading the exact files `confirm` would write. A new route has no
  recorded check, so no line names it as `next` until a check passes.
  `problem` is `configuration_unavailable` when the loop's configuration
  cannot be read, so whether it gains the route is unknown too, or
  `records_unavailable` when the loop gains the route but its settings,
  controls or route checks cannot be read or it is being transferred. The
  field is absent when no loop gains the route and none is unreadable. Paused,
  stopped and archived loops are listed, with a line that says they are held
  or stopped. The lines describe the moment of the review: a check or a
  control change after it can change them without a new review. The review's
  `lines` count unreadable loops separately from loops that gain the route,
  and give no count when the loop registry cannot be read. Studio shows these
  rows in the review under **At a limit, with this route added**, with a
  `problem` row as a caveat. The [schema](studio-api.schema.json) has the
  field; an older core omits it, and the section is then hidden.
  Studio refuses agent sessions even for a loop the thread owns. Nothing runs
  a model or probe, signs in, or reads a credential.
  `confirm` refuses with `review_again` if the account, the registration, the
  list or the loop changed since `prepare`.
- **Guards.** Both `prepare` and `confirm` return `403` with a plain-text
  refusal reason for a `--read-only` panel, a controls-only panel (requires
  `--allow-changes`), a BB thread or supervised loop caller, a non-person
  session (including `--studio-dir`), a missing or mismatched
  `X-Keepgoing-Form` header on `prepare`, and any remote Studio request
  (`POST /api/v2/routes` and `POST /api/v2/routes/...` return `403` and write a
  metadata-only audit entry).

In-process, the core also provides `Routes(ctx, identifiers bool)` returning
the same JSON (with `identifiers` forced `false` remotely).

## Away

[Away mode](away-mode.md) is served at three paths. Nothing here works from a
remote device yet: remote Studio returns `403` on all three.

- **`GET api/v2/away`** returns `awayDoc`: `schemaVersion: 2`, `readAt`,
  `state` (`awayState`: `active`, and for the current or latest absence its
  `id`, `level`, `extras` (only at Extended), `scope`, `since`, `until`, `ceiling`, `endedAt`, `endedBy`,
  `notice`, or `unreadable: true` when the record could not be read or
  checked), `canStart`, `levels` (each with `available` and `maxHours`),
  `projects` with registered loops, and the absence's `summary` when there is
  one. `state.digest` gives the cadence (`every`), digests `sent` (at most
  12), `lastAt` and notices `held` since the last, and `digests` lists each
  digest's time, number, counts and whether a channel `accepted` it. Scope, decision file names and the device's name (`summary.device`, from v0.6.0) are withheld unless the request adds
  `?identifiers=1`. The chooser's project names are shown without it to a
  session that may start away mode, as the routes page shows a person what
  they may edit; a non-person or controls-only session gets none. Loop names
  appear in the summary as elsewhere in Studio. A summary that takes more than 20 seconds is
  cancelled and left out. `summary.questions` lists the
  questions agents queued for the person's return, each with exactly one of
  `text` or `withheld`: `person_only` outside a session that may start away
  mode, `identifiers_off` without `?identifiers=1`, or `unreadable` when the
  file is missing or changed. They count in `counts.questions` and
  `counts.needsYou`, and keep `allClear` false. A decision taken under the
  absence carries its id in `away` and counts in `counts.delegated`; one
  recorded after the return has `afterReturn` and counts only there.
  `summary.extras` names what an Extended absence hands over, and
  `summary.levelChanges` lists the latest 16 changes of level or extras, oldest
  first, each with its time, `from`, `to`, both sets of extras and whether a
  `person` or an `agent` made it. `summary.forwardsFailed` counts Telegram
  notices of this absence that Telegram did not confirm (not accepted, or the
  send ran out of time, or the saved pairing or token could not be used), including permission prompt notices that are not sent
  again, with `forwardFailedAt` for the last;
  `summary.forwardsFolded` counts those over the Telegram limit, held back and
  counted with the held notices. Each is left out when there is none.
  `summary.permissionNotices` lists the permission prompt notices that did not
  reach the person ([below](#permission-notices-that-did-not-arrive)). `POST` returns `405`.
- **`POST api/v2/away/prepare` and `confirm`** take
  `{"action": "start", "level": "quiet"|"routine", "scope": ["project:<name>"], "forMinutes": 5-4320}`
  (or `"until": "<RFC 3339>"` in place of `forMinutes`, or neither for "until
  I'm back"; one scope per start in this slice; any other
  `level` returns `400`, and `levels` marks Extended as not available, although
  it starts at the command line; optional
  `"digestEvery": "off"|"1h"|"2h"|"4h"|"8h"`, where leaving it out means 2 hours,
  or the current cadence when already away) or exactly `{"action": "end"}`, with `X-Keepgoing-Form` as for
  other changes. `prepare` returns a preview naming the scope, the end, and
  the start notice that will be sent; `confirm` takes the preview's form, which
  is single-use, expires after 2 minutes and is bound to the session and the
  whole request: a changed request returns `review_again`.
- **Start** is a person's step: it returns `refused` from a non-person session,
  a BB thread or a supervised loop, and `403` on a controls-only panel. When no
  loop in scope has BB push, `prepare` is refused unless the presence check is
  available, and `confirm` asks for it. When BB push is set up but no channel
  accepts the notice, `confirm` asks for the same check and the absence ends at
  once as `unseen` if it is not confirmed.
- **End** is open to any session, because it lowers authority; an end from a
  session without person authority is recorded as `agent_lowered`. Ending when
  not away returns `unchanged`.

`Snapshot.away` carries the same `awayState`, with scope withheld on default
reads.

### Permission notices that did not arrive

`summary.permissionNotices` (from v0.6.0) is served for a current and an ended
absence, and left out when every notice arrived. Each entry has:

| Field | Meaning | Absent |
| --- | --- | --- |
| `state` | one of the states below | never |
| `loop` | the loop's name | for `records_unread` |
| `tries` | how many times the notice was sent, at most 6 | unless `state` starts with `notice_` |
| `prompts` | how many prompts the entry stands for; 1 for a notice | for `prompts_unread` and `records_unread` |
| `lastAt` | the notice's last try or outcome, or the check that saw the gap | for `records_unread` |
| `retryAt` | the notice may be sent again from this time, if the prompt still waits | when it is not sent again, and always after the absence ended |

| `state` | What happened |
| --- | --- |
| `notice_failed` | the notice did not reach Telegram |
| `notice_unknown` | Telegram did not confirm the notice, so it may not have arrived |
| `notice_changed` | the prompt changed before its notice was confirmed, so it is not sent again |
| `not_sent_yet` | prompts seen but not sent as of the last check |
| `over_the_cap` | prompts over the 24 an absence, which are not sent |
| `prompts_unread` | BB did not list the loop's prompts, so one may be waiting |
| `records_unread` | the notice records could not be read, so any loop may be affected |

- **Do not add these to `forwardsFailed`.** An entry whose state starts with
  `notice_` and that has no `retryAt` is not sent again, and `forwardsFailed`
  already counts it. One with `retryAt` is not counted there yet. The other
  states are never counted there. No check runs after an absence ends, so its
  notices lose `retryAt` and are counted.
- **At most 50 entries.** Notices come first, oldest prompt first, then the
  other states, latest check first. `summary.permissionNoticesOmitted` is the
  number of entries left out, and is absent when the list is complete.
  `summary.truncated` is about the other lists and does not change.
  `forwardsFailed` counts notices before the cut.
- **Names.** `loop` is shown with and without `?identifiers=1`, like every loop
  name in the summary. An entry never has prompt text, a command, a thread or
  its title, or a prompt id.
- **Reading only.** The list sends, retries and answers nothing, and does not
  change `allClear` or `counts`.

Studio's away summary shows them under **Permission notices**, and the
[schema](studio-api.schema.json) has both fields. An older core leaves them
out, and an older Studio ignores them.

## Approvals

Handoff approvals (`continue`, `archive`, `lane-cleanup`), local-claim
withdrawals, and enrollment grants (`enroll`, `advance`, `reenroll`) are
surfaced in `Snapshot.needsYou` (counted in `summary.needsYou`) and through
dedicated endpoints (roadmap S4):

- **Additive `needsYou` items.** Pending handoff requests appear in
  `Snapshot.needsYou` with `kind: "handoff_approval"`, `approvalKind`
  (`continue`, `archive`, `lane-cleanup`), `approvalId`, `digest`, `expiresAt`,
  `actionNote`, `grants: false`, `requiresPresence: false`, and
  `actions: ["approve", "reject"]`. Pending local-claim requests appear with
  `kind: "local_claim_approval"`, `approvalKind: "local_claim"`,
  `approvalAction` (`enroll`, `advance`, `reenroll`, `withdraw`), `digest`,
  `principal`, `generation`, `grants`, `requiresPresence` (`true` for grants,
  `false` for `withdraw`), `actionNote`, and `actions: ["approve", "reject"]`.
  Host paths, thread IDs, and private notes are withheld on default reads.
- **`GET api/v2/approvals`** returns `schemaVersion: 2`, `readAt`,
  `canApprove`, `canGrant`, `presenceAvailable`, optional `presenceReason`,
  up to 100 pending `items`, and `omitted`. Each item carries `kind`
  (`handoff` or `local_claim`), `subkind`, `id` (handoff), `key`, `loop`,
  `digest`, `principal`, `generation`, `summary`, `actionNote`, `createdAt`,
  `expiresAt`, `grants`, `requiresPresence`, and `actions`. `POST` to
  `api/v2/approvals` returns `405` locally.
- **`POST api/v2/approvals/prepare` and `confirm`:**
  1. `prepare` accepts `X-Keepgoing-Form: <Info.form>` and strict JSON body
     `{"kind": "handoff", "action": "approve"|"reject", "id": "<request id>", "digest": "<optional 64-hex>"}`
     or
     `{"kind": "local_claim", "action": "approve"|"reject", "key": "<loop key>", "digest": "<64-hex>"}`.
     Returns `{"schemaVersion": 2, "preview": Preview}` or
     `{"schemaVersion": 2, "result": Result}`.
  2. `confirm` accepts `X-Keepgoing-Form: <Preview.form>` and the same target
     and action body. The single-use token is bound to session, target, action,
     request digest, and a 2-minute expiry (`outcome: "review_again"` on reuse,
     expiry, cross-session use, or target/action mismatch).
- **OS user-presence verification.** Approving an enrollment grant (`enroll`,
  `advance`, `reenroll`) requires the OS user-presence verifier (Touch ID or
  device owner password via the pinned macOS `looptender-presence` helper;
  fails closed on Linux, Windows, and builds or environments without a verified
  helper). Declining or losing presence fails closed with `outcome: "refused"`
  and changes nothing. **Withdrawing (`withdraw`), rejecting (`reject`), and
  handoff approvals/rejections never prompt for OS user presence.**
- **Guards.** Strictly local person-only with `--allow-changes`
  (`Info.changes: "all"`, `person: true`); `POST api/v2/approvals/prepare` and
  `confirm` return `403` on `--read-only`, controls-only panels, BB thread or
  supervised loop callers, non-person sessions, `--studio-dir`, missing or
  mismatched `X-Keepgoing-Form` on `prepare`, and any remote Studio request.
  Remote Studio returns `403` on both `GET /api/v2/approvals` and `POST
  /api/v2/approvals/...` (with a metadata-only audit entry on `POST`).

## Ask

[Ask](ask.md) answers a person's own session only: every path below is `403`
for a session no person opened, for a panel a BB thread or supervised loop
started, and for Studio pages served from a directory. `POST` requests carry
the session's `X-Keepgoing-Form` value and a JSON body; unknown fields are
refused. [On Windows](windows.md#ask) the session information has `form` for these
requests alone while `changes` is `off`; every other `POST` is refused.

| Path | What |
| --- | --- |
| `GET api/v2/ask` | status: `state`, `route`, `today`, `perDay`, `resetsAt`, questions per account today, whether history is kept |
| `GET api/v2/ask/settings` | the config (routes, caps, retention), every catalog account with whether Ask can answer on it, its models and weekly room, and a suggested route; `500` with an `error` when the accounts list cannot be read |
| `POST api/v2/ask/settings` | `{"config": {...}}`; a person changes routes, caps or retention |
| `POST api/v2/ask` | `{"question": "...", "conversation": "<id>"}` asks; `{"conversation": "<id>", "larger": "<exchange id>"}` reruns an answer on the next route. Returns `202` with `conversation` and `exchange` ids; `409` when Ask is off or cannot read its usage record, `429` when it is answering or at its daily cap |
| `GET api/v2/ask/<conversation>` | the conversation as stored |
| `GET api/v2/ask/<conversation>/events` | server-sent events: `conversation` first, then `exchange` when an answer finishes |
| `POST api/v2/ask/<conversation>/stop` | stops the running turn |
| `POST api/v2/ask/<conversation>/outcome` | `{"exchange": "<id>", "outcome": "confirmed"\|"cancelled"\|"refused"\|"changed"\|"uncertain"}`: what happened to the review that answer prepared. Returns `{exchange, prepared}`. `400` for any other word or an answer that prepared nothing, `404` for an unknown conversation or answer. A stored `confirmed` is kept |
| `POST api/v2/ask/clear` | deletes all history |

An exchange has `question`, `route` (`account`, `label`, `provider`,
`model`, `effort`), `outcome` (`answering`, `answered`, `limit`, `refused`,
`unknown`, `tool_cap`, `time_cap`, `stopped`, `unavailable`), `answer`
(`parts` of `t`, `loop`, `record` or `account`, `sources` of `call`, `label`
and `readAt`, and optional `prepare`, `setup` or `open`), `toolCalls`, `usage`
and, once the page reported it, `prepared` (`outcome` and `at`). An
exchange that finished without an answer also has `errorClass` when the core
knows one (`program`, `start`, `account`, `provider`, `config`, `tools`,
`workdir`, `tool_restriction`, or a provider error class such as `auth` or
`network`), and `reason` and `detail`: a short label, such as "Program not
found", and one or two sentences for a tooltip. Studio shows `reason` with
`detail` as its tooltip.

When present, `answer.prepare` is a single core-validated, non-executing action
proposal (`kind`, `action`, target fields `key`, `id` (a schedule) or `account` / `reservePercent`
/ `allowance` / `enabled`, core-generated `target`, `title` and `summary`, `preparePath`,
`confirmPath`, `prepareBody`, `confirmBody`, and optional
`requiresAllowChanges`). Studio uses `preparePath` / `prepareBody` and
`confirmPath` / `confirmBody` with the person's session and `X-Keepgoing-Form`
header; Ask never calls `prepare` or `confirm` itself, and invalid or
disallowed proposals are dropped by the core.

`answer.open` is there only on an answer with no `prepare` and no `setup`: a
[pointer to a Studio page](ask.md#a-link-to-the-right-page) with `page`,
optional `section` and `loop` (a loop key), `target` (the loop's name) and a
core-written `title`. It carries no address; Studio builds the link from the
names, and shows none for a name it does not know. The schema gains
`askPointer` and `askPreparedOutcome` when the core pins a Studio that has
them; this file is a copy of Studio's.

`answer.setup` is there when a person asked to
[set fallbacks](ask.md#setting-fallbacks-by-asking). The core writes all of it,
and `parts` with it; an answer has `setup` or `prepare`, never both.

| Field | What |
| --- | --- |
| `kind` | `fallbacks` |
| `op` | `replace` for a whole new list, or `add_first`, `add_last`, `add_before` or `remove` for one change to the list each coordinator has |
| `pick` | every coordinator the [limits plan](#when-a-limit-hits) lists: `key`, `title`, `text`, `ticked`, `can` (false: it cannot be ticked, and `text` says why), `after` (the list it ends up with), and `other: true` for a loop that is not a coordinator, to list under its own heading. `text` names every step that goes |
| `steps` | in order, each shown with its provider: `provider`, `providerName`, `model`, `modelName`, `effort`, `lanes` (`text`, and `keep` or `model` and `effort`), and `kind` when the default list has the model in more than one; send it on. Empty for the other four `op`s |
| `changeText`, `change` | for those four: one sentence, and the `change` to pass to `prepare` as it is |
| `goBack` | when they said it: `automatic` or `person`, to pass to `prepare` as it is. With no `steps` and no `change`, only that changes; `changeText` says it, and `prepare` takes `{loops, goBack}` |
| `default` | true when they asked about new coordinators: prepare with `loops: []` and `default: true` |
| `guessed` | what the person's words left open and Looptender filled in: `coordinator`, `op` (what to do with the list, its order and its steps), `effort` or `lanes`, also when the form does not match the words. Mark those parts as a guess; `note` starts with a sentence for each. Absent when nothing was |
| `note` | what else to know, in one line |
| `question` | instead of `pick` and `steps`, which are then empty: `about` (`coordinator`, `model`, `effort` or `op`), `lead` (also the answer's text), `text`, and `choices` of `label`, `note` and `say`, the text to send as the next question |
| `form` | the person's own words the answer was made from; a follow-up starts from it |

A follow-up question can carry `ticked`, the keys ticked on the last answer.
They count, also with `larger`, while the question is about the same
coordinators as the last answer that had ticks. An answer that only asked a
question does not count as one. They also stay when the new question names no
coordinator, and "everyone" ticks everyone. Coordinators the new question leaves out or puts
back are applied after them.

To review it, send the ticked keys and the steps, or `change` instead of
`steps`, to `POST api/v2/limits/prepare`, without `providerName`, `modelName` and
`lanes.text`. Leave `lanes` out when only `text` was in it.

## Errors

A refused request is `403` with a short plain-text body; an unknown path is
`404`; a malformed body is `400`. A refused change is a `200` with a `Result`
whose `outcome` is `refused` or `review_again`, so the page can show its text.

## Looptender Studio inside the core

Studio is a Go module, `github.com/looptender/looptender-studio`, that exports
an `http.Handler` with its templates and assets embedded. The core imports it
and mounts it at `/s/<segment>/studio/` behind the guard and session above, so
Studio never handles authentication, cookies or the listener.

The core serves it **in-process**, through a narrow interface that Studio
declares and the core implements, with the JSON of this contract as the
payload:

```go
type Backend interface {
    Info(ctx context.Context, session string) (json.RawMessage, error)
    Snapshot(ctx context.Context) (json.RawMessage, error)
    Subscribe(ctx context.Context) (<-chan json.RawMessage, error)
    Prepare(ctx context.Context, session, key string, body json.RawMessage, form string) (json.RawMessage, error)
    Confirm(ctx context.Context, session, key string, body json.RawMessage, form string) (json.RawMessage, error)
}
func New(b Backend) http.Handler
```

`Subscribe` delivers each changed snapshot until its context ends, and counts
against the same limit of open streams as `api/v2/events`. The core's
`Prepare` and `Confirm` always refuse: Studio's handler answers `GET` and
`HEAD` only, and its pages carry out a change by calling the two `POST` paths
above, so every change passes the same guard, session, form value and
person-only checks as any other client. Studio counts as opened by a person
exactly when its session does.

Why in-process rather than Studio calling `api/v2` over loopback HTTP: no
second listener or token, no import cycle (Studio declares the interface; the
core imports Studio), one guard and one session, and the payloads are still
exactly this JSON, so Studio is tested against recorded fixtures of it. The
browser side of Studio also calls `../api/v2/*` directly; both paths return
the same bytes.

The panel listens on `127.0.0.1` only. Reaching Studio from another device is
off by default and served separately by `looptender studio remote` over a
private tailnet with WebAuthn passkeys ([Studio from your phone](studio-remote.md)).

`looptender panel` (and `looptender studio` from v0.6.0, which opens
and controls Studio directly and refuses `--classic`) opens a session that
lands on `studio/` (and `looptender panel --loop NAME` or
`looptender studio --loop NAME` on `studio/?loop=KEY`); the single-use opening
page in between is what sets the session cookie, as the security review
requires, and it is not a redirect from the panel root.
In v0.5.0, `looptender panel --account ID` opens that account on the old
page. From v0.6.0, both `looptender panel --account ID` and
`looptender studio --account ID` land on `studio/accounts?account=HANDLE`
(the row of that account's login, scrolled to and marked; the page resolves
the handle of any entry sharing that login to the same row, so a saved address
keeps working; a value the catalog does not know, or a removed account, shows the whole page with a "No such account" line, and an
account past the listed ones says it is not among those shown).
`--classic` is refused from v0.6.0: the old page is gone on macOS and
Linux. The panel's session root leads to `studio/`. The
`studio` to `studio/` redirect stays only for old links.
`looptender panel --studio-dir DIR` still serves a directory of static files
at the same path instead of the embedded Studio, for development and
fixtures. Anything that can write to that directory runs its script in the
session, so on a panel serving Studio files from a directory no session
counts as opened by a person: pause and stop work, and resume and every other
person-only change are refused. The embedded Studio is not affected.
