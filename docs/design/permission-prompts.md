# Answering permission prompts while away

Status: draft, needs a decision. Nothing here is built. The direction was
decided on 2026-12-15 (below). The questions at the end are still open.

A permission prompt is an agent's harness asking its person before a step runs:
"allow this shell command?", "allow this file edit?", "allow this tool?". It
stops the work until someone answers. While the person is away, nobody answers,
so a lane can wait all night for a one-word yes.

This page proposes how a person can answer those prompts while away, and how
far Looptender may answer them on the person's behalf. It builds on
[away mode](away-mode.md) and its Telegram channel.

## Decided (owner direction, 2026-12-15)

- Ways other than the first may be offered, but an agent that looks at the
  screen and clicks comes last in the list.
- The coordinator's recommendation, which this page follows: build the first
  way first. A person answering one prompt from the phone is the person
  answering, not something done on their behalf, so it is not an Unleashed
  matter. Offer the "named threads may run without asking" box at Unleashed.
  Offer the screen-reading agent last.

## Still needs the owner's answer

Questions P1 to P9 in [section 9](#9-questions-for-the-owner-p1-to-p9): the box
texts and limits, what the phone shows of a prompt, the AGENTS.md wording, and
whether options 2 and 3 are offered at all.

## 1. What happens today

Looptender never answers a permission prompt, on any harness.

| Harness | What Looptender does with a prompt today |
| --- | --- |
| BB thread | Reads `bb thread interactions list --json`. A pending interaction counts as waiting on a person, so no wake is sent (`internal/adapter/bb/bb.go`, `pendingInteraction`). |
| Antigravity and Grok Build over ACP | `session/request_permission` cancels the turn, answers `cancelled` and saves a hold ([acp-lanes.md](acp-lanes.md)). |
| Claude Code headless | The route's `permission_mode` is passed to the CLI. A headless turn cannot wait for an answer ([adapters.md](../adapters.md)). |
| Codex headless | The route's sandbox and approval settings are passed to the CLI. No permission state is read ([adapters.md](../adapters.md)). |
| Sessionpipe (observed) | `attention.needed` of kind `permission` reads as waiting on a person. Nothing is answered ([adapters.md](../adapters.md)). |

## 2. What a prompt is, and what it is not

A permission prompt comes from a setting the person chose: the harness's
permission mode, approval policy or allow list. Answering it is the person
using their own setting. It is not a refusal, a policy block or an account
restriction, and answering it does not get round a provider's safeguard.

Some prompts look the same but are not the person's setting. These are never
answered by any option on this page, and Looptender never offers them on the
phone:

- **A provider's safeguard.** A step the provider blocked or flagged for its own
  reasons: a refusal, a safety classifier's block, or a check the provider runs
  on top of the person's settings. [Section 3](#3-structured-ways-to-answer-by-harness)
  says where each harness marks one.
- **The operating system asking for the person.** Touch ID, a password, a
  keychain unlock, a privacy permission dialog (screen recording,
  accessibility, files) or an administrator prompt. Nothing on this page reads,
  presses or types into any of these.
- **Looptender's own controls.** Its presence checks, reviews, grants and
  confirmations. An answer here never comes from an agent or from Looptender.

A third kind sits between: a prompt the harness says needs a person's own
decision, such as one an administrator's rule requires a human to answer, or
one that widens the agent's sandbox. The person may answer it; a box never
does.

When Looptender cannot tell which kind a prompt is from a structured field, it
treats it as needing the person and no box answers it.

## 3. Structured ways to answer, by harness

Read from primary sources on 2026-12-15. The last column lists what the
harness's own documentation says comes from the provider, an administrator, a
classifier or a sandbox boundary rather than only from the person's settings.
A block or refusal is a safeguard and is never answered. A prompt that asks
for a person's own decision may be answered by the person, never by a box.

| Harness | Learn that a prompt is waiting | Answer it | Not only the person's setting |
| --- | --- | --- | --- |
| BB thread | `bb thread interactions list` and `show`: pending interactions of kind command, file change, plan, permission or question | `approve` (this turn), `grant --scope turn` or `session`, `deny` | BB passes on the underlying harness's prompt. Whether it marks the cases in the next rows is not verified. |
| Claude Code | `PermissionRequest` hook: `tool_name`, `tool_input`; no tool-use id. Agent SDK `canUseTool`. `--permission-prompt-tool` names an MCP tool for non-interactive runs | Hook output `decision.behavior` `allow` or `deny`; `canUseTool` returns the same | Auto mode's classifier blocks risky actions itself. Some prompts no mode or allow rule can approve: removals of critical paths, connector tools an organization set to ask, and tools that need the user. Writes to protected paths such as `.git` and `.claude` prompt in default mode. ([hooks](https://code.claude.com/docs/en/hooks), [permission modes](https://code.claude.com/docs/en/permission-modes), [SDK permissions](https://code.claude.com/docs/en/agent-sdk/permissions)) |
| Codex | `codex app-server` requests `item/commandExecution/requestApproval` (`kind`, `threadId`, `turnId`, `itemId`, `approvalId`, `command`, `cwd`, `reason`), `item/fileChange/requestApproval` and `item/permissions/requestApproval` | `decision`: `accept`, `acceptForSession`, an exec-policy or network amendment, `decline`, `cancel` | Sandbox escalation (outside the workspace, or network). Managed `prompt-user` rules arrive as `kind: "humanCommand"` and demand a fresh human decision. An auto-review agent may decide instead. ([app-server schema](https://github.com/openai/codex/tree/main/codex-rs/app-server-protocol/schema/typescript/v2), [app-server README](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md), [approvals](https://learn.chatgpt.com/docs/agent-approvals-security)) |
| ACP (Grok Build, Gemini CLI, claude-agent-acp, codex-acp) | `session/request_permission`: `sessionId`, `toolCall` (`toolCallId`, `title`, `kind`, `locations`), `options` | `outcome: selected` with an `optionId` whose kind is `allow_once`, `allow_always`, `reject_once` or `reject_always`; or `cancelled` | Whatever the agent behind it marks; ACP itself has no field for it. ([tool calls](https://agentclientprotocol.com/protocol/tool-calls), [schema](https://agentclientprotocol.com/protocol/schema)) |
| Antigravity | No documented interface: approvals are cards in its own window | None | Leaving the sandbox; protected paths still prompt in its auto mode. ([permissions](https://antigravity.google/docs/cli-permissions)) |

What this means for the options below:

- **Allow once is the only answer Looptender ever gives**: BB `approve` or
  `grant --scope turn`, Claude Code `allow` with no `updatedPermissions`, Codex
  `accept`, ACP `allow_once`. Never `grant --scope session`, `acceptForSession`,
  an amendment, `updatedPermissions` or `allow_always`, which would change a
  setting for the rest of the session.
- **The person may answer more than a box may.** A prompt the documentation says
  needs a human (Claude Code's "tools that need the user", Codex's
  `humanCommand`) or that widens the sandbox (Codex escalation, protected
  paths) may be answered by the person on the phone, with details shown. A box
  never answers it.
- **Antigravity has nothing to answer through**, so none of option 1 reaches it.

## 4. Option 1: answer through the harness

Two forms. Both use only the harness's structured interface. Nothing reads the
screen.

### 4.1 The person answers one prompt from the phone

When a lane in the absence's scope stops on a prompt, Telegram gets one message:

```text
Away mode (Standard): a lane asks permission
Kind: shell command
[Allow once]  [Deny]  [Leave it waiting]
```

- **Who answers.** Only the paired person, through the poller, as with every
  other Telegram answer. The poller refuses to start in an agent's session (a
  cooperative check). This is the person answering, so it is not an Unleashed
  box and works at every level.
- **What it answers.** Exactly one prompt: the one the message names, by the
  harness's own id. The button carries that id and the absence's id. Before
  answering, Looptender reads the prompt again; if it is no longer pending, or
  the absence ended, the tap answers nothing and says so.
- **Scope.** Once only: BB `approve`, or `grant --scope turn`; ACP's
  `allow_once` option. Never "always" or "for this session" from the phone.
- **What it shows.** The kind always. The command or path only when the person
  turned on prompt details for Telegram at the device ([P3](#9-questions-for-the-owner-p1-to-p9)).
  Without details, **Allow once** is not offered: nobody approves a step they
  cannot see. Deny and Leave it waiting still are.
- **What is never offered.** Anything in [section 2](#2-what-a-prompt-is-and-what-it-is-not)'s
  list, and any prompt whose kind the harness does not report in a structured
  field.
- **Honest limit.** On BB, any session with the `bb` command can already
  approve a thread's interactions, including an agent's. Looptender adds no
  such ability and does not close it; it only refuses to answer from an
  agent's session itself.
- **Where it works.** First on BB threads, where the interface exists and
  Looptender already reads it. ACP lanes need the worker to hold the prompt
  open instead of cancelling it, which is a later slice.

### 4.2 Unleashed box: named threads run without asking

> **Let these threads go ahead without asking until I am back:** [thread A],
> [thread B]. At most [20] answers each. Never a provider's safeguard, a
> password or Touch ID, or Looptender's own controls.

- **How.** While the box holds, Looptender answers each permission prompt of a
  named thread with "allow once", one at a time, through the same interface as
  4.1. It does not change the thread's permission mode, so there is nothing to
  restore: when the absence ends, or the box is spent or untoggled, it simply
  stops answering, and the next prompt waits as before. If Looptender stops
  running, the prompts wait.
- **Limits.**
  - Named threads only, chosen at the device when the box is ticked: at most 3.
    A thread started later is not covered.
  - Until the absence ends, and never past its ceiling.
  - At most 20 answers per thread (person-adjustable up to 50); then the box is
    spent for that thread and the next prompt goes to the phone as in 4.1.
  - Only kinds the harness reports as a command, a file change or a tool use.
    Plan approvals and questions are not permission prompts and are never
    answered.
  - Never a prompt in the last column of [section 3](#3-structured-ways-to-answer-by-harness),
    or one whose origin the harness does not report. Those go to the phone.
- **Each answer pushes** ("Allowed for thread A: shell command, 4 of 20") and
  goes in the return summary.
- **Why Unleashed.** It is Looptender answering for the person, with no person
  looking at each step. The worst case is what each named thread's agent could
  do with every step allowed, within its harness's own sandbox.

### 4.3 In Studio

Studio on the device shows the same prompt with its full
details and the same three answers. It is the person answering, as in 4.1.

## 5. Option 2: a fixed accessibility rule

A rule that presses one named control in one named app, for example "the
Allow button of the approval sheet in app X", found through the macOS
accessibility interface by its role and label, never by screen position.

- **Only where no structured way exists.** Never for a harness with one.
- **Needs the person to grant Looptender accessibility access** in System
  Settings. That grant lets Looptender press anything in any app, not only the
  named control, so the grant itself is the worst case.
- **Never** on system dialogs, Touch ID or password sheets, System Settings, or
  Looptender's own windows.
- **Worst case:** the app changes its window, and the rule presses a control
  with the same label that does something else.

Recommended: not built until a harness the owner uses has no structured
interface. Offered then at Unleashed, unticked.

## 6. Option 3: an agent that sees the screen and clicks

Last in the list, unticked, and Unleashed only. The box must print its worst
case in full:

> Anything the person could do at their unlocked Mac without typing their
> password: signed-in browser sessions, a terminal that can push, messages,
> deleting files, an unlocked password manager, and Looptender's own one-click
> controls.

- It reads the screen, so it reads whatever is on it, including content
  Looptender otherwise never reads.
- It cannot be limited to one prompt in a way Looptender can check.
- It would need the same accessibility grant as option 2, plus screen
  recording.

Recommended: listed for completeness, not built in this plan.

## 7. Records

Every answer, by the person or by a box, writes one decision record under the
absence:

| Field | Value |
| --- | --- |
| `absence` | The absence's opaque id |
| `thread` | The thread or lane id |
| `harness` | `bb`, `acp`, … |
| `prompt` | The harness's own prompt id |
| `kind` | The harness's structured kind (`command`, `file_change`, `tool`) |
| `answer` | `allow_once` or `deny` |
| `by` | `person_phone`, `person_studio` or `box` |
| `count` | For a box: n of the limit |
| `at` | Time answered |

The command or path is not stored. The record says what kind of step was
allowed and where, not what it said. Studio's return summary lists the
records; Telegram pushes each box answer as it happens.

## 8. AGENTS.md

### Permission settings

Today:

> Routes are accounts the person already holds and is entitled to use;
> keepgoing does not create, rotate or disguise identities to avoid a
> provider's limits or enforcement, does not alter an agent's permission or
> safety settings beyond what the person configured, and adds nothing to a
> prompt meant to change what an agent is willing to do.

Option 1 as proposed does not change a thread's permission mode, so it does not
alter a setting. But answering a prompt for the person (4.2) is close enough
that the sentence should say so. Proposed, as a new sentence after it, with the
existing sentence unchanged:

> Looptender answers an agent's permission prompt only through the harness's
> own structured interface, one prompt at a time and only to allow it once:
> when the person answers it, or while the person is away at the Unleashed
> level, for the threads they named in a box they ticked, within its count and
> until they are back. It never answers a provider's safeguard, a refusal, a
> policy block, a password, Touch ID or operating-system prompt, or its own
> controls, and never changes a permission mode.

Options 2 and 3 would each need a further sentence, written when and if they
are approved.

### Provider safeguards

Today:

> keepgoing is never a way around a provider's safeguards.

No change. [Section 2](#2-what-a-prompt-is-and-what-it-is-not) is how this
design keeps to it: a prompt that is a safeguard, or that cannot be shown not to
be one, is never answered.

### Transcript text

"It never reads transcript text to make a decision." No change. A box decides
from the harness's structured kind and the thread id only. The command text is
shown to the person, if they turned details on, and never read to decide.

## 9. Questions for the owner (P1 to P9)

| # | Question | Recommendation |
| --- | --- | --- |
| P1 | Build 4.1, the phone answer, first, at every level? | Yes. |
| P2 | Phone answers allow once only, never "always" or "for this session"? | Yes. |
| P3 | Does Telegram show the command or path? | Only with a "prompt details on Telegram" setting, off by default, set at the device. Without it, Allow is not offered. |
| P4 | Offer the 4.2 box at Unleashed, with the text above? | Yes. |
| P5 | The box's limits: at most 3 named threads, 20 answers each (adjustable to 50), until back? | Yes. |
| P6 | The box answers per prompt instead of changing the thread's permission mode? | Yes: nothing to restore, and a stopped Looptender leaves prompts waiting. |
| P7 | Add the AGENTS.md sentence in [section 8](#8-agentsmd), word for word, with the first code slice? | Yes. |
| P8 | Option 2, the accessibility rule? | Not built until a harness you use has no structured way. Then Unleashed, unticked. |
| P9 | Option 3, the screen-reading agent? | Listed last and unticked, not built in this plan. |

## 10. Slices

1. BB threads: the phone answer (4.1), records, and the AGENTS.md sentence.
2. The Unleashed box (4.2) on BB threads, after the sealed state if the owner
   wants it enforced rather than advisory.
3. ACP lanes: hold a prompt open on the live connection so it can be answered,
   then 4.1 and 4.2 there.
4. Claude Code and Codex lanes, through the structured interfaces in section 3.

## Not verified

- How BB reports the cases in the safeguard column: whether a pending
  interaction says it comes from a classifier, an administrator rule, a
  sandbox escalation or a protected path. Until that is checked, the box in 4.2
  answers no BB prompt whose origin it cannot read, which may mean none.
- What a Claude Code `--permission-prompt-tool` receives and must return.
- Whether `codex mcp-server` still exists; only `codex app-server` was read.
- Whether answering a BB interaction from outside BB reaches the underlying
  harness in the same way as answering it in BB's own window. Nothing was
  answered while writing this page.
- Nothing on this page was run against a real harness.
