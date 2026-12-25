# Live check: cut and restore the network (EV3)

This is the written procedure for the v0.6.0 network check: cut the network under a supervised loop and its lanes, restore it, and show from the loop's own records that nothing was spent and work went on. **No leg's result is recorded yet.** The first run in a virtual machine, on 2026-12-25, corrected the times for the legs with lanes ([why](#how-long-a-leg-with-lanes-takes)). The steps were rehearsed with stand-in agents (see [Rehearsal](#rehearsal)).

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
| Failed turn, lanes left alone | 2 | about 5 |
| Pause | 2 | 3 |
| Stop | 2 | 3 |

That is about 20 short turns for each provider, 40 for both. The turns wait in `sleep` for most of their time. In the legs with lanes, BB also starts the parent thread again during the cut ([why](#how-long-a-leg-with-lanes-takes)). Those turns are not in the table: they cannot reach the provider while the network is cut. `loop.limits.max_sends: 20` holds each loop if it sends more; it does not limit what BB sends. No cut is longer than 60 minutes, so no check during it is an hour past the first one that found the outage, which is when Looptender would make its [own request to the provider](operations.md#network-outages).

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

## Set up a loop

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

**The work.** For an idle leg, ask the thread to answer with one word each time it is woken. For the others, ask it to start two child threads, and ask all three to run `sleep 20` sixty times, one command at a time, saying the count after each. Each step makes a new request, so the cut reaches every turn within about half a minute. The turn fails only after the agent's own tries, a few minutes later.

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

The first run cut for 20 minutes and gave up after ten, which is too short for a thread with lanes. On 2026-12-25, with Claude Code 2.1.354 and BB's defaults, this happened:

1. All three turns failed about 3 minutes 20 seconds into the cut, after Claude Code's ten tries.
2. BB sent the parent thread a "child-failed" message for each lane. That started the parent again while the network was still cut.
3. The parent went through another round of tries, which took about four and a half minutes, and then a second round. That one was still running ten minutes into the cut, when the leg was ended.

BB's own provider retry was not the cause: it declined all three turns as "not-retryable". BB's messages are not sends by the loop, and the loop does not count them.

| Part of the leg | Expect |
| --- | --- |
| The thread and both lanes start working | up to 7 minutes |
| All three turns show an error at the same time | 15 to 20 minutes into the cut, and no more than 40 |
| Two more checks, then the restore | about 5 minutes |
| The first check that acts, and two more | about 7 minutes |
| **One leg** | **about 35 minutes, at most about an hour** |

These times are estimates for a two-minute check interval. No leg with lanes has yet been seen to reach the point where all three turns stay in error, and another version of BB or the agent may take longer. The 60 minutes are only the limit: end the cut with `sudo networkcut stop` when the table says so. Do not cut for longer than 60 minutes ([why](#what-it-spends)).

### Failed turn, with lanes

Run it once with lanes retried and once without.

| Step | Do | The record must show |
| --- | --- | --- |
| 1 | With the thread and both lanes working, `snap before` and `sudo networkcut cut --minutes 60` | control `enabled` |
| 2 | Wait until BB shows all three in error at the same time. The parent thread shows as working again after its first failure | `none`, as `active` or while the provider retries |
| 3 | Wait for two more checks, then `snap during` | at least two checks waited for the network; no send or re-prompt counted; no hold |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | Wait for the first check that acts and two more, while the turns still work, then `snap after` | one `reprompt` and nothing after it. Lanes retried: three sends, one for each failed turn. Lanes left alone: two sends, the turn's retry and one notice about the lanes |

If a turn still shows as working 40 minutes into the cut, treat it as hung instead of failed. End the cut and record the leg as "hung, not judged". [A turn that hung through an outage](operations.md#a-turn-that-hung-through-an-outage) has rules of its own, which this leg does not check.

### Pause and stop

Run the failed-turn steps 1 to 3, with the same 60 minute cut and 40 minute limit, and one difference: when all three turns are in error and a check has waited for the network, run `looptender pause` (or `looptender stop`) with `-c ~/cut/loop/looptender.yaml`, then wait one check before `snap during`.

| Step | Do | The record must show |
| --- | --- | --- |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | Wait for at least two checks, then `snap after` | no send, although the network is back and three turns are in error; the pause or stop still holds |

The outage still shows after a pause or stop, because a held check does not test the network. **(person)** `looptender resume` ends the pause if you want to see work go on; it is not part of the judged run.

## Judge and keep the evidence

```sh
networkcut judge --leg failed-turn --lanes 2 --retry-lanes --snapshots ~/cut/snapshots.jsonl \
  --runs ~/cut/loop/state/runs.jsonl --report ~/cut/report.json
```

`--leg` is `idle`, `failed-turn`, `pause` or `stop`. Leave `--retry-lanes` out when lanes are left alone, and both lane options out for the idle leg. It prints one `pass` or `FAIL` line for each expectation. It exits 0 when all pass, 1 when one fails, and 2 when the evidence is incomplete, for example a snapshot taken after the cut had ended.

**No transcript is read or kept.** `snapshot` and `judge` read `looptender status --json`, `runs.jsonl` and the cut's log, and keep only times, counts, true or false, and words from fixed lists. A value they do not know becomes `other`. Loop names, thread IDs, reasons, errors and message text are left out, so `report.json` is the one file to copy out of the machine. Do not copy the loop's folder, BB's data or a provider's folder.

Keep the report privately with the versions from the setup, and note anything the report cannot show. Then add one dated line per leg to the [results](#results).

Stop the whole run at once for a sign-in prompt, a 401 or 403, a warning from a provider, a send during a cut, or anything you did not expect.

## Afterwards

`looptender stop` and `looptender daemon-shutdown` for each loop, `sudo networkcut status` to see that no cut is active, sign out of BB and the provider **(person)**, and delete the machine once the reports are copied out.

## Rehearsal

- **Every leg, simulated clock.** `go test ./internal/scenario -run NetworkCutRehearsal` drives all the legs through the built binary with stand-in agents, a private home and a connectivity target on loopback that stops answering for 25 minutes. The same judge reads the records. With the connectivity check turned off, the judge fails the run. A stand-in turn fails once, one minute into the cut, and stays failed: the stand-ins do not make the agent's tries or send BB's "child-failed" messages, so this says nothing about how long a real leg takes.
- **The idle leg's control.** On 2026-12-23 the same test ran against a build of `main` without #1472. The idle leg failed, with one wake sent and the reply used up during the cut. The other legs passed.
- **The real daemon, real time.** On 2026-12-23 the failed-turn leg with one lane retried, the pause leg and the stop leg ran on macOS under `looptender daemon` with a 10-second interval, a stand-in `bb` and a loopback target shut down for about 28 seconds. `networkcut snapshot` and `judge` read the real files, and all three passed. That outage is far shorter than a real leg with lanes.
- **The cut itself** is tested against a stand-in packet filter and launchd: every refusal, the order of restore job and cut, a failure at each step, the time limit, the stop, and a restore that has to be repeated. On a Mac that is not a virtual machine, `allow`, `cut` and `stop` were run and refused. macOS accepted the rules in a parse-only run.

**Not rehearsed:** the real packet filter or launchd job, any virtual machine, `sudo`, BB itself, a real agent or provider, a typed `looptender reply` (the test stores the reply directly), BB starting the parent thread again when a lane fails, and how a real turn fails when its connection is refused.

## Results

| Date | Provider | Leg | Build | Result |
| --- | --- | --- | --- | --- |
| none yet | | | | No result recorded. |
