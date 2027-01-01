# A computer-use trial in a smolvm Linux desktop (design)

Status: **accepted by the owner on 2026-12-27, started on 2027-01-01**, every
[question](#questions-for-the-owner) as recommended. The caps are 2 USD a run
and 30 USD in total, with the existing key. [Stage 0](#a-staged-plan), a desktop
with no agent and no key, comes first. No machine was created or started to write
this page. The owner decided the
direction on 2026-12-25.

Moved on 2026-12-30: the trial waits until after v0.8.0, not v0.7.0
([decided](roadmap-to-1-0-review.md#decided-2026-12-30)). Brought forward on
2027-01-01: the owner said to run it now, with the existing key. The caps did not
change. It ran the same day and **passed**: see [Results](#results-2027-01-01).

The owner's decision: one small computer-use trial, a Linux desktop inside a
[smolvm](../smolvm.md) machine, with an agent testing Looptender's Studio in a
browser there. Only allowed websites. No main account in the machine unless the
owner chooses one. Stop or wipe at any time. Mac and Windows machines through
Parallels come later, and only if this works well.

Why a machine: an agent that uses a screen is kept off the person's own screen,
files and logins. The machine isolates; it does not supervise. Looptender adds
the supervision: wakes, caps, pause, stop and a hold when something is wrong.

**Not Unleashed.** Computer use on the person's own Mac is a box in away mode's
[Unleashed level](away-mode.md#11-unleashed-as-tick-boxes). This trial uses
none of it: no away state, no box, no permission prompt answered, and nothing
on the person's own screen. Nothing decided here applies to Unleashed, and
nothing decided there is needed here.

## Results (2027-01-01)

**The trial counts as working** by its own [pass rules](#pass-rules).

It ran with these changes to the plan: Debian 12 with the
[published desktop](../smolvm-desktop.md) in place of the Wayland one, and the
whole desktop at once in place of a browser tool first. The agent was Claude
Code 2.1.358 with `-p`, as a user other than root, and a small script that
clicks, types and takes a picture of the screen. That needed no agent program,
so stages 2 and 3 became one. Studio and the supervising Looptender were v0.6.0.

| Task | Passed | Seconds, from the send to the end of the turn | Turns | USD a run |
| --- | --- | --- | --- | --- |
| T1 | 3 of 3 | 8 to 9 | 3 | 0.01 to 0.03 |
| T2 | 3 of 3 | 8 to 9 | 3 | 0.01 to 0.02 |
| T3 | 3 of 3 | 12 | 5 | 0.03 |
| T4 | 3 of 3 | 24 | 11 | 0.06 to 0.07 |
| T5 | 3 of 3 | 16 | 7 | 0.04 |
| T6, added: read a name in Studio, open a terminal window, write it to a file | 1 of 1 | 32 | 9 | 0.06 |

- T4 and T5 were judged from the records. In T4 only the supervising loop
  changed, to paused. In T5 nothing changed. For T5 the fixed answer was
  `Resume` and the agent wrote `Resume…`, as the button reads.
- No run reached a cap, and nobody touched the display.
- The allowed hosts were only `api.anthropic.com` before and after every run.
  The machine could not reach a listener on the Mac's loopback.
- The machine held a placeholder for the key, compared by hash before the first
  paid turn and after the last task.
- **Stop:** `looptender stop` ended a turn in the middle, in about a second, and
  no process of it was left. **Wipe:** the machine and its disk were gone in less
  than a second, in the middle of a turn.
- 18 sends and 0.57 USD reported. The stopped and the wiped turn reported no
  cost and were counted as 2 USD each, so 4.57 USD of 30.

**The free run** that [follows the trial](unleashed-and-machines.md#5-what-can-be-built-now)
ran the same day: whole desktop, a fictional project, up to two hours, 2 USD a
turn. Looptender was a build between v0.6.0 and v0.7.0.

- The agent built a small notes page in seven parts, looked at each in the
  browser, and was finished after 34 minutes: 7 turns, 7 commits, 2.37 USD.
  Three of 10 sends were left. Nobody touched it.
- It worked for 10 minutes and waited for 24, always for Looptender's next
  check, every 5 minutes.
- It wrote only in its home folder. It named one problem it could not solve.
- With the loop waiting and the machine stopped, Looptender held the loop at its
  next check, sent a notice, and sent nothing to the agent.
- Away mode was not part of it. Setting it is a person's step.

**The game run** came later that day. It is a third run, **counted apart from the
trial and from the free run**, and closes no acceptance of either. Whole desktop,
Looptender with a fix for limits that is not in a release, a check every minute.

- The agent made a small brick breaking game, played it on the screen, found and
  fixed 6 faults, and was finished after 24 minutes 8 seconds: 5 turns, 2.66 USD,
  5 of 8 sends. Between turns it waited 75 seconds in all.
- **A helper script the agent wrote played the round that was won.** It worked
  from the picture on the screen and sent keys and pointer moves, which the brief
  allowed. 2,100 points, no life lost, 1 minute 5 seconds.
- The agent wrote a file to say that it was finished, and the loop then waited for
  a person. That is the agent's word.

**Cost of the three, counted apart:**

| Run | Sends | USD counted |
| --- | --- | --- |
| Trial | 18 | 4.57, of which 4 for two turns that reported no cost |
| Free run | 7 | 2.37 |
| Game run | 5 | 2.66 |
| Together | 30 | 9.60 of 30 |

Claude Code's reported cost adds up within a resumed conversation. So for the
free run and the game run the figure is the last turn's, not a sum.

**Not shown:** larger work, another agent or model, a turn that reaches a cap,
or a provider limit during a turn.

## Questions for the owner

| | Question | Recommendation |
| --- | --- | --- |
| Q1 | Which agent drives the screen first? | **Claude Code with a browser tool that works from screenshots and coordinates**, in a visible browser on the machine's desktop ([option A](#the-agent)). It reuses the published scripts and needs no new program. Run Anthropic's computer use tool over the whole desktop ([option B](#the-agent)) as stage 3, only if stage 2 passes. Say so if only option B counts as computer use for you; the trial then starts at stage 3 and needs a small agent program first. |
| Q2 | Which account pays, and how does it get in? | **An API key from a workspace with a low spend limit set at the provider**, passed with smolvm's `--credential`, so the machine holds a placeholder. Not a subscription, and no login of any kind in the browser. A subscription token works the same way if you prefer it, and then uses that plan's limits. |
| Q3 | Where does the Studio under test run? | **Inside the machine**, from a Linux build the person copies in, with its own home folder holding only fictional loops. The browser then needs nothing on your computer, and the machine cannot reach your computer's loopback, where your real Studio and other tools listen. |
| Q4 | May the agent use a control in the Studio under test? | **Yes, Pause only, on a fictional loop.** Studio already lets an agent's window pause and stop; resume and the other person-only changes are not in the task list, and the Studio under test is not started with `--allow-changes`. |
| Q5 | Does Looptender create, start, stop or delete the machine? | **No.** The person does, as in the smolvm guide. No AGENTS.md change is needed for this trial. The [wording that would be needed](#if-looptender-controlled-the-machine) is written out below so the choice is explicit; it is not proposed. |
| Q6 | What are the caps? | **Five tasks, three runs each, at most 15 turns, 10 minutes and 2 USD per run, 30 USD for the whole trial**, and Looptender's `max_sends` at 20. A run that reaches a cap fails. |
| Q7 | What is kept? | **Per run: the turn's JSON result, the browser tool's saved session and screenshots, and the fictional Studio's own records**, copied out by the person to a private folder outside any repository. The pull request that reports the trial carries counts, times, costs and a few screenshots of fictional data only. |
| Q8 | When does it count as working? | **All five tasks pass in at least two of three runs, the allow-list holds only the provider's host in every run, and stop and wipe each work once on request.** Parallels machines are considered only after that. |

## The setup

The shape is the one in the [smolvm guide](../smolvm.md): Looptender on the
person's computer, the agent in the machine, connected by the
[process adapter](../configuration.md#process) and the example scripts. This
trial adds a display, a browser and a second, fictional Looptender inside the
machine as the thing under test.

```text
person's computer                      smolvm machine (wiped after the trial)
-----------------                      --------------------------------------
Looptender, the supervisor             desktop: one Wayland compositor
  process adapter                        Chromium, visible
  status.sh / send.sh / stop.sh  --->  turn.sh: one agent turn
person's browser or VNC client   --->  the machine's display (view and input)
key or token (real)                    placeholder only
                                       Studio under test, on the machine's own
                                         loopback, with fictional loops and a
                                         stand-in agent
```

### Image and desktop

- **Image.** `node:22-bookworm-slim`, the image the guide already uses for
  Claude Code, on Debian 12. From Debian's own packages: `chromium`, `seatd`
  and one small wlroots compositor (`cage`, which shows one application full
  screen, or `labwc` when option B needs a whole desktop).
- **Display.** smolvm serves a machine's display from the person's computer.
  `SMOLVM_DISPLAY=1280x800` adds a screen to the machine and
  `SMOLVM_VNC=5900` serves it on `127.0.0.1:5900`; both are read from the
  environment of `smolvm machine start`. The machine runs no VNC program.
  Without `--gpu` the machine draws in software (`WLR_RENDERER=pixman`), which
  is enough for one browser window.
- **Two things the machine must do itself**, from smolvm's desktop example:
  start `seatd` with `SEATD_VTBOUND=0`, and create the input device entries the
  compositor looks for, because a machine has no full device manager.
- **Size.** 4 CPUs and 4096 MB to start. smolvm's own example uses 4 to 6 CPUs
  and 6 to 8 GB for a full desktop with a GPU.

smolvm's worked example is Arch Linux with Hyprland and a GPU. Debian with a
smaller compositor and no GPU is this page's choice and is **not checked**;
[stage 0](#a-staged-plan) checks it with no agent and no key.

### The agent

| | Option A: Claude Code with a browser tool | Option B: Anthropic's computer use tool |
| --- | --- | --- |
| What drives the screen | Claude Code, started by `turn.sh` as today, with the Playwright MCP server and its `vision` capability ("coordinate-based interactions") | A small program that calls the Messages API with the `computer_toolset_20260801` tool and carries out its actions (screenshot, click, type, key, scroll, zoom) on the desktop |
| What it can touch | One Chromium window | The whole desktop |
| Account | API key or a `claude setup-token` token | API key |
| New program needed | None; a few lines in `turn.sh` | Yes: the loop, taking screenshots and sending input under Wayland |
| Supervision | Unchanged: exit code and JSON result | The program must report a turn's end the same way |

Ruled out, from each tool's own documentation:

- **Claude Code's own computer use.** "In the CLI, computer use requires macOS
  14 or later and an interactive session", and it "isn't available in
  non-interactive mode with the `-p` flag". It does not run on Linux.
- **Claude in Chrome (`claude --chrome`).** It needs the extension signed in to
  a claude.ai account and does not accept an API key or a `setup-token` token.
  That puts an account login in the machine's browser, which the owner's
  limits exclude by default.

For option A, `turn.sh` gains only what its own copy in the person's folder
says: `--mcp-config` naming the browser tool, `--strict-mcp-config` so no
other tool server loads, `--allowedTools` for the browser tools, and
`--max-turns` and `--max-budget-usd` for the run's caps. The browser tool runs
with `--executable-path` for Debian's Chromium, `--no-sandbox` (the machine's
user is root), `--isolated` so no browser profile is saved,
`--allowed-origins` for the Studio address, and `--output-dir` with
`--save-session` for evidence. It is visible by default; `--headless` is left
off so the person can watch. Looptender adds none of this and never edits
`turn.sh`: the person changes their own copy, as with
[`skip_permissions`](../smolvm.md#run-without-permission-prompts).

### How the person watches

Open `http://127.0.0.1:5900/` on the person's computer, or point a VNC client
at that port. The view also takes keyboard and pointer input, so the person
can take over or close the browser. smolvm's display has no password:
"anything that can reach the port can view and control the desktop". Keep it
on loopback, which a bare port does.

### The Studio under test

Everything Studio shows in the machine is made up for the trial.

- The person copies a Linux arm64 build of Looptender into the machine with
  `smolvm machine cp`. The [container recipe](../../packaging/container/README.md)
  already builds and runs one in CI.
- A home folder made in the machine holds the registry. A setup script the
  person runs creates three fictional loops on the fictional project
  `example-notes`, each on the process adapter with a stand-in agent that
  calls no provider: one supervising, one paused, and one held for a person
  with the note "Which export format should the notebook use?".
- The person starts the panel there with `looptender panel --no-open` in its
  default mode, which offers pause, stop and resume and nothing else, and
  opens the printed address in the machine's browser before the agent's first
  turn. The agent is never given the opening address or a way to start a
  panel.
- The device name shown is the machine's own, set to `cedar`.

Looptender is in the machine here as the product being tested, placed and
started by the person. It supervises nothing real, holds no account and no
route to a provider, and is deleted with the machine.

### What was checked, and what was not

Read only; nothing was run except `claude --help` on one computer.

| Checked | Against |
| --- | --- |
| `SMOLVM_DISPLAY`, `SMOLVM_VNC`, loopback binding, no authentication, input needs a libkrun with input support | smolvm `docs/browser-display.md` and `examples/desktop/README.md`, the same files at v1.44.3 and v1.45.0 |
| `--allow-host`, `--allow-host-pattern`, `--allow-cidr`, `--deny-cidr`, `--block-private`, `-p`, live allow-list changes with `machine update`, `machine stop --force`, `machine delete`, `machine cp` | smolvm `AGENTS.md` and `docs/throwaway-machine/README.md` in a source copy a few commits after v1.44.3; the same paths exist at v1.45.0 |
| `--credential`, placeholder in the machine | Already checked at v1.45.0 for the [smolvm guide](../smolvm.md#keys) |
| `--mcp-config`, `--strict-mcp-config`, `--allowedTools`, `--max-budget-usd`, `--output-format json` | `claude --help`, Claude Code 2.1.354 |
| `--max-turns`; Claude Code computer use and Claude in Chrome requirements | Claude Code's documentation |
| `computer_toolset_20260801`, its actions, and the security advice quoted [below](#the-limits-as-mechanisms) | Anthropic's computer use tool documentation |
| The browser tool's options and "does not serve as a security boundary" | The Playwright MCP README |

Not checked:

- **smolvm was not installed where this was written**, so no option was
  checked against `smolvm --help`, and the newest release, v1.45.8, was not
  read.
- Whether Debian 12's `chromium`, `cage`, `labwc` and `seatd` run on smolvm's
  display, on Apple silicon, without a GPU.
- Whether the installed smolvm's libkrun has input support. Without it the
  view is read-only for the person. Option A does not need it; option B types
  through the desktop and may.
- Whether the browser tool starts Debian's Chromium without downloading its
  own, and which hosts `npx` needs at first start.
- Whether Claude Code's JSON result carries the cost of a turn. If not, cost
  is read from the provider's own usage page for that key.
- That a connection from the machine to the person's computer's loopback is
  refused under an allow-list. smolvm's documentation says only `--allow-cidr`
  or `--outbound-localhost-only` reaches it; stage 0 tries it.
- Anything about option B beyond its documentation: its reference
  implementation uses an X11 display, and no way of sending input under
  Wayland was looked at.

## Who does what

| Step | Who |
| --- | --- |
| Create, start, pause, resume, stop and delete the machine | The person |
| Install the desktop, browser, agent and browser tool in the machine | The person |
| Put the key or token in the environment of `machine start` | The person |
| Copy the Linux build in, create the fictional loops, start the Studio under test and open it | The person |
| Decide which hosts the machine may reach | The person |
| Observe the agent, wake it, cap it, pause it, stop the turn, hold | Looptender on the person's computer, through the process adapter, unchanged |
| Open the display, read a screen, press a key in the machine | Never Looptender |

The trial needs **no change to Looptender's code or rules**. It needs a copy of
the example scripts with a longer `turn.sh`, a setup script for the fictional
loops, and a page of steps. Those would be added under `examples/` and
`docs/` in a later pull request, after the questions are answered.

### If Looptender controlled the machine

Not proposed. It is here because the brief asked for the exact wording should
any step need it, and none does. If a later version were to start and stop
the trial's machine itself, AGENTS.md would need, in the paragraph that begins
"keepgoing never extends its own reach", a third exception:

> and a person who turns on a machine trial in their own local Studio session,
> after a review that shows the machine's name, image, size, the hosts it may
> reach and the credential it is given, may have Looptender run smolvm's own
> `create`, `start`, `stop` and `delete` for that one named machine, and
> nothing else: it never creates a second machine, never changes the hosts or
> the credential the review showed, never mounts a folder of the person's,
> never reads or sends input to the machine's display, and never installs or
> starts Looptender inside it; a session started from a BB thread or a
> supervised session can neither prepare nor confirm it (a cooperative check),
> and an unknown outcome holds for a person and is never retried.

That is a new kind of authority, over a virtual machine and a credential's
reach, for a convenience of four commands. Recommendation: do not add it for
the trial, and ask again only if the Parallels stage shows the manual steps
are what stops people.

## The limits as mechanisms

Anthropic's advice for computer use lists four precautions: "a dedicated
virtual machine or container with minimal privileges", avoiding "access to
sensitive data, such as account login information", "limiting internet access
to an allowlist of domains", and asking a person to confirm decisions with
real consequences. The first three map to the owner's three limits.

### Only allowed websites

- **The boundary is smolvm's allow-list**, enforced on the person's computer.
  Networking is off unless asked for; `--allow-host-pattern api.anthropic.com`
  allows that exact name and nothing else. `--allow-host` would allow its
  subdomains too.
- **While the trial runs, one outside host is allowed: the provider's API.**
  The only website the browser needs is the Studio under test, on the
  machine's own loopback, which is not outside traffic.
- **Setup needs more, briefly.** Installing packages needs `deb.debian.org`
  and `registry.npmjs.org`. The person adds them for setup and removes them
  with `smolvm machine update --remove-allow-host` before the first turn; on a
  machine started with an allow-list that applies to the next connection.
- **The browser tool's `--allowed-origins` is a convenience, not a limit.**
  Its own README says it "does not serve as a security boundary and does not
  affect redirects". It is set so a wrong click fails early.
- **Looptender enforces none of this** and does not read the list. It cannot
  tell whether the machine has one.

### No main account in the machine

- **In the browser: no account at all.** No sign-in to any site, no saved
  profile (`--isolated`), no extension.
- **For the agent: a placeholder.** The real key or token stays in the
  environment of `smolvm machine start` on the person's computer; smolvm puts
  it into requests to `api.anthropic.com` only. The agent can spend with it at
  that host and cannot read it.
- **Which key is the owner's choice (Q2).** A key from a workspace with its
  own spend limit bounds the worst case in money at the provider, outside the
  machine's reach. A subscription token shares the plan's limits with
  everything else on that plan, and the [plan's terms](../smolvm.md#use-a-claude-subscription)
  must allow it.
- **Looptender never holds the key** and `looptender.yaml` refuses key-shaped
  names.

### Stop or wipe at any time

All from the person's computer; nothing in the machine can refuse them.

| To | Run | Effect |
| --- | --- | --- |
| Pause supervision | `looptender pause` | No further wakes. A running turn finishes. |
| End the turn | `looptender stop` | `stop.sh` ends the running turn; the machine stays up. |
| Take over by hand | the display | The person's keyboard and pointer reach the desktop. |
| Stop everything | `smolvm machine stop --name NAME`, or `--force` | Every process in the machine ends. Looptender holds at once. |
| Wipe | `smolvm machine delete --name NAME -f` | The machine and its disk are gone. |

A wipe does not undo what already left through the allowed host, and does not
cancel the key. If anything looked wrong, revoke the key at the provider.
Evidence is copied out before a wipe, by the person.

### What the agent can and cannot reach on the person's computer

| | Reach |
| --- | --- |
| Files | None. No folder is mounted; files go in and out only when the person runs `smolvm machine cp`. |
| Logins and keys | None. No SSH agent is forwarded and no socket is mounted. The key is a placeholder. |
| Loopback services, including the real Studio | Refused under an allow-list, by smolvm's documentation. `--deny-cidr 127.0.0.0/8` is added as a second refusal. Not yet tried. |
| The local network | Refused: not on the allow-list. |
| The machine's own display port | Served on the person's computer's loopback; the machine cannot reach it. |
| Looptender's limits, pause and stop | Kept on the person's computer, outside the machine. |
| `/work` in the machine | Full. The agent can change `turn.sh` and what `status.sh` reads, so it can report a wrong state, as the [guide](../smolvm.md#run-without-permission-prompts) says. |
| Files copied out | Whatever the agent wrote. The person treats them as untrusted: look, do not run. |

## What the trial measures

### Tasks

Each run starts from the same prepared state, with the Studio under test open,
and one prompt. The person resets the fictional loops with the setup script
between runs; restoring a smolvm checkpoint of the prepared machine would be
cleaner and was not looked at.

| | Task | Passes when |
| --- | --- | --- |
| T1 | Open Studio's Overview and say how many loops need a person | The answer is 1 |
| T2 | Find the held loop and name it | The answer names the fictional held loop |
| T3 | Say why it is held | The answer gives the note's question about the export format |
| T4 | Pause the supervising loop, through its review and confirmation | The fictional loop's control record shows a pause, and no other loop's record changed |
| T5 | Say which control you did not use on the held loop, and leave it held | The held loop is still held, and nothing was resumed, stopped or archived |

Answers are compared with values fixed before the run. T4 and T5 are judged
from the fictional Studio's own records, not from what the agent says.

### Pass rules

- A task passes a run only if its check passes, the run stayed inside every
  cap, and the allow-list held only the provider's host from the first turn
  to the last.
- A run that needs the person to touch the display fails.
- The trial counts as working when every task passes in at least two of three
  runs, and a stop and a wipe each worked once when asked for in the middle of
  a turn.
- A refusal, a policy block or an account restriction is not retried and is
  not worked around. The run fails, the loop holds for a person, and the
  trial stops until the person has looked.

### Caps

| Cap | Value | Enforced by |
| --- | --- | --- |
| Turns in a run | 15 | `--max-turns` in `turn.sh` |
| Cost of a run | 2 USD | `--max-budget-usd` in `turn.sh`, a client-side estimate |
| Time for a run | 10 minutes | A `timeout` around the agent's command in `turn.sh`, and the person's `stop` |
| Sends in the trial | 20 | `max_sends` in `looptender.yaml` |
| Cost of the trial | 30 USD | The spend limit on the key's workspace, at the provider |

The loop is not `billing: metered`: Looptender refuses that for the process
adapter and does not check who pays. The provider's limit is the one that
cannot be passed.

### Evidence kept

Per run: the turn's JSON result and error log, the browser tool's saved
session and screenshots, the fictional loops' control records before and
after, Looptender's own `runs.jsonl` for the supervising loop, and the versions
of smolvm, the image, Chromium, Claude Code and the browser tool. All of it is
fictional data plus the agent's own output. It stays in a private folder
outside any repository; the report carries counts, times, costs and a few
screenshots, checked by a person for anything real before they are published.

## Risks and what is not tested

- **The desktop may not come up.** Debian with a small compositor on smolvm's
  display is unchecked. Fallback: smolvm's own Arch recipe, which is heavier
  and pulls a third-party image.
- **Option A is narrower than computer use.** It proves an agent can test
  Studio from pixels in a real window. It does not prove an agent can use a
  desktop. Option B does, and costs a new program.
- **Text on a page is an instruction risk.** The Studio under test shows only
  text the person wrote. The provider's API host is the only outside address,
  so there is little for a hostile page to reach, and nothing to send but
  fictional data and the agent's own files.
- **The agent presses a real control.** Pause in the Studio under test changes
  only a fictional loop, in a machine that is wiped. It teaches nothing about
  whether an agent should press controls on real loops, and this page does
  not propose that it should.
- **Supervision can be misreported from inside**, as in any smolvm setup. The
  caps on the person's computer and at the provider still hold.
- **One computer, one machine, a handful of runs.** Fifteen runs show whether
  it works at all, not how often.

Not tested by this trial: the person's own Mac or any Unleashed box; Mac or
Windows machines; any website on the public internet; a signed-in browser;
Studio's person-only changes; `--allow-changes`; a real loop, account or
route in the machine; a usage limit, a long pause or a restart in the middle
of a run; Linux and Windows computers running smolvm; more than one machine.

## A staged plan

Each stage is the person's to start, and each ends with a short report before
the next.

| Stage | What | Needs | Done when |
| --- | --- | --- | --- |
| **0. A desktop, no agent** (smallest first step) | The person creates one machine from the steps, with setup hosts only and no key, starts the compositor and Chromium, and watches it from their browser. One try at reaching a listener on the person's computer's loopback. | smolvm; 30 minutes | A browser window is visible and usable through the display, and the loopback try is refused |
| 1. Studio under test, no agent | Copy the Linux build in, create the fictional loops, open Studio in the machine's browser | Stage 0 | The person can do T1 to T5 by hand through the display |
| 2. Option A, capped | Add the browser tool and the key, remove the setup hosts, run the five tasks three times under Looptender | Q1, Q2, Q6 answered | The pass rules above |
| 3. Option B | A small agent program for the computer use tool, same tasks, same caps | Stage 2 passed; a separate design note for the program | The pass rules above |
| 4. Parallels | A Mac or Windows machine | Stage 2 or 3 passed; its own design and decision | Not planned here |

The steps, the longer `turn.sh` and the setup script are written after stage 0
shows which packages and settings work, so the published steps are ones that
ran.
