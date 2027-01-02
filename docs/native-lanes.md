<a id="looptender-lanes-unreleased"></a>

# Looptender lanes

**What v0.5.0 has:** headless Claude Code lanes, off until a person enables
them with both caps, `lanes spawn` in a new branch and worktree, `lanes list`
and `lanes show`, the `lanes:` status line and the finished-lane wake. The
rest of this page is from v0.6.0, including Codex lanes and lane requests, the
review that `lanes enable` prints, `--provider`, lane sessions, the `out/`
handoff folder, the usage-window check at spawn, and records.

A Looptender lane is a working tree and a headless agent session that
Looptender starts for a loop and records with that loop as its parent. It
works for a coordinator on any harness, not only BB, and from v0.7.0 for a
Claude Code session that is only
[observed](#lanes-for-an-observed-coordinator). The design and the
decisions it asks for are in
[docs/design/native-lanes.md](design/native-lanes.md), and lanes on other
providers in [docs/design/lanes-every-provider.md](design/lanes-every-provider.md).
This page describes `main`, which runs headless Claude Code and Codex lanes. By default, lanes follow the
coordinator's provider: a loop whose primary route is Codex gets Codex lanes,
and a Claude Code loop keeps Claude Code lanes.

## Antigravity lane review

A person can review and enable Antigravity lanes with the same caps below. The
primary route selects the provider by default. For an Antigravity fallback,
choose `--provider antigravity`. Only routes where a person explicitly set
[`antigravity.mode: accept-edits`](antigravity.md#permission-mode) qualify.
**Starts remain blocked** until one approved live turn proves that the lane
can edit a file and write its handoff. Enabling lanes does not run that trial.

The [stand-in tests](design/antigravity-lanes.md) cover these rules.

- The lane uses its worktree and adds only its handoff folder with
  `--add-dir`. It keeps the route's sandbox setting. File edits are allowed.
  Commands still ask unless your own rules allow them.
- A permission request or form question cancels the turn. The lane waits for
  a person and is announced once. Looptender never supplies an answer.
- Antigravity sessions on the device share one login and allowance. A spent
  model family window defers the start with exit 75. A limit during a turn
  holds the lane on its route. A refusal stays a refusal.

## Enable, with caps

Spawning is off until a person enables it for the loop, from an ordinary
terminal (it is refused inside a supervised session or a BB thread):

```sh
looptender lanes enable  -c /private/example/looptender.yaml --max-active 2 --max-per-day 12
looptender lanes disable -c /private/example/looptender.yaml
```

Both caps are required. Disabling stops new spawns and keeps existing lanes.

Enable prints a review and asks before writing anything:

```text
Lanes for loop example-coordinator
  Lane provider   codex, the coordinator's own
  Coordinator Git Codex permission profile selector on the primary route: missing
                  Only codex.extra_args checked. Effective Git access is unknown.
                  For a recommendation, run looptender lanes codex-profile --coordinator -c CONFIG
  Routes          primary (codex, example-model)
  Sandbox         workspace-write, network as each route's Codex configuration sets it
  Network         where a route's configuration turns it on, lanes can reach any network address
                  and may reach the local services of your user on this computer, including this account's
                  stored logins and Looptender's own router
  A lane writes   its worktree; its handoff folder; temporary folders (/tmp, $TMPDIR);
                  and any writable folders your own Codex configuration adds
  Your config     not read by Looptender: its writable roots, MCP servers, trusted projects
                  and profiles apply to every lane on that account
  Started by      this loop's supervisor, when the coordinator asks; at once when you run lanes spawn
  Coordinator     also writes its lane request folder, /private/example/state/native-lanes/requests, from its next new Codex session
  Requests        wait through pauses and holds; refused unstarted after 24h0m0s, and when the loop is stopped
  Caps            2 running, 12 a day
  Never           sandbox bypass, approval flags
  Usage limits    A lane at a limit is held.
Enable lanes for example-coordinator? [y/N]
```

- Only `y` or `yes` enables lanes. `--yes` skips the question, for a script
  the person runs.
- The lane provider is the primary route's provider and is recorded for the
  loop. `--provider claude-code` or `--provider codex` names another one; the
  review then says "chosen by you", and it is the only way a loop gets lanes
  on a provider other than its coordinator's. A primary route with no
  provider (for example a BB thread with no `provider:`) needs `--provider`.
- Routes on the lane provider that cannot run lanes are listed with the
  reason. Enable refuses when none can.
- A loop enabled by an earlier build has no recorded lane provider and keeps
  Claude Code lanes until a person enables it again.
- Claude Code is the default lane provider and is not recorded. Recording any
  other lane provider, or a lane's session (below), writes the lanes record
  as version 2. From this build every new lane records where its session is
  saved, and a lane that settles records its session ID, so a Claude Code
  loop's record becomes version 2 at its first spawn, or when a lane that was
  running at the upgrade settles. A version 1 record with neither stays
  version 1.
- Rolling back to any earlier build after a loop's record became version 2:
  v0.5.0 and earlier read version 1 only, and builds after v0.5.0 that
  predate the session fields refuse a record carrying them. That build
  cannot read the record, treats the loop's child work as
  unverified and never wakes the loop, and its `lanes enable` and
  `lanes disable` cannot rewrite the record either. A damaged record is
  treated the same way. The check's warning, `status` and the `lanes`
  commands name `native-lanes/lanes.json` (from v0.6.0). Restore that loop's
  `lanes.json` from a backup taken before the upgrade, or install the newer
  build again.

<a id="git-for-a-codex-coordinator-unreleased"></a>

### Git for a Codex coordinator

From v0.6.0.

To review a suggested permission profile for the primary Codex route, run

```sh
looptender lanes codex-profile --coordinator -c /private/example/looptender.yaml
```

This prints TOML on standard output and a warning on standard error. You
can run it before enabling lanes. You decide whether to write and select
a profile yourself. Looptender leaves the route and Codex configuration
alone. It never selects the suggestion or tests access.

`codex.workdir` must name the root of a linked worktree. The command checks
the links between the worktree, its Git folder under `.git/worktrees` and
the shared `.git` folder. It accepts the exact absolute or relative paths
between them. A main checkout, a working directory override in `extra_args`,
ambiguous links, backslashes, glob characters or control characters cause
the command to fail with empty standard output.

The command checks directory entries under each proposed writable folder.
A symlink, special file or unreadable directory stops the recommendation.
This scan includes the shared object store, so it can take longer in a
large repository. The command checks for cancellation between entries and
before printing. If you interrupt the scan, it exits with a failure and
prints no profile. A filesystem operation already in progress may take
time to return.

The suggestion extends `:workspace` and proposes write access to the
worktree's Git folder and the shared `objects`, `refs` and `logs`. **The
coordinator could delete shared objects, including unpushed work, and move
other branches.** The suggestion marks the worktree's `.git` file, its
`commondir`, `gitdir`, `config.worktree` and `locked` files and shared
`objects/info` read-only. It adds no network setting or loop state folder.

If a file marked read-only, including one inside `objects/info`, also has a
hard link in a writable part of those four folders, the command refuses
to print a profile. Ordinary Git objects shared by hard links in a local
clone are allowed. Changes to a shared object can affect the other clone.
The check covers the named paths at scan time. It cannot detect every
link elsewhere, prevent concurrent changes or verify sandbox enforcement.
Review the paths again if you move or replace the worktree.

`lanes enable` reports only what the primary route's `codex.extra_args`
say about `default_permissions`. A single explicit name such as
`-c default_permissions="looptender-coordinator"` shows as `present`.
If the route omits profile settings, the review says `missing`. Repeated
or unclear selectors, a definition alone or a general `--profile` show as
`ambiguous`. Other adapters show `not applicable`, even for Codex lanes.
Looptender never opens the person's Codex configuration for this check.
It cannot tell whether a named profile exists, grants Git access or takes
effect. Lane eligibility stays the same. A route carrying
`default_permissions` still cannot run a Codex lane.

<a id="git-for-codex-lanes-unreleased"></a>

### Git for Codex lanes

From v0.6.0.

By default a Codex lane cannot commit (below). `--lane-git` gives each Codex
lane its own repository and a permission profile that lets it commit there.
It is decided in [Git for Codex lanes](design/codex-lane-git.md) and is off
unless a person turns it on:

```sh
looptender lanes enable -c /private/example/looptender.yaml --max-active 2 --max-per-day 12 --lane-git
```

The review then shows the exact rules in place of the sandbox lines:

```text
  Lane Git        on: each lane gets its own repository in its lane folder; it reads your
                  repository's objects and writes nothing in your repository
  Lane folder     /private/example/state/native-lanes/<id>
  Profile         a Codex permission profile made for each lane, under a random name:
                  the workspace sandbox (its worktree and temporary folders), plus
                  write  <lane folder>/out, the handoff folder
                  write  <lane folder>/git, the lane's own Git folder
                  read   <lane folder>/worktree/.git and, in the lane's Git folder, config, hooks,
                         info, objects/info, commondir, config.worktree, worktrees, modules
                  never your repository, another lane's folder or anything of the coordinator's
  Network         off: the coordinator fetches a lane's branch from its folder and pushes it
  Your config     not read by Looptender: its MCP servers and trusted projects apply to every
                  lane on that account; its sandbox settings and writable roots do not
  Needs           a full clone; spawn refuses a shallow or partial repository
```

- Lane Git is for Codex lanes only. `--lane-network on` (with `--lane-git`)
  lets lanes reach any network address; it is off by default. Network on is
  not limited to the internet: a lane may also reach the local services
  of your user on this computer, including this account's stored logins and
  Looptender's own router. For stored logins this was seen on macOS only,
  where Codex's sandbox rules allow the Keychain service when network is on
  ([how it was checked](#who-can-reach-the-key)); it was not checked on Linux
  or with a real Codex lane. The review says so before you answer:

  ```text
  Network         on: lanes can reach any network address
                  and may reach the local services of your user on this computer, including this account's
                  stored logins and Looptender's own router
  ```

  Without `--lane-git`, network is what each route's own Codex configuration
  sets, and the same applies where it is on. Turn it on only for lanes you
  would trust with those logins. Off does not hide login files: Codex's
  sandbox lets a lane read files anywhere your user can.

  A Claude Code lane runs with its route's own Claude Code settings, and
  Looptender adds no sandbox or network limit. Its review says that, with the
  same note on local services.

  Enabling again without `--lane-git` turns lane Git and lane network off for
  new lanes. Lanes already spawned keep
  their repository and profile.
- At spawn Looptender refuses a shallow or partial source repository, a
  `--branch` the repository already has and a `--base` that is not a
  commit, then runs
  `git clone --shared --no-checkout --template= --separate-git-dir <lane>/git`
  from the repository into the lane's worktree folder. The lane's repository
  borrows the person's objects (Git's alternates) and has no hooks. Its
  `origin` is set to the person's `remote.origin.url`, read the same hardened
  way as for records, with URL user information, query
  and fragment removed. An SSH user name without a password can remain.
  Paths can still contain private information. A missing or unparseable
  origin is removed. An error reading the configuration stops the spawn.
  Looptender does not copy the repository's `insteadOf` rewrites, extra HTTP
  headers, credential helpers or push URLs. The lane's branch is
  made there, at the base commit. Nothing is written in the person's
  repository: no branch, worktree or configuration. A failure removes what
  the spawn made and records nothing.
- Each lane's profile is named `looptender-lane-` and 32 random hexadecimal
  digits, made at spawn and saved in the lane's record, so a profile of the
  same name in the person's `config.toml` cannot widen it. It is passed as
  `-c` settings after the route's `extra_args`, in place of
  `-s workspace-write` and `--add-dir`. Its paths are the state folder's real
  path, with links resolved. The resume command `lanes show` prints,
  `cd '<worktree>' && codex resume '-c' 'default_permissions="looptender-lane-<nonce>"' ... <session>`,
  passes the same profile; it is offered only for a worktree in its lane
  folder.
- `--shared` depends on the person's repository keeping the base's objects;
  a `git gc --prune` there after the base becomes unreachable would break the
  lane's repository. The repository's own hooks do not run in the lane.
  A global `core.hooksPath` in the person's Git configuration does not apply
  to the Git commands Looptender runs to create the lane; it still applies to
  the ones the lane's agent runs.
- Turning lane Git on, or spawning a lane with it, writes the lanes record as
  version 3. Builds before this one cannot read it: restore `lanes.json` from
  a backup before rolling back, as for version 2.
- Shown with Codex 0.177.3's `codex sandbox` on a lane this build spawned in
  a fictional repository: the lane edits, writes its handoff, commits and
  makes branches in its own repository; it cannot write its brief, its turn
  record, its repository's config, hooks or `commondir`, or anything in the
  person's repository, including its objects; pushing to the person's origin
  path is refused; with network off a push to a loopback listener is refused
  and with network on it works. Not shown: a real `codex exec` turn with the
  profile, and whether a session resumed with `codex resume` keeps it.

## Spawn

```sh
looptender lanes spawn -c /private/example/looptender.yaml --id docs --route primary \
  --repo /work/example-app --base origin/main --branch lt/docs \
  --prompt-file /private/example/briefs/docs.md
```

- `--route` is `primary` or the ID of an enabled candidate in the loop's
  fallbacks file, or for an observed loop one of its
  [lane routes](#lanes-for-an-observed-coordinator), on the loop's lane provider (`adapter: claude` or
  `adapter: codex`). The route's account, model, effort, permission mode,
  budget and environment are used as configured. Only its working directory
  becomes the lane's worktree.
- After v0.6.0: a route whose model or effort is outside the loop's
  [`model_policy.lanes`](configuration.md#model_policy), or whose effort is
  above the owner's [effort ceiling](configuration.md#timing) or not on its
  scale, is refused with exit 1 before anything is created. The message names
  the rule. A ceiling file that cannot be read refuses every lane. With neither
  set, nothing changes. What is compared is the route's configured provider,
  model and effort: one the route does not state is not refused, and neither is
  an effort set in a way Looptender does not read, such as `--effort` in a
  Claude Code route's `extra_args`. A lane a person starts from Studio (New
  lane, or a checkpoint's successor lane) is not checked against either.
- From v0.6.0, for a Claude Code route:
  - Without `loop.lanes_own_folders_only: true`, nothing changes: the
    route's `extra_args`, including every `--add-dir` and every allow rule,
    reach the lane exactly as configured. `validate` and `doctor` say when
    lanes on a Claude Code route still inherit `--add-dir` folders.
  - With the key, the lane drops every `--add-dir` (both `--add-dir DIR` and
    `--add-dir=DIR`). An allow rule that is exactly
    `Edit(//STATE/native-lanes/*/out/handoff.json)` or
    `Edit(//STATE/native-lanes/*/out/report.md)`, for this loop's state
    folder, is narrowed to the lane's own ID in place of `*`. Each rule is
    narrowed on its own, so a handoff-only rule stays handoff-only. Every
    other rule stays exactly as written: Read and Bash rules, other tools,
    another lane's rules and other `native-lanes/` paths. Nothing is ever
    added.
  - `init --role coordinator` writes the key, so its memory directory and
    `briefs/` never reach a lane and no lane may edit another lane's handoff
    or report. For any other loop, a person opts in by adding it.
- From v0.6.0: a Codex lane never gets the route's `writable_roots` or
  `network_access`, whatever the key says; both are new.
- A Codex lane route needs `sandbox: workspace-write`. Any other value, or
  none (Codex's own default is read-only), is refused. The route's
  `extra_args` are refused, in every spelling (`--flag value`,
  `--flag=value`, joined short forms), when they carry:
  `--dangerously-bypass-approvals-and-sandbox`, `--dangerously-bypass-hook-trust`,
  `--approve-for-me`, `--trust`, `-s`/`--sandbox`, `--add-dir`, `-C`/`--cd`,
  `--worktree`, `-p`/`--profile`, `--remote`, `--remote-auth-token-env`,
  `--ignore-rules`, `--ignore-user-config`, `--enable`, `--disable`,
  `-o`/`--output-last-message`, `--cyber-access-program`, and the older
  `--yolo`, `--full-auto` and `-a`/`--ask-for-approval`; or a `-c`/`--config`
  setting whose key starts with `sandbox`, `approval`, `approvals`,
  `auto_review`, `apps`, `profile`, `profiles`, `permissions`,
  `default_permissions`, `features`, `hooks`, `notify`,
  `allow_symlinked_codex_home`, `writable_roots`, `projects` or
  `mcp_servers`. This list covers the route's `extra_args` only. It was
  checked against `codex exec --help` of Codex 0.173.0 and Codex's
  configuration reference on 2026-12-13; a later Codex may add options it
  does not cover. Looptender passes no approval option.
- Looptender does not read the person's Codex configuration. Trusted projects
  and MCP servers (which run outside the sandbox) can apply in either mode.
  The workspace sandbox normally allows writes to temporary folders too.
- Without lane Git, the first turn adds the handoff folder with `--add-dir`.
  The person's Codex configuration can affect writable roots and network
  access. In the [default sandbox check](design/codex-lane-git.md#1-what-a-codex-lane-can-do-today),
  the lane could edit files and write its handoff. It could not stage or
  commit because the linked worktree's Git files were outside its writable
  folders. Network fetch and push were blocked with network off.
- With [lane Git](#git-for-codex-lanes), the generated profile
  sets the writable folders and network access for the lane instead.
- <a id="git-folder-outside-the-sandbox"></a>**The repository's Git folder must
  be outside what the loop's agent can write.** Codex's workspace sandbox
  protects a Git folder only at the top of a writable folder. When the primary
  or an enabled fallback is a Codex route with that sandbox, and the
  repository, one of its worktrees or a Git settings file it uses is below
  one of the route's writable folders (`codex.workdir`, `writable_roots`, or
  a folder in `extra_args`), Looptender does not create the lane, nothing is
  written, and the message names the file or folder and the writable folder.
  The fix: make the repository itself the working folder or writable root, or
  keep it outside them. A repository that is one of them is protected even
  when a folder above it is writable too; a second repository below that
  folder is not. Lanes with [their own Git](#git-for-codex-lanes) do
  not use the repository's settings and are created; for them only the
  person's own Git settings files must be outside those folders. A route that
  sets no sandbox is treated as `workspace-write`. `init`, `lanes enable`,
  `status` and `doctor` (`sandbox.git_folder`) say so ahead of time. The
  check reads Looptender's configuration only. **Not protected:** a
  repository below a folder that Codex can write for another reason, such as
  `writable_roots` in Codex's own `config.toml`, a permission profile, or the
  temporary folders (`/tmp` and `$TMPDIR`, which Codex's workspace sandbox
  leaves writable by default). Looptender gives no warning about a repository
  there. Keep the loop's repositories out of them. The folders of other loops
  are not checked here either. For a BB loop, give the thread a project that
  is the repository itself, not a folder above it.
  For an [observed coordinator](#lanes-for-an-observed-coordinator), the
  folders counted are the ones its Codex lanes write: each recorded lane's
  worktree and handoff folder, and its own Git folder with lane Git. The lane
  route's `workdir` and `writable_roots` are not counted; no lane gets them.
- A lane started from a linked worktree is created from the repository that
  worktree belongs to, at the commit `--base` names in the worktree. The
  worktree's own settings (`config.worktree`), a sparse checkout among them,
  do not carry over. A worktree whose Git folder names another shared Git
  folder (`commondir`) is refused.
- <a id="content-filters-that-stand-alone"></a>**Content filters must stand
  alone.** Checking out the lane's files runs the content filters they use,
  such as Git LFS. Looptender lets a filter run only when its program is an
  absolute path, or a name found on `PATH`, outside the repository and every
  folder the loop's agent can write, and its arguments name no file there.
  For a Codex route in the workspace sandbox, or one that sets no sandbox,
  those folders include the temporary folders: `/tmp`, and `$TMPDIR` or the
  route's own `TMPDIR` when its `env` sets one. A path that passes through a
  link in one of these folders counts as inside it.
  A program that runs code from other files does not count: shells, `make`,
  `env`, `python`, `node` and other interpreters, package runners and version
  manager shims. Nor does a command with shell syntax such as pipes, variables
  or redirections. When the lane's files use a filter that does not pass, the
  lane is refused before anything is created, and the message names the
  setting and the fix. When only an argument is the problem, move that file
  and change the argument. A filter that no line in the Git attributes names
  does not matter.

  Creating a lane runs a filter's `smudge` or `process` command, and removing
  a worktree its `clean` or `process` command; only those are checked. So a
  `smudge` command such as `python3 -m example_filter` stops the lane, and
  `python3 -m nbstripout` as a personal `clean` command can make a cleanup
  keep a worktree. The fix is to name the tool's own program instead, such as
  `nbstripout`, installed outside those folders.

  Use a program that does not load code from the folder it runs in; this
  includes a wrapper you wrote yourself. Keep filters in your global or system
  settings. Before you enable lanes, list those in the repository's own
  settings with `git config --local --get-regexp '^filter[.]'` and remove any
  you do not need.
- Antigravity starts await the [live trial](#antigravity-lane-review).
  Grok Build and other ACP routes remain unsupported.
- `--branch` must be ASCII letters, digits, `-`, `_`, `.` and `/`, at most
  100 characters, in parts that start with a letter or digit. It is
  published in the lane's [record](#records), so name branches
  after the work, never an account, person or path; a pattern cannot tell a
  token from a word.
- The brief is copied into the lane's directory. Where the loop's project has
  a [working agreement](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes),
  Looptender adds it to the brief once, before the handoff instructions.
- The worktree is `<state_dir>/native-lanes/<id>/worktree`, on a new branch
  made with `git worktree add -b`, or with lane Git a repository of the
  lane's own (above). Looptender never commits, pushes, merges or deletes
  anything there. The Git commands it runs to create the lane run no hooks,
  so a `post-checkout` hook that prepares a new worktree does not run: put
  that step in the lane's brief. Checkout filters such as Git LFS do run, when they
  [stand alone](#content-filters-that-stand-alone), so filtered files are
  checked out as usual.
- The session is given `LOOPTENDER_LANE_ID` and `LOOPTENDER_LANE_HANDOFF`.
  The lane writes its [handoff document](assignments.md#lane-document-coordinator-import-acknowledgement)
  to that path, with `declaredBy` set to its lane ID. The path is in the
  lane's handoff folder, `<state_dir>/native-lanes/<id>/out/`, apart from the
  turn records a check reads, so a lane that can write its handoff cannot
  rewrite its own turn record. A lane spawned by an earlier build keeps its
  handoff at `native-lanes/<id>/handoff.json`, and a check still reads it
  there. Looptender appends the
  exact schema to the brief it sends: an example object with the lane's ID, the
  rules for each outcome, and the check
  `looptender assignment handoff --draft --file "$LOOPTENDER_LANE_HANDOFF"`.
  Inside the lane, where `LOOPTENDER_LANE_ID` is set, or with `--lane ID`,
  that check applies the rule settlement applies and, on a refusal, prints the
  same reason `lanes show` gives. The added text also tells the lane to stop
  only processes it started, by their recorded process or task ID.
  Only the schema's fields are accepted; anything else goes in `report.md`.
- A lane may also write a free-text `report.md` beside the handoff document,
  in the same folder. Looptender never reads it to decide anything. Studio's
  Work page shows it read-only when a person asks for it
  ([Studio API](studio-api.md#work-read-only)).
- Exit 1 with `usage-limit.json could not be read` (from v0.6.0) means the
  loop's usage-limit record is damaged, so no lane starts on any of its routes
  until a person [clears it](operations.md#which-limit-which-account-and-what-you-can-do).
- Exit 75 means the machine's load, `--max-active` or `--max-per-day` refused
  the spawn, or the loop's usage-limit record says the route's window is spent
  until a time still in the future. The record keeps a route the loop has
  [handed off from](operations.md#which-limit-which-account-and-what-you-can-do)
  (from v0.6.0). Try again later. A lane whose turn could not be confirmed started
  is recorded as `unknown`. It holds its slot and is never started again.
- This build has no command that releases an `unknown` lane: `lanes stop`
  comes in slice 2, and `lanes disable` keeps lanes as they are. Until then,
  a person who has checked that the lane's turn is not running (`lanes show`
  names its directory; the runner's `run.json` and `exit` files are there)
  raises the cap from their own terminal, for example
  `looptender lanes enable -c CONFIG --max-active 3 --max-per-day 12`, with
  `--lane-git` (and `--lane-network on`) again if the loop had them. The
  unknown lane stays in the record as history and keeps counting toward the
  per-day cap for 24 hours. Do not edit `lanes.json` by hand.
- Only the loop's own session (or a person) may spawn for a loop. A lane
  cannot spawn lanes. For an observed loop the own session is told by
  [its session ID](#lanes-for-an-observed-coordinator).
- After v0.6.0: just before it starts a lane, `lanes spawn` reads the loop's
  control record. What it does depends on who runs it. A session that carries
  a BB thread or supervised-loop marker counts as an agent's, and so does an
  observed loop's own session, told by
  [its session ID](#lanes-for-an-observed-coordinator); this is a
  cooperative check, not proof of a person.

  | Control record | An agent's session | A person's terminal |
  | --- | --- | --- |
  | Enabled, nothing set | starts | starts |
  | Stopped | refused | refused; the message gives the `looptender resume` command |
  | Paused, awaiting a person, completed, superseded or not enabled | refused | starts, and prints one line with the loop's state |
  | Cannot be read | refused | refused |

  A refusal exits 1 and creates nothing. The agent's column uses the same
  control conditions as the supervisor's start of a
  [requested lane](#a-codex-coordinator-requests-the-supervisor-starts). A
  request itself can still be written while the loop is paused or held; it
  waits. Studio's New lane and a checkpoint's successor lane are refused in
  every state but the first, for a person too. A lane that is already running
  is not affected.

## A Codex coordinator requests, the supervisor starts

A Codex coordinator runs its commands inside Codex's own sandbox. A lane
started from there would inherit that sandbox, and the coordinator cannot
write the lanes record. So the request path follows the loop's lane
provider, not the coordinator: when the loop's lanes run on Codex and
`lanes spawn` runs in the loop's own session (the supervised session, or the
loop's BB thread), it starts nothing.

- **The request.** The command checks everything spawn checks (enabled, lane
  provider, the route's profile, the model policy and effort ceiling, the caps,
  the spent window, the brief) and
  that the repository is one of the loop's own (`loop.progress.repositories`,
  or the primary route's working directory when none is listed, the rule
  Studio's launch uses). It writes one request with the brief in it to
  `<state_dir>/native-lanes/requests/<id>.json` and prints
  `lane <id> requested`. A pending request counts toward both caps. Lane IDs
  `requests` and `refused` are reserved.
- **The request folder.** Every loop with a headless Codex route has
  [one](#the-request-folder-of-a-codex-loop), with or without
  lanes. `lanes enable` creates it when the lane provider is Codex, and the
  supervisor creates it if it is missing, because a sandboxed coordinator
  cannot. While lanes are enabled, the supervisor starts any valid request
  file in the folder, whoever wrote it and whatever the lane provider; any
  process running as the same user could write one. While they are not, it
  refuses each lane request at its next check, held or not, and `lanes enable`
  first refuses any that is still there, so turning lanes on never starts an
  earlier request. It removes them while it updates the lanes record and says
  how many it removed and how many refusals it recorded. The removals stay
  even when `lanes enable` then refuses and leaves lanes off: a removed
  request is never put back. Lanes are never given the request folder.
- **When the supervisor starts it.** Only at a check that has made its
  decision, sent anything that decision sends, and found nothing to hold: the loop enabled, not stopped, paused,
  held, awaiting a person or past its deadline; inside the loop's window;
  the coordinator's own session idle or working, not in error, not waiting on
  a person and not at a usage limit found in that same check; and the
  decision is to do nothing, wake or nudge, and its send did not fail. Just
  before each start the supervisor reads the loop's control record again, so
  a stop, pause or hold written during the check, including one the check's
  own send set, wins. The machine's load must also admit new work. Otherwise the request waits for a later check. The
  supervisor then checks the request again (repository, route, profile, caps,
  spent window), removes it, creates the worktree and starts the lane. A
  request is started at most once: a lane ID already in the record is never
  started again. A start it cannot confirm becomes an `unknown` lane, held
  and never retried.
- **Waiting, expiry and stop.** Requests wait through pauses and holds. A
  request not started within 24 hours is refused as expired and never
  started. The 24 hours run from the date in the request or from when the
  supervisor first saw it, whichever is earlier; the supervisor keeps that
  first sighting in its own record, which the coordinator cannot write, and
  refuses a request dated more than a minute in the future. That record,
  `native-lanes/request-seen.json`, sets only this limit. If it is missing,
  damaged or written by a newer build, the 24 hours from first sighting start
  again at the next check that reads the requests, and the date in the request
  still applies. It does not decide whether a lane was already started; the
  lanes record does. A stopped loop refuses pending requests.
- **Incomplete scans.** The supervisor scans up to 4,096 request folder
  entries, including temporary files. If another entry exists, the scan
  is incomplete. Queued starts wait for a complete scan.
  At exactly 4,096 entries the queue is readable, but a new request
  needs a free entry. `lanes spawn` checks the caps and the free entry and
  writes its request while holding `.tmp-admission.lock` in the request
  folder, the only folder a sandboxed coordinator can write there, so two
  requests cannot take the same last place. The lock file stays in the
  folder, is not a request and does not count as an entry; leave it there.
  The operating system releases the lock when its holder exits. If another
  process keeps it for 10 seconds, `lanes spawn` requests nothing, says so
  and exits as deferred, so the caller can try again. The supervisor never
  waits for this lock.
  An idle coordinator sees unverified child work. Status reports the count
  as unavailable. `lanes list` and lookups of unrecorded IDs fail instead
  of returning a partial list. You can still inspect a recorded lane.
  A stopped loop refuses the requests it can see and warns if the scan
  was incomplete. Inspect the folder for abandoned temporary files and
  verify the pending list while still stopped before resuming.
- **Refusals.** A request that cannot start (expired, another repository, a
  route no longer configured, a route outside the model policy or effort
  ceiling as they stand at the start, a cap, a spent window, a usage-limit
  record that cannot be read, a failed
  `git worktree add`, or an unreadable request file) is refused on its own,
  without blocking the others, and is never retried. `lanes list` shows
  pending requests with their expiry and refusals with the reason; refusals
  are kept for seven days, at most 50, and count toward `--max-per-day` for
  24 hours. Request files are read without following links and without
  blocking on special files. Each file must contain a single UTF-8 JSON
  object. The supervisor refuses duplicate or unknown fields, incorrectly
  capitalized field names, null values and trailing non-whitespace data.
- Requested lanes count as child work, so the coordinator is not woken for
  idleness while they wait or run; it is still woken when a lane finishes.
- A person at a terminal starts the lane at once. When a loop's lanes run on
  Claude Code, `lanes spawn` takes the direct path, whatever its coordinator's
  provider. The direct path [reads the control record](#spawn) just before
  the start (after v0.6.0).

<a id="the-request-folder-of-a-codex-loop-unreleased"></a>

## The request folder of a Codex loop

From v0.6.0.

For a loop with a headless Codex route, the supervisor adds one folder,
`<state_dir>/native-lanes/requests` (mode 0700), to each new Codex session
with `--add-dir`. It is there so the session can
[ask for a person](#a-codex-coordinator-asks-for-a-person) or
[say the loop is finished](#a-codex-loop-says-it-is-finished).
Nothing else in the state folder becomes writable.

- **What it takes.** A request for a person and a completion request. A lane
  request counts only while
  a person has lanes enabled on the loop.
- **When a session has it.** Codex keeps a session's folders from its first
  turn, so a loop created before this build gets the folder at its next new
  session. No state file changes. v0.5.0 does not read the folder.
- **When it is withheld.** The supervisor does not add the folder when it, or
  `native-lanes` above it, is a symbolic link or not a folder, when the lanes
  record cannot be read, or when a lane is named `requests` or `refused`.
  Without lanes enabled it is also withheld while it holds anything but
  requests and their temporary files. The supervisor never lists or removes
  files through a link in the folder's place, or the files of a lane with one
  of those two names.
- **The sandbox still decides.** With Codex's read-only sandbox, `--add-dir`
  has no effect and the session still cannot write a request. That is also what
  `codex exec` uses when neither the route's `codex.sandbox` nor your Codex
  configuration names a sandbox. Looptender does not change the sandbox.
- **Where a person sees it.** Setup prints a `Request folder:` line before
  anything is written (in `limitations` with `--json`). `status` has a
  `request folder:` line (`requestFolder` in JSON: `state` is `ready`,
  `pending` or `withheld`, with `path`, `laneRequests` and `readOnlyRoutes`).
  `doctor` has `agent.<id>.request_folder` for each Codex route, a warning
  when the folder is withheld or the route sets the read-only sandbox. These
  describe what new sessions are given; Looptender does not record whether a
  session that is already running has the folder.

<a id="a-codex-coordinator-asks-for-a-person-unreleased"></a>

## A Codex coordinator asks for a person

From v0.6.0.

A sandboxed Codex coordinator cannot open its loop's control lock, so
`looptender await-user` cannot set the hold. When that permission is denied
in the loop's own session, the command writes a request to
`<state_dir>/native-lanes/requests/await-user.request` instead. This is the
[request folder](#the-request-folder-of-a-codex-loop) the session
may already write, and the state folder stays closed to it. The loop needs no
lanes.

- **Requested is not held.** The command prints
  `hold requested, not set yet` and exits 0. The loop's supervisor sets the
  hold at its next check, before that check decides anything or sends. Until
  then nothing holds the loop for the question. Check `looptender status`
  before relying on the hold.
- **What it can ask for.** One await-user hold on this loop, with its note.
  The request cannot clear, resume or withdraw a hold, change a control or a
  route, or name another loop. Any process running as the same user could
  write the file, so the hold is not recorded as the owning thread's: only a
  person lifts it.
- **What wins.** A stopped loop refuses the request. A loop already waiting
  for a person also refuses it and keeps its hold and note. The request waits
  while the loop is paused, off, completed or in a `looptender wait`. With
  `assignment_lifecycle`, the same assignment review as the direct command
  must pass.
- **Bounds.** One request can be pending. The note is at most 8 KiB of UTF-8
  text and is refused, not shortened, when longer. A request not applied
  within 24 hours expires. The supervisor does not follow symbolic links, and
  refuses malformed files, files over the size limit and requests dated more
  than a minute in the future.
- **Applied at most once.** The supervisor removes the file before it saves
  the hold, and sets no hold if it cannot remove it. If the save then fails,
  the request is refused and not retried.
- **Where it shows.** `status` has a `request:` line (`awaitRequest` in
  JSON) with the state `pending`, `applied` or `unreadable`. The history
  records the hold as `await-user_requested`. A refusal prints a warning and
  is recorded in `runs.jsonl` as `await-user_request_refused` with the reason;
  after it `status` shows neither a hold from the request nor a pending one.

A session that was not given the folder, or whose sandbox refuses it, still
gets the failure: `await-user` exits 1 and says the request failed. A
supervisor on a build without this feature sets no hold from the file.

<a id="a-codex-loop-says-it-is-finished-unreleased"></a>

## A Codex loop says it is finished

From v0.6.0.

`looptender complete` also needs the control lock, so a sandboxed Codex
session cannot mark its loop complete, and a finished loop would keep sending
turns. When that permission is denied in the loop's current Codex session,
the command writes a request to
`<state_dir>/native-lanes/requests/complete.request` instead, in the same
[request folder](#the-request-folder-of-a-codex-loop).

- **Requested is not recorded.** The command prints
  `completion requested, not recorded yet` and exits 0. The loop's supervisor
  records the completion at its next check, before that check decides anything
  or sends. Until then the loop is not complete.
- **The same completion.** The supervisor binds the declaration to the current
  goal revision, sends the subscribed `complete` report with its usage summary
  and holds the loop, as the [direct command](operations.md#completing-a-task)
  does. It is a declaration, not verified success. A loop with
  `assignment_completion` needs a reviewed declaration, which a request cannot
  carry, so its request is refused.
- **What it can ask for.** Only completion of this loop, with a note. It
  cannot clear or change a hold, a control or a route.
- **What wins.** The request is refused, not kept for later, when the loop is
  stopped, paused, off, waiting for a person or for a condition,
  being transferred, taken over by another loop, or already complete. A
  pending await-user request, even one that cannot be used, also wins. The
  command itself refuses in the same cases and writes nothing.
- **What must not have changed.** The request names the control record, the
  goal revision, the task text with the working agreement, and the Codex
  session it was made under. The supervisor refuses it when any of them
  differs. So a pause that was resumed, any other control save, a changed goal
  or prompt, a handoff, a session reset or a new session ends the request. A
  loop that is still finished can ask again on its next turn.
- **Which session may ask.** The command compares the `CODEX_THREAD_ID` that
  Codex gives its commands with the session recorded for the loop's current
  route, and refuses when it is missing or different. Any process running as
  the same user could still write the file, so this is a cooperative check.
- **Bounds.** One request can be pending. The note limit, the 24-hour expiry
  and the checks on links, size, dates and unknown fields are those of an
  [await-user request](#a-codex-coordinator-asks-for-a-person).
- **Applied at most once.** The supervisor removes the file before it saves
  the completion, and records none if it cannot remove it. If the save then
  fails, or the supervisor ends in between, the loop is not complete and the
  request is not retried. A copy of a used request is refused, because the
  control record has changed since.
- **Where it shows.** `status` has a `completion request:` line
  (`completionRequest` in JSON) with the state `pending`, `applied` or
  `unreadable`. The history records `complete_requested`. A refusal prints a
  warning and is recorded in `runs.jsonl` as `complete_request_refused` with
  the reason.

A session without the folder, or whose sandbox refuses it, gets the failure:
`complete` exits 1 and says nothing was requested. A supervisor on a build
without this feature does not complete the loop from the file.

## A BB thread's request through the plugin

From v0.7.0, with the BB plugin at v0.8.0 or later. The thread runs
`bb looptender complete` or `bb looptender await-user`
([how to ask, and the answers](operations.md#ask-from-a-sandboxed-bb-thread)),
or its agent calls the plugin's tool, `looptender_ask_for_this_loop`.
Fixture-tested on macOS and Linux; no live loop has been finished this way.

A BB Claude Code thread's sandbox refuses the loop's state folder, and the
request folder too. The plugin runs outside that sandbox. It finds the one loop
whose current route is the calling thread, and runs this on that loop's device,
with `BB_THREAD_ID` set to the calling thread:

```sh
looptender complete --request --via bb-plugin --note-stdin -c /private/example/looptender.yaml
looptender await-user --request --via bb-plugin --note-stdin -c /private/example/looptender.yaml
```

It writes the same two files as a Codex session, `complete.request` and
`await-user.request`, in a second form (`version` 2), and creates the folder
when it is missing. The thread is not given the folder. The rules above for
what wins, bounds, expiry and applying at most once hold for both forms, with
these differences:

- **Who may ask.** Only the BB thread the loop runs in now, on its current
  route. A lane, an earlier thread after a handoff and a thread whose loop now
  runs elsewhere are refused.
- **What it is bound to.** That thread, and the loop's owner with its
  generation. A completion request is also bound to the control record, the
  goal revision and the task text with the working agreement. A change to any
  of them refuses the request. A hold request may wait through a pause, but not
  through a change of thread or owner.
- **Assignments.** With `assignment_lifecycle`, a hold request must pass the
  assignment review for the thread that asked, when it asks and again when the
  supervisor decides.
- **The note.** It is read from standard input with `--note-stdin`. `--note`
  is refused with `--request`, so the text is never an argument to
  `looptender`. It is one to `bb`, where the agent types it.
- **BB does not confirm the caller.** BB passes on the thread the call names
  without checking it, so another process can name that thread. This is a
  cooperative check. `status` (`via` and `thread` in JSON) and the `complete`
  report say
  `asked through the BB plugin as thread thr_example1, which BB does not confirm`,
  and `runs.jsonl` records `via`, `thread` and `callerConfirmed: false`. The
  control history says the same without the thread, as
  `bb_plugin_complete_requested` or `bb_plugin_await-user_requested`.
- **The plugin's tool.** It runs the same command with `--via bb-plugin-tool`.
  BB supplies the thread to that tool from the session that made the call.
  `looptender` cannot check that the tool set the flag: another process that
  can write the request folder can run this command by hand with the loop's
  thread. So this too is a cooperative check. `status` and the `complete`
  report say
  `asked, as the request says, through the BB plugin's tool as thread thr_example1, where BB supplies the thread; looptender did not check that`.
  `runs.jsonl` records `via`, `thread` and `callerConfirmed: false`, and the
  control history has `bb_plugin_tool_complete_requested` or
  `bb_plugin_tool_await-user_requested`. The value
  grants nothing more than `bb-plugin`, and every rule above holds for both.
- **No supervisor.** When none answers, the request is still written and the
  answer says nothing is recorded until one runs.
- **An older build.** One that knows only the first form refuses the file and
  removes it, and so does one that does not know the `via` value. v0.5.0 does not read it. Neither completes or holds the loop.

A person can undo either outcome with `resume`. The thread cannot lift a hold
set this way.

## Lanes for an observed coordinator

From v0.7.0. Decided in the
[Sessionpipe parity design](design/sessionpipe-parity.md#decided-2026-12-30)
(answers 4, 5 and 6). Tested with stand-in agents, and once with a
[real chat in VS Code](testing.md#lanes-from-a-vs-code-chat-2027-01-01) that
started two lanes. The carry-on step at a usage limit has only fixture coverage.

**Tell the session about its loop.** `lanes enable` ends with one short text to
paste into the chat. It names the loop's configuration, `lanes spawn` with the
lane routes that can run, and `lanes wait`:

```text
The Looptender loop for this chat is /private/example/looptender.yaml. To see its state, run `looptender status -c /private/example/looptender.yaml`.
To work in parallel, start Looptender lanes with `looptender lanes spawn -c /private/example/looptender.yaml` (`looptender lanes spawn --help` lists the options; its --route is lane-docs), then run `looptender lanes wait -c /private/example/looptender.yaml` in the background to get their results.
```

[Setup](sessionpipe.md#the-text-for-the-chat) prints the same text without the
lane line, because lanes are off then, and names `lanes enable` as your step. An
agent that was told nothing can find all of it: `looptender --help` lists the lane
commands, and [`looptender context --here`](operations.md#which-loop-supervises-this-session)
finds the loop that observes the chat and prints this text.

The [trial](testing.md#lanes-from-a-vs-code-chat-2027-01-01) ran before these
three existed. Asked only to use Looptender lanes, the chat found no way to start
one and did the work itself. Given the configuration's path and the names of the
two commands, it started both lanes. The text above has not been tried in a real
chat.

A loop that observes a session through [Sessionpipe](sessionpipe.md) has no
route a lane can run on: its only route is the observed session. Such a loop
may name **lane routes**, headless Claude Code or Codex routes that are used
for lanes and for nothing else:

```yaml
loop:
  adapter: sessionpipe
  sessionpipe:
    session: claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e
    events_file: /private/example/sessionpipe/tier0.jsonl
  progress:
    repositories: [/work/example-app]
  lane_routes:
    - id: lane-docs
      adapter: claude
      claude:
        workdir: /work/example-app
        model: example-model
```

- **What a lane route is.** A route a person configured for that loop's
  lanes. It is never a fallback, a handoff target or a route of the loop, and
  nothing but a lane runs on it. At most 8, each `adapter: claude` or
  `adapter: codex`, with the keys a route of that adapter takes. Only an
  observed loop may have them; any other loop runs lanes on its own routes.
  The key is in [configuration](configuration.md#loop).
- **Claude Code coordinators first.** `lanes enable` refuses an observed loop
  whose `sessionpipe.session` is not `claude-code:<id>`. An observed Codex
  session runs in Codex's sandbox, which cannot write the lanes record, and
  Looptender adds no folder to a session it did not start.
- **The first time.** For a loop that is not on yet,
  [`looptender finish`](sessionpipe.md#finishing-the-setup-in-one-review) can write
  one Claude Code lane route and enable lanes after the same review (from v0.7.0).
- **Enable.** As for any loop, a person enables lanes from an ordinary
  terminal with both caps. The lane provider is the provider of the lane
  routes; when they are on both providers, `--provider` names one. The review
  lists each lane route and says how the session is told apart and how a
  finished lane is read:

  ```text
  Lanes for loop example-observed
    Lane provider   claude-code, the provider of the lane routes you configured
    Routes          lane-docs (claude, example-model), a lane route: used for lanes only, not a route of the loop
    Permissions     each route's own Claude Code settings
    A lane writes   what those settings allow; its handoff goes in its handoff folder
    Network         Looptender adds no limit: unless those settings do, lanes can reach any network address
                    and may reach the local services of your user on this computer, including this account's
                    stored logins and Looptender's own router
    Started by      lanes spawn, when the observed session or you run it; refused for the session
                    while the loop is not enabled, stopped, paused, waiting for a person or completed
    Own session     the session whose CLAUDE_CODE_SESSION_ID equals the ID in sessionpipe.session;
                    a cooperative check, not proof. Any other Claude Code session is refused
    Finished lanes  read with lanes wait, lanes list and lanes show; nothing is sent to the
                    observed session, and no lane is started through Sessionpipe
    Caps            2 running, 12 a day
    Never           another provider, sandbox bypass, approval flags; a lane at a limit is held
  ```

- **Spawn.** `lanes spawn --route lane-docs ...`, with the same options,
  caps, load check, spent-window refusal, model policy and effort ceiling as
  any lane. `--route primary` is refused: the observed session is not a
  headless route. `--repo` rules are unchanged.
- **Which session is the loop's own.** Claude Code gives the commands it runs
  `CLAUDE_CODE_SESSION_ID`. `lanes spawn` compares it with the ID in
  `sessionpipe.session`:
  - equal: the loop's own session;
  - set and different: refused, "a Claude Code session can spawn lanes only
    for the observed loop it is the session of";
  - not set: a person's terminal.

  Any process can set the variable, so this is a cooperative check, like the
  supervisor marker and the BB thread ID. Looptender reads only that
  variable, never the session or its transcript.
- **Stop and pause win.** The loop's own session is an agent's session for
  the [control record read](#spawn) just before a start: it is refused when
  the loop is not enabled, stopped, paused, waiting for a person, completed
  or superseded, or when the record cannot be read. A person's terminal
  follows the person's column there: refused on a stopped loop, started with
  the loop's state printed otherwise.
- **Codex lane routes.** When the lane provider is Codex, `lanes spawn` in
  the loop's own session starts nothing and writes a request, and the loop's
  supervisor starts it under the rules for
  [requests](#a-codex-coordinator-requests-the-supervisor-starts). The
  observed session needs its own permission to write
  `<state_dir>/native-lanes/requests`; Looptender does not add it. As for
  any request, it can be written while the loop is paused or held and waits;
  the supervisor reads the control record before it starts anything.
- **Unknown outcome and limits.** Unchanged: a start that cannot be confirmed
  is an `unknown` lane that holds its slot, counts toward both caps and is
  never started again; a lane at a usage limit, a refusal, a policy block or
  an account restriction is held and never moved to another route.
- **A finished lane sends nothing.** Running and requested lanes count as
  child work, as for any loop. When a lane's turn ends, the next check
  records it, and that is all: no finished-lane wake is made for an observed
  loop, with or without `sessionpipe.send: wake_only`, and the ordinary idle
  wake of a `wake_only` loop carries no lane line. `lanes list` therefore
  keeps saying "not yet announced" for such a loop's finished lanes. The
  coordinator reads the result with [`lanes wait`](#wait-for-a-lane),
  `lanes list` and `lanes show`.
- **Nothing through Sessionpipe.** No lane is started, messaged or stopped
  through Sessionpipe, its `ask` or its triggers, and Looptender does not run
  the `sessionpipe` program for lanes.
- **Not yet.** Lanes for an observed Codex or other session, the
  finished-lane wake for a `wake_only` loop, and `doctor` checks of a lane
  route's program. Studio's New lane was not tried with lane routes.

<a id="carry-on-at-a-limit"></a>

### Carry on while the observed session is at its limit

From v0.7.0. When the last check read the observed session at a usage limit
(this needs [`limits_file`](sessionpipe.md#limits-from-a-tier-1-file-opt-in)),
`status` and `doctor` can give you a ready `lanes spawn` command. Local Studio
also lets you copy it when identifiers are visible. Run it in your own
terminal. Starting the lane sends nothing to the observed session, which
stays the loop's session.

1. **Beforehand:** name a lane route on an account or provider with its own
   limit, and enable lanes. Looptender does not know which account the observed
   session uses, so it cannot check that for you. Ask the session to keep a
   brief in `<loop name>-carry-on.md` beside the loop's configuration, for
   example: "Keep a short brief of this task, what is done and what comes next
   in that file, for someone who takes over." `lanes enable` prints the path.
2. **At the limit:** commit what the lane needs, since it starts from the last
   commit. Check the brief, and run the command.
3. **Afterwards:** the lane leaves a branch, a handoff document and a report.
   Once the limit has reset, ask your session to read
   `looptender lanes show`, then review and merge the branch as for any lane.

The step is not shown while a lane is running, requested or `unknown`, while
the loop is paused, held, stopped or completed, or once the reset time has
passed. If you type in the session meanwhile, nothing stops: the lane has its
own worktree, but the two may do the same work twice. The reasons are in the
[design](design/observed-session-carry-on.md).

## Watch and finish

```sh
looptender lanes list -c /private/example/looptender.yaml [--json]
looptender lanes show -c /private/example/looptender.yaml [--json] docs
looptender lanes wait -c /private/example/looptender.yaml [ID ...]
```

`lanes spawn`, `lanes list` and `lanes show` give each lane's place in Studio,
as a location rather than a link: `see it in: Studio → Work →
example-coordinator → docs` (`studio` with `--json`), naming the coordinator
as Studio does. Looptender does not print a Studio address: opening Studio
mints a one-time address for the person who runs `looptender panel`, and
nothing here starts it. A coordinator that starts lanes, or is asked about
them, lists them with their state and that place; the finished-lanes notice
in its wake says so in one sentence. This is guidance only and grants
nothing.

<a id="wait-for-a-lane"></a>

### Wait for a lane

From v0.7.0.

```sh
looptender lanes wait -c /private/example/looptender.yaml [--timeout 30m] [ID ...]
```

One blocking, read-only command, for any loop with lanes. A coordinator runs
it in the background; when it exits, the coordinator's own harness tells the
session. Looptender sends nothing.

- **What it waits for.** Without IDs, the first lane to end after the command
  started. With IDs, the first of those lanes to end; a named lane that has
  already ended is printed at once. A lane has ended when the lanes record
  says `settled`, `no_handoff`, `error` or `unknown`.
- **A closed chat.** When the [chat a loop observes](sessionpipe.md#a-closed-chat-waits)
  is closed, running lanes finish and no requested lane is started. You can
  read an ended lane's result by ID even while the chat is closed. Without
  IDs, the command skips lanes that ended before you started waiting.
- **What it prints.** One fixed line per ended lane, the same pointer the
  finished-lane wake carries, never the lane's output:

  ```text
  Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c /private/example/looptender.yaml docs
  ```

- **It reads, and only reads.** The lanes record, the request folder and the
  loop's control record, every five seconds. A lane is recorded as ended by
  the loop's next check, so the command returns after that check, not at the
  moment the turn ends. It marks nothing announced and changes no lane, wake,
  hold or route.
- **Exit codes.** 0: a lane ended. 75: no lane is running or requested, so
  there is nothing to wait for. 124: the time ran out (`--timeout`, default
  30 minutes, at most 24 hours); run it again. 1: the loop is stopped, so no
  check will record its lanes until a person resumes it; a named lane does
  not exist; or the lanes record cannot be read.

### A lane that waits for CI

A lane that opened a pull request waits for its runs in one command, not a
polling loop:

```sh
looptender ci-wait --repo example-org/example-app --pr 42 --timeout 9m
```

It checks once a minute and waits out GitHub's API rate limit. Exit 124 means
the time ran out: run it again in the same turn. The lane needs network access
and a signed-in `gh`. A Codex lane with Git enabled has network off by default;
there the coordinator pushes the branch and does the waiting. See
[wait for CI with one command](coordinating-lanes.md#wait-for-ci-with-one-command).

### A lane's session

Each lane records two things about its agent session, both from structured
sources only:

- **Where the session is saved** (`sessionHome`), decided when the lane is
  spawned from the environment its turn gets: `route` when the route's own
  `env` sets `CLAUDE_CONFIG_DIR` (Claude Code) or `CODEX_HOME` (Codex),
  `environment` when the route does not and the environment `lanes spawn`
  ran in does, `default` otherwise. Never the folder's path or an account
  name.
- **The session ID** (`sessionId`), recorded when the turn ends, from the
  runner's structured output: Claude Code's final `session_id`, or Codex's
  `thread.started` `thread_id`. Never read from transcript text. A lane that
  ended without one (a crash, or an earlier build) says `session: not
  recorded`.

For a settled lane with a session, `lanes show` prints a terminal command
that resumes it in its worktree (`resume` with `--json`), for example
`cd '<worktree>' && claude --resume <id>` or `... && codex resume <id>`.
When the session is not in the provider's default folder it says to set the
same `CLAUDE_CONFIG_DIR` or `CODEX_HOME` first. Looptender never runs that
command, and does not see or record anything a resumed session does. Studio
shows the same ID and command in a lane's detail, locally only. Whether
`codex resume` finds a session that `codex exec` started has not been checked
live.

`status` shows one `lanes:` line for a loop that has lanes.

At every check of the parent loop, running lanes count as child work, so the
coordinator is not woken or nudged while they run. A lane whose turn has
ended is recorded from structured fields only:

| Turn | Handoff | State |
| --- | --- | --- |
| ended cleanly | valid | `settled`, with its outcome |
| ended cleanly | missing or invalid | `no_handoff` |
| ended at a usage limit | any | `error`, held unless a [move](#moving-at-a-usage-limit) starts |
| ended with another error | any | `error`, with the error class |

For a Codex lane the turn is read from the runner's exit status and Codex's
`turn.completed`, `turn.failed` and `error` events. A refusal, a policy block or an account restriction
settles as `error` with that class and holds the lane without a move. An unclassified failure is `unknown`
and triggers nothing.

For a `no_handoff` lane, `lanes show` reads the handoff file again and adds
`handoff not accepted:` (`handoffNotAccepted` with `--json`) and the reason, for example a missing file, missing required fields, fields the schema
does not define (by name), or a `declaredBy` that is not the lane's ID, with
the path it read (`handoffRead` with `--json`): the `out/` folder, or the
earlier `handoff.json` when only that exists. "No handoff file was written"
means neither exists. The reason never quotes field values.

**Commits a handoff lists as evidence.** For a finished lane with a valid
handoff, `lanes show` looks up each commit in `evidenceRefs` in the lane's own
repository, and prints one line per commit (`evidenceCommits` with `--json`,
each with `commit`, `result` and, when it could not be checked, `reason`):

```text
evidence commit 89abcdef0123: found in the lane's own repository
evidence commit 0123456789ab: NOT FOUND in the lane's own repository
evidence commit fedcba987654: could not check (the lane's worktree is gone)
```

- **What counts as a commit.** An entry that is only a commit ID (all 40 hex
  digits, or 7 or more with at least one digit and one letter), an ID with at
  least one digit after the word "commit" or "head", a full 40-digit ID anywhere
  in the entry, and a commit link. Anything else is left alone, so "PR 12" or a file name is
  never marked.
- **Where it looks.** The worktree and repository recorded when the lane was
  spawned. A lane's worktree shares its repository's commits, and a Codex lane
  with Git borrows them, so `found` means the commit exists there. It does not
  show that the lane made it, that it is on the lane's branch or that it was
  pushed.
- **When it could not check** (`could_not_check`), nothing is known either way:
  the worktree is gone, the repository was not recorded or is no longer the one
  recorded, Git failed or reported a problem, five seconds passed, or a short ID
  names more than one thing. A commit link that is not found is also
  `could_not_check`, because it may name another repository.

The lookup is one local, read-only Git command with fetching turned off. It
runs when `lanes show` is run, so a later answer can differ. It is information
for the coordinator and the person: it changes no lane's state or outcome, no
record, wake, hold or route. Studio does not show it yet. Handoffs of BB and
ACP lanes, imported with `assignment handoff`, are not looked up: Looptender
did not create their worktrees.

A turn ending is not completion. Except for an
[observed loop](#lanes-for-an-observed-coordinator), which is sent nothing,
the coordinator is woken once for finished
lanes it has not been told about, under the same conditions as any idle wake:
inside the window, nothing queued, the minimum wake interval kept. Every hold,
pause and stop still wins. The wake carries one fixed line per lane, never
the lane's output:

```text
Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c /private/example/looptender.yaml docs
```

A send the agent did not accept is tried again at later wakes, up to
`loop.errors.max_reprompts` times.

## Moving at a usage limit

Unreleased and off by default. Before starting lanes, put `lanes: same`
on a headless destination in the loop's fallback file or standard list.
Leave `rate_limit` in `errors.failover_on`. The review at `lanes enable`
explains the caps and the same-login rule. A [separate rule](#reviewing-a-provider-change)
allows a new session on the other provider. A Codex lane with its own permission profile holds
until keeping that profile on resume has been verified.

When the lane's own finished turn reports a usage limit, a check can
resume the same session on a different model, even if the coordinator
also reached a limit. The check uses the coordinator's choice among
later available steps, skipping limited models and steps the lane
already tried. For a resume, the step must allow the move, use the same agent and login,
be unmetered and keep or narrow the lane’s access. A limit
on the whole login stops moves on it. Unknown and network errors never
qualify. On a resume, effort can only stay the same or fall.

The branch, worktree and unfinished changes stay in place. The old
handoff, if any, stays in `out/handoff.before-move-N.json`. The fixed
message asks the lane to check what is done, continue the task and
write the handoff. The lane finishes on the new step, even if the
original limit resets while it works.
Each move takes a running slot and one start in the last 24 hours.
It leaves `max_sends` unchanged. At most five lanes move per check.
Each step is tried once per lane. Looptender reads the loop's control
record and the current effort ceiling again just before the start.
A pause does not end a turn that already started. Before another start,
the check looks for turns that have just finished. If a lane has just
hit a limit, other starts on that login wait for the next check to read
its scope. A limit counts even when the lane reporting it cannot move.
Looptender keeps every rejected model family. An explicit denial of
ordinary usage holds the whole login even without a full window.
An unknown start counts and holds indefinitely, even after later activity.

Use `status` or `lanes show` to see moves. Even with moves off,
`status --json` lists lanes with an uncertain move in
`unknownNativeLaneStarts`. A different route configuration,
including new agent settings added by an update, can leave a waiting lane
held. Both commands say when the saved settings no longer match. The
check compares the configured login and folder. It cannot detect a login
replaced inside the same folder. Lanes started before opt-in or with an
inherited login folder hold. An inherited login, billing or endpoint
override outside the route also rules out a move, as does a change of
home folder. A provider endpoint in the loop or route environment always
rules out a move. The router writes its address in the tool's settings
file, which does not by itself trigger this rule.

With no move rule enabled, an ordinary new lane keeps the version 2
record that v0.6.0 reads. Lane Git keeps version 3. Enabling a rule
later does not let those lanes move.

Each new lane saves a digest of the provider and login folder. With moves
off it stays in a separate file beside the prompt, so an older build can
still read the lane record. If moves are enabled later, a check can use
that digest to tell whose limit applies. It grants no permission to move.
Neither file stores a key or token or a digest of either.
A limit with no saved login counts for every login of the saved provider.
Older builds refuse the [version 4 lane
record](design/native-lanes.md#reserving-a-move-at-a-usage-limit).
Claude Code 2.1.337 reported a weekly limit for all models and its reset
with `--output-format stream-json --verbose`. Looptender requests
`--output-format json` for turns. A result alone does not establish
which window is blocked. A live lane resume remains unverified.

When a Claude lane reports a clear limit without a window, the check
holds the login unless an allowed usage reading identifies a family
limit. On a Mac with Apple silicon, assign the route to the same account,
executable and login folder and check **Usage updates** in Accounts.
Without a matching account and usage updates, or on another platform,
the lane holds. Looptender never turns updates on for a lane.

The check uses Claude Code's model-free usage reader at most once per
login, after the failure, with 15 seconds for the reading and time left
to act. A dry run makes no reading. The shared weekly window must
show room. A missing five-hour window is fine. Any exhausted shared
window, including the OAuth apps window, holds the login. The reading
must show an exhausted model window whose name matches whole words in
the failed model ID. A model window at zero with no reset is ignored.
A used window without a reset leaves the reading unclear.
No exhausted family can take the lane. A shared limit in the turn
always wins. A reading never creates or clears a limit or changes how
long the coordinator waits.

An unclear or failed reading, including an unfamiliar window, leaves one
more chance at the next check. A check with too little time uses a chance
without starting the reader. See `status` for a waiting lane. If the
window is still unclear, the result becomes final and the coordinator
gets the ordinary finished-lane notice. Older builds refuse version 5
while the lane file contains this reading history.

### Reviewing a provider change

Unreleased and off by default.
A person can choose `lanes: new-provider` for a headless step on the other
provider in a loop's own fallback list. With `limits set`, add
`lanes=new-provider` to that step, for example
`--step codex:gpt-5.3-codex:medium,permission=accept-edits,lanes=new-provider`.
Review the whole list because the command replaces it. Use `lanes=stay`
to take the rule off a step. The default list and BB settings do not
offer this rule. A BB thread or supervised session cannot use
`limits set` to grant it.

Approval covers future tasks without another prompt per task. The new
session receives the original task and reads unfinished work in the
same worktree. It receives no transcript. Check the destination account,
model, effort, permission, folders and caps in the review. Its own account
settings can also allow tools, network access and writable folders.
Looptender adds only the worktree and handoff folder. Codex also has
temporary folders. Each move uses one running slot and one daily
start, at most five moves in a check and each step once per lane.

The decision uses the lower permission of the lane and the destination,
with the same comparison as the coordinator. Settings that cannot be
compared hold. For example, a Claude lane on `auto` holds at a Codex
step with full permission. The lower permission is `auto`, and Codex
has no such setting. The review flags this when you set up the step.
`status` lists the destination account and model for each rule. See
`limits plan` for the full review.

The destination uses the effort chosen for that step,
subject to the loop's lane rules and the current ceiling. A metered
route, a provider endpoint override or a Codex lane with its own
permission profile rules out the move. A change of account on the same
provider is outside this rule. Earlier lanes without a saved rule hold.

Only the lane's own finished turn can trigger the change. A limit on
the entire source login can still allow a step on the other provider.
Looptender checks the current list, the destination login and its limits,
the original task, the worktree, the caps and the loop controls again
just before starting. A stop request for the lane also prevents a start.
The old session is left alone. The new one uses the same branch and
handoff folder. It gets the usual handoff instructions.

A reservation counts even if the check is interrupted before the start.
An unknown outcome holds the lane and is never retried. Check `status`
for the source and destination providers and models. The next ordinary
wake can tell the coordinator about a confirmed move. When the lane
finishes, the coordinator gets the usual lane result with both providers.
A usage limit on the second provider ends the attempt. The lane holds,
with no further automatic move or return after a reset.

The first reservation for a new provider writes lane file version 7.
Earlier builds refuse it. A lane with only the saved rule uses version 6.

<a id="records-unreleased"></a>

## Records

From v0.6.0.

When a lane has settled (`settled`, `no_handoff` or `error`), the next
writing check writes one record of what the lane produced. For a lane at a
limit, the result becomes final when a move is ruled out or the resumed
lane finishes. This does not wait for a coordinator wake. If a pending
move is abandoned, the failed turn keeps its archived handoff. The
record uses that file for the handoff digest and `lanes show` gives its
path. A lane with a final record cannot move again. A record is
unsigned unless a person created this device's signing key and turned
signing on for the loop ([signing](#signing-a-record)). Nothing is
sent anywhere. The design is in
[lane records and Traceweave signing](design/traceweave-support.md).

```sh
looptender lanes record  -c /private/example/looptender.yaml docs [--publishable] [--json] | --bundle
looptender lanes records -c /private/example/looptender.yaml --commit 2222222 [--json]
```

At spawn, after `git worktree add` (or the lane's clone) and before the lane's session starts,
Looptender saves what it knows about the new worktree in
`native-lanes/.records/<id>/spawn.json`: the worktree's Git link and Git
folders, the commit it was created at, and the repository's
`remote.origin.url`. The URL is read with `git config --no-includes --file`
on the repository's own config file, with every inherited `GIT_*` variable
removed and the global and system configuration off. At settle no Git
command runs: the check reads the lane's `HEAD` and its branch (a loose ref,
else `packed-refs`) as files, never through a link, and only after it finds
the worktree's `.git` link is still the one saved at spawn. Repository
configuration (hooks, signature programs, includes, promisor remotes) is
never used, nothing is fetched, and the repository is not written.

The same reading covers a lane whose worktree has its own repository in the
lane's folder (`native-lanes/<id>/git`, a Codex lane with
[lane Git](#git-for-codex-lanes)):
its `.git` link names that folder, which is both its Git folder and its
common folder, and the URL is read from that repository's own config file.
The common folder saved at spawn is the one read at settle, so a
`commondir` file the lane adds later is not followed, and a branch whose
ref folder is a link is not read.

What a record holds, and where each fact comes from:

| Field | Source |
| --- | --- |
| `recordVersion`, `draft` | fixed: `looptender-lane-record-draft-1`, `true` |
| `repository.urlSha256` | SHA-256 of `remote.origin.url` at spawn, with any user name, password, query and fragment removed |
| `repository.url` | always `null` in this build (`not_allow_listed`); there is no allow-list yet |
| `base.commit` | the commit the lane's worktree was created at, saved at spawn |
| `head.commit` | the lane's `HEAD`, read from its Git files when the record is written |
| `head.branch`, `head.onSpawnedBranch` | the `--branch` given at spawn, and whether `HEAD` was still on it; the branch the lane switched to, if any, is in the local form only |
| `pullRequest` | always `null` in this build (`no_structured_source`) |
| `loop`, `lane` | the loop's configured name and the lane's ID |
| `route.provider` | the lane's provider, recorded at spawn; `route.model` is `null` (`not_recorded_at_spawn`) |
| `startedAt`, `settledAt` | the lanes record, RFC 3339 UTC to the second; claimed by Looptender, not proved |
| `observedAt` | when the check that wrote the record read the head |
| `outcome` | `{"state":"settled","outcome":…}`, `{"state":"no_handoff"}` or `{"state":"error","errorClass":…}` |
| `handoffSha256`, `reportSha256` | SHA-256 of the exact bytes of the handoff document and `report.md`; the files are hashed, never read for meaning |
| `looptender` | this build's version, and its commit when the build is stamped with one and has no local changes |
| `nullReasons` | for every `null` above, its fixed reason code |

A value Looptender cannot read is `null` and named in `nullReasons`, never
guessed. Reason codes: `worktree_missing`, `git_link_changed`,
`ref_unreadable`, `detached_head`, `no_origin_remote`, `remote_unparsable`,
`local_path_remote`, `branch_not_publishable`, `no_handoff_file`, `no_report_file`,
`not_regular_file`, `too_large`, `unreadable`, `not_recorded`,
`not_recorded_at_spawn`, `no_structured_source`, `not_allow_listed`,
`build_not_stamped`, `build_has_local_changes`. Digests are 64 lowercase hex
digits. A remote that is a local path, or that does not parse, is not hashed.

Two forms are written, each once, in `native-lanes/.records/<id>/`, a folder
that is not inside the lane's folder, its worktree or its handoff folder:

- **Publishable** (`record.json`): the fields above and nothing else. No
  route ID (route IDs can name accounts), no account name, no path, no remote
  URL, no branch the lane chose, no brief, report or transcript text.
  `--publishable --json` prints these stored bytes exactly, with no newline
  added.
- **Local** (`record.local.json`): the same members plus `local`, which holds
  the route ID, the `--base` ref, the worktree path, the observed branch and
  the remote URL with credentials removed. `--json` prints these bytes. It
  stays on the device.

Both are [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) canonical JSON,
written through a temporary file and linked into place, so an existing file
or a link at that path is refused, never replaced or followed, and left
read-only. Once written, no check writes them again. The check that writes
them keeps the bytes in memory, and those are the bytes it signs; it never
reads a record back from disk to sign it.

The records folder is outside every folder a Codex lane may write. A lane
whose own permission settings let it write anywhere the person's account can
(for example a Claude Code route in a permissive mode) can still change files
there, as it can change `lanes.json`: an unsigned record is Looptender's
account of what it saw, not evidence against such a lane.

A digest of a public repository URL can be matched by anyone who guesses the
URL; it keeps the URL out of the record, it does not make it secret.

`lanes records --commit` lists the lanes of the loop whose record names that
head commit (7 to 64 hex digits, matched as a prefix), with the SHA-256 of
each publishable record. It reads the loop's lane records; there is no index
across loops.

Recording runs under its own time limit of at most 10 seconds per check,
inside the check's own limit. A check that runs out of time writes nothing
for the lanes it did not finish, and a later check writes them; `observedAt`
then says when the head was read. A dry run writes nothing.

A record that cannot be written changes nothing else: the lane keeps its
state and outcome, and the coordinator is woken as usual. `lanes show` then
says `record: not written (<reason>)`, and `--json` carries
`record.written: false` with the reason. A lane spawned before this build has
no spawn facts and gets no record (`record: none; the lane was spawned before
lane records`). If `spawn.json` cannot be written, or a file is already at
that path, the lane gets no record and `lanes show` says the facts known at
spawn could not be saved; an existing file is never adopted. Any `record.failed` in the records folder, whatever it holds, means the
record is not written.

<a id="signing-a-record-unreleased"></a>

### Signing a record

From v0.6.0.

Off by default. Two steps turn it on, both a person's, from an ordinary
terminal:

```sh
looptender records key create
looptender records signing -c /private/example/looptender.yaml on
```

- **The key.** `records key create` makes one Ed25519 key for this device
  from the system's random source. It is never imported, copied or derived
  from another credential, and there is no export command: `records key show`
  prints only the public key, its SHA-256 and the first 32 hex digits of that
  SHA-256, which is how the key is shown everywhere. Creating or retiring the
  key, and turning signing on or off, are refused in a BB thread, in a
  supervised session, and when a process that started the command carries one
  of those markers (the check `reply` uses). On Windows they are refused.
  Create asks before writing; `--yes` skips the question. The check is
  cooperative, not proof of a person: an agent that tries can get past it,
  by starting the command from a detached process with the markers removed,
  or by writing `native-lanes/record-signing.json` itself, and on Linux
  `records-key/device.json` and `device.key` too.
- **Where it is kept.** On macOS, in the login Keychain as the generic
  password item `looptender lane records`, written by `/usr/bin/security`
  with the secret on standard input, never on a command line. On Linux, in
  `records-key/device.key` (mode 0600, folder 0700) under Looptender's
  [per-user configuration directory](configuration.md#per-user-directories);
  a key file others can read, or a link, is refused. Both keep
  `records-key/device.json`, the public key and which store holds the secret.
  The secret is never logged, printed, shown in status output or put in a
  record. Any process running as the person's account can read it; see
  [who can reach the key](#who-can-reach-the-key).
- **Retiring it.** `records key retire` deletes the secret and keeps the
  public key as `records-key/retired-<key>.json`; bundles it signed still
  check against it. Rotation and compromise reports wait for Traceweave's key
  events; until then a person retires the key, creates a new one, and tells
  anyone who checks records which key to expect.
- **Per loop.** `records signing -c FILE on|off` writes
  `native-lanes/record-signing.json` in the loop's state directory; with no
  `on` or `off` it shows the setting and whether this device has a key.
  Records written before signing was on stay unsigned.

**What is signed.** When signing is on and a writing check writes a lane's
record, it signs the publishable bytes it just built and wrote, from memory.
It signs nothing else: not a commit, tag, branch or release, not the handoff
or report (the record holds only their digests), and nothing a lane supplies.
A record that was already on disk, or that this check did not write, is not
signed. If the login Keychain is locked, macOS may show its unlock dialog to
a supervisor running in the person's desktop session; this has not been
checked. The signed statement follows Traceweave's draft-5 registration format
(`traceweave-registration-draft-5`), pinned to traceweave-spec commit
`8e6c4f70576ff1cc9fa904ffd1ca899d5ac91b6e` and marked draft, as a DSSE
envelope with one Ed25519 signature:

- one subject, `looptender-lane-record`, the SHA-256 of `record.json`;
- `contentKind` `other`, a fresh 32-byte nonce and the subject's possession
  digest;
- `implementation`, the name `looptender` with this build's version and
  commit, and `specCommit`, the pinned spec commit;
- no `claims`. Traceweave says a registering tool never fills in a claimed
  creation time from its own clock, so `startedAt`, `settledAt` and
  `observedAt` stay Looptender's claims inside the signed record;
- no time evidence. No time service is contacted.

The bundle is written once, read-only, to
`native-lanes/.records/<id>/record.bundle.json`.

**What a signature shows.** Only that the key shown signed a statement naming
the record's bytes. With no time evidence it gives no time. It does not show
who wrote the code, whether the lane's work is right, that it was pushed or
merged, that the record's facts are true, or that a person approved anything.
Whether to trust the key is the choice of whoever checks it.

`lanes show` and `lanes record` compare the bundle's key with this device's
`records-key/device.json` and say which it is: this device's key, a key this
device retired, a key that is not this device's (`--json`
`record.signature.keyOrigin`: `this_device`, `retired_device_key`,
`other_key`), or `no_device_key` when this device has no key to compare. A
bundle whose key is not this device's still checks against the record if it
names the record's bytes; it was signed somewhere else, or written there by
something other than this device's check.

**Checking it.** Anyone can check a signed record offline with Traceweave's
own standard-library checker, with no account or paid service:

```sh
looptender lanes record -c /private/example/looptender.yaml docs --publishable --json > record.json
looptender lanes record -c /private/example/looptender.yaml docs --bundle > record.bundle.json
python3 -I -B tools/check_registration_bundle.py --artifact 0=record.json record.bundle.json
```

The last command runs from a clone of traceweave-spec at the pinned commit.
Run it without `--require-adapter`: Traceweave's in-toto adapter profile
requires `claims.createdAt` (its open decision RD23), so the checker reports
the statement as outside that profile and Looptender claims no adapter
conformance. The checker does not judge trust in the key, time or key
events, and says so. `--bundle` prints the stored bundle for a person to
publish beside the record; Looptender publishes nothing.

**When a record is not signed.** A signature that cannot be made changes
nothing else: the record is written as before, the lane keeps its state and
outcome, and the coordinator's wake is the same. With no key on the device
nothing more is written and nothing asks for one; `lanes show` says
`signature: none`. Otherwise `signature.failed` beside the record names the
reason and `lanes show` prints `signature: none (<reason>)`; `--json` carries
`record.signature`. Reasons: `key_unavailable` (the Keychain is locked or
refused, or the key file is unreadable, readable by others or a link),
`key_mismatch` (the secret does not match `device.json`),
`build_not_stamped`, `build_has_local_changes`, `build_commit_not_40_hex`
(Traceweave requires the 40-digit commit of a clean build, so a development
build never signs), `sign_failed` and `bundle_write_failed`. A bundle on disk
that does not check against the record beside it is shown as
`bundle_does_not_match_record`, never as signed. A check reads the key at
most once, and only when it has a record to sign.

#### Who can reach the key

Not only Looptender. On macOS the Keychain item trusts `/usr/bin/security`,
so any process running as the person's account reads the secret with
`security find-generic-password` and no prompt. That includes every BB
thread, every supervised session and the loop's own agent, whose work the
records describe. On Linux the same holds for the mode-0600 key file: the
file mode keeps out other accounts, not other processes of this one. The
same goes for `records-key/device.json` and `retired-*.json`: an agent on the
account can plant a retired-key file, so that a bundle it signed with its own
key shows as signed by "a key this device retired". The key origin shown by
`lanes show` and `lanes record` is read from those files and is no stronger
than them.

So a signature does not show that Looptender, rather than an agent or any
other program on the same account, produced it. It shows that something with
the key signed a statement naming the record's bytes. Anyone relying on a
record should weigh it as a statement from the person's account on this
device, not from Looptender alone.

Sandboxes narrow this only for the sessions they hold. The check signs,
never the lane. A Codex lane in `workspace-write` cannot write the key
folder, the setting or the records folder, but Codex's sandbox lets a lane
read files anywhere, so on Linux a Codex lane can read the key file. On
macOS, with the route's Codex network setting off, a process under Codex's
base sandbox rules cannot reach the Keychain; with network on, Codex's rules
allow the Keychain service and a lane can read the item with `security`. This
was checked with a sandbox profile copied from Codex 0.173.0's base rules and
a throwaway keychain, not with Codex itself. A Claude Code route in a
permissive mode, a BB thread, or any unsandboxed agent can read the key in
either store.

## Not yet

The [lane Git sandbox checks](#git-for-codex-lanes) leave real
Codex turns and resume unverified. Other open checks include the shape of
a real usage limit in `exec --json`, interference between sessions in one
`CODEX_HOME` and pushing to a real remote.

ACP routes, `lanes stop`, follow-up turns, native lanes in `lanes
inventory` and `lanes cleanup`, moving lanes with a loop, opening a lane in a
provider's app, and a lane's transcript are later slices. Studio's Work page
lists native lanes read-only, and says "No transcript recorded for this lane"
instead of offering a reply that would reach no one. The menu shows "N lanes
running" under each coordinator with running lanes (Looptender lanes and BB
lanes working at its last check), which opens Studio's Work page on it; a
Looptender lane that ended in error in the last 72 hours (so a Friday
failure still shows on Monday; an end time in the future does not count)
raises the same "has a failed lane" notice as a BB lane. Every check in this repository uses stand-in agents. No real Codex lane has
run.
