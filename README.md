<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-hero-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-hero-light.webp">
  <img alt="looptender: a small dark-steel tender boat on mirror-still water connected by three taut tow lines to three larger vessels resting along a misty horizon, with a single studio-blue beacon on the tender's mast." src="docs/assets/looptender-hero-light.webp" width="1376">
</picture>

# looptender

**Looptender is a headless, harness-neutral operations layer for coding agents: it keeps long-running agent work going across your apps, accounts and limits.**

Headless in the sense of a headless CMS: it has no agent app of its own and plugs into the apps and command-line agents you already use, whichever harness they run in. It still has an interface: Looptender Studio is where you oversee every loop, account and decision.

Coding agents can work for hours, but something has to keep them working. A session goes idle with the task unfinished, a subscription reaches its usage limit, the network drops, a turn fails, or a decision needs a person and nobody notices. looptender runs on your machine beside the agent tools you already use and handles those cases: it wakes idle sessions, recovers from limits and failures within bounds you set, moves work to the next route you configured, and holds for you when a person is needed.

The agent does the repository work. looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in (the one exception: `lanes spawn` creates a branch and a working tree for a lane, either a worktree or, for a Codex lane with Git, a repository in the lane's own folder, nothing more), and it is not another chat interface: each session stays in the tool where it lives.

The goal is one place that coordinates what runs next, when and where it runs, and which of your configured accounts and models it uses, with progress, problems and decisions visible throughout.

> **Alpha.** looptender is alpha software until version 1.0. Commands, interfaces and saved-state formats can change between releases, much of its behaviour is verified by fixtures and stand-in agents rather than on real machines, and some of what this page describes is on `main` ahead of the latest release. [Availability](docs/availability.md) says what each release contains and what has been verified. Report bugs on the [issue tracker](https://github.com/looptender/looptender/issues) and security problems as described in [SECURITY.md](SECURITY.md).

## Where it works

- **BB threads:** the fullest support; watching, limits, handoff, a coordinator's lanes and stop run live, and takeover in a new conversation is tested with stand-ins.
- **Claude Code CLI:** headless sessions; probes and usage readings run live, the rest is tested with stand-in CLIs. Looptender lanes run here.
- **Codex CLI:** headless sessions; probes and a usage limit observed live, the rest tested with stand-in CLIs. Looptender lanes for a Codex coordinator, tested with stand-ins only.
- **Grok Build (formerly Cursor) CLI:** a session watched, resumed and stopped live once on macOS; limits and fallbacks through ACP tested with stand-ins only.
- **Antigravity CLI:** sessions, resume, stop and permission holds run live on macOS; limits and fallbacks tested with stand-ins only.
- **sessionpipe:** observes the sessions sessionpipe reports; tested with stand-ins only.
- **Other command-line agents:** described in configuration by their commands; tested with stand-in agents only.

[Works with](#works-with) says what each gets, and the [adapter matrix](docs/adapters.md) gives every capability with its evidence.

## Who it is for

People who run coding agents for long stretches and step away from them:

- You give one agent a long task and want it to finish without watching every turn.
- You run a coordinator session that splits a project across parallel lanes.
- You hold more than one account, subscription or model you are entitled to use (a work and a personal account, team seats, a cheaper model tier) and want work to continue on the next one when a limit is reached.
- You want a firm line around what an unattended agent may do, and to be asked when the answer is not clear.

## What it does

- **Keeps sessions going.** Wakes a session that went idle with work left, nudges one that stalled, and retries a failed turn, each within a cap.
- **Handles usage limits.** Waits for the reset the provider reports, or moves to the next of your preferred routes after a check confirms that route works: one small real request, or a check that sends nothing to a model where the provider allows one (Antigravity, Grok Build). A route is a model on an account at an effort level; you choose the routes and their order. [Routes](docs/fallbacks.md).
- **Takes over in a new conversation.** For a BB thread that opts in, a usage limit can start a new conversation on another configured provider and carry supervision, ownership and the lanes over to it. This is capped per loop and spaced at least an hour apart. A fallback on the same provider can instead opt in to switching the thread's model or reasoning level in place, at a turn boundary; looptender confirms the switch from BB and holds for you when it cannot. [Switch in place](docs/fallbacks.md#switch-in-place-on-the-same-thread).
- **Waits out outages.** Checks reachability before any recovery work and sends nothing while the network is down. A [service](docs/services.md) can run checks again after sleep or a restart.
- **Bounds unattended work.** Deadlines, send limits, a no-progress timeout based on Git activity (which a coordinator can opt to extend, a bounded number of times, when its lanes start and finish turns), and spacing between idle wakes limit how much an agent does while you are away. [Operations](docs/operations.md).
- **Holds for a person.** A provider refusal, a policy block, an error it cannot classify or an outcome it cannot confirm never moves work to another route. The loop holds and says why.
- **Lets you answer a waiting loop (unreleased).** `looptender reply` takes your answer on standard input and delivers it once, unchanged apart from one trailing line ending and any soft hyphens, at the front of the loop's next wake that carries its standing prompt, on BB and on headless Claude Code, Codex and Antigravity loops (Grok Build uses the same send but is untested). A waiting reply ends idle spacing and nothing else; it never rides a notice-only message, a re-prompt into a rate limit, or any re-prompt after a refusal or restriction. Archiving a loop drops the text of its replies. Replying never resumes a loop unless you add `--resume`, a reply wake does not count against send limits, and it is refused from an agent or a supervised session (a cooperative check) and on Windows. [Answering a waiting loop](docs/operations.md#answering-a-waiting-loop).
- **Supports a coordinator and its lanes.** For a BB coordinator it tracks lanes by count and state, leaves an idle coordinator alone while lanes are working, retries a failed lane when you opt in, and can record what was assigned and handed back. [Coordinating lanes](docs/coordinating-lanes.md).
- **Shows every loop in Looptender Studio.** `looptender panel` opens Studio, a local page served only to the same machine, with each loop's state, the reason for any hold, its routes and lanes. Pause, stop or resume a loop, or move it to another of its configured routes on its next check, each after a review. The earlier panel page (`looptender panel --classic`) is still there for arranging routes and signing in accounts. Studio covers loops, lanes (including person-confirmed native lane launches; live event streams, read-only diffs and turn-boundary checkpoints are also exposed on core `api/v2` ahead of the Studio UI pin), accounts, skills, multi-project Cortex memory with the shared rules for every project, and optional read-only [Ask](docs/ask.md) questions with person-confirmed action proposals on your own route. [Panel](docs/dock.md).
- **Keeps account usage current.** For signed-in accounts whose provider offers a reading that uses no model request (Codex, Antigravity, Claude Code on Apple silicon Macs, and Grok Build (formerly Cursor) where its `grok usage --json` answers), it reads quota and reset times and refreshes them about every 5 minutes for accounts in use (by a running loop or the account router) and about every 15 for the rest, while the panel or menu is running. With the account router on, the Accounts page also shows the newer usage the router sees on live Claude answers. [Accounts](docs/accounts.md).
- **Starts a coordinator from Studio (unreleased).** New coordinator on Studio's Work page sets up a supervised headless Claude Code coordinator for a project and starts it after one review. The review shows everything it gets: its route, working agreement, lanes, the coordinators it may message, the commands it may run with their paths, the folders it may write and its whole first message. It works in a detached worktree of the project's base commit, and the launch fetches nothing and runs no Git hook or driver. A repository the launch cannot check is refused with what to do instead: one with submodules, a partial clone, per-worktree settings or a Git filter. One launch runs at a time and six a day per device. A start whose outcome is unknown is never retried, and Studio then says only what Looptender knows, with the command to check the loop. [Studio API](docs/studio-api.md#starting-a-coordinator-from-work).
- **Switches Claude Code subscriptions at a limit (opt-in, macOS and Linux).** With two or more Claude Code subscriptions connected, one switch on Studio's Accounts page lets a session at its limit continue on the next subscription with room, then come back. Turning it on the first time also installs the router's background service; it stays off until a person turns it on, and the ordinary install never turns it on. Codex sessions started with looptender's own profile can be switched too, turned on from a terminal with `looptender router on --codex-home`; other Codex launches, BB's among them, are unchanged. [Account router](docs/design/router.md#turning-it-on-as-built).
- **Carries project memory across sessions.** Cortex keeps a project's memory, decisions and standing rules in one directory outside any single tool. Every full wake and handoff brief points the agent there first, so a successor on another provider starts from the same record. Agents read a short index and search the rest; obligations can name when they come due, and an optional check flags a promise or a correction that never reached memory. A new project can ask the conversation it starts from to write proposed records, which the person reviews one by one before any reach memory ([context import](docs/cortex-import.md), unreleased). Supervision never reads these files to make a decision. [Project memory](docs/project-work.md#where-cortex-lives).
- **Reaches you where you are.** Alerts go to Telegram, Slack, Discord, ntfy or Pushover, and a Telegram bot can show status and pause, stop or resume a loop from your phone. Studio opens on your own phone over your tailnet, signed in with a passkey ([Studio from your phone](docs/studio-remote.md)). A BB plugin shows loop state in the thread, and a macOS menu-bar app (developer build) lists your loops. [Integrations](docs/integrations.md).
- **Opens a headless loop's session (unreleased).** `looptender open` and Studio show whether a turn is running now and the saved session ID, and open the session in the provider's app or terminal: Claude Code, Claude desktop, the Codex app, Antigravity CLI and Grok Build CLI. Every way lets you type, so it waits until the loop is held and no turn is running; you pause the loop for yourself and hand it back when done. [Open a loop's session](docs/open-session.md).
- **Lets you say you are in a loop's session (unreleased).** `looptender claim session` tells the loop a person is working in its session, so its wakes wait until you release the claim or it expires (2 hours by default, at most 12) without holding the loop; stop and pause still win, and a check reads the claim again just before it sends anything. A damaged claim record holds the loop for a person with the fix. Setting one is refused from an agent or a supervised session (a cooperative check) and on Windows; anyone may release one. It does not stop a turn already running. [A person in the loop's session](docs/operations.md#a-person-in-the-loops-session).
- **Records when you are away (unreleased).** `looptender afk` records that you are away from the loops of a project, with a start notice to Telegram and the loops' report channels, and `looptender back` ends it and prints what happened meanwhile, built from records only: what needs you, checks, sends, failures, lanes and decisions. Agents in scope are told with their next wake: at Routine, the default, the coordinator takes the decisions your project's rules already allow instead of stopping to ask; at Quiet it decides nothing more than usual; at Extended, which asks for Touch ID or your password, it also gets the extras you name, such as merging a change that deploys. Questions that can wait are queued without holding the loop, and you answer them when you are back with `looptender reply`. No level changes an agent's permissions or lifts a hold. Studio can do the same on this device, at Quiet or Routine. [Away mode](docs/away-mode.md).
- **Updates without dropping loops.** On macOS and Linux a running daemon moves to a newly installed build after checking it, keeping state, holds and counts as they were.

## How it works

You talk to one coordinator per project. The coordinator splits work into lanes and reviews the results. looptender sits around the coordinator: it wakes it, keeps it within the limits you set, recovers it from failures, and holds it for you when a person is needed. A session that delegates nothing is supervised the same way.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-model-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-model-light.svg">
  <img alt="Diagram: You, at the top, set goals and give approvals to a Coordinator session and receive holds when a person is needed. A supervision frame labelled looptender surrounds the coordinator: it wakes it, bounds it, recovers it, and holds for you when needed. Below the frame, the coordinator delegates to three Lane conversations, which sit outside supervision and are tracked by count and state." src="docs/assets/looptender-model-light.svg" width="960">
</picture>

- **You** set goals and give approvals. A **hold** sends nothing until a person acts.
- **A loop** is a goal under supervision: the coordinator session you registered.
- **Lanes** are the child conversations a coordinator starts for parallel work.

looptender is a single binary for macOS, Linux and Windows. It runs on the same machine as the agents, from its own daemon, a managed service or a scheduler you already have, and checks each loop on a schedule. The computer has to be on for checks to happen.

Every decision comes from structured signals: exit codes, JSON fields, HTTP status and provider status commands. It does not read the conversation to decide anything. The [glossary](docs/glossary.md) defines the terms and the [architecture](docs/architecture.md) page gives the rules.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-failures-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-failures-light.svg">
  <img alt="Diagram: one row per case and what looptender does. Limit reached: moves to the next configured route after a test request, or waits. Connection lost: checks reachability and waits offline; existing holds still apply. Turn failed: retries within a cap; unclassified errors never change routes. No progress: nudges within a cap, then holds. Needs a person: holds supervision and shows why in status and the panel. Caption: When the right move is not clear, looptender holds and asks you." src="docs/assets/looptender-failures-light.svg" width="960">
</picture>

## What it never does

- Edit, commit to or merge a repository its agents work in.
- Read your conversation to make a supervision decision. The optional Cortex turn checks read recent turns only when you run them or add their hook.
- Sign in for you or create accounts. `looptender accounts connect` starts the provider's own sign-in only when you run it in a terminal, and you finish it in your browser.
- Write, refresh or copy a login. With subscription switching on, the account router reads a connected subscription's access token from the provider tool's own store when it sends a request on that subscription, keeps it in memory only, and attaches it only to the provider's message paths. Studio's Accounts page reads only the expiry from a Codex login file, and off macOS a Claude Code one, to show whether it is present or expired. [What the router reads, holds and writes](docs/design/router.md#the-boundary-with-its-evidence).
- Start a model request over a connection of its own. Supervision runs your installed agent tool with the logins and permissions you already set up. The opt-in account router forwards the requests of sessions you pointed at it, and nothing else.
- Send anything to a hosted service unless a person connected the device. The unreleased online Studio prototype is off by default; `looptender cloud connect` turns it on only with the Touch ID or password check, sends only [the documented fields](docs/cloud-protocol.md), masked by default, and nothing the service answers can act on a loop.
- Work around a provider's safeguards. A refusal or an account restriction is not a limit, and the loop holds for a person.

**Stop and pause always win.** A stop is handled before anything else on every check.

## Works with

Each session stays where it lives. looptender watches sessions in several tools from outside any one of them; it does not attach to a chat already open in an IDE window.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-tools-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-tools-light.svg">
  <img alt="Diagram: one machine with four groups of agent tools side by side, each keeping its own session: BB threads, headless Claude Code and Codex, standalone Grok Build (formerly Cursor) and Antigravity CLIs, and custom or sessionpipe agents. Below them, one looptender supervisor on the same machine connects to each session to watch, wake, bound, and hold. Caption: The session stays where it lives." src="docs/assets/looptender-tools-light.svg" width="960">
</picture>

| Tool | What you get |
| --- | --- |
| **BB threads** | The fullest support: an existing thread you pick, lane awareness, takeover in a new conversation, and a plugin that shows loop state in BB. |
| **Claude Code** and **Codex** | Headless sessions started and resumed by exact session ID, with wakes, bounded re-prompts, routes, limits and reports. |
| **Grok Build CLI** (formerly Cursor) | A standalone session as a loop's first route, resumed by exact session ID, with plan usage read from `grok usage --json` on installs where it answers. Through ACP (`cursor.transport: acp`), a rate limit that Grok Build marks in its structured retry state is recognized and can move the loop to another login or route; other errors, and a refusal, never move work. [Details](docs/cursor.md). |
| **Antigravity CLI** | A standalone session on the model and effort you name (never Opus), as a loop's first route or a fallback. Quota reads use no model request: a spent window read before a send moves the work to the next route, and back after the reset; a failed turn is never read as a limit. One Antigravity login per device. [Details](docs/antigravity.md). |
| **sessionpipe** | Observes a session that sessionpipe reports, wakes it when idle if you opt in, and reports loop state to a receiver you run. [Details](docs/sessionpipe.md). |
| **Other command-line agents** | Describe an agent in configuration by its status and resume commands. [Format](docs/configuration.md#an-agent-defined-in-configuration). |

## Install

With Homebrew:

```sh
brew install looptender/tap/looptender
looptender version
```

Or download an archive for macOS, Linux or Windows from the [latest release](https://github.com/looptender/looptender/releases/latest) and check it against the published `checksums.txt`. From the next release, releases also carry a [Traceweave signing record](docs/release-signing.md), which shows only that a one-time key signed a statement naming the release's bytes, in this repository's release workflow run. The archives are not code-signed or notarized, and the executable inside them is named `keepgoing`. Or build the current source with Go 1.26.6 or newer:

```sh
go install github.com/looptender/looptender/cmd/looptender@main
```

The BB plugin and the macOS menu-bar app are installed separately. [Installing looptender](docs/install.md) covers both, along with development builds and upgrades.

## Quick start

Sign in to a supported agent CLI, or have an existing BB thread. Then, from a Git project with at least one commit:

```sh
looptender init
```

1. Answer four questions: a name for the loop, the task and how to tell it is done, which agent to keep going, and for a BB thread its ID (`bb status` in that thread shows it). One more comes only when the current directory is not a Git checkout with a commit, or when BB cannot confirm the thread; for a BB thread, setup also asks whether to bring that conversation's context into project memory (default Not now). Everything else takes a default: one agent with no other routes, your current login and model, and standard limits. `looptender init --advanced` asks every question.
2. Review the plan and the defaults, then type the loop's name to create it. On a terminal that cannot report typed-ahead input (Windows consoles, systems other than macOS and Linux), use `looptender init --advanced` or the flags with `--non-interactive` instead; see [setup](docs/setup.md). Setup writes a **disabled** private configuration outside your checkout and runs nothing.
3. Run the `doctor` command that setup prints, and read its warnings.
4. Run the printed `start --foreground` command to supervise the loop, or `--background` to detach.

Then, with the configuration path setup printed (this one is fictional):

```sh
looptender status -c /private/example-loop/looptender.yaml
looptender pause -c /private/example-loop/looptender.yaml --note "reviewing by hand"
looptender resume -c /private/example-loop/looptender.yaml
echo "Use the staging database, not production." | looptender reply -c /private/example-loop/looptender.yaml
looptender stop -c /private/example-loop/looptender.yaml
looptender panel
```

`stop` ends the supervised conversation at the next check, `resume` clears a hold (`resume --await-user-only --since TIME`, as `status` prints it, clears only the waiting-for-you hold it names and keeps a pause or stop), `reply` answers the loop with its next wake, and `panel` opens Looptender Studio, the local pages for every loop. On macOS the printed path contains a space, so keep the quotes setup prints around it.

The agent finishes the loop itself: when the whole task is done and verified, it runs the `complete` command its prompt names, and the loop holds and sends nothing more. A person can run `complete` too. To be done with the loop, run `stop`, then `looptender archive -c …`: the loop is listed apart, later setups in the same project stop warning about it, and a background daemon exits at its next check. `stop` alone leaves a background daemon running; `looptender daemon-shutdown -c …` ends it without archiving, and Ctrl-C ends a `--foreground` one. [Uninstalling](docs/install.md#uninstall) lists everything looptender keeps on your machine.

The [setup guide](docs/setup.md) covers scripted setup, accounts, limits and Windows.

## Documentation

- [A tour of looptender](docs/overview.md): routes, the prompt, the panel, alerts and limits in more depth.
- [Setup](docs/setup.md), [configuration](docs/configuration.md), [operations](docs/operations.md), [diagnostics](docs/diagnostics.md), [services](docs/services.md) and [owned schedules](docs/schedules.md).
- [Routes](docs/fallbacks.md), [API routes](docs/api-routes.md), [accounts](docs/accounts.md), [the panel](docs/dock.md), [Ask](docs/ask.md), [opening a loop's session](docs/open-session.md) and [project memory](docs/project-work.md).
- [Coordinating lanes](docs/coordinating-lanes.md), [goals](docs/goals.md) and the [shared agent engineering workflow](integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md).
- [Architecture](docs/architecture.md), [glossary](docs/glossary.md) and [testing](docs/testing.md).

For status and history: [availability](docs/availability.md) says what is released and what has been verified, the [roadmap](docs/roadmap.md) says what comes next, and the [changelog](CHANGELOG.md) and [release notes](docs/releases/) record each release.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for commit sign-offs and the short [contributor agreement](CONTRIBUTOR_LICENSE_AGREEMENT.md). Use fictional data everywhere, and keep the split this page follows: the README describes the product, and status, verification and history go in [availability](docs/availability.md), the roadmap and the changelog ([capability and documentation review](docs/testing.md#capability-and-documentation-review)).

## License

looptender is **source-available** (not OSI-approved open source) under the [Sustainable Use License 1.0](LICENSE).

- **Permitted without a fee:** Personal use, ordinary internal company use supervising your company's own agents, using your own installation in consulting or client work, and inspecting or modifying the source for a permitted use.
- **Separate agreement required:** Selling or commercially redistributing looptender or a modified version, incorporating its implementation into a commercial product (such as an IDE, agent host or managed service), or offering it as a paid hosted service.

An agent or tool that makes itself supervisable, or that calls a permitted looptender installation through its command line and JSON output, does not by itself require a commercial agreement. See the [licensing guide](LICENSING.md) for the open boundary pledge, licensing FAQ, examples and commercial inquiries; the license text governs.
