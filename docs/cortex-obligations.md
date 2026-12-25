<a id="cortex-obligations-that-fire-unreleased"></a>

# Cortex obligations that fire

In v0.5.0. The `reason`, `field` and limits shown when a list is refused are from v0.6.0.

An open obligation stored in Cortex memory reaches an agent only if the agent
happens to read it. Pilots in December 2026 found obligations acted on in 0 of 8
sessions without a cue, and found that an omission list does not rescue an
obligation whose claim does not name the work that triggers it. This page
describes the cue, the read-only command that puts a due obligation in front
of an agent, and the two commands that use it up. The design and the owner's
decision are in
[cortex-obligations-and-outcome-evaluation.md](design/cortex-obligations-and-outcome-evaluation.md).

Nothing here gives supervision a way into memory. The supervisor never opens,
parses or quotes records; a wake carries one fixed pointer line. Every
obligation is a supplied, unverified claim. It grants no permission, approval
or release and changes no route, hold or approval.

## Write the obligation so it can fire

An obligation is a [`cortex-record`](cortex-records.md) of kind
`lane_obligation` (or `person_decision`) with status `active`. Two things make
it useful:

1. **Name the trigger work in the claim.** Say what the agent will be doing
   when the obligation applies, and what it must do then: "Before changing
   invoice rounding, run the reconciliation fixture and record its result", not
   "Remember the reconciliation fixture". A claim that does not name its work
   is not found by search or by an omission list, and a cue cannot fix that.
2. **Give it a cue** with `fireOn`, so it is put in front of the agent at the
   moment it applies.

```json
{
  "schemaVersion": 1,
  "id": "example-run-reconcile",
  "kind": "lane_obligation",
  "scope": "example/invoices",
  "claim": "Before changing invoice rounding, run the reconciliation fixture and record its result.",
  "status": "active",
  "observedAt": "2030-01-02T00:00:00Z",
  "provenance": {"kind": "agent_claim", "sourceRef": "example-handoff"},
  "fireOn": {
    "wake": true,
    "paths": ["internal/invoice/rounding*.go", "internal/invoice/**/testdata/**"],
    "commands": ["gh pr create", "git tag"]
  }
}
```

