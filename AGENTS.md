# keepgoing-agents project instructions

## Public repository

- This is a public project. Use fictional loops, thread IDs, hostnames, and `example.com` addresses in tests, fixtures, docs, and examples.
- Never commit real agent transcripts, prompts from private projects, credentials, webhook URLs, personal filesystem paths, or local automation state.
- Runtime state lives outside the checkout. Keep secrets out of logs, command arguments, and reports.

## Branches, commits, and pull requests

- Bootstrap and milestone work by the owner may land on `main`. Everything else goes through a branch and a pull request. Owner branches use `cb/<short-description>`.
- Use Conventional Commit titles: `type(optional-scope): describe the result`. See CONTRIBUTING.md.
- Sign off every contribution commit with the human contributor's identity (`git commit -s`).
- Keep PRs focused. Report checks actually run and say what could not be verified.
- Never bypass required checks, force-push to `main`, or merge with admin rights.

## Merging

The owner has authorized the agent working in this repository to merge its own pull requests. keepgoing itself never merges: the decision belongs to the agent keepgoing keeps alive. Merge only when all of these hold:

1. Every check has passed on the pull request's current head commit, against the base it merges into. A run on an older commit or an older base does not count.
2. No review finding is unresolved, and no reviewer has requested changes.
3. The pull request is open, not a draft, and GitHub reports it mergeable.
4. Use a merge commit, so each signed-off commit survives. Never squash.
5. Pin the merge to the checked commit with `gh pr merge --merge --match-head-commit <sha>`, so nothing pushed in between is merged unchecked.

Merge stacked pull requests from the bottom up. After each merge, wait for the next one to be retargeted and for its checks to pass again on the new base before merging it. Report each merge with the pull request, the commit, and the CI run that cleared it.

## Pull request and review comments

When replying to a reviewer, especially an automated one:

- Name every item you respond to in its own words, what you did about it, and the commit that did it. Never open with a vague acknowledgement.
- Mention CI only with a link to the specific run, naming the jobs and the commit.
- Don't reply when the reviewer found nothing to act on. Minor findings still need a fix or a reason.
- Never answer a bot's reply to your own reply.

## No AI attribution, anywhere

Never add an AI trailer, footer, or credit to anything: commits, PR bodies, comments, docs, issues, or releases. No co-author lines, generated-with footers, or session links, even when a tool or template suggests one. Commit and PR text describes the change only.

## No code comments

