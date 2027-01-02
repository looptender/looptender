# Fallbacks

`fallbacks.yaml` is the maintained list of agents the loop may move to when its current agent cannot continue. Point the loop at it with `loop.fallbacks`. A loop can instead follow one list kept for all of a person's loops; see [the standard route list](routes.md) (v0.2.0).

To name an account first, or for the steps from sign-in to a loop's order in one place, see [Add an account, a subscription or a model](accounts.md#add-an-account-a-subscription-or-a-model).

## See what happens when a limit hits

    looptender limits plan                 # every coordinator, short
    looptender limits plan --loop NAME     # everything about one of them
    looptender limits plan --json          # the same record for a program

For each coordinator this says what it runs now and where, its fallbacks step
by step, whether each step is ready, and the first thing to fix. It reads saved
records only: it checks nothing with a provider, sends nothing and changes
nothing. It works the same for BB threads, headless Claude Code and Codex,
other agents, and a mix of them. `bb` does not need to be installed.

- Only a usage limit the provider reports moves a coordinator, plus any other
  error class you set. A refusal, a policy block or an account restriction
  never does.
- A held, paused or stopped coordinator does not move until a person resumes
  it. Archived, switched-off and completed loops are counted, not listed; name
  one with `--loop`.
- "Same conversation" changes the model in the conversation it is in. A
  headless step works in a session of its own, starting from a brief.
- A session Looptender only watches cannot be moved, and the text says so.
- What it says comes from the rules a check uses. A step is "ready" only when,
  as far as is known now, it would take over: not when the last new conversation
  was started less than an hour ago, its account is on hold, nobody approved its
  spending, or nothing would move at all. Then the text says why: outside its working hours,
  a person is in the session, a refusal is still open, its account is on hold,
  its messages or budget are used up, its no-progress limit is reached, or its
  checks have stopped.
- It shows what is known now; the check at the limit decides, and the output
  and its `basis` field say so. Only the check itself can tell these: whether
  the step answers one more small request just before the move (if not, the next
  step is tried), whether its repositories changed since the last check, whether
  another loop is using that conversation, the network, and how busy the
  computer is.
- A check has a time budget, `loop.tick_timeout`. When it runs out before a step
  has answered, the move waits for the next check, and a step whose request was
  cut short is tried after the others.
- A step paid by use also needs an agent whose turn can be capped and whose
  spending can be read. The check finds that out when it starts the turn, and
  does not use the step otherwise.
- With no reset time and no step ready, a coordinator does not wait for the
  reset. It is asked to go on again. When a step is only at a limit itself, the
  coordinator then tries again later and keeps checking its steps; otherwise it
  holds for a person. Grok Build never gives a reset time.
- When [subscription switching](accounts.md) is on for the sign-in it uses,
  another Claude subscription with room is used first, and the text says so.
- When a coordinator moves at a limit but nobody has chosen whether it comes
  back, "does not come back" is among the things to fix, with the command.
- A step that is what the coordinator already runs, is switched off, or shares
  a usage limit with it is listed as not used, with the reason.
- Usage that was not read is "unknown". When several limits are known, the one
  closest to stopping the coordinator is marked.

`--private` adds project names, step ids, account handles and hold notes to the
output. The JSON shape is in
[`limits-plan-v1.schema.json`](schemas/limits-plan-v1.schema.json).

The record shows whether a loop is a coordinator (`role`). That is shown only,
and never decides what a loop does at a limit.

## Set the whole list at once

    looptender limits set --loop NAME --step STEP --step STEP ...
    looptender limits set --loop NAME --use-default
    looptender limits set --loop NAME --go-back automatic|person

