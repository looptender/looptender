# Project policies a person sets once

Status: **proposal for the owner's decision.** Nothing here is built. No configuration key, command, Studio page or wake line in this document exists yet. Target: v0.6.0, with the onboarding work.

## Why

A coordinator's lanes each pushed a pull request, and on a hosted project every push started a preview deployment by itself. Nobody had told the agents that pushes cost anything there. The person then asked that project for occasional, batched pushes.

Today a rule like that reaches agents only if whoever writes a coordinator's brief remembers to put it there, and only for that brief. The owner, 2026-12-12: "thsi should be something looptender is conscious of on vercel projects im not sure how we should integrate this tbh to be like a questoion or something in studio etc".

This document proposes a small set of per-project rules a person sets once, which looptender delivers to the coordinator and its lanes on every full wake, and which a supervisor checks structurally only where it can.

## 1. What already carries a person's standing rules

| Channel | Where it is defined | What reaches the agent | What looptender can enforce |
| --- | --- | --- | --- |
| **Standing wake policy** | [setup.md, standing wake policy](../setup.md#standing-wake-policy) | Fixed guidance above `Task:` in every wake, versioned with the build (version 14 today) | Nothing. Same wording for every loop; it cannot carry one project's rules. |
| **Model policy** (`loop.model_policy`) | [configuration.md, model_policy](../configuration.md#model_policy), [design](model-effort-policy.md) | With `prompt_goal`, the `lanes` entries and one line asking the coordinator to start lanes on them | The commands that choose a model (`init`, `transfer`, `replace-children`, `fallbacks add`, `routes on`) refuse a choice outside it. Lanes the coordinator starts are only counted (`status`, with `bb.children.record_models`), never refused. It is per loop, not per project. |
| **Decisions record** (`decisions set`) | [decisions-record.md](../decisions-record.md) | A pointer in every full `prompt_goal` wake and handoff brief | Nothing about its content. Supervision only `lstat`s the file and shows present/changed/missing. Agents write it. |
| **Shared rules record** (`shared-rules set`) | [shared-rules-record.md](../shared-rules-record.md) | A pointer and "read it in full before choosing work" | Nothing about its content; same `lstat`-only observation. It is for every project, so it cannot say "this project batches pushes". |
| **Project memory directory** (`memory-dir set`, Cortex) | [project-work.md](../project-work.md#project-scoped-memory-directory-and-migration), [cortex-recall.md](../cortex-recall.md#cortex-first-in-wakes) | A Cortex-first line and the directory pointer; `cortex recall` reads it read-only | Nothing. It is free text that agents write, so a rule there is as editable by an agent as by the person. |
| **Lane briefs** | [coordinating-lanes.md](../coordinating-lanes.md#where-the-text-lives) | Whatever the coordinator writes | Nothing. Whether a rule reaches a lane depends on the coordinator remembering it. `lanes spawn` composes a Looptender lane's brief from the coordinator's handoff file. |
| **Repository instructions** (`AGENTS.md`, `CLAUDE.md`) | Each repository | Read by the agent's own harness | Nothing, and they live in a checkout an agent can edit and commit to. They are also shared by everyone who clones the repository, so they are the wrong place for one person's quota or spending choices. |
| **PR backlog** (`loop.pr_backlog`) | [pr-backlog.md](../pr-backlog.md) | Cached structured GitHub facts in an ordinary wake | It reads open pull requests through `gh` on github.com. It enforces nothing: "looptender has no branch-creation hook". |

What is missing: a place, outside every repository, for a few **typed** choices about one project, that only a person changes, that every loop on the project carries, and that a supervisor can read without reading prose.

## 2. The proposed set

Each policy is one value from a short list. An unset policy sends nothing, so a project with none gets the same wake byte for byte as today.

| Policy | Values | In or out | Why |
| --- | --- | --- | --- |
| **Push cadence** | `per_change` (today's behaviour), `batched` (commit locally, push at most once every *N* hours, default 4), `on_request` (push only when a person asks) | **In** | The case that started this. Lanes multiply pushes, and a push on a hosted project deploys and spends build quota with no deploy command. It is also the only policy a supervisor can partly check (section 4). |
| **Who merges** | `person`, `agent_after_checks` (an agent may merge once every check has passed on the current head and no review finding is open) | **In** | The most consequential repository action an agent takes, and the answer differs by project. Some repositories write it into `AGENTS.md` (this one does), most do not, and a person's projects should not depend on each repository's text. |
| **Production deploys** | `person`, `agent` | **In** | Distinct from pushing: a production promotion or deploy command is a one-way step with customer-visible effects. The default answer people want is almost always `person`, and an agent should be told so in every wake rather than in one brief. |
| **Paid external calls** | `ask` (ask a person first), `allowed` (with an optional stated daily ceiling in the person's currency, delivered as advice) | **In, without enforcement** | Agents can call metered APIs (search, model APIs, hosted tools) with keys already on the machine. A yes/ask answer is cheap to state and easy to follow. The ceiling is advice only: looptender cannot see spending, and a number it cannot check must not look like a guarantee. |
| **Reading secrets or environment files** | `never`, `allowed` | **Out (recommended)** | The harness already enforces this: Claude Code and Codex permission rules can deny reads of `.env` and credential paths, and that is real enforcement. A looptender line saying "do not read secrets" while the harness allows it gives false assurance, and looptender must not change an agent's permission settings itself. Instead, the project page shows the harness setting the person can add themselves, the way the [Cortex memory pack](cortex-memory-pack.md) offers the Stop hook. Owner question 2. |

Left out on purpose: branch naming, commit style, review level, model choice. Branch and commit rules belong to the repository; review level has its own control ([review-level.md](../review-level.md)); models have `model_policy`.

### The one-question alternative

Ask only push cadence, store only push cadence, deliver only push cadence.

- **For it:** it answers exactly the case the owner raised; it is the only policy with any structural check; one question is easy to explain and to fit into setup.
- **Against it:** the next incident (an agent promoting to production, an agent spending on a paid API) needs a second design pass for the same store, page and wake line. The cost of the machinery is the same for one typed field or four; the wake grows by about 70 bytes per added field.
- **Honest middle:** build the store, page and delivery for the four-member set, but ask only push cadence during setup. The other three are set on the project page when a person wants them, and send nothing until then. This is the recommendation (owner question 1).

## 3. Where it is asked, shown, stored and delivered

### The project

A project is a registered Cortex project: the slug in `<Cortex root>/registry.json` ([where Cortex lives](../project-work.md#where-cortex-lives)). A loop belongs to a project through its existing `memory-dir` binding to `<Cortex root>/<slug>/memory`. That adds no loop configuration key. A loop with no memory directory gets no project policy, and `status` says so. `init` already binds registered projects automatically unless `--no-memory-dir` is given.

### Storage

- `<Cortex root>/<slug>/policy.json`, beside `memory/` and not inside it, `0600`. It is outside every repository and every loop's state directory, and is shared by every loop on the project. Example:

  ```json
  {"schemaVersion": 1, "push": "batched", "batchHours": 4, "merge": "person",
   "productionDeploy": "person", "paidCalls": "ask"}
  ```

- When a person confirms a change, looptender also writes the file's digest, who confirmed it (a person's terminal or a person's Studio session) and when, to `projects/<slug>/policy-confirmed.json` under the per-user state directory ([per-user directories](../configuration.md#per-user-directories)).
- An agent on the same OS account can write any file the person can, so this cannot prevent an edit. It detects one: if `policy.json`'s digest differs from the confirmed digest, the policy is **unconfirmed**. Wakes then carry no values, only `"projectPolicyUnusable": "changed outside a person's review"`, and Studio asks the person to confirm or restore it. A deleted file is treated the same way.

### Who may change it

Only a person, with the same rule Studio already applies to resume and archive ([Studio changes](../studio-api.md#changes)):

- **CLI:** `looptender project policy set --project example-app --push batched --batch-hours 4` from an ordinary terminal. It is refused from a BB thread, a supervised session, or anything a supervisor started, as `client resume` is. `project policy show` is read-only and allowed from anywhere, including lanes.
- **Studio:** two-step prepare/confirm from a local, person-opened session with `--allow-changes`. It returns `403` on controls-only, read-only, BB-thread, supervised-loop and remote sessions. Remote sessions can see the policy but not change it.

### Where it is asked

- **`looptender init` (terminal).** One extra question, asked only when the project has **no** push policy yet and the repository has a Git remote. A remote is a fact about whether pushes are possible at all; looptender does not look at which host it is. The four-question wizard ([#1060](https://github.com/looptender/looptender/pull/1060)) therefore stays at four for every later loop on the same project, and for projects with no remote. `init --advanced` also offers the other three policies.
- **`init --non-interactive --json`** (used by the BB plugin's Add to Looptender and Continue setups): `--push-policy per_change|batched|on_request` and `--push-batch-hours N`. When it is not given, nothing is set and the JSON preview reports `projectPolicy: {"push": "unset"}`, so the plugin can ask the question in its own form. A policy set this way still has to come from the person: the same session refusal applies.
- **Studio, setup.** The new-loop form shows the same question with the same wording when the project has no push policy.
- **Studio, project page.** A Project page lists each registered project with its policies, which loops use it, the last confirmation (when and from where), and the structural observations in section 4. Each policy is one control; a change goes through review and confirm. Unlike reversible settings that save on change, these keep the confirm step, because a wake may already have delivered them.

### How it reaches the coordinator and every lane

- **Channel:** the `prompt_goal` goal context, the same channel that already carries the model policy's lane entries and the shared rules pointer. Delivered inline, not as a pointer, because it is small and typed and the agent should not need to open a file.
- **Every full wake and every handoff or switch-back brief** carries one fixed line and one object:

  ```text
  Project policy: a person set projectPolicy for this project. Follow it and copy it verbatim into every lane brief; stricter repository instructions still apply. It grants nothing.
  ```

  ```json
  "projectPolicy": {"project": "example-app", "revision": "3f9c2a1b", "push": "batched", "batchHours": 4, "merge": "person", "productionDeploy": "person", "paidCalls": "ask"}
  ```

- **Size:** the line is 179 bytes; the object is 172 bytes with all four set and 103 with push only. A full wake grows by about **350 bytes** with all four, **280** with push only, and **0** with none. With `prompt_goal_on_change`, the short unchanged-goal sends carry nothing new; a policy revision counts as a change and triggers one full send.
- **Lanes:** looptender does not create ordinary lanes, so it cannot put the policy in their briefs; the wake line asks the coordinator to copy it verbatim. Two things make that less fragile: `lanes spawn` composes a Looptender lane's brief itself and appends the same line and object; and any lane on any harness can run `looptender project policy show --project example-app --json`, which reads only `policy.json` and the confirmation record.
- **Not delivered:** to reports, webhooks, Telegram or notifications. The values are not secret, but a project's policies are a person's settings, not status.

## 4. What looptender does with it

Looptender never edits, commits to, pushes or merges repositories, never changes hosting settings, never reads transcript text to decide anything, and does not infer a policy from detecting a host. So:

| Policy | What it is | Structural check |
| --- | --- | --- |
| Push cadence | Advice to agents, plus a partial check | **Partly.** For a loop with `pr_backlog` configured on github.com, the cached open-pull-request reads already include each pull request's head commit. A head commit that changes is a push. Under `on_request`, any change the person did not ask for is a mismatch. Under `batched`, more than one push per project in the batch window is a mismatch. Looptender cannot tell a person's push from an agent's, does not see pushes to branches without a pull request, and does not see pushes in repositories with no `pr_backlog`; Studio says so next to the check. |
| Who merges | Advice | **No.** A merged pull request is observable, but agents usually run under the person's own `gh` login, so "who merged" cannot be told apart. |
| Production deploys | Advice | **No.** It would need a hosting provider's API, which looptender does not read. |
| Paid external calls | Advice | **No.** Looptender sees no spending. |

**On a mismatch, it flags and never acts.** The project page and `status` show a fact such as `pushes: 6 in the last 4 h on example-app (policy: batched, once per 4 h)`. Looptender sets no hold, sends no extra wake, does not message any lane, and changes no remote or hosting setting. Whether the next ordinary wake should also carry the observed fact as one line is left out of this proposal; it can be added later without changing the store.

A policy never grants anything. `merge: agent_after_checks` does not authorize a merge the repository's own rules forbid; the stricter of the two applies, and the wake line says so.

## 5. The setup question

Asked in `init` and in Studio's new-loop form, only when the project has no push policy and the repository has a Git remote:

```text
How should agents push to example-app?

On a hosted project, a push can start a build and deploy by itself,
with no deploy command, and each one uses your host's build minutes
or deployment quota. Agents working in parallel push more often.

  1. Every change, as each pull request is updated (today's behaviour)
  2. Batched: commit locally, push at most once every 4 hours
  3. Only when you ask

You can change this later on the project's page in Studio.
Choose 1, 2 or 3 [1]:
```

Piped answers follow #1060's rules: an unusable answer stops setup at that question with nothing written.

## 6. Questions for the owner

1. **The set.** Build the four-member store (push, who merges, production deploys, paid calls) but ask only push cadence during setup; or push cadence only. *Recommended: four in the store, one question during setup.*
2. **Secrets and environment files.** Leave them out of the set and show the harness's own deny settings on the project page for the person to add; or add a `never`/`allowed` policy delivered as advice. *Recommended: leave out; the harness enforces it and looptender cannot.*
3. **The setup default.** `per_change` (today's behaviour, nothing changes on Enter) or no default (the person must pick). *Recommended: `per_change`, with the question's wording doing the warning.*
4. **What batched means.** A time window (at most one push per project every *N* hours, default 4), which looptender can check; or "when the coordinator judges the batch ready", which it cannot. *Recommended: the window.*
5. **Paid calls.** Yes/ask only; or also an optional daily ceiling delivered as advice. *Recommended: yes/ask only in v0.6.0; add a ceiling only when something can measure spending.*

### Release fit

v0.6.0, with onboarding. It adds at most one conditional question to the four-question `init`, asked once per project, so every later loop on the project still sees four. The pieces are independent: the store and `project policy` commands first; wake delivery second (covered by byte-for-byte tests that a project with no policy sends the same wake); the Studio project page and setup question third; the push check last, because it depends on `pr_backlog` being configured.
