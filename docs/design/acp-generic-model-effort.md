# Model and effort for a generic ACP route (design)

Status: **accepted 2026-12-30.** Nothing here is built yet. It adds two
configuration keys and lets a generic ACP route set two of the agent's session
options. It changes no rule in AGENTS.md.

## Decided 2026-12-30

The owner accepted the recommended answer to each of the five
[questions](#questions-for-the-owner), relayed by the Looptender coordinator:

1. **Keys:** `acp.model` and `acp.effort` are added, both optional.
2. **Matching:** by category first (`model`, `thought_level`), then by the ids
   `model` and `thought_level`.
3. **Fail closed:** the turn fails before the prompt when the agent does not
   offer the option or the value.
4. **Nothing else:** every other option is refused, `mode` in particular.
5. **Surfaces:** `model_policy`, `init` and `routes add` treat an ACP route
   like other routes once the keys exist.

## The question

Every other route names a model and an effort, and Looptender sets them and
checks them. A [generic ACP route](../configuration.md#generic-acp-agent)
(`adapter: acp`) cannot: `acp` has only `command`, `workdir` and `env`,
`init --agent acp` refuses `--model`, and the route's model is whatever the
agent's own configuration or arguments make it. So a person cannot say "this
loop runs on that model" for such an agent, [`model_policy`](../configuration.md#model_policy)
has nothing to check, and `status` shows no model.

Should a generic ACP route be able to name a model and an effort, and if so how
does Looptender set them through ACP?

## What ACP gives

From the ACP v1 pages on session setup and session config options:

- `session/new`, `session/load` and `session/resume` may answer with
  `configOptions`: a list of options, each with an `id`, a `type` (`select` by
  default), a `currentValue`, the values it offers, and an optional `category`.
- Reserved categories include `model`, `thought_level`, `mode`, `model_config`
  and `speed`. The option's `id` is the agent's own choice; the category is the
  portable part.
- `session/set_config_option` with `sessionId`, `configId` and `value` changes
  one option. The value must be one the option offers. The answer carries the
  options again.
- An agent may change an option by itself and says so with a
  `config_option_update`.

The [ACP lanes design](acp-lanes.md) already records that neither official
adapter reliably keeps a set value across resume or load, and that a supervisor
therefore sends model and effort again each time a session is opened.

## What Looptender does today

- **Antigravity over ACP** names a model and an effort in configuration. After
  the session opens, the gate sets the options whose ids are `model` and
  `thought_level`, checks the answer, and fails the turn before the prompt if
  the model is not the one configured. A model change announced mid-turn fails
  the turn.
- **Grok Build over ACP** names a model and fails the turn when the session
  reports another one. It sets nothing.
- **Generic ACP** ignores `configOptions` and every `config_option_update`, and
  never calls `session/set_config_option`.

## Proposal

Two optional keys on a generic ACP agent:

```yaml
acp:
  command: [example-acp-agent, --stdio]
  workdir: /example/project
  model: example-model-large
  effort: high
```

1. **Unset means unchanged.** With neither key, a generic ACP route behaves
   exactly as today. Existing configurations are not affected.
2. **Find the option by category, then by id.** For `model`, the first option
   whose `category` is `model`; if none has a category, the option whose `id`
   is `model`. For `effort`, category `thought_level`, then id
   `thought_level`. Ids differ between agents; categories are what ACP
   reserves.
3. **Set it every time a session is opened**, on `session/new`,
   `session/resume` and `session/load`, and only when the current value
   differs, as for Antigravity.
4. **Fail closed before the prompt.** If the agent offers no such option, does
   not offer the configured value, refuses the change, or answers with another
   value, the turn fails as `unknown` and no prompt is sent. A loop never runs
   a turn on a model other than the one the person named. A model change
   announced during the turn fails the turn, as for Antigravity.
5. **Nothing else can be set.** No free-form option map. In particular the
   `mode` category is never set: for several agents it selects a permission
   mode, and Looptender does not alter an agent's permission or safety
   settings beyond what the person configured. `model_config` and `speed` are
   also left alone.
6. **Read only what is needed.** Of `configOptions`, the gate reads option
   ids, categories, current values and offered values, with the bounds it
   already applies (64 options, bounded identifiers). Names and descriptions
   are not read.
7. **Surfaces.** `init --agent acp --model`, `routes add --model --effort` and
   `validate` accept the two keys for `adapter: acp`; `status` shows the
   configured model; `model_policy` checks them like any other route. `doctor`
   cannot check that the agent offers the value, because that needs a session;
   it would say so.

## What this does not do

- It does not pick, rank or change a model by itself. The person names it.
- It does not let a route set anything through ACP but model and effort.
- It does not change Antigravity or Grok Build over ACP.
- It does not read or use `session/set_model` or any unstable method.

## Questions for the owner

1. **Add `acp.model` and `acp.effort`?** Recommended: yes, both optional.
2. **Match by category first, then by the ids `model` and `thought_level`?**
   Recommended: yes. Matching by id alone would miss agents that name the
   option differently.
3. **Fail the turn when the agent does not offer the option or the value?**
   Recommended: yes. The alternative, a warning and a turn on the agent's
   default model, would run a loop on a model the person did not choose.
4. **Refuse every other option, and `mode` in particular?** Recommended: yes.
5. **Let `model_policy`, `init` and `routes add` treat an ACP route like other
   routes once the keys exist?** Recommended: yes.

## If accepted

One pull request for the gate and configuration (keys, validation, the
category match, the fail-closed cases, stand-in fixtures with a failing
control), and a second for `init`, `routes add`, `status` and `model_policy`.
Both are fixture-tested only.

## Not verified

- Which categories and ids released ACP agents use for model and effort. The
  proposal rests on the specification text, not on an observed agent.
- Whether an agent that groups values (`SessionConfigSelectGroup`) needs the
  group to be named when a value is set. The specification says the value
  alone.
