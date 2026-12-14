# Decisions reach Cortex, on every harness

Status: decided 2026-12-13, planned. Nothing here is built beyond what
[What exists today](#what-exists-today) lists.

## Decided 2026-12-13

The owner accepted every recommended answer in the
[questions](#questions-for-the-owner) ("as recommended"):

1. **A missed record never holds a loop.** It reports in `status`, Studio
   and the next wake.
2. **Who installs the hook:** Studio shows the exact entry and writes it only
   when a person confirms, refused for agents, BB threads and supervised
   sessions. Until that exists, Looptender only prints it.
3. **Where the Codex hook lives:** the user-level `hooks.json`.
4. **The sweep is a command job** on an owned schedule, creating no
   conversation.
5. **The audit may read Codex rollout files on this device**, under the same
   limits as Claude Code transcripts.
6. **The wake line is opt-in per loop** until the two-week measurement; the
   Studio number is on by default.
7. **Retire the BB sweep automations** after a side-by-side week, with a
   comparison of the proposals in the pull request that retires them.

Next: command jobs for owned schedules, then the daily sweep as one
(slice 3); the Codex Stop hook (slice 1) follows its captured payload.

Slice 3 is in unreleased source: an owned schedule can be a
[command job](owned-schedules.md#command-jobs), and the sweep is
`schedule add --command cortex-audit-turns --slug PROJECT`
([command schedules](../schedules.md#command-schedules)). Nothing is
installed or enabled by it. The side-by-side week with the BB automation and
its retirement (slice 5) wait for a person to enable a sweep schedule.

On 2026-12-12 the owner asked whether the supervisor should make sure that
decisions, commitments and corrections end up in Cortex, or whether BB does
that. The answer was that only one Claude Code checkout has a stop hook and
BB schedules the daily sweep. A coordinator on Codex, or off BB, gets
nothing. The coordinator proposed making it Looptender's own check on every
harness, and the owner agreed ("yea that soiunds good"). The proposal had
three parts:

1. the turn check installed for each harness that has hooks, as part of
   setting up a loop;
2. a structural signal from the supervisor, "turns ended, Cortex unchanged",
   shown in Studio and in the next wake;
3. the daily sweep on Looptender's own schedule instead of BB's.

This note covers which signal each harness gives at the end of a turn, what
a check may look at there, and what each kind of check can and cannot catch.
It ends with [questions for the owner](#questions-for-the-owner).

## The boundary

Two kinds of check are kept apart. They have different authority.

**(a) An in-session hook the person installs.** The harness runs it inside
the agent's own session, when the agent ends a turn. The harness hands the
hook that turn (a transcript path or the last message), as Claude Code does
today for [`cortex check-turn --hook claude-code-stop`](../cortex-check-turn.md).
The hook may read that turn because the person installed it into the agent's
harness, as with any other hook they add. The supervisor never sees its input
or output. The most it can do is block the stop once, with a fixed reason; the
agent then records the item or says in one line why it is not one, and the
next stop goes through.

**(b) Anything the supervisor does.** AGENTS.md: the supervisor "never reads
transcript text to make a decision". So the supervisor uses only structural
facts:

- when a turn ended, from the adapter's existing source (see the table below);
- whether anything under the loop's memory directory changed, by `lstat`
  modification times with the bounded, no-follow scan `check-turn` already
  uses (at most 50,000 entries);
- the decisions record's presence and last-changed time, which `status`
  already shows without opening the file;
- obligations a person wrote with a trigger (`fireOn`), which
  [`cortex due`](../cortex-obligations.md) lists by their structured fields.

The supervisor never opens a memory file, a ledger or a transcript to decide
anything, and nothing in (b) changes what the [decision engine](../architecture.md)
does with a loop. It reports.

The daily sweep is a third thing, covered in [its own section](#the-sweep-on-looptenders-own-schedule).
It is a job the person turns on, not supervision.

## End-of-turn signal, by harness

| Harness | How Looptender learns a turn ended | In-session hook a person can install | Hook state |
| --- | --- | --- | --- |
| Claude Code (terminal, headless, or under BB) | Headless: process exit and the result object. BB: the adapter's turn-ended time. | `Stop` hook. Its JSON payload carries `transcript_path`, `stop_hook_active`, `last_assistant_message` and `cwd`; printing `{"decision":"block","reason":…}` blocks once. | Built: `looptender cortex hook print claude-code` prints the settings; the person adds them. Wired in one coordinator checkout and tested there with four cases on 2026-12-07. |
| Codex (terminal, `codex exec`, or under BB) | Headless: process exit and the JSON event stream. BB: the adapter's turn-ended time. | `Stop` hook in `hooks.json`. `codex features list` reports `hooks` as stable on codex-cli 0.173.0, and the binary contains the field names `stop_hook_active`, `last_assistant_message`, `transcript_path` and `turn_id`. Also `notify`: a program Codex runs with `agent-turn-complete` JSON, which cannot block. | Not built. No Codex Stop payload has been captured, and Codex's rollout file is not the Claude Code transcript format that `check-turn` parses. Slice 1. |
| Grok Build (formerly Cursor) | ACP: the `session/prompt` reply's `stopReason`. Print transport: process exit. | None known. | None. The sweep and the structural signal only. |
| Antigravity | ACP: the `session/prompt` reply's `stopReason` and the worker's exit. | None known. | None. The sweep and the structural signal only. |
| Any ACP agent | The `session/prompt` reply's `stopReason` (`end_turn`, `max_tokens`, `max_turn_requests`, `refusal`, `cancelled`). | ACP gives the client no hook that runs inside the agent's turn. A client-side check would have to read the reply text, which is the supervisor's side of the boundary. | None. The sweep and the structural signal only. |
| BB thread | The BB adapter's turn-ended time (`LastTurnEndedAt`). | BB offers none of its own. Hooks of the harness BB runs apply only if that harness loads them there; not verified for Claude Code or Codex under BB. | As for the harness underneath. |
| Headless runner, any provider | Process exit, exit code and the provider's structured result. | Only what the provider CLI loads from its own settings. Whether `claude -p` and `codex exec` load hooks under a route's account directory is not verified. | Not verified. |
| Sessionpipe (observed) | Tier-0 turn events from the file sink. | None. | None. |

The pattern is that only Claude Code and Codex have a hook that runs at the
end of a turn and can block it. Every other harness gets the structural signal
and the sweep. No runner-side check that reads the reply is proposed.

## What each check can and cannot catch

| Check | Can catch | Cannot catch | Measured |
| --- | --- | --- | --- |
| (a) In-session hook | A standing commitment or correction worded like its fixed phrase lists, in the turn where it happens, while the agent still has the context to record it. | Anything worded otherwise. Decisions with no commitment or correction wording ("ok, ship it after the tag"). Items recorded in the wrong place: any change under the memory directory lets the stop through. | Fixture tests only for the phrase lists. Over seven daily audit runs on one project (2026-12-07 to 2026-12-12), the audit counted one unsaved finding that `check-turn` would also have caught. That is not a recall figure. Wrong blocks have not been counted. |
| (b) Structural signal | That turns ended and nothing under Cortex changed for a stretch: a loop that has done work and recorded nothing. | Whether any of those turns held something worth recording. Most turns legitimately record nothing, so this is a prompt to look, not a finding. Something recorded in the wrong file. | Nothing. Its usefulness is unmeasured; see [measurement](#measurement-before-defaults). |
| (b) Obligations with a trigger | An obligation a person already wrote, surfaced at the wake its trigger names. | Anything not yet written. That is the gap this note is about. | Stage 1b: index plus search beat no memory by 42.5 points (significant); adding `cortex due` added 3.8 points, not significant, and rules out a gain of 15. In the 2026-12-07 pilots, obligations without a trigger were acted on 0 of 8 times in both arms. |
| Sweep (`cortex audit turns`) | Commitments and corrections the phrase lists missed, worded any way, across the day's Claude Code turns, written as proposals. | Turns from harnesses it cannot read (today it reads Claude Code transcripts only). A decision that never appears as a commitment or correction. | Same seven runs: 1,613 turns scanned, 438 sent to the model, 15 findings, $0.031 in total, no failed calls, never stopped at the cost cap. Triage of the first seven proposals found six were one-off, conditional or already recorded. So its precision is low, and the miss rate it prints is not a confirmed miss rate. |

Taken together: the hook is the only check that acts while the agent can
still fix the miss. The sweep is the only one that reads past the phrase
lists. The structural signal is the only one that works on every harness, and
it is also the weakest.

## The structural signal

What the supervisor computes, for a loop that names a memory directory:

- `turnsSinceMemoryChange`: completed turns whose end is after the newest
  modification time under the memory directory, the decisions record and the
  feedback records file. Turns ended by a refusal, a restriction or an unknown
  outcome are not counted.
- `memoryLastChanged`: that newest time.

Where it shows:

- in `status` and Studio's loop view, as a number with its time;
- in the next full `prompt_goal` wake, as one fixed line once the count passes
  a threshold: "N turns have ended since Cortex last changed. If any of them
  decided or promised something that lasts, record it now." It names no
  content, adds no instruction beyond recording, and is sent at most once per
  stretch.

It never holds, pauses, stops or moves a loop, and it never affects a send or
handoff decision. It reads modification times only.

## The sweep on Looptender's own schedule

Today each project's sweep is a daily BB automation that starts an agent with
a prompt. That ties the safety net to BB and to an agent
following its prompt. Instead it becomes an
[owned schedule](owned-schedules.md), one per project, with these rules.

**What it runs.** `looptender cortex audit turns --since 24h --slug PROJECT
--max-cost-usd 0.50` for the project, plus, once built, the same pass over
the project's ledger file in Cortex. The recommended form is a command job:
the schedule runs the command directly, and no agent session is created.
Owned schedules start only agent sessions today, so a command kind is a new
schedule type and is [question 4](#questions-for-the-owner). The other form
starts a headless agent whose prompt runs the command. That works today, but
the agent could edit memory, and only its prompt says it must not.

**Caps.**

- Once a day per project, under the owned-schedule limits: one run at a time
  per device, at least 15 minutes apart, at most 96 a day, a 30-minute
  timeout.
- The audit's own cost cap: $0.50 a run by default, $5.00 at most, enforced
  in code. Reaching it ends the run and reports the day as partial.
- An unknown outcome holds the schedule for a person and is never retried,
  as for every owned schedule.
- It is created disabled and enabled only at a reviewed revision.

**What it writes.** Proposals only: `.proposals/turn-audit/` and its
`runs.jsonl` in the project's memory directory, which `cortex recall` and the
index skip. It never writes a note, `MEMORY.md`, the decisions record or a
ledger. A person, or the coordinator acting on the person's routing, accepts
a proposal by writing the note in their own words. With the command form, this
limit comes from the audit's code, not from a prompt.

**What it reads.** Transcripts on this device for the project's working
directories, as the audit does today. Only Claude Code transcripts are read
until a Codex reader is added (slice 4). It sends only bounded excerpts, on
the person's own login, with no tools and no saved session.

**Moving off BB.** Run the owned schedule side by side with the BB automation
for a week. Compare their proposals, then retire the BB automation with the
owner's word.

## Measurement before defaults

None of these become defaults on a claim. Before any check is on by default:

- **Hook.** Log every block, and have a person mark each logged block for a
  week as right or wrong. The target remains no wrong blocks.
- **Sweep.** A person confirms or rejects each proposal for two weeks. The
  confirmed misses divided by the confirmed items is the first miss rate that
  can be quoted.
- **Structural signal.** For two weeks, record whether a wake line was
  followed by a memory change within the next turn, and whether the sweep's
  confirmed items fell inside flagged stretches. If they did not, the wake
  line is dropped and the Studio number stays.

## Slices

1. **Codex Stop hook.** Capture a real Codex Stop payload and one rollout
   file in a sandbox with no network, and turn them into fictional fixtures.
   Add a reader for the Codex rollout turn (start time, the person's message,
   the agent's text), `check-turn --hook codex-stop`, and
   `cortex hook print codex`. Opt-in, with stand-in tests. It is not in this
   pull request: it needs a captured payload, a new transcript reader, and the
   answers to questions 2 and 3.
2. **Structural signal** in `status` and Studio. The wake line comes after
   question 1 and is measured as above.
3. **Command jobs for owned schedules**, then the sweep as one. Depends on
   question 4. In unreleased source; see [command jobs](owned-schedules.md#command-jobs).
4. **The audit reads Codex rollouts.** Depends on question 5.
5. **Retire the BB sweep automations** after the side-by-side week.

## Questions for the owner

Each has a recommendation and a one-word default, which stands if the owner
does not answer.

1. **Should a missed record ever hold a loop?** Recommendation: no. It
   reports in `status`, Studio and the next wake. A hold would stop work over
   a signal whose precision is unmeasured, and the hook already blocks once
   where a harness allows it. Default: **no**.
2. **Who installs the hook?** Today Looptender only prints the settings, and
   [check-turn](../cortex-check-turn.md) says Looptender never writes a
   harness's settings. The owner's direction asked for it to be installed
   when a loop is set up. Recommendation: Studio shows the exact entry and
   writes it only when a person confirms, with the same refusal for agents,
   BB threads and supervised sessions as other person-only steps. Until that
   exists, keep print-only. Default: **print**.
3. **Where does the Codex hook live?** Recommendation: the user-level
   `hooks.json`. The check does nothing outside a registered Cortex project,
   and a project-level file would have to be in each checkout, so lanes in
   new worktrees would miss it. Default: **user**.
4. **Is the sweep a command job or an agent session?** Recommendation:
   command. It creates no conversation, costs only the audit's capped model
   calls, and its code, not a prompt, keeps it from editing memory.
   Default: **command**.
5. **May the audit read Codex rollout files on this device**, under the same
   limits as Claude Code transcripts (person-enabled, bounded excerpts, the
   person's own login, proposals only)? Recommendation: yes. Without it, a
   Codex coordinator's turns are never swept. Default: **yes**.
6. **The wake line from the structural signal: on by default or opt-in?**
   Recommendation: opt-in per loop until the two-week measurement; the
   Studio number on by default, since it changes nothing a loop does.
   Default: **opt-in**.
7. **Retire the BB sweep automations after a side-by-side week?**
   Recommendation: yes, with a comparison of the proposals in the pull
   request that retires them. Default: **yes**.

## What this does not establish

The Codex hook surface is read from the installed binary and its feature
list. No Codex Stop payload has been seen. Whether hooks run in headless
`claude -p` or `codex exec` under a route's account directory, and in Claude
Code or Codex under BB, is not verified. The audit figures come from one project over six
days and are not a miss rate.
