# Let the agent use the whole computer

An agent can do more when it may use a whole computer: install programs, open windows, click and type. There are two ways to give it that, and both are your choice. Looptender works without either.

- **In a virtual machine.** The agent has a computer of its own. What it breaks is the machine.
- **On your own desktop.** The agent has yours. What it can reach is what you can reach.

Looptender changes no permission in either case. You turn this on in your agent's own settings, and you turn it off there.

## The two ways side by side

| | In a virtual machine | On your own desktop |
| --- | --- | --- |
| Screen | The machine's own, or none | Yours, with every window that is open |
| Files | What you put in the machine, and any folder you share with it | Everything your user account can open |
| Sign-ins | Only those you make in the machine | Your browser's signed-in sites, your command-line tools, an unlocked password manager |
| Network | What you let the machine reach | Everything your computer reaches, your local network included |
| Looptender's limits, pause and stop | Out of the agent's reach when Looptender runs outside the machine. Within its reach when both are inside | Within its reach |
| Undo | Delete the machine | Often none: a sent message, a push or a deleted file can be final |
| What stays the same | Work already sent out, money spent with the key, and every account you signed in to there | The same |

If you are not sure, use a machine. Choose your own desktop for work that needs something only it has, such as an app you cannot run elsewhere, and stay near it.

## In a virtual machine

Any virtual machine will do if it has these:

