# Shared changed paths

This feature is in development. The command and collector described here are
not yet qualified for installed or live use. FC3 remains unchecked on the
[roadmap](roadmap.md). The [implementation contract](design/fc3-shared-paths-contract.md)
defines the source acceptance requirements. See also the
[FC4 manual count proposal](design/fc4-manual-count.md).

Shared-path counts help a coordinator notice when two conversations have changed
some of the same tracked paths. They do not establish a semantic conflict,
ownership of those paths, readiness to merge, or which conversation should stop.
The observation has no scheduling, messaging, control or merge effect.

## Make an explicit observation

The source command uses one saved loop reference and its explicitly selected
enrolled device. It includes the primary conversation and its open direct lanes.
It does not discover other projects, enroll a device or create a loop reference.

First request the private descriptor:

```sh
bb looptender shared-paths --describe --record record-example --host host_example --json
```

The descriptor supplies a token, the captured configuration sources digest, and
repository indices. Supply those exact values and one full commit ID for every
listed repository in a subsequent explicit invocation:

```sh
bb looptender shared-paths --record record-example --host host_example \
  --describe-token TOKEN --sources DIGEST --base 1:FULL_COMMIT_ID --json
```

`TOKEN`, `DIGEST` and `FULL_COMMIT_ID` are placeholders, not accepted literal
values. Repeat `--base` for each repository index. There is no partial repository
selection. The caller supplies the common base; the collector does not infer a
merge base, fetch objects or update refs. The base must already be a local commit
and an ancestor of each applicable worktree's HEAD.

Collection refuses a changed binding instead of silently obtaining a new token.
The plugin sends the operation to the selected device. A direct invocation of
the internal Go command cannot establish BB enrollment or conversation identity.

## Interpret the result

Labels belong to this invocation only. L1 is the primary; remaining labels follow
the admitted direct-lane identities in a deterministic order. The response has
one entry for every unordered pair of included conversations.

| Result | Meaning |
| --- | --- |
| Independent pair, positive count | Both worktrees have that many tracked paths changed from the supplied base in their shared repository namespace. |
| Independent pair, zero | Complete admitted observations found no shared changed paths. Different repository namespaces cannot overlap. |
| `same_worktree`, null count | The conversations refer to the same verified worktree. This is not an independent comparison. |
| `unavailable` | At least one required observation or validation could not be completed. No partial counts are returned. |

A single included conversation has no pairs. Missing lanes, incomplete listing,
unknown identity or an unsupported repository do not turn into an empty success.
The operation includes at most 32 conversations total, including the primary.
Overflow refuses instead of dropping lanes.

Paths are compared exactly within their configured repository. The scope is the
net tracked difference between the explicit base and the current worktree,
including committed, staged and unstaged changes. A change subsequently canceled
back to the base does not remain in the set. Untracked files (including ignored
untracked files), gitlink changes and submodule interiors are excluded. Tracked
paths remain eligible even when they match ignore patterns. Renames contribute the old and new
names; no semantic rename or content-conflict analysis is performed.

## Privacy and freshness

Default collection output contains labels and counts, without paths, titles,
thread IDs, base IDs or binding digests. Add `--identifiers` to include the private
label-to-thread-ID map from the same admitted observation. This flag does not
perform a later lookup. Describe output is explicitly private binding metadata.
There is no persistent shared-path cache or automatic refresh.

Configuration, ownership, conversation membership and repository inputs are
checked before and after collection. The result is `bracketed_best_effort`, not
an atomic filesystem or BB snapshot. Matching observations cannot detect every
change-and-reversion or prevent another process from changing files afterward.

The total admission budget is 20 seconds, including validation and
serialization, with smaller per-query and Git-command limits. Expired budgets,
output limits and uncertain cleanup withhold success. These are result-admission
bounds, not guarantees that every operating-system operation can be interrupted
at an exact instant. A lost host response does not prove remote cleanup finished.
No automatic retry or alternate-device execution follows.

## Initial native profile

The initial source target is Darwin with the qualified `/usr/bin/git` Apple Git
155 / Git 2.50.1 build. Linux, Windows and other Git builds are not admitted by
this profile. Portable schema checks or cross-compilation do not qualify native
collection. Hosted macOS CI therefore runs the native tests on a runner image
whose `/usr/bin/git` is that build; see `docs/testing.md`.

Supported repositories are ordinary non-bare SHA-1 repositories with standard
main or linked-worktree layouts, a supported version-2 index and a loose symbolic
branch HEAD. A linked worktree may be outside the configured repository directory
only after its physical common-repository association is verified.

The narrow profile refuses detached HEAD, a packed-ref dependency, split or sparse
indexes, masked or unmerged index entries, unknown index extensions, shallow or
partial repositories, alternates, replacements and worktree-specific config.
Git configuration uses a closed grammar. Includes, filters, hooks, conversion
settings and unknown behavior-changing keys are unsupported. Attribute-file
presence in the relevant base, index, info or worktree sources also refuses.
The detailed grammar and acquisition limits are in the implementation contract.

The design permits writes only to exclusively owned scratch storage outside the
original worktrees and Git metadata. It copies the member index with its original
timestamp before Git can refresh it. The connected fictional fixture drives
the registered plugin CLI, mocked SDK observations, real host process adapter
and built command/guardian, checking original file inventories and refusal
boundaries. It does not perform an actual SDK RPC, establish installed/live
acceptance or prove universal descendant extinction. Unknown cleanup refuses
output and can retain owned scratch. See the
[connected test invocation and limits](testing.md#connected-shared-paths-command).
