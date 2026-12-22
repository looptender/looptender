# Answering permission prompts while away

Status: decided by the owner on 2026-12-15. Every question at the end, P1 to
P11, was answered "yes" as recommended. Slice 1 (the phone answer on BB
threads, its records and the AGENTS.md sentence) is built
([user docs](../away-mode.md#permission-prompts-from-the-phone)); the rest is
not.

A permission prompt is an agent's harness asking its person before a step runs:
"allow this shell command?", "allow this file edit?", "allow this tool?". It
stops the work until someone answers. While the person is away, nobody answers,
so a lane can wait all night for a one-word yes.

This page proposes how a person can answer those prompts while away, and how
far Looptender may answer them on the person's behalf. It builds on
[away mode](away-mode.md), its Telegram channel and its
[Unleashed boxes](away-mode.md#11-unleashed-as-tick-boxes).

## Decided (owner direction, 2026-12-15)

- Ways other than the first may be offered, but an agent that looks at the
  screen and clicks comes last in the list.
- The coordinator's recommendation, which this page follows: build the first
  way first. A person answering one prompt from the phone is the person
  answering, not something done on their behalf, so it is not an Unleashed
  matter. Offer the "named threads may go ahead without asking" box at
  Unleashed. Offer the screen-reading agent last.

## Decided (owner answers, 2026-12-15)

The owner answered yes to all of P1 to P11 in
[section 9](#9-questions-for-the-owner-p1-to-p11), as recommended. In short:

- the phone answer comes first, at every level, with the narrowest allow only
  (P1, P2);
- a command or path reaches Telegram only in the fixed safe shape, and Allow
  is offered only then (P3);
- the named-threads box is offered at Unleashed after the sealed state, with
  its limits and its best-effort exclusions (P4, P6);
- the two changes to Unleashed sentence C in [section 8](#8-agentsmd) land
  word for word, as their own commit, with the box's first code slice (P5);
- the new AGENTS.md sentence in [section 8](#8-agentsmd) lands word for word,
  as its own commit, with the first code slice (P7);
- answered steps' details are kept on the device only (P8);
- options 2 and 3 are not built now (P9, P10);
- matching the harness's structured request against a fixed list is not
  reading transcript text (P11).

## 1. What happens today

Looptender never answers a permission prompt, on any harness.

| Harness | What Looptender does with a prompt today |
| --- | --- |
| BB thread | Reads `bb thread interactions list --json`. A pending interaction counts as waiting on a person, so no wake is sent (`internal/adapter/bb/bb.go`, `pendingInteraction`). |
| Antigravity and Grok Build over ACP | `session/request_permission` cancels the turn, answers `cancelled` and saves a hold ([acp-lanes.md](acp-lanes.md)). |
| Claude Code headless | The route's `permission_mode` is passed to the CLI. A headless turn cannot wait for an answer ([adapters.md](../adapters.md)). |
| Codex headless | The route's sandbox and approval settings are passed to the CLI. No permission state is read ([adapters.md](../adapters.md)). |
| Sessionpipe (observed) | `attention.needed` of kind `permission` reads as waiting on a person. Nothing is answered ([adapters.md](../adapters.md)). |

## 2. Three kinds of prompt

1. **Blocked, with no answer offered.** The harness or provider stopped the
   step itself and offers the person no choice: a refusal, a policy block, or a
   classifier that blocks without asking. There is nothing to answer, and
   nothing on this page tries. The loop holds for a person as it does today.
2. **The person's own setting.** A prompt from the permission mode, approval
   policy or allow list the person chose, with nothing marking it as more than
   that. The person may answer it. A box may answer it, within its limits
   ([4.2](#42-unleashed-box-named-threads-go-ahead-without-asking)).
3. **Offered to the person, but marked as more than their setting.** The
   harness offers the person a choice, but marks the prompt as coming from the
   provider, an administrator, a classifier's escalation, a protected path, a
   widening of the sandbox, or an "always ask" rule the person set
   themselves. The person may answer it, with the step shown in full. **No box
   ever answers it.** [Section 3](#3-structured-ways-to-answer-by-harness)
   lists where each harness marks these.

A prompt whose kind Looptender cannot read from a structured field counts as
kind 3.

Answering kind 2 or 3 is the person using a choice the harness itself put to
them, so it does not get round a provider's safeguard. Kind 1 is never
answered.

Separately, nothing on this page reads, presses or types into:

- **the operating system asking for the person**: Touch ID, a password, a
  keychain unlock, a privacy permission dialog (screen recording,
  accessibility, files) or an administrator prompt;
- **Looptender's own controls**: its presence checks, reviews, grants and
  confirmations.

## 3. Structured ways to answer, by harness

Read from primary sources on 2026-12-15. The last column is kind 3 from
[section 2](#2-three-kinds-of-prompt): prompts the harness offers the person
but marks as more than their own setting.

| Harness | Learn that a prompt is waiting | Answer it | Kind 3 |
| --- | --- | --- | --- |
| BB thread | `bb thread interactions list` and `show`: pending interactions of kind command, file change, plan, permission or question | `approve`, which BB's help describes as "for this turn", for command, file-change and plan interactions; `grant --scope turn` or `--scope session` for permission interactions; `deny` | Every permission interaction, since a grant lasts at least the rest of the turn (below). Whether BB marks the other cases in this column is not verified. |
| Claude Code | `PermissionRequest` hook: `tool_name`, `tool_input`, no tool-use id. Agent SDK `canUseTool`. `--permission-prompt-tool` names an MCP tool for non-interactive runs | Hook output `hookSpecificOutput.decision.behavior` `allow` or `deny`; `canUseTool` returns the same. `updatedPermissions` turns an allow into "always" | Explicit ask rules the person set; tools that need the user; connector tools an organization set to ask; removals of critical paths; writes to protected paths such as `.git` and `.claude`. Auto mode's classifier blocks without asking (kind 1). `PermissionRequest` does not run for a sandboxed command's network request, so those cannot be answered this way. ([permission modes](https://code.claude.com/docs/en/permission-modes), [hooks](https://code.claude.com/docs/en/hooks), [SDK permissions](https://code.claude.com/docs/en/agent-sdk/permissions)) |
| Codex | `codex app-server` requests `item/commandExecution/requestApproval` ([params](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/schema/typescript/v2/CommandExecutionRequestApprovalParams.ts)), `item/fileChange/requestApproval` ([params](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/schema/typescript/v2/FileChangeRequestApprovalParams.ts)) and `item/permissions/requestApproval` ([params](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/schema/typescript/v2/PermissionsRequestApprovalParams.ts)) | `decision`: `accept`, `acceptForSession`, an exec-policy or network amendment, `decline`, `cancel` ([command decisions](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/schema/typescript/v2/CommandExecutionApprovalDecision.ts)) | Sandbox escalation (outside the workspace, or network). Managed `prompt-user` rules, which arrive as `kind: "humanCommand"`, require "a fresh human decision", and accept only `accept`, `decline` or `cancel`. Every `item/permissions/requestApproval`. ([app-server README](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md), [approvals](https://learn.chatgpt.com/docs/agent-approvals-security)) |
| ACP (Grok Build, Gemini CLI, claude-agent-acp, codex-acp) | `session/request_permission`: `sessionId`, `toolCall` (`toolCallId`, `title`, `kind`, `locations`), `options` | `outcome: selected` with an `optionId` whose kind is `allow_once`, `allow_always`, `reject_once` or `reject_always`; or `cancelled` | ACP has no field for the origin, so every ACP prompt counts as kind 3 unless its agent documents one. ([tool calls](https://agentclientprotocol.com/protocol/tool-calls), [schema](https://agentclientprotocol.com/protocol/schema)) |
| Antigravity | No documented interface: approvals are cards in its own window | None | Leaving the sandbox; protected paths. ([permissions](https://antigravity.google/docs/cli-permissions)) |

**What "allow" means on each.** Looptender's allow is the narrowest one the
harness offers, and nothing that changes a setting:

| Harness | The narrowest allow | Is it "once"? |
| --- | --- | --- |
| BB | `approve` for command, file-change and plan interactions | BB calls it "for this turn". Whether it covers only this interaction is not verified. |
| BB | `grant --scope turn` for permission interactions | No. It covers every later step that needs the same permission for the rest of the turn, which can be long. |
| Claude Code | `allow` with no `updatedPermissions` | Yes, this call. |
| Codex | `accept` | Yes, this request. |
| ACP | `allow_once` | Yes. |

Never used: `grant --scope session`, `acceptForSession`, an exec-policy or
network amendment, `updatedPermissions`, `allow_always`.

**Antigravity has nothing to answer through**, so none of option 1 reaches it.

## 4. Option 1: answer through the harness

Both forms use only the harness's structured interface. Nothing reads the
screen.

### 4.1 The person answers one prompt from the phone

When a lane in the absence's scope stops on a prompt, Telegram gets one message:

```text
Away mode (Routine): a lane asks permission
Kind: shell command · git status --short
[Allow]  [Deny]  [Leave it waiting]
```

- **Who answers.** Only the paired person, through the poller, as with every
  other Telegram answer. The poller refuses to start in an agent's session (a
  cooperative check). This is the person answering, so it is not an Unleashed
  box and works at every level.
- **What it answers.** Exactly one prompt. The button carries the harness's
  prompt id, the absence's id and a digest of the details the message showed,
  as the one-tap "As recommended" answer does. Before answering, Looptender
  reads the prompt again: if it is no longer pending, its details no longer
  match the digest, or the absence ended, the tap answers nothing and says so.
- **What Telegram shows, and when Allow is offered.** Commands and paths often
  carry tokens, keys or URLs with credentials, and a masking rule can miss one.
  So a command or path goes to Telegram **only** when all of it fits a fixed
  safe shape ([P3](#9-questions-for-the-owner-p1-to-p11)):
  - a program from a fixed list, then words of letters, digits and `._/-`
    only;
  - no `=`, `:`, `@`, quotes or absolute path, and at most 120 characters in
    all;
  - no word longer than 32 characters, and no word over 16 characters that
    mixes letters and digits;
  - no word that starts with a known secret prefix (`ghp_`, `gho_`, `ghs_`,
    `ghu_`, `github_pat_`, `glpat-`, `sk-`, `xox`, `AKIA`, `ASIA`, `AIza`).

  When in doubt, no command is shown, and only Deny and Leave it waiting are
  offered. Examples, with fictional values, which the first code slice turns
  into table tests:

  | Command | Shown? | Why not |
  | --- | --- | --- |
  | `git status --short` | Yes | |
  | `npm test` | Yes | |
  | `gh auth login --with-token ghp_EXAMPLE0example0EXAMPLE0` | No | `ghp_` prefix, and a long word mixing letters and digits |
  | `tool --key sk-example-0000` | No | `sk-` prefix |
  | `aws configure set aws_access_key_id AKIAEXAMPLE000000000` | No | `AKIA` prefix |
  | `curl https://user:pass@api.example.com/` | No | `:` and `@` |
  | `deploy --token=abc123` | No | `=` |
  | `cat /home/example/notes.txt` | No | absolute path |
  | `run a1b2c3d4e5f6a7b8c9d0` | No | a word over 16 characters mixing letters and digits |

  When the command fits, the message shows it in full and offers **Allow**.
  Otherwise it shows only the kind ("shell command, not shown: it may carry a
  credential") and offers **Deny** and **Leave it waiting**. Nobody approves a
  step they cannot see.
- **Kind 3** prompts follow the same rule. A Codex `humanCommand` asks for "a
  fresh human decision", which an unseen command is not, so Allow is offered
  for one only when it is shown in full.
- **BB labels say what an allow may cover.** A BB permission interaction is
  answered "for the rest of this turn" or not at all, and the button says so:
  **Allow for this turn**. Until BB's `approve` is verified to cover only the
  interaction answered, a BB command or file-change button says **Allow (BB:
  may cover the rest of this turn)**. Slice 1 checks this first, so the label
  can narrow if it proves to be once.
- **An unknown outcome is shown and never retried.** If Looptender cannot
  tell whether an answer reached the harness (a `bb` timeout, a lost
  connection), the phone says so, the prompt is left to the person, and the
  answer is not sent again.
- **Honest limit.** On BB, any session with the `bb` command can already
  approve a thread's interactions, including an agent's. Looptender adds no
  such ability and does not close it; it only refuses to answer from an
  agent's session itself.
- **Where it works.** First on BB threads, where the interface exists and
  Looptender already reads it. ACP lanes need the worker to hold the prompt
  open instead of cancelling it, which is a later slice.

### 4.2 Unleashed box: named threads go ahead without asking

This is a new box, outside the list Unleashed sentence C closes. It needs the
owner's decision and the change to C in [section 8](#8-agentsmd)
([P4](#9-questions-for-the-owner-p1-to-p11)).

> **Let these threads go ahead without asking until I am back:** [thread A],
> [thread B]. Up to [5] steps in all. Only steps their own settings would
> ask about. Never a step from an "always ask" rule, the provider, an
> administrator or a classifier, a wider sandbox, a password or Touch ID,
> Looptender's own controls, a `looptender`, `keepgoing` or `bb` command, or an
> edit to rule files or Looptender's own files.
>
> Worst case: each named thread's agent takes up to that many steps it would
> otherwise have asked about, with whatever reach its settings give it, which
> may be no sandbox at all. A tool step can act outside this Mac (mail, a
> deploy, a connector), and anything the agent reads can steer what it asks
> for. An allowed command can also reach what this box excludes indirectly,
> through a script, `sh -c` or an interpreter, so those exclusions hold only as
> far as the agent cooperates.

- **How.** While the box holds, Looptender answers each kind 2 prompt of a
  named thread with the narrowest allow in
  [section 3](#3-structured-ways-to-answer-by-harness): BB `approve`, Claude
  Code `allow`, Codex `accept`, ACP `allow_once`. It never changes a permission
  mode, so there is nothing to restore: when the absence ends, or the box is
  spent or unticked, it stops answering and the next prompt waits as before.
  If Looptender stops running, the prompts wait.
- **The sealed state.** Looptender acts under this box only while the sealed
  away state holds, like every other box. It waits for that slice.
- **Who asks.** Sentence C lets Looptender act under a box only when the
  scoped project's coordinator loop asks. Here the ask is the named thread's
  own prompt, raised by its harness, and the coordinator is not involved. The
  change to C names this exception (P5).
- **Limits**, the same as every box under C:
  - named threads only, chosen at the device when the box is ticked, at most
    3; a thread started later is not covered;
  - 4 hours by default and at most 8, never past the absence's end;
  - 5 answers in all by default and at most 10, each counted before it is
    given;
  - no answer for a thread while its loop has a hold after a refusal, policy
    block, restriction or unknown outcome;
  - kind 2 only: never a BB permission interaction, never plan approvals or
    questions, never kind 3;
  - never a step that does what sentence C says no box may do, judged from
    the harness's structured request (the tool name and its input, not the
    transcript): a command whose program is `looptender`, `keepgoing` or `bb`;
    a file change to rule files (`AGENTS.md`, `CLAUDE.md`, `.claude/`,
    `.agents/`) or to Looptender's state and configuration folders. Such a
    step goes to the phone as in 4.1. This is a best-effort check: an
    allowed command can still reach these indirectly (a script, `sh -c`, an
    interpreter), so C's "no box exists for…" list holds for this box only as
    far as the agent cooperates;
  - an unknown outcome is never retried: the use stays counted, the thread's
    next prompts wait for the person, and the allow is not sent again.
- **Each answer pushes** ("Allowed for thread A: shell command, 2 of 5") and
  goes in the return summary.

### 4.3 In Studio

Studio on the device shows the same prompt with its full details and the same
answers. It is the person answering, as in 4.1.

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
  with the same label that does something else. It also cannot tell kind 2
  from kind 3.

Recommended: not built until a harness the owner uses has no structured
interface. Offered then at Unleashed, unticked, as a further change to C.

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
| `harness` | `bb`, `claude-code`, `codex`, `acp` |
| `prompt` | The harness's own prompt id |
| `kind` | The harness's structured kind (`command`, `file_change`, `tool`, `permission`) |
| `class` | `2` or `3`, from [section 2](#2-three-kinds-of-prompt) |
| `answer` | `allow`, `allow_turn` or `deny` |
| `by` | `person_phone`, `person_studio` or `box` |
| `count` | For a box: n of the limit |
| `details` | A digest of the details at the time of the answer |
| `at` | Time answered |

The record itself holds no command or path. So that the person can still see
afterwards what was allowed, the details are kept beside it in the device's
private away folder, readable only by the person's own account, shown only in
Studio on the device, never sent anywhere and deleted with the absence's other
records. Agents run as that same account, so an agent can read them too: that
boundary is cooperative, as it is for queued questions ([P8](#9-questions-for-the-owner-p1-to-p11)).

## 8. AGENTS.md

### Permission settings

Today:

> Routes are accounts the person already holds and is entitled to use;
> keepgoing does not create, rotate or disguise identities to avoid a
> provider's limits or enforcement, does not alter an agent's permission or
> safety settings beyond what the person configured, and adds nothing to a
> prompt meant to change what an agent is willing to do.

The box never changes a permission mode, so on paper it alters no setting. In
effect it is a temporary allow rule for the named threads, which the person
configured only by ticking the box, so the sentence should say so. Proposed,
as a new sentence after it, with the existing sentence unchanged:

> Looptender answers an agent's permission prompt only through the harness's
> own structured interface, one prompt at a time, with the narrowest allow
> the harness offers, and never changes a permission mode: when the person
> answers it, which is refused from an agent's session (a cooperative check),
> or, only while the sealed away state holds at the Unleashed level, for the
> threads the person named in a box they ticked, within its count and until
> they are back. A box never answers a prompt the harness marks as needing a
> person's own decision, widening the sandbox, coming from the provider, an
> administrator or a classifier, or from a rule the person set to ask, or
> whose origin it cannot read, nor a step its request shows as a Looptender,
> keepgoing or BB command or an edit to rule files or Looptender's own
> files, and never retries an answer whose outcome is unknown. Nothing answers a refusal, a policy block, a
> password, Touch ID or operating-system prompt, or Looptender's own controls.

### Unleashed sentence C

Today C closes the list of boxes ("Only these may ever be offered: …") and
says "Any other box needs a new decision by the owner and a new sentence
here." Proposed changes, the rest of C unchanged:

1. Add to the list, after "write to more folders":
   > ; answer, one at a time, the permission prompts of up to three threads
   > the person names, except a step this sentence says no box exists for, as
   > far as the harness's request shows it
2. Replace "and only when the scoped project's coordinator loop asks (a
   cooperative check)" with:
   > and only when the scoped project's coordinator loop asks (a cooperative
   > check) or, for the permission-prompt box, when a named thread's harness
   > raises the prompt

The next sentence of C, which names the boxes available now, would gain this
box only when it is built. The exception in the first change is honest about
its reach: an allowed command can do such a step indirectly, so for this box
C's "no box exists for…" list holds only as far as the agent cooperates.

### Provider safeguards

Today:

> keepgoing is never a way around a provider's safeguards.

No change. Kind 1 is never answered. Kind 3 is answered only by the person,
because the harness itself put that choice to the person.

### Transcript text

"It never reads transcript text to make a decision." No change, on this
reading, which the owner should confirm (P11): a box decides from the
harness's structured request, meaning its kind, its origin, the thread id
and the tool's own input (the program name and the files it would change).
That request is what the harness hands the person to answer, not the
conversation. The safe-shape check in 4.1 reads the same request, only to
decide what is shown.

## 9. Questions for the owner (P1 to P11)

All answered yes, as recommended, by the owner on 2026-12-15.

| # | Question | Recommendation |
| --- | --- | --- |
| P1 | Build 4.1, the phone answer, first, at every level? | Yes. |
| P2 | The narrowest allow only, never "always", "for this session" or an amendment? BB permission interactions as "Allow for this turn", from the person only? | Yes. |
| P3 | A command or path reaches Telegram only when it fits the fixed safe shape in 4.1 (including the 32-character word limit, no long mixed letters-and-digits words, and the secret prefixes), and Allow is offered only then? | Yes. Otherwise the phone offers Deny and Leave it waiting, and Allow waits for Studio on the device. |
| P4 | Offer the 4.2 box at Unleashed, with the text and limits above (3 threads, 4 to 8 hours, 5 to 10 answers in all), knowing that its exclusions of `looptender`, `keepgoing` and `bb` commands and of rule-file edits are best effort: an allowed command can reach them indirectly? | Yes, after the sealed state. |
| P5 | The changes to sentence C in [section 8](#8-agentsmd), word for word, including that C's "no box exists for…" list holds for this box only as far as the agent cooperates? | Yes, in the box's first code slice. |
| P6 | The box answers per prompt instead of changing the thread's permission mode? | Yes: nothing to restore, and a stopped Looptender leaves prompts waiting. |
| P7 | The new AGENTS.md sentence in [section 8](#8-agentsmd), word for word, with the first code slice? | Yes. |
| P8 | Keep each answered step's details on the device, for the person only, deleted with the absence's records? | Yes. |
| P9 | Option 2, the accessibility rule? | Not built until a harness you use has no structured way. Then Unleashed, unticked. |
| P10 | Option 3, the screen-reading agent? | Listed last and unticked, not built in this plan. |
| P11 | Does matching the harness's structured permission request (tool name, command, path) against a fixed list count as "reading transcript text to make a decision"? | No, as recommended by the coordinator: it is a structured field the harness hands the person, matched against a fixed list, never the conversation's text. The alternative is no content-based exclusion; then the box cannot keep off `looptender`, `keepgoing` and `bb` commands or rule-file edits, and should not be offered. |

## 10. Slices

1. BB threads: the phone answer (4.1), records, and the AGENTS.md sentence.
2. The Unleashed box (4.2) on BB threads, after the sealed state, with the
   change to C.
3. ACP lanes: hold a prompt open on the live connection so it can be answered,
   then 4.1 and 4.2 there.
4. Claude Code and Codex lanes, through the structured interfaces in section 3.

## Built in slice 1

- BB's installed CLI was read (not run against a prompt). An approval
  interaction carries `payload.subject` (`command`, `file_change`,
  `permission_grant`, `plan` or `tool_use`) and `payload.availableDecisions`
  (`allow_once`, `allow_for_session`, `deny`). `approve` sends `allow_once`
  when it is offered and otherwise **`allow_for_session`**, and BB shows
  `allow_once` as "Scope: turn". So the phone offers Allow only when the
  prompt lists `allow_once`, labels it "Allow this turn", and says Allow may
  cover the rest of the agent's turn. Slice 1 watches each loop's own BB thread, not its lanes.
- Only a command in the safe shape is shown and may be allowed; every other
  subject, including a permission grant, is shown by kind with Deny and Leave
  waiting only.
- The button carries a short reference to the local record (`pa:<ref>:<a|d|w>`)
  instead of the prompt id, absence id and digest themselves, to stay within
  Telegram's 64-byte limit. The record holds those three, and a tap is matched
  against the current absence, a fresh read of the prompt and its digest.
- Every BB prompt is recorded as class 3, since BB's origin is not read.
- The argument order `bb thread interactions show|approve|deny <interactionId> [thread]`
  is from `bb thread interactions <command> --help` of bb 0.51.0, and a test pins
  the exact argv Looptender builds.
- A prompt is recorded before its notice is sent, and the outcome of the send
  after it, as further lines in `away/permissions.jsonl` whose events older
  builds skip: an older build sees the prompt as asked and does not send it
  again. A certain failure is sent again at growing intervals, at most 6 tries.
  An unconfirmed send is repeated once with the same reference, so two copies
  still answer one prompt once. What has not reached the phone is in
  `away status` and `away summary`; prompts not yet read or sent are kept in
  `away/permission-gaps.json`, which older builds ignore
  ([details](../away-mode.md#permission-prompts-from-the-phone)).
- One check reads at most 5 prompts within 30 seconds and sends each notice
  before it reads the next prompt; the rest wait for the next check.

## Not verified

- Whether BB's `approve` covers only the interaction answered or every later
  step of that turn. BB's help says "for this turn". Until checked, a box
  treats `approve` as covering the turn and answers no BB prompt; slice 2
  starts by checking it.
- How BB reports the kind 3 cases: whether a pending interaction says it comes
  from an ask rule, a classifier, an administrator rule, a sandbox escalation
  or a protected path. Until that is checked, the box answers no BB prompt
  whose origin it cannot read, which may mean none.
- What a Claude Code `--permission-prompt-tool` receives and must return.
- Whether `codex mcp-server` still exists; only `codex app-server` was read.
- Whether answering a BB interaction from outside BB reaches the underlying
  harness in the same way as answering it in BB's own window. Nothing was
  answered while writing this page.
- Nothing on this page was run against a real harness.
