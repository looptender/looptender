# Cortex delivery qualification harness (CXT3)

Checks how Claude Code discovers, includes and applies Cortex content that
looptender delivers. Results and their reading: [docs/cortex-delivery-qualification.md](../../docs/cortex-delivery-qualification.md).

```sh
go build -o /private/example/looptender ./cmd/looptender
# Discovery only: no model request, zero cost
python3 -B tools/cortex-delivery-qualification/qualify.py \
  --looptender /private/example/looptender --source-rev "$(git rev-parse --short=8 HEAD)" \
  --out /private/example/cxt3
# Add one model session per model case (6 by default; costs usage)
python3 -B tools/cortex-delivery-qualification/qualify.py ... --model-sessions \
  --model claude-opus-5-5 --effort medium --budget-usd 1
```

- **Cases.** `control`, `normal` (packet v3 imported from `CLAUDE.md`),
  `shadowed`, `shadowed-excluded`, `import-depth`, `oversized`, `stale` and
  `recall-mcp` (`cortex recall --mcp`). Choose some with `--case`.
- **Isolation.** Each run builds fresh fictional fixtures in a temporary
  directory and deletes them afterwards. It refuses to run if an ancestor of
  that directory holds a `CLAUDE.md`. Hooks and memory files are project-local.
  Claude Code runs with `--setting-sources project,local`,
  `--no-session-persistence`, `--strict-mcp-config` and `--tools ""` (recall
  allows only its MCP tool). The fictional loop for recall gets its own
  `HOME`, XDG and registry directories. No user or global setting is changed.
- **Spend.** Every run passes `--model`, `--effort` and `--max-budget-usd`;
  discovery runs use `--discovery-budget-usd` (default 0.05).
- **Model sessions.** Opt-in with `--model-sessions`. They are capped by
  `--max-model-sessions` (default 6) and by `--budget-usd` per session.
- **Output.** `results.json` with each file's stages (written, discovered,
  included, applied) and the checks. Paths are relative to the fixture. A
  load from outside the fixture is counted by memory type, never named. The
  exit code is 1 when a check fails.
- **Tests.** `python3 -B -m unittest discover -s tools/cortex-delivery-qualification`
  runs the harness against stand-in hosts (`fake_host.py`). The negative
  controls cover an ignored import, a load from outside the fixture, a prompt
  that is not blocked, a reply with no markers and a file changed during a run.

## The BB-launched route (`bb_route.py`)

BB starts Claude Code itself, with no flag for setting sources, tools or a
spend cap, so `bb_route.py` works around BB threads instead of a subprocess:

```sh
# 1. Fixtures, project-local hooks (log path written into the hook command) and prompt files
python3 -B tools/cortex-delivery-qualification/bb_route.py prepare \
  --looptender /private/example/looptender --source-rev "$(git rev-parse --short=8 HEAD)" \
  --base /private/example/cxt3-bb
# 2. One BB thread per case: the case directory as an unmanaged environment,
#    its prompt file as the first prompt, then left idle
bb thread spawn --project <project> --provider claude-code --model claude-opus-5-5 \
  --reasoning-level medium --environment /private/example/cxt3-bb/control \
  --prompt-file /private/example/cxt3-bb/prompt-control.txt --parent-self --parent-notifications off
# 3. Score: hook logs plus each thread's stored output, log and context snapshot
python3 -B tools/cortex-delivery-qualification/bb_route.py score \
  --manifest /private/example/cxt3-bb/manifest.json --threads threads.json \
  --raw /private/example/raw --out results.json
```

- **Cases.** The six model cases, plus `overrides-imports`: `shadowed-excluded`
  and `import-depth` in one fixture, whose hook refuses the prompt so no model
  request is made. `--placement home` puts a fixture below the home directory,
  as a BB worktree is, and records ancestor memory files by name.
- **What a BB session cannot be told.** Tools stay on, so each prompt says not
  to use any (recall: only the recall tool) and the scorer fails a case that
  used one. BB defers MCP tools, so `ToolSearch` is allowed in the recall case.
  There is no spend cap; each thread is one turn.
- **Privacy.** Loads from outside the fixture are counted by memory type. BB's
  context snapshot is kept as category names, token counts and entry counts.
  Raw BB output stays in `--raw`, outside the repository. `CLAUDE_CONFIG_DIR`
  is kept as its source only. The version comes from the session transcript's
  `version` field, nothing else in it is read.
