<a id="delivery-outcomes-unreleased"></a>

# Delivery outcomes

In v0.5.0.

`looptender outcome` says how far one pull request's change has got, as six
separate stages, each judged only from its own evidence and each naming the
commit it applies to. A green pull request is not shown as merged, a merge is
not shown as installed, and an install is not shown as verified.

```sh
looptender outcome --repo example-org/example-app --pr 42 \
  --install-dir /example/looptender --git-dir /example/clone \
  --verification /example/verified.json
```

```text
example-org/example-app #42
implemented  yes      on head                 111111111111
reviewed     no       no approval             111111111111
checked      yes      14/14 passed            111111111111
merged       yes      merged                  333333333333
installed    yes      in builds/444444444444  444444444444
verified     yes      passed 2026-12-06       444444444444: smoke on example host
```

`--json` prints the same stages with the full commit as `scope` (for
`verified`, the first 12 characters of the commit and then the `scope` the record
names), the `source` each was read from and a one-sentence `caveat` saying what
the stage does not show.

## Stages

| Stage | Yes when | Source | Does not show |
| --- | --- | --- | --- |
| implemented | The pull request has a head commit. | GitHub pull request | Review, checks, install. |
| reviewed | The latest review of at least one reviewer approves this exact head, no reviewer's latest review requests changes and no review thread is open. | GitHub reviews | Comments alone are not review. An approval of an earlier head does not count. |
| checked | Every check reported on this head passed. Per check name: any failed attempt fails it; a cancelled attempt is excused only by a passed attempt of the same check on the same commit (a superseded run). | GitHub checks and statuses | The merge result, any install. |
| merged | GitHub reports the pull request merged, with its merge commit. | GitHub pull request | Merging installs nothing. |
| installed | The install pointer names a build whose commit contains the merge commit, by `git merge-base --is-ancestor` in `--git-dir`. | Install directory, local git | That running supervisors, the panel or the plugin restarted onto that build. |
| verified | The latest record in the verification file for the installed build's commit passed. When records share the latest time, a fail wins. | Verification file | looptender did not run the check; it is only as good as the record. |

Each stage is **yes**, **no** or **unknown**. Unknown means the evidence was
missing, partial or unreadable; it is never counted as yes or as no. In
particular, an empty check list is unknown (it does not prove nothing is
required), partial review or check lists are unknown, an install whose ancestry
was not checked is unknown, and installed and verified are unknown, not no,
when no install directory or verification file was given. A stage that cannot
apply yet is no: an unmerged change is not installed.

## Evidence it reads

Everything is read-only and only what the flags name:

- **GitHub.** One GraphQL query through the existing `gh` CLI, with the same
  bounded transport as [`pr-ready`](pr-ready.md): state, head, merge commit,
  the latest review per reviewer (at most 100), review threads (at most 100)
  and the head's checks and statuses (at most 100). A longer list is partial,
  so its stage is unknown. Reviewer names, comment text and URLs are not kept.
- **Install directory** (`--install-dir`). A `current` symbolic link, or else a
  `current.txt` file, naming `builds/<commit prefix>`. If a `switch-log.md`
  sits beside it, the latest line recording a switch (`->`) to that build with
  a full `commit <sha>` supplies the full commit and the switch time. Other
  lines are skipped. This is a convention of whoever installs, not a
  looptender format; with no log, the pointer's commit prefix is used.
- **Local clone** (`--git-dir`). One `git merge-base --is-ancestor` check of
  the merge commit against the installed commit. A commit missing from the
  clone is unknown: fetch the clone yourself first; the command does not.
- **Verification file** (`--verification`). JSON written by whoever ran the
  check:

  ```json
  {"records": [
    {"commit": "444444444444", "result": "pass", "at": "2026-12-06T09:00:00Z", "scope": "smoke on example host"}
  ]}
  ```

  `commit` is a full or abbreviated (7+) commit, `result` is `pass` or `fail`,
  `scope` is one line of at most 200 bytes naming what was checked. A
  malformed record makes the whole file unusable (verified is then unknown)
  rather than being skipped. A record for another build never counts.

Exit 0 means the stages were printed, whatever they say. Exit 1 means GitHub
could not be read (every stage is printed as unknown); exit 2 is a usage error.

## Limits

- One pull request per run. There is no per-loop or per-lane binding, cache,
  schedule or notice; see [`delivery`](pr-delivery.md) for the cached per-loop
  observation, which is separate.
- No panel view yet. The JSON labels are short and the caveats are written for
  tooltips so that a panel can show them without new wording.
- Checked uses GitHub's head-commit check rollup. It does not read branch
  protection, so it cannot say whether every required check reported; use
  [`pr-ready`](pr-ready.md) for that.
- Fictional fixtures and one manual read of a public pull request are the
  evidence so far; nothing here establishes installed or live acceptance.
