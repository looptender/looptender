# A project's working agreement (unreleased)

A registered Cortex project can hold a **working agreement**: the person's answer to how agents work on it. It says how often work is pushed, who merges, what may leave the project, and which provider lanes use, with an optional goal. This is the first slice of the [design](design/working-agreement.md): the record, two presets and the two setup questions. The record is not yet delivered to the coordinator or its lanes; see [Not built yet](#not-built-yet).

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

## Not built yet

- The Hands-off preset, and changing, loosening or tightening one item.
- Delivery: the agreement does not reach the coordinator's or a lane's wake, and a changed record does not yet put `workingAgreementUnusable` in a wake.
- The Working agreement section in `PROJECT.md`, rendered between markers.
- Studio: the new-loop form's questions, the Project page and its Needs you entry.
- Per-item flags for `init --non-interactive`, and the BB plugin's form.
