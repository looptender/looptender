# Guided setup

Commands below use `looptender`. A v0.2.0 release archive provides the executable under its earlier name, and a v0.2.0 CLI names its files that way too; see [installing looptender](install.md). Since v0.3.0, the CLI, configuration (`looptender.yaml`), and directories use the `looptender` names below (keeping compatibility with existing `keepgoing` setups). Keep using the path your installed build prints; existing loops are not migrated.

`looptender init` builds a disabled loop without editing YAML or installing a loop skill. This command requires v0.1.2 or newer; the v0.1.1 release does not include it. Follow the [installation instructions](../README.md#install), then check `looptender version` before using this guide. If using a separate development binary, substitute its absolute path for `looptender`.

## First loop

From an existing Git project with at least one commit, run:

```sh
looptender init
```

Setup detects `codex`, `claude`, `bb`, Grok Build's `agent` or `grok` and Antigravity's `agy` on `PATH`; the desktop `cursor` launcher is not a headless CLI. A BB target needs an existing thread ID; headless targets start a new session on their first wake and resume that session afterward. Setup does not attach to existing headless or IDE conversations.

**On a terminal**, `init` asks four questions, and checks each answer as it is given, asking again when one cannot be used:

1. The loop's name (default: the project directory's name). A name already set up is refused here, before the plan.
2. The task and how to tell it is done.
3. Which agent to keep going, chosen from a numbered list of the CLIs found. There is no default when more than one is found.
4. For a BB thread, its ID. Setup asks BB for the thread (`bb thread show`, read only) to learn its provider. If that fails, setup says [what happened](#when-bb-does-not-confirm-the-thread) and asks for the provider label to continue without confirming the thread, or for the ID again. Then, in a person's terminal, it asks whether to bring that conversation's context into project memory (default Not now; see below). A Claude Code thread that is not in Full Access [may be unable to mark the loop complete](#a-claude-code-bb-thread-may-be-refused). For a headless Claude Code or Codex agent in a person's terminal, the fourth question is instead whether to [let it change files and finish](#let-a-headless-agent-edit-files) (default no; from v0.6.0).

When the checkout has a remote on github.com, setup also offers a [limit on open pull requests](#limit-open-pull-requests). Blank means no limit.

The project is the current directory; setup asks for one only when that is not a Git checkout with a commit. Everything else takes a default: the agent's current login and configured model, no other routes, a goal recorded from the task, and the standard limits. For a BB thread, no takeover by a new conversation is set up and BB is not asked about one; `--new-thread-provider` or `init --advanced` sets one up. The plan lists the defaults that were used once; a default replaced by a flag such as `--model` or `--fallback` is not listed. `looptender init --advanced` asks every question instead: task file, goal, account, model, quota group, model policy, standard route list, takeover, fallbacks and limits. A setup that continues another loop (`--succeeds`) always asks every question.

To create the setup, type the loop's name at the last question. Anything else, including `yes`, cancels with nothing written. Before that question, setup discards everything already typed or pasted into the terminal, so the name has to be typed after the plan is shown. When an answer is refused while more input is already waiting, as when answers are typed ahead or a script written for the full question list is run on a terminal, setup stops with nothing written instead of asking again, so the remaining lines are never read as answers to other questions. The task is read as one line. When more input arrives with it, because the task was pasted as several lines or later answers were typed ahead, setup cannot tell which, so it stops with nothing written and says both; answer each question after it appears, with the task on one line, or give `--task-file`.

These protections need the terminal to report input waiting to be read and to discard it. macOS and Linux terminals do. Where the terminal cannot (other systems, including Windows consoles), or the query fails, the four-question setup does not run at all: `init` writes nothing and says to use `looptender init --advanced`, or the flags with `--non-interactive`. On such a terminal, `--advanced` stops at the first refused answer instead of asking again, and says that is because the terminal cannot report waiting input.

**Answers piped on stdin** (stdin is not a terminal) follow the full question list, without the offer of a [limit on open pull requests](#limit-open-pull-requests), in the same order as before, with the same defaults, so a script that answers every question keeps its meaning. Such a script gets no confirmation question. An answer that cannot be used (a blank task, a bad name, a project that is not a Git checkout with a commit, an agent that was not found, a blank BB thread or provider label, a BB thread ID given as the provider label) stops setup at that question, with nothing written, instead of being asked again, so later answers are never read as answers to the wrong question. `--non-interactive` with flags remains the way to script setup.

The wizard shows the target, project, account directory when explicitly selected, quota groups, fallback order, operating limits, and future probe behavior. It does not run providers, test authentication, create accounts, alter permissions, enable supervision, or install a scheduler. For a BB thread the wizard asks BB for the thread's permission mode, and for a Claude Code thread in a sandboxed mode also for BB's sandbox setting (from v0.7.0), to say whether the agent can [mark the task complete](#let-the-agent-mark-the-task-complete).

It writes `looptender.yaml` (a file an earlier release wrote under the earlier name is still read), `prompt.md`, and, if needed, `fallbacks.yaml` into a **new** directory beneath the OS user configuration directory:

- macOS: `~/Library/Application Support/looptender/loops/<name>`
- Linux: `$XDG_CONFIG_HOME/looptender/loops/<name>` or `~/.config/looptender/loops/<name>`
- Windows: `%AppData%\looptender\loops\<name>`

On a computer where the tool already keeps its files in a directory under its earlier name, the directory is `loops/<name>` in that directory; see [per-user directories](configuration.md#per-user-directories).

Runtime state will live in that directory's `state` subdirectory. `--directory` selects a different new directory. Setup refuses paths inside the project or any Git checkout, including paths reached through existing symlinks, and refuses existing destinations even if empty. New directories use mode `0700` and files use `0600` on Unix; existing parent permissions are preserved. On Windows, setup sets no permissions: the new files are as private as the folder they are created in. Keep the default, or [make another folder private](windows.md#who-can-read-looptenders-files). Tasks and account configuration paths stay outside the checkout; account files are never copied.

**Task files are imported once.** Setup copies the entered task, stdin, or `--task-file` contents into the generated `prompt.md`. Later edits to the original task file do not update that snapshot. Supervision rereads the saved `loop.prompt_file` (generated as `prompt.md`) when preparing task prompts; edit that saved file to revise future prompts while preserving its control instructions. Already-sent messages are unchanged. looptender does not follow referenced documents or detect whether the task wording has become stale.

**A goal file is not imported (from v0.7.0).** `init --non-interactive --goal-file FILE` records a goal that refers to the file where it is, writes no `task.md`, and tells the agent to read the file at the start of every turn, so a saved edit reaches its next turn. Setup checks the file once (a regular file of valid UTF-8, at most 1 MiB, not empty) and does not read or track it afterwards. It does not go with `--task`, `--task-file`, `--with-goal=false`, `--succeeds`, `--memory-work` or `--role coordinator`. A goal file outside the project needs a rule before a headless Claude Code can read it: `--agent-permissions edit` adds one for that file only, when its path is plain (no spaces or rule characters) and not on Windows. Where no such rule can be added, or another route of the loop runs Claude Code, setup refuses and says to move the goal file into the project. `looptender start --goal FILE` uses this and then starts the loop after one review; see [start a loop from a text file](any-editor.md).

**Task-file admission (v0.4.0).** Both task-only and `--with-goal` imports
accept at most 1,048,576 raw bytes of valid UTF-8, matching the stdin import
limit. Blank-only input is refused. Leading/trailing whitespace, newlines and
indentation count toward the limit and are preserved: goal `task.md` is exact;
task-only `prompt.md` adds the existing policy framing around the task. A file
one byte over the limit is refused, never truncated, before the setup directory
is created. The input file is unchanged. This narrows the earlier task-only
file path, which did not enforce a byte or UTF-8 limit. It does not change inline
`--task`, wizard or runtime prompt-reading policy, and does not guarantee that a
composed message fits every adapter.

Task-file content is read only from an acquired regular-file descriptor;
symlinks to regular files remain supported. Unix acquisition uses nonblocking
open before descriptor validation. Windows checks native disk-handle type and
regular-file metadata before reading; other unsupported platforms refuse file
import explicitly. These checks are not a universal file-I/O deadline or an
immutable snapshot against another process editing a regular file in place.
No background reader, automatic splitting or input-file rewrite is performed.

### Refused because of PATH

`service install`, a background start in a BB thread and Studio's coordinator
launch refuse a `PATH` that has a relative or empty entry, or an entry in a
folder the loop's agent may write, such as the project's own `bin`, or a program
such as `git` that is a link into one. Nothing is changed. The message names
each one and ends with the same command and a `PATH` that passes. Copy and run that, for example:

```sh
PATH='/usr/local/bin:/usr/bin:/bin' /usr/local/bin/looptender service install -c /private/example-loop/looptender.yaml
```

`init` writes the full path of the agent program it finds on `PATH` into the
configuration. When that program is in the project, or is a link into it, `init`
writes nothing and ends with the same command and a `PATH` that finds another
copy. It only warns about a program in another folder the agent may write, such
as a temporary folder; `service install` refuses that. For an existing loop the
message names the setting to change, for example `loop.claude.cli`.

The service keeps that `PATH`, so check that the agent's program is still found
in it. If the looptender program itself is in such a folder, install it
elsewhere first, for example in `~/.local/bin`. For a refused coordinator
launch, stop Studio and start it with the command shown. See
[what a service may record](services.md#which-path-and-executable-a-service-may-record).

### When BB does not confirm the thread

Setup tells these apart by whether `bb` started, its exit code and the error code in its JSON answer. It never prints `bb`'s own output.

| Setup says | What happened | What to do |
| --- | --- | --- |
| "BB has no thread …" | BB answered that the ID does not exist. | Copy the ID again from `bb status` in that thread. |
| "the bb program could not run" | `bb` did not start, or exited with a code that means a program was not found or cannot be run (126 or 127, or 9009 on Windows). The thread was not checked, so its ID may be right. | Make `bb status` work in this terminal. `bb`, or a program it needs such as `node`, may be missing from `PATH`. |
| "bb did not answer" | `bb` ran for 10 seconds without answering, or was stopped. The thread was not checked. | Check that BB is running. |
| "BB could not confirm thread …" | Anything else, with `bb`'s exit code when there is one. This includes BB not running, and an archived or deleted thread. | Check that BB is running, then check the ID. |

The provider label question then accepts:

- **A label Looptender knows:** `claude-code`, `codex`, `pi`, or one that starts with `acp-`.
- **Any other label,** once you enter it a second time. BB can have providers Looptender does not know, so these are confirmed, not refused.
- **A BB thread ID** (`thr_…`), which is never saved as a label. Setup takes it as the thread's ID and asks BB about that thread.
- **Nothing,** to enter the thread ID again. With `--thread`, setup stops instead, with nothing written.

`init --advanced` asks for the label without asking BB first, and treats an unknown label or a thread ID the same way. Where the terminal cannot report waiting input, it accepts an unknown label the first time and stops at a thread ID.

Scripts are not asked to confirm a label: any label is used as given, except a thread ID, which is refused with a reason and nothing written, both on stdin and with `--provider`.

### Let a headless agent edit files

A headless Claude Code or Codex turn cannot stop to ask you for permission. Unless the account's own settings allow edits, Claude Code refuses them and Codex runs read-only. The loop then keeps sending turns that change nothing.

**From v0.6.0, setup asks once.** On a terminal, after you choose Claude Code or Codex, `init` lists the exact settings and asks whether to give them. Enter means no. Only `yes` or `y` writes them, and only to the new loop's configuration.

| Agent | What a yes writes | What it lets the agent do |
| --- | --- | --- |
| Claude Code | `permission_mode: acceptEdits`, and `--allowedTools` with one exact rule each for this loop's `complete` and `await-user` commands. If the task is over 32 KiB, one more rule lets it read this loop's `task.md` | Create, change and delete files in the project, mark this loop complete, and ask for you |
| Codex | `sandbox: workspace-write` | Change files in the project and run commands inside Codex's sandbox. It asks for completion [another way](#let-the-agent-mark-the-task-complete) |

- **Not given.** Claude Code gets no other command that needs approval, such as your tests or `git commit`, and no other looptender command. Codex keeps `.git` read-only, so it cannot commit, and gets no network access. Setup never uses a mode that skips permission checks. Rules in the provider's own settings still apply.
- **In a script.** `--agent-permissions edit` writes the same settings, and `none` writes nothing and asks nothing. Without the flag, non-interactive setup and answers piped on stdin write nothing.
- **A person's step.** `edit` is refused in an agent's session, and the question is not asked there. This is a cooperative check.
- **If you say no,** setup's plan and `doctor` say what will not work and name the settings to add ([what doctor checks](diagnostics.md#permission-to-edit-files)).
- **When it does not apply.** With `--role coordinator` the profile sets the permissions. Setup with a WORK memory binding does not ask, and refuses the flag.
- **Fallbacks.** The settings cover the first route only. `init` and `fallbacks add` warn when a fallback has none.
- **Existing loops** do not change.

To add the edit permission to an existing loop, put one line in the agent's block in `looptender.yaml`:

```yaml
loop:
    claude:
        permission_mode: acceptEdits
```

```yaml
loop:
    codex:
        sandbox: workspace-write
```

### Let the agent mark the task complete

The agent runs `looptender complete` itself when the work is done. If the command is refused, the loop does not know the task is finished and keeps sending turns, up to any send limit or deadline.

**Claude Code.** `acceptEdits` approves file edits and a few file commands such as `mkdir` and `rm` in the project. Any other command outside Claude Code's read-only set needs an allow rule ([permission modes](https://code.claude.com/docs/en/permission-modes), read 2026-12-24). A yes in setup writes the two rules. To add them by hand, copy each command from the loop's `prompt.md` exactly, quotes included:

```yaml
loop:
    claude:
        permission_mode: acceptEdits
        extra_args:
            - --allowedTools
            - Bash('/opt/example/bin/looptender' complete -c '/opt/example/loop/looptender.yaml' --note 'Task completed and verified')
            - Bash('/opt/example/bin/looptender' await-user -c '/opt/example/loop/looptender.yaml' --note 'Human input required; see the conversation')
```

- **Exact text only.** Another configuration, note, option or command is refused, so the rules cannot act on another loop. A loop set up with these permissions tells its agent to run the commands exactly as written.
- **A wider rule covers every loop.** `Bash(/opt/example/bin/looptender complete:*)` also works when the path has no space, but it allows `complete` with any configuration.
- **A space in the program's path** needs the quoted form. An unquoted rule does not match.
- **Other characters.** Setup writes no rule when the program's or the configuration's path contains a comma, parenthesis, quote, colon, backslash or glob character, or on Windows, where the form is not verified. Run `looptender complete` yourself there.
- **The bare name** `looptender` does not match, because the agent runs the program by its path.
- **`cortex recall`** is not in the rules. `doctor` names a rule for it when the loop has project memory.
- **The login check.** `doctor` still checks the login when `extra_args` holds only allow rules. Any other argument turns that check off.

Checked on 2026-12-25 with Claude Code 2.1.354 on macOS and a real small model: each rule form above; and two loops made by the question above, one with a task sent in the prompt and one with a long task read from `task.md`. Each edited one file and completed in its first turn. The looptender program's path had a space. The person checks were stubbed in that build, because the run was not started from a person's terminal. A subscription login, Linux and Windows were not checked.

**Codex.** `complete` writes to the loop's state folder, which Codex's sandbox refuses. What the agent can do instead depends on the route's sandbox:

- **`workspace-write`:** the agent can request completion. From v0.6.0 the refused `complete` leaves a [completion request](native-lanes.md#a-codex-loop-says-it-is-finished), and the loop's supervisor records it at its next check.
- **`read-only`:** the agent cannot request it, because the request is a file too.
- **No sandbox named:** Codex's own default applies, which is read-only unless its `config.toml` names another.

**A BB thread.** `complete` and `await-user` are expected to work in BB's Full Access mode. In Accept Edits and Approve for me, BB runs Claude Code's commands in a sandbox by default, which is expected to refuse them, and nothing is recorded or requested. From v0.7.0, with BB plugin v0.8.0 or later, the agent can ask through the plugin instead, with [`bb looptender complete` or `bb looptender await-user`](operations.md#ask-from-a-sandboxed-bb-thread), and the loop's supervisor decides at its next check. That needs the loop in the plugin and a sandbox that lets the command reach BB: seen on macOS, not expected on Linux or Windows. No live loop has been finished this way. The setup wizard and `doctor` say so when BB reports the mode ([which modes, and what to do](operations.md#which-bb-permission-modes-let-a-thread-complete-its-loop)).

A real Codex on macOS was checked in both sandboxes with a stand-in model. A live Codex turn, and Codex's sandboxes on Linux and Windows, were not.

<a id="a-claude-code-bb-thread-may-be-refused"></a>

**Claude Code on a BB thread (known limit since v0.6.0).** When the thread's permission mode is not Full Access, the agent may be unable to run `complete` or `await-user`. It was seen on 2026-12-26 with BB 0.52.0 in the `auto` mode, where `complete` was refused in both turns ([record](release-verification.md#first-supervised-loop-timed-2026-12-26)).

- **Likely cause.** BB's documentation says that it runs Claude Code's shell commands in its sandbox by default in every mode but Full Access. Both commands write to the loop's state folder, outside the project. This was read from the source and the documentation, not proved with a sandbox test.
- **Nothing is recorded.** The loop is neither complete nor held, and supervision continues within its limits. In v0.6.0 `complete` may say that the request "does not come from the loop's current Codex session". That text is wrong here: only Codex loops can leave a request instead. From v0.7.0 `complete` and `await-user` both say that permission was denied, that nothing was recorded or requested, and what a person can do.
- **What a person can do.** Run the `complete` command from the loop's `prompt.md` in an ordinary terminal outside BB. It writes the state folder directly and does not need the thread. A loop with [assignment completion](assignments.md) also needs its review file. To hold the loop for a person instead, run `await-user` or `pause` there.

v0.7.0 corrects the message and adds the warning before a loop starts. It does not make the commands work in a sandboxed thread, so the limit itself remains.

If the agent cannot complete the loop, check the work and run `looptender complete` yourself, and set `--max-sends` or `--deadline` so the loop cannot run on. Do not make the state folder writable for the agent: it also holds the loop's stops, pauses and holds.

### Standing wake policy

The guidance above the `Task:` line in a generated `prompt.md` (how to plan, delegate, finish, and ask for a person) is the standing wake policy. It can come from the looptender build instead of the file: then each wake sends the running build's current wording, followed by the text after the file's `Task:` line, and a loop gets newer guidance from its next wake after an upgrade without anyone editing its files. A wake never rewrites the file.

A loop follows policy updates only while its `prompt.md` is, byte for byte, the file setup or `prompt-policy apply` last wrote. They record it in `prompt.md.wake-policy.json` beside it, a SHA-256 of the file and the wording version. Any edit to the file, even to the task, and even deleting a paragraph so that it reads like an older wording, ends the updates: the file is then sent exactly as written. A prompt set inline with `loop.prompt` is always sent as written.

Loops set up before this have no record and are not changed. `status` and `doctor` say which case a loop is in (`wakePolicy` in `status --json`): it follows policy updates; it matches the wording some version of setup wrote (version N) but does not follow them; it was edited after it was recorded; or it is hand-edited and matches no generated wording.

Versions are numbered from 1 and only appended; an earlier wording is never edited, so a file written from it is still recognised. The current wording is version 17: version 10 routes coding work through the shared engineering workflow; version 11 adds tying the next step to the current goal's evidenced gap, pins that workflow reference to the PR 767 merge, and adds the lane and context habits described in [coordinating lanes](coordinating-lanes.md#use-lanes-to-advance-independent-work); version 12 adds one paragraph making [documentation upkeep](coordinating-lanes.md#keep-the-docs-current) standing coordinator work; version 13 replaces the advice to hand coordination on at about 350–400k tokens of context with a rule not to hand off for context size, since providers compact automatically, but only for a usage limit, a provider change or a person's request; version 14 adds one [Cortex-first](cortex-recall.md#cortex-first-in-wakes) paragraph: read the loop's Cortex before searching conversation history such as BB threads; version 15 says [when to open a lane and when to hold back](coordinating-lanes.md#use-lanes-to-advance-independent-work); version 16 adds that an agent stops only processes it started, by recorded ID, that a request to look or report first is not an approval, that a check result is read on the exact current revision and not stated from memory, and that a lane whose wait times out runs it again in the same turn; and version 17 narrows the reason to hold back to finished work waiting for the coordinator's own review, and says work that waits only for CI, a runner or a merge queue is no reason. Version 16 also says "where the provider compacts automatically" instead of assuming every provider does, and drops the documentation upkeep paragraph, which is now [optional for each project](coordinating-lanes.md#keep-the-docs-current).

One paragraph depends on the loop. A prompt that follows policy updates is sent without the paragraph on reconciling direct children when the check found none: no direct child conversation in BB, Looptender lanes never enabled for the loop, and [assignment coordination](assignments.md) not enabled. If the children could not be read, the paragraph is sent. The saved file, handoff briefs and prompts sent as written are never shortened this way. The paragraph on withdrawing an obsolete question is always sent: no wake goes out while a question is open, so a wake could never carry it only then.

```sh
looptender prompt-policy show -c CONFIG
looptender prompt-policy apply -c CONFIG
looptender prompt-policy apply -c CONFIG --refresh-prefix        # preview only
looptender prompt-policy apply -c CONFIG --refresh-prefix --yes  # write it
```

A prompt that follows policy updates keeps the command prefix it was written with, so a prompt written for another copy of the program can tell the agent to run that copy. `status`, `doctor` and `prompt-policy show` say when the prefix runs a program file other than the one running now, or one that does not exist (`wakePolicy.commandPrefix`: `installed`, `other_build`, `missing` or `unknown`), and `doctor` warns. `apply --refresh-prefix` previews rewriting the prefix of the policy part's commands to the running program's path and writes nothing; add `--yes` to write it, with the previous file kept beside it. The same path appearing in the task text is counted in the preview and never rewritten. A hand-edited prompt with no `Task:` line is told what `apply` needs instead of being offered a command that refuses.

The same check covers any prompt, generated, hand-edited or set inline (`loop.prompt`): `status`, `doctor` and `prompt-policy show` read the prompt text for programs it names for the loop's commands, either a word that is an absolute or home-relative path named `looptender` (or its earlier name), or any program followed by a control command (`complete`, `await-user`, `resume`, `status`, ...) and `-c` with this loop's configuration path. A program that is another file than the one running now, or does not exist, is listed in `wakePolicy.commandPrograms` (path, verdict, how often, how long ago the file changed, and `source`: `policy_prefix` for the command prefix of a generated prompt's policy part, `prompt_text` for any other place in the prompt; a generated prompt with an old prefix and another old program in its task lists both) and warned about, with the reason: a build older than the running one does not read a newer state directory safely, so its control commands can fail and it drops fields from `state.json`. Links resolve (`~/.local/bin/looptender` to `current` to `builds/<id>`, and a link under the earlier name, are the same program), and a copy with the same bytes counts as the same. The named programs are never run to ask their version: they are files a prompt names, which anyone who can edit the prompt could have chosen. Only file identity, age and bytes are compared. The scan is bounded: at most 1 MiB of the accepted prompt is inspected, 64 distinct programs are looked at, 16 are listed (with a count of the rest in `commandProgramsMore`), at most four same-size files are hashed, and the whole check stops after three seconds, saying it was cut short (`commandProgramsUnchecked`). Programs not looked at (past the 64, or a file of this build's size that the hashing budget did not allow comparing) are counted in `commandProgramsNotLooked`; with nothing found that still reads as "not an all-clear", and `doctor` warns, so a scan that did not finish is never reported as clean. A directory that happens to be named like the program is not a program and is not listed, and Windows drive paths are ignored on other systems. A prompt that is not generated wording is never rewritten; the warning says to change those commands by hand.

`apply` is how a loop starts following policy updates. It rewrites the prompt file to the current wording followed by the file's task, then records it. A file that reads as a generated wording keeps its own command path and configuration path. For any other file, the task is the text after its first line that reads exactly `Task:`, and the commands get the path of the looptender that ran `apply`, which it prints. The previous file is kept beside it as `prompt.md.before-policy-<time>`. It refuses a file with no `Task:` line, a caller other than the BB thread that owns the loop, and a moment when a check is running. Moving a loop from an older wording adds the guidance that wording lacked (see the changelog). Nothing else rewrites the file.

Review the generated task and configuration, then run the exact `start --foreground` command printed by setup. Each command stands alone on its line, with the resolved config path. The program is printed as `looptender` when the `looptender` on your `PATH` is the one that ran setup, and with its full path otherwise. On macOS and Linux a path in your home folder starts with `~`, and a space is written `\ ` instead of quoting the path; a path with any other special character is quoted. Windows output uses PowerShell syntax with quoted paths. Copy the whole line. `-c` takes a path; it does not take a loop's name. Start validates local files and executable availability, enables the loop, and runs the daemon in the terminal, where it prints [one plain line for each check](operations.md#foreground-check-lines). Choose `--background` to detach it instead; the command waits for a startup acknowledgement and prints the daemon PID. Existing holds remain in effect until `resume`. See [starting supervision](operations.md#starting-supervision) for validation limits, controls, and background lifecycle. `enable` alone still does not start a supervisor. Background mode installs no service and does not restart after a crash or reboot. On macOS and Linux, a [service](services.md#the-recommended-way-to-keep-checks-running) is the recommended way to keep checks running across restarts, and `init` prints its install command; external schedulers remain available on every platform. Whatever runs the checks, `status` says when they have [stopped](operations.md#external-schedulers-can-stop-on-their-own).

The generated prompt tells the agent to honor newer user instructions, finish and verify the entire task before calling `complete`, and call `await-user` when only human-dependent work remains. These commands need to run in a context that can write the loop's private state folder. Setup preserves the provider's current sandbox and permission settings; it does not bypass a permission request. Completion holds across supervisor restarts until an explicit `resume`.

If permission to open the control lock is denied, a headless Codex session that may write its loop's [request folder](native-lanes.md#the-request-folder-of-a-codex-loop) [requests the hold](native-lanes.md#a-codex-coordinator-asks-for-a-person) instead, and the command says it is requested and not set yet. Anywhere else, the direct `await-user` request failed before it could save a hold. Check `looptender status -c FILE` with the same configuration before assuming a hold or retrying. Report the failure to the person. Never grant the agent write access to the state folder. A later error recording history can occur after the hold was saved. In the same way, `complete` in such a session [requests completion](native-lanes.md#a-codex-loop-says-it-is-finished) and says it is not recorded yet; anywhere else a denied `complete` leaves the loop open.

After a phase or lane finishes, new prompts ask the coordinator to verify the result and take a concrete independent authorized next step when one is available. Duplicate receipts and idle lanes are not completion or permission evidence. This is guidance for newly generated prompts, not automatic scheduling or a change to existing saved prompts; runtime holds still win.

<a id="optional-goal-during-setup"></a>

## Optional goal during setup

From v0.1.5, `init --with-goal` records a durable goal while creating the disabled setup. The interactive wizard asks whether to record and share a goal, suggesting yes; answer no or pass `--with-goal=false` to retain the existing prompt-only setup. Noninteractive callers must explicitly pass `--with-goal`; existing scripts retain their previous behavior. The rebuilt BB plugin exposes an explicit goal checkbox using the same flag; older plugins retain task-only setup. Published v0.1.4 does not support this flag.

The task and completion criteria are copied once into private `task.md`. The goal title starts as the loop name; both objective and acceptance references point to that absolute snapshot path. `state/goal.json` holds the generated identity and revision 1, using the existing goal store. `prompt.md` contains stable operating instructions, and `loop.prompt_goal` explicitly shares the current goal specification in future automatic messages. Task text is not repeated in ordinary setup output, and in that scaffold only as described next. The supervisor does not read the goal's references or validate completion criteria.

**How the agent gets the task.** The snapshot is outside the project. A BB thread, Codex, Grok Build or Antigravity agent must be able to read it. A headless Claude Code turn cannot, unless a rule allows it. From v0.6.0, when the loop has a headless Claude Code route:

- **A task up to 32 KiB** is also copied into `prompt.md` and sent with every turn, so the agent needs no access. To change the task later, edit both copies; the agent gets the one in `prompt.md`, and `doctor` warns when they differ. An edited `prompt.md` no longer [follows policy updates](#standing-wake-policy).
- **A longer task** stays in `task.md` only. The [permission question](#let-a-headless-agent-edit-files) then includes a rule to read that one file, never its folder. Without it, setup and `doctor` say the agent may not get its task. When no rule can name the path, and always on Windows, the whole task is sent instead.
- **After `goal revise`,** the new references replace the copy, and the agent must be able to read them. Keep them in the project, or allow each file. `doctor` warns about a file it cannot read.

Loops set up earlier keep their prompt. `doctor` warns when such a loop's task file cannot be read.

Review the printed `doctor` command, then explicitly start. Goal creation never enables supervision, claims an owner, starts a daemon, or makes a provider call. Preview creates no files and allocates no goal ID. A normal write failure attempts to remove only this new setup's files; a crash or failed cleanup can leave a partial disabled directory. Inspect it privately before retrying; existing destinations are never overwritten.

Use [goal revise](goals.md#revise-explicitly) to change the title or references with the expected ID/revision. Editing the original task file does not update the snapshot. Editing a referenced file does not increment the goal revision or track its contents; preserve new specifications in separate files and revise their references when history matters. Goal metadata does not bind completion to a revision or prove useful progress. The rebuilt BB setup flow now uses this contract; its live deployment, the timed first-loop walkthrough and revision-bound results remain unfinished.

On an existing BB thread (`--agent bb`), the short and the `--advanced` wizard both ask whether to bring that conversation's context into Cortex, with an [estimate of what it costs](cortex-import.md#the-cost-estimate); the default is Not now. Non-interactive setup takes `--context-import current|none`; `current` is a person's choice, refused from an agent session, and needs the loop to name a project memory directory. See [context import](cortex-import.md) (from v0.6.0).

When the new loop is bound to a registered Cortex project that has no [working agreement](working-agreement.md) yet, both wizards then ask for one: Standard or Local only (Enter takes Standard), and an optional goal (Enter decides later). Non-interactive setup takes `--agreement-preset standard|local`, `--goal` and `--done-when`, refused from an agent session; with none of them it sets nothing and `--json` reports `"workingAgreement": "unset"` (from v0.6.0).

A coordinator's setup can also name a [decisions record](decisions-record.md): a private file outside every repository, where the agent keeps the person's standing decisions. Name an existing file with `init --decisions-record FILE`, have setup create it empty with `--create-decisions-record`, or name it later with `looptender decisions set -c CONFIG --path FILE`. With `--succeeds`, the earlier loop's record is carried over unless you replace or decline it. With `prompt_goal`, every full wake then points at it.

Goal task input is bounded to 1 MiB of UTF-8 text; file input must be a regular file. Offline fixtures cover the released BB/Claude Code/Codex setup paths and the v0.2.0 Grok Build path, preview/create consistency, source-copy behavior, fresh composition after goal revision, preserved holds, private output and cleanup. No live provider or installed loop was changed.

## Scripted setup

Every wizard choice has a flag. `--non-interactive` never asks questions; it requires a name, agent, and task or task file. It reads stdin only when `--task-file -` is explicit. Project defaults to the current directory. Prefer `--task-file` to avoid putting private task text in shell history or process arguments.

```sh
looptender init --non-interactive \
  --name example-loop --agent codex \
  --project /projects/example-app \
  --task-file /private/example-task.md \
  --directory /private/example-loop \
  --wake-every 1h --stall-after 30m --max-nudges 3 \
  --max-reprompts 3 --backoff 10m --interval 5m
```

Add `--dry-run` to preview without writing files. `looptender init --help` lists all flags. Input ending or cancellation while answering the wizard writes no setup. Existing setups are never overwritten; edit their private configuration or choose a new name/directory.

In v0.1.3 or newer, optional `--no-progress-timeout 2h` holds after two hours without verified Git metadata changes. The baseline survives turns, restart and resume; from v0.6.0 a person's Resume of this hold [starts a fresh period](operations.md#a-persons-resume-renews-the-no-progress-limit). Downtime counts through v0.1.5; v0.2.0 does not count time in which no check ran or the network was down. Choose it only when Git activity is a suitable progress signal. See [no-progress timeout](operations.md#no-progress-timeout).

**Lane progress (since v0.5.0, opt-in).** `init --lane-progress` writes `progress.lanes: true`, for a coordinator whose lanes do the work: lane activity may then extend `--no-progress-timeout` a bounded number of times without Git progress ([lane progress](design/lane-progress.md)). Without the flag the key is not written. A loop set up with `--succeeds`, including a handoff successor, carries the continued loop's `lanes` and `lane_extensions` and nothing else; the flag can still turn it on. The setup result's `limits.laneProgress` says whether it was written. A build from before this key refuses a configuration that has it.

**Lane slots (from v0.6.0, opt-in).** `init --lane-slots 4` writes `progress.lane_slots`, the number of lanes a coordinator is expected to keep busy (2 to 50). An idle coordinator with fewer lanes working is then told once per change in its working lanes ([free lane slots](operations.md#free-lane-slots)), and in its ordinary wakes when none has been working for 30 minutes ([no lanes running](operations.md#no-lanes-running), not in v0.6.0). Without the flag the key is not written. `--succeeds` carries the continued loop's number unless the flag gives another.

<a id="limit-open-pull-requests"></a>

**Limit on open pull requests (unreleased, opt-in).** On a terminal, when the checkout has a remote on github.com, both the short setup and `--advanced` offer a limit for the new loop:

```text
Optional: a limit on open pull requests for this loop. Every open one counts, drafts too. GitHub is read only at an ordinary wake, and at the limit the agent is asked to finish existing work first.
Limit on open pull requests (a number; blank for no limit) []:
GitHub repository to count, as OWNER/NAME [example/project]:
```

Setup suggests no number. Blank means no limit: no key is written and GitHub is not read for this feature. The repository is asked only after a number. It is proposed when every remote of the checkout names the same github.com repository, and Enter confirms it. With a fork and its upstream, or a second remote elsewhere, setup proposes nothing and the person types it. Setup reads the remotes from the checkout's own Git configuration and does not contact GitHub, so it does not check that the repository exists or that `gh` can read it. A remote that uses an SSH host alias is not recognised; use the flags.

Without questions, give `--pr-backlog-repo example/project` and `--pr-backlog-max-open` with your number. Each needs the other. They write `loop.pr_backlog` with `repo` and `max_open`; the other settings keep their [defaults](pr-backlog.md#opt-in). The review shows the limit and the repository before anything is written.

`--succeeds` carries the continued loop's setting, labels and intervals included, and does not ask. Giving both flags replaces the number and the repository; for the same repository the labels and intervals stay. To drop a carried limit, remove `pr_backlog` from the new configuration. If the continued loop's configuration cannot be loaded, setup warns that no limit was carried. The continued loop's own file is never changed.

**Reports (from v0.6.0).** `--report telegram` writes `loop.report` with `format: telegram`, so the loop's reports go to the Telegram chat paired on this device (see [Telegram](telegram.md)) from its first turn. `--report off`, the default, writes no report block. Any other value is refused before anything is written.

**Coordinator profile (from v0.6.0).** `init --role coordinator` with a headless `--agent claude` or `--agent codex` writes the coordinator profile into the new loop's configuration, from a fixed template and the flags given, inferring nothing from transcripts ([the design](design/studio-new-coordinator.md#the-coordinator-profile)). The default role, `task`, writes no profile. The working directory is the project. Other agents (`cursor`, `antigravity`, `sessionpipe`), `--fallback` and a WORK memory binding (`--memory-work`, or one carried by `--succeeds`) are refused, and nothing is written.

With `--agent bb`, `init --role coordinator` writes no profile: it records the loop's role, and the project and number of a name that follows the coordinator rule, so the name is shown with the current provider. The loop is otherwise set up exactly as a task loop with the same flags, so `--fallback` and memory bindings work as they do there, and the person check below does not apply because nothing is granted. `--toolchain`, `--path-tool` and `--effort` are refused with `--agent bb`.

For a headless route it is a person's step. `init --role coordinator` is refused, with nothing written and in `--dry-run` too, from a session that carries `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP` (present, even empty), and on macOS and Linux also when one of its parent processes carries one. The check is cooperative, like the other person-only steps: it reads markers an agent session is given, and it is not proof that a person is present. On Windows and other systems it checks this process's environment markers only, not the parent processes.

| Item | Claude Code | Codex |
| --- | --- | --- |
| Model and effort | `--model`; `--effort` as `claude.effort` (`low` to `max`) | `--model`; `--effort` as `-c model_reasoning_effort=...` in `codex.extra_args` (`minimal` to `xhigh`) |
| Permissions | `permission_mode: acceptEdits` | `sandbox: workspace-write`, `network_access: true` |
| Commands | `--allowedTools` with `Bash(NAME:*)` for `git`, `gh`, `looptender` and each toolchain's commands, each by bare name and by absolute path | none: the sandbox governs |
| Writable outside the project | `--add-dir` for the loop's project memory directory (from `--memory-dir` or the bound Cortex project, if any) and the setup directory's `briefs/` | `writable_roots` for the same folders; the supervisor also adds the loop's [request folder](native-lanes.md#the-request-folder-of-a-codex-loop) to each new session, for any Codex loop |
| Lane handoff | `Edit(//STATE/native-lanes/*/out/handoff.json)` and `Edit(//STATE/native-lanes/*/out/report.md)` for the coordinator; with `lanes_own_folders_only`, a lane started on the route gets each of them narrowed to its own `out/` folder | nothing: a lane adds its own `out/` folder |
| Lanes | `loop.lanes_own_folders_only: true`: lanes do not inherit the `--add-dir` folders | the same key; a Codex lane never gets `writable_roots` or `network_access` |
| `PATH` | `env.PATH`: the folders of looptender, the agent's CLI, `git`, `gh` and each toolchain command, resolved at setup, then `/usr/bin`, `/bin`, `/usr/sbin` and `/sbin` (on Windows, `System32`), then the folder of each `--path-tool` | the same |

`--toolchain go,node,cargo,python` (repeatable; `none` for no toolchain) chooses from that closed list. Without it, setup chooses from the files in the project root: `go.mod` (go, gofmt), `package.json` (node, npm, npx), `Cargo.toml` (cargo, rustc), `pyproject.toml` (python3, and uv when it is on `PATH`). A chosen toolchain whose main command is not on `PATH` is left out with a note; one named with `--toolchain` is refused. Setup prints the resolved profile, in `--dry-run` too, and never adds a permission flag beyond it or a mode that skips permission checks. For Codex it says so plainly: Codex has no command list, and its sandbox governs what runs.

`--path-tool NAME` (or an absolute path; repeatable) names another tool the coordinator needs that is not in that list, such as a messaging CLI installed inside an app bundle. Its folder goes last on the coordinator's `PATH`, so the other programs in that folder do not come before the ones above. That is all it does: setup adds no allow rule for the tool and says so, and Claude Code can still refuse to run it until a person adds a rule such as `Bash(NAME:*)` to the route's `--allowedTools`. If an earlier folder on `PATH` holds a program of the same name, setup prints a note that the bare name runs that one. A tool that is not found, a relative path, or a folder whose name contains the `PATH` separator is refused, with nothing written. Studio's launch does not offer it.

Setup fails closed, with nothing written:

- For Claude Code, a path named in the profile (the project, the state folder, the memory directory, `briefs/` and every command's absolute path) that contains a space, comma, parenthesis, quote, colon, backslash or a glob character (`*`, `?`, `[`, `]`, `{`, `}`, `!`, `#`) is refused, because an allow rule cannot name it literally.
- The memory directory must be a real directory, not a symbolic link.
- `briefs/` is created with mode 0700 inside the new setup directory before the configuration is written, and must then be a real directory with that mode. Anything already there, including a symbolic link, fails setup instead of being used, and the rollback leaves it in place. A umask that takes owner permissions away also fails setup. On Windows, who can open the folder is [not checked](windows.md#checks-that-are-not-made-on-windows).

What a route from the standard list inherits from the loop (`--routes standard`): every route, of either provider, gets the loop's `env` (so `env.PATH` too, plus the route's own account directory). A Claude Code route on a Claude Code coordinator also gets its `permission_mode` and `extra_args` (the allow list and `--add-dir`). A Codex route on a Codex coordinator also gets its `sandbox`, `writable_roots`, `network_access` and `extra_args` (the effort, unless the route sets its own). A route of the other provider gets none of those grants: a Codex route on a Claude Code coordinator runs in Codex's read-only default, and a Claude Code route on a Codex coordinator in Claude Code's default mode. `--fallback` is refused with the coordinator role.

A native lane never gets the coordinator's writable folders. The profile writes `loop.lanes_own_folders_only: true`, so a Claude Code lane drops every `--add-dir`, and each of the two wildcard lane-handoff rules is narrowed to the lane's own `out/` folder; the rest of `--allowedTools` stays as written. On a Codex route a lane never gets `writable_roots` or the network setting. The role itself is not written to the configuration. The Windows form of the lane handoff rules is unverified.

`doctor` compares each Claude Code route's allow-list with the looptender commands in the loop's wake policy: see [the allow-list check](diagnostics.md#allow-list-for-looptender-commands).

**Idle spacing in a new setup (v0.4.0).** `init` writes `progress.idle_spacing: {first: 10m, max: 50m}` into the configuration of a new loop, for every target it wakes: an idle session with no commit or tracked-file change seen after its last wake (files Git does not track yet are not counted) is then woken after 10, 20 and 40 minutes and every 50 minutes after that, instead of at every check. See [spacing idle wakes that changed nothing](configuration.md#spacing-idle-wakes-that-changed-nothing). The plan says so before anything is written, in `--dry-run` too, and the written file carries a comment beside it. Three things to know:

- The 50-minute cap is setup's choice, not the key's default: `idle_spacing: {}` still means `first: 10m`, `max: 2h`. The cap is kept under an assumed one-hour prompt-cache lifetime, so a spaced wake starts its turn while the provider probably still holds the conversation's cache. That lifetime is an assumption and the saving is unmeasured.
- `--no-idle-spacing` leaves the key out; the loop is then woken at every eligible check, as every loop was before. Removing the key from the file later does the same. `hold_after` is never written by setup.
- It is left out, with the reason stated, where it could do nothing: an observed session (`--agent sessionpipe`), which looptender does not wake by default ([wake options](sessionpipe.md#waking-an-observed-session-opt-in)). With [`--wake-when-idle`](sessionpipe.md#turning-wakes-on-at-setup) it is written, and `--no-idle-spacing` is refused.

**The connectivity check in a new setup (after v0.6.0, not in a release yet).** By default `init` writes no [`network`](configuration.md#network) setting, so the loop asks the default address before a wake. Two options write one into the new configuration, for a machine or network that cannot reach the default, such as a virtual machine or a container with an allow list:

- `--network-url URL` writes `network: {url: URL}`: an `http` or `https` address with a host, which that environment can reach and which answers a GET itself.
- `--no-network-check` writes `network: {check: "off"}`: wakes are then attempted whatever the network is doing.

They exclude each other, and `init` refuses both for an observed session (`--agent sessionpipe`). `init` prints one "Connectivity check:" line saying what it wrote. Its [check at setup](operations.md#network-outages) then asks the address you gave, once, and warns if it does not answer; with `--no-network-check` it asks nothing. The interactive questions do not ask for either.

The key itself shipped in v0.3.0. A supervisor from v0.3.0 or later loads a file written this way; a build from before v0.3.0 refuses a configuration that has the key, so do not run a loop set up by this build under an older binary (remove the key first, or set up with `--no-idle-spacing`).

Only new setups get it. `init` never overwrites an existing setup, no command adds the key to an existing configuration, and a configuration without the key behaves exactly as before.

In v0.1.3 or newer, optional `--max-sends 20` caps automatic send attempts with a persistent counter; failed attempts count and resume does not reset it. Zero or omission leaves accounting disabled. See [send allowance](operations.md#total-send-allowance).

In v0.1.3 or newer, optional `--deadline "2030-01-01T18:00:00Z"` sets an absolute cutoff, shown in both text and JSON previews. It requires a timezone. The next ordinary check at or after the deadline holds future supervision; it does not stop a running agent. Changing the cutoff does not clear an existing hold. See [deadline behavior](operations.md#loop-deadline). `--wake-every` controls stall-nudge spacing; idle wakes follow the check interval and other gates. Neither it nor `--max-nudges` is a loop-wide turn budget.

For an existing BB thread:

```sh
looptender init --non-interactive \
  --name example-chat --agent bb \
  --thread thr_example --provider codex \
  --project /projects/example-app --task-file /private/example-task.md
```

A Claude Code thread that is not in Full Access [may be unable to mark the loop complete](#a-claude-code-bb-thread-may-be-refused).

This records the supplied target; it does not verify the thread's identity, switch its model/login, or transfer another supervisor. Use [doctor](diagnostics.md) for target diagnostics. Existing loops can use the separate [BB transfer commands](transfer.md), released in v0.1.4 with fixture tests; live transfer verification remains open. v0.3.0+ also supports an [explicit provider change](transfer.md#explicit-provider-change) to an existing BB destination, preserving goal/history and budgets while adding awaiting-user. This CLI repair does not attach a manually created loop to the plugin, start supervision, migrate lanes or detect a handoff automatically. Review the destination labels/account settings before a person explicitly resumes and starts checks.

<a id="cursor-setup"></a>

## Grok Build setup

With v0.2.0 or newer, choose `cursor` in the wizard or pass `--agent cursor`. Published v0.1.5 does not support this choice.

```sh
looptender-dev init --non-interactive --agent cursor \
  --name example-cursor --project /projects/example-app \
  --task-file /private/example-task.md --with-goal --max-sends 10
```

Setup resolves `agent` on `PATH` and saves that executable, the project directory and optional `--model`. It never runs the provider or checks/changes its login; run `looptender doctor` afterwards to check the CLI version and stored login. Existing Grok Build credentials and permissions are inherited, and Grok Build must already trust the project directory or the first turn fails before it starts. `init --fallback` cannot add Grok Build as a fallback for another agent; use [`fallbacks add`](fallbacks.md#add-a-fallback-with-guided-setup) after setup. `--dry-run` and the private stdin/JSON path below work as for other targets.

Grok Build can run its turns in two ways (unreleased). Setup asks which when both commands are on `PATH`; in a script, pass `--grok-transport`.

| | `print` | `acp` |
| --- | --- | --- |
| Command on `PATH` | `agent` | `grok` |
| Chosen without asking | when `agent` is found | when only `grok` is found |
| A rate limit Grok Build reports | an ordinary error | recognised, with no reset time |
| A permission request | never reaches a person | holds the loop for a person |
| `--fallback` and `--account-dir` (a `GROK_HOME` folder you signed in to) | refused, nothing is written | accepted |
| Tried with a real login | once, with an older Cursor CLI | once, with `grok` 1.0.116 on macOS: [what was tried](cursor.md#grok-live-check-1-0-116). Still experimental; no real limit has been seen |

This starts a separate CLI conversation on the first wake. Existing IDE chats, interactive permission bridging, quota/reset detection and automatic fallback recovery are unavailable in print mode. Text/JSON previews and doctor disclose these limits; reading a version string does not establish a supported version range. Review [Grok Build evidence and remaining live checks](cursor.md) before starting. Creation stays disabled, including with an optional goal.

<a id="acp-setup"></a>

<a id="generic-acp-setup-unreleased"></a>

## Generic ACP setup

From v0.6.0.

Fixture-tested with stand-in agents only; no live third-party ACP agent has been verified end to end. `looptender init --agent acp` creates an `adapter: acp` loop with pinned `acp.command` argv and `acp.workdir`, using either an explicit local executable or a local `agentclientprotocol/registry` manifest file (`agent.json` or `registry.json`):

```sh
looptender init --non-interactive --agent acp \
  --acp-command example-acp-agent --acp-arg --acp --acp-arg --stdio \
  --name example-acp --project /projects/example-app \
  --task-file /private/example-task.md
```

Or select an already-installed binary entry from a local registry file (zero background network fetches):

```sh
looptender init --non-interactive --agent acp \
  --acp-registry /private/registry.json --acp-agent example-acp-agent \
  --name example-acp --project /projects/example-app \
  --task-file /private/example-task.md
```

`--model <value>` writes `acp.model`, the value Looptender sets through ACP each time it opens the session ([model and effort](configuration.md#generic-acp-model-and-effort)); a turn fails before any prompt when the agent does not offer that value, so use a value the agent lists. Without `--model` the agent's own choice is left alone. Effort is `acp.effort` in the file; `--effort` applies only with `--role coordinator`, which ACP does not support.

Looptender **never downloads or auto-installs** agent binaries or packages. If a registry entry points to an uninstalled binary archive or only offers `npx` / `uvx` auto-installers, `init` refuses cleanly without writing files and directs you to install the agent yourself and pass `--acp-command <executable>` (plus optional `--acp-arg`). Incompatible options (`--routes standard`, `--account-dir`, `--account`, `--role coordinator`, or combining `--acp-command` with `--acp-registry`) are refused without writing files.

`--fallback` works as it does for Claude Code and Codex: it adds only the Claude Code or Codex fallbacks you name, and none by default. Without `--fallback` you can add them later with `looptender fallbacks add`. The loop hands off at a limit only if its agent advertises the ACP `quota` capability; without it Looptender cannot recognize the limit, and setup cannot tell, because it never runs the agent. If the agent uses the same subscription as a fallback, pass that fallback's quota group as `--group`: setup then refuses the fallback, because it would share the limit. Switch-back is off until you [turn it on](fallbacks.md#switching-back), and an ACP agent as a fallback candidate is [written by hand](fallbacks.md#candidates).

Run `looptender doctor -c <config>` afterwards to verify that `acp.command[0]` resolves to an executable and `acp.workdir` exists and is a directory, and to see what the agent advertises: `doctor` starts the agent, sends one `initialize` request and stops it ([the ACP capability check](diagnostics.md#acp-capability-check)). It opens no session, sends no prompt and never prints environment variable values; `doctor --offline` does not start the agent at all.

## Structured setup for integrations

`init --non-interactive --json` prints one versioned JSON result on success. Add `--dry-run` for a preview; omit it to create the private setup. Both use the same validation and configuration generation as the wizard. The ordinary text output remains the default. JSON requires noninteractive mode so wizard questions cannot corrupt stdout.

For task entry from an integration, pass `--task-file -`, write UTF-8 task text to the child's stdin, and close the pipe. This keeps task text out of command arguments and avoids a temporary task file. Input is limited to 1 MiB before whitespace trimming; empty, oversized, invalid UTF-8, and failed reads are rejected before any setup files are written. Signal cancellation interrupts a blocked stdin read. `--task-file -` also works with ordinary text output, but always requires `--non-interactive`. Use `./-` to read a file literally named `-`.

For example, in a POSIX shell:

```sh
looptender init --non-interactive --json --dry-run \
  --name example-chat --agent bb \
  --thread thr_example --provider codex \
  --project /projects/example-app --task-file - < /private/example-task.md
```

Schema version 1 has these fields:

| Field | Meaning |
| --- | --- |
| `schemaVersion`, `version` | Contract version and CLI build label. Reject unsupported contract versions. |
| `outcome` | `preview` means no files written; `created` means private setup files were written. Neither starts supervision. |
| `startJson` | v0.2.0. `true` when this build's `start` accepts `--background --json`, which reports a [second loop on one session](operations.md#one-loop-per-session) as a structured refusal. Absent in older results: do not pass the flag. |
| `menuLogin` | macOS, on an install with the menu app, while the Start at login question is unanswered: `{"state":"not_asked","startAtLogin":false,"text":"…"}`. A run with `--json` never asks, so pass `text` on to the person. Absent otherwise, and with `--dry-run`. |
| `loop`, `project`, `configPath`, `stateDir`, `promptPath` | Resolved setup identity and paths. These paths are private metadata; handle the response accordingly. |
| `taskPath`, `goal` | Additive fields in v0.1.5, present only with `--with-goal`. `taskPath` identifies the private snapshot; `goal` describes `promptContext: true`, `titleSource: "loop_name"`, `specificationSource: "task_snapshot"`, and, after creation only, `record` with generated ID/revision/state. Preview has no saved record. Private task text and goal references are omitted. |
| `taskBinding` | `snapshot`: task input is imported once into `promptPath` (or `taskPath` for goal setup in v0.1.5; from v0.6.0: both, when a headless Claude Code route is sent the task); the original input is not tracked. Added in v0.1.4; absent in older results means this metadata is unavailable. |
| `taskSource` | `inline`, `file`, or `stdin`; never the task text or source filename. |
| `idleSpacing` | v0.4.0. What setup did about `progress.idle_spacing`: `written` (`true` with `first` and `max`, the waits written, for example `10m0s` and `50m0s`), or `false` with `reason`, `declined` (`--no-idle-spacing`) or `observed_session`. `text` is the sentence the terminal prints. Absent from a build that predates it, which writes no idle spacing. Also in the sessionpipe setup result. |
| `primary` | An `agent` reference (adapter, provider, group, and applicable thread/workdir/model fields) and `account` selection (`inherited` or `explicit_directory`). BB inherits the existing thread's login/model. |
| `fallbacks` | Ordered array of `{id, target}`, each target with the same shape as `primary`; empty array for a single agent. |
| `limits` | `wakeEvery`, `stallAfter`, `interval`, `backoff` as Go duration strings; `maxNudges`, `maxReprompts`, and `failoverOn` (empty or rate-limit-only); optional `deadline`, `maxSends` and `noProgressTimeout` (v0.1.3+); since v0.5.0: `laneProgress`, whether `progress.lanes` was written (opt-in, or carried by `--succeeds`). |
| `probes` | Present only with fallbacks: `every`, `ttl`, `dailyCapPerCandidate`, `exactOutsideCap`, and `manualOutsideCap`. The cap does not include exact/manual calls. No probe runs during setup. |
| `next` | `doctor`, `startForeground`, and `startBackground` argv arrays, including the executable and exact config path. Execute as argument arrays, never concatenate into a shell command. These are suggestions, not actions performed by init. |
| `limitations` | Human-readable scope and review reminders; do not parse these strings to make decisions. |
| `contextImport` | From v0.6.0, with `--agent bb` only: `choice` (`current`, `none` or `unset`) and, with `current` only, `costEstimate`, the [estimated cost](cortex-import.md#the-cost-estimate) of importing the conversation's context. Making it asks BB for the thread's context size once; without `current`, setup asks BB nothing for it. |
| `report` | From v0.6.0. `telegram` or `off`: whether setup wrote a Telegram report block. Absent from a build that predates it. |
| `role` | From v0.6.0. `task` (the default) or `coordinator`. Absent from a build that predates it. |
| `agentPermissions` | From v0.6.0, with `--agent-permissions edit` only: `adapter`, `permissionMode` and `allowedTools` (Claude Code) or `sandbox` (Codex), as written to the configuration. |
| `coordinatorProfile` | From v0.6.0, with `--role coordinator` only: `adapter`, `workdir`, `model`, `effort`, `permissionMode` (Claude Code) or `sandbox` and `networkAccess` (Codex), `toolchains` with `toolchainSource` (`flag` or `project_root`), `commands` (`{name, path}`), `allowedTools` and `laneHandoff` (Claude Code), `writableDirs`, `path`, `pathTools` (`{name, path}`, with `--path-tool` only) and `notes`. |

**Refused (v0.2.0).** When another enabled loop already supervises the same session (see [one loop per session](operations.md#one-loop-per-session)), `init --json` writes nothing, exits 1, and prints exactly `{"schemaVersion":1,"outcome":"refused","refusal":{"code":"second_loop_on_session","otherLoop":"example-loop"}}` on stdout: `outcome: "refused"`, a `refusal.code`, and the other loop's name in `refusal.otherLoop`, never its path. The sentence for people, which does name the other loop's configuration, is on stderr. Show `otherLoop`; do not parse stderr. `--allow-second-loop` sets the loop up anyway. Other codes may be added; treat an unknown code as a refusal without a reason.

v0.6.0 also returns this refusal for an unreadable registered configuration when a completed BB transfer still binds the enabled loop to the requested thread, or when that loop last acted on the requested session and is still supervised or was checked in the last 24 hours. The refusal can include the recorded hold in `refusal.held` and `refusal.archived` when true. See [the limits of this check](operations.md#one-loop-per-session).

The result omits task/prompt text, raw YAML, environment maps, and account-directory values. It does not verify the supplied BB identity, provider/model availability, authenticated subscription, independent quota, or scheduler state. After creation, an integration can use the existing `doctor --json` flow to display diagnostics, then offer an explicit start choice. Review the resolved target and limits before starting; do not automatically run `next` commands when parsing a result. Preview paths do not yet exist, and a preview does not reserve them or guarantee later creation will succeed.

Validation, input, and setup-write failures exit nonzero with stderr diagnostics and no success JSON. A stdout failure may occur after successful file creation and may leave partial JSON: require both exit 0 and a complete supported result, inspect the destination before retrying, and never overwrite it automatically. Help retains the normal CLI help behavior.

Offline fixtures cover preview/create consistency, BB identity fields, ordered account selections, omitted private input, bounded/cancelled stdin, failed writes, and unchanged existing setups. The separately distributed [BB setup UI](../integrations/bb-plugin-keepgoing/README.md#supervise-this-thread) uses this shared CLI contract and is fixture-tested; live deployment and install-to-completion verification remain open. CLI setup alone does not install the plugin or attach/transfer a thread. Plugin v0.4.0+ adds an [explicit registry attachment flow](../integrations/bb-plugin-keepgoing/README.md#attach-an-existing-loop-plugin-v040) for an already-owned existing BB target; this imports only the plugin reference. It does not start/resume a loop or repair startup permissions. Inspect first-check evidence separately from daemon responsiveness.

## A takeover for a BB loop

**Offline fixtures and stand-in scenarios only; nothing created live.** A BB loop with a single route waits out any usage limit, which can be days. `init` can instead set up a takeover: one [new-thread fallback](fallbacks.md#hand-off-to-a-new-conversation) on another provider, with handoff on for rate limits. At a usage limit on the loop's provider, a new conversation on the other provider is started with a handoff brief and owns the loop from then on; this conversation's child lanes move to it; lanes blocked by the limit get successor threads on the new provider (at most 5 per handoff). The existing caps apply: at most 3 new conversations over the loop's life (`loop.limits.max_new_threads`), never two within an hour, and the permission mode is `accept-edits` unless you give another. Each new conversation and each successor is a paid turn and a send against `loop.limits.max_sends`. With `accept-edits`, an unattended new conversation or successor asks before anything but file edits, so it may stop at a permission question and wait for a person.

**When another provider counts as usable.** Only from metadata, with no login check and no model call:

- `bb provider list --json` reports it as available, it is not the loop's own provider, and it is `claude-code` or `codex`;
- its local CLI (`claude` or `codex`) is on `PATH`, since a new-thread fallback is checked with it before any handoff; and
- `bb provider models <provider> --json` names a default model, which is offered.

Any failure or other answer means no provider is known, and setup is as before: a single route, with the warning that a limit stops the loop.

**The wizard** offers it after the [standard route list](routes.md) offer, and only when that offer was not taken or not made. It first prints what a yes sets up (the sentence below), then asks "On a usage limit, start a new conversation on codex that takes over this loop, with its child lanes? (yes/no) [yes]", then the model, defaulting to the one BB names. **A script** gets it only by asking: `--new-thread-provider claude-code|codex --new-thread-model M`, with optional `--new-thread-reasoning` and `--new-thread-permission-mode`. Without them it keeps today's single route and runs no bb command at all, as before. With `--detect-takeover` it asks bb which provider is usable (the two metadata reads above, nothing else); when one is, it prints a `Takeover: not set up` line naming the flags, and `--json` carries `newThreadOffer` (provider and model). The wizard always asks bb, since it offers the takeover. `--new-thread-provider none` declines it. These flags are for BB loops only, and exclude `--fallback` and `--routes standard`. The preview and the result say exactly what happens at a limit; in `--json`, each fallback that starts a new conversation carries `newThread` (provider, model, permission, whether children follow and blocked lanes get successors, and that sentence).

**An existing loop** is not changed by an update. Arm it deliberately with `looptender fallbacks arm -c looptender.yaml`: it finds the usable provider the same way (or takes `--provider` and `--model`), says what will happen, previews the `fallbacks add` change, and writes it after a yes (or with `--yes`; `--dry-run` only previews). It also says whether the provider can take over now, as far as the loop's own probe records (`health.json`) show without a model call. Only a fallback on that provider in the same quota group counts, so a check of another account or pool on the same provider is not taken for this one. A recorded usage limit with its reset still ahead means it cannot until then. The age of the check is given beside its time. With no record, it says that this is not known and that the fallback is checked with a probe only when a handoff happens. `init` says the same. A `--dry-run` by a thread that does not own the loop is shown in full, ends by saying that the change must be made by the owning thread or from a terminal, and exits 0; it never advises `--take-over`. `fallbacks add --dry-run`, `fallbacks handoff|remove|move --dry-run` and `routes follow-standard|own --dry-run` do the same (`callerNotOwner` in `--json`); without `--dry-run` they refuse such a thread as before. The real command by such a thread writes nothing and exits 1. It turns handoff on for rate limits for the whole loop: when the loop already has other fallbacks with handoff off, they start taking handoffs too, in their order and before the new conversation, and arm says so. It keeps `fallbacks add`'s ownership check (the loop's owner, or a terminal with no BB identity), and says so when the loop is already armed. `doctor`'s `routes.single` warning for a BB loop names this command.

## Existing accounts and ordered fallbacks

`--account-dir` selects an existing headless account configuration directory using `CODEX_HOME` or `CLAUDE_CONFIG_DIR`. Omitting it inherits the launching environment and the provider's normal login. `--model` chooses a primary headless model; fallback models inherit their respective CLI configurations. Advanced model/probe settings remain available in [configuration](configuration.md) and [fallbacks](fallbacks.md).

**Named accounts** (v0.3.0). `--account ID` names an [accounts catalog](accounts.md#say-which-account-a-route-uses) entry for the first route: a Claude Code or Codex entry's directory is used when `--account-dir` is not given, the entry's name becomes the default `--group`, and `account: ID` is written to `loop.account`. An unknown ID, an unreadable catalog, an entry for another provider, an entry whose directory differs from `--account-dir`, and an entry on the normal login for a route given its own `--account-dir` are refused, naming the entries that fit, and nothing is written. For a BB thread the entry must be for BB or for the thread's provider; beyond that the statement is taken as given, since BB chooses the account per project. The wizard lists the catalog's entries for the agent by name (for a BB thread, those for its provider and for BB) and takes a number, a directory or a blank answer; it does the same for each fallback it asks about. A typed directory states no account. The JSON result carries the ID as `primary.catalogAccount`. The catalog is only read. A build from before the `account` field refuses a configuration that has it: see [Upgrade first](accounts.md#say-which-account-a-route-uses) before naming an account.

Give each independent quota pool a label using letters, digits, hyphens, underscores, or dots. Accounts sharing limits must share a label: changing a label or using a different directory does not create independent quota. Setup cannot verify which subscription a directory authenticates. It refuses fallback labels already used by an earlier target, since those targets cannot provide independent recovery.

Repeat `--fallback ADAPTER[:GROUP][=ACCOUNT_DIR]` in preference order. Without an explicit group, the provider label is used (`codex` or `claude-code`). `--fallback` names no model; for a second model on the same login that has a limit of its own, finish setup, then run `looptender fallbacks add` with `--model` and a new `--group`. The wizard asks these fields separately. For three already authenticated independent accounts:

```sh
looptender init --non-interactive \
  --name example-accounts --agent claude \
  --account-dir /private/accounts/claude-a --group pool-a \
  --fallback codex:pool-b=/private/accounts/codex-b \
  --fallback claude:pool-c=/private/accounts/claude-c \
  --probe-daily-cap 2 \
  --project /projects/example-app --task-file /private/example-task.md
```

**Following your standard route list instead.** If you keep a [standard route list](routes.md), the wizard asks `Follow your standard route list for handoffs? N of its M switched-on routes apply to this loop. (yes/no) [yes]` for a `bb`, `claude` or `codex` loop, before the fallback questions, and only when at least one route applies; yes skips them, and the loop gets `routes: standard` with handoff on for rate limits. A script follows the list only with `--routes standard`, never because a list exists; `--routes standard` and `--fallback` exclude each other, and `--routes standard` is refused while no usable list is written or the list has no routes (`routes: []`). The JSON `limits.failoverOn` is what is written: `[rate_limit]` for a following loop, even while no route applies yet. The JSON result says `routes: "standard"` and lists the routes that apply to the loop now as its `fallbacks`. Probes follow the list's policy, not `--probe-daily-cap`.

To add a fallback to a loop that already exists, v0.2.0 provides the guided [`looptender fallbacks add`](fallbacks.md#add-a-fallback-with-guided-setup).

Generated fallbacks use redundancy `min_healthy: 1`, `span: group`. After you enable and run supervision, scheduled probes run at most every 12 hours per candidate, with a 24-hour health TTL and a default cap of two scheduled calls per candidate per UTC day. Active-group candidates are skipped. Exact handoff probes and manually requested probes are additional calls outside that cap. No calls occur during setup. Handoffs are allowed only for structured `rate_limit` errors and require an exact target probe. Switch-back stays off.

The generated setup and account routing are covered by tests with fake provider discovery and temporary Git repositories. Real login verification, paid multi-account handoff, and a fresh install-to-completion walkthrough remain separate acceptance checks; setup success does not claim those passed.

## Telegram remote alerts (v0.3.0)

v0.3.0 adds zero-infrastructure local pairing for a personal `@BotFather` bot over outbound HTTPS:

```sh
looptender telegram setup --token-stdin
looptender telegram status
looptender telegram test --dry-run
looptender telegram disconnect
```

Pairing writes the bot token to a private `0600` `token.env` file and locks `pairing.json` strictly to the paired `allowed_user_id` and `allowed_chat_id` via a one-time `?start=pair_<nonce>` deep link. Default `alerts` mode sends redacted event summaries only (`loop.report.format: telegram`); `--mode chat` requires explicit `--accept-non-e2e` because Telegram Bot API traffic is not end-to-end encrypted. Current coverage uses offline HTTP stand-ins and terminal QR decoding only; phone scanning, delivery/poller diagnostics, background service wiring, `TG5` and live Telegram verification remain open. Add `--qr` to setup for a local terminal QR of the same link; the plain link is always printed. QR needs ANSI black/white colors and Unicode half-block characters without wrapping. Encoding failure or an unsuitable terminal leaves the text link as the fallback. `doctor --telegram --offline` supplies local pairing/token-file-presence diagnostics only. See [Telegram remote channel](telegram.md).


### Continuing an existing loop (v0.4.0)

`init --succeeds OLD_CONFIG` sets up a new loop that continues OLD, after OLD's coordinator declared the new thread as its successor and held OLD with `await-user` from its own thread (not `pause`, which is refused), and the BB plugin's **Continue existing** and **Continue <loop> here** run it. The new loop starts with its own limits and counters, and OLD's holds are not carried; the preview says so. With `--routes standard`, a [route profile](routes.md#profiles) OLD keeps to is carried over and named in the preview; if the standard list no longer has it, init refuses. When OLD is held for a refused, restricted or policy-blocked turn, or has reached its deadline, send limit or no-progress timeout, init refuses and writes nothing, naming the reason: resolve it on OLD instead. It decides and records under OLD's locks. The same holds for an unexplained error, an unknown outcome, any hold OLD's own thread could not clear (anything but an await-user that thread set itself), and a fresh `init` on a thread a held loop declared as its successor. Only a person may override: `--accept-predecessor-hold` is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker, and every BB thread is refused. The override is recorded; see [a held predecessor](operations.md#a-held-predecessor-that-needs-a-person-first).

### Successor naming (v0.4.0)

No naming option or BB cloud title service is needed. An existing opt-in
new-thread handoff carries the continued coordinator's useful structured title
into the new thread, retaining the loop name and recovery token. Existing
blocked-lane replacement also carries its source lane's task name. Missing title
metadata keeps the loop-based name. See [scope, custom names and failure
behavior](operations.md#bb-successor-thread-titles). Setup creates
nothing for naming, and existing-thread routes retain their custom names.

### Automatic BB display names (v0.4.0)

Without `--display-name`, the panel, menu and status views use the latest saved
BB title for the loop's current target, including model suffixes someone put in
the title. A later verified BB rename updates these automatic names. A custom
name set with `looptender display-name` stays pinned. New automatic successor
inheritance follows its own title once observed; ambiguous legacy inheritance
stays pinned. Held/offline views retain the last verified title and never poll
BB. See [naming provenance and freshness](operations.md#one-name-per-line-of-work).

## Prompt-file limits and recovery

Prompt-file reads (v0.4.0) accept at most **4,194,304 raw bytes**, valid UTF-8
and nonblank text. The inclusive limit counts surrounding whitespace. Accepted
files retain their raw bytes and full-file policy digest; composition keeps its
existing whitespace normalization. Ordinary reads follow symlinks to regular
files. `prompt-policy apply` refuses a final-component symlink, including in
preview. No content is read from an acquired nonregular file.

The adjacent `.wake-policy.json` record accepts at most **16,384 raw bytes**.
Its existing JSON compatibility is unchanged. A missing record means the file
does not follow policy updates. An unreadable, malformed or oversized record is
reported unavailable: the same already-read prompt is used without updates.
Failure to admit the prompt itself never falls back to a prefix, inline text,
or a second read. No read repairs or recreates a record.

These are new local allocation budgets, not previously established maxima or
provider limits. A maximum 1 MiB imported task plus current generated wording
fits the prompt budget for ordinary paths; actual output is checked regardless.
Policy upgrades, goal/context text and headers can enlarge a composed message;
adapter-specific admission still applies. Command inspection retains its
separate 1 MiB work limit and incomplete-scan disclosure.

Setup and policy apply validate the complete prospective stored prompt and
record before writing content, including the final newline. An old prompt can
fit the read limit while its upgraded output does not: apply then refuses,
leaving the prompt, record and backups unchanged. Preview writes nothing. Setup
refuses invalid output before creating its destination. Existing apply ownership,
transfer and check-lock gates remain; acquiring a lock is not a promise that no
runtime lock artifact was touched.

Previously accepted larger or invalid-UTF-8 prompts now refuse unchanged. Keep
the original privately; deliberately supply an in-budget prompt if needed,
perhaps referring to retained material through existing task or goal references.
Nothing is split, evicted or shortened automatically, and a reference does not
prove the agent read its target. Inspect a damaged policy record before using
`prompt-policy apply` to deliberately record an accepted file again. Apply cannot
repair an oversized or unreadable prompt by silently discarding bytes.

Later I/O failures are not a transaction rollback: a backup can remain after a
replacement failure, and the prompt can be rewritten before a record save fails.
The command reports those stages. A failed record save does not prove following
is disabled: an earlier record might already match. Inspect the retained files
before retrying. Temporary cleanup is best effort; cross-file atomicity and
crash durability are not promised.
