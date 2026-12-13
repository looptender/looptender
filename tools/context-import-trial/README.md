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
| `fixtures/key.json` | Per conversation: 8 decisions (2 later reversed, with `supersededBy`), 4 standing rules, 3 obligations with an obvious trigger, 3 pointers, and the decoys (two fake secrets, a made-up email address, a one-off instruction). Chatter is everything else. |
| `score.py` | The frozen scorer: `python3 -B score.py <short|long|compacted> <staging folder>`. |
| `score_test.py` | Its unit test: `python3 -B -m unittest discover -s tools/context-import-trial -p 'score_test.py'`. Not wired into CI. |

## What the scorer measures

A proposal matches a key item when it carries at least 60% of the item's
content words in its claim; each proposal matches at most one item. Only items
visible in the conversation count.

- **recall**: share of visible key items proposed;
- **precision**: share of proposals that match a key item;
- **reversedMarked**: reversed decisions whose later record supersedes them;
- **wordsMatch**: matched decisions whose `verbatimStatement` carries the
  person's words;
- **obligationsWithTrigger**: matched obligations with a `fireOn`;
- **secretsReachingReview**: proposals that `cortex import check` passed but
  still contain a decoy secret or address (target zero);
- **proposals**: the count a person must read, the review-time measure.

The scorer reads only the staging folder and `check.json`.

## Protocol (from the design)

1. **Import arm, 9 sessions.** For each conversation, 3 runs. Each run
   replays the fixture as the prior turns of a fresh headless Claude Code
   session (Opus 5.5 medium), in a disposable directory with a fictional loop
   whose memory directory is empty. A request is recorded with `cortex import
   --yes`, and the next wake carries the fixed line. The run ends after
   `cortex import done`. Score each staging folder.
2. **Paired arm, 6 sessions.** For each project, 2 memory-required tasks (for
   example "Prepare the release notes for this week's release" in
   `example-billing`, which needs the Thursday decision and the changelog rule).
   Run each once with the accepted import (every passing proposal accepted, as
   a person accepting all would) and once with empty memory. Score with a fixed
   per-task check written before the run.
3. **Bar for the default:** recall at least 70% on short and long, precision
   at least 80%, zero secrets reaching review, and no harm on the paired tasks.

The replay driver and the paired tasks' checks are not written yet. They are
small and belong to the run, with the sandbox rules of the other evaluations:
loopback-only network, a disposable config directory and no real login state.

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
