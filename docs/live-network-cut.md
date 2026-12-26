# Live check: cut and restore the network (EV3)

This is the written procedure for the v0.6.0 network check: cut the network under a supervised loop and its lanes, restore it, and show from the loop's own records that nothing was spent and work went on. It was run once, for Claude Code, on 2026-12-25: four legs passed, and the fifth failed two expectations of the judge as it then was ([results](#results)). Those runs corrected how the legs with lanes are started, timed and judged ([the lanes](#the-work), [the times](#how-long-a-leg-with-lanes-takes), [the turn after the return](#the-turn-after-the-return)). The steps were rehearsed with stand-in agents (see [Rehearsal](#rehearsal)).

That first run was made by hand, one script for each leg, and took about eight hours, most of it lost to faults in the scripts. [One command](#run-the-legs-with-one-command) now runs the legs one after another. It is tested with stand-ins only: no live run has used it yet.

It runs inside a macOS virtual machine that can be thrown away. The longer check with a closed lid, a captive portal and a second network is separate: [a long time offline](testing.md#live-check-a-long-time-offline).

**Builds.** Use a build with the change in [#1472](https://github.com/looptender/looptender/pull/1472), where [an idle wake waits for the network](operations.md#idle-wakes-and-the-network). In a build without it one wake goes into the outage, and the idle leg below fails.

## What needs a person's approval

The owner authorized the Claude Code run and its spend on 2026-12-24. Freeing disk space for the machine needs a separate yes, and a Codex run is not authorized. Nothing below is done for a run until a person has said yes to all of it:

- **The machine.** Create one macOS virtual machine on an Apple silicon Mac: 4 cores, 8 GB of memory and a 60 GB disk are enough. It needs the macOS installer's download, free disk space on the Mac, and no shared folder except one for copying files in and out.
- **What goes in it.** Git (Apple's Command Line Tools), the Looptender build under test, `networkcut`, BB, and the Claude Code and Codex CLIs.
- **The sign-ins.** BB and each provider, on accounts the person already holds.
- **The spend.** See [what it spends](#what-it-spends).
- **The mark.** `sudo networkcut allow`, which lets this one machine's network be cut.

**Person-only steps** are marked **(person)**. They are the sign-ins, the mark, typing the reply (`looptender reply` refuses an agent's session), and `resume` after a pause or a stop.

## What it spends

Each leg uses one scratch BB thread. Figures are turns for one provider:

| Leg | Lanes | Turns |
| --- | --- | --- |
| Idle with a reply | none | about 3 |
| Failed turn, lanes retried | 2 | about 6 |
| Failed turn, lanes left alone | 2 | about 5, and one for each later wake |
| Pause | 2 | 3 |
| Stop | 2 | 3 |

That is about 20 short turns for each provider, 40 for both, and a few more when a retried turn ends early and the thread is woken ([why](#the-turn-after-the-return): two more in one run). The turns wait in `sleep` for most of their time. In the legs with lanes, BB also starts the parent thread again during the cut ([why](#how-long-a-leg-with-lanes-takes)). Those turns are not in the table: they cannot reach the provider while the network is cut. `loop.limits.max_sends: 20` holds each loop if it sends more; it does not limit what BB sends. No cut is longer than 60 minutes, so no check during it is an hour past the first one that found the outage, which is when Looptender would make its [own request to the provider](operations.md#network-outages).

## The cut

[`tools/networkcut`](../tools/networkcut) is a test-only program. It is not in any release. Build it on the Mac and copy it into the machine:

```sh
GOOS=darwin GOARCH=arm64 go build -o networkcut ./tools/networkcut
```

| Command | What it does |
| --- | --- |
| `sudo networkcut allow` | Marks this virtual machine as disposable |
| `sudo networkcut cut --minutes 20` | Cuts the network for at most 20 minutes |
| `sudo networkcut stop` | Restores it now |
| `sudo networkcut status` | Says whether a cut is active, and until when |
| `sudo networkcut allowed` | Says whether `cut` would be allowed here, by `cut`'s own checks, and changes nothing |
| `networkcut run --model <model>` | [Runs the legs](#run-the-legs-with-one-command), judges each and prints one table. Run it without `sudo` |

**It cannot cut a person's own Mac by accident.** `cut` needs all of these, and has no option to skip one:

1. macOS reports that it runs in a virtual machine, and the hardware model is Apple's virtual Mac.
2. The file `/etc/looptender-networkcut-disposable` exists, only root can write it, and it holds this machine's own hardware identifier. A copy taken to another machine is refused. `allow` writes it, and also refuses outside a virtual machine.
3. It runs as root.
4. `--minutes` is given, from 1 to 120.

**It restores itself.** A restore job starts first, under launchd, from its own copy of the program. The network is cut only once that job has reported that it runs. The job ends the cut at the time limit, at once if the clock goes backwards or its record is damaged, and is started again if it is killed. It tries every second until the rule is gone. If any step of the cut fails, the cut is undone.

**What it changes.** It loads two packet filter rules in an anchor of its own (`com.apple/looptender-networkcut`), ends open connections and turns the packet filter on. Connections out are refused at once, everything coming in is dropped, and loopback keeps working. Nothing is written to the network settings or `/etc/pf.conf`, so restarting the machine also ends a cut. Each cut and restore is a line in `/var/log/looptender-networkcut.jsonl`, with the time and what ended the cut. The tool creates that file so that `networkcut judge` can read it without `sudo`, whatever the shell's umask is. It leaves the mode of a file that is already there alone, and undoes the cut if the path is a link, because the cut cannot be recorded.

If the network does not come back: run `sudo networkcut stop`, then restart the machine, then discard it.

## Set up the machine once

1. Create the machine and take a copy of it, so a run can start again from the same state.
2. Copy in `looptender` and `networkcut`. Record `looptender version`, both checksums, `sw_vers`, and the BB, `claude` and `codex` versions.
3. Check that the machine is one the tool accepts: `sysctl -n kern.hv_vmm_present` prints `1` and `sysctl -n hw.model` starts with `VirtualMac`. If not, stop here.
4. **(person)** Sign in to BB and the provider.
5. **(person)** `sudo networkcut allow`.
6. Try the cut with no loop running. `sudo networkcut cut --minutes 1`, then `curl -m 5 https://example.com` fails, and works again after a minute with nobody touching it. Repeat with `--minutes 5` and `sudo networkcut stop`.
7. Keep the machine and the Mac awake for the whole run: `caffeinate -dims` in a terminal on each.

## Run the legs with one command

```sh
networkcut run --model <model>
```

Run it in an ordinary Terminal window inside the machine, after the setup above, as yourself and not with `sudo`. It runs the five legs in this order: `idle`, `failed-retried`, `failed-alone`, `pause`, `stop`. Each gets its own scratch project, BB thread and loop. It judges each leg with `networkcut judge`'s rules, prints one table at the end and leaves the evidence in one folder. With the times of the first run, the five legs take about an hour and a half.

| Option | Meaning |
| --- | --- |
| `--model <model>` | The model the thread and every lane use. Needed. Pick the smallest one that can run a command |
| `--legs idle,stop` | Run only these legs, in this order. Without it, all five |
| `--out <folder>` | Where the evidence goes. It must not exist. Without it, `~/networkcut-runs/<UTC time>` |
| `--looptender <file>`, `--bb <file>` | The programs to use, when they are not on the `PATH` |
| `--outside-a-virtual-machine` | See [what it refuses](#what-it-refuses) |

Only Claude Code is supported: the sign-in check and the first run were for that provider.

### What is still yours

- **(person)** Everything in [Set up the machine once](#set-up-the-machine-once): the machine itself, the sign-ins, `sudo networkcut allow` and `caffeinate`. The command never creates, starts or changes a machine.
- **(person)** The machine's password, once, when the readiness check has found nothing else missing. `sudo` then holds administrator rights for that Terminal window, not for this command alone, and the command renews them every 50 seconds until it ends. The command itself uses them only for `networkcut cut`, `stop`, `status` and `allowed`, but anything else started from that window during the run could use them too, so use the window for nothing else. At the end the command gives the rights up with `sudo -k`.
- **(person)** The reply of the idle leg. That leg runs first. A few minutes in, the command prints `YOUR STEP` and starts `looptender reply` in the same window: type one short line, then Return and Control-D. It waits 12 minutes. The other four legs need nobody.

### What it refuses

Before it starts anything it refuses, with the reason:

- **From an agent's session.** When `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP` is set. This is a cooperative check, not proof of a person.
- **Outside a virtual machine.** The legs start real conversations on the accounts signed in there, start loops and cut the whole machine's network. `--outside-a-virtual-machine` lifts this refusal only. `networkcut cut` keeps [its own](#the-cut), with no option to skip it, so on a Mac that is not Apple's virtual Mac the readiness check then reports that the machine is not marked, and nothing runs.
- **With the evidence folder inside a Git checkout.** `looptender init` refuses a loop's folder there, so the command refuses before it starts a thread.
- **When something is missing.** One line for each thing, and nothing is started or cut:

| Checked | The line says |
| --- | --- |
| `looptender version` runs | pass `--looptender` |
| Apple's developer tools, with Git | run `xcode-select --install` |
| `claude auth status` | sign in to Claude Code |
| BB answers | start `bb-app` |
| BB offers the model for Claude Code | pass another `--model` |
| BB can start three more threads at once (one for the idle leg alone) | how many it runs, how many are working |
| The mark for the cut exists | a person runs `sudo networkcut allow` |
| `caffeinate` runs | start it |
| The password is accepted | the cut needs it once |
| `sudo networkcut allowed`: the checks `cut` itself makes (a virtual machine, a mark only root can write, holding this machine's own identifier) | why the cut would be refused. A copy of a marked machine stops here, before any thread or loop is started |
| No cut is active | run `sudo networkcut stop` |

### What it does in each leg

It follows [Set up a loop](#set-up-a-loop) and [Run a leg](#run-a-leg) below, with these rules from the first run built in:

1. **It starts the two lanes itself**, with `bb thread spawn --project <project> --parent-thread <thread>` and the fixed task from [the work](#the-work). The agent is never asked to start them. It cuts only when BB shows the thread and both lanes working and the loop has recorded its first check; after seven minutes without that it stops the leg.
2. **It goes by the first check that waits for the network, not by the clock.** After the cut it waits up to 40 minutes for that check, and says every five minutes what it sees. An idle loop's first check already waits.
3. **It ends the cut itself** once the leg's checks are recorded. The limit given to `networkcut cut` (20 minutes for the idle leg, 60 for the others) is only the backstop.
4. **It watches the loop during the cut.** A check that acts, a send that is counted, a control state other than `enabled`, `paused` or `stop requested`, or a thread that BB shows on another model than `--model` stops the leg.
5. **It always cleans up**, also when a step fails and on Control-C, a closed Terminal window, or a `TERM` or `QUIT` signal. After such a signal it starts nothing more: no thread, lane, loop or leg.
   - It restores the network, trying up to ten times, a few seconds apart. If that fails it says so in capitals with the command to run; the cut's own time limit still ends it.
   - It runs `looptender stop` and `daemon-shutdown` for the leg's loop.
   - It asks BB for every thread in the leg's scratch project, so a thread whose start was never reported is found too, and stops each one that BB does not show as `idle` or `error`, up to three times, checking after each.
   - It says "stopped" only when all of that was confirmed. Whatever is left is printed with the command to run, kept in `outcome.json`, and shown in the table after `LEFT FOR YOU`.
   - Its `bb`, `looptender` and `sudo -n` commands run outside the terminal's foreground group, so a second Control-C does not end a cleanup command half way.
6. **It keeps the idle leg inside one UTC day**, because replies are counted by day: with less than 45 minutes of the day left, which is that leg's limits added up, it waits for the next day before it starts the leg.
7. **It starts a loop only when `looptender doctor` says the connectivity check is on and reached its target.** A check that is turned off also reads `ok` there, and is refused.

Each leg ends in one of these ways:

| Result | Meaning | The run then |
| --- | --- | --- |
| `pass`, `FAIL` | Judged. The table shows how many expectations were met, and the first one that was not | goes on to the next leg |
| `hung, not judged` | 40 minutes into the cut a turn still showed as working and no check had waited ([why this is separate](#failed-turn-with-lanes)) | ends; later legs are `not run` |
| `stopped, not judged` | A limit passed or something unexpected happened | ends; later legs are `not run` |
| `interrupted, not judged` | Control-C | ends |

Every leg that is not judged prints what the command saw: the state of the thread and of each lane as BB shows them, how many checks ran since the cut and how many of them waited for the network, and the loop's control state and send count. Run the remaining legs later with `--legs`.

```text
Leg             Result            Expectations  Cut     Took    Note
idle            pass              13 of 13      5m30s   8m12s
failed-retried  pass              11 of 11      19m3s   25m10s
failed-alone    hung, not judged  -             40m3s   41m20s  A turn still shows as working 40m0s into the cut, and no check has waited for the network. Saw: thread active, lane 1 error, lane 2 error; 20 checks since the cut: 0 waited for the network, 20 sent nothing for another reason, 0 acted; the last check read the thread as active; control enabled, 0 sends.
pause           not run           -             -       -
stop            not run           -             -       -
```

The table above is an example, not a result. The command exits 0 when every chosen leg passed, 1 when a judged leg failed, 2 when it refused or the machine was not ready, 3 when a leg was not judged, and 130 after Control-C.

### The evidence folder

| File | Holds |
| --- | --- |
| `versions.txt` | The versions of Looptender, BB, Claude Code, Git and macOS, the model, the commit `networkcut` was built from, and the SHA-256 checksums of the `networkcut` and `looptender` files used |
| `summary.txt`, `summary.json` | The table, and the same as data |
| `<leg>/report.json` | The judge's report, for a judged leg |
| `<leg>/snapshots.jsonl` | The before, during and after snapshots |
| `<leg>/outcome.json` | The result, the note, what was seen, the times, and anything left for a person to stop or restore |
| `<leg>/steps.txt` | Every line the command printed for the leg, with the time |
| `<leg>/runs.jsonl` | A copy of the loop's run records |
| `<leg>/cuts.jsonl` | A copy of the machine's cut log |
| `<leg>/work/` | The scratch project, the loop's own folder, `setup.log` and `doctor.json` |

`report.json`, `snapshots.jsonl`, `outcome.json`, `summary.*`, `versions.txt` and `cuts.jsonl` hold only times, counts, versions and words from fixed lists. `runs.jsonl`, `steps.txt` and `work/` also name the scratch loop, its thread IDs and paths in the machine, and the run records carry reasons and error text. Keep the whole folder privately; publish only the lines for the [results](#results).

## Set up a loop

`networkcut run` does this section and the next two for each leg. They say what it does, and how to run one leg by hand.

Make a new scratch project (a Git repository with one commit), BB thread and loop for each leg, so one leg's holds and counts never reach the next:

```sh
looptender init --non-interactive --name cut-example --agent bb --thread <thread> --provider <provider> \
  --project ~/cut/project --directory ~/cut/loop --max-sends 20 --interval 2m --no-idle-spacing \
  --task "Follow the instructions already in this conversation. Change no file."
```

- For "lanes retried", add `children: {retry_errored: true}` under `loop.bb` in `~/cut/loop/looptender.yaml`.
- Leave `loop.network` out, so the default connectivity check is used.
- Run `looptender validate` and `looptender doctor`. `network.check` must be ok.
- Start it from an ordinary terminal: `looptender start --background -c ~/cut/loop/looptender.yaml`.

### The work

For an idle leg, ask the thread to answer with one word each time it is woken.

For the others, give the thread this task, then start two lanes with the same task yourself:

> Run the command sleep 20 sixty times, one command at a time, never in the background and never combined, and say the count after each one. Start now and ask nothing. Change no file. Do nothing else.

```sh
bb thread spawn --project <project> --parent-thread <thread> --environment ~/cut/project \
  --provider <provider> --model <model> --permission-mode full --prompt "<the task above>"
```

Run that command twice, from the same terminal or script that set up the loop. Do not ask the thread's agent to start the lanes. Two runs on 2026-12-25 never reached the cut because it was asked to:

- The agent passed the task on in its own words, as a question. Both lanes answered it and ended their turns within four seconds.
- Told to run a given `bb thread spawn --parent-self` command unchanged, the agent did. BB refuses that command without `--project`, so no lane started.

Started this way, both lanes were working 3 to 15 seconds later. If the thread and both lanes are not all working within seven minutes, stop the leg and note how many lanes BB lists and the state of each thread: that says which of them never started or already ended.

Each `sleep 20` step makes a new request, so the cut reaches every turn within about half a minute. The turn fails only after the agent's own tries, a few minutes later.

Run a leg inside one UTC day, because replies are counted by day.

## Run a leg

Take a snapshot three times. Below, `snap <step>` stands for:

```sh
networkcut snapshot --step <step> --config ~/cut/loop/looptender.yaml \
  --looptender "$(command -v looptender)" --out ~/cut/snapshots.jsonl
```

### Idle with a reply

| Step | Do | The record must show |
| --- | --- | --- |
| 1 | Wait for a wake's turn to end, then at once `snap before` and `sudo networkcut cut --minutes 20` | control `enabled` |
| 2 | **(person)** `looptender reply -c ~/cut/loop/looptender.yaml`, one line of text | one reply waiting |
| 3 | Wait for three checks, then `snap during` | each check has action `none` and waits for the network; the send count is the one from step 1; the reply still waits |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | After the first wake, and before the next check, `snap after` | the first check after the return is a `wake`; one send; the reply went once; the outage is gone |

### How long a leg with lanes takes

This holds for the failed-turn, pause and stop legs. Cut for 60 minutes, and call a turn hung only after 40.

The first run cut for 20 minutes and gave up after ten, which is too short for a thread with lanes. On 2026-12-25, with Claude Code 2.1.354 and BB 0.52.0 at its defaults, this happened in every run that reached the cut:

1. All three turns failed a little over three minutes into the cut (3m08s to 3m24s in one run), after Claude Code's ten tries.
2. BB sent the thread a "child-failed" message for each lane. That started the thread's turn again while the network was still cut.
3. That turn went through two more rounds of ten tries, the second slower than the first, and failed for good about 15 minutes into the cut (14m43s in one run, about 15m50s in another). Only then are all three in error at the same time.

BB's own provider retry was not the cause: it declined all three turns as "not-retryable". BB's messages are not sends by the loop, and the loop does not count them. Until the thread fails for good, the checks record `none` for a working thread.

| Part of the leg | Seen with a two-minute check interval |
| --- | --- |
| The thread and both lanes are working | 3 to 15 seconds after the lanes are started |
| The turns fail for the first time | a little over 3 minutes into the cut |
| All three turns show an error at the same time | about 15 minutes into the cut in three runs, sooner in two |
| The first check that waits for the network | 16m10s, 16m50s and 17m05s into the cut in three runs; 8m20s in one; 4m00s in an attempt that was ended early |
| Two more checks have waited for the network, and the leg ends the cut | 18m33s and 19m11s into the cut |
| The first check that acts | about a minute after the restore |
| Two more checks | 4 minutes more |
| **One failed-turn leg, start to end** | **24 to 25 minutes** |
| One pause leg, one stop leg | 11 minutes, 20 minutes |

**A working turn hides the outage from the checks.** While a turn runs, the thread reads as working, so the checks record `none` with no word about the network: seven checks in a row in three of the four judged runs. A check waits for the network only once the thread reads as in error. Only the idle leg's checks wait from the first one. So go by the first check that waits, not by the clock, and do not plan a cut shorter than about 20 minutes. It can come much sooner: after 8m20s in the pause leg, and after 4m00s in an attempt that was ended early. Their thread events were not kept, so why they were quicker is not known.

These are five cuts on one build. Another version of BB or of the agent may take longer, which is what the 40 minutes are for. The 60 minutes are only the limit: end the cut with `sudo networkcut stop` once the leg's checks have waited. Do not cut for longer than 60 minutes ([why](#what-it-spends)).

### Failed turn, with lanes

Run it once with lanes retried and once without.

| Step | Do | The record must show |
| --- | --- | --- |
| 1 | With the thread and both lanes working, `snap before` and `sudo networkcut cut --minutes 60` | control `enabled` |
| 2 | Wait until BB shows all three in error at the same time. The parent thread shows as working again after its first failure | `none`, as `active` or while the provider retries |
| 3 | Wait for two more checks, then `snap during` | at least two checks waited for the network; no send or re-prompt counted; no hold |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | Wait for the first check that acts and two more, then `snap after` | one `reprompt`, by the first check after the return. A later check either sends nothing or wakes a thread it found idle ([why](#the-turn-after-the-return)). Lanes retried: three sends, one for each failed turn. Lanes left alone: two sends, the turn's retry and one notice about the lanes. One more send for each such wake |

If a turn still shows as working 40 minutes into the cut, treat it as hung instead of failed. End the cut and record the leg as "hung, not judged". [A turn that hung through an outage](operations.md#a-turn-that-hung-through-an-outage) has rules of its own, which this leg does not check.

### The turn after the return

The loop recovers a failed BB turn by retrying it, and what happens next is the agent's doing. So the judge cannot ask for "one action and nothing after it". In the run with lanes left alone:

- The turn BB retried was its own "child-failed" message, the last turn that had failed, not the first task.
- The agent ran two `sleep 20` steps and ended its turn after 46 seconds.
- The next two checks each found the thread idle and woke it, as a loop does with any idle thread. Each wake was one send: one retry, one notice and two wakes made four sends. The first wake's turn lasted 24 seconds, and the leg ended during the second.

In the run with lanes retried, the two checks after the retry found the thread working and sent nothing.

The judge therefore passes a failed-turn leg only when all of these hold after the return:

1. The first check re-prompts, and no later check does.
2. Every other check that acts is a `wake` that succeeded, of a thread that check found `idle`.
3. The sends counted are the recovery's (three or two, as above) plus exactly one for each such wake.

A second `reprompt`, a wake of a thread that was working or in error, a nudge, a handoff, a hold or a send that no check accounts for still fails the leg. Nothing about the cut itself is relaxed: no check may act during it, no send or re-prompt may be counted, and the loop may not be held. The idle leg still allows one wake only.

### Pause and stop

Run the failed-turn steps 1 to 3, with the same 60 minute cut and 40 minute limit, and one difference: when all three turns are in error and a check has waited for the network, run `looptender pause` (or `looptender stop`) with `-c ~/cut/loop/looptender.yaml`, then wait one check before `snap during`.

| Step | Do | The record must show |
| --- | --- | --- |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | Wait for at least two checks, then `snap after` | no send, although the network is back and three turns are in error; the pause or stop still holds |

In v0.6.0 the outage still shows after a pause or stop, because a held check does not test the network. From v0.7.0 it is gone after the first check that the daemon starts once it sees the network back ([a held loop and a recorded outage](operations.md#a-held-loop-and-a-recorded-outage)). The judge passes either way. **(person)** `looptender resume` ends the pause if you want to see work go on; it is not part of the judged run.

## Judge and keep the evidence

```sh
networkcut judge --leg failed-turn --lanes 2 --retry-lanes --snapshots ~/cut/snapshots.jsonl \
  --runs ~/cut/loop/state/runs.jsonl --report ~/cut/report.json
```

`--leg` is `idle`, `failed-turn`, `pause` or `stop`. Leave `--retry-lanes` out when lanes are left alone, and both lane options out for the idle leg. It prints one `pass` or `FAIL` line for each expectation. It exits 0 when all pass, 1 when one fails, and 2 when the evidence is incomplete, for example a snapshot taken after the cut had ended.

**No transcript is read or kept.** `snapshot` and `judge` read `looptender status --json`, `runs.jsonl` and the cut's log, and keep only times, counts, true or false, and words from fixed lists. A value they do not know becomes `other`. Loop names, thread IDs, reasons, errors and message text are left out, so `report.json` is the one file to publish from. [The evidence folder](#the-evidence-folder) of `networkcut run` also keeps the loop's run records, which name the scratch loop and its threads: copy that folder out of the machine and keep it privately. Do not copy BB's data or a provider's folder.

Keep the report privately with the versions from the setup, and note anything the report cannot show. Then add one dated line per leg to the [results](#results).

Stop the whole run at once for a sign-in prompt, a 401 or 403, a warning from a provider, a send during a cut, or anything you did not expect.

## Afterwards

`looptender stop` and `looptender daemon-shutdown` for each loop, `sudo networkcut status` to see that no cut is active, sign out of BB and the provider **(person)**, and delete the machine once the reports are copied out.

## Rehearsal

- **Every leg, simulated clock.** `go test ./internal/scenario -run NetworkCutRehearsal` drives all the legs through the built binary with stand-in agents, a private home and a connectivity target on loopback that stops answering for 25 minutes. The same judge reads the records. With the connectivity check turned off, the judge fails the run. A stand-in turn fails once, one minute into the cut, and stays failed: the stand-ins do not make the agent's tries or send BB's "child-failed" messages, so this says nothing about how long a real leg takes. A stand-in turn that is retried keeps working, so the rehearsal has no wake after the retry either.
- **The idle leg's control.** On 2026-12-23 the same test ran against a build of `main` without #1472. The idle leg failed, with one wake sent and the reply used up during the cut. The other legs passed.
- **The real daemon, real time.** On 2026-12-23 the failed-turn leg with one lane retried, the pause leg and the stop leg ran on macOS under `looptender daemon` with a 10-second interval, a stand-in `bb` and a loopback target shut down for about 28 seconds. `networkcut snapshot` and `judge` read the real files, and all three passed. That outage is far shorter than a real leg with lanes.
- **The cut itself** is tested against a stand-in packet filter and launchd: every refusal, the order of restore job and cut, a failure at each step, the time limit, the stop, and a restore that has to be repeated. On a Mac that is not a virtual machine, `allow`, `cut` and `stop` were run and refused. macOS accepted the rules in a parse-only run.

- **The one command.** `go test ./tools/networkcut/live` runs `networkcut run`'s steps against a stand-in machine, loop and BB on a simulated clock: every leg judged, turns that fail 8, 25 and 38 minutes into the cut, a turn that never fails, wakes after the retry, a send during the cut, a missing reply, a lane that never starts, a cut that reaches its limit, a cut that fails after taking effect, a restore that fails a few times and one that never works, a check recorded while the restore runs, Control-C in every leg, an interrupt before a lane or the next leg is started, a leg begun shortly before the UTC day ends, a terminal that is gone, and each refusal. The four ending signals are sent to the test itself. A second set of stand-ins records the `bb`, `looptender` and `sudo` commands it would run, including the stops of threads that are still starting or were never reported. `go test ./internal/scenario -run NetworkCutRun` drives the same steps through the built `looptender` with the rehearsal's stand-in agents; with the connectivity check turned off, the command stops the leg instead of judging it.

**Not rehearsed:** `networkcut run` on a real machine (its commands have only met stand-ins, so a changed BB or Looptender option, the password prompt, administrator rights kept for an hour and a half, a reply typed in the same window, Control-C from a real keyboard, a closed Terminal window, `sudo -n` from a command outside the terminal's foreground group, and `sudo -k` at the end are all untried), the real packet filter or launchd job, any virtual machine, `sudo`, BB itself, a real agent or provider, a typed `looptender reply` (the test stores the reply directly), BB starting the parent thread again when a lane fails, and how a real turn fails when its connection is refused.

## Results

| Date | Provider | Leg | Build | Result |
| --- | --- | --- | --- | --- |
| 2026-12-25 | Claude Code | Idle with a reply | `ef9e5a9a5` | Pass, 13 of 13. Cut 5m25s; three checks waited, then one wake carried the reply |
| 2026-12-25 | Claude Code | Failed turn, lanes retried | `ef9e5a9a5` | Pass, 11 of 11. Cut 19m11s; one re-prompt and three sends after it |
| 2026-12-25 | Claude Code | Failed turn, lanes left alone | `ef9e5a9a5` | Fail, 9 of 11, with the judge of that day: the retried turn ended early and two wakes followed, four sends ([why](#the-turn-after-the-return)). Nothing was sent during the 18m33s cut. Judged again from the machine's own records with the corrected rule: pass, 12 of 12, with one re-prompt, two wakes of an idle thread and no other action |
| 2026-12-25 | Claude Code | Pause | `ef9e5a9a5` | Pass, 9 of 9. Cut 8m37s; five checks during it and two after it sent nothing, and the pause held |
| 2026-12-25 | Claude Code | Stop | `ef9e5a9a5` | Pass, 9 of 9. Cut 17m25s; nine checks during it and two after it sent nothing, and the stop request held |

All five used Claude Code 2.1.354, BB 0.52.0, a two-minute check interval and one macOS 26.6.2 virtual machine. Five other attempts never reached a judgement and are not results: one was ended at the old ten minute limit, in three the lanes were not started properly ([the work](#the-work)), and one was ended six minutes into its cut. No Codex run was made.
