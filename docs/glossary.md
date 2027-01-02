# Glossary

**looptender** is the product name, formerly keepgoing. The released v0.2.0 command remains `keepgoing`; plugin ids, configuration keys, paths and wire identifiers retain their documented compatibility names. See the [README](../README.md) for the release boundary.

The words looptender uses for its own concepts. New documentation, command output and interface text use these. Older words in configuration and code are listed with what they mean, and are not being renamed.

| Term | Meaning |
| --- | --- |
| **Loop** | One goal being worked on under supervision: a session looptender observes, wakes, recovers and bounds until the goal is complete or a person is needed. A loop has one owner at a time. |
| **Lane** | A delegated part of a loop: a child conversation the loop's agent started to work on something in parallel. A [Looptender lane](native-lanes.md#moving-at-a-usage-limit) runs in its own worktree and may resume on another model at a usage limit when a person enables that step. For BB, looptender knows a loop's lanes by count and state. It does not supervise or create them; it retries one only with `bb.children.retry_errored`, changes one's model and tells it to continue only at a usage limit and only at a step with [`bb.lanes: same`](fallbacks.md#move-lanes-at-a-limit-too), and puts it back on its earlier model once that limit has passed (unreleased), stops one only when a person asks with `stop --lanes`, and, at a usage limit, may cancel the retry BB itself queued on one just before replacing or moving it. In v0.2.0, a BB loop that opts in with `bb.children.retry_errored` has looptender ask BB to retry the failed turn of a lane that was working and then failed; to decide that, it reads typed fields of the lane's event log, never its message text. See [lane recovery](operations.md#lane-recovery). Since v0.4.0, a BB loop that opts in with `bb.children.record_models` has looptender read two typed fields of each lane's first turn request, to show in `status` which model and effort the lanes were [started with](operations.md#what-lanes-were-started-with); it acts on no lane. With none of these keys no lane's log is read. |
| **Lane record** | Looptender's write-once account of a settled Looptender lane: which loop, lane and provider, base and head commits, times it claims, outcome, and digests of the lane's handoff and report. Built from structured records only. From v0.6.0; see [records](native-lanes.md#records). |
| **Signing key** | The one Ed25519 key per device that signs lane records, created and retired only by a person; shown by the first 32 hex digits of its public key's SHA-256. A signature shows only that this key signed a statement naming a record's bytes. From v0.6.0; see [signing a record](native-lanes.md#signing-a-record). |
| **Loop message** | A short report one loop's agent leaves for another loop on the same device, after that direction was allowed from a terminal with no BB or supervisor marker (a cooperative check that an interactive agent session also passes). It rides the receiving loop's next wake as one fixed line and is read with `messages read`; it causes no wake, carries no authority and is never a person's instruction. From v0.6.0; see [messages between loops](operations.md#messages-between-loops). |
| **Coordinator** | A role, not a separate object: a conversation that hands out lane work and reviews it, and is the parent of those lanes. When a loop supervises a coordinator, the coordinator's direct children are the loop's lanes. A coordinator is usually the loop's owner but need not be: the owner is the one recorded in the loop's ownership (in `control.json`) as allowed to change the loop, and a terminal or scheduler may be the owner instead. Being a coordinator grants nothing: no authority over lanes, holds or answers. A lane can be the coordinator of its own lanes. |
| **Route** | Somewhere a turn can run: a model on an account at an effort level, for example a provider's large model on a personal subscription at medium effort. Later a route may also name a place. A loop has an ordered list of routes, most preferred first. |
| **Preferred routes** | The routing rule: work does not stop while any route can take it, so on a limit the loop moves to the next available route at once; and it returns to the most preferred available route at the next turn boundary. Routing uses facts about resources (usage, availability, connectivity, cost class) and never judges the content of the work. Partly implemented; see the [roadmap](roadmap.md#preferred-routes-planned). |
| **Device** | A machine a person has set up for looptender, shown by its own name. Each device has one or more roles: it runs loops, it is a panel, or (planned) it relays. Today there is one role in use and no enrollment: a device is the machine looptender runs on. In the planned design a device is any machine a person has enrolled, and a phone is a device with the panel role only. A device that runs loops supervises the loops that live on it and keeps working when other devices are unreachable. A loop belongs to exactly one device at a time and is always shown with it; see [naming the device](#naming-the-device). |
| **Fleet** | The devices one person has enrolled to work together. Planned, not built; see [loops across devices](devices.md) and roadmap item P9. |
| **Hop** | Planned, not built: a loop moving from one device to another. The owning device offers it, another device in the fleet takes it, ownership moves exactly once, and the new device starts a new conversation with its own logins. See [loops across devices](devices.md). |
| **Relay** | Planned, not built: a role a device may have, and the device that has only that role. A relay carries status and control messages between a panel and devices that cannot reach each other directly. It holds no logins, runs no agents, owns no loops and cannot read what it carries. A request from an agent to its provider never goes through a relay. |
| **Command center** | The idea, not a product name: supervision runs on the device where the agents and their logins are, not in a hosted service. Used in design writing. |
| **Run** | One stretch of a loop's work, from when it is started or resumed until it completes. Runs have identifiers, not names; see [run discovery](run-discovery.md). |
| **Claim** | A person's record that they are the one at work in something for now. Today one kind exists: a person saying "I am in this session" with `looptender claim session`, which withholds the loop's wakes until they release it or it expires. A claim is not a hold: nothing waits for a resume, and stop and pause still win. Not the session claim a check takes so that two loops do not act on one session at once ([one loop per session](operations.md#one-loop-per-session)), which is a lock between loops. See [a person in the loop's session](operations.md#a-person-in-the-loops-session). |
| **Hold** | A state in which looptender sends nothing until a person acts: paused, stopped, awaiting a person, or completed. |
| **Check** | One pass of the supervisor over a loop: observe, decide, act, record. The command is `keepgoing tick`. |
| **Goal** | The task and its completion criteria, recorded by `init` (when you say yes) with a revision number and shared with the agent in its wakes. It describes the work; it does not prove the work is done. See [goals](goals.md). |
| **Source** | Planned, not built. Where a goal comes from when a person did not type a command: code that notices a goal in one place a person turned on for that device, such as a folder of text files, and offers it for a start review. A source never starts a loop; see the [goal folder design](design/goal-inbox.md). |
| **Inbox** (goal inbox) | Planned, not built. The mechanism that takes a goal a source offers, shows a person a start review, takes their confirmation and starts the loop. It is off by default for each source and device, and a person can pause it: while paused nothing is offered and no earlier review can be confirmed. Not the notice list that `looptender inbox` shows. |
| **Start without asking** | Planned, not built. A switch a person may turn on for one source on one device, off by default. While it is on, ending a goal with the ready phrase is the confirmation, and no review waits. Whoever can write to that source can then start work from it, within the standard preset and the caps. |
| **Home folder** | Planned, not built. The one folder a person chose in which a goal about something new gets its own new, empty project folder. |
| **Standing stop** | A project has a standing stop when a person stopped a loop for that project and has not started it again. While it stands, a start review prepared from a source's goal for that project cannot be confirmed. |
| **Standard preset** | A coordinator launch that loosens nothing: the Standard [working agreement](working-agreement.md), the permissions and writable folders the launch review shows without additions, and no lane route stronger than the coordinator's. A launch from a source's goal gets this and nothing more. |
| **Quota group** | A label for routes that share one usage limit, such as two models on the same subscription. A limit on one route skips the others with the same label. `init` calls it the quota pool label; in configuration it is `group`. |
| **Reply** | Text a person typed to one loop with `looptender reply`, delivered once, unchanged apart from one trailing line ending and any soft hyphens, and quoted in a fixed frame, at the front of the next wake or error re-prompt to that loop's current conversation that carries the standing wake prompt (never a nudge, a notice-only message, a re-prompt into a rate limit, or any re-prompt after a refusal, a policy block or a restriction). It carries no authority over looptender's controls, holds or caps, is never read to decide anything, and an agent or supervised session cannot send one (a cooperative check, not proof of a person). Not `bb thread tell`, which agents use to message each other, and not the loop-message kind `reply`, which one loop sends another. See [answering a waiting loop](operations.md#answering-a-waiting-loop). |
| **Wake**, **nudge**, **re-prompt** | The three messages a check sends: a wake to an idle session with work left, a nudge to a stalled one, a re-prompt after a failed turn. Nudges and re-prompts have caps; idle wakes can be spaced out. |
| **Daemon** | The looptender process that runs a loop's checks on an interval. `start` launches one; `daemon-shutdown` or `archive` ends it, and `stop` does not. A [service](services.md) restarts it after sleep or a reboot. |
| **Cortex** | A project's memory, decisions and standing rules, kept in one folder outside any tool. Wakes point the agent there; supervision never reads it. See [project memory](project-work.md#where-cortex-lives). |
| **Memory journal** | `.journal/writes.jsonl` in a Cortex memory folder: one line per write made through looptender's [safe memory writes](cortex-safe-writes.md), with the file, its digests, the time and who wrote it, and the away id of a decision taken under one, never the text. A change to a journaled file that the journal does not explain is an **unattributed** write. |
| **Panel** | The working word for the place a person looks and acts: a local page looptender serves to the same machine, with a small presence item in the menu bar or tray. Referred to as "the dock" while it is being designed; the name is not settled. |

## Words to avoid

- **Node.** Readers take it to mean a machine. Use *route* for a model on an account, and *device* for a machine.
- **Server**, for looptender itself. Nothing is hosted. The local page is served only to the same machine.

The run-discovery documents use "node" and "link" for the record types of the run graph. That is a storage term and is unrelated to routing.

## Older words still in configuration and code

| Word | Where | Means |
| --- | --- | --- |
| `primary` | `keepgoing.yaml`, status | The loop's first route. |
| `fallbacks`, candidate | `fallbacks.yaml`, `fallbacks` commands | The loop's other routes, in order. |
| target | status, timeline, code | The route a loop is on now. |
| handoff, switch-back | commands, reports, timeline | Moving to a less preferred route, and returning to a more preferred one. |
| child, child thread | status, timeline, code | A lane. |

## What moves, and what never does

Under preferred routes, work moves to wherever it can continue. That is deliberate, and it is bounded so that it cannot spread on its own:

- A loop uses only the routes, accounts and devices a person has configured for it. looptender never discovers and adopts new ones, creates accounts, signs in by itself, or copies a credential into another store or file. `accounts connect` starts a provider's own sign-in only when a person runs it.
- looptender never installs or starts itself on another machine. A loop moves between devices only by an explicit transfer, and has exactly one owner at a time.
- Creating a conversation is opt-in per route, capped per loop (a person's own move from Studio has a per-loop cap of its own, renewed only by a person) and spaced in time, and an attempt with an unknown outcome holds for a person instead of trying again.
- Every move is recorded with its reason, and stop and pause apply before any move.
- A refusal, a policy block or an account restriction is not a limit. It never causes a move to another route. A restriction holds for a person; a refused turn is continued in the same session, because refusals are often false flags, until a long streak asks a person. Spreading work across allowances means using accounts the person already holds and may use, never creating or rotating identities to get around a provider's limits.

## Naming the device

- A loop is always shown with its device: `example-app · release prep` on `laptop`. This holds in status, timelines, reports and the panel, including when there is only one device, so that a report read somewhere else still says where the loop is.
- A device is named by its own name everywhere. "This device" means the device that runs the loops the text is about, and is used only where the reader is certainly on that machine: command output in a terminal there, the macOS menu and its notifications, and the panel when it is opened on the same machine. It may follow the name, as in `laptop (this device)`; it never replaces it.
- Text that may be read elsewhere (reports, a panel opened from another machine or a phone) never says "this device" or "this computer": on a phone, which is a device with the panel role only, a reader would take it to mean the phone. Where the name is not shown, such text says "the computer running Looptender".
- The name is private by default. The panel shows it once a person shows identifiers, and a report carries only a label the person set, or none; the host name in an away mode notice is the exception. Local commands print it.

## Names

A name says what the work is, not how it started.

- A coordinator's loop and its BB thread: `Project · Coordinator (Provider)`, for example `Example Notes · Coordinator (Codex)`, with loop ID `example-notes-coordinator`; a second live coordinator is `Coordinator 2`, and a later loop of the same coordinator keeps the name and takes the ID `example-notes-coordinator-r2`. See [starting a coordinator](design/coordinator-start.md#2-one-naming-rule).
- A new loop's ID holds the project and the role only, never a provider or a model, so it stays right when the loop moves to another provider. An ID that is taken gets a number (`-2`, `-3`, or `-r2` for a later loop of the same coordinator). A provider's name stays in an ID only where it is part of the project's own name, as in `codex-tools-coordinator`. An ID made before v0.7.0 is never changed; the provider a loop is on is in its shown name.
- Any other loop: `project · goal`, for example `example-app · release prep`.
- A lane: `project · topic`.
- A conversation looptender creates when it hands off to a new one has the loop's shown name with the new provider, then ` · continued` and eight characters that let Looptender find it again: `Example Notes · Coordinator (Claude Code) · continued 0a1b2c3d`. That ending is not part of the loop's name. See [successor thread titles](operations.md#bb-successor-thread-titles).
