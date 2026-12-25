<a id="a-projects-working-agreement-unreleased"></a>

# A project's working agreement

From v0.6.0.

A registered Cortex project can hold a **working agreement**: the person's answer to how agents work on it. It says how often work is pushed, who merges, what may leave the project, and which provider lanes use, with an optional goal. Built so far from the [design](design/working-agreement.md): the record, two presets, the two setup questions, and [delivery](#how-it-reaches-the-coordinator-and-its-lanes) to the project's coordinators and their Looptender lanes. The rest is under [Not built yet](#not-built-yet).

## The presets

| | **Standard** (recommended, Enter takes it) | **Local only** |
| --- | --- | --- |
| Pushing | `batched`: at most once every 4 hours | `on_request`: only when a person asks |
| Merging | `person` | `person` |
| Paid calls | `none` | `none` |
| Production | `none` | `none` |
| Credentials and secrets | `none` | `none` |
| Publishing or copying to another project | `none` | `none` |
| Network | `default_set`: the model provider, the project's Git remote, and package registries for installs and tests | `provider_only`: the model provider only |
| Lanes | `follow_coordinator` | `follow_coordinator` |

The design's third preset, Hands-off, is not built: it is not offered, and naming it is refused with nothing written. Changing a single item is not built either.

The **goal** is optional, at most 300 bytes: what should be true when the work is done. **Done when** is optional too, at most 200 bytes: how we will know, including the command that proves it. A skipped goal does not stop work; the agent takes it from the project's plan or asks.

## Commands

```sh
looptender project agreement show --slug example-app
looptender project agreement show --project /work/example-app --json
looptender project agreement set --slug example-app
looptender project agreement set --slug example-app --preset local --goal "Example app's sign-in page ships" --done-when "make test passes"
```

The project is found as `cortex status` finds it: `--project DIR` (default: the working directory) or `--slug NAME`. A project that is not registered is refused; run `looptender cortex init` first.

- **`show`** is read-only and runs from anywhere, lanes included. It reports one status:
  - `unset`: the project has no agreement yet. Agents follow the shared defaults, which match Standard.
  - `confirmed`: the file is exactly as a person last wrote it.
  - `changed outside a person's review`: the file differs from what a person last wrote, or a person never wrote it. A person runs `set` to confirm or replace it.
  - `unavailable`, with a reason: the file, its folder or the confirmation record could not be read safely, for example because it is a link, a folder, unreadable, or the project folder holds a Git checkout. It is never reported as `unset`, and `show` exits 1.
- **`set`** is a person's action. It is refused, with nothing written, from a BB thread, a supervised session or a process a supervisor started. The check is cooperative: it looks for the `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` and `KEEPGOING_SUPERVISED_LOOP` markers and, on macOS and Linux, for the same markers in the processes that started it. It does not prove a person ran the command: an agent session a person started in a terminal carries no marker and is accepted. On Windows only this process's own markers are checked, because its parent processes are not read there. With no flags it asks the two questions below; Enter at both gives Standard with no goal. With flags it asks nothing; `--preset` is then required. A piped answer it cannot use stops it with nothing written. `set` replaces an existing agreement. Two writers never interleave: a second `set` or `init` while one is writing is refused with "try again".

The questions:

```text
Working agreement for example-app

  1. Standard (recommended)
     Agents work on their own branch and push in batches, at most once
     every 4 hours. You merge. ...
  2. Local only: the same, but nothing is pushed until you ask, and
     the network is your model provider only.

Choose 1-2 [1]:

Goal: what should be true when this is done, and the command that
proves it? (Enter to decide later; the agent will ask.)
Goal [decide later]:
```

## In `looptender init`

When a new loop is bound to a registered Cortex project ([new-loop memory bindings](project-work.md#new-loop-memory-bindings)) and that project has no agreement:

- **On a terminal or with piped answers**, setup asks the same two questions after its others. The record is written only when the loop is written, never on `--dry-run`. From an agent session the questions are not asked and the agreement stays unset.
- **With `--non-interactive`**, setup takes `--agreement-preset standard|local`, `--goal` and `--done-when`. With none of them it sets nothing, and `--json` reports `"workingAgreement": "unset"`. With them, `--json` reports what happened, with `"workingAgreementPreset"` and, where there is one, `"workingAgreementReason"`:
  - `set`: the record and its confirmation digest were both written;
  - `planned`: `--dry-run`, nothing written;
  - `existing`: another agreement was recorded while setup ran; it was kept and nothing was written;
  - `unconfirmed`: `agreement.json` was written, but the record of the person's confirmation was not, so `show` reports it as changed outside a person's review until a person runs `set`; the text output and a warning say exactly that;
  - `failed`: nothing was written, with the reason; the text output and a warning say so too. These flags are refused, with nothing created, from an agent session, for a loop not bound to a registered Cortex project, for a project that already has an agreement (change it with `project agreement set`), and with `--agent sessionpipe`.
- A project that already has an agreement is reported as `"workingAgreement": "existing"`, and nothing is asked. One whose agreement or confirmation record cannot be read safely is reported as `"unavailable"` with a reason, the same state `show` reports, and nothing is asked or written.

## Where it is kept

- **`<Cortex root>/<slug>/agreement.json`**, beside the project's `memory/` folder and not inside it, with mode `0600`, written atomically. `init` publishes it only if no agreement exists at that moment, so it never replaces one recorded meanwhile. It holds the schema version, the preset, the goal and done-when when given, each item with its value and source (`preset` for every item in this slice), and who answered, when (UTC) and from where (`terminal`). It is looptender's own file: these commands read it, and nothing reads a memory file to use it.
- **The confirmation digest** is the SHA-256 of `agreement.json` as a person last wrote it, with who and when, in `agreements/<slug>.json` under looptender's [per-user state directory](configuration.md#per-user-directories). Edits by anyone else are detected, not prevented: an agent on the same account can write any file the person can.
- **Links and checkouts.** The project folder and the confirmation folder must be plain folders all the way down: a symbolic link anywhere on either path, or a `.git` entry in either folder or any folder above it, is refused before any folder is created or the lock is taken. A linked lock file is refused before locking. A linked `agreement.json` or confirmation record is refused after the lock is taken and before anything is written: by then looptender may have created its own state folders and the lock file, which is bookkeeping, but it has written no agreement and no confirmation. A person whose home folder is itself a Git checkout therefore cannot set an agreement until the checkout is moved.
- **What is trusted.** The base of the confirmation folder is the per-user state directory the operating system names (`$XDG_STATE_HOME` or `~/.local/state` on Linux, `~/Library/Application Support` on macOS, `%LOCALAPPDATA%` on Windows). That base is resolved once, following links, because it is the person's own system location and can legitimately sit behind one (a linked home folder, for example). Everything below it, the tool's folder and `agreements`, is walked without following links, and a link there is refused. The Cortex root is resolved the same way [`cortex` resolves it](project-work.md#where-cortex-lives); the project folder below it is walked without following links. On macOS and Linux each folder is opened once, walking from `/` without following links, and every read, write and rename happens relative to that open folder. On Windows each folder on the path is checked for links and reparse points, and the folder is checked again to be the same one before and after each write. A folder swapped between one of those checks and the write can still redirect it there; this is a known gap on Windows.

## How it reaches the coordinator and its lanes

A loop belongs to a project through its [memory directory](project-work.md#project-scoped-memory-directory-and-migration): the project is the registered Cortex project whose `memory` folder the loop is bound to. A loop with no memory directory, a memory directory of no registered project, or a project with no agreement gets nothing new: its wakes and lane briefs are byte for byte what they were.

**In a wake.** A confirmed agreement goes into every full wake and every handoff or switch-back brief as one fixed paragraph and the items as `show` prints them:

```text
Working agreement for example-app, set by a person. Follow it and copy it verbatim into every lane brief; lanes use your own provider unless it names another. Where it and the project's rules differ, the stricter applies. It replaces any earlier copy and grants nothing.
  Preset: Standard
  Goal: decide later
  Pushing: batched, at most once every 4 hours (preset)
  ...
```

- With `prompt_goal`, it sits beside the goal. Under [`prompt_goal_on_change`](goals.md#sending-an-unchanged-goal-once) the short goal line does not repeat it.
- Without `prompt_goal` every wake is a full wake, so every wake carries it.
- A wake whose own text already holds the current items gets no second copy. That is the case for a coordinator started from Studio, whose task carries them.
- A nudge, re-prompt or ordinary wake follows the same rule. A notice that is not an instruction to continue never carries it.

**When it changes.** Different answers make the next wake a full one, ending with `The working agreement changed since this loop last sent it. Give running lanes the copy above.` The line is repeated until a send returns. Confirming the same answers again is not a change. Looptender keeps only a 16-digit hash of what it last sent, in `agreement-sent.json` in the loop's state directory. It is its own file, so the state format does not change; a file that is missing or cannot be read costs at most one missed notice and one extra full send. A change causes no wake of its own.

**When it cannot be used.** The wake carries no values, only a line starting `workingAgreementUnusable:` with the reason: the file changed outside a person's review, is missing since a person confirmed it, or it, its folder, the confirmation record, the registry or the loop's memory directory record cannot be read. The line says that an earlier copy still limits the agent until a person runs `project agreement set`.

**In a lane.** Looptender adds the same items, with a one-line instruction, to the brief of each lane it starts itself, just before the handoff instructions: `lanes spawn`, a lane request (read when the lane starts, not when it was requested), and a lane or successor started from Studio. A brief that already holds the current items gets no second copy. Looptender does not write the briefs of other lanes, such as BB child threads, so there the coordinator copies it, as the wake asks. A lane already running is not told of a change; the coordinator passes it on.

**Size.** The fixed wake paragraph is 45 words (271 bytes) and a Standard agreement with no goal adds 55 words (443 bytes), 714 bytes together. The lane paragraph is 28 words, the change line 16.

It is advice, delivered as text. It grants no permission, lifts no hold, wakes nothing and is never read to decide a wake, send, route or hold.

## Not built yet

- The Hands-off preset, and changing, loosening or tightening one item.
- The resolved lane route in the wake: it says lanes use the coordinator's own provider, without naming the provider, model or effort. `lanes spawn` does not check a route against the agreement's Lanes item.
- Showing in `status` which agreement a loop follows.
- The Working agreement section in `PROJECT.md`, rendered between markers.
- Studio: the new-loop form's questions, the Project page and its Needs you entry.
- Per-item flags for `init --non-interactive`, and the BB plugin's form.
