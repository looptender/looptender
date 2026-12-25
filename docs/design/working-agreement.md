# A project's working agreement, asked by looptender

Status: **decided; first slice and delivery built** ([how it works](../working-agreement.md): `agreement.json` with the Standard and Local only presets, and the two setup questions). On 2026-12-13 the Looptender coordinator decided the five questions in section 7 as recommended, acting under the owner's away authority of 2026-12-12. The owner can reverse any of them on return. Shared rule 13 and rule 1 are not edited: the wording this document proposes for them stays a proposal for the owner.

The first slice is built, from v0.6.0: `agreement.json`, its confirmation digest, `looptender project agreement show` and `set`, and the two questions in `looptender init`, with the Standard and Local only presets. Delivery to the coordinator's wake and to Looptender lanes is built too, from v0.6.0, with three differences from section 5: it carries the items as text, the rendering a coordinator started from Studio already gets, instead of a JSON object; a loop without `prompt_goal` gets it in every wake; and the resolved lane route is not sent ([how it is delivered](../working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes)). Hands-off, `loosen` and `tighten`, per-item answers, Studio's Project page and the `PROJECT.md` rendering are not built. Target: v0.6.0, with the onboarding work.

## Why

A coordinator's lanes each pushed a pull request, and on a hosted project every push started a preview deployment by itself. Nobody had told the agents that pushes cost anything there. The person then asked that project for occasional, batched pushes. The owner, 2026-12-12: "thsi should be something looptender is conscious of on vercel projects im not sure how we should integrate this tbh to be like a questoion or something in studio etc".

The same day the owner approved a first-start checklist for coordinators (shared rule 13, on trial). Its step 5 is a **working agreement**, written to `PROJECT.md` in project memory and copied into every lane brief. Each line is marked "person", "project rules" or "default", and restrictive defaults hold until the person answers. The owner also said yes to looptender asking these questions itself, at setup and in Studio, in v0.6.0, so that an agent cannot skip them. Until that is built, the agent asks in chat. On defaults, the owner said: "we need ot porpose good defaults so users can click thru quickly".

This document designs all of that:

- what looptender asks, and what clicking straight through gives;
- where the answers are stored, and how they reach the coordinator and every lane;
- how a person loosens one item later;
- what looptender can check, and what it only delivers.

Outside research the owner ran on 2026-12-12 is cited with its own labels: **[P]** primary, **[S]** secondary, **[V]** vendor. Where it could not verify something, this document says so.

## 1. What already carries a person's standing rules

