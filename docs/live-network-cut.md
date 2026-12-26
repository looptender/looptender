# Live check: cut and restore the network (EV3)

This is the written procedure for the v0.6.0 network check: cut the network under a supervised loop and its lanes, restore it, and show from the loop's own records that nothing was spent and work went on. **It has not been run live.** The steps were rehearsed with stand-in agents (see [Rehearsal](#rehearsal)).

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

That is about 20 short turns for each provider, 40 for both. The turns wait in `sleep` for most of their time. `loop.limits.max_sends: 20` holds each loop if it sends more. A cut stays under one hour, so the check never makes its [own request to the provider](operations.md#network-outages).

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

**What it changes.** It loads two packet filter rules in an anchor of its own (`com.apple/looptender-networkcut`), ends open connections and turns the packet filter on. Connections out are refused at once, everything coming in is dropped, and loopback keeps working. Nothing is written to the network settings or `/etc/pf.conf`, so restarting the machine also ends a cut. Each cut and restore is a line in `/var/log/looptender-networkcut.jsonl`.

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

**The work.** For an idle leg, ask the thread to answer with one word each time it is woken. For the others, ask it to start two child threads, and ask all three to run `sleep 20` sixty times, one command at a time, saying the count after each. Each step makes a new request, so the cut fails the turn soon after it starts.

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

### Failed turn, with lanes

Run it once with lanes retried and once without.

| Step | Do | The record must show |
| --- | --- | --- |
| 1 | With the thread and both lanes working, `snap before` and `sudo networkcut cut --minutes 20` | control `enabled` |
| 2 | Wait until BB shows all three in error | `none`, as `active` or while the provider retries |
| 3 | Wait for two more checks, then `snap during` | at least two checks waited for the network; no send or re-prompt counted; no hold |
| 4 | `sudo networkcut stop`, or let the limit end it | the restore, and what ended it |
| 5 | Wait for the first check that acts and two more, while the turns still work, then `snap after` | one `reprompt` and nothing after it. Lanes retried: three sends, one for each failed turn. Lanes left alone: two sends, the turn's retry and one notice about the lanes |

If a turn still shows as working ten minutes into the cut, it hung instead of failing. End the cut and record the leg as "hung, not judged". [A turn that hung through an outage](operations.md#a-turn-that-hung-through-an-outage) has rules of its own, which this leg does not check.

### Pause and stop

Run the failed-turn steps 1 to 3 with one difference: after the first check that waits for the network, run `looptender pause` (or `looptender stop`) with `-c ~/cut/loop/looptender.yaml`, then wait one check before `snap during`.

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

**No transcript is read or kept.** `snapshot` and `judge` read `looptender status --json`, `runs.jsonl` and the cut's log, and keep only times, counts, true or false, and words from fixed lists. A value they do not know becomes `other`. Loop names, thread IDs, reasons, errors and message text are left out, so `report.json` is the one file to copy out of the machine. Do not copy the loop's folder, BB's data or a provider's folder.

Keep the report privately with the versions from the setup, and note anything the report cannot show. Then add one dated line per leg to the [results](#results).

Stop the whole run at once for a sign-in prompt, a 401 or 403, a warning from a provider, a send during a cut, or anything you did not expect.

## Afterwards

`looptender stop` and `looptender daemon-shutdown` for each loop, `sudo networkcut status` to see that no cut is active, sign out of BB and the provider **(person)**, and delete the machine once the reports are copied out.

## Rehearsal

- **Every leg, simulated clock.** `go test ./internal/scenario -run NetworkCutRehearsal` drives all the legs through the built binary with stand-in agents, a private home and a connectivity target on loopback that stops answering for 25 minutes. The same judge reads the records. With the connectivity check turned off, the judge fails the run.
- **The idle leg's control.** On 2026-12-23 the same test ran against a build of `main` without #1472. The idle leg failed, with one wake sent and the reply used up during the cut. The other legs passed.
- **The real daemon, real time.** On 2026-12-23 the failed-turn leg with one lane retried, the pause leg and the stop leg ran on macOS under `looptender daemon` with a 10-second interval, a stand-in `bb` and a loopback target shut down for about 28 seconds. `networkcut snapshot` and `judge` read the real files, and all three passed.
- **The cut itself** is tested against a stand-in packet filter and launchd: every refusal, the order of restore job and cut, a failure at each step, the time limit, the stop, and a restore that has to be repeated. On a Mac that is not a virtual machine, `allow`, `cut` and `stop` were run and refused. macOS accepted the rules in a parse-only run.

**Not rehearsed:** the real packet filter or launchd job, any virtual machine, `sudo`, BB itself, a real agent or provider, a typed `looptender reply` (the test stores the reply directly), and how a real turn fails when its connection is refused.

## Results

| Date | Provider | Leg | Build | Result |
| --- | --- | --- | --- | --- |
| none yet | | | | Not run live. |
