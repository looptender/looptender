<a id="compare-explicitly-selected-goal-revisions-source-only"></a>

# Compare explicitly selected goal revisions

`looptender goal duplicates` is a read-only local comparison of recorded goal
identities. It can warn that two selected registrations carry the same current
goal revision. It does not decide whether two goals describe the same work.
It is in v0.5.0 with fictional fixture evidence, not fleet/live acceptance.

Select one private local registry and between two and sixteen distinct registration
IDs. No loop is selected automatically. For example:

```sh
looptender goal duplicates --registry-directory /private/example-registry \
  --loop loop_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
  --loop loop_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb --json
```

The command reads the registry, selected captured configuration sources, metadata
for their configured private state directories and those directories' `goal.json`
records. It opens no control/state history, task, prompt, transcript or reference
file, and makes no provider, daemon or network query. It creates no locks, changes
no files or permissions, and never sends, holds, resumes or merges anything.
Windows and other unsupported platforms refuse before selected-file acquisition;
the private reader currently supports Darwin and Linux only.

Loading a configuration can also read account settings. For each fallback or
standard route that runs Claude Code with its own `CLAUDE_CONFIG_DIR`, it reads
that folder's `settings.json` to check the route's billing, and the router's
saved state when those settings name an address on this device. The private-file
checks, the second pass and the byte limit below do not cover these reads.

If a selected configuration follows standard routes, explicitly supply the absolute
`--standard-routes` path. Missing or incomplete dependencies remain unavailable;
no ambient standard source is selected. All comparison sources must be private
regular final components; a standard-route symlink accepted by ordinary configuration
loading can still be unavailable to this stricter comparison. `--task-snapshot` is not supported: current
setup has no authoritative task-hash binding, and the prompt-policy hash describes
a whole prompt/scaffold rather than a task.

## Meaning and output

Normal text and schema-1 JSON identify selections as generated **L1**, **L2**, etc.,
in flag order. These labels belong only to this invocation. `--private` additionally
prints the raw registry IDs, never paths, names, goal text, references or digests.
Goal IDs themselves are not printed. The pair evidence is one of:

| Evidence | Meaning |
| --- | --- |
| `same_revision` | Same current goal ID and revision, with identical full typed revision content after timestamp normalization to UTC. A warning is also listed. |
| `identity_conflict` | Same ID and revision, but different typed contents. Do not treat either as a trusted shared revision. |
| `different_identity_or_revision` | The recorded identity/revision pairs differ. This says nothing about whether work overlaps. |
| `unavailable` | One or both selections lack usable unchanged evidence. |

Typed comparison includes the recorded timestamp and complete specification,
ordered reference arrays, and nil/empty distinctions retained by parsing. No prose
or reference meaning is interpreted. Only the latest revision is compared; a shared
historical revision is not a current match. The goal's owning loop must match the
selected configuration. Two spellings of the same physical config/runtime pair
are refused as `same_loop_alias`; different config files sharing one runtime are
`binding_conflict`, rather than two independent loops.

JSON includes `source: selected_local_goal_metadata`, `atomic: false`, rows, all
pairs and warnings. Coverage is `complete_for_selection`, `partial` or `unavailable`.
Complete describes acquired selected evidence, not complete fleet discovery or
semantic uniqueness. Missing goals appear as `not_recorded`; unknown selections,
malformed/unsupported sources, binding errors and changes appear unavailable.
Confirmed matches among other usable selections survive partial coverage.
**Empty warnings never establish that no duplicate work exists.**

Exit 0 means a report containing at least one observed goal was produced, including
partial reports, identity conflicts and warnings. Exit 1 means unavailable coverage
or unsupported acquisition; exit 2 means invalid command/selection syntax. None of
these is an automation gate authorizing a send or a control change.

## Capture limits

Configuration parsing uses the bounded captured-source API. Each dependency is
also acquired privately and matched to the exact parsed byte digest to retain its
file identity without changing that API. The registry and goal records receive
comparison-only strict JSON prevalidation: decoded duplicate keys, case aliases,
lossy Unicode and unknown fields refuse. Existing ordinary goal-reader semantics
and the stored format remain unchanged.

After the first pass, the registry and selected sources are recaptured. Observed
registry replacement/change invalidates the selections; changes to any row's config,
dependencies, goal or runtime identity invalidate that row. No later successful
read upgrades an earlier failed capture. Private no-follow reads protect the final
component and check descriptor/path drift cooperatively; **they do not fence ancestor
replacement**, provide an atomic multi-file snapshot or detect hostile ABA rollback.
A saved report describes only its acquisition, not current state later.

The registry and each config/goal source are limited to 1 MiB; canonical goal field
and 128-revision history limits still apply. Sixteen selections produce at most
120 pairs. With at most two config sources per selection, both passes read at most
162 MiB of admitted payload plus bounded sentinel bytes (config acquisition includes
its descriptor-correspondence read). This bounds work and storage, not arbitrary
filesystem latency. Cancellation is checked between row acquisitions. A private
read or close failure yields no usable prefix/digest.

No goal revision is created, repaired or accepted by this command. Referenced file
changes do not revise goals. Installed rollout, native Windows privacy acquisition,
live coordinator usefulness and broader FC9 task-hash comparison remain open.
