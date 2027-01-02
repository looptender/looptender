# Review level

A loop's **review level** says how its review lanes treat Low and nit findings: whether such a finding blocks a merge or is listed in the pull request for follow-up. It is a control for reviews that block on too much. It is not a way to skip review.

| Level | Low findings | Nit findings |
| --- | --- | --- |
| `light` | listed for follow-up | listed for follow-up |
| `standard` (default) | block until fixed or answered with a reason | listed for follow-up |
| `thorough` | block until fixed | block until fixed |

**What no level changes.** At every level:

- the independent review still happens;
- every check must pass on the pull request's current head against its current base;
- every security or privacy finding blocks, whatever its severity;
- every finding above Low blocks.

A level grants no permission, approval or release, and it changes none of the [merge rules](../AGENTS.md#merging) or holds.

## Set it

```sh
looptender review-level show  -c /private/example/release-prep/looptender.yaml
looptender review-level set thorough -c /private/example/release-prep/looptender.yaml
looptender review-level set light    -c /private/example/release-prep/looptender.yaml   # a person's terminal only
looptender review-level clear -c /private/example/release-prep/looptender.yaml          # back to standard
```

The level lives in `review-level.json` in the loop's state directory. A loop with none reviews at `standard`.

**Lowering is a person's.** Any change that makes a Low or nit finding stop blocking (`thorough` to `standard` or `light`, `standard` to `light`, and `clear` from `thorough`) is accepted only from an ordinary terminal outside BB. The command checks its own environment and that of every ancestor process of the same user, as the panel does for a person's session: a BB thread identity or a supervised-loop marker anywhere in that chain refuses it, so an agent that unsets its own variables is still refused while its parent carries them. A process whose details cannot be read counts as an agent's, unless another user's process (login, sshd) started it. The loop's own thread is refused too. A record that cannot be read counts as `thorough` for this rule, so only a person clears it or replaces it with a lower level.

**Raising it, or setting the level it already has,** is also open to whoever may name the loop's [decisions record](decisions-record.md#name-the-record): the loop's owner thread, the loop's own thread when it has no owner, or its own headless session.

**Limits.** This is cooperative caller evidence, not authentication:

- A process outside the agent's ancestry is not seen: one the agent starts through launchd, cron or `at`, a double fork whose parent exits, or `ssh` to the same computer runs without the agent's markers and counts as a person.
- An agent that can write the loop's state directory can edit or delete `review-level.json` directly. looptender cannot tell who changed the file; deleting it returns the loop to `standard`.
- Where the ancestor chain cannot be read (a platform other than macOS and Linux, or a process it may not inspect), lowering is refused.
- Raising needs no person, so an agent can always make review stricter.

## Continuing a loop

A loop set up to continue another (`init --succeeds`, or the panel's **Continue existing**) takes the earlier loop's `standard` or `thorough`, and the setup preview says `Review level: thorough, carried over from loop …`. It does not take `light`: a person lowered that for the earlier loop, so the new loop starts at `standard` and the preview says so; a person sets `light` again if they want it. A record that cannot be read is not carried either, and the preview says that too.

## Where it shows

- **Status.** Once a level is set, `status` has one line, for example `review level: light (set 2030-01-02T03:04:05Z by person)`. `status --json` always carries `reviewLevel` with `level` and whether it is `set`. A loop with no record shows no text line: it is at `standard`.
- **Panel.** A loop at `light` or `thorough` gets a short `review: light` label beside its name; its pane says `Review: <level>` whenever a level is set. The tooltip says what the level means.
- **Wakes.** Each full wake of a loop with a record carries one fixed line, after the prompt's text (and with `prompt_goal`, before the goal context). For `light`:

  ```text
  Review level: light. Review lanes list Low and nit findings in the pull request for follow-up and do not block on them. At every level the independent review, green checks on the current head, and every security or privacy finding and every finding above Low still block. It grants no permission, approval or release.
  ```

  A record that cannot be read sends a line saying so and asking for review at `standard`. The one-line goal form of `prompt_goal_on_change` does not repeat it. **A loop with no record sends exactly the wake it sent before this setting existed**; a test composes the wake before setting, at each level and after clearing, and compares the bytes.

## What looptender does not do

looptender never reads a review, a finding or a comment, never decides a finding's severity, and never merges. The coordinator and its review lanes apply the level; see [coordinating lanes](coordinating-lanes.md#review-level). Severity is the reviewer's call, and a reviewer who is unsure whether a finding touches security or privacy treats it as one that does.
