# looptender

**Looptender is a headless, harness-neutral operations layer for coding agents.** It keeps long-running agent work going across your apps, accounts and limits.

https://github.com/user-attachments/assets/8a05771f-c5f5-4c27-989f-917415648fe3

A 35-second video with music and no speech: one agent works on one job until it hits a limit, an error or a dropped connection, and Looptender keeps it going within the bounds you set.

Our goal: write what you want wherever you already write, and have it built.

Give your agent a task and a way to check the result. If the session goes idle halfway through, Looptender can wake it. When the agent asks Looptender to wait for you, the loop goes on hold and you can see why.

## Index

**Get started** · [Install](#install) · [Quick start](#quick-start) · [Supported tools](#works-with)

**Run a project** · [How it works](#how-it-works) · [Controls](#manage-a-loop) · [Privacy and permissions](#privacy-and-permissions)

**Explore** · [Documentation](#documentation) · [Contributing](#contributing) · [License](#license)

> **Alpha until 1.0.** Commands and saved formats can change. Some features on `main` are ahead of the latest release. [Availability](docs/availability.md) distinguishes shipped features, live checks and tests with stand-in agents.

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-hero-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-hero-light.webp">
  <img alt="looptender: a small dark-steel tender boat on mirror-still water connected by three taut tow lines to three larger vessels resting along a misty horizon, with a single studio-blue beacon on the tender's mast." src="docs/assets/looptender-hero-light.webp" width="460">
</picture>
</p>

## Install

**macOS, Linux and Windows** · Download your platform’s archive and `checksums.txt` from the [v0.6.0 release](https://github.com/looptender/looptender/releases/tag/v0.6.0). [Verify the SHA-256 checksum](docs/releases/v0.6.0.md#check-your-download) before unpacking. The archives are unsigned and not notarized. v0.6.0 needs macOS 13 or newer.

If you’re [upgrading from v0.5.0](docs/releases/v0.6.0.md#upgrading-from-v050), stop supervision and back up your loops and accounts first.

Put the unpacked executable on your `PATH`. Run `keepgoing version` to check for `v0.6.0`. Use `keepgoing` (`keepgoing.exe` on Windows) in place of `looptender` in the quick start.

**Go 1.27.5 or newer** · Build the same release as `looptender`. Go builds report `dev`.

```sh
go install github.com/looptender/looptender/cmd/looptender@v0.6.0
```

**Homebrew on macOS or Linux** · After a new release, the tap can lag behind. If `looptender version` reports a release older than `v0.6.0`, use the [release archive](docs/install.md#release-archive) for setup.

```sh
brew install looptender/tap/looptender
looptender version
```

[Installation guide](docs/install.md) · [BB plugin](integrations/bb-plugin-keepgoing/README.md#install) · [Upgrades and rollback](docs/operations.md#upgrading-and-rolling-back)

In the v0.6.0 source: `scripts/install.sh` provides a checksum-verifying POSIX release installer, and [packaging/container/README.md](packaging/container/README.md) documents the non-root multi-architecture (`linux/amd64`, `linux/arm64`) container recipe with `tini` init. The installer is tested offline only, so live GitHub release downloads remain unverified. The container is built and run in CI with a stand-in agent; no image is published, and a machine restart and a real provider remain unverified.

## Quick start

Choose an existing BB thread or sign in to a supported CLI (Claude Code, Codex, Grok Build or Antigravity). Make sure the tool's command is on your `PATH`. In your own terminal, run setup from a Git project with at least one commit.

```sh
looptender init
```

1. **Describe the goal.** Give the loop a name, a task and a way to verify it. For example, “Find the broken links in the guide, fix them and run the link checker.”
2. **Choose the agent.** For BB, run `bb status` in the thread to find its ID. Setup writes a disabled configuration outside the checkout. Nothing starts yet.
3. **Check the setup.** Review the task and configuration, then run the `doctor` command that setup prints. Fix any errors and read the warnings before you continue. A new Claude Code or Codex loop may need [permission to edit files](docs/setup.md#let-a-headless-agent-edit-files).
4. **Start supervision.** Run the printed `start --foreground` command. Copy the whole line, with any quotes or backslashes in the configuration path.

In a second terminal, check your loop with `looptender status -c "/path/to/looptender.yaml"` using the path from setup. On macOS and Linux, `looptender panel` (and `looptender studio` from v0.6.0) opens **Looptender Studio**. On Windows, use `looptender dock` for a read-only view, or from v0.7.0 `looptender studio` for [Studio](docs/windows.md#studio-on-windows), read-only there apart from Ask.

The [setup guide](docs/setup.md#first-loop) covers scripted setup, custom limits and the shorter wizard from v0.6.0. On a Windows console with v0.6.0 or later, use `looptender init --advanced`.

## Works with

Your session stays in the agent tool. Looptender runs on the same machine and needs it awake to run checks.

| Tool | How you use it |
| --- | --- |
| **BB** | Supervise an existing thread, track its lanes and see loop status in the plugin. |
| **Claude Code and Codex** | Start headless sessions and resume them by exact session ID. |
| **[Grok Build](docs/cursor.md) and [Antigravity](docs/antigravity.md)** | Run a standalone CLI session. Route and quota support varies by release. |
| **[sessionpipe](docs/sessionpipe.md)** | Observe a reported session. Waking an idle session and reading its limits are each opt-in. |
| **[Other command-line agents](docs/configuration.md#an-agent-defined-in-configuration)** | Describe the tool's status and resume commands in configuration. |

<details>
<summary>See how the tools connect</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-tools-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-tools-light.svg">
  <img alt="Diagram: one machine with four groups of agent tools side by side, each keeping its own session: BB threads, headless Claude Code and Codex, standalone Grok Build (formerly Cursor) and Antigravity CLIs, and custom or sessionpipe agents. Below them, one looptender supervisor on the same machine connects to each session to watch, wake, bound, and hold. Caption: The session stays where it lives." src="docs/assets/looptender-tools-light.svg" width="960">
</picture>

</details>

Check the [adapter matrix](docs/adapters.md) for each tool's capabilities and evidence. Looptender cannot attach to an arbitrary chat open in an IDE.

## How it works

A **loop** is a goal under supervision. You can run one session or let a coordinator delegate work to **lanes**. Each lane is a child conversation that can work in parallel with the others. The coordinator assigns the work and reviews what comes back.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-model-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-model-light.svg">
  <img alt="Diagram: You, at the top, set goals and give approvals to a Coordinator session and receive holds when a person is needed. A supervision frame labelled looptender surrounds the coordinator: it wakes it, bounds it, recovers it, and holds for you when needed. Below the frame, the coordinator delegates to three Lane conversations, which sit outside supervision and are tracked by count and state." src="docs/assets/looptender-model-light.svg" width="960">
</picture>

| When this happens | What Looptender does |
| --- | --- |
| A session goes idle or a turn fails | Wakes the session or retries within your limits. You can set a deadline, cap sends and limit time without progress. |
| An active session stalls with input already queued | From v0.6.0, Looptender [skips the extra nudge](docs/operations.md#bounds-on-repeated-work). The usual countdown to a hold continues. |
| A provider reports a usage limit | Waits for a reset or moves to the next of your [preferred routes](docs/fallbacks.md) after checking it. A route is a model on an account at an effort level. A check can send a real model request. `looptender limits plan` shows what each coordinator would do. |
| The network drops | Waits for connectivity before trying to recover. Existing holds remain in place. |
| A person needs to decide | Puts the loop on **hold**. Supervision sends nothing until a person acts. |

<details>
<summary>See the recovery diagram</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-failures-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-failures-light.svg">
  <img alt="Diagram: one row per case and what looptender does. Limit reached: moves to the next configured route after a test request, or waits. Connection lost: checks reachability and waits offline; existing holds still apply. Turn failed: retries within a cap; unclassified errors alone never change routes. No progress: nudges within a cap, then holds. Needs a person: holds supervision and shows why in status and the panel. Caption: When the right move is not clear, looptender holds and asks you." src="docs/assets/looptender-failures-light.svg" width="960">
</picture>

</details>

## Manage a loop

**Stop and pause take priority at the next check.** Use Studio or the [command line](docs/operations.md) to manage the loop.

- **The last seven days** in local Studio, from v0.6.0. Overview [counts device activity](docs/dock.md#read-device-activity-in-overview) across registered loops with identifiers hidden. In v0.6.0, press **Read activity**.
- **Read diagnostics** in local Studio, from v0.6.0. There, show identifiers and select a loop in Overview or Work to [see why wakes were withheld, what types of messages were sent, daily BB context readings and the saved PR](docs/dock.md#check-one-loops-diagnostics-outside-classic).
- **Pause** supervision to review work. Check the reason for each hold before using `resume`, which also clears stop and completion.
- **Stop** the supervised session. The background daemon keeps running until you archive the loop or [shut down the supervisor](docs/operations.md#shut-down-only-the-supervisor).
- **Complete** a loop once the whole task is verified. An agent can also mark its loop complete.
- **Archive** a stopped loop to set it aside. See [uninstalling](docs/install.md#uninstall) for what remains on the device.

## Privacy and permissions

- **Your code.** The agent edits the project. Looptender never edits project code, commits or merges. From v0.6.0, [`cortex pack apply`](docs/cortex-pack.md), which `cortex init` offers to run, adds the starter rules you choose to `AGENTS.md`, for you to review and commit. Opt-in [lane launches](docs/native-lanes.md) can create branches and working trees. From v0.6.0, confirming a [coordinator launch](docs/studio-api.md#starting-a-coordinator-from-work) creates a detached worktree. The project's rules also allow a [folder that picks up goals](docs/design/goal-inbox.md), in which Looptender would read the text files you save into one folder you chose, append its own lines at the end of a goal's file or note without changing yours, and make a new empty folder for a goal about something new; none of that is built. A start stays your confirmation unless you turn on "start without asking" for a folder, which is off by default.
- **Your conversations.** Supervision uses structured signals such as exit codes and provider status. It never reads transcript text to decide what to do. Optional [Cortex checks](docs/cortex-check-turn.md) can read recent turns. The optional [turn audit](docs/cortex-audit-turns.md) sends selected excerpts to a model through Claude Code.
- **Opening a Looptender lane.** Even with identifiers hidden, Studio can load its [recorded transcript](docs/studio-api.md#lane-events-and-actions). In a person’s eligible local session or an authenticated remote session it can also load [code changes and route and account details](docs/studio-api.md#a-lanes-session) before you select **Diff & PR**. BB transcripts stay in BB.
- **Your accounts.** You sign in and choose the routes. Studio can read login files to check expiry. The optional [account router](docs/design/router.md#the-boundary-with-its-evidence) reads access tokens from connected provider tools and keeps them only in memory.
- **Provider safeguards.** Refusals, policy blocks and account restrictions never trigger a route change. An error Looptender does not recognise never does by itself: only when you [say that this one error was a limit](docs/operations.md#an-error-looptender-does-not-know), once. After a [refused turn](docs/operations.md#a-refused-or-restricted-turn), Looptender can send the usual continue prompt in the same session. An account restriction puts the loop on hold. See [accounts, plans and provider terms](docs/accounts-and-provider-terms.md) for the dated operational reading.
- **Your skills.** From v0.6.0, a local Studio session with changes enabled can [read and edit personal skills](docs/studio-api.md#personal-skill-documents) on macOS and Linux. Studio shows the destination and proposed file before saving. A configured agent may load the saved instructions.
- **Your connections.** Studio opens locally. [Phone access](docs/studio-remote.md), [alerts](docs/integrations.md) and the [hosted prototype](docs/cloud-protocol.md) (from v0.6.0) require separate setup.
- **One loop, not a fleet.** Looptender's supervision guarantees apply to one loop at a time. Across a fleet of loops and lanes, a coordinator or person still owns work decomposition, file ownership, code review, merging, cross-loop priority, shared host resources and release gates. See [One loop vs. a fleet](docs/fleet.md).

## Documentation

| I want to… | Read |
| --- | --- |
| Understand a loop | [Tour](docs/overview.md) · [Rehearsal, no account needed](docs/demo-run.md) · [Glossary](docs/glossary.md) · [Architecture](docs/architecture.md) |
| Run unattended | [Configuration](docs/configuration.md) · [Agent in a smolvm machine](docs/smolvm.md) · [Looptender in a smolvm machine](docs/smolvm-inside.md) · [A desktop in a smolvm machine](docs/smolvm-desktop.md) · [Let the agent use the whole computer](docs/whole-computer.md) · [Services](docs/services.md) · [Schedules](docs/schedules.md) · [Diagnostics](docs/diagnostics.md) · [Headless sign-in](docs/headless-signin.md) |
| Choose where work runs | [Accounts](docs/accounts.md) · [Routes](docs/fallbacks.md) · [Accounts, plans and provider terms](docs/accounts-and-provider-terms.md) |
| Coordinate a project | [One loop vs. a fleet](docs/fleet.md) · [Goals](docs/goals.md) · [Lanes](docs/coordinating-lanes.md) · [Project memory](docs/project-work.md) · [Shared engineering workflow](integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md) |
| Work in VS Code | [Using Looptender with VS Code](docs/vscode.md) |
| Start from a text file | [Any editor: write a goal, run one command](docs/any-editor.md) |
| Start from a note on a Mac | [Apple Notes as a place to write goals](docs/notes-source.md) |
| Use Studio | [Panel](docs/dock.md) · [Ask](docs/ask.md) · [Studio API](docs/studio-api.md) |
| Use what is new in v0.6.0 | [Answer a loop](docs/operations.md#answering-a-waiting-loop) · [Open a session](docs/open-session.md) · [Away mode](docs/away-mode.md) · [Context import](docs/cortex-import.md) · [Starter rules](docs/cortex-pack.md) · [API routes](docs/api-routes.md) · [Wake hints](docs/wake-hints.md) |
| Track releases | [Roadmap](docs/roadmap.md) · [Changelog](CHANGELOG.md) · [Release notes](docs/releases/) · [Signing records from v0.6.0](docs/release-signing.md) |
| Check support status | [Support tiers and evidence](docs/evidence.md) |

## Contributing

[Report a bug](https://github.com/looptender/looptender/issues) or [report a security issue privately](SECURITY.md). Before submitting changes, read [Contributing](CONTRIBUTING.md), the [contributor agreement](CONTRIBUTOR_LICENSE_AGREEMENT.md) and the [testing guide](docs/testing.md#capability-and-documentation-review). Use fictional examples and sign off your commits.

## License

Looptender is source-available under the [Sustainable Use License 1.0](LICENSE). Personal use, ordinary internal use and using your own installation in client work are permitted without a fee.

Selling or commercially redistributing Looptender, incorporating its implementation into a commercial product or offering it as a paid hosted service requires a separate agreement. The [licensing guide](LICENSING.md) covers integrations and examples. The license text governs.
