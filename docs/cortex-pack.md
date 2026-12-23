# Starter rules for AGENTS.md: the memory pack (unreleased)

`looptender cortex pack` offers a short built-in list of working rules and adds
the ones you choose to your project's `AGENTS.md`. Each rule is a separate
choice. It is the first slice of the [memory pack design](design/cortex-memory-pack.md):
it writes only to `AGENTS.md`, and adds nothing to Cortex memory.

```sh
looptender cortex pack preview
looptender cortex pack apply
looptender cortex pack apply --take prove-ci-changes,docs-upkeep
```

`preview` shows the pack's version and digest, every rule, and the exact lines
that would be added. It writes nothing. Without `--take` it shows the lines for
the suggested rule.

## The rules

| ID | Rule | Suggested |
| --- | --- | --- |
| `prove-ci-changes` | Prove a CI change with a passing case and a failing control | Yes |
| `no-code-comments` | Add no comments to new or changed code | No |
| `no-ai-attribution` | Add no AI trailer, footer or credit | No |
| `consumer-copy-without-version-status` | Keep version-by-version status in the roadmap, not the README or site | No |
| `docs-upkeep` | Check the docs against the source every few merged pull requests | No |

The preview prints the full wording. The rules are advice for the agents and
people who read `AGENTS.md`; Looptender does not enforce them.

## Choosing

- **In a terminal,** `apply` asks about each rule. Enter takes the suggested
  rule and leaves every other rule out. It then shows the exact lines and asks
  before writing; Enter there means no. If input ends early, nothing is written.
- **With `--take ID,ID`,** `apply` takes exactly the rules you name, prints the
  lines and writes them without asking.
- **Without a terminal, or with `--json`,** `apply` refuses unless `--take`
  names the rules. No rule is taken by default.

The command cannot tell whether a person or an agent typed `--take`.

## What it writes

- **One marked section,** at the end of `AGENTS.md` in the top folder of the
  Git working tree that holds `--project` (default: the working directory). If
  the file does not exist, it is created.
- **Nothing outside that section.** Existing text, line endings and file
  permissions are kept.
- **No Git changes.** It does not stage, commit or push. Review the change and
  commit it yourself.

Applying again adds rules to the same section and keeps those already there.
To drop a rule, delete the whole section, from the `looptender-pack:begin` line
to the `looptender-pack:end` line, then apply the rules you want.

## When it refuses

Nothing is written when:

- the section is not as the pack wrote it, for example because someone reworded
  a rule or removed a marker. This is reported as a conflict;
- the section came from another pack version. Updating between versions is not
  built yet;
- `AGENTS.md` is a symbolic link, is not UTF-8 text, or is larger than 1 MiB;
- `AGENTS.md` changed after the preview was shown;
- the folder is not in a Git working tree.

`apply` works on macOS and Linux. On Windows, only `preview` works.

## Not built yet

`cortex init` does not offer the pack. The Cortex memory entries, packs from a
file or URL, updates between versions and a remove command are also still to
come. See the [roadmap](roadmap.md#cortex-memory-pack-in-progress).
