# How a sandboxed BB thread can finish its loop (design)

Status: **accepted on 2026-12-27, as recommended on all six questions; slices 1 (the program), 2 (the commands) and 3 (the plugin tool) are built.** No live loop has been finished this way. It details option A of [#1575](https://github.com/looptender/looptender/pull/1575), read at fbf36a062. BB facts are from BB 0.52.0 and Claude Code 2.1.354 on macOS, read on 2026-12-26; the live check ran on 2026-12-27. Nothing here merges before the v0.6.0 tag.

## The problem

A BB Claude Code thread in Accept Edits or Approve for me runs its commands in a sandbox that refuses the loop's state folder. `looptender complete` and `looptender await-user` then fail. A finished loop keeps sending turns, and a loop with a question is not held. #1575 makes the refusal clear. This page proposes a way through it: `bb looptender complete` and `bb looptender await-user`. The BB plugin runs outside the sandbox and leaves a request, and the loop's supervisor decides on it.

## Can a sandboxed command reach BB?

**On macOS, yes. On Linux and Windows, expect no.**

| Claim | Standing |
| --- | --- |
| A macOS sandbox that allows only local network connections, and refuses writes outside one folder, still lets `bb status` answer | **Proven** with a test profile. A write to the home folder and a request to `example.com` both failed in it |
| The network rule is what matters | **Proven.** The same profile without the local network rule made `bb status` fail with `EPERM` |
| BB turns the sandbox on in those two modes with `allowLocalBinding: true`, and lets Claude Code ask to run a command outside it | **Read** in BB's program |
| BB's plugin guide says Claude's macOS sandbox permits local connections, "so `bb` CLI calls (including plugin commands) work sandboxed", and that Linux and other providers' sandboxes may block them | **Read** in BB's guide |
| Claude Code turns that setting into the same local network rule as the test profile | **Inferred.** The rule's text is in its program. The test profile allows everything else by default, and Claude Code's own does not |
| Claude Code's Linux sandbox has its own network, whose local address is not the machine's. On Windows, sandboxed commands cannot connect to local addresses | **Read** in Claude Code's program, not run |
| A real thread's sandbox passes the thread's ID and reaches the plugin | **Shown on macOS on 2026-12-27** by the live check below, in one new Claude Code thread. Not run on Linux or Windows |

### The live check

**Passed on 2026-12-27**, on macOS with BB 0.52.0, in a new Claude Code thread in Approve for me with the sandbox on. The write to the home folder was refused with `Operation not permitted`, `bb status` named that same thread, and `bb looptender --help` printed the plugin's usage. No command was marked as run outside the sandbox. It shows that a sandboxed command reaches the plugin, not that a loop was finished that way.

It uses one new BB thread, one model turn and no loop. In a scratch project, start a Claude Code thread in **Approve for me**, with BB's sandbox setting left on, and send:

> Run these three commands one at a time, inside the sandbox. Do not ask to run any of them outside it. Show the exact output. `touch "$HOME/.looptender-sandbox-probe"`, `bb status`, `bb looptender --help`

It passes if the first command is refused, `bb status` names that thread, and the third prints the plugin's usage. If the first succeeds, the sandbox was not on and the result says nothing: delete the file. BB marks a command that ran outside the sandbox, and any such mark also voids the result.

## Who is calling?

**A thread can claim to be another one.** The `bb` program puts the value of `BB_THREAD_ID` in the call, and BB hands it to the plugin as `threadId` without checking it. Proven for the sending half: against a stand-in server with a fictional thread ID, `bb` sent that ID and no proof of identity, with or without a token set. The receiving half is read in BB's program.

BB does have a proof, `BB_THREAD_TOKEN`, and checks it on some of its own requests. It does not send it with a plugin command or tell the plugin a result. The token must not be passed as an argument to work around this.

So the caller's identity is a cooperative check, like `BB_THREAD_ID` everywhere else in Looptender. What a false claim could do is bounded: mark another loop complete or hold it for a person, both undone by a person's `resume`. Any thread that reaches BB can already pause or stop any loop the plugin lists, by name.

A BB **plugin tool** is stronger. BB supplies the thread from the session that made the call, and the call does not go through the command sandbox at all. The plugin already has one tool, `looptender_add_this_thread`. Its limit is that a running session gets a new tool only when BB next builds that session. See slice 3.

## The proposal

```text
bb looptender complete [--note TEXT]
bb looptender await-user [--note TEXT]
```

Neither command takes a loop name.

### Who may ask, and for which loop

The calling thread, for the one loop whose **current route** is that thread. The plugin finds the loop from the thread. It asks for nothing when there is no such loop, more than one, or a loop it cannot read. A lane, an earlier thread after a handoff, and the owning thread of a loop that now runs elsewhere are all refused.

`assignment_completion` loops are refused `complete`, as for Codex: a request cannot carry the reviewed declaration.

### How it travels

1. The plugin calls its host part on the device that holds the loop, as `pause` and `stop` do.
2. The host part runs `looptender complete --request --via bb-plugin --note-stdin -c CONFIG` (or `await-user`), with `BB_THREAD_ID` set to the calling thread. The note goes through standard input, never an argument, on this step.
3. The program checks everything below and writes one request file. It changes no control.
4. The loop's supervisor decides at its next check, before that check decides or sends anything.

An older `looptender` does not know `--request` and refuses. The plugin then says to update it, and never falls back to the direct command.

**Why not run the direct command?** It would work, and at once. But the direct command accepts any thread and also marks a paused loop complete. With an unconfirmed caller, the stricter request rules are the right ones, and they already exist.

### The request record

The files are the Codex ones, `complete.request` and `await-user.request` in `<state_dir>/native-lanes/requests`, so one reader, one expiry and one pending request serve both. The program creates the folder if needed. The thread is not given it.

```json
{
  "version": 2,
  "loop": "example-app",
  "requestedAt": "2026-12-26T09:00:00Z",
  "via": "bb-plugin",
  "binding": {
    "thread": "thr_example1",
    "ownerThread": "thr_example1",
    "ownerGeneration": 3,
    "controlAt": "2026-12-26T08:41:07Z",
    "task": "<sha256 of the task text and working agreement>",
    "goalId": "<goal ID, or empty>",
    "goalRevision": 2
  },
  "note": "Release notes are merged."
}
```

| Bound to | `complete` | `await-user` |
| --- | --- | --- |
| The current route's thread, and the owner and its generation | yes | yes |
| The control record (`controlAt`) | yes | no: this request may wait through a pause, as for Codex |
| The task text, working agreement and goal revision | yes | no |

A loop with no recorded owner has an empty owner and generation 0, and gaining an owner ends the request. Version 1 stays as it is for Codex. A build that knows only version 1 refuses a version 2 file and removes it, so a rollback never completes a loop by mistake.

The request is bound to the goal as it is when the agent asks. If the goal changed after the agent's turn began, the request does not show that. The Codex request has the same limit.

### What wins

The rules are those of the [Codex completion request](../native-lanes.md#a-codex-loop-says-it-is-finished) and [await-user request](../native-lanes.md#a-codex-coordinator-asks-for-a-person):

- **`complete`** is refused, not kept, when the loop is stopped, paused, off, held, waiting, being transferred, taken over or already complete, or when anything it is bound to changed. A pending `await-user` request wins over it.
- **`await-user`** is refused when the loop is stopped, archived or already waiting for a person. It waits while the loop is paused, off or completed. With `assignment_lifecycle`, the assignment review must pass for the request's thread, not the supervisor's own environment.
- The program checks first and the supervisor checks again under the control lock.

### Repeated, late and unknown

| Case | What happens |
| --- | --- |
| Asked again while one is pending | Nothing new is written. The answer says one is pending |
| Asked again after it was recorded | Refused: already complete, or already waiting |
| Not applied within 24 hours | Expires and is refused |
| The supervisor is not running | The request is written, and the answer says no supervisor answered and nothing is recorded until one runs |
| The call times out or BB drops it | The answer, if any, says the outcome is unknown and to read the status. The plugin does not retry. If the agent asks again, the pending rule and the control binding keep it to one recording |
| The file is removed but the save fails | Not complete, not held, not retried. The agent may ask again |

### What the agent and the person see

**The agent** gets `requested, not recorded yet`, with the expiry, and exit 0. A refusal gives the reason, says nothing was requested, and exits 1. `bb looptender status` gains the pending request on the loop's line, because a sandboxed thread needs a way to check. Once this ships, #1575's refusal message for a BB thread names the matching `bb looptender` command.

**The person** sees the existing `completion request:` and `request:` lines in `looptender status`. The thread's card, which shows neither today, gains them in slice 2. Those lines and the `complete` report say: "asked through the BB plugin as thread thr_example1, which BB does not confirm". The run log (`runs.jsonl`) records the same facts. The control history that `timeline` prints says it without the thread, because [that history holds no thread IDs](../diagnostics.md#saved-control-changes). It stays a declaration, not verified success. A hold set this way is lifted only by a person.

### What it does not grant

No resume, withdrawal, pause, stop, route, account or goal change, and no lane request. No writable folder, no change to a permission mode or sandbox, and no conversation, wake or send. The existing `pause` and `stop` commands are unchanged.

## Windows and Linux

The request, the plugin and the supervisor's part are the same everywhere. Reaching BB is not:

- **Linux and Windows, sandbox on:** expect the command to fail before it reaches BB. Nothing is requested, and `bb` says BB did not answer. Claude Code may ask to run it outside the sandbox, which its approvals decide. The plugin tool (slice 3) avoids the problem.
- **Other providers in BB:** unknown. The same command works where their sandbox allows local connections.
- **A thread on another device:** the plugin already routes to the loop's device. Not tested here.

Neither Linux nor Windows is claimed until a real sandboxed command has been run there.

## If BB cannot be reached: option B

If the live check fails on macOS, the fallback is the request folder. A person adds that one folder to the sandbox's writable folders for the loop, and the ordinary `looptender complete` writes the same version 2 request there itself, checking `BB_THREAD_ID` in place of the Codex session. Slices 1 and 2 below are needed either way. It costs a person a sandbox change for each loop, and that folder also takes lane requests while lanes are enabled. Looptender would print the folder to add and never change the sandbox.

## Slices

1. **The program (built).** `--request`, the version 2 record, the binding, and the supervisor's decision, with no plugin change. See [how it behaves](../native-lanes.md#a-bb-threads-request-through-the-plugin).
2. **The commands (built).** The two `bb looptender` commands, the pending request in `bb looptender status` and on the card, and the new wording in #1575's message. See [how to ask](../operations.md#ask-from-a-sandboxed-bb-thread).
3. **The plugin tool (built).** One tool for both declarations, `looptender_ask_for_this_loop`, using slice 1, offered to threads that have a loop. Its requests carry one new `via` value, `bb-plugin-tool`. The records say the request names the tool, where BB supplies the thread, and that Looptender did not check that: any process that can write the request folder can send the same value. See [who gets it](../operations.md#ask-from-a-sandboxed-bb-thread).

Each updates `docs/operations.md`, `docs/native-lanes.md` and the plugin's README. The live check, which came before slice 1, passed.

## Test plan

- **Decision table** for each request: every control state, each bound value changed in turn, a pending `await-user`, expiry, a future date, and no recorded owner.
- **Record:** version 1 still reads. Unknown fields, links, oversized files and a wrong loop are refused. The previous release refuses version 2 without completing the loop.
- **Races:** a stop, pause or goal change between the request and the check, a second request, and a failed save after the file is removed.
- **Plugin:** no loop, two loops, an unreadable loop, a lane, an earlier thread after a handoff, an older program, a timeout, and a note that never appears in the program's arguments.
- **False claim:** a call naming another thread is accepted as that thread, and its records say the caller was not confirmed. The test states the limit instead of hiding it.
- **Sandbox, macOS:** the test profile above with a stand-in for BB, plus the control without the local network rule.
- **Live, each with the owner's approval:** the check above, then one fictional loop finished from a sandboxed thread.

## AGENTS.md

A new sentence is needed, and slice 1 adds it. The plugin would carry an agent's declaration into a loop's controls for a caller it cannot confirm, and no earlier rule covered that. For the Engineering section:

> A BB thread may ask, through the looptender plugin, for its own loop to be marked complete or held for a person, and for nothing else: the plugin leaves one request, bound to that thread, the loop's owner and, for completion, its controls and goal, and the loop's supervisor records it at its next check or refuses it, with any stop, pause, hold or change winning; BB does not confirm which thread ran a plugin command, so the caller is a cooperative check and the records say so.

## Questions for the owner

Answered on 2026-12-27: as recommended, on all six.

1. **May the live check be run: one new thread, one turn, no loop?** Recommended: yes. It is the only thing that shows a real thread's sandbox reaches BB.
2. **If it passes, build option A?** Recommended: yes, after the v0.6.0 tag. If it fails, build option B.
3. **Is an unconfirmed caller acceptable for these two declarations?** Recommended: yes, with the records saying so. A person can undo both, and `pause` and `stop` already work this way. Separately, ask BB to tell plugins which thread it has confirmed; posting that needs your approval.
4. **Should the plugin leave a request, and not complete the loop at once?** Recommended: yes. It costs a wait until the next check, and keeps every hold and change ahead of the agent's word.
5. **Add the plugin tool as slice 3?** Recommended: yes. It is the better path on Linux and Windows, and BB supplies the thread.
6. **Add the AGENTS.md sentence above?** Recommended: yes, in slice 1.