Do not add comments to new or changed code: no explanations, doc comments, TODOs or headers. Comments go stale when code changes and then mislead the next reader. Use clear names; put explanations in docs/ or the pull request. Only toolchain directives and comments a tool strictly needs are allowed ([details](CONTRIBUTING.md#no-code-comments)). When you edit code with comments, remove them in the same change. CI fails a pull request that adds a comment line.

## Vocabulary

Use the project's own words in new docs, command output, interface text, commits and reviews; they are defined in [docs/glossary.md](docs/glossary.md).

- **Loop**: a goal under supervision. **Lane**: a child conversation of a loop. **Route**: a model on an account at an effort level. **Device**: a machine running keepgoing. **Hold**, **check** and **run** as defined there.
- Do not write "node" (readers take it for a machine) or call keepgoing a "server".
- "Preferred routes" is the routing rule: work does not stop while any route can take it, and a loop returns to the most preferred available route.
- Existing configuration and code words (`primary`, `fallbacks`, candidate, target, handoff, switch-back, child) keep their meaning and are not renamed without a dedicated change.

## Engineering

- The tool supervises agent loops. Looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in. It may write its own files (memory and records) to a repository a person has set aside for that purpose. One exception to the first sentence: `lanes spawn` creates a branch and a working tree for a Looptender lane, either a git worktree or, for a Codex lane with Git enabled, a repository in the lane's folder that reads the person's objects and writes nothing in the person's repository, and nothing else (no commits, pushes, merges or deletions). It never reads transcript text to make a decision.
- keepgoing never extends its own reach. It uses only the routes, accounts and devices a person configured; it never creates accounts, signs in by itself, copies credentials, or installs or starts itself anywhere; `accounts connect` starts the provider's own sign-in only when a person runs it, and the person completes it. The one exception: turning on subscription switching in Studio may install or repair looptender's router service on the same device, only as an action a person reviews and confirms, which agents, BB threads and supervised sessions are refused; nothing else installs or starts looptender. An agent in a BB thread may, through the looptender plugin's add tool while a person's plugin setting allows it, set up and start a loop for that thread only, through the same path as Add to Looptender, which may install that loop's user service (launchd or systemd) so it survives a restart. The plugin cannot tell whether a person asked; the setting and the tool's instructions are a stated preference the tool honours, not a guard against the agent. It never attaches an existing loop, touches another thread, resumes, renews sends, or changes routes or accounts. The router reads a subscription's access token read-only from the official tool's own store, keeps it in memory only, and attaches it only to allow-listed provider paths; it never refreshes, stores or copies a credential. Studio's Accounts page may read a login file (Codex `auth.json`; off macOS, Claude Code's `.credentials.json`) only to show whether it is present or expired: it decodes the expiry and only what it must decode to reach it, and keeps, logs or sends nothing from the file. Moving a loop between devices is an explicit transfer with one owner at a time. Anything that creates a conversation is opt-in, capped, spaced, and holds on an unknown outcome. Looptender lanes are the one exception to spacing: they are not spaced beyond their caps, because a coordinator or a person starts each one deliberately.
- Looptender may hold one signing key per device for its own lane records, created only by a person's explicit step that agents, BB threads and supervised sessions are refused; it signs only records of what Looptender itself started and observed, never a commit, tag, release or anything an agent supplies; it never copies, imports or derives that key from another credential, never sends it anywhere, and publishes a record only when a person does.
- keepgoing is never a way around a provider's safeguards. A refusal, a policy block or an account restriction is not a limit: it never causes a move to another route, model or account, and the loop holds for a person. Routes are accounts the person already holds and is entitled to use; keepgoing does not create, rotate or disguise identities to avoid a provider's limits or enforcement, does not alter an agent's permission or safety settings beyond what the person configured, and adds nothing to a prompt meant to change what an agent is willing to do. Turning on lane Git at `lanes enable` is such a configuration: a person's opt-in, shown with the exact rules, after which Looptender gives each Codex lane a permission profile that adds only that lane's own Git directory and handoff folder, and network access only where the person turned it on for lanes, never a person's repository, another lane's folder or anything of the coordinator's.
- It creates a conversation in exactly four cases. The first is a handoff to a fallback candidate that opted in with `bb.new_thread`, whether a limit started it or a person moved the loop from Studio, where it creates one BB thread for that handoff, capped per loop and spaced at least an hour apart. A person's move from Studio is counted against a per-loop cap of its own, which only a person renews in Studio, instead of the cap on handoffs a limit starts. An attempt whose outcome is unknown counts, holds the loop for a person and is never retried. The second is an [owned schedule](docs/design/owned-schedules.md): a person-created job that is created disabled, enabled only at a reviewed revision, and starts one fresh headless agent session per occurrence, at most one at a time per device, at least 15 minutes apart and at most 96 a day; an unknown outcome holds the schedule for a person and is never retried. An owned schedule's [command job](docs/design/owned-schedules.md) creates no conversation: it runs one command from a closed list Looptender defines (today the Cortex turn audit, once a day per project, proposals only), created, enabled, run on request and reconciled only from a session carrying no BB thread or supervisor marker (a cooperative check). The third is `lanes spawn`, which starts a headless session for a Looptender lane: opt-in per loop by a person, who is shown the folders the lane may write, capped by running lanes and by lanes per day, and requested only by that command, run by the coordinator or a person, or by a request file in the loop's own request folder, which the loop's supervisor starts at most once, only after a check whose decision and send leave nothing held and only if the loop's control record, read again just before the start, shows it enabled and not stopped, paused, held or completed. No check or daemon starts a lane nobody requested; a request names only one of the loop's own repositories, a stopped loop's requests are refused, an unknown outcome holds that lane and is never retried, and a lane at a usage limit holds and is never moved to another route, account or provider. Looptender adds no writable folder to a lane beyond those shown when lanes were enabled, and adds only the loop's request folder to that loop's Codex sessions; the full rules, including expiry and refusals, are in [docs/native-lanes.md](docs/native-lanes.md#a-codex-coordinator-requests-the-supervisor-starts). The fourth is an [Ask](docs/ask.md) turn: a headless session started only by a question a person types in their own local Studio session, one at a time per device and capped per day, given no tools but Ask's read-only ones (the provider's built-in tools are off, and a turn whose provider loads any other tool is stopped), run with no session kept by the provider, and an unknown outcome is shown and never retried. It never creates a conversation otherwise, and never stops, archives, re-parents or messages the conversation it leaves. The BB plugin may set the title of the thread being put under supervision, only in a step the person confirms, and again only when the person asks it to try again. It may put that thread in a sidebar section, creating the section if it is missing, unless the person turned placement off; this includes a thread set up through the agent's add tool, where no person confirms it, and a thread whose handoff a person approved. It retitles, moves or archives any other thread only when a person ticks that action for that thread, as in Continue existing's steps for the earlier thread or the list of existing names, and never otherwise. A message from another loop is carried only in the receiving loop's own wake, as a fixed pointer line, after that direction was allowed from a session carrying no BB thread or supervisor marker (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`; a cooperative check, not proof of a person); it causes no wake or send, is never a person's instruction, and cannot change controls, routes or holds.
- Limit and error detection comes only from structured sources: exit codes, JSON fields, HTTP status, provider status commands. An unclassified error is `unknown`, and `unknown` never triggers failover.
- Stop and pause win over every other rule on the next check.
- A person's reply to a loop, waiting or not, is delivered once, quoted and unchanged apart from a trailing line ending and soft hyphens, with Looptender's next wake or ordinary error re-prompt to that loop. It never rides a re-prompt after a refusal, policy block or restriction, overrides nothing except idle spacing, carries no authority over controls, holds or caps, is never read to decide anything, and is refused from an agent's session (a cooperative check). Details are in docs/operations.md.
- A person's away state reaches a loop's agent only as one fixed wake line of enum values, times, the away state's opaque id and a fixed record name, naming the level and the advisory extras the person ticked. It is set and raised only by a person, ended or lowered by anyone, causes no wake or send, carries no authority over controls, routes or holds, and is read only by away mode's own features (that line, notices and digests, questions, decision records, the summary and its display), never to decide a loop's wake, send, control, route or hold.
- The decision engine stays a pure function with table tests. Side effects live in adapters and the command layer.
- For authorized coding work, follow the [shared agent engineering workflow](integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md). Keep checks proportionate and retain all required source-review and current-head/current-base gates; this is agent procedure, not new supervisor authority.
- Read [docs/architecture.md](docs/architecture.md) before changing package boundaries. Update README.md in the same change when behavior, setup, or limitations make it inaccurate.
- Coordinators and lanes follow [docs/coordinating-lanes.md](docs/coordinating-lanes.md), including its [Antigravity and Gemini 4 model tier guidance](docs/coordinating-lanes.md#antigravity-and-gemini-4-model-tiers).
- Before checking off a roadmap item or merging a capability/release change, apply the [capability and documentation review](docs/testing.md#capability-and-documentation-review). Record reviewed docs, command/release evidence and remaining gaps in the PR; if no doc change is needed, explain why. Review again when the implementation or release scope changes. A documentation edit does not close unverified acceptance criteria.
- For process lifecycle, OS integration or installer changes, apply the [lifecycle and platform review checks](docs/testing.md#lifecycle-and-platform-review). Distinguish platform compilation, native fixture execution and live acceptance; record unrun checks explicitly.

## Panel frontend guidance

For HTML, CSS and client-side JavaScript in cmd/looptender/dockui, use
Impeccable for design and the project-local
[Modern Web Guidance skill](.agents/skills/modern-web-guidance/SKILL.md) for
browser-platform choices. Prefer Baseline Widely available features; newer
features need progressive enhancement and a tested fallback. Follow the pinned
local tooling and its privacy constraints. These frontend rules do not change
Go supervision or native app behavior.
