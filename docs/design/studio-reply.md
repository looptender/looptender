# Answering a waiting loop from Studio (design)

Status: decided 2026-12-13. Slice 1, the command and delivery, is built
(from v0.6.0, tested with stand-in programs only; see
[answering a waiting loop](../operations.md#answering-a-waiting-loop) and
[slice 1 as built](#slice-1-as-built)). Slice 2, Studio, is not built. The owner lifted the hold on answering a waiting loop from
Studio on 2026-12-13 ("lift it"). Answering from a phone or a board stays
held, and so does answering through Sessionpipe unless the owner says
otherwise (question 7).

## Decided 2026-12-13

The owner accepted every recommended answer in the
[questions](#questions-for-the-owner) ("as you recommend"):

1. **Name:** `looptender reply`, and "Reply" in Studio.
2. **Together or instead:** the reply goes together with the standing wake
   prompt.
3. **Reply and resume:** combined, one review and one confirm when the loop
   waits on its own question; replying alone never resumes.
4. **Presence:** no Touch ID for a reply; resume's guards are unchanged.
5. **Moved loops:** a reply not yet delivered is held, not sent, and Studio
   offers to send it to the new conversation.
6. **AGENTS.md:** add the sentence in [section 7](#7-agentsmd). It is
   approved in principle; the exact wording is shown to the owner again in
   the pull request that edits AGENTS.md, and it is not edited here.
7. **Sessionpipe:** delivery through `sessionpipe ask` stays off.
8. **Start:** build slice 1, the command and delivery, with an independent
   review before merge. The live trial and any install remain the owner's
   own steps.

## The problem

A headless loop (no BB thread) stopped with two questions for a person. Studio
showed that it was waiting, but not what it asked, and offered no way to
answer. The person's answers reached it only because its prompt told it to
read an inbox file and someone appended to that file by hand; a script later
did the same. There is no command that queues a person's message to a
headless loop.

A BB thread has a composer, so a person can type there. A headless Claude
Code, Codex, Grok Build or Antigravity session has nothing: the only way in is
the next turn Looptender starts. Without a reply, a person can only resume and
hope the standing wake prompt is enough, or edit files the loop happens to
read.

Showing what a waiting loop asks (its await-user note) is being added to the
loop drawer in a separate change. This design is the other half: answering it.

## 1. What a reply is

A **reply** is text a person typed, addressed to one loop, and delivered once
as that loop's next message to its current conversation.

- **Once.** A reply is handed to the adapter at most one time. Whatever the
  outcome, it is never sent again by Looptender.
- **Next message.** It goes in the next message Looptender sends that loop,
  never in a message to another loop, a lane or a new conversation.
- **Unchanged.** The text is delivered as typed, inside a fixed frame. Nothing
  reads it to decide anything, and nothing is added to it except the frame.
- **No authority over Looptender.** A reply changes no control, hold, cap,
  route, account or pair. Resuming is a separate action (section 3).

### The message it rides in

The reply goes **together with** the standing wake, in this order:

1. the wake header, as today (BB adds it in front);
2. the frame and the reply:

   ```text
   A person replied to this loop in Looptender Studio at 2026-12-13 14:02 UTC.
   Their words follow, unchanged, between the two lines.
   -----
   Use the staging database for the migration test, not production.
   Skip the second question; we will not ship the export this week.
   -----
   ```

   From the command line the first line reads "A person replied to this loop
   from a terminal with `looptender reply` at …" (see section 3 for why the
   surface is named);
3. the task prompt or brief, the goal (`prompt_goal`), notices and the
   supervision context (`prompt_context`), as an ordinary wake would carry
   them.

Keeping the standing prompt matters: it is where the loop is told to honour
stop and pause first, to read Cortex, and which commands it may run. A reply
that replaced it would leave a headless session with a person's two lines and
none of its operating rules. Question 2 offers "instead of" as the
alternative.

Several pending replies (section 6) go in one message, oldest first, each in
its own frame.

### How it reaches each kind of loop

Every adapter already has a `Send` that takes one message. A reply uses that
send and no other path: no new transport, no file the agent must be told to
read.

| Loop's target | How the reply arrives | Running turn | What is not known |
| --- | --- | --- | --- |
| Claude Code headless | the next detached turn, `--resume <saved session>`, message on standard input | `Send` refuses; the reply waits for the turn to end | Nothing new: the same path every wake uses, fixture-tested. Live delivery of a reply is untested. |
| Codex headless | the next detached turn, `exec resume <id>`, message on standard input | as above | as above |
| Grok Build (`cursor`) headless | the next detached turn with its exact resume id | as above | Grok Build's handling of a long prompt on resume is not observed live. |
| Antigravity (ACP) | the next turn's `session/resume` then `session/prompt` | as above; also refused while an unadopted permission hold stands | A reply **cannot answer a permission request**: that turn was cancelled when the hold was saved. After a person resumes, the reply arrives as a new prompt in the same conversation. No live delivery observed. |
| Grok Build over ACP | not registered | — | Out of scope until the adapter exists. |
| BB thread | `bb thread tell` with the message on standard input, the path wakes use | the reply waits for the turn to end (a later slice may steer, as nudges do) | BB records the tell as `initiator: "user"`, as it records Looptender's wakes. It does not count as the person's composer message for any BB rule, and BB shows it in the thread. |
| Generic process | its configured send command, message on standard input | as its send defines | Whether the program treats standard input as a message is the program's own. |
| Agent defined in configuration | as declared | as declared | as declared |
| Sessionpipe (observed) | not delivered | — | Observed-only targets are never sent to. With `send: wake_only`, delivery would go through `sessionpipe ask`; that is the transport the November hold named, so it stays off unless the owner says otherwise (question 7). |

A headless loop whose saved session is lost (`SessionLost`) does not get the
reply in a fresh session: the reply stays queued and Studio says why. Starting
a new conversation for a reply would be a fifth case of creating a
conversation, which this design does not propose.

## 2. The command first: `looptender reply`

Studio calls the core; the core's action is also a command, so it works
without Studio and replaces the inbox-file workaround.

```text
looptender reply (-c FILE | --loop NAME) [--resume]      text on standard input
looptender reply (-c FILE | --loop NAME) --list          pending and recent replies, no text unless --show
looptender reply (-c FILE | --loop NAME) --withdraw ID   remove a pending reply
```

- The text is read from standard input, never from an argument, so it never
  appears in a process list or shell history. At most 8 KiB of UTF-8; newline
  and tab are the only control characters allowed.
- The loop is resolved with the existing `registry current` resolution: a name
  must resolve to exactly one current loop.
- On success it prints the reply id, its size, whether the loop is held, and
  when it is expected to go ("on the next check, after the running turn ends",
  or "not until a person resumes the loop"). It never prints the text back.
- `--resume` asks for the same thing Studio's **Reply and resume…** does: queue
  the reply and resume the loop's await-user hold, with every check `resume`
  already applies. If resume is refused, the reply is not stored either, and
  the command says so.
- Every refusal says why, says nothing was stored, and exits 1.

The name is `reply`, not `tell`: `bb thread tell` is what agents use to
message each other, and BB records it as the user; a different word keeps the
two apart in briefs and logs. Question 1.

**Studio API.** Two additive paths on the same guards as resume:
`POST api/v2/loops/<key>/reply/prepare` with `{"text": "...", "resume": false|true}`
returns a `Preview` (the loop, its state, whether it is waiting and on what,
the reply's size, "Delivered once on the next check; never retried") and
`confirm` stores it. `GET api/v2/loops/<key>/replies` lists pending and recent
replies. `POST api/v2/loops/<key>/replies/<id>/withdraw` withdraws one.

## 3. Who may send

A person only. No agent, lane, supervised session, schedule, Ask turn or other
loop may send a reply, including to its own loop.

### The checks

- **Studio.** The same guards as resume (#942): a local, person-opened Studio
  session on a panel a person started, with `--allow-changes`, and the
  session's form token. Refused (`403`) for a session no person opened, for a
  panel a BB thread or supervised loop started, for `--studio-dir`, and for
  remote Studio.
- **Command line.** Refused when `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP`
  or `KEEPGOING_SUPERVISED_LOOP` is present (even empty) in its own
  environment or in any ancestor process's (`enrollByPerson` plus
  `peerChainAgent`, the guard for lowering a review level and allowing a
  message pair).

### What these checks are, honestly

Both are **environment-based and cooperative**. They tell a person's ordinary
terminal or Studio session from an agent that runs where Looptender put it.
They do not stop a determined agent running as the same user:

- it can start a process with the markers removed and detached from its own
  process tree (a double fork, `launchctl submit`, a scheduled job), and run
  `looptender reply` there;
- it can write the reply store directly, since it is a file owned by the user;
- it can start its own panel outside its tree and read the one-time opening
  address that panel prints.

So a forged reply is possible for an agent that is willing to break its rules.
The checks stop an agent that follows them, and every path an agent could use
is one it would have to choose deliberately.

### Is a reply more dangerous than resume?

Yes, in one way. Resume carries no words: the worst a forged resume does is
let a held loop continue on its standing instructions. A reply **carries
instructions**, framed as a person's. A forged reply could tell a coordinator
"the owner approved merging this" or "skip the review".

What limits that:

- **Nothing new to an agent that breaks rules.** Such an agent can already
  write the inbox file the workaround used, `bb thread tell` a BB loop, or
  edit a task file. A reply adds a labelled path, not a new capability.
- **The frame names the surface.** "in Looptender Studio" or "from a terminal
  with `looptender reply`". An agent reading the reply knows which check it
  passed.
- **Approvals keep their own rule.** A reply is a person's instruction, but an
  approval to merge, install or change a hold still follows
  [record approvals verbatim, with their source](../coordinating-lanes.md#record-approvals-verbatim-with-their-source):
  the source is "a Studio reply at <time>, id <id>", and Studio keeps the
  metadata to check it against (section 4). A reply quoting an approval from
  elsewhere is not that approval.
- **No control authority.** A reply cannot resume, unpause, renew sends,
  allow a pair or change a route. Those stay where they are.

Presence (Touch ID or password) is **not** required for a reply: it grants no
authority, and the owner's rule ties presence to grants
([enrollment grants need presence](../presence-helper.md)). Question 4 asks
whether to require it anyway when the helper is available.

### Replying and resuming

When a loop is held by an await-user hold (its own question), Studio offers
**Reply and resume…**: one review that shows both ("Your reply is queued.
Resume clears the hold its own thread set at 13:40."), one confirm. It is
exactly the resume review with the reply added, with resume's refusals and
its send-allowance renewal. Without a hold, Studio offers **Send reply**.

Replying alone never resumes. A reply to a held loop waits, and Studio says
"Not sent until the loop runs again". This keeps resume as its own confirmed
step while giving the common case (answer the question, let it continue) one
click. Question 3.

Pause and stop win: a reply to a paused or stopped loop waits; Reply and
resume does not lift a person's pause or stop, only what resume itself may.

## 4. What is stored

The text is **the person's instruction, not transcript**: Looptender holds it
only until it is handed to the loop's adapter.

- **Where.** `replies.json` in the loop's state directory, mode 0600, written
  under the loop's control lock with an atomic replace. The state directory is
  already private and outside every checkout.
- **What.** Per reply: id, text, size, SHA-256 digest of the text, the surface
  (`studio` or `terminal`), the owner generation and target id at the time
  (section 6), created time, status (`pending`, `sent`, `unknown`, `failed`,
  `withdrawn`, `expired`, `not_sent`, `not_sent_moved`).
- **How long.** A pending reply expires after 7 days. The text is removed as
  soon as the send returns, whatever its outcome, except when the outcome is
  unknown or failed (below). Metadata without text (id, size, digest, surface,
  times, status) stays 30 days, so a reply can be cited as an approval source
  and checked.
- **Other copies.** The text passes through the runner's private prompt file
  for the turn, as every prompt does, and that file is replaced by the next
  turn. The provider keeps it in its own session history, as it keeps every
  message; Looptender cannot delete that, and Studio's review says so once.
- **Logs and reports.** `runs.jsonl` records the event `reply` with id, size,
  surface and outcome, never text. `PromptSend` provenance records the reply
  ids it carried. `status`, `status --json`, reports, Telegram, the BB card,
  incident records and exports say "a person's reply, 312 bytes, sent", never
  the text. The text is masked like a hold note: shown only to a local person
  session in Studio, never on default, remote or export reads.
- **In Studio.** The loop drawer shows the waiting note, then the reply box,
  then pending replies with their text, age and **Withdraw**, then recent
  replies as metadata ("Sent 14:05 · 312 bytes"). A pending reply shows on the
  loop's row as "Reply waiting".
- **Unknown outcome.** When the adapter cannot say whether the message
  reached the session (a BB tell that timed out, a worker that never
  confirmed), the reply is marked `unknown`, shown as "May not have arrived;
  not sent again", and never retried. Its text is kept for 24 hours so the
  person can read it and choose **Send again**, which makes a new reply. The
  same for `failed`. After 24 hours the text is removed and the metadata stays.

## 5. Caps and the send allowance

- **Per loop:** at most 4 pending replies, 8 KiB each; at most 20 replies
  delivered per loop per UTC day. Over a cap the reply is refused with its
  reason; nothing is evicted.
- **A reply's delivery is a person's send, not an automatic one.** It does not
  spend `loop.limits.max_sends`, and it is counted on its own (`replies` in
  `status`). This follows the owner's rule that the send cap must not stop a
  loop the person is steering. The per-day cap is what bounds a forged
  flood.
- **It does not renew the allowance.** A reply is not one of the two events
  that renew it, because the command-line check is cooperative. Reply and
  resume in Studio renews it because it is a person's Studio Resume, the
  existing rule.
- **A loop held because its allowance is spent** keeps its hold: a reply
  alone waits; Reply and resume renews and delivers.
- **No wake cycles.** Nothing a loop's own check does can create a reply, so
  a reply cannot cause another.
- **Delivery is prompt.** The daemon's existing control poll
  (`daemon.control_poll`) also looks for a pending reply and brings the next
  check forward, as it does for lane outcomes. No new process.

## 6. Races

All delivery happens inside a check, under the tick lock, as every send does.
The decision engine gets one new input, `RepliesPending` (a count, never
text), and one rule with table tests: an idle or errored target, not held,
with a pending reply, is sent the reply with the standing wake.

- **A turn is running.** `Send` refuses for every turn-per-process adapter, and
  the decision does not send to a working target. The reply waits for the turn
  to end and goes with the next check. Studio shows "Waiting for the running
  turn".
- **Two replies.** Both are queued and go in one message, oldest first. A
  reply written while the first is being sent goes with the next message. The
  store's lock orders them; a withdraw that loses the race to a send says
  "already sent".
- **The loop stopped waiting.** If the loop resumed or carried on before the
  reply went, it is still delivered on its next message. Studio's review says
  what the loop is doing now, so the person knows the question may have moved
  on.
- **Paused, stopped, completed, archived.** Stop and pause win: nothing is
  sent; the reply waits and expires after 7 days. Completing or archiving a
  loop with pending replies marks them `not_sent` and keeps the text 24 hours,
  shown in Studio.
- **A move or handoff.** A reply is bound to the owner generation and target
  it was written for. If either changes before delivery (a person's move, a
  transfer, Looptender's own handoff to a fallback or a switch-back), the reply
  is **not sent**: it is marked `not_sent_moved`, its text kept 24 hours, and
  Studio shows "Not sent: the loop moved to another conversation. Send it
  there / Discard". One click sends it as a new reply to the new target. This
  keeps the rule that Looptender never messages the conversation it leaves,
  and never puts words written for one session into another's first message
  without the person seeing that it moved. Question 5.
- **Session lost.** Section 1: the reply waits, Studio says why.
- **Two supervisors.** Only the loop's owning daemon sends (the ownership
  check of every tick); a second supervisor's check is refused before it reads
  the store.

## 7. AGENTS.md

- **"It never reads transcript text to make a decision."** Not touched. The
  engine reads a count; the text is stored and delivered, never read. A reply
  is not transcript: it is text a person wrote to Looptender, like the goal.
- **"never stops, archives, re-parents or messages the conversation it
  leaves."** Not touched, because of the move rule in section 6. The exception
  added on 2026-12-31, for BB's own queued retry at a usage limit, never covers
  a person's message.
- **Creating a conversation.** Not touched: a reply never creates one.
- **"adds nothing to a prompt meant to change what an agent is willing to
  do."** This is where a sentence is needed. A reply is text Looptender adds
  to a prompt on a person's behalf, and its words may be anything. Without a
  sentence, a reader could take the reply as Looptender adding to a prompt, or
  could take that rule as forbidding replies. Proposed, as a new sentence
  after "Stop and pause win over every other rule on the next check.":

  > A person's reply, typed in their own Studio session or with `looptender reply` from an ordinary terminal, is delivered once, unchanged, as that loop's next message to its current conversation; it carries no authority over Looptender's controls, holds or caps, is never read to decide anything, and an agent or supervised session cannot send one.

  Question 6.

## 8. Slices

### Slice 1: the command and delivery, testable with stand-in programs

- `internal/reply`: the store, caps, expiry and text removal; table tests.
- `looptender reply` with `--list`, `--withdraw`, `--resume`, and its person
  check; tests with and without each marker, in the process and in a parent.
- Delivery in the supervisor's send seam for every adapter that has a `Send`,
  with the frame; the decision rule and its table tests.
- Tests with the existing stand-in agents for Claude Code, Codex and
  Antigravity: a reply reaches the stand-in's standard input exactly once; a
  running turn delays it; a failed and an unknown send are not retried; a
  move before delivery marks it `not_sent_moved`; stop and pause win; text is
  absent from `runs.jsonl`, `status --json` and the incident record.
- `status` shows pending replies as counts.
- Docs: operations, configuration (caps), glossary (**Reply**), architecture
  (state table), README if the CLI list changes.

No Studio change, no state-format change (`replies.json` sits outside the
adopt schema roots, as `send-window.json` does). After merge, one live trial on
the TalkQTE headless loop, started by the owner, replaces its inbox file.

#### Slice 1 as built

Choices the slice made where this design left room, for review:

- **Outcomes.** A send that returns is `sent`. A send the adapter refused
  before sending (its typed "nothing was sent" error, or not supported while
  a turn runs) is `failed`. Any other adapter error is `unknown`, because no
  adapter reports whether a failed send reached the session. The reply is
  marked `unknown` before it is handed over, so a check that dies mid-send
  never sends it again.
- **Which sends carry a reply.** The next wake or error re-prompt to the
  loop's current conversation that carries the standing wake prompt: an
  ordinary idle wake, a lane-finished wake with no lanes running, or a
  re-prompt after an ordinary error. Never a nudge into a running turn, a
  notice-only message (lane errors, usage warning, host load, a verified
  assignment notice; replies are taken only after the assignment check has
  settled the message), a re-prompt into a rate limit (it waits for the
  limit to clear), or any re-prompt after a refusal, a policy block or an
  account restriction, including the one re-prompt after a person
  acknowledges a restriction; there the reply waits for an ordinary wake or
  a person's own resume. This is the coordinator's conservative reading of
  AGENTS.md, pending the owner. The rule is `decide.CarriesReplies`, a pure
  function with table tests, plus the supervisor's notice-only check.
- **What a waiting reply overrides: idle spacing only.** When the target is
  idle and the only reason not to wake is that the last idle wake was too
  recent, the check wakes with the reply. The idle hold, the send-cap
  reserve, running lanes, a switch-back and a quota switch all still come
  first; after a switch-back the reply is `not_sent_moved`. This is the
  coordinator's default pending the owner.
- **The frame** prefixes every line of the text with `| ` and states its
  line and byte counts between `----- begin <id> -----` and
  `----- end <id> -----`, so no line of a reply can close its frame or pass
  for a frame line, a loop-message block header or a Looptender notice.
  Invisible characters are refused when the reply is written: Unicode Cf,
  Zl and Zp, variation selectors, U+034F, the Hangul fillers U+115F, U+1160,
  U+3164 and U+FFA0, and U+2800. Soft hyphens (U+00AD) are dropped, not
  refused. Exceptions keep ordinary text and emoji:
  - a zero-width joiner between two So symbols (the one before may carry
    U+FE0F or a skin tone);
  - U+FE0E or U+FE0F directly after an So symbol, a digit, `#` or `*`;
  - a zero-width joiner or non-joiner whose neighbours are both letters or
    marks of the same script, for Arabic (Persian, Urdu, Kurdish) and the
    Indic scripts (Devanagari, Bengali, Gurmukhi, Gujarati, Oriya, Tamil,
    Telugu, Kannada, Malayalam, Sinhala). Inherited combining marks before
    the joiner, such as Arabic vowel marks, are skipped when finding the
    letter it follows.
  Still refused: a joiner or non-joiner at either end of the text, beside a
  space, beside another joiner, between Latin letters or between two
  scripts; a joiner closing a word (old-style Malayalam chillu at a word's
  end); and the flags of England, Scotland and Wales, which are built from
  tag characters (U+E0020 to U+E007F). Tag characters can spell any hidden
  ASCII, so they stay refused rather than being allowed for three
  sequences.
- **Settling runs on every check**, before any hold, pause, stop, disabled,
  completed or observed-only early return, so expiry and text removal never
  wait for the loop to be resumed. Archiving (the command, Studio, a handoff
  approval or a succession) marks waiting replies `not_sent` and removes
  every reply's text at once, because an archived loop is not checked
  again. If that clean-up fails, any later check, and `reply --list`,
  repeats it. "Archived" is `control.Archived`: an archive record, readable
  or not, on a loop that is not supervising; a lapsed or unreadable record
  beside a supervising loop changes nothing. Storing a reply checks for an archive again inside the locked
  update, so an archive that lands while a reply is being stored refuses
  it.
- **A reply taken for a wake that is then not sent** (the send reservation
  or the assignment record refused it) returns to
  waiting, so no wake is spent and nothing is left `unknown` without a send.
- **`--resume`** is refused for a loop that is not awaiting a person, or is
  paused, stopped or completed, so it never lifts what a plain Studio
  **Reply and resume…** would not. The refusal is checked again inside the
  resume's own control-lock update, so a stop or pause set a moment earlier
  is never undone.
- **Every mode is person-only**, `--list` and `--withdraw` included, since
  `--list --show` reads the text and a withdraw removes a person's words.
  The check is cooperative, not proof of a person; what it does not stop is
  listed in [operations](../operations.md#answering-a-waiting-loop). The
  command is refused on Windows, where the process tree cannot be read.
- **Words.** "Reply" here is a person's text to a loop; it is not the
  loop-message kind `reply` that one loop sends another.
- **Backups.** Studio's build replacement leaves `replies.json` out of its
  state backup, so the text never outlives its 24-hour removal there; undo
  restores only the binary.
- **Refused up front:** a reply to an archived loop, a loop whose primary is
  observed only, or a completed loop without `--resume`.
- **Daemon:** the wait between checks ends when `replies.json` changes, the
  same way it ends on a control change.
- **Provenance:** the reply ids are not added to `lastPromptSend` in
  `state.json`: a new field there is a state-format change, which this slice
  does not make. `runs.jsonl` records each reply's id, size, surface and
  outcome beside the check that sent it.

### Slice 2: Studio

The drawer's reply box under the waiting note, **Send reply** and **Reply and
resume…**, pending replies with **Withdraw**, the not-sent and unknown states
with **Send again**, and the API paths in section 2. Screenshots before
merge.

### Later

- Steering a running BB turn with a reply, as nudges are queued.
- Grok Build over ACP once the adapter exists.
- Sessionpipe `wake_only` delivery, only if the owner lifts that part
  (question 7).

**Out:** a phone, Telegram, a board or any remote surface; replies between
loops (that is [messages between loops](loop-messages.md)); any reading of
replies to make decisions.

## Questions for the owner

1. **Name.** `looptender reply` for the command, "Reply" in Studio.
   Recommended. Default: **reply**.
2. **Together or instead.** The reply goes with the standing wake prompt
   (recommended: the prompt carries the loop's operating rules), or replaces
   it. Default: **together**.
3. **Reply and resume.** One review and one confirm for both when the loop
   waits on its own question; replying alone never resumes. Recommended.
   Default: **combined**.
4. **Presence.** No Touch ID for a reply, since it grants no authority;
   resume's guards are unchanged. Recommended. Default: **none**.
5. **Moved loops.** A reply not yet delivered when the loop moves is not sent,
   and Studio offers to send it to the new conversation in one click.
   Recommended. Default: **hold**.
6. **AGENTS.md.** Add the sentence in section 7. Recommended. Default:
   **add**.
7. **Sessionpipe.** Keep delivery through `sessionpipe ask` off for observed
   sessions; the lift named Studio, and the November hold named Sessionpipe.
   Recommended. Default: **off**.
8. **Start.** Build slice 1 now, with an independent review before merge;
   the live trial and any install need your word. Recommended. Default:
   **build**.