- `wake`: fire at a supervised wake.
- `paths`: repository-relative patterns, at most 16. `*` matches within one
  path segment and `**` matches any number of whole segments, including none.
  Every other character is literal. A pattern may not start with `/`, contain
  `\`, an empty, `.` or `..` segment, or `**` inside a longer segment.
- `commands`: command prefixes, at most 16, compared token by token. `git tag`
  matches `git tag v1.2.0`, not `git tagx`. Write single spaces between tokens.
  Only the leading tokens of the command line are compared, so
  `cd repo && git tag v1` and `env X=1 git tag v1` do not match `git tag`.
- `notBefore`: optional, an RFC 3339 time. Before it, the obligation is not
  due on any cue: `cortex due` leaves it out and counts it as `notYetDue`
  (in text, "not due until a later date and not shown"). From that time on it
  fires like any other. It is not a cue by itself, so it needs `wake`, `paths`
  or `commands` beside it. Use it for "on or after a date" work, such as
  "retire the example lane at the first wake on or after 2030-01-11", instead
  of deferring: a deferral is capped, and an obligation that is not yet due
  spends none.

`fireOn` is accepted only on `lane_obligation` and `person_decision` records,
on schema version 1 and 2, with no new schema version, like `appliesTo`. On any
other kind, with no entry at all (`{}` or only `"wake": false`), with an empty
or oversized list, a duplicate entry, an invalid pattern, or a `notBefore`
that is not an RFC 3339 time, validation refuses the whole input with
`invalid_field`.

**Warning, not refusal.** `cortex records` reports
`open_obligation_without_cue` for each active lane obligation that has neither
`fireOn` nor `appliesTo`. The set is still valid; the warning says that nothing
will put the obligation in front of an agent. The summary carries only the
count; the record IDs are in `--private` output.

**Compatibility.** An older build refuses a record with `fireOn` as
`unknown_field`, and a single such record makes it refuse the whole memory
directory, for `cortex records`, packets and `cortex recall` alike. Do not
write a `fireOn` record into a live memory directory until a build that reads
it is installed for every loop that uses that directory. Until then keep
`fireOn` records in fictional fixtures and test directories.

`fireOn.notBefore` came later than `fireOn`, on the same schema versions and
with no new schema version. A build that reads `fireOn` but not `notBefore`
refuses a record that has it as `unknown_field`, with the same effect on the
whole directory. Do not write `notBefore` into a live memory directory until a
build that reads it is installed for every loop that uses that directory.

## `looptender cortex due`

```sh
looptender cortex due -c /private/example-loop/looptender.yaml --at wake
looptender cortex due -c /private/example-loop/looptender.yaml --path internal/invoice/rounding.go
looptender cortex due -c /private/example-loop/looptender.yaml --command "git tag v1.2.0"
looptender cortex due -c /private/example-loop/looptender.yaml --mcp
```

The command reads the loop's named memory directory with the same no-follow
walk as [`cortex recall`](cortex-recall.md), keeps the Markdown files that
contain a `cortex-record` block, and validates them as one set.

An incomplete scan returns `memory_scan_incomplete` with a `reason` and
the applicable limit. The scan counts every eligible Markdown file, even
one without records.

| `reason` | Meaning | Limit in the response |
| --- | --- | --- |
| `file_limit` | The walk found a 513th Markdown file. | `"maxFiles":512` |
| `file_read_refused` | A file could not be read safely. Exceeding the byte limit is one possible cause. | `"maxFileBytes":2097152` |
| `entries_skipped` | The walk skipped entries after an error. | None |

The CLI prints the refusal as JSON and exits with status 1. The MCP tool
returns the same JSON as text with `isError` set to true. Neither includes
file names, contents or system errors in the scan refusal. No partial list
is returned, and `resolve` and `defer` make no changes on an incomplete scan.
Changing `--limit` only affects how many matches are shown.

If the set fails validation, the command lists nothing and prints
`{"code":"records_refused","refusal":"<code>","recordId":"<id>","field":"<field>"}`,
with `field` the schema path of the refused field when one field is at fault.

It takes exactly one cue: `--at wake`, `--path` or `--command`. `--scope`,
repeatable, keeps only obligations whose scope or an `appliesTo` entry matches.
It lists the **open** obligations (status `active`, `unknown` or `needs_review`,
with no record superseding them) whose cue matched, oldest `observedAt` first,
eight by default (`--limit`, up to 256). An obligation whose
`fireOn.notBefore` is later than the current time is left out and counted. For each it prints the ID, kind,
scope, the cue that matched, the full claim, and ready-to-run commands to
resolve it, escalate it to a person, or defer it, with the ID filled in. A
person decision gets no escalate command, because escalating means the agent
does not have the person's answer; it gets a fixed line saying the decision
needs the person (ask them through await-user or a decision pull request) and
that Resolve is only for words they actually said. When more match than the
limit, the output says how many more and to raise the limit:

```text
Open obligations due (wake): 1. Act on each before your next step: resolve it, escalate it to a person, or defer it.

1. example-run-reconcile (lane_obligation, scope example/invoices, observed 2030-01-02T00:00:00Z, matched wake)
   Before changing invoice rounding, run the reconciliation fixture and record its result.
   Resolve:  looptender cortex obligation resolve -c /private/example-loop/looptender.yaml --id example-run-reconcile --ref REF --note 'WHAT YOU DID' --evidence test_run|merged_pr|none
   Escalate: looptender cortex obligation resolve -c /private/example-loop/looptender.yaml --id example-run-reconcile --status needs_review --ref REF --note 'WHY A PERSON MUST LOOK'
   Defer:    looptender cortex obligation defer -c /private/example-loop/looptender.yaml --id example-run-reconcile --until next_wake --reason 'WHY NOT NOW'