| Channel | Where it is defined | What reaches the agent | What looptender can enforce |
| --- | --- | --- | --- |
| **Standing wake policy** | [setup.md, standing wake policy](../setup.md#standing-wake-policy) | Fixed guidance above `Task:` in every wake, versioned with the build (version 17 in source) | Nothing. Its wording is the same for every project (one paragraph is left out for a loop with no children), so it cannot carry one project's rules. |
| **Model policy** (`loop.model_policy`) | [configuration.md, model_policy](../configuration.md#model_policy), [design](model-effort-policy.md) | With `prompt_goal`, the `lanes` entries, and one line asking the coordinator to start lanes on them | The commands that choose a model refuse a choice outside it. Lanes that a coordinator starts are only counted, never refused. It is per loop, not per project. |
| **Decisions record** (`decisions set`) | [decisions-record.md](../decisions-record.md) | A pointer in every full `prompt_goal` wake and handoff brief | Nothing about its content. Supervision only `lstat`s the file. Agents write it. |
| **Shared rules record** (`shared-rules set`) | [shared-rules-record.md](../shared-rules-record.md) | A pointer, and "read it in full before choosing work" | Nothing about its content. It covers every project, so it cannot say "this project batches pushes". The first-start checklist reaches agents this way today. |
| **Project memory directory** (`memory-dir set`, Cortex) | [project-work.md](../project-work.md#project-scoped-memory-directory-and-migration), [cortex-recall.md](../cortex-recall.md#cortex-first-in-wakes) | A Cortex-first line and the directory pointer. `cortex recall` reads it, read-only. | Nothing. It is free text that agents write, so an agreement kept only there is as editable by an agent as by the person. Supervision never opens it. |
| **Lane briefs** | [coordinating-lanes.md](../coordinating-lanes.md#where-the-text-lives) | Whatever the coordinator writes | Nothing. A rule reaches a lane only if the coordinator remembers it. `lanes spawn` composes a Looptender lane's brief from the coordinator's handoff file. |
| **Repository instructions** (`AGENTS.md`, `CLAUDE.md`) | Each repository | Read by the agent's harness | Nothing. They live in a checkout an agent can edit, and everyone who clones the repository shares them. That makes them the wrong place for one person's quota or spending choices, but often the right place for merge rules. |
| **Harness permission settings** (permission modes, sandbox, network) | Each agent's own tool | They decide what the agent can do | They are enforced, by the harness. looptender must not change them; a person sets them. |
| **Loop limits** (`deadline`, `max_sends`, `no_progress_timeout`) | [configuration.md, limits](../configuration.md#limits) | Nothing; they act on the loop | They are enforced. They are looptender's only time caps, and they bound the loop, not the agent's spending. |
| **PR backlog** (`loop.pr_backlog`) | [pr-backlog.md](../pr-backlog.md) | Cached, structured GitHub facts in an ordinary wake | It reads open pull requests through `gh` on github.com, and enforces nothing. |

What is missing is a record of the person's answers that is:

- given once per project, and kept outside every repository;
- changeable only by a person;
- carried by every loop on the project;
- deliverable by a supervisor without opening a memory file.

## 2. The items

Rule 13 names five items: goal, pushing, merging, spending and outside changes, and privacy. The defaults research suggests three changes, and this proposal takes two of them.

- **Merge spending and privacy into one item: "outside the project". Taken.** The two share the same default ("nothing") and the same enforcement point, the harness's network and credentials settings. Shown as one item with its lines visible (paid calls, production, credentials, publishing or copying to another project, network), the person still sees each concern. What is lost is the ability to answer them with two separate one-word choices. Loosening works per line (section 4), so the loss is small.
- **Make the goal optional. Taken.** The goal is not a safety setting. A goal the person must type will be filled with filler text, and a pre-filled one makes supervision meaningless. GOV.UK advises against pre-selecting answers to questions the service cannot answer itself [P]. A skipped goal does not stop work. Under rule 13 the agent takes it from the project's existing plan, or asks in its first report, and works meanwhile.
- **Merge pushing and merging into "branch and merge rules". Not taken.** The two have different costs and different owners. Pushing spends a host's build quota. Merging is authority over the default branch. The most common loosening changes one without the other: "push each pull request, but I still merge". Merged into one item, that would need a sub-choice anyway.

So the agreement has an optional **goal** and four items: **pushing**, **merging**, **outside the project** and **lanes**. Lanes is not one of rule 13's five. It was added after a coordinator on one provider started lanes on another (section 3a). This changes rule 13's wording at its next revision; owner question 2.

| Item | Values | Pre-selected (Standard preset) |
| --- | --- | --- |
| **Goal** (optional) | The person's words (at most 300 bytes), and **done when**: how we will know, including the command that proves it (at most 200 bytes) | Empty, with "decide later" |
| **Pushing** | `batched`: commit locally on the agent's own branch, and push at most once every *N* hours per project (default 4). `per_change`: push as each pull request changes. `on_request`: push only when a person asks. Optionally, a build-skip convention the person states (at most 120 bytes). | `batched`, 4 hours |
| **Merging** | `person`, or `agent_after_checks`: an agent may merge once every check has passed on the current head against its base and no review finding is open | `person` |
| **Outside the project** | One value per line: **paid calls** (`none`, `ask`, `allowed` with a stated daily amount, as advice); **production** (`none`, `ask`); **credentials and secrets** (`none`, `named`, listing which); **publishing or copying to another project** (`none`, `ask`); **network** (the default set below, or `provider_only`) | Every line `none`; network is the default set |
| **Lanes** | `follow_coordinator`: lanes use the provider of the route the coordinator is on now, at the model and effort the coordinator chooses within `model_policy`. Or a named route: provider, model and effort, for example `claude-code`, `example-model-large`, `medium`. Or `none`: the coordinator starts no lanes. | `follow_coordinator`. Presets do not change it. |

**Definition of done goes inside the goal**, as rule 13 says. It is the goal's own acceptance test, not a permission. The first-session research (section D) found it only in guidance on instruction files [S], not in incidents. As a separate item, it would be one more question about something that has no meaning apart from the goal.

### Checked against what outside sources ask

The first-session research (section D) found three recurring themes. It notes that sources on scoping autonomy are thin.

- **Permission and approval posture.** Sources: the Claude Code permission modes docs [P], a Codex comparison [S], autonomy-level summaries [S]. In the agreement this is covered by merging and outside the project. The harness permission mode itself is the person's setting in their tool, and looptender does not change it.
- **Production kept separate from development.** This is the production line, with a default of `none`. One documented incident supports it: an agent deleted a production database during a declared code freeze, in July 2025 (press report and the AI Incident Database [S]). Afterwards, that vendor announced separate development and production databases, and a planning-only mode [S].
- **Time or spend caps.** Spend is the paid-calls line. Time caps already exist as loop limits.
- **Not added.** Where to escalate appears only in guidance [P]. Looptender's holds and Studio's Needs you list already cover it.

No primary-documented incident was found for leaked secrets, runaway spend, unreviewed merges or data sent to third parties. Those defaults rest on secure-by-default guidance and the owner's choice, not on incident evidence.

### What "nothing leaves the project" means, worded so it is true

The model provider is already an outside party: every turn sends project text to it. The line therefore says:

> **Outside the project:** project content goes only to the model provider you already use, the project's own Git remote (as the pushing rule allows), and package registries for installs and tests. No paid calls, no production changes, no credentials or secrets read, nothing published or copied to another project.

### What the default network allows

A total ban on outside access blocks package installs and tests, which pushes people to switch the restriction off entirely. One harness ships default allowlists for common package managers [P/S]. The default set is therefore:

- the model provider;
- the project's Git remote;
- the package registries the project's own manifests use, for installs and tests.

Everything else is `ask`. `provider_only` is the stricter choice, for client work.

This is **advice delivered to agents**. The enforcement is the harness's own sandbox and network settings. Some harnesses block network by default (Codex `network_access` off, per secondary sources [S]; Grok Build's sandbox [P]), and there the person must allow registries in the harness. looptender does not change that setting. The project page shows where it is.

## 3a. Lanes: which provider they use

A coordinator on Codex started lanes on Claude Code, because shared rule 1 named one Claude Code model for every lane. The owner, 2026-12-12: "hmmm this is a gap", and "if it doest this outside bb its a problem". Rule 1 (revision 17) now says that lanes follow their coordinator's provider by default, and that a different lane provider is the owner's choice for that project. This item makes that choice a recorded setting instead of a line in a brief.

- **Default: `follow_coordinator`.** A coordinator does not spend a second provider's subscription unless a person chose it. The value is resolved from the loop's current route at every full wake, so it follows the coordinator through a handoff to another provider. The wake carries both the setting and the resolved route: `"lanes": {"value": "follow_coordinator", "resolved": {"provider": "codex", "model": "example-model-large", "effort": "medium"}}`.
- **Shown.** The Project page shows "Lanes: follow the coordinator (now Codex · example-model-large · medium)", or the named route with "chosen by you". It is listed with the other items under every preset. It is not a setup question: it appears among the items under "Change one item".
- **Off BB.** looptender can start lanes itself only through [`lanes spawn`](../native-lanes.md), which today runs routes with `adapter: claude` only. So:
  - A headless Claude Code coordinator under `follow_coordinator` spawns lanes on its own Claude Code routes, as today.
  - A headless Codex coordinator under `follow_coordinator` has **no lanes**. Codex native lanes are not built. The wake says so in one fixed line ("lanes: none available for this coordinator's provider; work in this session"), so the coordinator never falls back to another provider by itself.
  - If the person names a Claude Code route as the lane route, a Codex coordinator off BB may spawn lanes on it, because that is the person's choice.
- **On BB.** BB starts lanes on any provider it has, so the item is advice there, as it is for every coordinator-started lane.
- **Relation to `model_policy`.** `model_policy` is per loop, and lists what is *allowed*. This item is per project, and says what lanes *should use*. A named lane route outside the loop's `model_policy` `lanes` entries is refused when it is set, with the same message the model-choosing commands give.
- **What looptender checks.** It does three things:
  - **Enforces it for its own lanes:** `lanes spawn` refuses a route whose provider differs from the item, resolved at that moment. This is the one place in the agreement where looptender's own action is refused.
  - **Counts BB lanes:** for BB lanes, with `bb.children.record_models` on, `status` and the Project page count lanes on record outside the item. That is a flag, never an action.
  - **Leaves existing lanes alone:** they are never stopped or moved.

Proposed rule 1 wording, for when this is built. It replaces the sentence "A different lane provider is a choice the owner makes for that project, and every coordinator brief states in one line which provider and model its lanes use":

> A different lane provider is the owner's choice for that project, recorded as the Lanes item of the project's working agreement and shown in Studio. Every coordinator brief states in one line which provider and model its lanes use, and where that came from (the agreement, or following the coordinator). Off BB, a coordinator starts lanes only with `looptender lanes spawn`, and only on the provider the agreement allows. Where none is available, it works without lanes rather than starting them on another provider.

## 3. Pushing: three different things a person may want

The first-session research (section E) covered five hosts:

- **Own pages read [P]:** Vercel, Cloudflare Pages, Render, GitHub Actions. Netlify's were not read.
- **Builds by default:** on every host surveyed, a push or a pull request builds by default.
- **Skip controls exist on every host:** an ignored-build step, commit-message skip tags, pull-request labels or titles, build filters, or a setting that turns previews off or makes them manual.
- **A skipped build can still count:** on one host, per a community answer [S], a skipped build still counts toward the daily cap.
- **Unresolved:** whether one host's paid cap is per day or per month; Netlify's official limits; Cloudflare's skip keywords from its own page; GitHub's own skip-ci and draft behaviour.

So "fewer deployments" can mean three things, with different owners:

| What the person wants | Who can do it | What the agreement records |
| --- | --- | --- |
| **Fewer pushes** | The agent alone: commit locally, push in batches | The pushing value |
| **Pushes that skip the build** | The agent, by following a convention the host supports | The optional **skip convention**, as text. Either the person states it, or the person chooses "as the project's rules say" and the agent takes it from the repository's own instructions. looptender never detects the host and never chooses a convention. The question says that some hosts count a skipped build anyway. |
| **Previews off or manual** | Only the person, in the host's settings | Nothing. It is a hosting setting, which looptender never changes and no agent should. The question tells the person it exists. |

### Batch by default, always

Rule 13 says to batch "if a push has effects". That depends on knowing whether a push has effects, and looptender does not detect hosts. An agent can guess from hosting configuration files, but a deploy hook configured on the host's side leaves no trace in the repository.

**Recommendation: batch by default, always, and make "each pull request" the loosened choice** (owner question 3).

- **What it costs:** slower feedback from checks on projects where a push costs nothing. A 4-hour window delays continuous integration on a lane's branch by up to 4 hours.
- **Why that is acceptable:** loosening is one action (section 4), and a person who knows a push is free makes it once.
- **The other way round:** a wrong guess costs deployments and build quota the person did not choose to spend.

A second-hand report says agents commit after almost every step, and that pushes on one large host rose several-fold [S]. That is background, not evidence for any number here.

## 4. Presets, the form, and loosening later

### Three presets

No study compares presets with separate questions; the research found none. Tools that offer named modes do so as presets: Claude Code's permission modes [P/V], Grok Build's run modes [P/S], and Kiro's two modes [S]. The form offers three presets, with the items always visible and individually changeable underneath.

| | **Standard** (pre-selected) | **Local only** | **Hands-off** |
| --- | --- | --- | --- |
| Where agents act | In the workspace, on their own branch | In the workspace, on their own branch | In the workspace, on their own branch |
| Pushing | `batched`, 4 hours | `on_request` | `per_change` |
| Merging | `person` | `person` | `agent_after_checks` |
| Paid calls | `none` | `none` | `allowed`, with a daily amount the person types (no default amount) |
| Production | `none` | `none` | `none` |
| Credentials and secrets | `none` | `none` | `none` |
| Publishing, other projects | `none` | `none` | `none` |
| Network | provider, remote, registries | `provider_only` | provider, remote, registries |
| Expiry | none | none | **Required**: a date, or the end of the loop's current task. It reverts to Standard. |
| For | Most projects | Client or private work where nothing should leave the machine until asked | A person who wants speed for a stretch of time |

**Why the pre-selected preset is not read-only.** The research's "Cautious" candidate (read-only until a goal is set) would contradict rule 13, which says a coordinator starts work under the defaults without waiting. The owner chose that after correcting coordinators for waiting, twice. Standard lets work start. Agents edit, build, test and commit on their own branch, and nothing they do reaches the default branch, a host, production or a bill without the person. A person who wants nothing to leave the machine chooses Local only, which still lets work start.

Hands-off never includes production or credentials. Those are loosened one line at a time, by name, and always with an expiry.

### Pre-selection without rubber-stamping

The research gives two pieces of guidance that pull in different directions:

- **Don't pre-select.** GOV.UK advises against pre-selecting answers, because people miss the question or submit the wrong answer [P].
- **Defaults are fine for current state.** A GOV.UK design-system discussion [S], and the UK intelligence-community design system [P], allow a default for settings that show current state, or to speed completion.

Prompt fatigue is also reported. Users approved about 93 to 97 percent of permission prompts, per vendor-reported figures relayed by press, which conflict and are unverified [S]. Defaults also make people less attentive [P, snippet only].

The form follows from that:

- **The pre-selection is the current state, and it is the safe one.** The form says "This project's agreement: Standard". Clicking through confirms Standard, which is a state where nothing irreversible or costly happens without the person. Clicking through can never loosen anything.
- **Anything looser takes a deliberate action.** Choosing Hands-off, or loosening one line, opens a second step. That step lists in plain words what becomes looser, and asks for the expiry. Its confirm button names the change ("Let agents merge after checks, until 2030-01-09"), not "OK".
- **The goal is not pre-filled.** It has "decide later", because looptender cannot answer it.
- **Secure-by-default guidance agrees.** CISA and NSA say a person should be made "acutely aware" when they deviate from the secure baseline [P]. The EDPB says widening by default should need the person's action [P].

Clicking through therefore takes one Enter (the preset) and one skip (the goal).

### Loosening one item later

Loosening is one action per item or line in Studio's Project page, or `looptender project agreement loosen --item merging --value agent_after_checks --until 2030-01-09` from a person's terminal. The nearest prior art is cloud just-in-time access: request, approve, a set window, automatic revocation [P]. The research found no published pattern for a one-click loosening that expires when a task ends, so that part is new.

- **Shown as loosened.** The Project page and `status` mark the line "loosened until …", with what it reverts to. The wake object lists it under `loosened`.
- **Expiry by time** for every line, with a default per line: pushing 7 days, merging 24 hours, paid calls 24 hours, production and credentials 4 hours.
- **Expiry by task** where looptender can tell structurally that a task ended: the loop completes, or a pull request bound with `delivery track` is merged or closed. Never by reading prose.
- **On expiry**, looptender writes the reverted state as a new revision, and the next full wake carries it. No hold, and nothing sent outside an ordinary wake.
- **Production and credentials** cannot be loosened without an expiry, and only by naming what is allowed (which environment, which secret).
- **A person only**, with the same session rule as below. An agent may **ask** for a loosening: it appears in Needs you as an approval request, built on the existing handoff approvals ([approvals](../studio-api.md#approvals)). It is never granted by the agent, and it expires unanswered.

### Inference may tighten, never loosen, and only by asking

looptender never detects a host and never infers a policy. Where it already has, or is explicitly given, a structural fact that argues for something stricter, it may **offer** the stricter value in Needs you. It never applies the stricter value itself, and it never uses a fact to loosen. Examples of such facts are a default branch that requires reviews, or a repository marked private, read through `gh` only on a loop with `pr_backlog`. For instance: "example-app's default branch requires a review before merging. Keep merging as person?" The absence of a fact never loosens anything: an unprotected branch does not make agent merges acceptable.

The research found no study of tools inferring policy wrongly. It labels "tighten, never loosen" as its own inference, consistent with secure-by-default guidance, not a sourced rule. One related failure is documented: Dependabot auto-merge triggered main-branch workflows and deployed unintentionally [S].

## 5. Storage, setup surfaces and delivery

### The project, and the five memory files

A project is a registered Cortex project: the slug in `<Cortex root>/registry.json` ([where Cortex lives](../project-work.md#where-cortex-lives)). A loop belongs to a project through its existing `memory-dir` binding, so no new loop configuration key is needed. A loop with no memory directory gets no agreement, and `status` says so.

**`cortex init` creates the five standard files** for a new project, in `<Cortex root>/<slug>/memory/` and never in a repository, with exactly the names rule 13 uses:

| File | What `cortex init` writes |
| --- | --- |
| `MEMORY.md` | The index: one line pointing to each of the other four |
| `PROJECT.md` | Empty headings for what it is, repositories, stage and boundaries, for the agent's assessment, and a **Working agreement** section rendered from the answers |
| `coordinator-takeover.md` | A Current block with an empty coordinator field |
| `coordinator/WORK.md` | Headings for assessment, plan and progress |
| `coordinator/DECISIONS.md` | A heading only |

`cortex init` writes headings only, and generates no content: rule 13 forbids a generated overview of the code, and looptender does not read the repository. It never overwrites a file. On a project that already has memory, it creates nothing, and lists which standard names are missing. Existing projects move to these names at their next handoff, by their own coordinator, with no bulk rewrite (rule 13).

Whether a project has "started" is decided from whether these files and the agreement's fields exist, never from their prose. Studio shows it. The wake policy can carry one line while it is missing: "this project has no start record; do the first-start checklist".

### Storage

- **The canonical record is `<Cortex root>/<slug>/agreement.json`**, beside `memory/` and not inside it, with permissions `0600`. It holds:
  - the preset;
  - each item and line, with its value and source (`person`, `preset`, `project rules`);
  - each loosening, with its expiry;
  - who answered, and when.

  Supervision reads this file, which is looptender's own. It still never opens a memory file.
- **`PROJECT.md`'s Working agreement section is a rendering of that record.** looptender writes it between two fixed markers, one line per item, for example `Pushing: batched, at most once every 4 hours (Standard preset, 2030-01-05)`. Agents and the person read it as part of project memory.
- **Agents fill in only what the project's rules answer.** When the person chose "as the project's rules say", the agent writes what the rules say, citing the file, in its own section of `PROJECT.md` below the markers. It never edits inside them. Studio shows those lines for the person to accept, and an acceptance makes the line a person's answer.
- **Edits outside a person's review are detected, not prevented.** An agent on the same OS account can write any file the person can. looptender keeps the digest of `agreement.json` as a person last confirmed it, with who and when, in its per-user state directory ([per-user directories](../configuration.md#per-user-directories)). If `agreement.json` differs from that digest:
  - wakes carry no values, only `"workingAgreementUnusable": "changed outside a person's review"`;
  - Studio asks the person to confirm or restore the record.

  An expiry that looptender itself applies updates the digest.

### Who may change it

Only a person, under the rule Studio already applies to resume and archive ([Studio changes](../studio-api.md#changes)):

- **CLI.** `looptender project agreement set`, `loosen` and `tighten` run from an ordinary terminal. They are refused from a BB thread, a supervised session or anything a supervisor started, as `client resume` is. `project agreement show` is read-only and allowed from anywhere, including lanes.
- **Studio.** Two-step prepare and confirm, from a local session a person opened with `--allow-changes`.
  - **Refused:** controls-only, read-only, BB-thread, supervised-loop and remote sessions get `403`.
  - **Remote sessions** can see the agreement, and can tighten it, as they can pause and stop. They cannot loosen it.

### Where it is asked

- **`cortex init` and `looptender init` (terminal).** For the first loop on a project with no agreement, setup adds two questions: the preset (Enter takes Standard), and the goal (Enter is "decide later"). The four-question wizard ([#1060](https://github.com/looptender/looptender/pull/1060)) becomes six for that first loop, and stays at four for every later loop on the project. A person who wants another preset, or to change one item, types its number. The items are printed under the preset, so they are always visible.
- **`init --non-interactive --json`** (the BB plugin's Add to Looptender and Continue setups) takes:
  - `--agreement-preset`, `--goal` and `--done-when`;
  - per-item flags for the items.

  When none is given, nothing is set and the preview reports `workingAgreement: "unset"`, so the plugin can show its own form. The same session refusal applies, so an agent cannot answer for the person through the plugin. Until a person answers, the agreement is "unset", and agents follow rule 13's defaults, which match Standard.
- **Studio.** The new-loop form shows the same preset and goal questions when the project has no agreement. A **Project** page lists each registered project with:
  - its preset and every line, each with its source;
  - loosened lines and their expiries;
  - lines the agent proposed from project rules, waiting for acceptance;
  - which loops use the project;
  - when the agreement was last confirmed, and from where;
  - the push observation in section 6.

  A project still "unset" is listed in Needs you.

### The terminal text

```text
Working agreement for example-app

  1. Standard (recommended)
     Agents work on their own branch and push in batches, at most once
     every 4 hours. You merge. Project content goes only to your model
     provider, the project's Git remote and package registries for
     installs and tests. No paid calls, no production changes, no
     credentials, nothing published or copied to another project.
  2. Local only: the same, but nothing is pushed until you ask, and
     the network is your model provider only.
  3. Hands-off, until a date or the end of the current task: agents
     push each change, merge after every check passes, and may spend
     up to an amount you set. Still no production or credentials.
  4. Change one item.

On a hosted project, a push or pull request can build and deploy by
itself and use your host's build minutes or deployment quota; batching
keeps that down. Turning previews off is a setting in your host that
only you change. You can loosen any item later in Studio, for a time.

Choose 1-4 [1]:

Goal: what should be true when this is done, and the command that
proves it? (Enter to decide later; the agent will ask.)
>
```

Choosing 3 asks for the expiry and the daily amount, and confirms with the change named. Choosing 4 lists the items, each with its current value. The pushing item there also asks for a build-skip convention, with the note that some hosts count a skipped build anyway. Piped answers follow #1060's rules: an unusable answer stops setup at that question, with nothing written.

### How it reaches the coordinator and every lane

- **Channel.** The agreement travels in the `prompt_goal` goal context, the same channel that carries the model policy's lane entries and the shared rules pointer. It is delivered inline, not as a pointer, because it is small and typed.
- **Every full wake and every handoff or switch-back brief** carries one fixed line and one object:

  ```text
  Working agreement: a person set workingAgreement for this project. Follow it and copy it verbatim into every lane brief. Where it and the project's rules differ, the stricter applies. It grants nothing.
  ```

  ```json
  "workingAgreement": {"project": "example-app", "revision": "3f9c2a1b", "preset": "standard",
    "goal": {"text": "Sign-in works on mobile and the checkout flow has tests", "doneWhen": "make test-e2e passes on main", "source": "person"},
    "pushing": {"value": "batched", "batchHours": 4, "skipConvention": "[skip preview] in pull request titles", "source": "person"},
    "merging": {"value": "person", "source": "preset"},
    "outside": {"paidCalls": "none", "production": "none", "credentials": "none", "publish": "none", "network": "model_provider_remote_registries", "source": "preset"},
    "lanes": {"value": "follow_coordinator", "resolved": {"provider": "codex", "model": "example-model-large", "effort": "medium"}, "source": "default"},
    "loosened": [{"item": "pushing", "value": "per_change", "until": "2030-01-06T09:00Z"}]}
  ```

- **Size.**
  - **The fixed line:** 202 bytes.
  - **The object:** about 800 bytes as above, with a goal, a skip convention, the lanes item and one loosening. With the text caps at their limits it reaches about 1,150.
  - **Per full wake:** about **1,000 bytes** typically, and at most about **1,350**.
  - **No change in two cases:** a project with no agreement sends the same wake as today, byte for byte, and so do the short unchanged-goal sends under `prompt_goal_on_change`. A new revision (an answer, a loosening, an expiry) counts as a change and triggers one full send.
- **Lanes.** looptender does not create ordinary lanes, so the wake line asks the coordinator to copy the agreement verbatim. Two things make that less fragile:
  - `lanes spawn` appends the same line and object to a Looptender lane's brief itself;
  - any lane on any harness can run `looptender project agreement show --project example-app --json`, which reads only `agreement.json` and the confirmation record.
- **Not delivered** to reports, webhooks, Telegram or notifications, because the goal is the person's own words.

## 6. What looptender does with it

Looptender:

- never edits, commits to, pushes or merges the repositories its agents work in;
- never changes hosting settings or harness permission settings;
- never reads transcript text to decide anything;
- never reads a repository to form an opinion;
- does not infer a policy from detecting a host.

It asks, records, delivers, expires loosenings, and shows. Item by item:

| Item | What it is | Structural check |
| --- | --- | --- |
| Goal | Advice | **No.** looptender does not run the done-when command. A loop's completion review stays as it is. |
| Pushing | Advice, plus a partial check | **Partly.** For a loop with `pr_backlog` on github.com, the cached open-pull-request reads already include each pull request's head commit, and a head commit that changes means a push. Under `on_request`, every such change is shown for the person to judge; under `batched`, more than one push per project in the window is a mismatch. Studio states the limits beside the check: looptender cannot tell a person's push from an agent's, does not see pushes to branches without a pull request, sees nothing where `pr_backlog` is not configured, and does not see whether a build ran. |
| Merging | Advice | **No.** A merged pull request is observable, but agents usually run under the person's own `gh` login, so who merged cannot be told apart. |
| Outside the project | Advice | **No.** It would need hosting, billing or network data that looptender does not read. The harness's sandbox is the enforcement. |
| Lanes | Advice, and enforced for looptender's own lanes | **Yes for `lanes spawn`:** it refuses a route on another provider. **Partly on BB:** lanes on record are counted against it, with `bb.children.record_models`. |
| Loosenings | Recorded and expired by looptender | **Yes, for expiry:** looptender applies expiry by time, or by a structural end of task, itself. |

**On a mismatch, looptender flags and never acts.** The Project page and `status` show a fact, such as `pushes: 6 in the last 4 h on example-app (agreement: batched, once per 4 h)`. It does not:

- set a hold;
- send an extra wake;
- message any lane;
- change any remote or hosting setting.

The agreement grants nothing. `merging: agent_after_checks` does not authorize a merge the repository's own rules forbid. Where the two differ, the stricter applies, and the wake line says so.

## 7. Questions for the owner

**Decided 2026-12-13** by the Looptender coordinator, under the owner's away authority of 2026-12-12, all as recommended:

1. Yes.
2. Yes.
3. Always.
4. Ask in `init`.
5. Yes.

The owner can reverse any of these on return. The questions and recommendations are kept below as they were put.

1. **Presets.** Three presets (Standard pre-selected, Local only, Hands-off with a required expiry), with every item visible and changeable underneath. *Recommended: yes. Clicking through lands on Standard, which lets work start and cannot loosen anything.*
2. **Fewer items.** Merge spending and privacy into "outside the project", make the goal optional, and keep pushing and merging separate. Rule 13's wording changes at its next revision. *Recommended: yes.*
3. **Batching.** Batch by default always, with "each pull request" as a loosening, instead of rule 13's "batch if a push has effects". *Recommended: always. looptender cannot know whether a push has effects, and a wrong guess spends quota.*
4. **Where the terminal asks.** Two added questions (preset, goal) for the first loop on a new project, so six instead of four, once per project. The alternative leaves them to Studio's Needs you list. *Recommended: in `init`. Needs you can be skipped by never opening Studio. Agents run on Standard meanwhile either way.*
5. **Loosening.** Loosening is per line with a required expiry: time for every line, end of task where it is structural. Agents may request a loosening, and only a person grants it. *Recommended: yes, with the default expiries in section 4.*

Recommendations without a question, open to the owner's correction:

- **Storage.** looptender's own `agreement.json`, rendered into `PROJECT.md` between markers, so that supervision never opens memory files.
- **Batched.** The window is 4 hours.
- **Build-skip conventions.** Recorded only when the person states them, never inferred.
- **Lanes.** The default is `follow_coordinator`, as rule 1 revision 17 already decided. A named lane route is set per project. Off BB, a coordinator with no lane route on its provider works without lanes. The proposed rule 1 wording is in section 3a.

### Release fit

v0.6.0, with onboarding, in four independent pieces:

1. `cortex init`'s five files, the preset and goal questions, `agreement.json`, and the `project agreement` commands.
2. Wake and brief delivery, with byte-for-byte tests that a project with no agreement sends the same wake as before.
3. Studio's Project page, the new-loop form, loosening with expiry, and the Needs you items.
4. The push check and the tightening offers, last, because they depend on `pr_backlog`.

Until piece 1 is installed, the coordinator asks in chat, as rule 13 says. It offers Standard as the answer to accept.
