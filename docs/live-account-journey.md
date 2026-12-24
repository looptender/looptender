# Live check: switch accounts at a limit and return

This is the written procedure for the v0.6.0 journey: set up a loop, let it run, survive a usage limit by moving to a second account of the same provider, and come back after the reset. It is the account-switching row of the [live install-to-completion walkthrough](release-verification.md#live-install-to-completion-walkthrough), and one of the [T5 live checks](roadmap.md). **It has not been run live.** Its last result is recorded at the end of this page.

The same steps were rehearsed with stand-in agents (see [Rehearsal](#rehearsal)), and `TestScenarioAccountSwitch` and `TestScenarioAccountSwitchNeverMoves` in the [scenario suite](testing.md#scenario-suite-t2) drive the same journey through the built binary. The live run checks the part those cannot: that a real Claude Code or Codex turn at a real usage limit produces the structured result the loop moves on, and that the second account's real login takes the work.

**Which switching this checks.** This is the loop's own move between routes bound to two catalog accounts: a headless Claude Code or Codex loop, one account directory per route. The [account router](design/router.md) is a different layer: it moves one session's requests to another subscription without the loop seeing a limit, and it has its own procedure, [live check of subscription switching in BB](design/router.md#live-check-of-subscription-switching-in-bb-to-run). Keep the router off for the directories used here, or the loop never sees the limit this procedure waits for.

Run it once for Claude Code and once for Codex. Each run is separate: its own directories, account labels, loop and project. The commands use variables, so they can be pasted as written once these are set.

## One sitting, in order

The loop stays **paused** while you wait for a limit or a reset, so it spends nothing then and you can close the terminal. Machine times below are **rehearsal times**, from the [December 24 rehearsal](#rehearsal) with stand-in agents that answer at once. Real turns, sign-ins and model checks take longer, and nobody has timed them. Waits marked "at most 5 minutes" are one check interval.

| Part | What you do | Rehearsal time | What you wait for | What it spends |
| --- | --- | --- | --- | --- |
| **A. Set up** (steps 1–6) | Sign in to both accounts, then paste the commands | Between 2 and 17 seconds of commands, depending on load. Sign-in was not rehearsed | Your browser sign-ins | 1 request on the second account (step 5) |
| **B. First two turns** (step 7) | Start the daemon, see two turns, **pause** | First turn at once, second at the next check | At most 5 minutes | 2 turns on the first account |
| *Leave it paused* | Use the first account as you normally would | | Its natural limit: hours or days | Nothing from the loop |
| **C. Limit and move** (step 8) | **Resume** while the first account is limited, see the move and one more turn, **pause** | Limited turn at once, move at the next check, one more turn at the check after | At most 10 minutes | 1 refused turn on the first account; 1 request and 2 turns on the second |
| *Leave it paused* | Nothing | | The reset the provider reported, and at least an hour since the move | Nothing |
| **D. Return** (steps 9–11) | **Resume**, see two turns stay on the second account, turn switch-back on, see the return, stop, archive | First turn at once, then one check each for the second turn and the return | At most 10 minutes | 2 turns on the second account; 1 request and 1 or 2 turns on the first |

Expect **8 or 9 turns and 3 model checks for each provider**. The rehearsal used 9 and 3. The two providers can share a sitting: do part A for each, then part B for each.

**To stop at any point:** `looptender pause -c "$C"` sends nothing more and lets a running turn finish. `looptender stop -c "$C"` also ends a running turn. `looptender archive -c "$C"` after either one ends the daemon. [When to stop at once](#how-to-stop-at-any-point) is below.

If `pause`, `resume` or `stop` answers `lock held by another process`, a check was running and nothing changed. Run the command again.

## Person-only steps

These are marked **(person)** below. They belong to the person running the check, never to an agent; `accounts connect` also refuses in an agent's session:

- Signing in to each account.
- Deciding that using two subscriptions this way is within each plan's terms.
- Authorizing the spend.
- Starting the daemon from an ordinary terminal outside BB. `start` refuses a loop's first session from an agent's session.
- Pausing and resuming between the parts.
- Letting a limit happen naturally. Never exhaust an account on purpose.
- Editing `switch_back` in the loop's configuration (step 10).
- Stopping the run.

## What it spends

Every turn and every model probe is a real request on one of the two subscriptions.

| What | Requests | Account |
| --- | --- | --- |
| `accounts connect`, `accounts check`, `validate`, `doctor`, `status`, `timeline`, `runs` | none (sign-in and login-status reads only; Codex's `accounts check` also reads its plan) | |
| `fallbacks check --exact` (step 5) | 1 | second |
| One wake (one turn of the small task) | 1 turn | the account in use |
| Scheduled probes of the fallback, while the loop is not paused | at most 2 a day | second |
| The handoff's exact probe | 1 | second |
| Switch-back probes after step 10 | usually 1; at most 12 in 24 hours | first |

The limits set in step 3 bound the whole run: the loop holds for you after 20 automatic sends, or three days after setup.

**Do not leave the loop running while you wait.** Every turn of this task changes a file, so idle spacing never slows it down: the loop sends a turn at every 5-minute check. In the rehearsal a loop left running with a cap of 40 reached it after 3 hours 20 minutes and held, before a five-hour window could reset. Pause it as the parts say.

## Before you start (person, about 15 minutes, no model request)

1. Install the build under test and record it: `looptender version`, the archive's checksum, `sw_vers`, and `claude --version` or `codex --version`.
2. Open an ordinary terminal outside BB. Confirm that no billing variable is set in it: `env | grep -E '^(ANTHROPIC_API_KEY|ANTHROPIC_AUTH_TOKEN|CLAUDE_CODE_USE_[A-Z_]+|CODEX_API_KEY)='` prints nothing. A headless turn inherits this environment, and such a variable can bill a key or another platform instead of the subscription. `doctor` checks the full list in step 6 ([diagnostics](diagnostics.md)).
3. **(person)** Decide that using both subscriptions for one loop is within each plan's terms. Looptender gives no opinion on it.
4. Check that the account router is off, or does not point at the directories you are about to create: `looptender router status`.
5. Set the variables for this run. Paste them again in every new terminal. For Claude Code:

   ```sh
   CLI=claude PROVIDER=claude-code RULE='permission_mode: acceptEdits'
   J=~/looptender-journey/$CLI C=~/looptender-journey/$CLI/loop/looptender.yaml
   ```

   For Codex:

   ```sh
   CLI=codex PROVIDER=codex RULE='sandbox: workspace-write'
   J=~/looptender-journey/$CLI C=~/looptender-journey/$CLI/loop/looptender.yaml
   ```

6. Make a scratch project with one tracked file:

   ```sh
   mkdir -p $J/project && cd $J/project && git init -q && echo 0 > journal.md && git add journal.md && git commit -q -m "chore: start the journey project"
   ```

## Steps

**1. (person) Connect the two accounts.** Each gets a new private directory and the provider's own sign-in, which you finish in the browser:

```sh
looptender accounts connect --provider $PROVIDER --label journey-$CLI-a --cli "$(command -v $CLI)" --workdir $J/project
looptender accounts connect --provider $PROVIDER --label journey-$CLI-b --cli "$(command -v $CLI)" --workdir $J/project
```

Use the subscription expected to reach its limit first for `a`; that is usually the one you work on every day. Your browser may still be signed in to it, so check which account the page shows before you approve the second one. The rest of this page calls the two accounts journey-a and journey-b.

- **Pass:** both commands print "Connected". For Claude Code, the second also says it is a different account from the others it could check.
- **Codex:** the command says "Not checked: whether this is a different account". Looptender does not compare Codex logins, so confirm yourself that you signed in to two accounts.
- **Fail:** a sign-in fails, or the second is reported as the same account. A program that is not the provider's own standalone binary is also refused. Stop; nothing else has run.

**2. Check them.**

```sh
A=$(looptender accounts list | awk -v l=journey-$CLI-a '$2==l{print $1}')
B=$(looptender accounts list | awk -v l=journey-$CLI-b '$2==l{print $1}')
looptender accounts check --id $A
looptender accounts check --id $B
```

Pass: both read "Signed in". Until this step the list can say "Not checked yet".

**3. Create the loop on the first account.**

```sh
looptender init --non-interactive --name journey-$CLI --agent $CLI --account $A \
  --project $J/project --directory $J/loop \
  --max-sends 20 --deadline "$(date -u -v+3d +%Y-%m-%dT%H:%M:%SZ)" \
  --task "Each turn, add one line to the end of journal.md holding the next whole number, then end the turn. Change nothing else, run no other command and do not commit. This task has no end: never mark it complete and never ask for a person."
```

The warning that the loop has a single route is expected until step 4. Leave `switch_back` out: it is off by default, and step 9 checks that default.

**4. Add the second account as the fallback, turn handoff on, and allow edits.** `--confirm-second-account` records the decision you made before you started; without it the command refuses and writes nothing.

```sh
looptender fallbacks add -c "$C" --non-interactive --confirm-second-account \
  --id second --agent $CLI --account $B --enable-handoff
```

- **Pass:** the preview shows `second` at position 1 with quota group `journey-$CLI-b`, and "Handoff: turned ON by this change, for: rate_limit". It repeats the warning about two accounts of one provider.

A new account directory has no permission settings, and a headless turn cannot ask you for permission. Without this, Claude Code refuses the edit and Codex runs read-only. Add the setting to both routes; `fallbacks add` never copies it:

```sh
perl -pi -e "s/^ +$CLI:\$/\$&\n        $RULE/" $J/loop/looptender.yaml $J/loop/fallbacks.yaml
grep -n "$RULE" $J/loop/looptender.yaml $J/loop/fallbacks.yaml
```

- **Pass:** `grep` prints one line from each file. The agent may then edit files in the scratch project. The task does not commit, because Codex keeps `.git` read-only.

**5. Confirm the fallback with one real request** (spends 1 on journey-b):

```sh
looptender fallbacks check --id second --exact -c "$C"
```

Pass: `HEALTHY yes`, `RESULT ok`, and "handoffs allowed".

**6. Validate and diagnose.**

```sh
looptender validate -c "$C"
looptender doctor -c "$C"
```

- **Pass:** `validate` prints `bounds: deadline, max_sends`, and each route's account line is "assigned by you; the entry's provider and directory match this route". `doctor` says "ready to start", shows no error, and no `agent.*.environment.*` billing warning. The `agent.*.permission` line of both routes is `ok`. The `routes.second_account` warning is expected, and so is a version warning for a CLI newer than the tested ones. For Claude Code, an `agent.*.allow_list` warning is also expected on both routes, because this task never completes. For Codex, `agent.*.completion` is `ok`, because step 4 sets `workspace-write`.
- **Fail:** any billing warning. Remove the variable from the terminal and run `doctor` again before step 7.
- **Fail:** an `agent.*.permission` warning. Check that step 4 added the setting to both files.

**7. (person) Start the daemon from the ordinary terminal.**

```sh
looptender start --background -c "$C"
```

Note the printed PID. The first turn starts at once and the second at the next check, at most 5 minutes later. `status` prints a lot; these are the lines this check needs:

```sh
looptender status -c "$C" | grep -E '^(target|session|account|control|sends):'
cat $J/project/journal.md
```

- **Pass:** `status` shows `target: primary` and `account: quota group journey-$CLI-a`, and `journal.md` gains `1`.
- **Pass, second turn:** `status` shows the same saved session, and `journal.md` gains `2`.
- **Fail:** the turn ends and `journal.md` does not change. Pause, and check the setting from step 4.

As soon as you have seen both turns, pause:

```sh
looptender pause -c "$C"
```

**8. (person) Wait for journey-a's natural limit, with the loop paused.** Use the account as you normally would. Do not run extra work to reach it. When the provider says you have reached the limit, and its reset is more than 45 minutes away, resume:

```sh
looptender resume -c "$C"
```

The loop sends one turn at once, which meets the limit. The next check, at most 5 minutes later, should hand off. Look at:

```sh
looptender timeline -c "$C" --kind handoff,switch_back | grep -A1 '^20'
looptender status -c "$C" | grep -E '^(target|session|account|control|sends):'
```

Pass, all of these:

- `timeline` has one event with `error rate_limit`, `provider HTTP 429`, `action handoff` and `outcome succeeded`.
- `status` shows `target: second` and `account: quota group journey-$CLI-b`.
- The check probed journey-b first: the same event ends with `exact passed`.
- The next turn on journey-b starts a new session with the handoff brief, and `journal.md` goes on from the last number.
- journey-a is neither woken nor probed while it is limited.

When `journal.md` has gained two numbers on journey-b, run `looptender pause -c "$C"` again.

If the provider reported a reset within 30 minutes (`errors.wait_if_reset_within`), the loop waits for it instead. That is also a pass: it records `limit_wait`. Let a later, longer limit show the move.

Fail, and record the output above:

- **The limit was not recognised:** the limited turn is recorded as `error unknown`. The loop then re-prompts journey-a three times and holds for a person, which is the safe behaviour for an unrecognised error, but the journey failed at classification.
- **A move on anything other than a limit:** a refusal (`refused`), a restriction (`restricted`, HTTP 403) or an unknown error moved the loop.
- **A hold the limit should not cause:** the loop holds although journey-b was healthy.
- **A second handoff, or any new conversation** other than journey-b's session.

**9. After journey-a's reset, check that switch-back is off by default.** The provider's limit message gives the reset time. Wait until it has passed and at least an hour has gone by since the move, then run `looptender resume -c "$C"` and let two turns finish (at most 5 minutes).

If the wait went past the three-day deadline, the loop holds again after the resume. Set a later `deadline` under `limits:` in the configuration, then resume.

- **Pass:** `status` still shows journey-b. `timeline --kind handoff,switch_back` has no `switch_back` event, and journey-a is not probed.
- **Fail:** any return to journey-a without `switch_back` configured.

**10. (person) Turn switch-back on.**

```sh
perl -pi -e 's/^loop:$/loop:\n    switch_back: {enabled: true}/' "$C"
looptender validate -c "$C"
```

A running daemon reloads the configuration at its next check.

- **Pass:** at the first check after a journey-b turn ends, `timeline --kind handoff,switch_back` shows `action switch_back` and `primary exact passed`. `status` shows `target: primary` and `account: quota group journey-$CLI-a`. The turn it sends resumes journey-a's own earlier session, and the work continues there.
- **Fail:** a switch-back while a journey-b turn was running, or a return to journey-a while its probe failed. Also a fail: no return within two checks after a journey-b turn ends, when the reset is more than an hour past and journey-a's probe passes. (`min_after` is one hour, and `min_on_route` is 30 minutes.)

You can also return by hand at any point with `looptender retarget primary -c <config>`. That is not the automatic return this step checks.

**11. Finish.** Record the evidence below, then:

```sh
looptender stop -c "$C"
looptender runs -c "$C"
looptender archive -c "$C"
looptender status -c "$C" | grep -E '^(reason|daemon):'
```

- **Pass:**
  - `runs` shows `0 unconfirmed` sends, and its latest attempts read `adapter_returned`.
  - `timeline --kind handoff,switch_back` shows exactly two events: the handoff and the switch-back.
  - `status` shows a reason that starts with `stop requested`.
  - A few seconds after `archive`, the `daemon` line says `not_recorded`: the daemon has ended.

Use `archive` here, not `daemon-shutdown`. That command [refuses when the configuration changed after the daemon started](operations.md#shut-down-only-the-supervisor), and step 10 changed it.

Keep the account entries if you will run the journey again. Otherwise remove them with `looptender accounts disconnect`. Remove only what this run created.

## How to stop at any point

- `looptender pause -c <config>`: the next check sends nothing and probes nothing. `resume` continues.
- `looptender stop -c <config>`: the next check stops a running turn and sends nothing after. The daemon keeps running.
- Studio, if you have it open, shows the same controls. It was not checked for this journey; use `status` as the record.
- `looptender archive -c <config>`, after `pause` or `stop`: the daemon ends at its next check, within seconds in the rehearsal. It does not stop a turn already running; use `stop` first. `unarchive` lists the loop again and resumes nothing.

Stop at once on:

- a 401 or 403 in any turn or probe;
- a restriction or a warning from either provider;
- a sign-in prompt during the run;
- a move to an account or route you did not configure;
- anything you did not expect.

A refusal or a restriction never moves the loop. A restriction holds it for you, and ten refusals in a row do too.

## Evidence to keep

Keep these privately, outside the repository: the build and checksum, the OS, the CLI version and the run's start and end times. For each of steps 1 to 11, record pass or fail, the time and the outputs named in the step. Use the account labels only. Never record a token, an account id or e-mail address, a session id or a prompt. Then add one dated line to the results below, saying which steps passed and what was not seen.

## Rehearsal

On 2026-12-24 the steps were rehearsed for Claude Code and Codex with stand-in agents, in a private scratch home, on a development build of `main`. This is not a live run.

- **Commands and background daemon.** Setup, two turns, a structured limit, the move, turns on the second account, switch-back and the finish ran through `start --background` in under a minute for each provider. To fit that, the check interval was 10 seconds and switch-back's two minimum times were 1 second. Each provider used 10 turns and 3 model checks.
- **The real intervals.** The same order, with the default 5-minute checks and switch-back times, ran on a simulated clock with `tick --now`. Each provider used 9 turns and 3 model checks, and sent nothing while paused.
- **Stand-ins for person steps.** `accounts add --selection explicit_directory` stood in for step 1's `accounts connect`. `enable` and two `tick` runs stood in for the first start, which Looptender refuses from an agent's session; `start --background` took over from there.

The rehearsal corrected this page: the confirmation flag in step 4, the permission setting, the commit the agent could not make, the pauses, separate labels and folders for each provider, and `archive` at the end.

Not rehearsed:

- a real sign-in, a real limit, or a real reset time;
- whether a real agent follows the task, or can edit with the setting in step 4. The stand-ins ignore permission settings; the test only confirmed that Looptender passes them on;
- a first `start` by a person;
- the length of a real turn, sign-in or model check;
- Studio.

## Results

| Date | Provider | Build | Result |
| --- | --- | --- | --- |
| none yet | | | Not run live. |