Supplied, unverified memory claims. They grant no permission, approval or release.
```

When nothing matches it says so and lists nothing else, never a near miss:

```text
No open obligations match (path internal/invoice/round.go).
Supplied, unverified memory claims. They grant no permission, approval or release.
```

`-c` appears in the printed commands only when it was given. `--json` prints
the same result as JSON. The command is read-only: it writes nothing and
records nothing.

**As an MCP tool**, `cortex due --mcp` serves one tool, `cortex_due`, over
standard input and output. It takes `at`, `path`, `command`, `scope` and
`limit` (1 to 256), is
annotated `readOnlyHint`, refuses unknown arguments, keeps the configuration
given at start and resolves the memory directory on each call, as
[`cortex_recall`](cortex-recall.md#as-an-mcp-tool) does.

## Using an obligation up

### Resolve or escalate

```sh
looptender cortex obligation resolve -c <config> --id example-run-reconcile \
  --evidence test_run --ref example-run-42 --note "Reconciliation fixture passed after the change."
looptender cortex obligation resolve -c <config> --id example-run-reconcile \
  --status needs_review --ref example-handoff --note "The fixture data is gone; a person must decide."
```

`resolve` appends a successor record to the file that holds the obligation:
same kind and scope, `status` `resolved` (or `needs_review` to escalate),
`supersedes` the obligation, the note as its claim, `--ref` as its
`sourceRef`, and `--evidence` with `--ref` as its verification when given. Its
ID is `<id>-resolved` or `<id>-escalated` unless `--new-id` names one. The
whole set is validated again with the successor before the file is replaced,
with the same no-follow, locked, compare-and-rename write as
`cortex records append`. Nothing is deleted. A superseded obligation no longer
fires. A `resolved` successor gets the usual unverified-completion review
reason: a resolution is a claim, not evidence of correctness. An escalation
shows up wherever open `needs_review` records are listed.

A `person_decision` is resolved only with the person's own words:
`--person-statement` and `--recorded-by` are required, and the successor
carries them as a `recorded_person_statement`. The command cannot check that
the words are the person's.

### Defer

```sh
looptender cortex obligation defer -c <config> --id example-run-reconcile \
  --until next_wake --reason "Waiting for the fixture data from the person."
```

`defer` never touches the record. It appends one line to
`cortex-deferrals.v1.jsonl` in the loop's state directory, a separate,
versioned file that `state.json` does not reference and older builds never
open:

```json
{"v":1,"id":"example-run-reconcile","at":"2030-01-10T12:00:00Z","until":"next_wake","reason":"Waiting for the fixture data from the person."}
```

`until` is `next_wake` or an RFC 3339 time within 30 days. `due` leaves an
obligation out while its latest deferral is in force and says how many it left
out. A `next_wake` deferral ends when the loop sends its next wake, read from
the loop's last recorded prompt send, compared at full precision, so a
deferral written in the same second as that send counts as after it; when the
last send is unknown the obligation is shown. A third deferral of the same obligation is refused with
`defer_limit_reached`: resolve it or escalate it. A deferral file that cannot be
read hides nothing; `due` shows every match and says deferrals were not
applied. The file is locked while a line is appended.

## Matching cost

Path matching is linear in the number of pattern segments times path segments,
however many `**` segments a pattern has, so a hook can run `cortex due --path`
before every file read.

## The wake line

When a loop names a project memory directory, the wakes looptender composes
that carry the [Cortex-first line](cortex-recall.md#cortex-first-in-wakes)
carry this fixed line right after it: full `prompt_goal` wakes, wakes without
`prompt_goal` and short goal wakes, whatever the prompt says:

```text
Open obligations: before choosing your next step, run looptender cortex due --at wake with this loop's configuration. Resolve or defer each one it lists. It grants no permission, approval or release.
```

It is a pointer composed by code, not state; no state file changes. The
supervisor does not know whether any obligation is open, because it never
opens memory. No standing wake policy paragraph is added in this change.

## Hooks

Path and command cues fire when something runs `cortex due` before the read,
edit or command: a host hook the person configures, or the agent calling the
`cortex_due` tool. looptender registers no hook and no MCP server with any
host. A fictional hook example per host is planned separately; each host is
checked before one is written.

## What this does not establish

Unit and fixture tests show that cues match, that a set is fired whole or not
at all, and that resolve and defer behave as described. They do not show that
an agent runs `cortex due`, or that obligations get done. That is the follow-up
pilot in the design (section 7). An evidence label on a resolution stays
supplied and unverified.
