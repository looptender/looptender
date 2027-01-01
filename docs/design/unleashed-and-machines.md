# Unleashed, and full computer use inside a machine (design)

Status: **questions 1 to 3 accepted by the owner on 2026-12-27**, as
recommended. The answer to question 2 changed on 2027-01-01, and its page is
written: [Let the agent use the whole computer](../whole-computer.md); see
[Changed (2027-01-01)](#changed-2027-01-01). Question 4 is not started, and Unleashed's own parts stay parked;
see [Decided (2026-12-27)](#decided-2026-12-27). Question 5 was answered on
2026-12-25; see [Decided (2026-12-25)](#decided-2026-12-25). Nothing else here is
built, installed or run, and no machine was created or started to write this
page. It changes no rule and no code.

**Where it comes from.** On 2026-12-25 the owner approved one small
[computer-use trial](computer-use-trial.md) in a smolvm Linux desktop, and
later the same day said work on Unleashed might move too, and that Unleashed
would be good to use with full computer use inside a smolvm machine.

**How this page reads that**: work on
Unleashed should move, and a machine is the place where an agent can be given
the most freedom, because nothing in it is the person's own screen, files or
logins.

**The short answer.** Those are two different things, and a machine already
gives the second without the first.

- **Unleashed is about what Looptender does for the person**, on the person's
  own computer and on outside services, while they are away: resume a loop,
  turn lanes back on, install a build, deploy. Where the agent runs does not
  change where those steps land.
- **Freedom inside a machine is about what the agent may do**, and the person
  already sets that up themselves: no permission prompts, a whole desktop,
  only the hosts they allow. Looptender changes no permission for it and needs
  no away level, no box and no sealed state.

So full computer use in a machine can go ahead on the trial's own track, and
does not wait for Unleashed. Unleashed still waits for a signing step only the
owner can provide; a few small parts of it do not, and are listed in
[what can be built now](#5-what-can-be-built-now).

## Questions for the owner

Q1 to Q3 are [accepted as recommended](#decided-2026-12-27), Q4 is not started,
and Q5 is [answered](#decided-2026-12-25).

| | Question | Recommendation | Cost of the other answer |
| --- | --- | --- | --- |
| Q1 | How do Unleashed and a machine fit together? | **[Option (a)](#3-the-proposal): full computer use in a machine needs no Unleashed.** It is your own setup, as in the trial. Unleashed stays about Looptender acting for you on your own computer. No AGENTS.md change. | (b) adds a box that Looptender does nothing under, or gives Looptender control of a machine, a new authority. (c) loosens limits on a statement Looptender cannot check. Both wait for the sealed away state, so neither comes sooner. |
| Q2 | Is a machine the only place Looptender's docs offer an agent a whole screen? | *Changed 2027-01-01: no, the docs describe both ([Changed](#changed-2027-01-01)).* The recommendation was: **Yes.** The decided option of [an agent that sees your own screen and clicks](permission-prompts.md#6-option-3-an-agent-that-sees-the-screen-and-clicks) stays listed last and unbuilt, and its entry points to a machine instead. | Building it on your own Mac needs accessibility and screen recording grants, and its worst case is everything you could do at your unlocked Mac. |
| Q3 | After the trial's capped stage passes, add a free run in the same kind of machine? | **Yes, as [stage 2b and 3b](#5-what-can-be-built-now):** permission prompts off, a throwaway project copied in, one allowed host, a provider-capped key, your away state at Routine, for two hours. No new code. | Without it the trial shows only that an agent can test Studio, not that one can be left alone in a machine. |
| Q4 | Start the three parts of Unleashed that need no signing? | **Yes, smallest first:** a read-only check of two BB facts, a record of who switched lanes off, and the refusal rules for box requests as a tested function that no command reaches. Each is its own pull request after v0.6.0. | Waiting costs nothing now; all of it then starts from zero on the day the sealed state exists. Starting means some code with no user for a while. |
| Q5 | *Answered 2026-12-25: yes, as an individual, no date ([Decided](#decided-2026-12-25)).* The sealed away state needs your own Apple developer account. Get one? | **Yes, in your own time.** It is the one step nothing else can replace. Nothing is signed, and no spike starts, until you say the account exists. | Every Unleashed box stays unbuilt for as long as there is no account. The trial and freedom inside a machine are not affected. |

## Changed (2027-01-01)

**Question 2.** The owner's direction: an agent that has the whole computer is a
main way to use Looptender, as an option and never forced, and any virtual
machine will do, not only smolvm. So the docs describe two ways side by side, a
virtual machine and the person's own desktop, on
[one page](../whole-computer.md).

- **Still true:** Looptender changes no permission, starts no machine and
  clicks nothing. On their own desktop the person turns computer use on in
  their own agent. The option where
  [Looptender would answer permission prompts by clicking](permission-prompts.md#6-option-3-an-agent-that-sees-the-screen-and-clicks)
  stays last and unbuilt. AGENTS.md does not change.
- **Different:** the docs no longer send a person only to a machine. They say
  plainly what an agent on the person's own desktop can reach.

## Decided (2026-12-27)

- **Questions 1 to 3:** accepted as recommended. Question 2 has
  [changed since](#changed-2027-01-01).
- **Question 4:** not started. The three parts of Unleashed that need no signing
  are parked with the rest of Unleashed, so the
  [Unleashed track](#on-the-unleashed-track-with-no-signing) below describes
  work that is not going ahead now.

## Decided (2026-12-25)

**Question 5.** Asked whether to get an Apple developer account of their own,
the owner answered:

> ahhhh i see, yeah ill have to get my own i guess... as individual
> eventuallly

So: yes, an account of their own, enrolled as an individual, with no date
set. Nothing changes until they say the account exists: nothing is signed, the
[seal spike](paired-list-seal-spike.md) is not started, and roadmap AW4 and
AW5 keep waiting. No paid plan starts without the owner's word.

## 1. Where Unleashed stands today

Read from the source and the roadmap on 2026-12-25, at the base of this change.

### Built (from v0.6.0)

| Part | Where | Note |
| --- | --- | --- |
| Three levels: Quiet, Routine, Extended | `internal/away/away.go`: `Available` | Roadmap AW1 to AW3. None changes a permission, route, control or hold. |
| The wake line, queued questions, decisions recorded with the away id | `internal/away/wake.go`, `queue.go`; `cortex decision add --away` | AGENTS.md carries its sentence ("A person's away state reaches a loop's agent only as one fixed wake line…"). |
| Extended's three advisory extras, behind Touch ID or the password | `internal/away/extras.go`; `looptender afk --level extended --extra …` | Command line only. Studio cannot start Extended. |
| Digests, the return summary, Telegram as the away channel, `/afk` and `/back` | `internal/away/digest.go`, `summary.go`, `forward.go`, `phonescope.go` | Roadmap AW2. |
| The person answers one BB permission prompt from the phone | `internal/away/permission.go`, `permission_notice.go` | The only recorded answerer is `ByPersonPhone`. This is the person answering, so it is not Unleashed. |
| The name Unleashed, refused | `internal/away/away.go`: `Unleashed` is in `Levels` and has an 8-hour ceiling in `MaxFor`, but is not in `Available`; a start returns `ErrLevel` | Tests: "unleashed not yet" in `internal/away/away_test.go`; the command and Studio refuse it in `cmd/looptender/away_unix_test.go` and `studio_away_unix_test.go`. |
| The test a self-held loop must pass | `internal/control/selfresume.go`: `DecideSelfResume` | Used today by the owning thread. Box 1 would reuse it. |

One sentence is ahead of the code: AGENTS.md already says Looptender may
answer a permission prompt "only while the sealed away state holds at the
Unleashed level, for the threads the person named in a box they ticked". It
landed with the phone answer. No sealed state and no such box exist, so that
half of the sentence allows nothing today.

### Decided, not built

| Part | Decided in | Waits on |
| --- | --- | --- |
| **The sealed away state** (roadmap AW4, slice 5) | [Away mode, slices](away-mode.md#8-slices) | **Signing only the owner can provide.** It uses the mechanism chosen for the paired-device list: a helper rebuilt as a bundle signed with a Developer ID. That is [blocked until the owner has his own Apple developer account](paired-list-integrity.md#decided-2026-12-14); the [spike](paired-list-seal-spike.md) is not run. Today's presence helper is signed ad hoc. macOS only. |
| **Unleashed itself** (roadmap AW5, slices 6a to 6e): `away use`, the box list, the per-box counts, `away/uses.jsonl`, the push per use, the acknowledgement | [Unleashed as tick boxes](away-mode.md#11-unleashed-as-tick-boxes) | AW4. Every box acts "only while the sealed away state holds". None of `away use`, `uses.jsonl`, the folder set or `disabledBy` exists in the source. |
| **The twelve boxes** in the closed list (1 to 8 and 10 to 13; a build merged while away has no box) | [The boxes](away-mode.md#113-the-boxes) | AW4 for all. Boxes 7, 8 and 11 (redeploy a service, deploy a website, run a migration) and the publishing in box 10 also wait on a **trial of the signed helper holding a token**, which needs the same signing. |
| **The permission-prompt box**: named threads go ahead without asking | [Permission prompts, 4.2](permission-prompts.md#42-unleashed-box-named-threads-go-ahead-without-asking) | AW4, and two facts about BB that are still unverified: whether `approve` covers one prompt or the rest of the turn, and whether BB reports where a prompt comes from. |
| AGENTS.md sentences B, C and D, and the exception to the away sentence | [Wording](away-mode.md#119-agentsmd-wording) | Each lands with the slice that needs it. None is in AGENTS.md. |
| A stop that closes the boxes in the helper | [Stop and the push](away-mode.md#114-stop-and-the-push) | AW4. |

### Decided, not built, and not waiting on signing

| Part | Waits on |
| --- | --- |
| Extended started from Studio | Building it. Roadmap AW3 says Studio "cannot start Extended yet". |
| A real presence prompt answered for Extended; a real agent seen acting on the wake line | The owner, and a live run. Neither has happened (roadmap AW3). |
| [Named pre-approvals](away-mode.md#123-named-pre-approvals-with-limits) at Extended, advisory | The owner approving the exact list of kinds. Not the seal. |
| The two BB facts above | A read-only check. |
| `disabledBy` on a loop's lane state (`internal/nativelane/nativelane.go`: `Disable` records no caller today) | Building it. It is a record and grants nothing. |

## 2. What a machine changes

The same freedom, "run without asking, with a whole desktop", given in two
places. The machine column takes the trial's limits as its base: an
allow-list with one outside host, a placeholder credential, no login in the
browser and no mounted folder
([the limits as mechanisms](computer-use-trial.md#the-limits-as-mechanisms)).

| | On the person's own computer | In a machine the person created |
| --- | --- | --- |
| Screen | The person's own: every open window, and whatever is on it | The machine's desktop only. The person watches it from their computer; the machine cannot reach that view |
| Files | Everything the person's account can read and write | Only what the person copied in. Nothing comes back until the person copies it out |
| Logins | Signed-in browsers, command-line tools that can push or deploy, an unlocked password manager | None. No profile, no extension, no sign-in |
| Keys | Any key or token the account can read | A placeholder. The agent can spend with the real key at the one named host and cannot read it |
| Network | Whatever the computer can reach, the local network included | The hosts on the allow-list, enforced on the person's computer |
| Looptender's own records and controls | Plain files the agent can write ([threat model](../presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)), and commands it can run | Out of reach. Nothing of Looptender is in the machine; caps, pause and stop stay on the person's computer |
| What can be undone | Little, in general: a pushed commit, a sent message or a deleted file may be final | Anything inside the machine, by deleting it |
| What a wipe removes | Not applicable | The machine, its disk, and everything the agent installed, wrote or left running |
| What a wipe does not remove | | What already left through an allowed host; what was spent with the key; files the person copied out |

Two things follow.

**The machine does what the seal is meant to do, from the other side.** The
sealed away state keeps an agent running as the person from rewriting the away
record. The paired-list design lists a record owned by [another account or a
system service](paired-list-integrity.md#d-a-separate-account-or-system-service-that-owns-the-list),
out of reach of the person's own processes, as the only real guard on Linux. A
machine is the mirror of that: the agent is moved out of reach of the records, instead of
the records out of reach of the agent. For that one agent, Looptender's caps,
pause and stop are real limits and not cooperative ones, with no signing.

**But the agent in a machine cannot ask Looptender for anything.** It has no
`looptender` command and no file Looptender reads except what `status.sh`
reports, which says only whether a turn is running, finished or failed. So it
cannot hold itself for a person, queue a question with `away ask`, or request
a box. The Unleashed boxes are requests from a coordinator on the person's
computer; an agent in a machine has no way to make one.

What the machine does not change:

- **What the person connects to it.** Each allowed host, each mounted folder
  and each real credential widens the reach again. With a mounted project the
  agent's changes land on the person's computer at once.
- **Supervision can be misreported from inside**, as the
  [smolvm guide](../smolvm.md#run-without-permission-prompts) says. The caps
  on the person's computer and at the provider still hold.
- **A provider's refusal, policy block or restriction.** It is the same in a
  machine as anywhere, and the loop holds for a person.
- **Other agents on the person's computer.** A coordinator there still runs as
  the person, whatever runs in the machine.

## 3. The proposal

Three ways to fit the two together.

| | (a) No Unleashed needed | (b) A new box | (c) Boxes offered more freely in a machine |
| --- | --- | --- | --- |
| What it is | Full computer use in a machine is the person's own setup. Looptender supervises through the process adapter and changes no permission, as the trial proposes. Unleashed stays about Looptender acting for the person on their own computer | A box, ticked per absence: "an agent may use a whole desktop inside a machine I created", with a warning, a cap and a record | Boxes held back or narrowed because of the risk on the person's own computer are offered, or offered with looser limits, when the loop runs in a machine |
| What Looptender does that it does not do today | Nothing | Either nothing, in which case the box is a label, or it starts the machine when the person leaves and stops it when they are back | Acts under a box it would otherwise refuse or narrow |
| What it must know about "this loop runs in a machine" | Nothing | Which machine, by name, stated by the person when they tick the box | That the agent is confined: which machine, that no folder is mounted, which hosts are allowed, that the key is a placeholder |
| Can it know that? | Not needed | Only as the person's statement. To act on the machine it would have to control it | No. See below |
| Waits for the sealed away state | No | Yes, like every box | Yes |
| AGENTS.md | No change | A new box in sentence C, and for the second form the machine-control exception | A new sentence |

**What Looptender can know about a machine.** It must not guess, and it never
creates, starts or controls one. That leaves four sources, and none is proof:

1. **The adapter.** A loop in a machine uses the process adapter, and so can
   any other script. The adapter's kind says nothing about where the agent
   runs.
2. **What `status.sh` reports.** It is read from files inside the machine,
   which the agent can write. Nothing the agent can write may loosen a limit.
3. **A line in the loop's configuration**, such as a place named on the
   route. It is a plain file on the person's computer, which any agent running
   there as the person can edit.
4. **The person's statement in the sealed away state**, made at the presence
   check: "this loop's agent runs in the machine named `example-agent`". This
   is the only form an agent cannot write. It is still a statement, not a
   fact: Looptender cannot see the machine's allow-list, its mounts or its
   credential without reading smolvm's own state, and reading that would tie a
   rule to one product and to a state that can change a minute later.

So under every option, "runs in a machine" is something a person says and
Looptender repeats. It is never inferred.

### (a) No Unleashed needed (recommended)

- **Why.** The freedom the owner describes is the agent's, inside the machine,
  and the person already grants it there without Looptender: `turn.sh` with
  permission prompts off is [their own choice in their own
  copy](../smolvm.md#run-without-permission-prompts), and the trial's
  whole-desktop stage is their own program in their own machine. No box is
  needed for a step Looptender does not take.
- **It is available at every away level, and with no away state at all.** The
  away line reaches a loop on any adapter, so a loop in a machine is told the
  person is away like any other.
- **It does not wait.** No seal, no signing, macOS, Linux or Windows alike,
  wherever smolvm and the scripts run.
- **Rules kept:** all of them, unchanged. Looptender never creates, starts or
  controls a machine, alters no permission or safety setting, and adds nothing
  to a prompt.
- **AGENTS.md sentence needed:** none.
- **Its limit.** Looptender says nothing about whether a machine is safe. A
  person who mounts their home folder into one gets no warning from
  Looptender. The guide carries that warning.

### (b) A new box

- **First form: a label.** The box names a machine and Looptender does
  nothing under it. The agent has the desktop whether or not the box is
  ticked, because the person gave it one. A box that changes nothing teaches
  the person that boxes are decoration, which weakens the others.
- **Second form: Looptender starts and stops the machine.** Ticking the box
  lets Looptender start the named machine when the absence begins and stop it
  when the absence ends or the box is spent. That is real, and it is the
  authority the trial's page
  [writes out and does not propose](computer-use-trial.md#if-looptender-controlled-the-machine):
  control of a virtual machine and of a credential's reach.
- **Rules kept:** in the first form, all. In the second, "keepgoing never
  extends its own reach" needs an exception, and "nothing else installs or
  starts looptender" is kept only because nothing of Looptender goes in the
  machine.
- **AGENTS.md sentences it would need. Question: not proposed; the wording is
  here so the choice is explicit.** In sentence C's closed list, after "write
  to more folders":

  > ; start one machine the person created and named when the absence begins,
  > and stop it when the absence ends

  and, for the second form, the exception the trial's page drafts for the
  paragraph that begins "keepgoing never extends its own reach", narrowed to
  `start` and `stop` of that one named machine.

### (c) Boxes offered more freely in a machine

Going through the boxes shows there is little to loosen.

| Boxes | Where the step lands | Does a machine change the risk? |
| --- | --- | --- |
| 1, 2, 3: resume a self-held loop, turn lanes back on, renew a send allowance | The loop's own records, on the person's computer | No. And an agent in a machine cannot hold itself or ask |
| 4: install the build left ready | The person's computer | No |
| 5, 12: paid test runs, larger spend | The provider | No. A machine's key is already capped at the provider by the person |
| 6, 13: write to one folder, to more folders | A lane's writable folders on the person's computer | No. Looptender adds no folder inside a machine; the person copies files in |
| 7, 8, 10, 11: service, website, pre-release, migration | An outside service | No. The risk is code merged while away, wherever it was written |
| The permission-prompt box | A harness's prompt | Not applicable. Through the process adapter Looptender sees no prompt, and the person has turned prompts off themselves |
| An agent that sees the screen and clicks (decided: last, not built) | The person's own screen | **Yes, entirely.** In a machine there is no screen of the person's to see. This is the one place a machine removes the reason a box was held back, and it does so by making the box unnecessary, which is option (a) |

- **Rules kept:** none broken on paper, but a limit would then depend on a
  claim Looptender cannot check.
- **AGENTS.md sentence it would need. Question: not proposed.**

  > Where the sealed away state records a person's statement that a named
  > loop's agent runs in a machine they created, with no folder of theirs
  > mounted and no login of theirs inside, a box may be offered for that loop
  > with the wider limits this sentence names. That statement is the person's
  > and not proof; Looptender never reads, creates, starts or changes a
  > machine to check it.

### Recommendation

**Option (a).** It gives the owner what they described at once and adds no
authority. Options (b) and (c) both wait for the sealed state, so they would
make full computer use in a machine wait on the Apple account for no gain.
Unleashed moves on its own track, in [section 5](#5-what-can-be-built-now).

## 4. What stays out in every case

As the earlier decisions say, and unchanged by a machine:

- **Getting around a provider's refusal, policy block or restriction.** A
  refused turn in a machine is not retried on another route, model or
  account, and the loop holds for a person. Using a machine to keep going
  after a restriction is the same thing by another road and is out.
- **Creating accounts, keys or identities, or signing in as the person.** No
  login goes into the machine's browser. The key or token is one the person
  made, passed as a placeholder.
- **Spend above typed ceilings.** In a machine the ceiling that holds is the
  provider's limit on the key's workspace. Looptender raises nothing.
- **Installing a build merged while the person is away.** It
  [always waits](away-mode.md#why-box-9-waits), and a machine does not change
  that: the install lands on the person's computer.
- **Looptender controlling a machine**: creating, starting, stopping or
  deleting one, changing its allowed hosts or credential, mounting a folder,
  or reading or sending input to its display.
- **Anything in [what has no box](away-mode.md#116-what-has-no-box)**: lifting
  a person's stop or pause, away mode itself, rule wording, grants, pairing,
  the review level, message paths, schedules and signing keys.

## 5. What can be built now

None of this waits on the sealed away state. Smallest first. Each is a
separate change, and nothing merges before the v0.6.0 tag.

### On the machine track, following the trial

The trial's [staged plan](computer-use-trial.md#a-staged-plan) is unchanged.
Its first step, stage 0, is a desktop with no agent and no key, and nothing
here comes before it. Two stages are added beside the trial's own, each the
person's to start:

| Stage | What | Needs | Done when |
| --- | --- | --- | --- |
| 0, 1, 2 | As in the trial | | |
| **2b. A free run, browser only** | The trial's machine, with permission prompts off in the person's own `turn.sh`, a throwaway project copied in and not mounted, the provider's host as the only one allowed, and the key capped at the provider. On the person's computer, away mode at Routine with a scope of that one loop, `max_sends` set, for two hours | Stage 2 passed; Q3 | The loop was woken and worked without the person; stopping the machine held the loop at once and the hold was pushed; the return summary lists the loop's sends and its hold; the allow-list held one host throughout |
| 3 | As in the trial: the whole-desktop tool | | |
| **3b. A free run, whole desktop** ([ran on 2027-01-01](computer-use-trial.md#results-2027-01-01) without away mode, so the return summary was not seen) | Stage 2b with the whole-desktop agent | Stage 3 passed | As 2b |

Stage 2b is also the first time a real agent would be seen receiving the away
line, which roadmap AW3 still lists as not observed. It will show a known
limit: an agent in a machine cannot run `away ask`, so it keeps questions in
its own notes, as the [away mode guide](../away-mode.md#questions-for-your-return)
says for an agent that can write only inside its workspace.

After a stage passes, the [smolvm guide](../smolvm.md) gains a short section
on leaving a loop in a machine while away, written from what ran.

### On the Unleashed track, with no signing

1. **A read-only check of two BB facts**, the first step of the
   permission-prompt box: whether `approve` answers one prompt or covers the
   rest of the turn, and whether a pending prompt says where it comes from.
   Fictional thread, nothing real answered. The result goes into
   [permission prompts](permission-prompts.md#not-verified).
2. **`disabledBy` on a loop's lane state**: `person` or `agent`, from the
   same cooperative check other commands use. A record only; shown in status.
   Box 2 needs it later, and a loop with no record stays off, as decided.
3. **The refusal rules for a box request, as a function with table tests**,
   in the decision engine's style: every row marked "No" in the
   [decided table](away-mode.md#unleashed-in-detail), every hold other than a
   bare self-request, a request from a lane or another project's coordinator,
   and a request past the count or the time. No command calls it, so it
   grants nothing until the sealed state exists.

Starting Extended from Studio, behind the same presence check as the command
line, is already decided as roadmap AW3's open part and needs no answer here.
It makes the level below Unleashed usable without a terminal.

### Waiting on the owner, not on code

- **His own Apple developer account**, which he has said he will get as an
  individual, with no date ([Decided](#decided-2026-12-25)), then the
  [seal spike](paired-list-seal-spike.md), which a person runs. Roadmap AW4
  and AW5 follow from it and from nothing else.
- **One real presence prompt answered** for Extended.
- **The exact list of pre-approval kinds**, if he wants them at Extended.

## Not verified

- Nothing was run. No machine, desktop, agent, away state or presence prompt
  was started for this page.
- That the away line reaches an agent in a machine unchanged. The guide says
  the line rides each ordinary wake on any adapter and `send.sh` passes the
  prompt through; no machine has received one.
- That a hold caused by a stopped machine pushes at once under away mode. The
  hold itself was tested for the smolvm guide; the push was not.
- Everything the trial's page lists as not checked, which this page rests on:
  the desktop on smolvm's display, the refused loopback, the whole-desktop
  tool under Wayland.
- Whether a machine boundary holds against a hostile agent. This page takes
  smolvm's documentation at its word and tests nothing.
- The source was read at the base of this change. Parts described as not
  built were looked for by name (`away use`, `uses.jsonl`, `disabledBy`, a
  box answerer) and not found; a part under another name would have been
  missed.
