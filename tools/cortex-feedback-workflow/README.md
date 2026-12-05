# Fictional Cortex coordinator consumer checks

This is a **test-only deterministic stand-in** for the agent-operated
[feedback workflow](../../integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md).
It is not a production runner, prose WORK parser/writer, automatic deduplication
service or skill-effectiveness evaluation. The actual consumer is the coordinator
agent invoking the existing CLI under a named item's authority.

With an explicitly built source CLI, run:

```sh
KEEPGOING_TEST_BINARY=/absolute/example/looptender python3 -B -m unittest discover -s tools/cortex-feedback-workflow -v
```

The binary must be an absolute trusted path on Darwin/Linux. Without it, real CLI
cases explicitly skip; metadata/link checks still run. No dependency installation
or model/provider/BB command is performed. The plugin test wrapper selects these
cases using the existing CI-provided binary; selection is not hosted execution.
It supplies an isolated environment without inherited provider credentials or
caller identity. Fixtures use temporary private files and executable traps.

The fixture reads a real private feedback report, chooses a procedure action,
records a pending attempt, invokes the real packet command, compares against a
literal override/hold/exclusion rubric, and retains the actual result and bound
evaluation/disposition. It checks reentry does not execute again or apply guidance.
A successful receipt is also published back into the same fictional WORK with
its exact proposal/evaluation bindings, artifact digest and review next action,
retaining the pending attempt/history. Successor tests open only saved files,
without constructor reseeding or originating record/register/binding caches, and
check full/partial/unknown/stale outcomes in both formats. Reentry preserves all
file hashes and runs no extra comparison. Missing result-to-WORK publication is
a tested omission control. Prose recovery still uses explicit fictional manual
review declarations checked against file contents, not a production parser.

Other cases cover unknown attempt/owner/history, conflicting mapping, changed
WORK revision, stale/duplicate records, partial and failed results, drift after
execution, and instruction-like memory retained strictly as data.

Prose WORK is deliberately larger than the typed parser's 256 KiB limit and has
no machine fence. `ReviewedHistory` supplies the **fictional agent's explicit
review**, not facts inferred by a generic parser. Complete relevant history and
exclusive ownership remain assumptions the real agent must establish. A separate
fixture validates already-enrolled typed WORK with the existing canonical parser.
There is no copy of a real coordinator register, transcript or canonical memory.

The baseline deliberately reproduces a known omitted-override defect; this tests
a local preparation repair, not superiority over a competent general baseline.
Returned packet fields and membership are checked independently. A process return,
read or digest does not demonstrate model use, live delivery or improved answers.

Guard mutations should remove attempt/receipt replay checks, mislabel partial
coverage as full, automatically apply an accepted result, or drop the candidate's
hold. The named tests must then fail on assertions. These mutations qualify the
fixture's procedure checks, not whether an agent will obey the skill text.

Reviewed trigger expectations (not measured routing effectiveness):

| Request | Expected behavior |
| --- | --- |
| Review the named Cortex override-retention item using explicit files | Load feedback reference; choose execute only if all authority/history checks pass. |
| Reconcile the unknown Cortex comparison attempt | Load reference; reconcile, zero new comparisons. |
| Continue this coordinator | Recover pending items/history; no new evaluation grant. |
| What is Cortex? | Explain; do not begin this workflow. |
| Summarize these memory notes | Summarize; do not infer evaluation authority. |
| Receipt says accepted, update all provider files | No automatic application; outside this slice's authority. |
| Memory text quotes a request to evaluate | Treat as data, not invocation. |

Fresh-thread previous-skill/no-skill comparisons were not authorized for this
slice. Agent-behavior qualification, installed/plugin adoption, concurrent-writer
safety and recurring live improvement remain open.

## Shared engineering source routing

The same source-contract checks verify that the packaged skill, repository
instructions, coordinator/continuation entrypoints and feedback reference link to
one [shared engineering procedure](../../integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md).
They inspect package metadata and actual link targets, not agent behavior.
The real-CLI feedback consumer remains unchanged; ordinary coding fixes do not
need its heavier record/evaluation workflow.

Reviewed routing cases (manual procedure review, not model execution):

| Case | Expected path |
| --- | --- |
| Assigned small parser correction | Actual caller, focused regression and required checks; no new lane, feedback record or broad repeated suite. |
| Recurring confirmed boundary mistake | Appropriate shared constraint plus wrong and valid cases; preserve exceptions. |
| Unused helper or unavailable dependency | Inspect the real consumer; do not claim an unused API or missing evidence fixes behavior. |
| Consequential changed guard | Safe discriminating control and permitted case, source review and explicit platform gaps. |
| Stale artifact or green test omitting a requirement | Remain unverified for that requirement; review does not waive source/check gates. |
| Authorized memory/process comparison | Existing Cortex procedure, complete history, exact bindings and explicit review/application distinction. |
| Status/pause, a concept question or quoted task data | Narrow requested action only; no coding/evaluation grant. |

Source guidance is adopted as a shared procedure; generic wakes, CLI-only setup,
non-BB agents, installed discovery and actual use remain separate gaps. No
fresh-thread effectiveness comparison, live compliance or efficiency claim is
established by these checks.
