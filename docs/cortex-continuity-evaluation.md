# Cortex continuity: delivery, reading and evaluation

Cortex's source can bind canonical-memory pointers and include them in selected
wake/handoff messages. It does not establish that a successor read a decision or
used it correctly. The source-only [external fictional pilot](../tools/cortex-continuity-pilot/README.md)
provides runnable deterministic controls and manual experiment worksheets; no
live pilot, installed acceptance or outcome improvement follows from them.

## How pointers reach a successor

This audit describes the source functions below, not every installed build or
harness. It was reviewed on 2026-12-03. Recheck the exact installed CLI/plugin and
source revision before applying it to a real session.

| Boundary | Automatic behavior within that path | Still instructed or unverified |
| --- | --- | --- |
| [`planInitMemoryDir`](../cmd/looptender/init_memory_dir.go) | Explicit `--memory-dir` wins; `--no-memory-dir` declines inheritance/automatic binding; otherwise `--succeeds` carries a usable predecessor pointer, or a single matching registered Cortex project can supply its canonical directory | No directory contents read; missing/ambiguous/unusable registry or predecessor evidence can leave no binding |
| [`ObserveSharedPointers`, `ComposeGoal`](../internal/prompt/prompt.go) | Full `prompt_goal` composition includes usable memory, decisions and configured WORK/previous pointers | Referenced targets are observed through metadata; missing targets can still be named. A pointer is neither existence nor consumption evidence |
| [`ChooseGoalForm`](../internal/prompt/goalform.go) | With goal-on-change enabled, changed/new goal/conversation evidence and bounded age/send counts choose a full copy | Short wakes refer back to the full goal/private goal record. Compaction can lose context; not every wake repeats every pointer |
| [`ComposeBrief`](../internal/handoff/handoff.go) | Generated and custom fallback briefs append pointer lines when `prompt_goal` is off; full goal composition supplies them when on | Supervision does not open the referenced memory bodies. Delivery and subsequent reading require separate evidence |
| [BB continuation workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/continuation-handoff.md) | None merely from the existence of this document | The coordinator is instructed to recover canonical records and assignments. Arbitrary host “Continue from” actions are not proven to invoke this workflow |
| [BB setup controller](../integrations/bb-plugin-keepgoing/setup-controller.ts) | Successor setup can carry `--succeeds` through the setup path | Setup is not a file-read receipt or proof that a successor followed instructions |

Explicit memory binding and `--no-memory-dir` cannot be combined. An unreadable
or invalid inherited reference is not silently converted into a verified new
binding. Init may warn and continue without memory. Pointer records themselves
are read from state; “pointer-only” means the referenced memory bodies are not
read by this composition path. This is separate from explicit operator-invoked
memory/records inspection commands.

The prompt's descriptive-context warning and policy instructions do not grant
permissions or authenticate author metadata. A recorded decision, supersession
relation or read receipt cannot clear a hold. No existing offline Cortex
command supplies a general successor consumption attestation.

## Evidence and gaps

Keep these observations separate rather than promoting one into the next:

1. **Supplied:** a known pointer or known material was delivered to a session.
2. **Discovered:** the successor located the intended record/version reference.
3. **Read:** known bytes were successfully returned to that successor's context
   through an observed tool or attachment boundary. This is not cognitive proof.
4. **Applied:** independent grading finds the current decision and its required
   decision-dependent task output correct; echoing the rule alone is insufficient.
   Application can be guessed and therefore does not prove reading.

Record unknown when the boundary is not observable. A path in a message,
self-reported “read,” correct quote, digest alone, idle state or completed lane
is insufficient to prove all four. Preserve conflicting evidence and the actual
record version; the known bytes may still be stale, inaccurate or unauthorized.

Existing fictional source tests cover binding precedence, ambiguous/faulted
registry handling, full-goal/plain-handoff pointer inclusion, symlink refusal
and exclusion of private body text:

- [`cortex_init_test.go`](../cmd/looptender/cortex_init_test.go), especially
  `TestCortexInitEndToEndPromptGoalAndHandoffStatOnly`.
- [`memory_pointers_test.go`](../internal/prompt/memory_pointers_test.go) and
  [handoff pointer tests](../internal/handoff/memory_pointers_test.go).

These test names identify coverage, not an assertion that a particular head
has run them. Record executed commands, versions and logs with each review.
The new Python process stand-in verifies evidence distinctions and negative
controls only. It is not a model, live handoff or benchmark result.

An installed audit should separately record CLI build metadata, plugin package
source/version and applicable help/source evidence without dumping settings,
credentials or conversation contents. A CLI on PATH does not identify a
resident supervisor, and files in a plugin directory do not prove what an
already running session loaded. Do not repair an observed installation mismatch
as part of a read-only audit. Live acceptance needs separately authorized,
isolated successor execution with delivery/read observations.

## Next bounded experiment

The external pilot compares normal harness memory with the same facts plus a
small curated Cortex package. One calibration pair and four held-out pairs use
matched conditions, counterbalanced within-pair order, fresh predecessor/successor
sessions, private opaque grading-ID remaps and independent outcome grading
requiring no prior arm/mapping exposure and separately reviewed delivery/read evidence. It measures
continuity, independent task correctness, accepted results, repairs, time,
tokens and human curation cost separately. Preparation makes no model calls.

The [protocol and commands](../tools/cortex-continuity-pilot/README.md) specify
isolation, proposed caps, worksheets, unknowns, failure handling and remaining
execution resources. Exact harness/model/account/budget approval, isolated
profiles and an independent grader are prerequisites to external execution.
Four public toy pairs can expose protocol failures; they cannot settle general
engineering benefit. Candidate skill comparisons, broader tasks, installed/live
acceptance, Cloud sync, ingestion, promotion and attestation remain deferred.
No roadmap acceptance is checked off by this scaffold or audit.