This sets every step, in order, for one or more coordinators, headless or in
BB. The list you give replaces the one they have. It shows the provider of each
step, loops that are not coordinators under their own heading, and each one
before and after, names every other change (account, permission, lanes, how a
step starts, moving on early, a lost effort), says what still stops it and what
saving allows, and asks before it saves. Studio does the same through its own
review. You can also [ask for it in your own words](ask.md#setting-fallbacks-by-asking).

    looptender limits set --loop example-atlas \
      --step claude-code:claude-opus-5-6:medium \
      --step codex:gpt-6.3-astra:medium

- `--default` also makes it the default list. `--use-default` gives a
  coordinator the default list again; its own file stays, unused.
- **Going back after the reset.** The review says for each coordinator whether
  it goes back to what it ran first by itself (`automatic`), or stays where it
  moved until a person moves it back (`person`). That is the same for another
  model and for another provider. A coordinator that gets its first list goes
  back by itself, unless you say `--go-back person`. It goes back at the end of
  a turn, at the first check after the reset the provider reported, when that
  model answers again and the coordinator has been where it moved for 30 minutes.
  With no reported reset, the first try comes an hour after the move.
  [Switching back](#switching-back) has all the conditions and times. One that
  has a list keeps what it has; when nobody has chosen, the review says so.
  `--go-back` without steps changes only this. It is saved in the coordinator's
  own `loop.switch_back.enabled`, so the default list
  cannot hold it. When its first model cannot be checked, or is paid by use, it
  cannot go back by itself, and the review names the reason and the fix. A
  session Looptender only watches never moves.
- A step without `permission=` gets the permission the coordinator has now, but
  never more than the list it replaces allowed. The same model on the same
  account, started the same way, is the same step and keeps the permission it
  has, also when its effort changes. A new step gets at most the lowest in the
  list, and its lanes at most what lanes had. The review says when that is lower
  than the coordinator has now. Without a list, a step gets what the coordinator
  has now. More is saved only when you choose it with `permission=`, which also
  covers the lanes of that step. Full permission is always named in the review.
  The default list follows the same rule. `--use-default` is refused when the
  default list allows more than the coordinator has now or than its own list
  did; give it those steps as a list of its own instead.
- When a step that may only read (Claude Code `plan`, Codex `read-only`) or may
  not use every tool (`--disallowedTools`, `--tools`) leaves the list, a new step is refused until you choose its permission, unless the
  coordinator has the same limit itself. A
  headless step with permission settings of its own that are none of the three
  keeps them. A permission that the step's own `extra_args` override is refused,
  and the argument is named. If the current one cannot be read, a step that needs it is
  refused until you choose. The default list holds one permission for each
  step, so it is refused there when its coordinators differ.
- Choosing a permission for a step also covers the lanes of that step, never
  more than what you chose, and the review says so. Lanes on the default list
  may only edit files.
- Network access (headless Codex) and extra folders (headless Codex and
  `--add-dir` of headless Claude Code) follow the same rule. A new step gets the
  lowest of what the coordinator has now and what the steps it replaces had; a
  step that was in the list keeps its own; without a list a step gets what the
  coordinator has. The review says when a step ends up with less than the
  coordinator, and which of the two each step has. `network=on|off` and `folders=coordinator|none` choose for one
  step. Settings in `extra_args` count too. The default list cannot hold either, and
  `--use-default` is refused when it would open more than its own list did.
- A new headless step gets the coordinator's `extra_args`, except those that may
  allow more than the list it had, such as `--allowedTools`, a settings
  file or a profile, and those
  Looptender does not know. The review names what is left out. Add it to the
  list's file yourself if the step needs it.
- When a coordinator does not get a step of the default list, its row names the
  step and says why.
- The same conversation keeps its provider and permission, and the review says
  so when that is more than the list had. Another provider
  needs a new conversation, and saving allows that for the coordinator.
- A headless step works in a session of its own, starting from a brief.
- At a step in the same conversation, lanes stay where they are, and one that
  stopped at the limit goes on there only with
  [`lanes: same`](#move-lanes-at-a-limit-too), which is set in the file and kept
  by `limits set`. When the
  coordinator moves to another provider in a new conversation, lanes the limit
  stopped continue in new lanes, on the step's model or the one you give, and
  come on top of the new conversations; on the same provider they move under it
  as they are. Headless steps have [separate lane settings](#move-lanes-at-a-limit-too). The review says which,
  with the counts.
- Coordinators whose files name the same list are changed together or not at
  all: choose all of them.
- A coordinator on the default list that gets steps of its own, even the same
  ones, has a list of its own from then on. Those lists are saved before the
  default list. When one of them cannot be saved, the default list is not
  saved either, because that coordinator would get its steps.
- A step the coordinator already runs stays in the list and is passed over. The
  same model twice on one account is refused.
- Two models never share a usage-limit label unless you wrote it so yourself.
- Giving a step another account changes the account and nothing else: its
  spending limit, arguments, other variables, early switch and a label you
  wrote stay. When the label is the one the coordinator runs on, the step gets
  one of its own, and the review says so. When the list has the model on more
  than one account and it is not clear which step is meant, it is refused.
- A new step that may only edit files, or that gets auto permission, is named
  in the review.
- Adding a step leaves the others as they are. When a new step without an
  effort means that another one can no longer wait for the turn to end before
  it changes the model, the review names that step and the reason.
- An archived coordinator that uses the same list, and one whose configuration
  cannot be read, are named in the review, because the change may reach them.
- When a coordinator on the default list cannot get a list of its own, the
  review already says that the default list would not be saved.
- A new step that would be paid by use, like the coordinator itself, is
  refused; add it with `looptender routes add`.
- A list with a step that is paid by use, on another tool, or in another
  existing conversation is changed in its own file, not here.
- An agent may run it for its own loop only, never for the default list, and
  never to give a step more permission, network access or folders than it or the
  coordinator has now. A
  step whose own settings are none of the three counts as having less.
- Comments in a list stay with their step.
- It changes nothing for a loop it cannot check, and saves nothing for a loop
  that changed after the review.

## Add a fallback with guided setup

Released in v0.2.0; v0.1.5 does not include this command. For an existing loop:

```sh
keepgoing fallbacks add -c /private/example-loop/keepgoing.yaml
```

**By loop name** (v0.3.0). Every `fallbacks` command (`add`, `handoff`, `move`, `remove`, `check` and `list`) also takes `--loop NAME` in place of `-c`, naming a loop in the [loop registry](local-clients.md) as the `routes --loop` commands do; `--directory DIR` selects another private registry. The command then runs exactly as with `-c` and that loop's configuration file: the same questions, checks, owner rules and records. A name no registered loop has, or one that two registrations share, is refused (exit 2) and nothing is written; pass `-c` for the one you mean. `--loop` and `-c` together are refused.

```sh
keepgoing fallbacks add --loop example-loop
keepgoing fallbacks move claude-pool-b --to 1 --loop example-loop
```

**Permissions are not copied.** When the loop's first route sets a Claude Code permission mode or a Codex sandbox, the new headless fallback starts without one, and after a handoff the agent may not be able to change files. v0.6.0 warns about this in the preview. Add the setting to the fallback yourself ([how](setup.md#let-a-headless-agent-edit-files)).

The [old page](dock.md#what-the-page-shows)'s loop page (from v0.6.0 only in `dock` on Windows; [Studio has no such list](dock.md#if-you-used-the-old-page)) shows `fallbacks add`, `check`, `handoff on` and `move` with `--loop` and the loop's name filled in, to copy and run in Terminal; the page runs none of them.

The guide runs four steps, then a preview and a confirmation. An answer that cannot be used is explained and asked again; nothing is written until the end, and every question that writes has `no` as its default.

**Following your standard route list instead** (v0.3.0). When the wizard starts on a `bb`, `claude` or `codex` loop with no other routes, on its first route, and your [standard route list](routes.md) has routes that apply to it, it first shows what following the list would change and asks `Follow your standard route list and hand off to it on a rate limit, instead of adding a fallback? N of its M switched-on routes apply to this loop. Type yes to follow it (yes/no) [no]`. Only a typed `yes` (or `y`) makes the change: as `routes follow-standard` does, with the same checks and timeline record, and setting `errors.failover_on` to `[rate_limit]` when it is empty (an existing setting is kept, and the question then says how the loop already hands off); the preview shows that change on its own line. A blank line, the end of input or any other answer is no: nothing is written and the four steps below follow. Under `--dry-run` the preview is shown with what yes would do, and nothing is asked or written. The question is not asked when the command line already describes a fallback (any flag but `-c`, `--dry-run` and `--show-ids`), nor with `--non-interactive`; a script uses `keepgoing routes follow-standard`. When the only thing in the way is that `errors.failover_on` is not written as an inline list, the wizard says so in one line and goes on.

1. **Provider.** It lists the agent CLIs found on `PATH` (looked up, never run) and which can be a fallback: headless `claude` and `codex`, Grok Build through ACP (`cursor`, unreleased), or `bb` for an existing BB thread (see [BB threads](#bb-threads)). For Grok Build it needs the `grok` command, and when `agent` is installed too it asks the same print or acp question as setup; only `acp` is accepted, because print mode cannot be a fallback. In a script, `--agent cursor` is enough.
2. **Account.** An account directory you have already signed in to (`CLAUDE_CONFIG_DIR`, `CODEX_HOME` or `GROK_HOME`; a leading `~/` is expanded), or blank for the CLI's current login, and the quota group. The suggested group is the directory's name, otherwise the provider, with a numeric suffix when that label is taken. When your [accounts catalog](accounts.md) has entries for the provider (its own signed-in directory or the normal login), the guide lists them by name and you can type a number instead (v0.3.0): the fallback uses that entry's directory, the suggested group is made from its name, and the fallback states it as its `account`. A typed directory states no account, even when it is an entry's directory; looptender never derives the statement. With no entries, the guide says how to name accounts. The catalog is only read.
3. **Model.** The model for the fallback's turns and, optionally, a cheaper one for scheduled probes (not for Grok Build, whose check sends nothing to a model). Blank keeps the CLI's configured model. Names are not looked up or validated.
4. **Handoff.** The place in the handoff order when other fallbacks exist, and whether to turn on automatic handoff when it is not already on. The default is no.

The preview shows the candidate, the full handoff order with the new entry marked, the handoff trigger, the redundancy rule (with a warning when the listed candidates cannot meet it), the probe policy and the files to be changed. Nothing is written before `yes`; the default answer is `no`.

Scripts use the same path:

```sh
keepgoing fallbacks add -c /private/example-loop/keepgoing.yaml --non-interactive \
  --agent claude --account-dir /private/accounts/claude-b --group pool-b \
  --model example-model --position 1 --dry-run --json
```

`--account ID` (v0.3.0) names an [accounts catalog](accounts.md#say-which-account-a-route-uses) entry for the fallback: its directory is used when `--account-dir` is not given, its name is the default group, and `account: ID` is written. An ID the catalog does not hold, an unreadable catalog, an entry for another provider, an entry whose directory differs from `--account-dir`, and an entry on the normal login for a fallback given its own `--account-dir` are refused, naming the entries that fit. For a BB thread the entry must be for BB or the thread's provider; beyond that the statement is taken as given. A build from before the `account` field refuses a `fallbacks.yaml` that has it: see [Upgrade first](accounts.md#say-which-account-a-route-uses). The JSON result carries it as `candidate.catalogAccount` (`id` and `label`). `--non-interactive` requires `--agent` and writes without asking unless `--dry-run` is set. Other flags: `--probe-model`, `--id`, `--workdir`, `--enable-handoff`, and `--probe-daily-cap`, which is accepted only when the command creates the fallbacks file. `--json` prints a `fallback_add` object with `schemaVersion: 1`: the candidate, order, redundancy, changed files, `warnings`, `notes` and the follow-up commands as argument arrays. Its `handoff` object reports `automatic` and `wasAutomatic` (whether a handoff can happen after and before the change), `changed`, the resulting `failoverOn` and whether `failoverOnWritten`. Account-directory and agent executable paths are withheld from JSON.

### BB threads

A fallback can be an existing BB thread: this loop's own conversation continued on another model, or a different thread on another provider.

```sh
keepgoing fallbacks add -c /private/example-loop/keepgoing.yaml --non-interactive \
  --agent bb --thread thr_example123 --provider claude-code \
  --model example-model --reasoning high --dry-run
```

A thread has one provider, so to continue on another provider without preparing a thread by hand, let the handoff start one (v0.2.0). Nothing is created when you add the fallback:

```sh
keepgoing fallbacks add -c /private/example-loop/keepgoing.yaml --non-interactive \
  --agent bb --new-thread --provider codex --model example-model --dry-run
```

In the guide, type `new` at the thread question. See [hand off to a new conversation](#hand-off-to-a-new-conversation) for what happens at the handoff.

In the guide, steps 2 and 3 become:

2. **Thread.** If you agree (the default answer is no), looptender runs `bb thread list --json` and shows live, visible threads nine at a time by title, provider and status, this loop's own thread first; `more` shows the next page. Pick a number or paste a thread ID; an ID that is not in BB's list is used as typed, with a note. Thread IDs are not printed unless you type `ids` or pass `--show-ids`. If you decline, or the listing is unavailable, you enter the ID and the provider.
3. **Model.** With the same agreement, `bb provider models <provider> --json` supplies a pick list and the reasoning levels each model accepts. A name you type instead is not checked. Blank keeps the thread's own model, except for a thread the loop already uses, where a model different from every recorded use is required (compared without regard to case). Then the quota group (one usage limit; the suggestion is the model's name, otherwise the provider), a cheaper model for scheduled checks, and an optional account directory for the local check.

Those two listings are the only commands this path can run, only in the guided mode and only after `yes`. They are read-only: no message is sent, no thread is created, moved or changed, and no model is called. Flags never run `bb`. Only the structured output is read; an error reply or unexpected shape means "unavailable", and a listing is abandoned after 20 seconds or 8 MiB. Text taken from a listing (titles, providers, statuses, display names) is stripped of control and format characters, including escape sequences and bidirectional overrides, and shortened before it is printed; a listed model name containing such characters is not offered.

What the preview states, because looptender cannot verify it:

- **The account.** BB chooses the account for a thread; looptender cannot see or switch it. A fallback must have a quota group of its own, so giving it one is your claim that it has a separate usage limit. looptender cannot check that claim. A thread that shares a limit with a target already in the loop cannot help and should not be added.
- **The check.** A BB fallback is confirmed with the local `claude` or `codex` CLI, as [probes](#probes) describe. A pass shows that CLI's login works; it shows BB's account works only if BB uses the same login. `--probe-account-dir` points the check at another existing login.
- **The same conversation.** Adding a thread the loop already uses means a handoff switches that thread's model (and reasoning level, if set) with `bb thread update` and continues in the same conversation, with the same history. It is very likely the same account, so it helps only if the other model has its own limit, which only the check before a handoff tests. The provider must be the one the loop already records for that thread. If the primary's `bb.model` is unset, returning to the primary leaves the thread on the fallback's model; the preview says so. To have the switch checked at a turn boundary and confirmed from BB, set `bb.switch_in_place: true` on the candidate; see [switch in place on the same thread](#switch-in-place-on-the-same-thread).
- **The model.** Marked as from BB's list or not checked. With no model set, the check before a handoff uses the local CLI's default model, which may differ from the thread's.

Refused without writing: a missing or malformed thread ID; a provider other than `claude-code` or `codex` (no built-in probe); an unknown reasoning level; a thread the loop already uses with no model, the same model or a different provider; in the guide, a `--provider` that contradicts what BB lists for the picked thread; `--account-dir` or `--workdir`; a missing probe account directory; and a missing local `claude` or `codex` CLI, since the fallback could then never be confirmed. `--thread`, `--new-thread`, `--permission-mode`, `--provider`, `--reasoning`, `--probe-account-dir` and `--show-ids` are refused for headless agents. In JSON, `candidate.thread` is `same_as_primary`, `same_as_fallback` or `other`, `candidate.modelSource` is `bb_list` or `unchecked`, and `candidate.threadId` appears only with `--show-ids`.

### Handoff stays a choice

A handoff can happen only when fallbacks exist and `errors.failover_on` is not empty. Because an absent `errors.failover_on` means `rate_limit`, adding the first fallback to such a loop would start handoff on its own. The command decides it explicitly instead:

- Handoff already on (fallbacks exist and the setting is not empty): nothing changes. `--enable-handoff` has no effect and the preview says so.
- You choose handoff: an empty or absent setting is written as `[rate_limit]`; an existing non-empty setting is kept.
- You do not choose it and the loop's setting would start handoff with the first fallback: `errors.failover_on: []` is written, and the preview names the setting it replaces.

### What it writes

- With an existing fallbacks file, the candidate is inserted at the chosen position. Other candidates, rules and comments are kept. The file is re-emitted, so indentation is normalized, CRLF line endings become LF and blank lines between entries are dropped.
- Without one, it creates `fallbacks.yaml` beside the config (redundancy `min_healthy: 1`, `span: group`; scheduled probes every 12 hours, 24-hour TTL, daily cap 2) and sets `loop.fallbacks`. `keepgoing.yaml` is re-emitted with the same normalization.
- `keepgoing.yaml` is not rewritten when neither `loop.fallbacks` nor `errors.failover_on` changes. Replaced files keep their permission bits; a created file is owner-only.

Writes happen under the loop's tick lock with the guards `retarget` uses: the caller must be the owning BB thread when the loop has one, no BB transfer may be pending, and the files must be unchanged since the preview. A refusal exits 1 for ownership and 75 for a running check, a pending transfer or changed sources. A running daemon uses the new order after its next configuration reload.

### What it refuses

Without writing anything:

- Antigravity, process or unknown agents, Grok Build in print mode, and any loop with a print-mode Grok Build primary.
- A quota group equal to the primary's or another candidate's. For a second model on the same login that has a limit of its own, name the model with `--model` and give it a new `--group`; the message says so.
- The same login as an existing target with the same model. Logins are compared by provider and account directory (symlinks resolved); the CLI's current login counts as one login. With a different model the candidate is accepted with a warning, since it helps only when that model has its own limit. Only headless targets can be compared: a BB primary's account is not visible, which the preview states. Other credentials in the environment are not inspected.
- A config path or fallbacks file that is a symbolic link, because relative paths resolve against the directory the file is opened from.
- A repeated or invalid id, a missing account or project directory, a CLI that is not on `PATH`, an out-of-range position, a model containing spaces or starting with a hyphen, and `--probe-daily-cap` when the fallbacks file already exists.

### Afterwards

The command never runs an agent or a probe, logs in, creates an account or copies credentials. It cannot tell whether the directory is signed in, which subscription it uses, or whether the model exists. It prints the commands to check that yourself:

```sh
keepgoing fallbacks check -c /private/example-loop/keepgoing.yaml --id claude-pool-b --exact --dry-run   # free preview
keepgoing fallbacks check -c /private/example-loop/keepgoing.yaml --id claude-pool-b --exact             # one real request
keepgoing fallbacks list  -c /private/example-loop/keepgoing.yaml
```

Until a probe passes, the candidate is not healthy and is not used; `fallbacks list` names candidates that were never probed.

Not covered yet: detecting accounts or logins, listing models for headless CLIs, BB threads on providers other than `claude-code` and `codex`, process/Grok Build candidates, removing a loop's last fallback, and a BB plugin UI. Tests use fake CLI discovery and temporary loops; no provider was called. See the [roadmap](roadmap.md#11-useful-supervision-features-from-product-analysis).

## Change or remove a fallback

Released in v0.2.0; v0.1.5 does not include these commands. They need a loop that already has fallbacks.

```sh
keepgoing fallbacks handoff on  -c /private/example-loop/keepgoing.yaml   # or: off
keepgoing fallbacks move claude-pool-b --to 1 -c /private/example-loop/keepgoing.yaml
keepgoing fallbacks remove claude-pool-b -c /private/example-loop/keepgoing.yaml
```

Each command prints what will change, the handoff order (marking the target in use now) and the files it will update, then asks; the default answer is `no`. `--yes` writes without asking, `--dry-run` only previews, and `--json` (with `--yes` or `--dry-run`) prints a `fallback_handoff`, `fallback_remove` or `fallback_move` object with `schemaVersion: 1` and an `outcome` of `preview`, `changed` or `unchanged`. Nothing is run: no agent, model or check. The guards are those of `fallbacks add`: the owning BB thread, no pending transfer, the tick lock, unchanged files since the preview, and no symbolic links.

- **`handoff on|off`.** `on` makes rate limits hand off: an empty or absent list becomes `[rate_limit]`, and a list of other error classes gains `rate_limit` and keeps the rest (JSON reports `rateLimitAdded`). It does nothing only when `rate_limit` is already listed. `off` writes `[]`, and does nothing when handoff is already off. A custom list is not remembered: the preview says that turning handoff on again restores rate limits only. Turning handoff off does not move a loop that is running on a fallback back to its primary; use `keepgoing retarget primary` for that. Scheduled checks of the fallbacks continue either way.
- **`move ID --to N`** changes only the order, which decides which fallback is tried first at the next handoff. Recorded health is kept and the loop stays on its current target.
- **`remove ID`** takes the entry out. It refuses the fallback the loop is running on (move the loop first with `keepgoing retarget primary`). Removing a loop's only fallback removes the loop's fallback setup with it, because a fallbacks file cannot be empty: the preview says that the fallbacks file is deleted, `loop.fallbacks` is dropped and automatic handoff is turned off, which is how a `fallbacks arm` or a first `fallbacks add` is undone. To keep the fallback and only stop automatic handoff, use `handoff off`. If the fallbacks left cannot meet the redundancy rule, the preview warns that handoffs will be refused.

**Who may add, move, remove or turn handoff on and off.** A person, or the BB thread that owns the loop. Another BB thread is refused, as before. Any BB thread is also refused, with exit code 2 and nothing written, while the loop has no recorded owner, as for the [standard route list](routes.md#changing-it); checked in the preview and again under the lock. Each `add`, `move`, `remove` and `handoff` that is written adds a `route_change` record to the loop's [timeline](diagnostics.md): the operation (`add`, `move`, `remove`, `handoff_on` or `handoff_off`), the fallback's hashed key for the first three, and who made it as a role (`owner_thread` or `terminal`), never an identity. If that record cannot be written, the change stands and the text output says so; the `--json` result does not carry that note.

What `remove` does with the fallback's records, decided again under the lock when the change is written, not from the preview:

| Record | What happens |
| --- | --- |
| Saved check results in `health.json` | deleted |
| Count of rejected handoff messages in `state.json` | deleted |
| Saved session and turn files in `targets/<id>/` | moved to `removed-targets/<id>-<time>/` |
| Saved output from failed checks in `probe-failures/<id>/` | kept |

So a fallback added later under the same id starts a new session with no check results, and nothing is thrown away that cannot be recovered except those two records. If a step after the file edit fails, the command says which, and running the same `remove ID` again finishes the cleanup even though the id is no longer in the file.

How the files are edited:

- `move` and `remove` cut and paste the entry's own lines. A comment block directly above an entry, with no blank line between and at the entry's own indentation, belongs to it and moves or goes with it (a less indented heading, or a more indented commented-out key of the entry before, stays where it is); the preview lists those lines. Headings and notes set apart by a blank line stay where they are. Every other byte is left as it was, including line endings, blank lines and inline `{...}` values. A candidates list written inline on one line is refused; edit it by hand.
- `handoff` changes only the list itself when `errors.failover_on` is written inline (`failover_on: [...]`), keeping a comment after it. When the key is absent or written as a block list, `keepgoing.yaml` is re-emitted as described for `fallbacks add`: comments and permission bits are kept, indentation is normalized, CRLF becomes LF and blank lines between entries are dropped.

A running daemon rereads its configuration on its interval or at the next control change and uses the new setup from then on; until it has, its checks are skipped because the files no longer match what it loaded. See [loaded configuration checks](operations.md#loaded-configuration-checks).

## Candidates

Each candidate is a full agent definition plus an id and a probe:

```yaml
candidates:
  - id: claude-second-account
    adapter: bb
    provider: claude-code
    group: claude-second-account
    bb: {thread: thr_example123, model: claude-fable-5-1, reasoning: medium}
    probe: {model: claude-haiku-5-5}
```

- `id` is how state, health, and reports refer to the candidate. `primary` is reserved for the loop's own agent.
- `provider` is required. Redundancy counts by it.
- `group` is the account or quota pool and defaults to the provider. Candidates in the active target's group are never handoff targets, never count toward redundancy, and are not probed on schedule, because they draw on the same quota. Set the primary's `group` in `keepgoing.yaml` too.
- `account` is optional: the [accounts catalog](accounts.md#say-which-account-a-route-uses) ID of the account you state the candidate uses. It changes nothing about handoffs, probes or redundancy; `validate` and `doctor` compare it with the catalog. Guided `fallbacks add` does not ask for it; add it by hand, and `fallbacks add`, `move`, `remove` and the `routes` commands keep it as written.
- Order matters. A handoff tries healthy candidates from the top.
- `disabled: true` keeps a candidate in the file without using it.

A BB candidate may name the same thread as the primary with a different `model`. The handoff then switches the thread's model with `bb thread update` before sending the brief. With `bb.switch_in_place: true` the switch waits for a turn boundary and is confirmed from the thread's `executionOptions`; see [switch in place on the same thread](#switch-in-place-on-the-same-thread).

In v0.2.0 a BB candidate may instead set `bb: {new_thread: true, ...}` and name no thread. See [hand off to a new conversation](#hand-off-to-a-new-conversation).

Since v0.5.0 a candidate may be an Antigravity session. It must name a model of a known family (`gemini-`, `claude-` or `gpt-`), which decides which quota windows count, must use the `antigravity` probe, and is written by hand:

```yaml
candidates:
  - id: antigravity-gemini
    adapter: antigravity
    provider: antigravity            # probe.kind defaults to antigravity
    antigravity: {workdir: /private/example-project, model: gemini-4-carbon, effort: medium, mode: default}
```

The first takeover starts a new ACP conversation with the brief, and a later one resumes it; see [Antigravity routes and probes](antigravity.md#routes-and-probes). Opus is refused. One Antigravity login per device: Antigravity routes share one subscription and, by default, the `antigravity` group, so one never hands off to another, even between the Gemini and the Claude and GPT windows. An Antigravity route hands off only at a limit read from `/usage` before a send, never because a turn failed.

Since v0.5.0 a candidate may also be Grok Build (formerly Cursor) through ACP, with its own `GROK_HOME` when it uses another login. [`fallbacks add`](#add-a-fallback-with-guided-setup) writes it (unreleased), or write it by hand:

```yaml
candidates:
  - id: grok-second-login
    adapter: cursor
    provider: cursor                 # probe.kind defaults to grok
    cursor: {transport: acp, workdir: /private/example-project, model: grok-example, env: {GROK_HOME: /private/example-grok-b}}
```

A takeover starts a new ACP conversation with the brief. A print-mode (`transport: print`) Grok Build candidate is refused. See [the ACP transport](cursor.md#the-acp-transport).

From v0.6.0 a candidate may also be a [generic stdio ACP agent](configuration.md#generic-acp-agent) (`adapter: acp`, fixture-tested with stand-in agents only). It must use `probe.kind: acp` (the default):

```yaml
candidates:
  - id: acp-backup
    adapter: acp
    provider: example-acp            # probe.kind defaults to acp
    acp:
      command: [example-acp-agent, --stdio]
      workdir: /private/example-project
```

The first takeover opens a new ACP conversation with `session/new`, and a later takeover reopens it with `session/resume`, or with `session/load` when the agent advertises only `loadSession`.

Also in v0.2.0, a candidate may be an [agent defined in configuration](configuration.md#an-agent-defined-in-configuration) (`adapter: custom`). It needs a `probe` in its definition, or a `command` probe, and is written by hand: guided setup does not create it.

## Probes

A probe is one tiny real request: "Reply with exactly: OK", with no tools, one turn, and a hard timeout. It proves the CLI is installed, logged in, and online, that the model is available, and that the account is not rate limited.

| Kind | What runs | Healthy when |
| --- | --- | --- |
| `claude` | `claude -p` with JSON output (`stream-json` in v0.2.0), no session persistence, restricted tools | exit 0 and the result is not an error |
| `codex` | `codex exec --json --ephemeral` in a read-only sandbox | exit 0 and a `turn.completed` event. On failure without a recognized code, the Codex app-server's `account/rateLimits/read` decides whether it was a usage limit, and when it resets. |
| `antigravity` | `agy login --status`, `agy models` and the `/usage` reading; nothing is sent to the model (since v0.5.0) | signed in, the model listed, and no spent window in the model's family. A spent window fails as `rate_limit` with its reset. |
| `grok` | `grok agent --no-leader stdio`: `initialize` only, in its `GROK_HOME`; never `authenticate`, no session is opened and nothing is sent to the model (since v0.5.0) | the handshake completes and the model is in the `initialize` model list. It cannot see whether sign-in is needed; a turn finds that out. |
| `acp` | the route's `acp.command` argv directly (no shell): `initialize`, `auth/status` only when `agentCapabilities.auth.status` is advertised, and `quota/status` when `agentCapabilities.quota` is advertised; never opens a session or sends a prompt (from v0.6.0, fixture-tested only) | `initialize` succeeds and advertises a way to reopen a session (`sessionCapabilities.resume`, or `loadSession: true`), `auth/status`, if checked, is authenticated, `agentCapabilities.quota` is advertised, and `quota/status` reports available headroom. Fails closed as `unknown` when neither session capability is advertised (nothing further is asked: such an agent fails every turn), when `quota` is not advertised or when no meters are reported; exhausted meters or `-32003` fail as `rate_limit` with the earliest valid future RFC 3339 `resetsAt`; `-32000` or unauthenticated status fails as `auth`. Notifications the agent sends meanwhile, such as `auth/status_update`, are ignored and not read, up to 256 for each reply; a request from the agent, or a `session/update`, fails as `unknown`. |
| `command` | your `probe.command` | exit 0, unless stdout says `{"ok": false}` |

The kind defaults from the adapter or provider: `adapter: acp` uses `acp`, `claude-code` uses `claude`, `codex` uses `codex`, `antigravity` uses `antigravity`, and `cursor` with `cursor.transport: acp` uses `grok`. Other providers need `kind: command`. The `antigravity` probe proves the login, the model and the quota, not that the model answers. The `grok` probe proves the sign-in handshake and that the model is offered, not that the model answers or that a limit has lifted: Grok Build has no usage reading. The `acp` probe checks handshake, `auth/status` only when `agentCapabilities.auth.status` is advertised, and advertised `quota/status` headroom without sending a model request. A known limit: an agent that implements `auth/status` but advertises only a bare `auth` capability is not asked, so a signed-out route with quota headroom can read healthy, and the turn then fails as `auth`; an ACP agent that does not advertise `quota` never reports healthy for switch-back.

Other probe settings:

- `probe.cli` overrides the executable.
- `probe.workdir` sets where the probe runs. The default is a fresh temporary directory.
- `probe.exit_codes` maps a command probe's exit codes to error classes.
- `probe.env` adds environment variables, overriding inherited `claude.env` or `codex.env` values. This applies to scheduled, manual, handoff, and primary switch-back probes, including Codex rate-limit checks. Values are literal, with no `~` or shell-variable expansion. A command probe also receives `LOOPTENDER_PROBE_TIER`, `LOOPTENDER_PROBE_MODEL`, and `LOOPTENDER_CANDIDATE`, and the same values under their earlier `KEEPGOING_` names ([environment variables](configuration.md#environment-variables)).

A `claude` or `codex` probe runs the CLI on this machine with its login. For a BB candidate, that confirms the CLI and account BB would use only when they share the login. When a candidate uses a different account, point the probe at it with `probe.env`, for example `CLAUDE_CONFIG_DIR` or `CODEX_HOME`.

Probe cost depends on the CLI, account billing, model, context overhead, caching, and provider retries. looptender does not estimate a dollar amount or enforce a spending limit. A small prompt does not establish a small bill: one historical Codex probe used about 21,000 input tokens, most cached. That observation is not an estimate for future runs.

Set `probe.every` and `probe.daily_cap` with that in mind. The daily cap limits scheduled probe invocations per candidate, not dollars or all provider requests.

There are three tiers:

- **Scheduled probes** run during ticks inside the time window, at most every `probe.every` per candidate and at most `probe.daily_cap` times per UTC day. A passing probe of any tier also resets the interval. A failed manual or exact probe does not, so the scheduled re-check still runs. A failed scheduled probe sends a `probe_failed` report. They use `probe.model` when set, allowing a different model for the check. `scheduled_disabled: true` turns them off.
- **Exact probes** run right before a handoff, against the candidate's real target model. A candidate that fails is skipped and the next one is tried.
- **Manual probes** run with `keepgoing fallbacks check`. Add `--id` for one candidate or `--exact` to use the target model. Manual probes do not count toward the daily cap. The command exits 1 when the redundancy rule is not met, so a scheduler can alert on it. It holds the tick lock while it runs, and it ignores pause and the time window. A [metered route](api-routes.md#allow-a-metered-route) is checked only when named with `--id`, by a person, because the check spends money. Naming a disabled candidate with `--id` probes it anyway.

Every result is kept in `health.json` with its time, tier, model, latency, exit code, error class, and a short detail code. Model output is never stored there. v0.2.0 also keeps one [usage reading](#usage-readings) per candidate when a probe carries one.

A failed probe also saves its raw output to `probe-failures/<candidate>/` in the state directory. Captures are owner-only, capped at 64 KB, and only the newest five per candidate are kept. In v0.2.0 the cap keeps the end of the output, where a stream's result or error event is, instead of the beginning. With the `stream-json` Claude probe a capture holds the event stream instead of a single result object, without the CLI's `system`/`init` message: that message describes the local installation and is omitted whole, so its contents were not inspected. They exist so an error shape looptender does not yet recognise, such as a provider's usage-limit event, can be mapped into a structured class later. looptender never reads them to make a decision. A candidate is healthy while its last probe passed within `probe.ttl`.

## Usage readings

v0.2.0 records how much of an account's quota a provider says is used, when a probe that already runs happens to carry that information. It is a display value only. No supervision action is decided from it: health, redundancy, handoff and switch-back behave exactly as before, and a candidate shown at 100% that passes its probe is still healthy. In U4 (in v0.4.0, fixture-tested), the pure [timing preview](configuration.md#timing) reads these values for status only, labelled `(not acted on yet)`; it changes no route. Switching at a threshold (`switch_at`, v0.3.0) is described [below](#proactive-quota-switch-switch_at).

| Probe kind | Source | When a reading is recorded |
| --- | --- | --- |
| `claude` | `rate_limit_event` messages in the probe's own `stream-json` output | Whenever the probe's output contains the event with usable windows |
| `codex` | The app-server's `account/rateLimits/read` reply | After a successful probe, and after a probe fails without a recognized code. Successful-probe collection is fixture-tested. The read makes no model call. |
| `command`, and every other provider including Grok Build | none | Never; shown as unavailable |

No extra model call is added for usage collection. Codex adds a structured status read through its app-server after a successful probe; that read may communicate with the provider. Usage collection reads no stored login and makes no request of its own to a provider usage endpoint: the Codex CLI handles its own authentication and status request. Claude takes usage from the existing probe output, with no extra status read. To get the event, the Claude probe now asks for `--output-format stream-json --verbose` instead of `json`; it is still one request, judged from the same final result object. That equivalence is checked with fixtures and one live probe on one CLI version (see the end of this section); a CLI that rejects those flags would fail its probe.

The Claude event is not a documented contract. Its shape was observed by the project coordinator on Claude Code 2.1.318 with live one-turn probes on two models, where each window under `rate_limit_info.unifiedWindows` carried a `utilization` between 0 and 1, a `resetsAt` time and a `status`. Parsing is deliberately narrow:

- No event, another shape, or a window without a numeric `utilization` between 0 and 1 gives no reading for that window. It is never an error and never changes the probe result.
- Only `utilization` is required. A `resetsAt` or `status` that is missing, of another type or implausible is left out and the window is kept, shown without that field.
- Window names are opaque keys. looptender does not assume which windows exist or what they mean.
- When a probe emits several events, later ones override earlier ones per window.
- Names and status values must be short identifiers (letters, digits, `_`, `-`, `.`, at most 64 characters); anything else is dropped. At most eight windows are kept.

The Codex lookup shares the probe timeout and is capped at 20 seconds. A failed or timed-out usage lookup does not change a successful probe's health or error classification. It records no new reading: usage stays unavailable if none was recorded, or keeps the earlier reading and its original age and reset-based stale state. A blocked snapshot after a successful probe is display-only; only an unknown failed probe can be classified from it.

The latest reading per candidate is stored in `health.json` under `usage`, and earlier ones in its [history](#reading-history-and-projection): the observation time, the source, an account identity, and for each window its key, used fraction, optional reset time and optional status. No raw output is stored there. A later probe without a reading leaves the earlier one in place, so a reading can be older than the last probe; its own time is always shown. Health files written before this field existed, and stored values that are not a valid reading, load as unavailable.

A reading belongs to the account it was read from. The identity is a hash of the candidate's provider, quota group, probe kind, probe executable and probe environment; no path or value is stored. When a candidate ID is pointed at another account, the stored reading stops being shown at once and is dropped by the next probe. Renaming a candidate, or changing its model or target thread, keeps it.

A reading also goes out of date. A window whose reset time has passed is shown as `stale` with that time and no percentage, since the recorded figure describes a window that has since reset. When every window is stale, the reading's state is `stale`. A window with no reset time cannot be judged this way and stays as recorded until a newer reading replaces it, so check its age.

`keepgoing fallbacks list` prints a `usage <id>:` line per candidate. `keepgoing status` prints a `usage:` line for the primary and each candidate when fallbacks are configured, and none otherwise, because only probed targets can have a reading. Both show each window's percentage (rounded down, so only a full window shows 100%), reset time and status, then the reading's age and source, or `unavailable`. Their JSON carries `usage` with `state` (`available`, `stale` or `unavailable`), `observedAt`, `ageSeconds`, `source` and `windows`, each window with a `stale` flag.

What a reading does not tell you:

- `unavailable` and `stale` mean there is no current figure. They do not mean usage is low.
- A reading describes the login the probe ran with. For a BB candidate that is the account BB uses only when they share the login, as with probe health.
- It is as fresh as the probe that carried it. Nothing refreshes it between probes, and BB does not expose the event for turns it runs.
- The primary is probed only for switch-back, so it usually shows unavailable.
- Headless Claude turns still use `json` output and record no reading.

Verification uses fictional fixtures only: malformed, partial, multi-event and absent events, out-of-range values, older health files, repointed candidates, passed reset times, and CLI output. Live evidence is one live manual probe by the project coordinator, with a binary built from this source, of one headless Claude candidate on Claude Code 2.1.318 and macOS arm64: `fallbacks check --id` exited 0, the candidate was recorded healthy with its credential expiry, one `seven_day` window was recorded and shown by `fallbacks list` and `status`, and no failure capture was written. Scheduled and exact tiers, a failing probe, Codex readings, other CLI versions and Windows have not been exercised live.

### Reading history and projection

v0.2.0 also keeps every reading a candidate's probes carried, so that the use of a window can be projected to its reset. Like the latest reading, this is a display value only. No supervision action is decided from it, and storing the history adds no probe or provider call. The U4 timing preview (v0.4.0) reads it for status only; nothing applies that decision. It is part of the planned [usage-aware timing](roadmap.md#usage-aware-timing-planned) (U1 and U2).

**History.** `health.json` keeps `usageHistory` per candidate: the account identity, and for each window instance the readings taken during it, each a time and a used fraction. A window instance is a window key with its reported reset time. A reset time that moves by more than five minutes starts a new instance, and a window reported without a reset time has no instance and is not kept.

- **Bounds.** The newest 24 readings per window are kept (four days at a probe every four hours, twelve at one every twelve), across at most eight windows. That is at most about 26 KB of `health.json` per candidate, measured with long window keys at both bounds. A seven-day window probed every 12 hours stays under 2 KB.
- **Resets and accounts.** A window is dropped once its reset time has passed. The whole history is dropped when the candidate is probed as another account, as the latest reading is.
- **The clock.** The same reading recorded twice adds nothing. Readings stamped later than a new reading are dropped when it is added: only a clock that was ahead and has been set back leaves them, and the current clock wins, so new readings are never refused because of them. A reading that reports a window whose reset is at or before the reading's own time suggests this machine's clock is ahead. That window is not recorded, and nothing is dropped for that reading, so a clock far ahead cannot wipe the history.
- **Stored records.** A stored history that is not a plain record of readings loads as absent and leaves health unchanged.

**Projection.** For each window of the latest reading, looptender fits a rate through the recorded readings of the same instance and extends it from the newest reading to the reset. The rate is the least squares slope through every reading used, not just the first and last, so an early jump or a single rounding step does not decide it alone. The rate covers all use of the account over the readings' span, by any loop or by the person. The result says one of:

- **Used up since a time:** the newest reading is at 100%, dated at the first of the latest run of readings at 100%, or at the latest reading when no history of the window is recorded. No rate is needed for this.
- **A share at reset,** for example `seven_day 60% at reset (3 readings over 12h 0m)`. Shares are rounded down and shown up to 100%.
- **Runs out before the reset,** for example `seven_day runs out about 24h 0m before it resets, at 2030-01-10 12:00Z (3 readings over 12h 0m)`, or `projected to have run out at …` when that time has already passed. This is said only when it holds for every rate the readings allow if each was off by one percentage point, since some providers report whole percents.
- **May run out, within rounding:** the fitted rate reaches 100% before the reset, but a rate within the readings' rounding does not.

A projection is made only when the readings allow it. Otherwise the line says why:

| Reason code | Words shown |
| --- | --- |
| `no_reset_time` | no reset time was reported |
| `no_history` | no earlier reading of this window is recorded |
| `window_reset` | the window has reset |
| `too_few_readings` | N of the 3 readings needed in this window |
| `newest_too_old` | the newest reading is older than the fallbacks' `probe.ttl` |
| `span_too_short` | the readings cover less than 6 hours |
| `too_early` | too early to project: the readings' span, for a window that resets in more than four times that span |
| `used_went_down` | a reading is lower than an earlier one |

Readings stamped after the current time are ignored and counted in the line, not treated as a reason.

**Where readings come from.** Today readings come only from probes on every route. BB does not pass the provider's rate-limit events through, and headless turns do not record them yet ([Q3](roadmap.md#quota-monitoring-planned)). A route's line therefore ends `Readings for this route come only from its probes.` whenever one of its windows cannot be projected. When Q3 adds readings from turns, this narrows per adapter; for loops on BB threads it stays so.

Where it is shown: after each `usage` line that has windows, `fallbacks list` prints `projected <id>:` and `status` prints `projected:`. In JSON each window carries `projection` with:
- `state` (`projected` or `unavailable`) and `reason`;
- `usedAtReset`, a fraction that may exceed 1;
- `usedUpSince`, `runsOutAt` and `withinRounding`;
- `readings`, `ignoredLaterReadings`, `spanSeconds` and `resetsInSeconds`;
- the rules used: `minReadings`, `minSpanSeconds`, `maxAgeSeconds`, `maxAheadSpans` and `rounding`.

Each `usage` object has `readingsFromProbesOnly`, true on every route today. The note about probes is not added for a window that has reset, which needs no readings. The [panel](dock.md#what-the-page-shows) shows the same words under each window of a route card.

How much a projection can say depends on how often the account is probed:
- It needs three readings over at least six hours in one window instance, and readings covering at least a quarter of the time left to the reset.
- A seven-day window probed every 12 hours gets about 14 readings a week. A projection from the start of the week needs over a day of them.
- A five-hour window cannot be projected from probes four or more hours apart.
- A loop's own first route is probed only for switch-back, and routes in the active route's group are not probed on schedule, so the allowance a loop is on has no projection unless [`loop.timing`](configuration.md#timing) is on: it probes the first route every 12 hours by default, which gives a seven-day window about 14 readings a week.

Verification uses fictional fixtures only:
- table tests of adding readings, instances, resets, bounds, identity changes, a clock set back or far ahead, and stored records that are not valid;
- table tests of every projection outcome, including one pair 75% to 77% six hours apart, a jump in the first hour followed by 23 flat hours, use already at 100%, and a run-out time already past;
- health records saved and loaded;
- the real `fallbacks check`, `fallbacks list` and `status` commands against fake probes and recorded histories.

Nothing here has been checked against a live provider.

## Preview manual probes

Implemented on `main`; v0.1.1 does not include the preview. Inspect the plan before choosing to run paid probes:

```sh
keepgoing fallbacks check -c /private/example-loop/keepgoing.yaml --dry-run
keepgoing fallbacks check -c /private/example-loop/keepgoing.yaml --id candidate-a --exact --dry-run --json
```

Dry runs read configuration only: no provider command, lock, health update, or runtime-state write occurs. They work with paused, stopped, or completed loops and do not change those holds. Exit 0 means a plan was printed, not that any account or model is healthy. Unknown candidate IDs and positional arguments fail before any probe runs; use `--id` to select one candidate. Without `--id`, disabled candidates are omitted; an explicit ID includes a disabled candidate.

The plan shows the selected candidates, providers, quota groups, probe kinds, effective models, timeouts, invocation count, and configured scheduled daily cap. The cap is explicitly **not applicable** to manual checks, including `--exact`. An empty model means the provider default is unresolved. Monetary cost and provider request count are unknown; custom commands may also have arbitrary side effects. Commands, environment values, task text, executable paths, and BB thread IDs are withheld.

With `--json`, stdout contains a versioned `probe_plan` object with `schemaVersion: 1`. `estimatedCostUSD` is `null` and `costStatus` is `unknown`, except when no candidates are selected (`0` and `no_probes`). `scheduledCapApplies` is always false for this command. `invocationCount` counts selected probe invocations, not provider requests, tokens, or successful checks.

Remove `--dry-run` to execute. Each executed check also leaves one record in the [event log](diagnostics.md#navigating-events), with hashed candidate aliases and pass/fail only; `timeline --kind probe` lists it. The command prints the plan to stderr before probing, while stdout retains its existing health-result format. `--json` also formats that stderr plan as JSON. Execution proceeds without an interactive confirmation; failure to write the plan aborts it. The plan is not a reservation or a health check. Doctor never invokes these probes automatically. Offline fixtures verify selection, privacy, unchanged holds, and plan-before-execution ordering using a fake command; no paid model calls were used to test this feature.

## Defaults

| Field | Default |
| --- | --- |
| `redundancy.min_healthy` | 1 |
| `redundancy.span` | `provider` |
| `probe.every` | `4h` |
| `probe.ttl` | `6h`, and it must be at least `every` |
| `probe.daily_cap` | 6 |
| `probe.timeout` | `90s` |

Scheduled probes run one after another inside the tick. Through v0.1.5 a long list of slow probes makes that tick long; in v0.2.0 each starts only when its whole timeout fits the [check time budget](operations.md#check-time-budget), and one that does not fit is skipped and stays due. The daemon still notices a stop or pause written during the tick and acts on it right after.

## Redundancy

```yaml
redundancy:
  min_healthy: 2
  span: provider
```

A handoff is allowed only when the healthy, eligible candidates cover at least `min_healthy` distinct values of `span`:

- `provider`: two Claude Code accounts count as one. This is the default, because outages and policy changes are usually per provider.
- `group`: each account or quota pool counts.
- `none`: each candidate counts.

Below the minimum, looptender warns, refuses handoffs, reports `degraded` once, and keeps supervising the current agent under the ordinary error rules. It reports `recovered` when the rule is met again.

A candidate is healthy while its last probe passed within `probe.ttl`. That holds whether or not its next scheduled probe is due: a due probe is a refresh, not a precondition. So when a handoff is due and the rule is met on results inside their ttl, looptender probes the handoff's target exactly and hands off without first refreshing the others (v0.2.0; before, the due scheduled probes ran first, and a candidate found down by one could turn the handoff into a refusal). The candidate that receives the loop is always confirmed by an exact probe in the same check; the others count toward the rule on evidence up to `probe.ttl` old. Shorten `probe.ttl` if that is too old for you.

## Multiple subscriptions

For three Claude subscriptions, use one headless target per account, with a distinct `group` and `claude.env.CLAUDE_CONFIG_DIR`. Claude Code documents [separate configuration directories for multiple logins](https://code.claude.com/docs/en/authentication#log-in-with-multiple-accounts). Sign in to each directory yourself before enabling the loop; looptender selects an existing login and never creates accounts or copies credentials.

Copy [looptender.multi-account.yaml](../examples/looptender.multi-account.yaml) and [fallbacks.multi-account.yaml](../examples/fallbacks.multi-account.yaml), replacing the fictional absolute paths. The primary uses account A:

```yaml
loop:
  adapter: claude
  group: claude-account-a
  claude:
    workdir: /fictional/src/example-app
    model: sonnet
    env:
      CLAUDE_CONFIG_DIR: /fictional/accounts/claude-a
  fallbacks: fallbacks.multi-account.yaml
  switch_back: {enabled: true}
```

The fallback file lists B and C in order, each with its own group and directory. It sets `redundancy: {min_healthy: 1, span: group}`, so one healthy alternative account is enough. With `min_healthy: 2`, both other accounts must be healthy before the first handoff. Accounts sharing a quota must share a group, even if their config directories differ.

When A is limited, looptender probes B with B's environment and target model, then starts B's turn with that same environment. C is next if B cannot take over. A later limit on B can hand off to a healthy C. With switch-back enabled, the loop can return to A after the reset and a passing probe using A's environment. Each target retains its own session; a handoff sends the brief to the target rather than copying the previous account's session.

Leave account selection in `claude.env` or `codex.env` so turns and probes agree. An explicit `probe.env` override wins for probes only; pointing it at another account would no longer verify the account that runs the work. Environment entries override matching inherited variables, but other inherited authentication settings remain in effect. Verify each CLI's active login with the intended environment before enabling the loop. Keep credentials out of committed YAML and use the CLI's login storage.

The same pattern works for Codex with `adapter: codex`, a `codex` block, and a separate absolute `CODEX_HOME` per account. The Codex [authentication storage](https://github.com/openai/codex/blob/main/codex-rs/login/src/auth/storage.rs) uses that home for credentials. Its turns, probes, and structured rate-limit checks all receive the selected environment.

BB candidates still use the account selected by BB. Setting `probe.env` only changes the local probe; it cannot switch a BB thread's account.

## Handoff

A handoff happens only when all of these hold:

1. The active target is in error, with a class listed in `errors.failover_on`. The default is `rate_limit` only. A `restricted` or `refused` error, which is a provider denying permission or a model or provider declining the turn, can never be listed and never causes a handoff: a restricted turn holds for a person, and a refused turn is continued in the same session until a long streak asks a person. A switch-back probe of the primary that comes back with either stops switch-back until a person acts.
2. The provider did not report a reset within `errors.wait_if_reset_within`. When a limit's reset has passed and nothing was sent since, the loop first tries the route it waited for again, once. It hands off only if that turn fails again (unreleased; offline fixtures only).
3. The redundancy rule is met.
4. A candidate passes its exact probe in the same tick.

The candidate then receives a brief and becomes the active target. If `loop.handoff_file` exists, its text is sent as is. Otherwise looptender generates a brief that names the loop, what happened, and the repositories. The brief asks the agent to honor stop and pause first, inspect current state, and recover work without duplicating it. The goal from the loop's prompt follows. In v0.2.0, when the conversation being left had lanes still working, either brief also carries one fixed sentence with their number, saying they are not supervised or moved; see [BB lane awareness](operations.md#bb-child-awareness).

In v0.2.0, a candidate that passes its exact probe but then rejects the takeover (its adapter cannot be built, its model cannot be applied, or the brief send fails) is skipped for `errors.backoff`, and for the rest of the error episode after `errors.max_reprompts` rejections. Other candidates keep their own counts. See [rejected takeover briefs](operations.md#rejected-takeover-briefs).

### What counts as a usage limit

Unreleased; offline fixtures only. A limit is read only from structured fields: a known limit code, the agent's own rate-limit category, a blocked limit window, or HTTP 429. Some providers also send 429 for a spent budget, so a 429 beside a code looptender does not know counts only with one of the other signs. Without one the error is `unknown`: it gets one re-prompt after the ordinary back-off, then [Looptender asks a person](operations.md#an-error-looptender-does-not-know), and it never moves to another route by itself. A 429 with no code, or with one that says nothing about its cause (`unknown`, `api_error`, `server_error`, or Codex's codes for a failed connection and too many failed attempts), still counts. For Claude Code in a BB thread the `rate-limit` category is not always a second sign: when Claude Code names no error, BB takes that category from the 429 itself. So a spent budget reported that way still counts as a limit.

### The list, from top to bottom

Unreleased; offline fixtures only. The first route and the fallbacks, in the order written, are one list of any length. Several steps may run models of one provider, on one login, before a step on another provider. At a usage limit the loop goes to the first step that passes its exact check. The name of the limit does not matter:

- A limit on one model leaves the other models of that login usable, so the next one passes its check.
- A limit on the whole login makes the check of every step on that login fail, so the loop goes past them.

**Steps on one login need groups of their own.** Steps that share a `group` are never moved between, because the group says they draw on one limit. Give each model its own group when it may have its own limit. `doctor` (`routes.shared_limit`), `validate` and `status` (`shared limit:`, `sharedLimit` in its JSON) name steps that run different models in one group.

**Steps that failed a check are checked again.** When a loop is at a limit and no step is confirmed, a step whose last check failed is checked again after `switch_back.retry_every` (30 minutes), doubling up to `switch_back.retry_max` (4 hours), or once the reset it reported has passed. A step whose check was refused or restricted is not checked again this way. Metered steps get no check, as before.

**The first route is a step too.** When a later step reaches a limit, the loop also checks its first route, no sooner than `retry_every` after it left it, with the same spacing and within `max_probes_per_day`. This is part of handoff on a limit, so it works with `switch_back` off; `switch_back` decides only whether a loop that is *not* at a limit goes back up. The first route is tried only when its own check passes, and never while the reset it reported is still ahead.

**A step left at a limit rests.** A check is one short question, so it can pass while the next real turn still ends at a limit. The loop therefore does not go back to a step it left at a limit for `retry_every`, whatever the check says. The rest doubles each time that step is left again within 24 hours, up to `retry_max`, and ends early when the reset it reported passes. Going back to the first route does not end it. It applies to every automatic move: at a limit, for another error, at `switch_at` or the personal reserve, and the ordinary switch-back. A person's own move is not held back by it. Resume ends every rest, and so does a change of that route's adapter, provider, account or model. Moves planned by the [usage-timing rules](configuration.md#timing) follow it too: they do not move to a resting step (`step_resting`), except back to the first route. The rest belongs to the step whose turn hit the limit, also when timing had placed the loop there.

**When no step can take over yet.** If a step is at a limit or resting, the loop waits and checks it again later. When the limit reported no reset, the current step still gets its ordinary re-prompts first, and is then tried again on the same spacing as a resting step, because nothing else would show that its own limit has lifted. One `limit_wait` report goes out after `errors.report_wait_after` ([a long limit wait](operations.md#a-long-limit-wait-with-no-way-out)). The first route counts as coming back when its last check passed or hit a limit, when it was not checked since the loop left it, when it rests, or when its known reset is ahead. While the computer is overloaded no step is checked or tried, and the loop keeps waiting. If a try ends in another error, such as an overloaded provider or a lost connection, that error gets its own `errors.max_reprompts`; a sign-in error still holds at once. At a limit, the loop is held for a person only when no step would come back by itself: for example when the others are switched off, refused, or failing for another reason. A step at the cap on new conversations does not stop the other steps from being checked, and does not hold the loop while another step may come back.

**A limit reading of the model you left.** BB keeps the last limit it was told about after the model changes in one conversation. Looptender ignores that reading for the new model, for the loop and for its lanes, unless it is a limit on every model of the login or on the family the new model belongs to. When several limits were reached at once and one covers every model, that one counts. A limit whose window BB does not name is ignored for the new model, so that model gets one try. Only the weekly Opus and Sonnet windows are matched to a model family; a window of any other family is treated like one without a name.

**What each check can see:**

| Check | Tells a limit on one model from a limit on the login? | What the loop does |
|---|---|---|
| `claude`, `codex` | Yes: it asks that model for a one-word answer | Goes to the first step that answers |
| `antigravity` | By model family, from `/usage`; it cannot tell two models of one family apart | Passes over a family that is spent |
| `grok` | No: it makes no model request | Tries the step. If its turn also ends at a limit, the loop moves on and that step rests |
| `acp` | Only what the agent reports as its quota | As for `grok` when it reports none |
| `command` or an agent you defined | Whatever that command reports | As for `grok` |

**Headless steps.** Each headless step keeps a session of its own. Going to another model starts a fresh session with a brief, also on the same login, and going back up resumes that step's earlier session. On a BB thread with `switch_in_place` the conversation stays the same.

## Switch in place on the same thread

**Since v0.5.0; offline fixtures with a fake `bb` only, nothing live.** BB 0.38.0 and later can change a thread's model and reasoning level in place: `bb thread update <id> --model <m> --reasoning-level <l>` is sticky and applies from the thread's next turn, within the thread's own provider, and `bb thread show <id> --json` reports what the next turn will use under `executionOptions`. A BB loop therefore has two ways to move to another route BB can run:

- **a new thread** (`bb.new_thread`), for a route on another provider; see [hand off to a new conversation](#hand-off-to-a-new-conversation);
- **a switch in place** (`bb.switch_in_place`), for a route on the same provider with another model or reasoning level, in the same conversation with the same history.

```yaml
loop:
  bb: {thread: thr_example123, model: example-large-model, reasoning: high}
  provider: claude-code
candidates:
  - id: smaller-model
    adapter: bb
    provider: claude-code
    group: example-small-model-limit
    bb: {thread: thr_example123, switch_in_place: true, model: example-small-model, reasoning: low}
    probe: {model: example-small-model}
```

**What a candidate must say.** `switch_in_place` is opt-in per candidate. It needs `bb.thread` to be the loop's own thread (`loop.bb.thread`), and `bb.model` or `bb.reasoning`. Its `provider`, when set, must be the loop's. It cannot be combined with `new_thread`, and `loop.bb.switch_in_place` is refused. Every other route on the same thread (the primary, or another fallback naming that thread) must set `bb.model` when the candidate does, and `bb.reasoning` when the candidate does, so that moving back can set the thread back. A candidate that sets only `bb.model` expects the reasoning level to stay as it is, and one that sets only `bb.reasoning` expects the model to stay; if BB changes the other one too, the switch is not confirmed. Set both when a model change should also change the reasoning level. A configuration that breaks one of these is refused when it loads.

**When it happens.** The same rules as any [handoff](#handoff) and [switch-back](#switching-back): only a structured limit signal, a quota threshold or a personal reserve moves the loop. A refusal, a policy block, an account restriction or an `unknown` error never does, and stop and pause win over everything. The candidate passes its exact probe first. Once any candidate on the loop's thread opts in, every move onto that thread is a switch in place, wherever the loop comes from: the handoff to the opted-in candidate or to another fallback on that thread, from the primary or from a fallback on another thread, and the switch-back to the primary from any fallback.

**What the switch does.** looptender reads the thread with `bb thread show --json` and goes on only when all of these hold:

1. the thread is at a turn boundary: idle or ended in error, with no queued message and no running background agent;
2. BB reports the thread's provider, it is the candidate's provider when the candidate names one, and BB reports `executionOptions`;
3. the model and reasoning level differ from the candidate's. When they already match, nothing is updated.

It then runs one `bb thread update <thread> --json --model <m> --reasoning-level <l>` (only the parts the candidate sets) and reads the thread again. The switch is confirmed only when `executionOptions` now report the candidate's model and reasoning level, the provider and the permission mode are unchanged, and the thread is still at a turn boundary. The handoff brief is then sent to the thread and the candidate becomes the active target. The check's record carries `handoff.inPlace` with the outcome.

**When it does not go through.**

| Outcome (`handoff.inPlace`) | What looptender does |
|---|---|
| `not_at_turn_boundary` | Updates nothing, skips the candidate on this check and tries the next. A switch-back waits for the next check. |
| `provider_differs`, `execution_options_unreadable`, `in_place_refused` (BB refused the update and the thread is unchanged) | Updates nothing more; the candidate rejected the takeover and is skipped as a [rejected takeover brief](operations.md#rejected-takeover-briefs). |
| `in_place_unknown` (the update may or may not have taken effect: the thread could not be read again, it shows another model or reasoning level than asked, a changed model or reasoning level the candidate does not set, another provider or permission mode, or a turn started) | Sends nothing, does not try another candidate and never retries. The loop holds for a person, with the reason saying how to check the thread: if it is on the candidate's model, `looptender retarget <id>` then `looptender resume`; otherwise `looptender resume`, and the loop stays where it was. |

**What it never does.** A switch in place changes only the model and reasoning level of the thread the loop already supervises. It never changes the provider, the account or the permission mode, creates no conversation, does not count toward `loop.limits.max_new_threads`, and moves no lanes to another conversation, since the conversation is the same. Lanes keep their own model unless a step says [`lanes: same`](#move-lanes-at-a-limit-too).

**When the brief cannot be sent** after a move that leaves the loop's own thread or the thread the loop was on running the new route's model, while the loop still records the route it was on, the loop holds for a person instead of trying another route, and the hold stays on later checks until a person acts. It holds when the check switched the loop's own thread (from the primary, from a fallback on the same thread, or from a fallback on another thread), when it switched the thread the loop was on, and when the thread the loop was on was already on the new route's model. It does not hold when the check entered the loop's thread from another thread and found it already on the new route's model, since nothing changed, or when the only thread switched is a fallback's thread that is neither of those two. The reason says which happened (`switched` only when the check changed the model) and how to continue: `looptender retarget <id>` and `looptender resume` to go on with the new route, or set the thread's model back in BB and `looptender resume` to stay. This applies with or without `switch_in_place`, to every route that sets a model or reasoning level. A send whose outcome is unknown is held as a brief that [may have been delivered](operations.md#a-send-recorded-before-it-is-made), as before.

**When no candidate on the loop's thread opts in,** same-thread fallbacks behave as before: the handoff runs `bb thread update` and sends the brief without reading the thread first or afterwards; only a failed send holds, as above.

### Move lanes at a limit too

For [Looptender lanes](native-lanes.md#moving-at-a-usage-limit), put
`lanes: same` beside `adapter: claude` or `adapter: codex` on a fallback
candidate or beside `enter: headless` on a standard route. Only a step on
the same configured login and agent can resume the session.

A person can put `lanes: new-provider` on a headless Claude Code or
Codex step in a coordinator's own fallback file. This is a separate rule
for [a new session on the other provider](native-lanes.md#reviewing-a-provider-change).
It is off by default. A lane that reaches a usage limit can continue
its original task in the same worktree on that step's account. A second
limit holds the lane. A change of login alone never starts a session.

The following rules cover BB lanes.

Unreleased; offline fixtures only, never run against a real BB thread or a real limit. **Off by default.** A lane is a conversation of its own, so changing the loop's model leaves a lane that stopped at the same limit where it is. With `lanes: same` on a step, Looptender changes that lane to the step's model as well, in the lane's own conversation, and tells it once to continue:

```yaml
candidates:
  - id: same-thread-small
    adapter: bb
    provider: claude-code
    group: small-model-limit
    bb: {thread: thr_example123, switch_in_place: true, model: example-small-model, reasoning: low, lanes: same}
```

In a [route list](routes.md) it is `lanes: same` on a route with `enter: same_conversation`. `lanes: stay`, or leaving it out, changes nothing. A lane that was moved goes [back again](#lanes-go-back-again) once its limit has passed, unless the step also says `lanes_return: stay`. It is set per step, so lanes can follow to one model and not to the next. It needs `rate_limit` in `errors.failover_on`, the loop's own `bb.model`, and a `provider` named on both the loop and the step. Only the list as it is configured now allows a move: a step taken off the list, or switched off, moves no lane, also while the loop itself is still on it.

**Which model comes next.** The first later step in the same list that says `lanes: same`, runs another model in another `group`, and is ready: its last check passed, it is not resting or at a recorded limit, and it is not metered. The search starts at the model the lane's failed turn ran on, whether or not that step moves lanes itself, so a limit never moves a lane up the list. A step whose model is of the family that is blocked is skipped, also when it is listed in another `group`. A lane moves whether or not the coordinator is at a limit itself.

**What the lane keeps.** Its conversation, folders, provider, login and permission. Its effort is the lower of its own and the step's, never higher. Looptender reads the thread again after each change. If BB keeps a higher effort than asked, it tries a lower one; if none is kept, it changes the model back and sends nothing. If BB shows a lower effort than asked, that one is kept. Between a change and the reading after it, Looptender cannot tell a person's choice of effort from BB's own. A lane whose effort cannot be read is left alone.

**What the lane is told.** One fixed message, "Please continue." Nothing from the lane's messages is read. The coordinator is not woken for it: its next ordinary wake says how many lanes moved, from which model to which, and the reset. That line tells of each lane's latest move only, so a lane that moved again, or whose next move failed, before that wake is not told of twice; and it is told again if saving that it was told failed.

**When a lane is left alone.** `status` gives the reason and a count:

- The turn that failed did not fail at a usage limit. A refusal, a policy block, a restriction, a network error and an unknown error never move a lane, also when a limit from an earlier turn is still on record.
- A message is queued on it, or one that was never delivered. Looptender cancels neither. BB's own retry is different: see below.
- The whole login is at its limit, so another model on it would not help, whatever else is blocked and whichever resets later. Every lane a check looks at is read before any is moved, and a limit read later in the same check counts at once, so one lane's log can hold the others. Such a limit is kept for the later checks too, also while the lane that showed it is not looked at again yet. It ends at its reset, or `switch_back.retry_every` after it was logged when no reset was reported. It ends sooner when the coordinator, or a lane whose log is read for this, finishes a turn that started after it: the login works again, for example because a person switched it. The lane that stopped at that limit itself still waits for the reset, or for a person. **Lanes do not yet move to another provider or login.**
- Its limit resets within `errors.wait_if_reset_within`, or has reset: then it [goes on](#a-stopped-lane-goes-on) at its own model instead.
- It waits for a person, something still runs on it, or its model, the variant of it or its effort was changed after that turn. That is a person's choice.
- Its model is not on the list, or no later step is ready.
- It could not be read. It is tried again no sooner than `errors.backoff` later, also when a move was left unfinished on it, so it does not use up the turns of other lanes.
- Its provider is not the loop's, or cannot be read, or which turn failed cannot be read.
- It was already moved for this failure. One failed turn gets one message; another move needs another failed turn.
- No check saw it working since this was turned on, or another loop supervises it.

**BB's own retry.** At a limit BB often queues a retry of its own on the lane, for the time of the reset. When the only thing queued is [certainly that retry](operations.md#a-message-that-was-never-delivered), of a turn the provider had already accepted, and the limit resets later than `errors.wait_if_reset_within`, Looptender cancels it just before it changes the lane's model. It is the same check as before [a lane is replaced](#replace-blocked-child-lanes). The cancel is on record first, and the lane is changed only when BB confirmed it and the lane, read again, has nothing queued and no turn running. An unconfirmed cancel moves nothing, and a later check looks again, 3 times at most for one failed turn. If the retry was cancelled and the lane then could not be moved, `status` says so, because that lane no longer goes on by itself.

**Limits on moving.** At most `bb.children.max_per_check` lanes (default 5) are looked at in one check and `bb.children.max_per_episode` (default 20) moved in one day. Each step is tried once per lane in 24 hours, also when the lane is missing from the list for a while. A move counts once, when it starts, and stays counted when it is undone; trying the next step for the same failed turn does not count again. It counts toward `limits.max_sends`, with the same part kept back for the coordinator as for [lane recovery](operations.md#lane-recovery). `bb.children.retry_errored` is not needed, and lane recovery still never retries a lane at a limit.

**Nothing is done to a lane that changed.** Right before every change, lower effort, step back and message, after the slower reading of its log, Looptender reads the lane's thread, its open questions and the loop's controls again. It goes on only if the lane is still this coordinator's and no other loop's, the same turn is its last and failed, nothing is queued, pending or running on it, and its model, effort and permission are exactly as Looptender last read them back. Only when that reading never happened, for example after a crash, may they be either what they were or what was asked for. If anything differs, also when a person gave the lane its first model back, Looptender does nothing more to that lane: it does not put the model back over someone else's change, for that failed turn, and `status` says to look at it in BB.

**Stop and pause win.** If a person stops or pauses the loop in the middle of a move, nothing more is changed and nothing is sent, so the lane may stay on the new model, stopped; `status` names that model and says that the lane was not told to continue. When the loop may act again, the next check looks at everything again: it finishes the move if the step could still be chosen from the list as it is now (below the lane's own step, in another group, moving lanes, ready and at no limit), and otherwise gives the lane its earlier model back.

**When something goes wrong.** Each step is recorded before it is taken, with the turn that failed and the count it used. After a crash, the next check goes on from that record, once, under the same rules. If the count for it is missing, the lane is set back and told nothing. If it is not known whether the message arrived, it is never sent again for that failed turn, also when the lane is later seen working: that does not show who started it. `status` says to look at the lane in BB, and what to do there. It keeps saying so, whatever else keeps the lane where it is and also after moving lanes is switched off, until the lane is moved again, or a day after it works again or is gone. The record stays while the lane does, so the message is still never repeated.

#### Lanes go back again

Once the limit that moved a lane has passed, Looptender puts the lane back on the model and effort it had before. It changes the model only: the lane gets no message and is not woken, and uses the model from its next turn. This needs no `switch_back`. It comes with `lanes: same`; to keep lanes on a step's model, add `lanes_return: stay` to that step:

```yaml
    bb: {thread: thr_example123, switch_in_place: true, model: example-small-model, reasoning: low, lanes: same, lanes_return: stay}
```

- **When the limit has passed.** The reset that was reported is behind us, and nothing newer shows that model at a limit: no lane, no failed check of that step, not the coordinator itself and no limit on the whole login. If no reset was reported, a check that worked, or a turn the coordinator finished, on that model is needed. It must be at least `switch_back.min_after` after the move, later after each such return (as for [switching back](#switching-back)), and there are at most `switch_back.max_probes_per_day` of these returns for a lane in a day. Looptender makes no check of its own for a lane. On a loop that never checks that model again, such a lane stays where it is, and `status` says why.
- **Where to.** A lane that moved down more than once goes to the most preferred of its earlier models that is free, in one change. A step with `lanes_return: stay` ends that search.
- **Only an idle lane.** Nothing is queued, pending or running on it. A lane that works goes back after its turn. One stopped in an error is not idle, so it does not go back; only one whose last turn failed at a usage limit [goes on at its earlier model](#a-stopped-lane-goes-on).
- **Only if nobody else changed it.** Its model, effort and permission must be exactly as Looptender last read them. If one differs, Looptender leaves the lane alone from then on, and `status` says so. A later turn that fails at a limit still moves it down.
- **The effort** is the one it had before the move, or lower when BB keeps a lower one. If BB keeps a higher one and takes no lower one, the lane is set back to the model it was moved to.
- **If BB does not take the change**, for example while it restarts, it is tried 3 times. A day after the last try it may be tried 3 times more, and so on. `status` says so in the meantime. Only a lane that is left at a higher effort than it had, and cannot be changed again, is left for a person.
- **While the loop itself is in another conversation**, for example on another provider, its lanes neither move down nor go back, also when their limit passes and also when they were moved there with the loop. They go back once the loop is in its first conversation again and the lanes are under it.
- **Same rules as a move.** Each step is on record before it is taken, the lane is read again right before each change, stop and pause win, and returns share the lanes of one check with moves. A return does not count as a move of the day or toward `limits.max_sends`. There is one return for each move, so a lane cannot go back and forth without reaching a new limit. If it is at its limit again right after, it moves down once more, within the day's moves.
- **If a person stops or pauses the loop in the middle**, nothing more is changed, and `status` names the model the lane was left on. The next check that may act finishes it.
- **What it costs.** The change itself is free. The lane's next turn reads its context without the provider's cache, because a cache belongs to one model. A lane that was idle for longer than the cache lives pays for that reading on either model.
- **What the coordinator hears.** Its next ordinary wake says how many lanes went back, from which model to which. It is not woken for it.

#### A stopped lane goes on

Unreleased; offline fixtures only. A lane whose last turn failed at a usage limit does nothing until somebody tells it to. With `lanes: same`, Looptender tells it "Please continue." once for that failed turn:

- **On its earlier model, when that one is free again.** A lane that was moved and then reached a limit on the step's model is put back on the most preferred earlier model that is free, at the effort it had there or a lower one, and told to continue. "Free" means the same as for [an idle lane](#lanes-go-back-again). This comes before the next step down. `lanes_return: stay` turns it off for a step. BB's own retry is cancelled first, under the same rules as before a move.
- **On the model it is on, when that limit has reset.** It does this also when a later step is ready, moved before or not: a limit that has passed is no reason to take another model. If the lane then reaches a limit again, that is another failed turn and the rules above apply to it. The reported reset, or the failure if that is later, must be at least 2 minutes ago, nothing newer may show that model at a limit, and BB must have no retry queued: if it has one, BB goes on with the lane itself. If no reset was reported, the lane moves to the next step when one is ready; with none, a check that worked, or a turn the coordinator finished, on that model is needed, with the same waiting time and daily number as for going back. Its model, effort and permission are not touched.

**Never two messages for one failed turn.** The failed turn is on record before the message is sent, and the lane is read again right before it. If BB queued its own retry meanwhile, a person or the coordinator started the lane again, something was asked of it, or its model, effort or permission changed, nothing is sent. If it is not known whether the message arrived, it is not sent again, and `status` says to look at the lane. A message that BB certainly did not take is tried 3 times.

Everything else is as for a move: it counts toward the lanes of one check, the moves of the day and `limits.max_sends`, a stop or pause wins, and a refusal, a policy block, a restriction or an unknown error never causes it. While the loop itself is in another conversation, for example on another provider, its lanes are not told to go on.

### Open owner decisions

1. **Verified switching for every same-thread route.** Same-thread fallbacks on a loop where no candidate opts in, and routes with `enter: same_conversation` in a route list, still switch unverified. Should they all switch the verified way, which would also need the loop's own `bb.model` and `bb.reasoning` set, or should the flag stay opt-in?
2. **Setting it up.** The flag is set in the fallbacks file only. Should `fallbacks add`, the route list (`enter: same_conversation`) and the panel offer it?
3. **Confirming from the next turn.** BB's `executionOptions` say what the next turn will use. A second check could compare the model of the next turn's request in the thread's event log and hold on a mismatch. It was drafted and left out of this change.
4. **Choosing between the two ways.** Today the candidate names its way. Should a route on the loop's provider prefer a switch in place and a route on another provider a new thread, without a per-candidate setting?

## Hand off to a new conversation

**Setting one up.** For a BB loop, `init` offers this fallback when BB reports another usable provider, and `fallbacks arm` adds it to an existing loop; both turn handoff on. See [a takeover for a BB loop](setup.md#a-takeover-for-a-bb-loop).

Released in v0.2.0. On 2027-01-01 a [new Codex thread took over](live-account-journey.md#bb-handoff-to-codex-2027-01-01) at a Claude Code weekly limit. The return after reset and a handoff into an existing Codex thread remain unverified.

A BB fallback normally names a thread that already exists, and a BB thread cannot change provider. So moving from, say, a Codex primary to Claude inside BB needed a thread someone had created beforehand. A candidate can now say "start a new thread on this provider and model" instead:

```yaml
candidates:
  - id: claude-new-conversation
    adapter: bb
    provider: claude-code            # required: the new thread's BB provider
    group: claude-example-account
    bb: {new_thread: true, model: example-model, reasoning: high, permission_mode: accept-edits}
    probe: {model: example-probe-model}
```

This is the only case in which looptender creates a conversation. It is opt-in per candidate; a configuration without `new_thread` behaves exactly as before, and looptender never asks BB to create or list a thread for it.

**What happens at the handoff.** The candidate is probed like any other. After its exact probe passes, looptender runs one `bb thread spawn` with:

- the project and environment of the conversation being continued, read with `bb thread show` (or `bb.project` and `bb.environment` when you set them; they are required when the loop is leaving a target that is not a BB thread);
- the candidate's `provider`, `model` and `reasoning`;
- an explicit `--permission-mode` (see below), so the new thread never takes a project default;
- the loop's shown name, a coordinator's with the provider the loop moves to, then ` · continued <token>`, for example `Example Notes · Coordinator (Claude Code) · continued 0a1b2c3d` (through v0.6.0: `keepgoing: <loop ID> (continued, <token>)`, after the source title when there was one). See [successor thread titles](operations.md#bb-successor-thread-titles);
- the handoff brief as the first prompt, on stdin, followed by the line `Continue from @thread:<id>.` naming the earlier conversation, and a fixed paragraph on loop ownership (see below).

The new thread then becomes the active target and is supervised like any other. Each handoff to such a candidate creates a fresh thread; an earlier one is left where it is.

**The conversation that was left** is not stopped, archived, re-parented or sent anything by keepgoing. It stays as it was; only its direct children are moved (see [child threads](#child-threads-follow-the-handoff)). Two things follow from that:

- BB may itself retry that conversation later, for example when its provider limit resets. looptender does not prevent this and no longer observes that thread, so two conversations can then be active on the task.
- The new thread works in the **same environment and checkout** as the one it continues. Nothing isolates the two.

**Permission mode.** `bb.permission_mode` is `accept-edits` (the default), `auto` or `full`, and is always passed to `bb thread spawn`. With `accept-edits` the new thread asks before anything but file edits, so an unattended loop may stop on a permission question until a person answers; that is the conservative choice. `auto` lets BB decide, and `full` acts without asking. `fallbacks add` asks for it (`--permission-mode`, accepted only with `--new-thread`) and shows it in the preview.

**Exactly one thread per handoff, and every attempt counts.** Before `bb thread spawn` runs, looptender saves its intent to `state.json`, including the title with its random token, and counts the attempt against the cap in the same write. Then:

- If bb returns the new thread, it is recorded and the move completes.
- If the `bb` CLI reports rejecting the invocation itself (its `unknown_command`, `unknown_option`, `missing_required`, `unexpected_argument`, `invalid_value` or `missing_command` codes) **and** ended on its own **and** no thread with the title is listed, nothing was created. This is the only outcome treated that way: the attempt is uncounted, it counts as a [rejected takeover brief](operations.md#rejected-takeover-briefs) for that candidate under the same per-fallback cap and spacing, and the next candidate is tried in the same check. The code alone is not trusted: the thread is looked up first, and a command that was killed or timed out is never a refusal, whatever it printed.
- After **any** failure (bb was killed or timed out, printed nothing usable, reported an error from BB or the provider, or reported a refusal), looptender looks for a thread with that exact title in that project and environment straight away. Exactly one match is the thread, whatever bb went on to report, and the handoff completes.
- If it is not found and bb did not report such a refusal, that proves nothing: the thread may have been renamed, archived or not listed yet. The attempt **stays counted**, the loop is **held for a person** with an `await_user` report naming the title, the spawn is not retried, and the loop is handed to no other fallback, because a second conversation could be started on the same task. The same applies when BB cannot be asked or more than one thread has the title, and when the supervisor stopped between asking bb and recording the answer (the next check does the lookup).
- If the `bb` CLI could not be started at all (missing or not executable), the hold says so and that most likely nothing was created. It is still held and counted, because nothing confirmed it.
- `resume` looks again: found, the handoff completes; otherwise the loop is held again.
- **A stop reaches it while it is unsettled.** Stop wins, and a thread whose creation is not yet recorded may be running the task. So the check that carries out a stop, and only that check, looks the thread up by its title (read-only, with the same 20 seconds) and stops every thread listed under it, as it stops each conversation a brief may have reached. The title's random token was written by this handoff alone, so each match may have the task, and a second stop is harmless. Each stop is recorded before it is made. Nothing is settled under the stop: the thread is not put on record, the target, owner and children stay where they are, and the pending creation stays until a check after `resume` settles it as above. When none is listed, nothing is guessed at: the tick output says to stop it by hand. When BB cannot be asked, the check fails and the next one looks again. A pause, await-user or disabled hold stops no conversation, so it asks BB nothing, as before.
- **The same for a successor lane.** A [successor lane](#replace-blocked-child-lanes) whose creation was asked of bb and not recorded may be running a blocked lane's work: the stop looks it up by its title in the lane's project and environment and stops what is listed, settling nothing, by the same rules. One never asked of bb cannot exist and is not looked for. A successor a person's [`transfer replace-children`](transfer.md#replace-blocked-child-lanes) started has the loop's own thread as its parent, so the loop's own BB agent and `bb` CLI are used to find and stop it.
- `retarget` settles it by hand. It looks for the thread first. Found, the thread is put on record for its candidate. In every other case (not listed, BB cannot be asked, more than one match) `retarget` refuses and changes nothing, unless you add `--discard-pending-thread`.

  **Before you discard, find the thread in BB and stop or archive it.** Not being listed under its title proves nothing: it may have been renamed or archived. Once discarded, looptender no longer knows about it. The loop can then hand off to another fallback, and after an hour create another thread, so an orphan you left running means two live conversations on the same task. The discarded attempt stays counted against the cap.

  ```sh
  keepgoing retarget primary --discard-pending-thread -c /private/example-loop/keepgoing.yaml
  ```

  This is also the way out when BB can never settle it (two threads with the title, or BB permanently unreachable); no file needs editing.

**Cap and spacing.** A loop attempts at most `loop.limits.max_new_threads` thread creations (default 3, never more than 10) over the life of its state directory, counting every attempt not proven refused, and never two less than **one hour** apart. So a loop creates at most 10 threads over its whole life, which is also the most it can create in one day, and never more than one in an hour. At the cap a new-thread candidate is skipped without a probe; if another fallback can take the loop it does, and if none can the loop is held for a person, unless another step of the list [may come back by itself](#the-list-from-top-to-bottom). Raise the cap and `resume` to continue; `resume` alone holds again. Inside the hour the candidate is skipped the same way (`new_thread_spacing`) but no hold is raised for spacing alone: the ordinary error rules apply.

A [person's move](design/person-move.md) from Studio to such a candidate is counted apart from `max_new_threads`, which stays the cap on threads the loop starts by itself. It has a per-loop cap of its own, `loop.limits.max_person_threads` (default 3, at most 10), which only a person renews with **Renew person moves…** in Studio. It keeps the hour between creations, shared with automatic ones, and the unknown-outcome hold below, and the check acts only on a move a person's Studio session issued. `status` shows how many threads a person's moves started and the cap (`byPersonMove` and `personMax` in JSON); the count is kept in `person-threads.json` in the state directory, apart from `state.json`, so the state format is unchanged. If that file cannot be read, moves that would start a thread are refused and `status` says so (`personCountUnreadable`) until a person renews it.

**Bounds and holds.** The creation is one send against `max_sends`. Stop, pause, disabled, awaiting-user and completed win: a held loop asks BB nothing, creates nothing, and does not settle a pending creation until it is resumed. A dry run previews the handoff as `wouldCreateThread` and creates nothing. Reading the place (10s), the spawn (30s) and the lookup (20s) together take the 60 seconds a check reserves for a model switch and send, and the lookup at the start of a later check comes out of the observation's 90 seconds, so the [check time limit](operations.md#check-time-budget) is unchanged.

**Switch-back** works as for any fallback: the loop returns to its primary thread when that is configured and the primary passes its probe. The created thread is left as it was.

**Ownership.** When the loop's owner is the conversation being left, ownership follows the handoff: the created thread becomes the owner. This is what makes an unattended takeover complete. Before, the successor was told it did not own the loop, and a person had to run `enable --take-over` from it (or start a new loop) before it could steer the work. Ownership does not move when the loop is owned by another thread (a coordinator's loop supervising a lane keeps the coordinator as owner) or has no owner. Manual `retarget` never moves ownership; `enable --take-over` and `transfer apply` remain the explicit ways.

- **What is recorded.** The move is saved to `state.json` with the rest of the check (`pendingOwnerMove`), then `control.json` is changed under its lock and the pending move is cleared. The new ownership has the next generation, `previous` names the thread left with status `supervisor_handoff`, and `followed` records the run of supervisor-made moves: the generation it started from and the threads that lost ownership in it (at most 16). History records the change as control operation `supervisor_handoff`, without thread IDs.
- **The running daemon** compares its claim with the current one before and after each check. When every move since it started was made by the supervisor (its generation is within the current run), it adopts the new owner and keeps going instead of exiting. Any explicit claim writes ownership without `followed`, which ends the run (that includes `enable --take-over` or `daemon --take-over` run by the current owner itself), so a daemon still exits after `enable --take-over` or `transfer apply` exactly as before.
- **Scheduled checks.** Installed services run with an empty `BB_THREAD_ID` and are unaffected. A check, wake poll or daemon start that carries the `BB_THREAD_ID` of a thread that lost ownership in the current run still runs: it supervises and controls nothing.
- **The thread that was left.** Its control commands (`enable`, `resume`, goals, routes, retarget and the rest) are refused, with a message saying ownership moved to the new thread with the supervisor's handoff and when. `pause`, `stop`, `await-user` and `complete` stay open to it, as to any thread. It is still not messaged.
- **Holds and the check lock.** The move is made only by a check that is already handing off under the check lock, so a stopped, paused, disabled, awaiting-user or completed loop moves nothing. Only the ownership field changes, so a stop or pause saved at the same moment is kept.
- **A crash in between.** If the supervisor stops after BB created the thread and before anything was recorded, the existing title lookup completes the handoff and ownership moves with it. If it stops after `state.json` recorded the move and before `control.json` changed, the earlier owner still owns the loop, the daemon keeps running, and the next check that gets past the holds completes the move. If ownership was claimed explicitly in between, that claim stands and the pending move is dropped with a warning. A pending move is applied only while the thread it moves ownership to is still the active target: if the loop has moved again in the meantime it is dropped and the owner stays where it is, except that a further move the supervisor makes from that thread is chained: ownership then goes from the earlier owner straight to the newest thread, and a switch-back to the earlier owner leaves it there. While `control.json` has a pending BB transfer, the move waits.
- **Switch-back.** An automatic switch-back to the primary moves ownership back to the primary's thread by the same rule, as another step in the same run, so the daemon follows it too. Its pending move is saved to `state.json` before the switch-back brief's send record, and put back if the brief is not sent. A supervisor killed right after the brief is held for a person (see [a send recorded before it is made](operations.md#a-send-recorded-before-it-is-made)). If the person finds the primary took the task and runs `retarget primary` and then `resume`, the next check completes the ownership move, as it would have. If they only `resume` and the loop stays on the created thread, the move is dropped with a warning and the owner is unchanged.

The new thread's first prompt ends with fixed wording that says which case applies. When ownership follows: once keepgoing records the handoff, the conversation owns the loop; supervision continues without anything from it; it may run `keepgoing pause`, `stop`, `await-user` and `complete`; and it must not run `resume` or `enable`, or use `--take-over`, unless a person asks. Otherwise it says the conversation does not own the loop, with the same permissions. Work accounting, the goal and holds are kept; observations about the thread that was left are cleared, as on any handoff.

**Where it shows.** The tick output's `handoff` has `newThread` and `continues`. `status` shows the created thread as the target's thread and a `new threads:` line with the count against the cap (`newThreads` in JSON). `keepgoing runs` shows both conversations on the run, the new one with source `created_thread`. `timeline` marks the check as `NEW THREAD` without the thread ID. The `handoff` report carries `newThread: true` and no thread ID.

**What BB records about the origin.** `bb thread spawn` in BB 0.48.1 accepts a title but no origin other than `fork`, so BB does not record these threads as started by the looptender plugin. The plugin SDK has an origin plugin field for threads a plugin spawns, but the supervisor is a separate CLI process with no channel to the plugin host. The title and looptender's own records are what identify the thread.

**The `@thread:<id>` reference.** BB's guide documents `Continue from @thread:<id>` in a spawned thread's prompt as the way to hand off, and describes the result as a new thread that references the source. It does not say whether the referenced thread is notified or woken, and that has not been established here: no BB documentation or read-only command settles it, and nothing was run live. Treat it as unverified until a supervised live handoff shows the earlier thread is left alone.

**Limits to know about.**

- A thread whose title was changed before looptender could find it stays unrecorded. looptender never creates a replacement on its own: the loop is held and the attempt stays counted.
- looptender cannot see which account BB uses for the new thread. The probe tests the local CLI's login, as for every BB candidate.
- Without `model`, BB uses the project's remembered default for that provider.
- `retarget <id>` to a new-thread candidate works only once a thread exists for it; `retarget` never creates one.
- Once a created thread is recorded, a build from before this change does not know the candidate's thread and refuses the run graph's new source value. Do not run an older build against the same state directory.

With failover disabled (`errors.failover_on: []`), a rate-limit error with a structured future reset waits without spending recovery retries. Ordinary checks continue observing the target, so an earlier structured recovery can take effect on the next check. Once the reset passes, a still-errored target uses bounded recovery. Without a known reset, bounded recovery applies immediately. This correction is available in v0.1.4 and later. Existing awaiting-user holds require explicit `resume`; stop, pause, completion and configured loop-wide bounds retain precedence. This does not add account polling or schedule an extra check at the reset timestamp. In v0.2.0, a wait whose reset is further away than `errors.report_wait_after` (default `6h`) sends one `limit_wait` report without holding the loop; see [a long limit wait](operations.md#a-long-limit-wait-with-no-way-out). `timeline --kind limit_wait` shows the waiting checks.

### Child threads follow the handoff

Released in v0.3.0. During the [January 1 handoff](live-account-journey.md#bb-handoff-to-codex-2027-01-01), BB moved 50 direct lanes under the new Codex coordinator. The parent changes succeeded. Six lanes still showed errors. This run did not establish lane recovery or the return to the original parent.

A coordinator's lanes are child threads of its conversation, and BB wakes a child's parent when the child finishes. Left under a conversation that cannot run, they would wake nobody who can act. So once a handoff to a created thread is recorded, keepgoing moves the direct children of the conversation it left to the created thread, with `bb thread update <child> --parent-thread <new thread>`. An automatic switch-back from a created thread moves that thread's children to the thread the loop returns to, before the brief is sent there ([below](#lanes-move-quietly-and-before-the-brief)). A candidate turns this off with `bb.move_children: false`. A handoff to an existing thread and a manual `retarget` move no children; `transfer apply` moves them with the same mechanism, as [Move BB supervision](transfer.md#child-threads-move-with-the-loop) describes.

- **When the loop comes back.** Lanes that were moved with the loop to the created thread are moved back under the first conversation with it, and keep the provider and model they had all along. Lanes that were started on the other provider move under the first conversation as well, and stay on that other provider and model.
- **Only the parent changes.** No child is messaged, retried, stopped, archived or given another model. Its parent-notification setting is the same afterwards; a setting of `auto` is [turned off while the lane moves](#lanes-move-quietly-and-before-the-brief). A child in error stays in error: a BB thread cannot change provider, so one whose provider hit a usage limit waits for that limit like any other. Under the new parent, [lane recovery](operations.md#lane-recovery) leaves a rate-limited lane alone, as before. The created thread's first prompt says how many children the last check saw and how many were in error, so it can decide whether to redo that work itself. BB does not interrupt a child's running turn when its parent changes, and the child's finish then wakes only the new parent (checked live with BB 0.52.0).
- **Which children.** The children listed by `bb thread list --parent-thread <left thread> --include-hidden` after the created thread is recorded, except archived or deleted ones, which count toward no bound: at most 50 live ones are moved, those in error first, then those running a turn or background work, then those with something queued, then the rest; within each group the most recently active goes first. The rest are counted as left where they were. When some of those left were still working, `status`, the handoff notice and the check's warnings say how many (order by queue and activity, and these counts, are unreleased). BB lists 200 children unless asked for more, so a full page is asked for again with a limit of 5,000. If that answer cannot be read, for example because it is larger than the 1 MiB a transfer reads, the first 200 are used.
- **Confirmed, bounded, and retried a little.** Each update has 5 seconds, and updates run only in the time the check has left. Afterwards both threads are listed: a child counts as moved only when it is listed under the thread that took over, whatever bb answered. One still under the left thread is tried again by later checks, at most 3 times in all. One archived, deleted or moved elsewhere in the meantime is counted as left where it was. A failed listing leaves the move for a later check.
- **Recorded first, and only for the current target.** The move is saved to `state.json` (`childMove`) once the children are listed and after the updates. A later check continues it only while the loop is still on the thread it moves children to, having come from the thread it moves them from, also when it went back to a fallback between the created thread and the primary (that last case is unreleased; before, those leftover moves were dropped); any other recorded move is dropped with a warning. A supervisor that stops part-way leaves the list on record; the next check lists both threads again and moves only the children still under the left one.
- **Holds win.** The control file is read again before each update: a stop, pause, await-user, completion or disable saved meanwhile ends the moves, and the rest wait for a check after the hold is lifted. A held loop moves nothing. A dry run lists and moves nothing.
- **Where it shows.** `status` prints a `child threads:` line with how many moved, are still to move, could not be moved and were left (`childMove` in JSON, counts only), and the tick output has `childrenMoved` and `childrenPending`. No child ID appears in reports or the history.

### Lanes move quietly, and before the brief

Unreleased. The BB calls were checked live with BB 0.52.0, in the order and at the pace Looptender makes them; the whole flow is checked with fixtures only.

When a thread gets another parent, BB tells both parents, and each runs a turn for it. At a limit the old conversation cannot run that turn, and on a return it would only start work nobody asked for. So Looptender turns the lane's parent notifications off in the same call that changes its parent, and turns them on again right after. The new parent is still told that the lane is now its child: in the live check BB sent that about two seconds after the move, as one message for two lanes, and the old parent ran no turn.

- **Only a setting of `auto` is touched.** Any other value is a person's choice: it stays, and the extra turn is accepted.
- **Recorded first.** The lane, and that its notifications go back to `auto`, are saved in `lane-notices.json` before the change. If a check ends in between, the next check puts the setting back before it does anything else with lanes, also when the loop is stopped, paused or held. It changes only a setting that still reads `off`, and confirms it by reading it again. A dry run changes nothing.
- **The move is never skipped for this.** When BB does not show the setting, refuses it, or the record cannot be saved, the parent is changed as before and `status` says how many lanes were moved with their notifications on.
- **A lane that finished in between is named.** Its finish notice was lost, so the lane is read again after its setting is back. One that was running a turn before and is not now is named in the brief on a return. On the way out the new conversation already has its first prompt, so the lane is named once in its next ordinary wake, as a `[looptender:lanes-finished count=N]` line with at most 20 threads. That line causes no wake.
- **On a return the lanes move first.** From a created thread, the lanes move once the route to return to passed its probe, and the brief follows. So the return no longer waits until no lane is working. BB's message about the lanes and the brief can arrive in either order; in the live check a brief to a conversation already running that turn was accepted and joined it. If the brief is refused, or the loop is held meanwhile, those lanes go back to the conversation the loop is still on, and no others. A crash in between is settled the same way by the next check that may act. If BB cannot confirm whether the brief arrived, the loop holds for a person, and the lanes are settled after that.
- **Lanes of an earlier move that was not finished** are kept on record when the loop moves on, and follow it to the conversation it is on then, in the same check or later ones. This covers a return to a fallback between the created thread and the primary, and a second handoff.
- **If the record cannot be read,** no notification setting is changed, `status` says so, and a return to another conversation waits for working lanes as before.
- **`transfer apply`** moves lanes as it did: the parents are told.

**Going back to an older version** while a lane's notifications are off leaves them off, because an older build does not read the record. `status` names such lanes before you go back; afterwards, turn them on yourself:

```sh
bb thread update <lane> --parent-notifications auto
```

### Replace blocked child lanes

Released in v0.3.0; **offline fixtures only; nothing created live**. A BB thread cannot change provider. When the created thread runs on another provider, the lanes it took over still run on the old one, and those stopped by that provider's usage limit stay blocked until it resets. So the takeover also starts successor threads for them on the created thread's provider, each a child lane of the new coordinator.

> **On by default** for a new-thread fallback. Turn it off per fallback with `bb.replace_blocked_children: false` (or `bb.move_children: false`, since it replaces only children that were moved).
>
> **Duplicate work is possible.** The old lane is left as it was. When its provider's limit resets, BB may retry it by itself while its successor is working, and both then work on the same thing. looptender never retries a replaced lane, cancels a retry BB had already queued on it (below), and never replaces one that is retrying now, and the successor is told to check the old lane first, but a retry by BB itself is outside looptender. Stopping or archiving the old lane is a person's decision.

```yaml
    bb: {new_thread: true, model: example-model, child_model: example-small-model, child_reasoning: low, child_permission_mode: accept-edits}
```

- **Said beforehand.** While a fallback will do this, `status` prints a `successor lanes (on by default):` line for it (`successorPlans` in JSON), `doctor` a `routes.successors.<id>` warning, and `init` and the `fallbacks add` preview say the same: the provider, model and permission mode, the 5 per handoff, and how to turn it off.
- **When, and how often.** Once per handoff. It runs in the first check that gets past the holds after that handoff, once the child move for it is done: normally the check after the handoff. Its one pass ends the run. A pass cut short by a hold, the check's time, the send limit, an unreadable lane or a failure is continued by later checks until it completes. A moved lane that cannot be inspected in 3 checks is skipped for good and counted in `status`, so it cannot keep the pass open. bb is never asked for a successor unless the record marking the request was saved first; a failed save ends the pass for that lane and a later check tries again. A held loop does nothing.
- **Which lanes.** Only children that this handoff's child move moved, and of those only the ones verified blocked mid-work: in error with a rate-limit class (and no reported reset already past), or with a blocked subscription window and a future reset, on a provider other than the created thread's. A lane started later under the new coordinator is never replaced. Whether a child was running a turn when the limit hit cannot be told from BB's structured status alone, so nothing else is included. Idle or finished children, children waiting for a person, with queued input or with a provider retry on the way, and children in error for another reason are not replaced: a finished turn says nothing about unfinished work, and the new coordinator decides those.
- **A retry BB queued by itself** (unreleased; offline fixtures only). When the only thing queued on a lane in error is [certainly BB's own retry](operations.md#a-message-that-was-never-delivered), of a turn the provider had already accepted, and the limit resets later than `errors.wait_if_reset_within`, looptender cancels that retry just before it asks for the successor. It asks only once the cancel is confirmed and the lane, read again, has nothing queued and no turn running. After a refused or unknown cancel there is no successor, and a later check looks again, 3 times at most. A retry is cancelled only for a lane whose successor fits the caps. With no reset reported, the time of BB's retry decides. A message a person queued, one that was never delivered, or a retry a person scheduled is never cancelled, and that lane is not replaced. A check that runs short of time, or a loop held meanwhile, does not count as one of the 3. `transfer replace-children`, run by a person, cancels nothing.
- **The successors.** One `bb thread spawn` per lane on the candidate's provider with `bb.child_model` and `bb.child_reasoning` (the candidate's own model and reasoning when unset). Its parent is the created thread, it lives in the lane's project and environment, and its title and first prompt are as for [`transfer replace-children`](transfer.md#replace-blocked-child-lanes). Its permission mode is always passed: `bb.child_permission_mode`, `accept-edits` unless set, lowered to the lane's own mode when BB reports a more restrictive one (`accept-edits` < `auto` < `full`), to `accept-edits` when the lane's mode is not reported, and never above the candidate's own `bb.permission_mode`. So a successor never has more than the lane it replaces had, or than the coordinator has. The old lane is not messaged, stopped, archived or re-parented.
- **The created thread's first prompt** says, from the last check before the handoff, how many children were in error, how many successor lanes that means will be started and how many blocked children skipped at the cap, and how many idle children are left for it. These are expected numbers: the successors are children of the created thread, so they are started after it exists, and only lanes verified blocked by a usage limit are replaced. `status` gives the numbers actually started and skipped.
- **On the check's clock.** A lane's reported reset is compared with the time of the check that runs the pass, as the session's own observation is, so `tick --now` and a check that runs late judge it the same way. `transfer replace-children`, run by a person, judges by the wall clock.
- **Caps and failures.** At most 5 per handoff and `loop.limits.max_child_successors` over the loop's life (default 10, at most 50), with the exactly-once rules of a new thread. Each creation is also a send against `loop.limits.max_sends`, as a new thread is: it starts a paid turn. At the send limit the rest are left, uncounted (`stoppedBySendLimit` in the tick output). A creation that cannot be confirmed holds the loop for a person with an `await_user` report naming its title, and `resume` looks for it again. A creation that provably never happened (looptender stopped before asking bb, or the bb CLI could not be started) and has no thread under its title is cleared without a hold and not counted. When BB can never settle it, `keepgoing transfer replace-children --discard-pending-successor -c <config>` forgets it; it stays counted. **Before you discard, find the thread in BB and stop or archive it**: not being listed under its title proves nothing (it may have been renamed or archived), and once discarded looptender no longer knows about it. `status` prints a `successor threads:` line with how many lanes have successors, the lifetime count, and how many blocked lanes were skipped at each cap. Creations are reported as counts with the `handoff` event. A dry run counts what would be created (`successors` in the tick output) and creates nothing.
- **Duplicate work.** See the note at the top of this section. The successor's first prompt tells it to check the old lane before redoing work and to say so in its own thread if it finds it running.

## Switching back

By default, returning to the primary is manual:

```sh
keepgoing retarget primary
```

To return automatically, use [`looptender limits set --go-back automatic`](#set-the-whole-list-at-once), which a first list proposes, or turn on switch-back in `keepgoing.yaml`:

```yaml
loop:
  provider: claude-code       # lets the primary be probed like a claude-code candidate
  switch_back:
    enabled: true
    min_after: 1h             # when the provider reported no reset time
    retry_every: 30m          # wait after a route's first failed probe; doubles with each failure; a reset that probe reported is used instead
    retry_max: 4h             # the longest that wait grows to
    min_on_route: 30m         # no return until the loop has been on its current route this long
    max_probes_per_day: 12    # switch-back probes over any 24 hours, across routes
    early: false              # true: probe before the reported reset, to notice a limit lifted early
  probe: {model: claude-haiku-5-5}   # optional; the switch-back probe uses the primary's own model
```

An Antigravity primary (`provider: antigravity`, with `antigravity.model`) is probed with the model-free `antigravity` probe, so a return to it waits until `/usage` shows room in the model's family. An Antigravity primary leaves only at a limit read from `/usage` before a send, never because a turn failed; see [Antigravity routes and probes](antigravity.md#routes-and-probes).

A Grok Build primary through ACP is probed with the model-free `grok` probe, which cannot see whether its limit has lifted, and Grok Build reports no reset time. So a return happens on `min_after` and the growing `retry_every` spacing alone; if the primary is still limited, the first turn there ends in another rate limit (a `-32003` after Grok Build's own retries, marked `rate_limited` in its retry state) and the loop moves on again; a `-32003` without that mark is `unknown` and does not move the loop. Leave switch-back off for such a primary unless returning on that schedule is what you want.

A generic ACP primary (`adapter: acp`, from v0.6.0, fixture-tested only) is probed with the model-free `acp` probe (`initialize`, `auth/status` only when `agentCapabilities.auth.status` is advertised, and `quota/status` when `agentCapabilities.quota` is advertised). While `quota/status` reports exhausted meters or `-32003`, the loop stays on its fallback; once `quota/status` reports available headroom, switch-back returns to the primary. If the agent does not advertise `quota`, the probe fails closed as `unknown` so switch-back never fabricates quota headroom.

Switch-back returns the loop to the **most preferred route available**: the primary, or a fallback listed before the one the loop is on. On a check it probes at most one route, the most preferred one that is due, and moves only when all of these hold:

1. A route a handoff chose (or a switch-back to an intermediate route) is active and has just finished a turn, with nothing queued and no background work of its own, so it is never interrupted mid-turn. A return within the same BB conversation (unreleased) does not wait for lanes: they stay under that conversation and go on working. Nor does a return from a created BB thread whose lanes [move with the loop](#lanes-move-quietly-and-before-the-brief) (unreleased): they move first. Any other return to another conversation or agent, and one with `bb.move_children: false`, still waits until no lane is working. A lane whose state cannot be read holds either kind. A route [usage-aware timing](configuration.md#timing) chose is not a fallback in this sense: timing returns from its own steps.
2. The loop has been on its current route for `min_on_route`.
3. The route's limit has had time to lift: the reset time the provider reported when the loop left it, or `min_after` since then when none was reported. With `early: true` the first probe comes at `min_after` even when the reported reset is later, and a reported reset that passes is probed at that reset, within the daily cap.
4. After a failed probe of that route, `retry_every` has passed, doubled for each further failure up to `retry_max`. A scheduled probe of a fallback that failed since the loop arrived counts as such a failure, so it is not probed again at once. When the failed probe itself reported a limit and its reset, the next probe comes at that reset instead, sooner or later than the spacing (unreleased; offline fixtures only). With `early: true` the spacing still applies before a later reset, and so it does for a route the loop left for your personal reserve.
5. Fewer than `max_probes_per_day` switch-back probes ran in the last 24 hours. Once that many ran, a reset that passes is not probed either: the check warns `switch-back waits`, and the next probe comes when the oldest of them is 24 hours old.
6. The route passes an exact probe right now.

A fallback that is disabled, that would start a new conversation (`bb.new_thread`), or whose takeover briefs are spent is never returned to. A fallback that rejects switch-back briefs, or whose probe the provider refuses or restricts, is counted against itself alone, until a person resumes the loop or a handoff leaves that route again, so the primary can still be returned to; a rejection or refusal from the primary stops switch-back as before. A return to a fallback moves lanes as that route's settings say but never moves ownership. The route gets a short brief saying it is available again and the loop is back with it, and a `switch_back` report is sent. If the probe fails, the current route keeps working and switch-back tries again later. From an intermediate route the loop can return again, to the primary, once that is due.

Defaults: `min_after` 1h, `retry_every` 30m, `retry_max` 4h (never below `retry_every`), `min_on_route` 30m, `max_probes_per_day` 12, `early` off. Before these settings a failed primary probe was retried every `retry_every` with no growth or cap, and only the primary was returned to. A binary from before them refuses the new keys.

`loop.probe` takes the same fields as a candidate's `probe`. Its kind defaults from `loop.provider`. Switch-back needs `loop.fallbacks`, and it needs a way to probe the primary.

**In `status`.** Once a loop has handed off, its `target:` line gives the number of handoffs and the last move with its kind and time: `target: primary (handoffs: 1; last switch-back: 2026-12-01T18:00:00Z)`, or `last handoff:` after a handoff. A switch-back is not counted as a handoff. When a person's `retarget`, usage-aware timing or a configuration change set the target after that move, the line says `last handoff or switch-back:`, because the time is still that of the last automatic move.

## Proactive quota switch (`switch_at`)

Optional per-target `switch_at` (a fraction in `(0, 1]`, `0` by default) on `loop` in `looptender.yaml`, a candidate in `fallbacks.yaml`, or a route in `routes.yaml` switches to the next confirmed fallback at turn end (`idle`) when the active route's recorded usage reading meets or exceeds `switch_at` on any non-reset window. When a route states `account:` and probe-recorded usage is absent, unusable, or older than the saved account quota cache, ticks also read fresh non-stale local account quota evidence read-only without spawning provider CLIs. Missing, stale (older than `probe.ttl` or after reset), or identity-mismatched readings never switch; stop, pause, holds, refusals, and restrictions keep precedence, and keepgoing never reads credentials to obtain a reading.

A person can set or clear the value on Studio's Routes page, under **Switch at**: for a route in the standard list, and (from v0.6.0) for a Claude Code or Codex route on a loop's own list. **Set…** opens a review that names the change, and saving it writes `routes.yaml` or the loop's `fallbacks.yaml` and keeps the other routes' values. Empty, 0 or 100 means no early switch. Two values are still edited in the file: the first route's, which is `switch_at` in the loop's `looptender.yaml`, and any value Studio shows without a field, such as while the loop is on a route that is off or no longer in its list.