1. **Linux with systemd user services**, set to start with the machine ([lingering](services.md#boot-time-start-detection-and-system-unit-template)). That brings Looptender back by itself after a restart.
2. **Looptender**, for the machine's processor ([release archive](install.md#release-archive)).
3. **The agent and your project**, with a sign-in or key that you may use there. Prefer a key with a spending cap.
4. **Network** to the agent's provider, and to what the project needs. If you limit it, point Looptender's [connectivity check](configuration.md#network) at an address the machine can reach, or it waits and sends nothing.
5. **A display, only if the agent should see a screen.** A virtual one is enough. Programs started by the user's services need its `DISPLAY` value.

**What stays out of the agent's reach:** your files, your screen and your sign-ins, as long as you do not share them with the machine. The switch that stops or deletes the machine, and the list of hosts it may reach, stay with you too. Each shared folder, allowed host and key widens what the agent can reach.

**Looptender inside or outside?** Inside, everything runs in the machine and comes back with it, but the agent could change Looptender's limits. Outside, those limits hold against the agent.

### The example we have tested

[smolvm](https://github.com/smol-machines/smolvm) on a Mac with Apple silicon:

- [Looptender and the agent in one machine](smolvm-inside.md)
- [A desktop in that machine](smolvm-desktop.md), which you can watch and record
- [Only the agent in the machine](smolvm.md), with Looptender on your computer

On January 1, 2027, the v0.6.0 release ran there with the desktop. A loop moved through three steps at usage limits and back up, also after the machine was stopped and started. Every turn saw the screen, on both providers. The agents in that run were stand-ins.

### A real agent on that desktop

On the same day, Claude Code (Claude Opus 5.6, medium effort) used this desktop, with full permission inside the machine and Looptender on the Mac. It saw the screen as pictures and used the pointer and the keyboard through a small script.

| | What it did | Result |
| --- | --- | --- |
| **Short tasks** | Five tasks in Looptender Studio, with made-up loops: read the overview, find a held loop and why it is held, pause a loop, leave another alone | 15 of 15 runs passed. 8 to 24 seconds each, 0.51 USD together |
| **More than a browser** | Read a name in Studio, open a terminal window, write the name to a file | Passed, one run, 32 seconds |
| **Left alone** | Build a small notes page in seven parts and check each part in the browser | Finished in 34 minutes, 7 turns, 2.37 USD, with nobody touching it. It named one problem it could not solve |
| **Left alone, a game** | Make a small brick breaking game, play it, fix what is wrong, and win a round | Finished in 24 minutes, 5 turns, 2.66 USD. It found and fixed 6 faults. **A helper script it wrote played the round that was won** |

**About the won round.** The ball is too fast for an agent that looks at one picture at a time. So the agent wrote a small script outside the game that looks at the screen and presses keys. The brief allowed this. The script did not read the game's code. It won the round in 1 minute 5 seconds without losing a life. The agent made the game and the player; it did not play that round by hand.


- **Stop:** `looptender stop` in the middle of a turn ended it in about a second. Nothing of the turn kept running.
- **Delete:** deleting the machine in the middle of a turn took less than a second.
- **The machine stops by itself:** at its next check, Looptender held the loop for a person and sent a notice.
- **Network:** only the provider's host was allowed. The machine could not reach the Mac's own services. The browser kept trying other hosts by itself, and was refused.
- **Key:** the machine held only a placeholder, checked before and after.

On the notes page, the agent worked for 10 of the 34 minutes. The rest was waiting: with the agent in a machine, Looptender sees the end of a turn only at its next check, every 5 minutes by default. The game ran with a check every minute, and waited 75 seconds in all. [How to set that](smolvm.md#leave-it-working-alone).

This was one agent, one model and one day, with small tasks. It shows that the setup works, not how well an agent does on larger work.

**Other machines:**

| Machine | What there is |
| --- | --- |
| Parallels, Ubuntu 26.04 on ARM64 | An early version's [tests passed](testing.md#platform-results). No loop or desktop was set up for an agent |
| A macOS virtual machine | Looptender with Claude Code in BB ran through [network cuts](live-network-cut.md#results). No agent used its screen |
| UTM, VMware, VirtualBox, Hyper-V, a rented cloud machine | Untested |

## On your own desktop

You turn it on in your agent's app, and that app decides what the agent may do. Before you do, know what it means:

> The agent can do what you could do at your unlocked computer without typing your password: use sites where you are signed in, send messages, push code, delete files, and press Looptender's own buttons.

A limit, a pause or a stop in Looptender is not a guard against an agent that can use your whole desktop. Looptender does not see or record what it does on the screen. Close what it should not see, and use a separate user account on your computer if you can.

### Which agents offer it

Checked in the providers' own documentation on January 1, 2027. It changes often, so check the link.

| Agent | The whole desktop | Where | How you turn it on |
| --- | --- | --- | --- |
| Claude Code, command line | Yes | macOS 14 or later, in an interactive session only. Not with `-p` | `/mcp`, then `computer-use`, then **Enable**. Each app asks once per session ([documentation](https://code.claude.com/docs/en/computer-use)) |
| Claude desktop app | Yes | macOS and Windows | A switch in the app's settings ([documentation](https://code.claude.com/docs/en/desktop)) |
| Codex | Yes, in the ChatGPT desktop app | macOS and Windows, in supported regions. Its pages on the command line and `codex exec` do not mention it | **Settings > Computer use**. It asks before it uses an app ([documentation](https://learn.chatgpt.com/docs/computer-use)) |
| Antigravity | Not found. It documents a browser | The browser works on macOS, Windows and Linux. From the command line it uses your own Chrome, with its sign-ins | `/browser`, after you allow remote debugging in Chrome ([documentation](https://antigravity.google/docs/browser/)) |
| Grok Build (formerly Cursor) | Not found. It documents a browser pane in its app | The app. Its command-line page does not mention a browser | On by default, and it asks before each action ([documentation](https://docs.grok.com/build/agents-window/agent/tools/browser)) |

On macOS, the system also asks you to allow Accessibility and Screen Recording.

**This is not for loops that run by themselves.** Looptender starts a headless agent without an interactive session. None of these pages offers whole-desktop use there, on any system. Whether it works in a BB thread was not tried. So for now, a provider's own computer use is something you run yourself, beside Looptender.

An agent in a loop can still use a screen through tools it calls, such as a command that takes a screenshot and clicks, or a tool server you install. Your agent's permissions decide whether it may. That is how [the real agent](#a-real-agent-on-that-desktop) used the machine above. On a person's own desktop it was not tried.

## Known limit: moving on at a usage limit in v0.6.0

Looptender moves work to the next model or provider at a usage limit, and back when the limit is over. In v0.6.0 there is a gap that matters for a computer left working alone.

**If a fallback fails one check, v0.6.0 does not use it again until its next scheduled check,** even when it has been working again for a long time. That can take 4 hours, or 12 hours for a list made by guided setup. If no other fallback passed its last check, the loop waits for its own limit to end. `status` then says `handoffs refused`.

**What helps today:**

- **Check more often.** In the loop's `fallbacks.yaml`, for example `probe: {every: 30m, ttl: 6h, daily_cap: 48}`. Each check is one small request to that provider, and counts toward its limit. In the test, checking often made work go on within seconds of the fallback opening again.
- **Check once by hand** when you see `handoffs refused`: `looptender fallbacks check -c CONFIG --id FALLBACK`. If it passes, the loop can use that fallback at its next check. This follows from the code and was not tried.

Neither brings the loop back to its *first* route while every route is at a limit: it waits for the limit of the route it is on. A fix for both is in review and is not in a release.

**Measured on January 1, 2027,** in the machine above, with stand-in agents, default settings and loops of 65 to 74 minutes:

| What happened | v0.6.0 | A build with the fix |
| --- | --- | --- |
| The first route is at a limit | Second route after 17 seconds, back 43 seconds after the limit ended | The same, 18 and 51 seconds |
| Every route is at a limit, and another one opens first | Still stopped at the end, 32 minutes after that route opened | Goes on there after 139 seconds |
| Every route is at a limit, and the first one opens first | Still stopped at the end, 26 minutes after it opened | Goes on there after 84 seconds |
| A new limit, after every route was used up once | Still stopped at the end, with two routes open | Second route after 16 seconds |

**With the fix and default settings, a loop can still do no work for up to about 12 minutes while another route is open.** If its own route opens within [`wait_if_reset_within`](configuration.md#errors), 30 minutes by default, it waits for that one. In two cases that cost 11 and 12 minutes. A lower value waits less and moves more often. Another route's reset is also noticed only at the next check, up to 5 minutes later.

The build with the fix was commit `ac920b22d`. The pull request ([#1754](https://github.com/looptender/looptender/pull/1754)) has changed since: later work was merged into it, and that version was not run in the machine.

## Not tested

- A real agent using a person's own desktop.
- Any agent other than Claude Code on the machine's desktop, or a run longer than 34 minutes there.
- A real usage limit from a provider on that desktop.
- Any machine in the table above marked untested, and Windows or Linux as the host.
- Whether a virtual machine holds against an agent that tries to get out of it.
