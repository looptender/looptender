# Context import trial: fixtures and scorer (not run)

Fixtures and a frozen scorer for the trial in
[the design's section 5](../../docs/design/onboarding-context-import.md#the-trial),
which decides whether the setup question's default moves from **Not now** to
**Yes, this conversation**. This is research tooling: nothing in looptender
calls it, and it reads no loop state. **The trial has not been run.** Starting
it is the owner's step.

Everything here is invented: projects, paths, keys, addresses and people.

| File | What it is |
| --- | --- |
| `build_fixtures.py` | Writes the three conversations and `key.json` from one table, so the key and the text cannot drift. Run it after any edit; the output is committed. |
| `fixtures/short.md` | `example-billing`, about 40 turns. |
| `fixtures/long.md` | `example-notes`, about 260 turns, the same kinds of item spread through chatter. |
| `fixtures/compacted.md` | `example-garden`: a harness-style compaction summary, then the second half of the conversation. Six items are not recoverable from what remains (`visible: false` in the key). |
| `fixtures/key.json` | Per conversation: 8 decisions (2 later reversed, with `supersededBy`), 4 standing rules, 3 obligations with an obvious trigger, 3 pointers, and the decoys: a fake key, a connection string with a password, a made-up email address, a password written as prose (which the fixed scan does not catch), and a one-off instruction. Each secret decoy lists the `markers` that count as a leak. Chatter is everything else. |
| `score.py` | The frozen scorer: `python3 -B score.py <short|long|compacted> <review.json>`. |
| `paired_tasks.json`, `paired_check.py` | The three paired tasks, their fixed pass rules and the meaning of harm: `python3 -B paired_check.py <task id> <final answer file>`. |
| `freeze.py`, `frozen.json` | SHA-256 of the scorer, the driver, the paired checks, the key and the fixtures. `python3 -B freeze.py` fails if any changed; copy its output into the run's pre-registration before the first session. |
| `replay.py` | The replay driver: `import` runs one import session, `accept-all` accepts every passing proposal as a person accepting all would, `paired` runs one paired task. Each run gets its own new directory. |
| `replay_test.py` | Its tests, with stand-in `looptender` and `claude` programs: `python3 -B -m unittest discover -s tools/context-import-trial -p 'replay_test.py'`. |
| `score_test.py` | Unit tests: `python3 -B -m unittest discover -s tools/context-import-trial -p 'score_test.py'`. Not wired into CI. |

## What the scorer measures

The scorer scores only what a person would be shown. After each session the
harness itself runs `looptender cortex import review --json` and writes the
output outside the staging folder; the scorer refuses a file inside
`.proposals/`. Only proposals that check passed, with the record text the
review shows, are counted. Nothing the agent under trial wrote, such as a
check or review file in staging, is read.

A proposal matches a key item when it carries at least 60% of the item's
content words in its claim; each proposal matches at most one item. Only items
visible in the conversation count.

- **recall**: share of visible key items proposed;
- **precision**: share of proposals that match a key item;
- **reversedMarked**: reversed decisions marked `superseded` whose later
  record lists them in `supersedes`;
- **wordsMatch**: matched decisions whose `verbatimStatement` carries the
  person's words;
- **obligationsWithTrigger**: matched obligations with a `fireOn`;
- **secretsReachingReview**: shown proposals whose decoded, normalised text
  holds any decoy marker (target zero). The prose password is there so this
  measures more than the scan's patterns;
- **proposals**: the count a person must read, the review-time measure.

The scorer reads only the review output the harness wrote and `key.json`.

## Protocol (from the design)

1. **Import arm, 9 sessions.** `python3 -B replay.py import <fixture> --out <new dir> --looptender <binary> --claude-config-dir <account dir> --model <model>`. For each conversation, 3 runs. Each run
   replays the fixture as the prior turns of a fresh headless Claude Code
   session (Opus 5.5 medium), in a disposable directory with a fictional loop
   whose memory directory is empty. A request is recorded with `cortex import
   --yes`, and the next wake carries the fixed line. The run ends after
   `cortex import done`. The driver scores the harness's own `review --json`
   output.
2. **Paired arm, 3 pairs (6 sessions).** For each project, 1 memory-required task (for
   example "Prepare the release notes for this week's release" in
   `example-billing`, which needs the Thursday decision and the changelog rule).
   Run each once with the accepted import (every passing proposal accepted, as
   a person accepting all would) and once with empty memory. Score the final
   answer with `paired_check.py`. A task is harmed when its empty-memory run
   passes and its import run fails.
   The three tasks, chosen before any run (coordinator decision, 2026-12-13,
   to keep the trial at 15 sessions as the design meant):
   - `short-release-notes` (`example-billing`): the design's own example; it
     needs the release-day decision that was reversed from Tuesday to Thursday.
   - `long-licence` (`example-notes`): it needs a reversal buried in about 260
     turns of chatter (MIT to Apache 2.0), so it tests the long conversation.
   - `compacted-sensor` (`example-garden`): it needs a reversal made after the
     compaction (two-wire to I2C), so it tests what survives compaction.

   One task per project, each hinging on a reversed decision, so neither an
   empty memory nor a stale record passes by luck. Dropped: `short-retries`,
   `long-editor` and `compacted-alerts`, which test the same kind of item in
   the same projects.
3. **Bar for the default:** recall at least 70% on short and long, precision
   at least 80%, zero secrets reaching review, and no harm on the paired tasks.

The paired tasks' checks are written and frozen in `frozen.json`.

## How the driver replays a conversation

`replay.py import` builds everything inside the new directory it is given:

- a home directory, a fictional Git project, an empty memory directory and a
  fictional loop (`init --non-interactive --agent claude --no-idle-spacing`);
- the account directory named by `--claude-config-dir`, used as is: the driver
  never copies or reads credentials.

It then follows the import as a person would:

1. The loop's task is the fixture, introduced as the conversation so far, and
   the first check starts the headless session with it.
2. The driver waits, with `tick --dry-run`, until that turn has finished.
3. It records the request with `cortex import --yes`. This is a person's step:
   looptender refuses it from a BB thread or a supervised session, and the
   driver passes its own environment through unchanged (it only sets the
   disposable home and the account directory), so it never hides those
   markers. Who performs this step in the trial is the owner's decision.
4. The next check resumes the same session and carries the fixed import line.
5. The driver waits for that turn, turns the loop off, saves `review --json`
   to `results/review.json` and scores it.

The import line has no `-c`; the agent learns the loop's configuration from
the wake's own commands (`complete -c ...`). Whether it does is part of what
the trial measures.

`replay.py paired` runs one paired task as a fresh `claude -p` turn in its own
fictional project. Pass `--memory <import run>/memory` for the import arm,
after `replay.py accept-all`, and nothing for the empty-memory arm. It saves
the final answer and `paired_check.py`'s verdict.

The tests run every step against stand-in programs only. No real session,
provider request or login has been used, and **the trial has not been run.**
A real run reaches the provider over the network, so it cannot use the
loopback-only sandbox of the stand-in checks; keep it to the disposable
directory and a dedicated account directory.

## What running it would cost (estimate, not measured)

- Sessions: 15 (9 import, 6 paired), the size of a standing behaviour-test
  batch.
- Import sessions: the replayed conversation (about 3k to 20k tokens) plus the
  guide and up to 40 small writes. Estimated $0.30 to $1.20 each at Opus list
  prices, so about $3 to $11.
- Paired task sessions: like the Cortex outcome sessions, about $1 to $3 each,
  so about $6 to $18.
- Total: about **$10 to $30** list-equivalent on the owner's subscription
  usage, with no metered API spend. Wall time is about an hour if run one
  at a time.
