# Live check: switch accounts at a limit and return

This is the written procedure for the v0.6.0 journey: set up a loop, let it run, survive a usage limit by moving to a second account of the same provider, and come back after the reset. It is the account-switching row of the [live install-to-completion walkthrough](release-verification.md#live-install-to-completion-walkthrough), and one of the [T5 live checks](roadmap.md). **It has not been run live.** Its last result is recorded at the end of this page.

The same steps were rehearsed with stand-in agents (see [Rehearsal](#rehearsal)), and `TestScenarioAccountSwitch` and `TestScenarioAccountSwitchNeverMoves` in the [scenario suite](testing.md#scenario-suite-t2) drive the same journey through the built binary. The live run checks the part those cannot: that a real Claude Code or Codex turn at a real usage limit produces the structured result the loop moves on, and that the second account's real login takes the work.

**Which switching this checks.** This is the loop's own move between routes bound to two catalog accounts: a headless Claude Code or Codex loop, one account directory per route. The [account router](design/router.md) is a different layer: it moves one session's requests to another subscription without the loop seeing a limit, and it has its own procedure, [live check of subscription switching in BB](design/router.md#live-check-of-subscription-switching-in-bb-to-run). Keep the router off for the directories used here, or the loop never sees the limit this procedure waits for.

Run it once for Claude Code and once for Codex. Each run is separate: its own directories, loop and project. Below, `<cli>` is `claude` or `codex` and `<provider>` is `claude-code` or `codex`.

## Person-only steps

These are marked **(person)** below. They belong to the person running the check, never to an agent; `accounts connect` also refuses in an agent's session:

- Signing in to each account.
- Deciding that using two subscriptions this way is within each plan's terms.
- Authorizing the spend.
- Starting the daemon from an ordinary terminal outside BB.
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
| Scheduled probes of the fallback | at most 2 a day | second |
| The handoff's exact probe | 1 | second |
| Switch-back probes after step 10 | usually 1; at most 12 in 24 hours | first |

`loop.limits` bounds the whole run: `max_sends: 40` holds the loop after 40 automatic sends, and a `deadline` three days out holds it after that. Idle spacing, which setup writes, spaces wakes that changed nothing (10, 20, 40, then every 50 minutes). Budget for up to 40 turns of the small task plus about 10 probes per provider. Waiting for the natural limit and for its reset can take hours (a five-hour window) or days (a weekly one).

## Before you start (person, about 15 minutes, no model request)

1. Install the build under test and record it: `looptender version`, the archive's checksum, `sw_vers`, and `claude --version` or `codex --version`.
2. Open an ordinary terminal outside BB. Confirm that no billing variable is set in it: `env | grep -E '^(ANTHROPIC_API_KEY|ANTHROPIC_AUTH_TOKEN|CLAUDE_CODE_USE_[A-Z_]+|CODEX_API_KEY)='` prints nothing. A headless turn inherits this environment, and such a variable can bill a key or another platform instead of the subscription. `doctor` checks the full list in step 6 ([diagnostics](diagnostics.md).
3. **(person)** Decide that using both subscriptions for one loop is within each plan's terms. Looptender gives no opinion on it.
4. Check that the account router is off, or does not point at the directories you are about to create: `looptender router status`.
5. Make a scratch project: `mkdir -p ~/looptender-journey/project && cd ~/looptender-journey/project && git init && git commit --allow-empty -m "chore: start the journey project"`.

## Steps

**1. (person) Connect the two accounts.** Each gets a new private directory and the provider's own sign-in, which you finish in the browser:

```sh
looptender accounts connect --provider <provider> --label journey-a --cli "$(command -v <cli>)" --workdir ~/looptender-journey/project
looptender accounts connect --provider <provider> --label journey-b
```

Use the subscription expected to reach its limit first for `journey-a`. If `<provider>` already has an entry in the catalog, the first command needs no `--cli` or `--workdir`.

- **Pass:** `looptender accounts list` shows both labels, signed in, and does not report them as the same login.
- **Fail:** either sign-in fails or both are the same login. Stop; nothing else has run.

**2. Check them.**

```sh
looptender accounts check --id <journey-a id>
looptender accounts check --id <journey-b id>
looptender accounts list
```

Pass: both read as logged in.

**3. Create the loop on the first account.**

```sh
looptender init --non-interactive --name journey --agent <cli> --account <journey-a id> \
  --project ~/looptender-journey/project --directory ~/looptender-journey/loop \
  --task "Append one short line to journal.md describing the time, commit it, and stop. Do nothing else."
```

Then add the bounds under `loop:` in `~/looptender-journey/loop/looptender.yaml`:

```yaml
  limits: {max_sends: 40, deadline: <RFC 3339 time three days from now>}
```

Leave `switch_back` out: it is off by default, and step 9 checks that default.

**4. Add the second account as the fallback and turn handoff on.**

```sh
looptender fallbacks add -c ~/looptender-journey/loop/looptender.yaml --non-interactive \
  --agent <cli> --account <journey-b id> --enable-handoff
```

Pass: the preview shows `<cli>-journey-b` at position 1 with quota group `journey-b`, and "Handoff: turned ON by this change, for: rate_limit".

**5. Confirm the fallback with one real request** (spends 1 on journey-b):

```sh
looptender fallbacks check --id <cli>-journey-b --exact -c ~/looptender-journey/loop/looptender.yaml
```

Pass: `HEALTHY yes`, `RESULT ok`, and "handoffs allowed".

**6. Validate and diagnose.**

```sh
looptender validate -c ~/looptender-journey/loop/looptender.yaml
looptender doctor -c ~/looptender-journey/loop/looptender.yaml
```

- **Pass:** `validate` prints `bounds: deadline, max_sends`, and each route's account line is "assigned by you; the entry's provider and directory match this route". `doctor` shows no error, and no `agent.*.environment.*` billing warning.
- **Fail:** any billing warning. Remove the variable from the terminal and run `doctor` again before step 7.

**7. (person) Start the daemon from the ordinary terminal.**

```sh
looptender start --background -c ~/looptender-journey/loop/looptender.yaml
```

Note the printed PID. Within one check interval (5 minutes), look at:

```sh
looptender status -c ~/looptender-journey/loop/looptender.yaml
looptender timeline -c ~/looptender-journey/loop/looptender.yaml --limit 10
```

- **Pass:** `status` shows `target: primary` and `account: quota group journey-a`. The latest check's action is `wake`, and `journal.md` gains a commit.
- **Pass, second turn:** the next wake resumes the same session. `status` shows the same saved session, and `journal.md` gains a second line.

**8. (person) Wait for journey-a's natural limit.** Use the account as you normally would. The loop's own turns count towards the limit too. Do not run extra work to reach it.

When the limit arrives, the next check after the turn that met it should hand off. Look at:

```sh
looptender timeline -c ~/looptender-journey/loop/looptender.yaml --kind handoff,switch_back
looptender status -c ~/looptender-journey/loop/looptender.yaml
```

Pass, all of these:

- `timeline` has one event with `error rate_limit`, `provider HTTP 429`, `action handoff` and `outcome succeeded`.
- `status` shows `target: <cli>-journey-b` and `account: quota group journey-b`.
- The check probed journey-b first: the `probe` row is `exact`, `ok`.
- The next turn on journey-b starts a new session with the handoff brief, and `journal.md` keeps gaining lines.
- journey-a is neither woken nor probed while it is limited.

If the provider reported a reset within 30 minutes (`errors.wait_if_reset_within`), the loop waits for it instead. That is also a pass: it records `limit_wait`. Let a later, longer limit show the move.

Fail, and record the output above:

- **The limit was not recognised:** the limited turn is recorded as `error unknown`. The loop then re-prompts journey-a three times and holds for a person, which is the safe behaviour for an unrecognised error, but the journey failed at classification.
- **A move on anything other than a limit:** a refusal (`refused`), a restriction (`restricted`, HTTP 403) or an unknown error moved the loop.
- **A hold the limit should not cause:** the loop holds although journey-b was healthy.
- **A second handoff, or any new conversation** other than journey-b's session.

**9. After journey-a's reset, check that switch-back is off by default.** The provider's limit message gives the reset time. After it, let at least two checks run.

- **Pass:** `status` still shows journey-b. `timeline --kind handoff,switch_back` has no `switch_back` event, and journey-a is not probed.
- **Fail:** any return to journey-a without `switch_back` configured.

**10. (person) Turn switch-back on.** Add under `loop:`:

```yaml
  switch_back: {enabled: true}
```

Then run `looptender validate -c ~/looptender-journey/loop/looptender.yaml`. A running daemon reloads the configuration at its next check.

- **Pass:** at the first check after a journey-b turn ends, `timeline --kind handoff,switch_back` shows `action switch_back` with an `exact` probe of `primary` that is `ok`. `status` shows `target: primary` and `account: quota group journey-a`. The next turn resumes journey-a's own earlier session, and the work continues there.
- **Fail:** a switch-back while a journey-b turn was running, or a return to journey-a while its probe failed. Also a fail: no return within two checks after a journey-b turn ends, when the reset is more than an hour past and journey-a's probe passes. (`min_after` is one hour, and `min_on_route` is 30 minutes.)

You can also return by hand at any point with `looptender retarget primary -c <config>`. That is not the automatic return this step checks.

**11. Finish.** Record the evidence below, then:

```sh
looptender stop -c ~/looptender-journey/loop/looptender.yaml
looptender daemon-shutdown -c ~/looptender-journey/loop/looptender.yaml
looptender runs -c ~/looptender-journey/loop/looptender.yaml
```

- **Pass:**
  - `runs` shows `0 unconfirmed` sends, and its latest attempts read `adapter_returned`.
  - `timeline --kind handoff,switch_back` shows exactly two events: the handoff and the switch-back.
  - The step 11 check records `stop requested; session not running`.
  - After `daemon-shutdown`, `status` says no supervisor answers.

Keep the account entries if you will run the journey again. Otherwise remove them with `looptender accounts disconnect`. Remove only what this run created.

## How to stop at any point

- `looptender pause -c <config>`: the next check sends nothing and probes nothing. `resume` continues.
- `looptender stop -c <config>`: the next check stops a running turn and sends nothing after. The daemon keeps running.
- Studio, if you have it open, shows the same controls. It was not checked for this journey; use `status` as the record.
- `looptender daemon-shutdown -c <config>`: ends the daemon. Ending it does not stop a turn already running; use `stop` first.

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

On 2026-12-14 the steps were rehearsed for Claude Code and Codex with stand-in agents, in a private scratch home, on a development build:

- `accounts add --selection explicit_directory` stood in for step 1's `accounts connect`, which needs a real sign-in.
- `enable` and `tick --now` stood in for step 7's daemon, so hours passed in seconds and no background process was started.
- The stand-in answered journey-a with a structured limit, then stopped doing so for the reset.

Every step's pass condition was met. The handoff came at the first check after the limited turn, after an exact probe of journey-b; with switch-back off, the loop stayed on journey-b after the reset; the first check after step 10 returned to journey-a's own session. Each provider ran 5 turns on journey-a and 5 on journey-b. journey-b had 2 model probes (step 5 and the handoff) and journey-a had 1 (the switch-back).

Not rehearsed:

- a real sign-in, a real limit, or a real reset time;
- the daemon (`start --background`, `daemon-shutdown`);
- `doctor`'s login-status rows, which stand-ins cannot answer;
- Studio.

## Results

| Date | Provider | Build | Result |
| --- | --- | --- | --- |
| none yet | | | Not run live. |
