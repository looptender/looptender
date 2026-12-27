# Recording a BB route's account directory at each turn (design)

Status: **accepted by the owner on 27 December 2026, as recommended on all six
questions; first pull request in progress.** That pull request is
[stage 1](#stage-1-the-hook-mode-and-the-snippet-flag), fixture-tested only.
Stage 2, the live check, has not been run. No record format or AGENTS.md
sentence changes. Nothing here merges before the v0.6.0 tag.

The question, from the roadmap's "Say which account a BB loop's route is really
on": an observation of the Claude directory a BB thread runs with is made only
when someone runs `looptender route-account note` in that thread, or when a
supervisor is started from it. A loop supervised by a service has neither, so
it reads "unknown". Could a hook the person adds to Claude Code record the same
observation at each turn, read-only, with no credential read and no switch?

Short answer: yes, with one new mode of the existing command and one more
entry in the snippet a person already pastes for the Cortex check. Looptender
still writes nothing into a harness's settings, the record keeps its format,
and nothing decides on it. Two facts about hooks in a BB Claude thread are not
verified yet ([section 9](#9-what-is-not-verified)); the first pull request is
fixture-tested, and a live check in the second settles them.

The fictional example used below: the loop **Orchard · export** supervises the
BB thread `thr_example01` on the device **cedar**. The person has two saved
Claude Code accounts, labelled **Example studio** and **Example workshop**.
Orchard's supervisor runs as a service.

## 1. Questions for the owner

Answered on 27 December 2026: as recommended, all six.

| # | Question | Recommendation | Cost of the other answer |
| --- | --- | --- | --- |
| Q1 | Which Claude Code event runs it? | `UserPromptSubmit`, with `async: true`. It fires before the turn is processed, so a turn that then ends at a usage limit has already been recorded. | `Stop` fires only "when Claude finishes responding"; a turn that ends on an API error fires `StopFailure` instead, so the turn that hits the limit, the case this item exists for, is the one not recorded. Adding both `Stop` and `StopFailure` is two entries for a person to paste and remove. |
| Q2 | Who puts the hook into settings? | The person. `looptender cortex hook print claude-code` prints it; Looptender never writes a harness's settings. No AGENTS.md change. | Having Studio write it after a confirmed review is one click instead of a paste, but it is a new kind of write outside Looptender's own files, needs the AGENTS.md sentence in [section 5](#5-who-installs-it-and-how-a-person-sees-and-removes-it), and needs a remove path that leaves the person's other hooks alone. |
| Q3 | Is it part of the default printed snippet, or asked for? | Asked for: `cortex hook print claude-code --route-account` adds it. The default snippet stays the two Cortex hooks. | Printing it by default turns it on for everyone who next pastes the snippet for another reason, without their having chosen an account observation. |
| Q4 | One hook for every loop, or one per loop? | One. The hook takes no `-c`; it finds the loop whose BB thread is `BB_THREAD_ID` in Looptender's own session records, and records nothing when there is none or more than one. | One entry per loop with `-c CONFIG` needs no lookup, but every loop needs its own paste, a settings file shared by a project's threads then runs every loop's entry in every thread (all but one refuse), and a handoff to a new thread needs the snippet edited. |
| Q5 | How long is a hook's observation trusted? | 24 hours, as today (`observedMaxAge`). A loop with no turn for a day reads "unknown, the last observation is more than a day old". | A shorter window (for example 2 hours) would be closer to "BB may have been given another directory since", but an idle or waiting loop, the one a person looks at, would read "unknown" most of the time. |
| Q6 | Codex threads? | Record nothing until a marker and a hook surface are verified on a Codex thread in BB ([section 6](#6-codex-and-other-providers)). | Recording from `CODEX_HOME` and `CODEX_THREAD_ID` now would show a directory under the same words as a verified one, on evidence nobody has checked in a BB Codex thread. |

## 2. What is observed today

### The record

`internal/state/routeaccount.go` defines it. One file per loop,
`route-account.json` (`RouteAccountFileName`) in the loop's state directory,
written by `noteRouteAccount` through a temporary file and
`snapshot.Replace`, mode 0600, at most 16 KiB and eight observations, one per
provider (`validRouteAccount`).

Each `RouteAccountObservation` holds five fields and nothing else:

| Field | Value |
| --- | --- |
| `provider` | `claude-code` today |
| `selection` | `explicit_directory` (the variable was set) or `inherited` (it was unset) |
| `directoryDigest` | for `explicit_directory` only: 16 bytes of HMAC-SHA256 over the provider and the cleaned, symlink-resolved path (`RouteDirectoryDigest`), under a random 32-byte key kept in the same file |
| `observedAt` | when the environment was captured |
| `source` | `thread_command` or `supervisor_environment` |

The path is never stored. An observation replaces the provider's earlier one
only when it is newer, and one dated more than a minute in the future is
refused (`routeAccountClockSlack`).

### Who writes it

Two writers, both only for a BB loop on Claude Code:

- **`looptender route-account note -c CONFIG`** (`routeAccountCommand` in
  `cmd/looptender/route_observed.go`), source `thread_command`, dated now.
- **A check by a supervisor** (`(*tick).noteRouteAccount` in
  `internal/supervise/usagelimit.go`), source `supervisor_environment`, dated
  at the supervisor's start (`processStart`), because a process's environment
  does not change after it starts.

Both apply the same guards before writing, and write nothing if any fails:

1. `BB_THREAD_ID` equals the thread the loop's configuration names, and
   `CLAUDECODE` is `1`.
2. No environment variable that can choose the login is set
   (`accounts.LoginSelector` over `accounts.EnvironmentNames`; names only).
3. No Claude Code settings file that applies here has a top-level key, or an
   `env` key, that can choose the login
   (`accounts.ClaudeSettingsSelector` over `accounts.ClaudeSettingsPaths`).
4. `CLAUDE_CONFIG_DIR`, when set, is an absolute path of at most 4,096 bytes.

A supervisor installed as a service runs with `BB_THREAD_ID` set to the empty
string (`service_launchd.go`, `service_system_unit.go`), so guard 1 fails and
it records nothing. That is the gap: for Orchard, the only writer left is a
command someone has to remember to run.

### Who reads it, and for how long

`state.LoadRouteAccount` reads it; a file that is not a private regular file,
or is not understood, is an error and reads as "unknown".
`observeRouteAccount` (`route_observed.go`) turns an observation into words:

- older than `observedMaxAge` (24 hours), or dated more than a minute ahead:
  `unknown`, reason `stale`;
- otherwise each saved account is tested with `accountuse.RecordMatches`: none
  matches is `no_entry`, more than one is `unknown`/`ambiguous`, and one
  whose own settings can now choose another login
  (`accounts.EntryLoginSetting`) is `unknown`/`login_setting`;
- one match is `directory_of`, shown as "running on the directory of Example
  studio · login last checked 2030-01-01".

The readers are `status` (`describeRouteAccount`), the panel and Studio
(`dockObservedAccount`), and `accounts use`. `againstConfigured` flags an
observation that differs from the account the route states. All of it is
display: no check, send, route choice, hold or switch reads the record
([accounts](../accounts.md#which-account-a-bb-route-is-observed-on)).

## 3. The hook

### The command

A hook mode of the existing command:

```sh
looptender route-account note --hook claude-code
```

It is the same observation as `route-account note -c CONFIG`, with three
differences: it finds the loop itself, it prints nothing, and it always exits
0.

### The event

`UserPromptSubmit` (Q1). Claude Code's hooks reference, read on 2026-12-25,
says it fires "when a prompt is submitted, before Claude processes it" and
"also fires on turns Claude Code starts on its own", and that a hook process
"inherits the parent environment" and runs "in the current directory".
`Stop` fires "when Claude finishes responding", and `StopFailure` "when the
turn ends due to an API error", with `rate_limit` among its error types.

A process's environment is fixed when it starts, so one observation per
Claude Code process would say as much as one per turn. `SessionStart` is not
used because a session that stays open for more than a day would go stale
with nothing to renew it; recording at each turn keeps the age honest for as
long as the thread is working, and no longer.

### What it reads

| Read | What of it |
| --- | --- |
| `BB_THREAD_ID` | the value, to find the loop and to compare with the thread its configuration names |
| `CLAUDECODE` | whether it is `1` (see [section 9](#9-what-is-not-verified)) |
| `CLAUDE_CONFIG_DIR` | the value: a folder path, or unset |
| every other environment variable | the name only, to see whether one can choose the login |
| Looptender's session records | which loop recorded this BB thread (`session.Lookup`, `session.Recorded`, as `context --here` does in `hereFind`) |
| that loop's configuration | the provider, the BB thread, the state directory |
| Claude Code settings files that apply to the working directory | key names only, by today's rule |
| `route-account.json` | the loop's existing record |

It does not read standard input. `UserPromptSubmit` passes the prompt there,
and nothing in this check needs it; the snippet connects standard input to
`/dev/null`. It reads no transcript, no credential file, no keychain item and
no file inside the directory other than `settings.json` and
`settings.local.json` for key names. It runs no `bb` command, makes no network
or model call, and starts no process.

### What it writes

One thing: the loop's `route-account.json`, through the existing
`state.NoteRouteAccount` or `state.NoteRouteAccountUnset`, with source
`thread_command`.

The source is reused deliberately. `validRouteAccount` refuses a source it
does not know, so a new value would make a build from before this change read
the whole record as "not understood", and its next note would replace the
record and its key. The words shown for `thread_command` are "in a BB
thread's turn", which is true of the hook. The cost is that a surface cannot
tell a hook's observation from a typed command's.

To bound writes, the hook writes nothing when the provider's stored
observation has the same selection and digest, the same source, and is less
than ten minutes old. The shown age is then at most ten minutes older than
the last turn.

With Orchard's snippet in place, a turn in `thr_example01` leaves this, and
`status` reads "running on the directory of Example studio · login last
checked 2030-01-01 (seen 4 min ago, in a BB thread's turn)":

```json
{"schemaVersion":1,"key":"<64 hex digits>","observations":[{"provider":"claude-code","selection":"explicit_directory","directoryDigest":"<32 hex digits>","observedAt":"2030-01-02T03:04:05Z","source":"thread_command"}]}
```

### When it records nothing

Silently, and with exit 0, in every one of these cases:

- `BB_THREAD_ID` is unset, or no loop, or more than one loop, recorded that
  thread. A lane's thread, a thread no loop supervises and a terminal session
  all end here.
- The loop is not a BB loop on Claude Code, or its configuration names
  another thread.
- Guards 2 to 4 of [section 2](#who-writes-it) fail.
- The session records, the configuration or the record cannot be read or
  written.
- The binary is older and has no `--hook`: it fails with a usage error, which
  the snippet's `|| true` swallows.

A person who wants to know why nothing was recorded runs the existing
`looptender route-account note -c CONFIG` in the thread, which names the
reason.

### What it costs per turn

One short-lived process. It reads the session records, one configuration
file, the settings files on the path from the working directory up (each at
most 1 MiB, `maxLoginSettingsBytes`) and one record of at most 16 KiB; at
most once in ten minutes it writes one small file and renames it.

No time was measured for this document. The first pull request reports the
measured wall time of the hook mode on its fixture, on Linux and macOS.

### It cannot block or slow a turn

- `async: true` runs it in the background; Claude Code's reference says an
  async hook "can't block".
- `timeout: 5` (seconds) ends a hung run.
- It prints nothing. On `UserPromptSubmit` a hook's standard output is added
  to the model's context, so the mode writes nothing to standard output and
  the snippet also sends both streams to `/dev/null`. Nothing an agent reads
  changes.
- It always exits 0, and the snippet ends in `|| true`.

### The snippet

`looptender cortex hook print claude-code --route-account` (Q3) adds one
entry to the snippet described in
[Cortex check-turn](../cortex-check-turn.md#turning-it-on):

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "looptender route-account note --hook claude-code </dev/null >/dev/null 2>&1 || true",
            "timeout": 5,
            "async": true
          }
        ]
      }
    ]
  }
}
```

`hooks` is not a login key under `settingsKeySelectsLogin`, so a settings
file that holds this snippet does not make guard 3 fail.

## 4. What a person sees

Nothing new is shown, and nothing is hidden. The line every surface already
has gets a recent age instead of "unknown":

- before: "account (a BB Claude thread): unknown: nothing has been observed."
- after: "account (a BB Claude thread): running on the directory of Example
  studio · login last checked 2030-01-01 (seen 4 min ago, in a BB thread's
  turn)"

The two "unknown" texts in `observedUnknownText` (`not_observed`, `stale`)
gain one clause naming the snippet command beside `route-account note`.

It stays a directory, never the account, and one thread's report: every
caveat in
[accounts](../accounts.md#which-account-a-bb-route-is-observed-on) holds
unchanged.

## 5. Who installs it, and how a person sees and removes it

**The person installs it** (Q2). They run
`looptender cortex hook print claude-code --route-account` and paste the
output into the `hooks` section of a Claude Code settings file of their
choosing: the user settings in the directory BB gives the project's threads,
or `.claude/settings.local.json` in the project. The command only prints.

**They see it** in the settings file they edited, and in Claude Code's own
`/hooks` browser in a terminal session, which the reference describes as
read-only and showing the full command and where it is defined. Looptender
keeps no list of where the snippet was pasted and does not look for it.

**They remove it** by deleting that entry. No record needs cleaning up: the
last observation ages out after a day, and `route-account.json` can be
deleted at any time.

**Which rule covers it.** AGENTS.md says keepgoing "never extends its own
reach" and never "installs or starts itself anywhere". Under Q2 as
recommended, nothing is installed by Looptender: the hook is a line the
person adds to their own harness's settings, as with the Cortex hooks, whose
page says "looptender never writes to a harness's settings". The hook mode
itself is covered by the sentences that already cover `route-account note`:
it writes only Looptender's own file in the loop's state directory, reads no
credential, changes no route or account, and is never read to decide a wake,
send, control, route or hold. **No AGENTS.md change is needed.**

**If Q2 is answered the other way** (Studio writes the entry), this sentence
would be needed in the paragraph that begins "keepgoing never extends its own
reach", and it is a question for the owner, not a proposal:

> Turning on the route account observation in Studio may add one hook entry,
> shown in full in the review, to the Claude Code settings file a person
> picks, and remove that same entry again, only as an action a person reviews
> and confirms, which agents, BB threads and supervised sessions are refused;
> it changes no other line of that file, and nothing else writes a harness's
> settings.

## 6. Codex and other providers

**Codex: none verified.** What the source knows today:

- `CODEX_THREAD_ID` is used as the session marker for a headless Codex
  session's own requests (`codexSessionVar` in `completion_request.go`). That
  was established for sessions Looptender starts, not for a Codex thread BB
  runs.
- `CODEX_HOME` is the directory variable (`accounts.DefaultDirectory`,
  `RecordMatches` already compares a Codex record), and `observedVariable`
  and `observedMarker` in `route_observed.go` name Claude Code only.
- [Accounts](../accounts.md#which-account-a-bb-route-is-observed-on) says
  "Codex threads record nothing (no marker has been verified on a Codex
  thread)"; they are placed only from BB's own settings.
- [Cortex check-turn](../cortex-check-turn.md#other-harnesses) says Codex and
  Grok Build (formerly Cursor) have no hook adapter yet.

Two things would have to be observed in a BB Codex thread before a Codex
entry is designed: a variable that marks the process as a Codex thread of
BB's, and a way to run a command at a turn that the person configures. Neither
has been.

**Grok Build (formerly Cursor), Antigravity, ACP routes: none verified.** No
directory variable, marker or turn hook is recorded in the source for them.

**Headless routes need none.** Looptender starts those sessions itself with
the account directory its configuration names.

## 7. Privacy

Account labels are a person's private names for their accounts.

**Recorded by the hook:** the five fields in [section 2](#the-record). No
label, account ID, email address, path, thread ID, prompt or transcript text
is recorded. The digest's key is in the same file, so the digest hides the
path from a casual reader, not from someone who can read the file and guess
directories; that is today's stated limit and it does not change.

**Shown:** the label of the matching saved account, joined at read time from
the accounts catalog on the same device, on the surfaces that already show
it (`status`, the panel and Studio, the menu's limit line, `accounts use`).

**Never leaves the device because of this change:** the record, the
directory, and the hook's run. The hook makes no network call and sends
nothing to BB, a provider or Looptender's relay. This design adds no new
surface, remote or otherwise, that shows a label.

**Not proof.** Any process running as the person can set these variables or
write the file. The line stays a dated, sourced report for a person to read.

## 8. Staged plan

Each stage is one pull request.

### Stage 1: the hook mode and the snippet flag

`route-account note --hook claude-code`, `cortex hook print claude-code
--route-account`, the two "unknown" texts, and the documentation
([accounts](../accounts.md), [Cortex check-turn](../cortex-check-turn.md),
the README's command list if it names the command). Fixture-tested only.

Table tests for the hook mode, each row an environment, a set of session
records and settings files in a temporary home, and the expected record and
output:

| Case | Expected |
| --- | --- |
| the loop's own thread, `CLAUDE_CONFIG_DIR` set | one `explicit_directory` observation, source `thread_command`; no output; exit 0 |
| the loop's own thread, `CLAUDE_CONFIG_DIR` unset | one `inherited` observation with no digest |
| `BB_THREAD_ID` unset | no record; exit 0 |
| a thread no loop recorded | no record |
| two loops recorded the thread | no record in either state directory |
| the loop's configuration names another thread | no record |
| a Codex or headless loop for that thread | no record |
| `ANTHROPIC_API_KEY` set | no record |
| a settings file with a login key | no record |
| a settings file holding only the printed snippet | recorded |
| a relative `CLAUDE_CONFIG_DIR` | no record |
| same observation stored four minutes ago | file unchanged (same bytes and modification time) |
| same observation stored eleven minutes ago | `observedAt` renewed |
| a different directory stored one minute ago | replaced |
| state directory not writable | no output; exit 0 |
| a prompt on standard input | never read: the test's reader records zero bytes taken |
| unknown extra argument | no output; exit 0 |
| a record written by the hook, read by `observeRouteAccount` | `directory_of`, "in a BB thread's turn" |

Table tests for the snippet: without the flag the output is byte-for-byte
today's; with it there is one `UserPromptSubmit` entry with `async` true,
`timeout` 5 and the exact command; with `-c` or `--slug` the Cortex entries
are unchanged.

Each new test is shown failing without the change.

### Stage 2: a live check, on the owner's word

One BB Claude thread on a fictional project, with the snippet pasted by the
person, to settle [section 9](#9-what-is-not-verified). The evidence stays
private; the pull request records only what was observed. If `CLAUDECODE` is
absent from a hook's environment, this stage changes the marker the hook mode
requires, and nothing else.

### Stage 3: the roadmap item

With stages 1 and 2 merged, the roadmap item is checked off for Claude Code,
and its Codex half stays open with section 6 as its text.

## 9. What is not verified

- **That a settings-file hook fires in a BB Claude thread** for a prompt BB
  delivers, including Looptender's own wake. Claude Code's reference does not
  say whether settings-file hooks run in sessions an application drives.
- **That a hook's environment there has `CLAUDECODE=1`.** The reference says
  a hook inherits Claude Code's environment and lists the variables it adds;
  `CLAUDECODE` is not among those it names. A command run from a BB Claude
  thread's shell tool does have it, with `BB_THREAD_ID`.
- **The hook's wall time on Linux.** Not measured. On one busy Mac (27 December
  2026, 40 runs each, a fictional loop), the median was 69 ms when it wrote the
  record and 56 ms when a recent one stood; `looptender version` took 57 ms.
- **Codex and every other provider:** section 6.

The quotations from Claude Code's hooks reference are as read on 2026-12-25
and were not checked against an installed version.
