# Messages between loops

Status: decided on 2026-12-12 (see [questions for the owner](#questions-for-the-owner)); the first slice is built ([#1063](https://github.com/looptender/looptender/pull/1063)), slice 2 is not started. Target: v0.6.0 at
the earliest (see [release](#release)). A smaller [first slice](#first-slice-for-a-coordinator-without-bb)
can come sooner, for a trial coordinator that runs without BB.

The owner asked on 2026-12-12: "do supervisors / coordinators have a way to
cross communicate?" and then "shouldnt we add a supervisor to supervisor?".
Today one loop's agent reaches another only through BB's `bb thread tell`. A
coordinator on a route without BB (headless Claude Code or Codex, an ACP agent)
can neither send to another loop nor hear from one. This note lists what
exists, proposes a message that Looptender carries from one loop to another on
every adapter, argues the alternative of not building it, and ends with the
questions only the owner can answer.

Words follow the [glossary](../glossary.md): a **loop** is a goal under
supervision, a **coordinator** is a role a loop's conversation plays, a
**lane** is a child conversation. Examples use fictional loops
`example-app · release prep` (A) and `example-api · billing` (B).

## What exists today

Every path by which one loop's agent or records reach another, as the code is
on `main`:

| Path | Who carries it | What crosses | Works without BB | Bounded by Looptender |
| --- | --- | --- | --- | --- |
| `bb thread tell <thread>` between coordinators | BB | free text, delivered as a new turn on the other thread, shown as `[bb message from thread:…]` | no | no: Looptender neither sees nor counts it |
| BB parent notifications | BB | a lane's final response, reported to its parent thread by BB | no | no |
| `registry current --thread` ([coordinating lanes](../coordinating-lanes.md#callbacks-that-outlive-a-handoff)) | Looptender, read-only | the current thread of a named loop, so a callback can address it; the send is still `bb thread tell` | resolves without BB, sends only with BB | it sends nothing |
| Looptender lane wake lines ([native lanes](../native-lanes.md)) | Looptender | one fixed line per finished lane to its own parent loop, never the lane's output (`internal/supervise/nativelanes.go`) | yes | yes: rides the parent's ordinary idle-wake gates |
| BB lane recovery, child-error notices | Looptender | counts and typed state of a loop's own lanes (`internal/supervise/lanes.go`) | no | yes |
| `peer_overdue` in `inbox.jsonl` ([operations](../operations.md)) | Looptender | a structured notice that a peer loop's checks stopped, sent as a report to a person, never to an agent (`internal/supervise/peer_overdue.go`, `internal/inbox/inbox.go`) | yes | yes: one per episode, 24-hour cooldown |
| Shared Cortex memory and the shared rules record ([Cortex recall](../cortex-recall.md), [shared rules record](../shared-rules-record.md)) | files; Looptender delivers a pointer line in wakes | durable records, read when an agent reads them | yes | yes, but nothing is delivered except the pointer |
| Cortex obligations with `fireOn` ([obligations](../cortex-obligations.md)) | `cortex due` | an obligation put in front of an agent when its cue fires | yes | yes; it fires inside the loop that reads that memory |
| Studio and the panel | Looptender, read-only | every registered loop's status for a person (`dock_view.go`, Studio snapshot) | yes | it sends nothing |

The fleet controller the owner approved on 2026-12-01 is not a package in the
code. The pieces of it that exist are separate: load admission
(`internal/admission`), the cross-loop account-use summary
(`internal/accountuse`), the shared inbox with its one kind `peer_overdue`
(`internal/inbox`), `registry current` (`cmd/looptender/current_loop.go`), and
Studio's bulk pause and stop for a person (`cmd/looptender/studio_s5_test.go`).
None of them carries anything from one loop's agent to another loop's agent.

Two rules already shape any design. Every automatic wake starts with
`prompt.WakeHeader`: "Automatic looptender wake for loop X: not a new
instruction from a person and not an approval." And option 3 of the callbacks
section of [coordinating lanes](../coordinating-lanes.md#callbacks-that-outlive-a-handoff)
rejected Looptender delivering a callback to another conversation, because
Looptender never messages a conversation that is not its loop's own.

## Proposal: a loop mailbox

The recommendation. One loop's agent leaves a short message for another loop.
The sender never sends anything to the other conversation. The recipient's
own supervision delivers it, into its own conversation, at a wake it is already
allowed to send, under its own controls and caps. That keeps the existing rule
intact: Looptender only ever sends to a loop's own conversation.

### Addressing

- An agent sends with `looptender messages send -c <own config> --to <loop>
  --kind request|reply|notice [--reply-to <id>]`, body on standard input. The
  same operation is offered as an MCP tool beside `cortex_recall`, for agents
  whose sandbox cannot write outside their workspace.
- `--to` takes a loop name or registry ID, resolved at send time with the same
  rules as `registry current`: it follows handoffs, transfers, successions and
  successor declarations, and refuses when the answer is ambiguous, pending,
  broken, a cycle or archived. A thread ID is never an address.
- The sender is the loop named by `-c`, and the caller must be that loop's
  owner by the existing checks: the owner BB thread (`BB_THREAD_ID`), or, off
  BB, the loop's own headless session (`LOOPTENDER_SUPERVISED_LOOP` naming the
  loop's state directory, set by `markSupervised` in
  `cmd/looptender/holdclear.go`). Like every ownership guard this is
  cooperative, not authentication.
- One device only. A loop on another device is out of scope until devices are
  enrolled into a fleet (roadmap P9, H1 to H10); a relay would carry it then.

### Storage

The first slice stores messages differently from this proposal: see
[what it stores](#first-slice-for-a-coordinator-without-bb).

- One mailbox per recipient registration under the per-user state directory:
  `messages/<registration id>.jsonl`, with its own lock `messages` (added to
  `migrateLockNames`). The sender writes only there; it never opens the
  recipient's `control.json`, `state.json` or configuration.
- A record holds: ID, sender and recipient (registration ID and display name),
  kind, optional reply-to ID, sent time, body, and its state (`queued`,
  `delivered`, `read`, `expired`, `withdrawn`) with times.
- Bounds: body at most 2 KiB of UTF-8 without control characters, at most 32
  queued messages per recipient and 256 KiB per file. Over a bound the send is
  refused and the sender is told; a queued message is never evicted.
- Mode 0600, outside every repository. A body never enters reports, webhooks,
  Telegram, incidents, `runs.jsonl` or `status`; those carry counts only.
- A queued message expires after 7 days. A successor loop reads its
  predecessors' mailboxes, which it knows from `continued-from.json`.

### Delivery

**Riding the next wake** is the default. When the recipient's check is about to
send a wake it would send anyway (an idle wake, a nudge, a lane notice), it
adds one fixed line per queued message at the single send seam, after the wake
header, as the Looptender lane notice does:

```text
Message from loop example-app · release prep (another agent, not a person, not an approval), request msg_3f2a: looptender messages read -c /private/example-api/looptender.yaml msg_3f2a
```

The body is not in the wake. The agent reads it with `messages read`, which
prints it inside the same framing and marks it `read`. The pointer keeps a
message from being re-read in every later wake's context, and keeps the wake
text a fixed shape that no other agent can write.

**Causing a wake** is a separate opt-in per directed pair (see
[safety](#safety)). It lets a queued message make the recipient's next check
send a wake that it would otherwise have withheld because of `idle_spacing` or
because the recipient's lanes are working. It never wakes a held loop, never
bypasses the operating window, the admission level, a limit wait, the error
rules or the minimum spacing below, and it is counted as an automatic send.

The decision engine gains typed inputs only: the number of queued messages, and
whether one of them is eligible to cause a wake under the pair caps. It never
reads a body. The rule is pure and gets a table test like the others.

### Studio

- The loop page gets a **Messages** section: received and sent, with sender,
  kind, time and state. Bodies show only when a person opens one, the way
  identifiers are withheld on default reads.
- Settings gets **Loop pairs**: each directed pair, whether it may cause a
  wake, its daily cap and today's count, with Allow and Withdraw.
- A message is never a Needs you item: it is not addressed to a person.
- A person can expire a queued message or every message between a pair.

## Alternative: do not build; use Cortex records and the fleet pieces

Argued as strongly as it can be.

A loop that needs something from another project writes a `lane_obligation`
record with a `fireOn` cue into a shared Cortex records file the other
coordinator reads, and tells the person through the existing inbox if it is
urgent. `cortex due` puts the obligation in front of the other agent when its
cue fires. Callers on BB keep using `bb thread tell` with `registry current`.

For it:

- Nothing new on the wake path, no new storage, no new authority surface, and
  no change to the rule that Looptender messages no conversation but its loop's
  own. Every route that can run a shell command already reads Cortex.
- Cortex is the cross-provider memory agents are asked to consult first, and
  the index plus search is its measured
  [default delivery](../cortex-recall.md#default-delivery-the-index-plus-search).
  Requests between projects are often durable obligations anyway, and
  a mailbox message that matters would have to be copied into Cortex later.
- Volume is low: a few requests a day between coordinators, and all live
  coordinators are on BB today.

Against it:

- A record is not a conversation. There is no delivery or read state, no reply
  link, and the sender cannot tell whether it arrived.
- Nothing wakes anyone. A cue only fires inside a turn that is already
  running, and [the pilots](../cortex-obligations.md) found obligations acted
  on in 0 of 8 sessions without one.
- Writing into another project's memory crosses an ownership line: each
  project's memory has one maintainer, and others propose instead of editing.
- It does not close the gap the owner asked about: a coordinator on headless
  Claude Code or Codex still cannot reach a BB coordinator or be reached, and
  `bb thread tell` between BB coordinators stays uncapped and invisible to
  Looptender.

Recommendation: build the mailbox in two slices. Slice 1 is ride-only: no
message can cause a wake, so it adds no sends and no cycle can form. Slice 2
adds wake-causing pairs after slice 1 has been used by real coordinators.

## Safety

Each rule in [AGENTS.md](../../AGENTS.md#engineering), answered:

- **Never a person's instruction, no authority.** Every delivered line and
  every `messages read` output carries the fixed framing "another agent, not a
  person, not an approval", after the wake header that already says the same
  of the wake. The [approval rules](../coordinating-lanes.md#record-approvals-verbatim-with-their-source)
  apply unchanged: an approval quoted inside a message is not a source. No
  command takes a message as a caller identity.
- **Cannot resume, unpause, renew sends, change routes or accounts, or lift a
  hold.** The `messages` command has five verbs (`send`, `read`, `list`,
  `allow`, `withdraw`) and runs no control update. A message is neither of the
  two events that [renew the send allowance](send-allowance-renewal.md) (a
  transfer to a new owner generation, a person's Resume in Studio), and the
  renewal by message that #976 left off is for a person's typed BB message
  only. A recipient agent that reads "please resume" has exactly the authority
  it had before: self-resume stays limited to the owner thread's own hold.
- **Stop and pause win.** The recipient's check handles a stop and returns on
  a hold (steps 3 and 4 of a tick) before any message is looked at, so a held
  loop receives nothing and its messages stay queued or expire. A sender whose
  loop is paused, stopped, disabled or awaiting a person is refused at send.
- **Capped and spaced; no wake cycle.** Riding adds no send. For a pair allowed
  to cause wakes: at most W wakes per UTC day for that directed pair (default 4,
  at most 12), and at most one message-caused wake per 15 minutes for a
  recipient, whoever sent it. The bound: two loops sending to each other cause
  at most 2W wakes a day (8 by default), however many messages they exchange;
  n loops with P allowed directed pairs cause at most W·P a day, and no
  recipient more than 96. Every one is also an automatic send inside the
  recipient's `max_sends` window, and when that is spent the loop holds for a
  person. Messages over a cap are not dropped; they ride the next ordinary wake.
- **Opt-in per loop pair.** Directed pairs that only ride wakes, granted with
  `messages allow --from A --to B` from an ordinary terminal, with the guards
  of #942: refused with `BB_THREAD_ID` or a
  supervisor marker present, and in a Studio session a supervised process
  started. Withdraw is open to anyone, never prompts, and takes effect on the
  next check. Without a grant, a send to that loop is refused.
  That terminal check is cooperative and is not enough for a pair that may
  cause wakes, which only Studio's Allow with the person's presence confirmed
  may grant: see [the terminal check](#the-terminal-check-does-not-prove-a-person).
- **Nothing reads transcript text.** The supervisor never parses a body; the
  engine reads counts and pair caps. The body is text one agent wrote for
  another, stored and shown, like the goal text a wake already carries. No
  conversation's transcript is read to decide anything.
- **Nothing created or started.** Delivery uses the recipient's existing send
  to its existing conversation. No conversation is created, no supervisor or
  service is started, and a recipient with no running supervision just keeps
  its messages queued. This is not a fifth case of creating a conversation.

## Cost

- **Sender.** One tool call inside a turn it is already running. No send is
  counted on the sender's loop.
- **Riding.** No send. About one line per message in the recipient's wake, then
  the body (at most 2 KiB, roughly 500 tokens) once, when the agent reads it.
  After that the body stays in the recipient's context until the provider
  compacts it, and every later turn re-reads it. Context carried across calls
  is what a coordinator's turns cost (see
  [coordinating lanes](../coordinating-lanes.md#keep-nesting-shallow)).
- **Causing a wake.** One automatic send on the recipient, counted in its
  `max_sends` window like any other, and a full turn at the recipient's context
  size. For a large coordinator that is the expensive part, which is why it is
  opt-in, capped per pair and spaced.
- **Effect on `max_sends`.** A message never renews the allowance and never
  refunds a send. Near the cap, where [idle wakes that changed nothing go
  first](send-allowance-renewal.md#near-the-cap-idle-wakes-that-changed-nothing-go-first),
  message-caused wakes are withheld first as well, and their messages ride.
- **Compared with today.** A `bb thread tell` between coordinators already costs
  a full turn on the recipient and is counted nowhere. Moving that traffic onto
  pairs that ride by default should cost less, not more; this is a claim to
  measure in slice 1, not a measured saving.

## What each adapter needs

Receiving uses the adapter's existing send of a wake. Sending needs the agent
to run the command or the MCP tool, and the sender to be identified as the
loop's owner.

| Adapter | Receive | Send | Missing |
| --- | --- | --- | --- |
| BB | yes: the wake through `bb thread tell`, as today | yes: owner `BB_THREAD_ID` | nothing for slice 1. A message-caused wake must keep BB's child-work and pending-input rules. Agents' own `bb thread tell` stays a side channel Looptender cannot see. |
| Claude Code (headless) | yes: the next turn's prompt on stdin | yes: `LOOPTENDER_SUPERVISED_LOOP` in the turn environment | the command allowed under the loop's `permission_mode`, or the MCP tool. Every caused wake is a new headless turn, since there is no running turn to queue behind. |
| Codex (headless) | yes: as Claude Code | yes: the same marker | `messages send` writes outside the workspace, which Codex's sandbox refuses; the MCP tool, served by looptender outside the sandbox, is needed. |
| ACP agents | no generic ACP route is registered; Antigravity is the one ACP adapter | not yet | a registered ACP adapter. ACP has no field to mark a prompt block as coming from another agent rather than the user; if implementation confirms that gap, it is reported upstream to ACP. |
| Antigravity | yes: inside `session/prompt` | yes, with the marker | the agent's shell call can raise a permission request, which holds the loop for a person; the MCP tool, or a pre-approved command, is needed. |
| Grok Build (`cursor`) | yes: stdin | yes, with the marker | structured errors and limit detection. A caused wake that fails is `unknown`, so pairs may not cause wakes for it until those exist. |
| Sessionpipe | observed sessions receive nothing; `wake_only` sessions receive riding messages | no | no sender identity. |
| Generic process | yes, through its send command | only if its sessions carry the marker | no sender identity by default. |

## Release

v0.6.0 at the earliest. The owner chose to go straight to v0.5.0 and its scope
is being settled in its own draft decision PR, so this should not widen it.
The mailbox also depends on work not yet landed: send-allowance renewal (#976),
which decides how message-caused wakes count near the cap, and the non-BB
coordinator's local claim, which identifies a headless sender. Slice 1
(ride-only) fits v0.6.0; slice 2 (wake-causing pairs) follows once slice 1 has
been used, in v0.6.0 or later. The [first slice](#first-slice-for-a-coordinator-without-bb)
is narrower and needs neither dependency: it adds no wake and no send. It can
land on `main` and be installed as a candidate build for the trial before any
release, without widening v0.5.0's scope unless the owner says so.

## First slice, for a coordinator without BB

The owner, 2026-12-12, on keeping a headless trial coordinator in touch with
the Looptender coordinator: "if we have to add supervisor to supverisor first
then thats finee". This section is the smallest safe piece of the design above
that does that. It is separate from the rest and can be decided alone.

**What it does.** A loop's agent sends a short report to another loop and has
it delivered; the other loop's agent sends one back the same way. It works for
any loop whose agent can run `looptender` from a shell and whose supervision
can wake it: BB, headless Claude Code, and headless Codex where the sandbox
allows the write (below).

**As built.** Pull request #1063 built this slice; the
[operations guide](../operations.md#messages-between-loops) is the
description of what it does. The paragraphs below match it.

**What it stores.**

- `messages/box-<key>.json` under the per-user state directory, one per
  receiving loop, where the key is derived from the loop's state directory.
  Mode 0600, with its own lock `messages`. Each message: ID, sender and
  recipient keys and loop names, `kind` (`report` or `reply`), optional
  reply-to ID, sent time, body (at most 2 KiB of UTF-8, no control characters
  other than newline and tab), and state (`queued` or `delivered`, that is
  carried and not yet read). A read message is removed, and so is any message
  7 days after it was sent.
- Caps, each refusing the send and evicting nothing: 32 queued and 64 carried
  but unread per receiving loop, 20 sends per directed pair per UTC day, and a
  mailbox of at most 256 KiB, where a new message is refused when it would
  leave less room than every message needs to change state later. A change of
  state is never refused for size.
- `messages/pairs.json`: the allowed directed pairs, each with what allowed it
  and when.
- Nothing in any loop's `control.json`, `state.json`, `sends.json` or
  configuration, except `loop-messages.json` in the loop's state directory,
  which records only that the mailbox could not be read or written. Bodies
  never go into reports, webhooks, Telegram, incidents, `runs.jsonl` or
  `status`, which show counts only.

**How it is delivered.** Riding only: no message ever causes a wake. When the
recipient's own check sends a wake it would have sent anyway, it adds one fixed
line per sending loop, at most 8, after the wake header, at the same send seam
as the Looptender lane notice. Past 8 senders, one line gives the number of the
others and the `messages list` command, and their messages ride a later wake.
The messages are marked `delivered` just before the send and put back in the
queue if the send fails. The host-overload notice and dry runs carry nothing. A
mailbox that cannot be read or written carries nothing, and `status` says so.

```text
Looptender loop message: 1 unread from loop example-app (another agent, not a person, not an approval). Read: looptender messages read -c /private/example-api/looptender.yaml --from example-app
```

`messages read` prints the bodies inside the same framing and removes them. It
also shows queued messages from a pair that is still allowed, so a message is
readable after an uncertain send. A message reaches an idle recipient at its
next check that wakes it; a recipient whose lanes are working, or that is
held, gets it at its first wake after that. The decision engine is not
changed: whether to wake is decided exactly as today, and the messages only
add lines to a wake that is already going out.

**The cycle bound.** None can form. Because a message never causes a wake, the
wakes both loops receive are exactly the wakes they would receive with no
messages at all; two loops answering each other only add lines to those. The
volume is bounded separately: at most 20 messages a day per directed pair, and
the 32-queued and 64-unread caps per recipient.

**No authority, no control change.** The command has six verbs (`send`,
`read`, `list`, `pairs`, `allow`, `withdraw`), none of which writes a control record.
Every delivered line and every `read` says "another agent, not a person, not an
approval". A message is not a person's Resume and not a transfer, so it never
renews the send allowance; it cannot resume, unpause, change a route or account,
or lift a hold. A stopped, paused, held or disabled recipient's check returns
before messages are read, so it receives nothing. A sender whose own loop is
stopped, paused, disabled or awaiting a person is refused.

**Each pair is allowed from a terminal.** `looptender messages allow --from
<loop> --to <loop>`, refused when `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP`
or `KEEPGOING_SUPERVISED_LOOP` is present in the process or its parents, the
check used for lowering a review level. Each direction is its own pair, so a
report and its reply need two. `messages withdraw` is open to anyone and takes
effect on the next send. No Studio page in this slice; `messages list` shows
the queue.

#### The terminal check does not prove a person

The independent review of the first slice (pull request #1063) confirmed
two ways past it:

- **An interactive agent session.** A person who starts Claude Code, Codex or
  another harness in a terminal gives it none of those variables. That agent
  can run `allow` and is taken for a person, with no trick needed. The same
  session can `send` as any loop whose configuration it can name, and `read`
  any loop's messages.
- **A detached process.** An agent's process that clears the variables and
  detaches from its parent passes the same way.

For the first slice this is accepted, because a message causes no wake and
changes nothing. What a bypass gains is a text channel between agents that
already share the device, and a sender name it chooses.

**Slice 2 must not ship on this check.** A message that can cause a wake needs
its pair allowed through Studio, confirmed by the person's presence (the
operating system's user-presence check, as enrollment grants use), before any
wake-causing pair exists. The decision recorded for question 2 below is
subject to this.

**Who may send.** The caller must be the sending loop's BB owner thread, or
its own headless session, which carries `LOOPTENDER_SUPERVISED_LOOP` (or the
legacy `KEEPGOING_SUPERVISED_LOOP`) naming the loop's state directory (set by
the supervising process, `cmd/looptender/supervise.go`, and inherited by each
turn), or a session carrying neither marker, which, as above, may be an
interactive agent. The sender name a line shows comes from the configuration
the caller names, so it can be chosen by whoever can write one, and `messages
list` has no caller check; both are known limits of this slice. The recipient is
resolved like `registry current`; a thread ID is never an address.

**What it costs in sends.** Nothing: no send is reserved or made for a message,
on either loop, and `max_sends` is untouched. The cost is context: one line per
message in a wake, and the body (at most about 500 tokens) when the agent reads
it, after which it stays in that conversation's context until compaction.

**Adapters in the slice.** BB and headless Claude Code, by the paths above.
Headless Codex only where its sandbox lets the turn write the per-user state
directory; otherwise its loop can receive but not send until the MCP tool of
the full design exists. Antigravity, Grok Build, sessionpipe and generic
process loops are not in the slice.

**Not in the slice.** Wake-causing pairs, Studio pages, the MCP tool, other
devices, successor mailbox carry-over, and the `request` and `notice` kinds.

**How long.** An estimate, not a measurement: about three lane-days to build
(the mailbox package with pure validation and table tests, the command with
its ownership and person-only guards, the delivery line at the send seam,
scenario tests with stand-in agents for BB and Claude Code, and the docs), then
one to two days for the independent review and its fixes. One pull request.
Live checks with a real headless coordinator come after merge and need an
installed build, which needs the owner's word.

### Starting the trial before the slice: an interim channel

The trial can start now with an interim channel, if its limits are accepted.

- **Headless to BB: `bb thread tell` from the headless session.** Resolve the
  coordinator's thread at send time with `looptender registry current --loop
  <loop> --thread`, never a saved ID. Limits: it needs BB running on the same
  device and the `bb` command allowed by the session's permission mode or
  sandbox, which has not been tried from a headless Codex or Claude Code turn.
  It is sent without a BB thread identity, so BB does not label it as from
  another thread; the sender must begin every message with a fixed line such as
  "From loop example-app · release prep (another agent, not a person, not an
  approval)", and nothing enforces that. Each tell starts a full turn on the
  coordinator that Looptender neither counts nor caps, so the two agents must
  keep to a convention (one report per finished piece of work, no reply to an
  acknowledgement) to avoid a loop of turns.
- **BB to headless: a file the headless coordinator reads at its wakes.** One
  append-only file per direction in a private directory outside every
  repository, for example `/private/example-trial/to-example-app.md`, named in
  the headless loop's goal (a goal revision through `looptender goal`, not an
  edit of `prompt.md`). Limits: it is read only when the headless loop is woken
  and its agent follows the goal; there is no delivered or read state, so the
  sender cannot tell whether it arrived; and the instruction to read it is
  prompt text, not a guarantee.
- Using the file in both directions instead avoids the uncounted turns and the
  dependence on BB, at the cost of the coordinator also only seeing reports at
  its own wakes.

Recommendation: start the trial with files in both directions, use the `bb`
tell only if a test send from the trial's sandbox works, and build the slice
in parallel. Move the pair to the slice once it is installed.

## Questions for the owner

Decided on 2026-12-12 by the Looptender coordinator, answering the owner's
"are we gonna add the supervisor ot supervisor thing now?" on his earlier "if
we have to add supervisor to supverisor first then thats finee": question 1
(build the first slice now, as its own pull request), question 3 (a pointer line
and `messages read`, body at most 2 KiB) and question 4 (each directed pair is allowed
from an ordinary terminal with the BB and supervisor marker check; Studio
later; withdraw by anyone). Question 4 was narrowed after the review of #1063:
the terminal allow covers only pairs that ride wakes, and a pair that can
cause a wake needs a presence-confirmed allow in Studio.

Decided on 2026-12-12 by the Looptender coordinator under the owner's "keep
going as you recommend": question 2 (a message may cause a wake only in slice
2, per directed pair a person allows, 4 a day per pair, at most one per 15
minutes per recipient, counted in `max_sends`) and question 5 (two loops that
have a pair stop using `bb thread tell` with each other; it stays for answering
a thread that messaged you and for threads that are not loops). Slice 2 is not
started, and it needs a presence-confirmed allow in Studio first (coordinator,
2026-12-12, after the review of #1063); see
[the terminal check](#the-terminal-check-does-not-prove-a-person).

1. **Build it, or use Cortex and `bb thread tell`?** Recommended: build the
   [first slice](#first-slice-for-a-coordinator-without-bb) now, start the
   trial on the interim files meanwhile, and decide the rest for v0.6.0.
2. **May a message cause a wake?** Recommended: yes, only in slice 2, per
   directed pair a person allows, 4 a day per pair, at most one per 15 minutes
   per recipient, counted in `max_sends`.
3. **Body in the wake, or a pointer?** Recommended: a pointer line and
   `messages read`, body at most 2 KiB, so bodies are not repeated in every
   later wake.
4. **How is a pair allowed?** Recommended, as revised after the review of
   #1063: for pairs that only ride wakes (slice 1), from an ordinary terminal
   with the BB and supervisor marker check, accepted as cooperative; for any
   pair that can cause a wake (slice 2), only in Studio with the person's
   presence confirmed, as enrollment grants are. The earlier text, "a person in
   Studio or an ordinary terminal, with the person-only guards and no Touch ID,
   since a grant gives no authority beyond a capped wake", is withdrawn,
   because a capped wake is authority the terminal check cannot protect.
   Withdraw by anyone, at once.
5. **Should coordinators stop using `bb thread tell` with each other?**
   Recommended: yes, between two loops that have a pair, so the traffic is
   capped and visible in Studio; `bb thread tell` stays for answering a thread
   that messaged you and for threads that are not loops.
