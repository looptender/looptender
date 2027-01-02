# Away mode

Status: from v0.6.0. Looptender records that you are away, tells the agents in
scope with their next wake, sends a digest of counts on a cadence you choose,
and builds a summary for when you come back. There are three levels,
Quiet, Routine and Extended. None changes an agent's permissions, a route, a
control or a hold. A fourth is in the [design](design/away-mode.md) and comes
later.

## Going away

```sh
looptender afk                      # until you are back (at most 24 hours)
looptender afk --for 3h
looptender afk --24h                # short for --for 24h; any length works
looptender afk --level quiet        # quiet, routine (the default) or extended
looptender afk --level extended --extra deploy-on-merge   # asks Touch ID or your password
looptender afk --until 18:30        # the next 18:30, or an RFC 3339 time
looptender afk --scope loop:example-api --scope project:example-site
looptender afk --scope all              # every current loop on this device, listed first
looptender afk --scope phone            # the saved phone scope
looptender afk --digest 4h              # 1h, 2h (the default), 4h, 8h or off
```

- **Level.** A new absence starts at Routine unless you name a level; running
  `afk` again keeps the level you are at unless you name one. See
  [what agents are told](#what-agents-are-told).
- **Scope.** By default the away state covers the project of the current
  directory: the repository you are in, matched against the first progress
  repository of each registered loop. Name others with `--scope
  project:NAME` or `--scope loop:NAME`. It never covers the whole device by
  default: covering everything is always something you ask for, with
  `--scope all`. A project is the repository itself (its resolved path), not its
  folder name: two repositories both called `example-app` are two projects.
  When a name matches more than one, `--scope project:NAME` is refused; run
  `afk` from inside the one you mean. A project's name is its repository
  folder's base name. When a name matches nothing, `afk` and `away
  phone-scope` are refused, and the refusal lists the projects that have a
  registered loop. A refusal sent to Telegram names none.
- **`--scope all`.** Every loop on this device that is current: registered,
  not archived, superseded, completed, stopped or disabled. That includes
  loops that are running and loops that are paused or waiting for you; away
  mode clears no hold or pause, so those stay as they are and are listed as
  "in scope, held". Before it starts, `afk` prints the loops grouped by
  project with each one's state and the counts, then what was left out and
  why. The absence records those loops by name (at most 32). A loop started
  later is covered only if it keeps one of those names: a handoff successor
  in the same project that keeps the covered loop's name is covered, and one
  that takes a new name (such as `-r2`) is not. It stands alone: it cannot be
  mixed with other `--scope` names.
- **A loop name must belong to one project.** A `loop:NAME` scope matches
  every loop with that name, so `afk` (including `--scope all` and `--scope
  phone`) and `away phone-scope` refuse a loop name that registered loops in
  more than one project share, name those loops and projects, and ask for
  `--scope project:NAME` instead. The check is made when away mode starts or
  the phone scope is saved or used: a loop registered in another project
  under a covered name while you are away is covered until the absence ends,
  and the next start refuses.
- **The phone scope.** `looptender away phone-scope --scope project:NAME
  --scope loop:NAME` saves a fixed list of names at the device (`--scope
  all` fills it with every current loop, as above, and saves their names).
  `looptender away phone-scope` shows it, `--clear` removes it, and
  `afk --scope phone` uses it. Saving or clearing it is a person's step,
  refused from an agent's session like `afk`. `away status` shows it and
  when it was saved; with `--json`, `phoneScopeUnreadable` says the saved
  file could not be read, which refuses Telegram like none saved. It is the
  scope a start from Telegram uses, and Telegram never widens it.
- **Ends.** `--for`, its short form (`--24h`, `--90m`) and `--until` set the
  end, one of them at a time; it may be at most 72
  hours after you went away, or 24 at Extended. With neither, the state ends when you come back,
  or after 24 hours, whichever is first.
- **A person's step.** `afk` is refused from an agent's session, a BB thread or
  a supervised loop (the same cooperative check as `looptender reply` and
  `claim session`), and on Windows. Running it again while away extends the
  same absence and keeps its id.
- **A start notice to your channels.** Starting or extending sends one notice
  ("Away mode started (Routine), until 18:30 · 2 loops") to each channel, first
  to the device's [Telegram](telegram.md) pairing, then to each report channel
  of the loops in scope whose format is
  [BB push](configuration.md#bb-push-reporter-unreleased-source), Telegram,
  Slack, Discord, ntfy or Pushover, whatever events it subscribes to. A loop's
  own Telegram channel is skipped when the device is paired, so Telegram gets
  one copy. Nothing in away mode needs BB. The notice carries the level, the
  end time (with the day, as in "Tue 15 Dec 09:00", when the end falls on
  another day, and "until you're back, at most until" the ceiling when no end
  was set), a count of loops and the device label (on Telegram, the pairing's
  label, "the computer running Looptender" unless you set one); no project or loop name and no
  away id leave the device. Slack, Discord, ntfy and Pushover get the same
  text as a `Summary:` line under their usual loop, device and event lines. Generic webhooks and Sessionpipe get nothing and do
  not count as a channel. A notice is reported as accepted by the channel,
  which does not prove it reached you. `afk` and `away status` list the
  channels, and say when Telegram is outgoing only because no
  [poller](telegram.md#keeping-the-poller-running) runs: then its alerts
  arrive, but nothing answers buttons or replies. When the saved pairing or
  token cannot be used, Telegram refused it, or Telegram could not be reached,
  they say that too (`telegramNotices` in `away status --json`):
  [when notices cannot be sent](telegram.md#when-notices-cannot-be-sent).
- **Nobody told.** When there is no channel at all, the start needs the
  Touch ID or password check ([presence helper](presence-helper.md)) and is
  refused where the helper is missing, as on Linux and Windows. When channels
  are set up but none accepts the notice, `afk` says so, records it, and asks
  for the same check; if it is not confirmed, the absence ends at once as
  `unseen`.

## From Telegram

With the device [paired](telegram.md) and its
[poller](telegram.md#keeping-the-poller-running) running, the paired user in
the paired chat may send:

```text
/afk                 # Routine (or the current level) for the saved phone scope
/afk quiet           # quiet or routine; while away, /afk quiet lowers
/afk --24h           # with a length, at most 24 hours; /afk 24h is the same
/afk quiet --18h     # a level and a length, in either order
/back                # end away mode
```

- **What it covers.** A new absence covers the saved
  [phone scope](#going-away), exactly. With none saved, or one that cannot be
  read, `/afk` is refused and says to save one at the device. While away,
  `/afk` extends the one absence and keeps its scope, whoever started it.
- **Quiet and Routine only.** Telegram never starts or extends Extended, never
  raises a level and never changes an Extended absence: those are done at the
  device. `/afk quiet` lowers Routine. `/back` ends any absence.
- **12 hours, or up to 24 with a length.** `/afk` alone starts an absence that
  ends at most 12 hours later. A length you type, such as `/afk --24h`, may be
  up to 24 hours; a longer one is refused. The hyphens are optional, and a dash
  your phone puts in their place works too (`/afk —24h`). `away status` marks
  the absence "started from Telegram".
- **Extending.** While you are away, a length moves the end to that long after
  your message, and `/afk` alone to 12 hours after it. However often Telegram
  extends it, an absence started from Telegram ends at most 24 hours after it
  started, and `/afk` alone never takes it past 12. An absence started at the
  device keeps the device's own limit. The end never moves earlier. When a
  limit cuts the length short, or the end does not move, the reply says so and
  how to get longer: `/back`, then `/afk --24h`, or extend at the device. An
  extend at the device takes the device's limits, including for an absence
  started from Telegram. The
  record keeps who started it and notes when Telegram last started, extended
  or lowered it (`telegramAt`), which `away status` shows.
- **Checked under the lock.** If away mode is started, lowered, raised or
  rescoped between `/afk` reading it and writing it, `/afk` is refused ("away
  mode changed while this was being checked") and nothing changes; send it
  again.
- **The reply** has counts and times only, such as "Away, routine, until
  Tue 15 Dec 18:30 · started from Telegram 06:30 · 2 projects · 5 loops"; no
  project or loop name goes to Telegram. The start notice still goes to every
  channel, as
  for `afk`. `/back` sends the usual return notice of counts, or a short reply
  of counts when that notice did not reach Telegram.
- **Nobody else.** Messages from any other user or chat are ignored. The
  poller refuses to start inside an agent's session, a BB thread or a
  supervised loop (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or
  `KEEPGOING_SUPERVISED_LOOP`), and `/afk` is refused when the poller is
  running in one. That is the same cooperative check as `afk`, not proof of a
  person; pairing is what Telegram Resume relies on too.
- **Without the poller** nothing answers `/afk` or `/back`. When you are not
  away, `away status` says whether the poller runs (`telegramPoller` in
  `--json`); while away, its channels line says so. A poller from an older
  build may not know `/afk` or `/back`, so status says "running on the
  installed build" only when the poller's recorded build matches the
  installed one, and otherwise names it a different or unknown build, with the command
  that restarts it ([which build answers](telegram.md#keeping-the-poller-running)).

v0.6.0 reads an absence of more than 12 hours started from Telegram as
unreadable, and builds from before `/afk` read any absence started from Telegram
that way; an unreadable absence counts as ended. Run one build on the device.

## What agents are told

While the state stands, each ordinary wake of a loop in scope, on any adapter,
and each handoff brief carries one fixed line with the away id, the level, the
end time and the record's fixed name
([the line](operations.md#when-the-person-is-away)). It never causes a wake.
It is left out of every prompt that follows a refusal, policy block or
restriction, the re-prompt after a person resumes a restricted loop included,
until the loop has shown it can work again. Which evidence counts depends on
whether the adapter can tell how a turn ended:

- **It can tell** (headless Claude Code and Codex, Antigravity and Grok Build
  over ACP, a Codex thread in BB, and a custom agent whose `finished` rule reads
  a field): the line returns after a later turn is recorded as having ended
  normally. A turn that was refused, interrupted, stopped or cut off by a limit
  does not count, and resuming the loop does not stand in for it.
- **It cannot tell** (every other adapter, and any other BB thread): the line
  returns only once a person resumes the loop, or a new away start covers it,
  after the refusal or restriction, and the loop is idle. A resume an agent
  makes does not count; resume in Studio, in Telegram, from the menu or from
  a terminal.

A session that is gone never brings it back. The
[adapter table](adapters.md) lists each adapter's answer, and
[operations](operations.md#when-the-person-is-away) the exact rule.
No line is sent once the state has ended or if its record cannot be read.

| Level | What you hand over |
| --- | --- |
| **Quiet** | Nothing. Agents know you are away, queue questions that can wait for your return, and carry on with other work. |
| **Routine** | The decisions the project's own rules already let the coordinator take. It takes them without stopping to ask, records each one with the absence's id, and queues the rest for your return. |
| **Extended** | Routine, plus the extras you name, at least one: `answer-coordinators` (answer another coordinator of a project in the scope), `deploy-on-merge` (merge a change the project deploys on merge), `publish-seen-drafts` (publish a draft a decision record names as seen by you). |

At every level a hold after a refusal, policy block or restriction, and every
step that is yours alone (resuming a stop or pause, sign-ins, routes and
accounts, spend ceilings, installs, grants), still waits for you. Looptender
does not check whether an agent follows the line or whether a decision fitted
the level; the summary shows you what was recorded.

```sh
looptender away lower --level quiet    # down a level; anyone may
looptender away lower --drop-extra deploy-on-merge   # dropping the last leaves Routine
```

**Extended is not enforced.** Each extra is told to agents; Looptender does not
stop one that was not ticked, or check that a draft was seen. The worst case is
a bad change on a public site, or a stale draft in your name, until you are
back. So Extended always asks for Touch ID or your password on the device, each
time you start it, change its extras or move its end, and is refused where the
[presence helper](presence-helper.md) is missing. The prompt names the level,
the extras, the end time and the projects or loops, with a count of any that do
not fit. If the away state changes while the prompt is open so that something
else would start, nothing starts. `--extra` replaces the current set; without it, running `afk` again keeps the set. An absence raised to
Extended ends at most 24 hours after it began, not after the raise.

Raising the level is a person's step (`looptender afk --level routine`), with
the same check and start notice as going away. Lowering keeps the absence, its
end and its digests, needs no check and sends no notice. The record keeps each
change of level or extras, with its time and whether a person or an agent made it (the
latest 16), and `away status`, the summary and the history show them: "routine,
lowered to quiet at 14:10 by an agent". Studio shows them too, with the extras
wherever it shows Extended.

## Questions for your return

An agent in a loop in scope queues a question instead of stopping for it:

```sh
looptender away ask --question-file question.txt -c looptender.yaml
```

- **It changes nothing else.** The loop is not held, nothing is woken or
  pushed, and a hold the loop already has stays.
- **Refused** when no away state covers the loop, from another loop's session
  or BB thread, when the file is a link or a special file, is empty or over
  8 KiB, or holds control or invisible characters, and after 50 questions in
  one absence. The same text twice from one loop is one question. A sandbox
  that lets an agent write only inside its workspace also stops the command;
  the agent is told to keep the question in its own notes.
- **You read it** in `looptender back` and `looptender away summary`, under
  Needs you, with the command that answers it. The text is shown only to a
  person's session: an agent that runs either command sees the loop, the time
  and an id. Digests and pushes carry only a count. Studio lists the
  questions with the same command; it shows the text only in your own session
  on this device, with identifiers on.
- **You answer** with `looptender reply --loop NAME`, the same
  [reply](operations.md#answering-a-waiting-loop) as at any other time. It goes once,
  with the loop's next wake, whether or not the loop was waiting for it. A
  reply clears no hold: if the loop is held, the reply waits with it.

When part of the question queue cannot be read, the summary says so, is not "All
clear", and a digest gives no counts.

A question stays in its absence's summary after you answer; Looptender does not
match answers to questions.

### An urgent question

A coordinator can add `--urgent` when a question needs you before you are
back and you can act on it:

```sh
looptender away ask --urgent --question-file question.txt -c looptender.yaml
```

The question is queued as above. Telegram also gets one fixed line, with the
pairing's device label:

```text
Away mode (Routine): a loop has an urgent question · 1 waiting
```

- **No text.** The line never carries the question, a loop or project name or
  the away id. Read the question in `looptender back`.
- **Caps.** At most one urgent line per loop an hour and four per loop an
  absence. They count toward the 24 notices an absence and 3 a minute, and
  never use the last 6, which are kept for refusal, restriction and spend
  holds. Over a cap the question is still queued, and it is counted in the
  next digest. `away status` and the digests count the lines sent ("3 urgent
  notes from 2 loops").
- **Not sent** from a Looptender lane (a lane asks its coordinator), for a loop
  that is stopped, paused, held, complete or not enabled, for the same text
  asked twice, without a Telegram pairing, or when you are not away, since
  then `away ask` itself is refused. The command says which.
- **Broken pairing.** When the saved pairing or token cannot be used, the
  command says so instead of "not paired", and the note is counted with the
  unconfirmed notices.
- **Failure.** A line Telegram does not confirm is not sent again and is
  counted with the unconfirmed notices. Sending it, or failing to, sets no
  hold and wakes no loop.

The agent's own text on the phone is not built yet.

## If you write while you are away

A message from you does not end away mode: you may be on your phone. Agents are
told to check the state when you write, answer you, ask once whether you are
back, and end it only on your word. They can forget to check,
unless you add the [Claude Code hook](operations.md#when-the-person-is-away)
that tells them at each message
([what is guaranteed](design/away-mode.md#13-the-away-state-on-every-message)).

## Decisions taken for you

`looptender cortex decision add --away aw-7f3c` records a decision with the
absence it was taken under ([the option](cortex-safe-writes.md#decisions-taken-while-a-person-is-away)).
The summary marks each one with that id. One recorded after the absence ended
is listed as "after return" and is not in the decided count, and the command
prints when the absence ended when it records it. One an agent
records without the id while you are away gets a notice naming it, and is listed
without the id. Looptender does
not judge whether a decision fitted the level: read them.

## Permission prompts from the phone

While you are away and the device is paired with [Telegram](telegram.md), a
loop in scope whose own BB thread stops on a permission prompt (BB's
"approval" interactions: a command, a file change, a permission, a plan or a
tool) sends one message for each prompt:

```text
Away mode (routine): an agent asks permission
Kind: shell command · git status --short
Allow may cover the rest of this agent's turn in BB.
[Allow this turn]
[Deny] [Leave waiting]
```

- **What is shown.** A command is shown, and Allow offered, only when all of
  it fits a fixed safe shape: a program from a fixed list, then short words of
  letters, digits and `._/-`, with no `=`, `:`, `@`, quotes, absolute path,
  word over 16 characters with a digit, known secret prefix, or word that
  names a secret (`token`, `secret`, `passw`, `apikey`, `auth`, `cred`,
  `bearer`, `private-key`, in any case, so `gh auth`, `gh secret` and
  `--token` are never shown, nor a file such as `author.go`)
  ([design](design/permission-prompts.md#41-the-person-answers-one-prompt-from-the-phone)).
  When in doubt it is not shown.
  Anything else is shown only by its kind ("not shown: it may carry a
  credential") with Deny and Leave waiting. No project, loop or thread name is
  sent.
- **The narrowest allow.** Allow is offered only when BB offers `allow_once`
  for that prompt, and answers with `bb thread interactions approve`, which BB
  applies "for this turn". `bb`'s `approve` falls back to "for this session"
  when `allow_once` is not offered, so Looptender never uses it then. A
  permission grant, a file change, a plan or a tool step is never shown, so
  the phone offers only Deny for it. Deny is offered, and sent, only when the
  prompt offers it; otherwise the phone has Leave waiting only.
- **One prompt, checked again.** A tap answers that one prompt. Before
  answering, Looptender reads it again in BB: if it is no longer pending, its
  details changed, the absence ended, the loop left the scope (matched as that
  loop in its own project), or the loop now runs on another thread, the tap
  answers nothing and says so. Leave waiting answers nothing. The answer is
  refused from a poller running in an agent's session (a cooperative check).
- **Once, and never retried.** An answer is recorded before it is sent; a
  second tap is refused. If Looptender cannot tell whether BB took it, the
  phone says so, the prompt is left to you in BB, and the answer is not sent
  again.
- **Records.** `away/permissions.jsonl` holds one entry per prompt and answer
  (absence, loop, thread, BB's prompt id, kind, class, answer, by, digest,
  time), with no command or path; the prompt's details are kept beside it in
  `away/permission-details/`, readable only by your account, and pruned with
  the absence's other records. At most 24 prompts are sent per absence, and
  sending one again does not count twice. A prompt is recorded before its
  notice is sent, because a tap is matched against that record, and the
  outcome of each send is recorded after it.
- **A notice that failed is sent again.** When Telegram rejected it, or no
  connection was made, it certainly did not arrive. It is sent again at the
  first check after 1 minute, then 5, 15, 30 and 60 minutes, 6 tries in all,
  or later when Telegram names a longer wait.
- **A notice that may have arrived is sent once more.** When the connection
  broke, no answer came in time, Telegram answered with a server error or
  Looptender stopped during the send, nobody can tell. A second message costs
  a glance and a missed prompt can cost hours of waiting, so it goes out once
  more, ending "Sent again: an earlier copy may have arrived. It is one
  prompt, answered once." Both copies carry the same reference, so a tap on
  either answers that one prompt and a tap on the other is refused as already
  answered. After a second unconfirmed send it is not sent again. An *answer*
  whose outcome is unknown is still never sent again.
- **Read again before each resend.** A prompt that was answered, or is no
  longer waiting in BB, is not sent again. One whose details changed is not
  sent again either, and is shown as changed.
- **When a prompt has not reached you.** `away status` and `away summary` name
  the loop and say which it is: a notice that failed or may not have arrived,
  with the time of the next try or that you must answer it in BB; prompts not
  sent yet, over the 24, whose details BB did not give, or that wait while the
  saved Telegram pairing or token cannot be used; or a BB that did
  not list its prompts. `away status --json`, `away summary --json` and the
  [Studio API](studio-api.md#permission-notices-that-did-not-arrive) have them
  as `permissionNotices`; the summary and the API list at most 50.
  Studio's away summary lists them under **Permission notices**, by the loop's
  title, with the loop name in the note. A notice that is not sent again also
  counts in `forwardsFailed`, which Studio shows under Telegram. The loop itself
  is under Needs you once a check sees the prompt. The last known state stays in an absence's summary after it ends, and
  a notice still to be sent again then counts as not sent again.
- **When the records cannot be read** (from v0.6.0). Looptender never reads
  damage as "nothing asked" or "nothing answered", and leaves the bytes as they
  are.
  - `permissions.jsonl` is damaged when it is empty, or when a line cannot be
    read and does not clearly belong to another absence. The phone then answers
    no prompt, because an earlier answer may be on the damaged line, and no
    notice is sent. Entries of a kind only a later build writes are skipped
    and are not damage.
  - `permission-gaps.json` only says which prompts have not reached you.
    Prompts are still sent and answered while it is damaged.
  - The check warns and names the file, and `away status` and `away summary`
    say a prompt may be waiting.
  - **To clear either,** answer the waiting prompts in BB, then move the file
    out of the `away` folder. Moving `permissions.jsonl` forgets the answers
    and the count of prompts for this absence: a prompt still waiting in BB is
    sent again, and buttons on older notices answer nothing.
- **Time.** One check reads at most 5 prompts and spends at most 30 seconds,
  the last 10 kept for sending. It sends each notice before it reads the next
  prompt, so slow BB calls delay later prompts and not all of them. A prompt
  whose read was cut off by a slow list is read first in the next check, and
  one BB cannot show is read after the others. A single BB call that takes over
  20 seconds is given up, so that prompt is shown as not sent.
- **Limits.** Only BB, and only the loop's own BB thread (not its lanes). Any
  session with the `bb` command can already answer a thread's interactions,
  an agent's included; Looptender adds no such ability. Nothing answers a
  prompt by itself.

## Which loops were covered at the start

When the scope names a project, the away record also keeps a list, `loops`, of
the registered loops whose project could be read at the start: each loop's
registration id and whether the scope covered it. It holds no names and no
paths. A loop that names no repository, or whose configuration changed or could
not be read, is not listed.

The list decides one thing: whether a loop whose configuration [later changed or
cannot be read](#digests-while-away) is reported. A loop whose configuration
reads and did not change is decided by its own project, and the list is not
consulted for it. A loop added later, or a replacement that keeps its name, is
covered as before. A scope of only loop names has no list; the name decides.

- **Running `afk` again** during an absence keeps the loops already listed as
  they are and adds those whose project can be read then. With another scope,
  the list starts again, because the old one says what the old scope covered.
- **At most 128 loops** are listed, as many as the registry holds. Past that,
  which takes loops removed and added within one absence, no list is saved, and
  every loop whose project is not certain is reported, as for one not listed.
- **Older builds.** A record with the list has `"version": 2`; one without it
  stays at 1. A build from before the list cannot read version 2: it treats
  away mode as ended, says that the record could not be read, and hands over
  nothing. It also leaves such an absence out of `away history`. Its loops are
  still checked. If you go back to such a build while away, run `looptender
  afk` again from it.

## Digests while away

A digest is a short "So far" push of counts while you are away.

- **Cadence.** `--digest 1h|2h|4h|8h|off`; the default is every 2 hours. A
  digest is due one interval after you went away, then one interval after the
  last digest, and at most 12 go out in one absence. Running `afk` again
  without `--digest` keeps the cadence you chose; with it, the new cadence
  applies and the count so far carries over. `away status` shows the cadence,
  how many have gone out and how many notices are waiting.
- **Over 24 hours.** At the default cadence 11 digests go out, within the 12.
  At `1h` the twelfth goes out after 12 hours. After that no digest comes, and
  each notice pushes as it happens instead of waiting. The other limits also
  count per absence, whatever its length. Of the 24 Telegram notices, the last
  6 are kept for refusal, restriction and spend holds; the rest are then held
  back and counted in the next digest. Past 24 permission prompts, a prompt
  waits in BB and `away status` counts it.
- **When it goes out.** A loop in scope checks for a due digest after each of
  its checks (not on a dry run). It claims the digest in the away record before
  it reads anything, so two loops never send the same one, and a digest whose
  push fails is not sent again. The notices it counted stay on the record until
  a channel accepts a push that counts them, so a failed push or a crash does
  not lose them; one may be counted twice if the push went out and its answer
  was lost. If the summary cannot be read in time, the push says "counts
  unknown" and still carries the held count. No digest goes out while no loop in
  scope is being checked. It never starts a session or a model call.
- **A changed configuration.** The report channel of a loop whose
  configuration [changed in a folder its agent may
  write](configuration.md#where-the-configuration-may-live), or whose record
  cannot be read, is not used. `afk`, `away status` (`unusedReports` in
  `--json`), the start from Studio and the log of the check that sends a digest
  name the loop; a start from Telegram gives only the number. When it is the
  only loop in scope, no digest goes out at all, also not to Telegram, because
  such a loop is not checked. The hold itself goes to a paired Telegram at
  once, as below, also when the loop reports to Telegram itself. Without a
  pairing, or when you are not away, no notice of it is sent: `status`, Studio
  and the log of the check show the hold.
- **A changed or unreadable configuration under a project scope.** A loop's
  project comes from its configuration. When that file changed in a folder its
  agent may write, its record cannot be read, or the file does not load, the
  project is not certain. While the scope names a project, [what was so when
  away mode started](#which-loops-were-covered-at-the-start) decides such a
  loop. One that was covered then, or that was not recorded, counts for the
  notices that go to a paired Telegram at once, the digests and the counts of
  `away status` and `back`, which also list its configuration as not read. One
  that was not covered then does not count. So only a loop that was not
  recorded may be reported although it belongs to another project.
  It counts for nothing else: no permission notice, no question and no away line
  in a wake; it neither counts for "every loop in scope is held" nor sends that
  notice; and its own notices are not held for the digest, so they go out as
  they happen. Its decisions are not read, also under a scope of only loop
  names, which otherwise matches it by name, as before. A state folder that was
  replaced while the file stayed as recorded leaves the project certain.
- **What a push carries.** The title "Looptender: so far" and a body such as
  "So far (Routine): 2 need you · 5 decided · 1 failed · 3 held · Device:
  example-device", built only from the level and four counts: what needs you
  now, decisions recorded, failures in the window, and notices held since the
  last digest. When some loops could not be read it adds how many, "so more may
  need you". No project, loop or away id, no title and no record text leave
  the device. It goes to the same channels as the start notice; on channels
  other than BB push the body is the text alone.
- **Notices wait for the digest.** While a digest cadence is set, a BB push or
  Telegram notice from a loop in scope (`await_user`, `child_error`, `complete`)
  is not sent; it is counted and the count goes out with the next digest. Six kinds
  still push at once, decided only from structured fields: the away notice
  itself; a loop's completion; a hold after a refusal or an account restriction,
  even when its question could not be recorded; a `max_sends` hold
  (the report's `"hold": "send_limit"` field); a hold over a metered route's
  spend (`"hold": "spend"`: at a ceiling, spend unknown, not approved, or the
  provider reports it out of money); and any notice while every loop
  in scope is held. With `--digest off`, notices push as they happen. Slack,
  Discord, ntfy and Pushover notices are not batched. If the away record cannot
  be read, the notice is sent as usual.
- **Telegram hears the ones that push at once.** When the device is paired,
  the kinds that push at once (except the away notice itself) also go to the
  pairing, from any loop in scope that does not report to Telegram itself
  (or whose own channel is not used because its configuration changed),
  with or without a report channel: "Away mode (Routine): a loop is held after
  a refusal or an account restriction", "… a loop is held over metered spend",
  "… a loop reached its send limit", "… a loop is held because its configuration
  changed or its record cannot be read", "… a loop finished" or "… every loop in
  scope is held". The text comes from a fixed list: no loop name, no reason
  and nothing of a refusal's content leave the device.
  "Every loop in scope is held" goes once for each held state: it goes again
  only after a loop in scope changes (a resume, a pause, a new hold). A
  notice Telegram does not accept, or that runs out of time, is not sent
  again; it is counted on the away record and shown by `away status` and
  `away summary` ("Telegram did not confirm 1 notice while you were away").
  Studio's away summary shows it under Telegram. One that could not be sent
  because the saved pairing or token cannot be used is counted the same way,
  and does not use the limits. Telegram gets at most 3 of these
  immediate notices a minute and 24 an absence, so a loop that keeps flapping
  cannot flood the phone. The last 6 of the 24 are kept for the notices you
  most need, a hold after a refusal, a policy block or an account
  restriction, and a metered-spend hold, which are never held back by the
  per-minute limit; completions and the rest cannot use them up. Past all
  24, even those still go at once when no digest is due within the hour or
  digests are off. Any other notice over the limit is not sent but counted
  in the next digest (in the return summary when digests are off), and
  `away status` and `away summary` say how many ("2 notices over the
  Telegram limit … were held back and counted with the held notices"). The
  held notices go out in the next digest, or, when you come back first, in
  `back`'s count and its return notice.
  Each notice claims its place on the away record before it is sent. If the
  record cannot be written, the notice is sent anyway, because losing a
  refusal notice is worse than the limit not holding for a while; `away
  status` then says at least how many notices went out that way ("At least 1 Telegram
  notice was sent although the away record could not be written …").
- **Nothing waits without a digest to come.** A notice is held only while
  another digest is due before the absence ends. After the 12th digest (12
  hours at `1h`), or when the end comes before the next digest, notices push
  as they happen. If notices are already held when digests are switched off,
  or when the absence ends without you (its end time, the ceiling, or an agent),
  the next check of a loop in scope sends one last push with their count,
  outside the 12. After an end it is titled "Looptender: away mode ended" and
  says how it ended. If you go away again first, the count carries over and
  `afk` says so. If no channel accepts that push it is tried again at most
  once an hour, for up to 24 hours after the end. When you come back
  yourself, `back` sends a short return notice of the same counts ("Away mode
  ended (Routine): 2 need you · 5 decided · 1 failed · 3 held") to the same
  channels except BB push, and prints the count; run after the absence ended without you, it
  also settles the count, so it is not pushed or carried over again. No check means no push: if no loop in
  scope is being checked, the count waits for `back` or `away status`.
- **Records.** Each digest is appended to `away/digests.jsonl` (the away id,
  the time, its number, the four counts and whether a channel accepted it), private like the rest of the
  away folder. The Studio API serves the digests of the latest absence.

## Coming back

```sh
looptender back
looptender back --json
```

`back` ends the away state at once and prints the summary. It ends the state
before it reads anything for the summary, and returns after 20 seconds with
the state ended if the summary cannot be read by then. Anyone may run it,
an agent included, because ending away mode lowers authority; an agent's end
is recorded as `agent_lowered`. A missed end time or ceiling ends the state
the next time any `afk`, `back` or `away` command reads it, recorded as
`end_time` or `ceiling` at the moment it passed. A record that cannot be read
or checked counts as ended.

Questions queued while you were away are printed in full, each with the
`looptender reply` command that answers it.

## The summary

```sh
looptender away status [--json]
looptender away summary [--id aw-7f3c] [--json]
looptender away history [--json]
```

The summary covers the loops in scope from the start of the absence to its end
(or now, while away), and is built only from records. It never reads a
transcript, a wake, a reply, a hold note or a brief, and shows no error text:
failures carry their structured reason code only.

| Part | Source |
| --- | --- |
| Needs you | each loop's current hold in `control.json` (held after a refusal or an account restriction, listed first; stop, paused, question, waiting for you, an episode or brief hold), a session waiting on a prompt in its own window (from the loop's `state.json`), and local enrollment requests waiting; and the [questions](#questions-for-your-return) agents queued |
| Checks, sends and failures | `runs.jsonl`: checks run, wakes and other sends that succeeded, and checks that failed, with their reason code; `max_sends` as the cap |
| Holds and controls | `runs.jsonl` control events, and checks that set a hold |
| Lanes | lane records started or settled in the window, with their state and outcome |
| Decided | Cortex journal entries with op `decision` in the window, by file and writer kind, from the Cortex memory of the scope's own project only, with the absence's id where the decision was recorded under it |

"All clear" means nothing needs you, nothing failed and every record was
read. A loop whose controls, state, lanes, log or configuration cannot be read
is named under "Could not read", and the heading says how many loops that is.
Lists are cut to their newest 50 rows.

A registered loop whose configuration cannot be read has no known project. With
a project scope, [the list from the start](#which-loops-were-covered-at-the-start)
decides whether it counts; one that is not listed counts as unread even when it
belongs elsewhere, and "All clear" does not show. Repair its configuration, or, if the loop is gone,
find its id with `looptender registry list` and drop it with `looptender
registry remove --id ID`. With loop scopes only, the name decides and other
loops are ignored.

Decisions come from the Cortex memory folder that Cortex itself registers for
the project's repository, never from a folder a loop's memory setting names.
The summary reads only plain folders and regular files there: a symbolic link
at any level, a FIFO, a device or a socket is listed under "Could not read"
instead of being followed or opened, and each file is read only up to its last
2 MiB.

Each journal file passes three checks, each for a case the others miss. The
`lstat` before opening keeps a FIFO, device or socket from being opened at
all, since opening one can block or have side effects. Opening with
`O_NOFOLLOW` (on Linux and macOS) refuses a link that appears between that
check and the open. Comparing the opened file with the checked one catches a
file swapped for another regular file in that gap. A summary that takes more
than 20 seconds is cancelled and left out, not left running.

## Progress bar

When a structured local progress record (`away/progress.json`) exists for the
absence, Looptender builds a segmented progress bar from it without network
calls or transcript reads:

- **Modes.** When the record names a `release`, each segment represents an item
  on that release's list (for example, `6 of 11 v0.6.0 items · +3`). Without a
  release list, each segment represents a pull request merged while away in
  merge order (`3 shipped`, or `1 shipped`). The bar is full only when every
  item is `verified_live`.
- **Four honest stages.** Each segment is `verified_live` (solid brand blue),
  `installed` (lighter blue), `merged` (diagonal blue hatching) or `todo`
  (neutral track):
  - `installed` is kept only for Looptender's own repository when the item's
    merge commit is verified present in the loops' running build; otherwise it
    downgrades to `merged`.
  - `verified_live` is kept only when a recorded live-evidence entry names a
    non-empty writer; agent writers are labelled explicitly (`agent: <writer>`),
    and a missing writer downgrades cleanly so nothing unverified claims
    `verified_live`.
- **Accessible and reduced-motion safe.** The plain-text `altText` and SVG
  legend carry the exact stage counts so meaning never relies on colour, with a
  vertical start-time divider separating pre-away items from items moved while
  away. Moved-while-away segments use a 360 ms fill with a 60 ms stagger that
  turns off completely under `prefers-reduced-motion` or when rendered with
  reduced motion enabled.
- **CLI and API.** `looptender away status`, `looptender away summary`, and
  `looptender back` print a compact `progress:` / `Progress:` line when
  progress data is present for the absence, and include `progress` in `--json`
  output. `GET api/v2/away` attaches optional `progress` when present,
  withholding item ids, labels, commits and writer names unless `?identifiers=1`
  is requested.

Status: fixture- and unit-tested only; live visual acceptance in Studio and
`--confetti` / `--demo` remain open.

## Studio

Studio's Away page and its "I'm back" button use the same steps through the
[Studio API](studio-api.md#away): going away is a person's step in their own
local Studio session, reviewed before it starts, with the same start notice and
presence rule; ending is open to any session. From Studio,
Quiet and Routine can be started; Extended starts at the command line only. The
review says when a start raises or lowers the level you are at.
A remote device cannot read or change away mode yet. The
chooser sets the digest cadence, and Studio lists the digests of the latest
absence.

## Records

The away state lives in Looptender's user state folder under `away/`, in a
private directory: `state.json` holds the current or latest absence,
`history.jsonl` keeps every version of every absence, `digests.jsonl` keeps
the digests sent, `progress.json` holds optional structured progress items for
an absence, and `queue.jsonl` keeps one line per queued question (the
away id, the loop, the time, the size and the digest of its text). The text is a
file of its own under `questions/`, private like the rest, removed by a later
question once its absence has been over for 30 days. All are plain files
owned by your account, so every limit here binds cooperative callers only,
as with claims; the design explains why that is enough for Quiet and Routine,
which add no authority that Looptender enforces, and not for Unleashed.
