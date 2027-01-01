# The standard route list

**v0.2.0.** A route is a model on an account at an effort level ([glossary](glossary.md)). A loop's routes are its first route (`loop.adapter` and its block) followed by an ordered list of others. That list is either the loop's own [`fallbacks.yaml`](fallbacks.md) or, with `routes: standard`, the person's **standard route list**: one ordered list kept once per user, which every loop that follows it resolves for itself.

What exists in v0.4.0: the list's file format, how a loop follows it, what happens when the list cannot be read or a route is removed while in use, the read side (`looptender routes list`), the commands that change the list (`routes add`, `move`, `remove`, `off`, `on` and `check`), and the commands that make a loop follow it or leave it (`routes follow-standard` and `routes own`, and the offer in `init`). When you keep a list and want your coordinators to hand off to a new conversation on another provider, put a new-conversation route in it and follow the list: `init` offers that first, and offers its own [takeover](setup.md#a-takeover-for-a-bb-loop) only when the list is not followed. Nothing ever creates a list for you.

v0.3.0 also introduced a [standard-route GUI](dock.md#configure-routes-in-the-panel) in a panel started outside BB with changes allowed. It reviews one list operation at a time and enrolls selected loops through separate per-loop saves; it does not change holds, budgets, handoff settings or conversation opt-in. Model lists load only on request and do not establish account access. The browser still uses terminal guidance for custom loop lists; the backend in v0.4.0 supports the bounded [per-loop API](#per-loop-panel-api).

## The file

`routes.yaml` lives in the user configuration directory, in `looptender/routes.yaml` beside the loop registry (`keepgoing/routes.yaml` on a computer where the tool already keeps its files in a `keepgoing` directory from before the rename; see [per-user directories](configuration.md#per-user-directories)), never inside a loop's directory or a repository. `LOOPTENDER_ROUTES_FILE` (an absolute path; also read under its [earlier name](configuration.md#environment-variables), `KEEPGOING_ROUTES_FILE`) names another location; that path is refused inside a Git checkout, because the list names private account directories. The default location is not checked for a checkout. A JSON schema is in [`schema/routes.schema.json`](../schema/routes.schema.json).

The file is read as the loop registry is: a regular file of at most 1 MiB, owned by you and not readable or writable by anyone else (`chmod 600`). On Windows, who owns or can open the file is [not checked](windows.md#checks-that-are-not-made-on-windows). A symbolic link you own is followed wherever it points, a dotfiles checkout included, as dotfile managers create them; the file it names must pass the same checks. The type is checked before the file is opened, so a FIFO or device at the path is refused rather than read. A file that fails any check is unreadable, and `routes list` gives the reason as a fixed code: `not_private`, `not_owned`, `not_regular`, `too_large`, `inside_checkout`, `named_twice` (the variable's two names are set to different files), `unreadable` or `invalid`. `validate` also lists what makes an invalid list invalid. Paths in a route (`account_dir`, `probe.account_dir`) are at most 4096 bytes.

```yaml
version: 1
redundancy: {min_healthy: 1, span: provider}   # as in fallbacks.yaml
probe: {every: 4h, ttl: 6h}                    # as in fallbacks.yaml
routes:
  - id: large-same
    provider: claude-code          # claude-code or codex
    model: example-large
    effort: high                   # optional
    group: example-large-limit     # the usage limit this route draws on
    enter: same_conversation
    probe: {model: example-small}  # optional cheaper model for scheduled checks
  - id: codex-new
    provider: codex
    model: example-codex
    group: codex-main
    enter: new_conversation
  - id: second-account
    provider: claude-code
    model: example-large
    group: second-subscription
    enter: headless
    account_dir: /private/example/second-account   # an existing login
    account: 0123456789abcdef0123456789abcdef       # optional: the accounts catalog entry you say this is
  - id: example-local
    provider: claude-code
    model: example-open-model
    group: example-local
    enter: headless
    billing: local                                 # subscription (default), metered or local
    account_dir: /private/example/accounts/example-local
```

A route never names a conversation, a project, a working directory or an executable. `enter` says how a loop takes it up:

| `enter` | For a loop that supervises a BB thread | For a headless Claude Code or Codex loop |
| --- | --- | --- |
| `same_conversation` | The loop's own thread, switched to this model and effort. Applies only when the provider is the thread's provider and the model differs from the loop's. Unreleased: `lanes: same` on the route also [moves lanes that stop at a limit](fallbacks.md#move-lanes-at-a-limit-too) to this model; the default is `stay`. They [go back](fallbacks.md#lanes-go-back-again) once that limit has passed, unless the route also has `lanes_return: stay`. The route is then [switched in place](fallbacks.md#switch-in-place-on-the-same-thread), so the loop needs its own `bb.model`, and `bb.reasoning` when a route sets `effort`; without them lanes stay. | Not used. |
| `new_conversation` | A conversation started at the handoff, under the [same caps and rules](fallbacks.md#hand-off-to-a-new-conversation). Applies only if the loop has `routes_allow: [new_conversation]`; off by default. | Not used. |
| `headless` | Not used. | That agent in the loop's working directory, with `account_dir` as its account. See below for which of the loop's settings it keeps. With `lanes: same` a [Looptender lane](native-lanes.md#moving-at-a-usage-limit) may resume here on the same agent and login. |

For a headless route on the loop's own tool, the loop's execution settings carry over: executable, permission mode or sandbox, `extra_args`, `env` and `max_budget_usd`. On the other tool only what means the same thing to both carries over: the working directory and `env`. The loop's `extra_args` are specific to its tool and never carry over. A Codex route is left out for a Claude Code loop that sets `max_budget_usd`, because Codex has no such setting and the budget would be lost.

A headless route's `effort` is passed to its agent: `--effort` on Claude Code, `-c model_reasoning_effort="..."` on Codex, the same as an [owned schedule](schedules.md) on that route. On a Codex route the route's `effort` wins over one in the loop's `codex.extra_args`: the loop's setting is taken out of what the route inherits, so Codex gets one. A Codex route without `effort` keeps the loop's. If the loop's `extra_args` select a Codex profile, that profile may still set its own effort. `routes own` writes the route's effort into the copy's `extra_args`, and refuses if it could not read it back there, for example beside another flag.

Claude Code lets a `CLAUDE_CODE_EFFORT_LEVEL` variable override `--effort` ([its documentation](https://code.claude.com/docs/en/env-vars)). A loop's turns inherit the supervisor's environment, so a value set there, or in the loop's `env`, applies instead of a Claude Code route's effort. Looptender does not remove it, and `routes list`, `status` and the effort ceiling still show the configured effort.

Upgrading (from v0.6.0): earlier builds left a headless Codex route with an `effort` out of every loop. It now applies, so a loop can hand off to it at a usage limit or a `switch_at` threshold, be moved to it by a person, or start a lane on it. With `switch_back` on, a loop already on a route further down the list can return to it. Its scheduled checks start as for any added route, and `validate` refuses the loop if the effort is above the owner's [effort ceiling](configuration.md#declared-codex-effort). To keep it out, switch the route off with `routes off ID`.

`billing` says who pays for the route's turns: `subscription` (the default), `metered` or `local`. `metered` and `local` need a headless `claude-code` route with `account_dir`. Looptender compares the declaration with that directory's `settings.json` whenever it resolves the list: a route whose declaration is looser than the directory (a key with a remote host declared or defaulted to `subscription`, for example) is left out with the reason `billing_mismatch`, and `routes add` refuses it. A metered route is left out of every loop's order with the reason `metered_not_allowed` unless that loop [allows it with spend ceilings](api-routes.md#allow-a-metered-route) and a person approved it. An older build reads a list with `billing` as invalid, so upgrade every following loop's supervisor first, as for `account` below.

A route is also left out for a loop when it is switched off (`disabled: true`), when its `group` is the group of the loop's first route (it would draw on the same limit), or when it is the agent, model and account the loop already uses. Every route that is left out is listed with the reason; nothing is guessed.

`child_model` and `child_reasoning` are optional and only for a `new_conversation` route: the model and effort for lanes that carry on after the move. An older build reads a list with them as invalid, so upgrade every following loop's supervisor first, as for `account` below.

A route's `group` is a free-text label you choose for the usage limit it draws on. It is not checked against any login, and it is not linked to an entry in the [accounts catalog](accounts.md#several-accounts-of-one-provider). Routes that enter a BB thread have no per-thread account: BB selects the config directory per project.

`account` is optional. It is the ID of an [accounts catalog](accounts.md#say-which-account-a-route-uses) entry (the 32 hexadecimal characters `accounts add` prints), and it says which account you state this route uses. looptender never sets, derives or guesses it, and it changes nothing about how the route runs, is tested or is chosen. `validate` and `doctor` compare it with the catalog for consistency only; see [Say which account a route uses](accounts.md#say-which-account-a-route-uses). A route without it runs exactly as before. **Upgrade first:** an older looptender build reads a `routes.yaml` that contains `account` as invalid, so a loop that follows it has no other routes, and it refuses a loop configuration or `fallbacks.yaml` with the field outright. Every following loop's supervisor, the panel, the BB plugin's CLI and the menu's CLI must run a build that knows it before you add it. Check with the panel's [Versions view](dock.md) and `doctor` (`supervisor.live_version`); see [Say which account a route uses](accounts.md#say-which-account-a-route-uses).

Left to a loop's own list: a specific other conversation, a different working directory, custom probe commands, and process or Grok Build targets. A loop that needs any of those keeps a `fallbacks.yaml`. There are no per-loop overrides of the standard list.

## Following the list

```yaml
loop:
  routes: standard
  # routes_allow: [new_conversation]
```

`routes: standard` and `fallbacks:` exclude each other. `bb`, `claude` and `codex` loops can follow the list. Loop-side settings stay in `keepgoing.yaml`: `errors.failover_on`, `switch_back`, `timing` and the caps on new conversations. `timing` uses the standard list's probe policy, and its probes pause while no route applies or the list cannot be read. A loop with a `fallbacks.yaml` is unchanged by any of this.

### Following it and leaving it

```sh
keepgoing routes follow-standard --loop example-loop   # or -c keepgoing.yaml
keepgoing routes own --loop example-loop [--file fallbacks.yaml]
```

`follow-standard` replaces `loop.fallbacks: …` with `loop.routes: standard` in keepgoing.yaml, or adds that line below `loop.name` for a loop with no other routes, and changes no other line. The loop's fallbacks file is kept and no longer read. The loop must be on its first route (`keepgoing retarget primary` first otherwise), and the list must be written and usable. Check results, rejected-handoff counts and sessions recorded under every id in the list are cleared before keepgoing.yaml changes, as `fallbacks remove` clears them, because they may be for a route of the loop's own that had the same id. That includes ids that do not apply to the loop now (switched off, a new conversation it does not allow, its own group or model, a headless route for a conversation loop), since `routes on` or `routes_allow` can make them apply later; the preview names every id it clears.

`own` writes the routes the list resolves to for this loop now, exactly as resolved, into a new private file beside keepgoing.yaml (`fallbacks.yaml` unless `--file` names another; an existing file is never overwritten), then replaces `loop.routes: standard` with `loop.fallbacks: FILE` and removes `loop.routes_allow` and `loop.route_profile`. For a loop on a [profile](#profiles) the copy holds only that profile's routes. The preview says when `route_profile` is removed and names each route left out of the copy, with why. Recorded check results stay, since they are for the same routes. The loop must be on its first route or on a route the list still gives it. From then on changes to the standard list no longer reach it, and its list is edited with `fallbacks` or `routes --loop`, or by a person on Studio's Routes page, which also sets each route's [`switch_at`](fallbacks.md#proactive-quota-switch-switch_at).

The copy is each route as it resolves for this loop, so it works on its own: for each route it includes what the loop gives it from keepgoing.yaml, such as `claude.env` or `codex.env` values, the executable, extra arguments and working directory, and the loop's own conversation (`bb.thread`) for a same-conversation route. Later changes to those in keepgoing.yaml no longer reach the copied routes; the preview says so, and never prints the values. Before anything is written, keepgoing.yaml and the new file are loaded exactly as they would be written, from a private directory beside them, and `own` refuses with the load error (`not_possible`) if the loop would not load, or says the check could not run (for example when that directory cannot be written): for example when `loop.tick_timeout` is shorter than the copied probe timeout allows, which a following loop only warns about. That directory (`.routes-own-*`) holds copies of the configuration, environment values included, and is removed when the check ends; one left by an `own` that was killed, also with `--dry-run`, is removed by the next `own` once it is more than 10 minutes old, so a check another `own` is running at the same time is left alone.

**Going back from `own`** is by hand, since the loop's earlier fallbacks file is not restored: run `routes follow-standard`, which leaves the copied file in place and unread; to keep your own list again later, delete or rename that file, or pass `routes own --file NAME` with a new name, because `own` never overwrites an existing file (`file_exists`).

Both are a loop's owner's or a person's to make (any BB thread is refused while the loop has no recorded owner), under the loop's tick lock, with the same preview, `--dry-run`, `--yes`, `--expect` and `route_change` object as the list commands (`op` is `follow_standard` or `own`, `list` the list the loop ends up with). With `--expect`, a plan that has become a no-op or a refusal under the lock is `review_again`. Each switch is a `route_change` event in the loop's timeline (`follow_standard` or `own`). A comment on the changed line is kept. `routes follow-standard` does not change handoff (`errors.failover_on`); its preview warns when it is off. The offers to follow the list do turn it on for rate limits when it is off: in `init` (see [setup](setup.md)), in guided [`fallbacks add`](fallbacks.md#add-a-fallback-with-guided-setup) for a loop with no other routes, only on a typed yes, and in the BB plugin's setup panel, as an unchecked choice ([plugin](../integrations/bb-plugin-keepgoing/README.md#supervise-this-thread)).

On a following loop, `fallbacks add`, `move` and `remove` refuse and point to the [`routes` commands](#changing-it), and `fallbacks handoff` points to `errors.failover_on`. A following loop cannot be transferred to another BB thread, whether or not its list can be read, as for a loop with a `fallbacks.yaml`.

The list is resolved each time the loop's configuration is loaded and is part of the [loaded configuration check](operations.md#loaded-configuration-checks). A change therefore applies at the loop's next check and never in the middle of a turn. The resolved routes are ordinary fallbacks from then on: scheduled and exact probes, recorded health, `min_healthy`, `failover_on`, the caps on rejected handoff messages and on new conversations all apply unchanged. Nothing is created or signed in, and a refusal still never causes a move.

<a id="profiles-unreleased"></a>

### Profiles

From v0.6.0.

A profile is a named, ordered pick of route ids from the list. A loop that follows the list can name one, and then resolves only those routes, in the profile's order:

```yaml
# routes.yaml
profiles:
  codex-only: [codex-headless, codex-new]

# keepgoing.yaml
loop:
  routes: standard
  route_profile: codex-only
```

- Routes are still defined once, under `routes:`. A profile only names them. A loop without `route_profile` follows the whole list as before. `route_profile` is valid only with `routes: standard`, and a `route_profile` key with no value (empty, blank, `~` or `null`) is refused: it never means the default order.
- Each route in the profile is resolved exactly as the list resolves it, with the same reasons for leaving one out. An id that is no longer in the list is left out with `named by the profile but not in the standard list`, so removing a route never makes the list invalid.
- **A loop never leaves its profile.** When no route in it can take the loop, the loop waits for its reset or holds for a person, as a loop with no other routes does. If the profile is not in the list, the loop has no other routes and never falls back to the default order. Each check, `status`, `validate` and `routes list` say `route_profile NAME is not in the standard route list (profile_missing)`, and the `degraded` report has `reason: profile_missing` and `profile: NAME`.
- Profiles are part of the list's file, so a change to one applies at each following loop's next check and is covered by the loaded configuration check.
- `routes add`, `move`, `on`, `off` and `remove` keep the `profiles:` block as written.
- `routes own` copies the routes the loop's profile gives it and removes `route_profile` along with `routes: standard`.
- `init --succeeds` with `--routes standard`, and a handoff request a person approves, carry the earlier loop's profile to the new loop and say so. The review names the profile and lists the routes the new loop would get, in order. If either changed before the approval, nothing is created and the request needs a new review. Later changes to the list reach the new loop at its next check, as for any following loop. If that profile is no longer in the list, or the earlier loop's configuration cannot be read, the setup is refused. A new loop that does not follow the standard list gets no profile, and `init` says that too.
- Work started from Studio uses the parent loop's first route or the routes in its profile. Any other route is refused.
- `routes check` names each following loop whose profile is not in the list (`profile_missing`).
- At most 32 profiles, each a non-empty list of up to 64 distinct ids.

This release reads profiles; it has no command or Studio control that writes them yet, and assigning a profile to a project is not built. **Upgrade first:** an older build reads a `routes.yaml` with `profiles:` as invalid, so every loop that follows it would have no other routes, and it refuses a loop configuration with `route_profile`. Every supervisor, the panel, the BB plugin's CLI and the menu's CLI must run a build that knows profiles before you add one. To roll back, remove `route_profile` from each loop, then the `profiles:` block, then downgrade. The design is [route-order profiles](design/route-order-profiles.md#slice-2-named-profiles).

## When the list changes or cannot be read

- **The list is missing, unreadable or invalid.** The loop keeps being supervised on the route it is on, with no other routes. Each check that observes the loop says `standard route list unreadable: no other routes available`, as do `status` and `validate`, and none of them fails. A held, stopped or unobserved check does not look at the list and does not say it. One `degraded` report is sent when this begins and one `recovered` report when it ends, each with `reason: standard_route_list_unreadable` (when it begins because the loop's [profile](#profiles) is gone, the `degraded` report's reason is `profile_missing`). If the cause changes while the loop has no routes, no second report is sent; the check warnings and `status` name the cause now. The loop never hands off in this state. Validation belongs to writing the list, not to running a loop: a loop that failed to load would make a scheduled check exit non-zero, and repeated failures make a scheduler disable itself.
- **A route is removed, switched off or stops applying while a loop is on it.** The loop stays on that route. Each check ends by saving a private record of the route the loop is on (`route-current.yaml` in the state directory), including a route it moved to during that check by a handoff or switch-back, and `retarget` saves it before the target. The loop goes on observing, stopping and finishing there from that record. The record holds the route's template only (provider, model, effort, group, how it is entered, its account and probe settings), never the loop's environment or executable. It is resolved again for the loop as it is configured now, exactly as the list would resolve it, so it can never become another adapter, command, conversation, directory or executable. A check killed after a handoff sent its message and before it finished leaves no record of the new route, as it leaves no record in `state.json`; the next check works from the previous target, as for a loop with a `fallbacks.yaml`. The check, `status` and `routes list` mark it as no longer in the list. The loop moves only by the ordinary rules: a handoff on a classified error, switch-back, or `keepgoing retarget`. Its saved session is kept.
- **No route applies to a loop.** It has no other routes; `validate` warns and `routes list` shows why each route was left out.
- **The loop's `tick_timeout` is shorter than the list's probe timeout allows.** The loop still loads, with a warning that scheduled checks of its routes cannot run.

An older build does not know `routes:` and refuses to load such a loop, naming the field. It cannot run it without fallbacks by mistake. The private digest of a loop's loaded sources, which a `client prepare-resume` ticket is bound to, now covers the standard list, so a ticket made by an older build is refused after the upgrade; prepare it again.

## Changing it

```sh
keepgoing routes add --id codex-new --provider codex --model example-codex --group codex-main --enter new_conversation
keepgoing routes add --like example-loop:claude-other-account --id second-large   # from a loop's own route
keepgoing routes move codex-new --to 1
keepgoing routes off codex-new        # and: routes on codex-new
keepgoing routes remove codex-new
keepgoing routes check                # validate the list; nothing is run
keepgoing routes check --loop example-loop [ID] [--dry-run] [--exact]   # probe that loop's routes
```

`add` takes `--provider`, `--model`, `--group` and `--enter`, and optionally `--effort`, `--account` (an accounts catalog ID you state the route uses), `--permission-mode`, `--account-dir`, `--probe-model`, `--probe-account-dir` and `--at N` (the place; last by default). `--like LOOP:ID` starts from one of a registered loop's routes and the other flags change it. It copies the route's fields only: the route's environment other than its account variable (`CLAUDE_CONFIG_DIR` or `CODEX_HOME`), its executable and its working directory are not copied, because a following loop uses its own; the preview says so. A route that names another conversation than the loop's own has no standard form and is refused. From v0.6.0: when the route is on a loop's own list and its `codex.extra_args` hold something Looptender [cannot read an effort from](configuration.md#declared-codex-effort), the copy is refused (`effort_unreadable`) until you state the effort with `--effort LEVEL`, or `--effort ""` for none; earlier builds dropped it without saying so. A standard route that sets no effort is copied as one that sets none. Every command here runs nothing (no agent, model or check), except `routes check --loop`, which probes as `fallbacks check` does.

**Effort (from v0.6.0).** `add` and Studio's **+ Add route** use one check. A Claude Code route takes `low`, `medium`, `high`, `xhigh` or `max`; a Codex route also takes `minimal`, `ultra` and `persistent`. Another level is refused (`effort_refused`), and so is one above the owner's [effort ceiling](configuration.md#declared-codex-effort), one the ceiling cannot rank, or any level while the ceiling file cannot be read. A route added without an effort is not checked. The model is not checked against the level: the provider may still refuse it.

**Who may change what.** Only a person changes the standard list: a command run inside a BB thread (with `BB_THREAD_ID` set) is refused with `agent_identity` before anything is looked up, because every loop that follows the list uses the change. With `--loop NAME`, `move`, `remove`, `off` and `on` change that registered loop's own `fallbacks.yaml` instead, through the same plans and checks as [`fallbacks move` and `remove`](fallbacks.md): a person may make them, and so may the BB thread that owns the loop. Another thread is refused (`not_owner`), and so is any thread while the loop has no recorded owner (`agent_identity`), as for the standard list. `fallbacks add`, `move`, `remove` and `handoff`, and `routes follow-standard` and `own`, follow the same rule and record the same event. Each change to a loop's own list is recorded in that loop's [timeline](diagnostics.md) as a `route_change` event: the operation, the route's hashed key, and who made it as a role (`owner_thread` or `terminal`), never an identity. At most 16 such events are kept, the newest, so a run of list edits never pushes a loop's handoffs, retargets or ownership changes out of its history. A refusal names who may make the change by role, never another thread's identity. To add to a loop's own list, use `keepgoing fallbacks add`. The fallback a loop is on cannot be switched off under it.

**Preview, then write.** Each command first shows the list before and after and, for every registered loop the change applies to, the routes it hands off to before and after, the routes that newly do not apply to it and why, whether it is on a route the change takes out of its list (it stays there, as above), whether no route is left, and whether it would have fewer healthy routes than `min_healthy` by its last checks. It writes only after you answer yes, or with `--yes`; `--dry-run` writes nothing.

**Line by line.** A change touches only the lines of the route it is about. Comments, blank lines, the order of keys and the style of every other entry stay as they were: a move cuts and pastes the route's lines with the comments directly above it at the entry's own indentation (a heading less indented than the entries, and a commented-out key of the entry before, stay where they are), `off` and `on` change or add only its `disabled` setting (a route's `account` and every other key are kept as written), and `add` writes one line in the list's indentation, keeping a comment after an empty `routes:`. Line endings (`\r\n`) are kept. The result is parsed and compared with the intended list before anything is written; a list written in flow style (`routes: [...]`), or an entry that cannot be changed this way, is refused with `edit_by_hand`.

**Writing.** Changes to the standard list are written one at a time under `routes.lock` beside `routes.yaml`. The new list is written and flushed to a private temporary file beside the old one, the change is then recorded in the history (below), and the file is then renamed into place, so a check never reads half a list and a write that fails before the record leaves no trace. On Windows the list is read with delete sharing, so a following loop's read never blocks the rename. When `routes.yaml` is a symbolic link you own, the file it names is replaced and the link is kept. A link to a file that does not exist is refused (`dangling_link`). So is any write whose real location is inside a Git checkout (`inside_checkout`), whether `routes.yaml` itself is a link into one or a directory above it is (as GNU Stow makes when it folds a directory): the directory is resolved, every link followed, before anything is created there, the lock and the history included. Such a list is read, as before, but never written, because `add --account-dir` would put a private path into the checkout. A list that fails the file checks above is never changed. While another change holds the lock, a command answers `busy` with exit code 75.

**Ids.** A route's id never changes once it is added: a move changes the order, never an id, and there is no rename. An id is also never used again after its route is removed, so check results recorded for the old route can never count for a new one. Every change is recorded in `routes-history.jsonl` beside `routes.yaml` (when, what, the order before and after, `by: person`, `source: cli`), and `add` refuses an id that is in the list (`id_taken`), named in the history (`id_used_before`), or still used by a registered loop that follows the list (`id_in_loop_records`): the route it is on (its saved target, or `route-current.yaml`, as after a `retarget` to a route later removed by hand), or check results, a rejected-handoff count or a session under the id. The preview names which. The last covers ids removed by hand. A loop whose configuration cannot be loaded is checked through the state directory the registry records for it; when its records cannot be read either, `add` is refused (`loop_records_unreadable`). An id that was removed by hand, before this release or since, and that no following loop has records for, is not known to looptender and is not refused. A history that cannot be read refuses `add` (`history_unreadable`) rather than assume an id is new; `routes list` then offers every change but `add`. A record cut short by a write that did not finish is skipped with a warning, and any id it got as far as naming still counts; a line that holds a record followed by anything else is damaged, not skipped. **Recovery:** if the history is damaged in another way, or grows past 16 MiB, move `routes-history.jsonl` aside; `add` then refuses only ids still in the list or in a following loop's records.

**What a following loop records.** The next check of each following loop records, once, that the standard list changed: `routes.listChanged` in its entry in `runs.jsonl`, and a `route_list` event in [`keepgoing timeline`](operations.md) (`routeListChanged` on the check's incident record). Nothing is reported: a change is a person's own act. A dry-run check records nothing and leaves the note to the next check that is not a dry run. These records make the incident history schema 11 (route-list notes): a check by an older build then cannot write its history and exits 1 (its decision still runs); move `incidents.json` out of the state directory before going back ([diagnostics](diagnostics.md)).

### For a page

`--json` (with `--dry-run` or `--yes`) prints one object, `kind: "route_change"`, `schemaVersion: 1`:

- `outcome`: `preview`, `changed`, `unchanged` (with `reason`), `refused` or `review_again`, with `refusal` (`code` and `text`) for the last two.
- `op` (`add`, `move`, `remove`, `off`, `on`), `list` (`standard` or `own`), `loop` for an own list, `route` (the id), `from` and `to` (1-based places).
- `expect`: the value an apply is bound to.
- `before` and `after`: the list's ids in order, switched-off ones included; `routes`: the list after the change, rows as in `routes list`.
- `loops[]`: `loop`, `current`, `before` and `after` (the routes it hands off to), `newlySkipped` (`id` and `reason`), `currentLeavesList`, `noRouteApplies`, `belowMinHealthy`, `profileMissing` (the name of the loop's profile when the list has none by that name), and `problem: "configuration_unavailable"` for a loop that cannot be loaded.
- `warnings`.

The ordering contract: a page names routes by id, previews with `--dry-run --json`, and applies with `--yes --expect VALUE`. The apply plans the change again under the lock. If the list's bytes, the request, or any following loop's configuration or current route differ from what the preview saw, the answer is `review_again`, exit code 75, and nothing is written. A page that reviewed a change by id therefore never acts on another route, or on a list that has moved under it. Exit codes: 0 for `preview`, `changed` and `unchanged`; 75 for `review_again`, `busy` and `sources_changed`; 1 for `not_owner`, `history_failed` and `write_failed`; 2 for any other refusal. With `--expect`, a plan that has become a no-op or a refusal under the lock is `review_again` too, since the change reviewed is no longer the one on offer.

Refusal codes:

| Code | Meaning |
| --- | --- |
| `agent_identity` | A BB thread asked to change the standard list, or the own list of a loop with no recorded owner. |
| `not_owner` | Another BB thread owns the loop. |
| `sources_changed` | The loop's configuration changed since it was loaded; run the command again. |
| `follows_standard` | `--loop` names a loop that follows the standard list. |
| `no_list` | `--loop` names a loop with no other routes. |
| `unknown_loop` | No registered loop has that name. |
| `unknown_route` | No route in the list has that id. |
| `id_taken` | `add`: the id is in the list. |
| `id_used_before` | `add`: the history names the id. |
| `id_in_loop_records` | `add`: a following loop still has records under the id. |
| `loop_records_unreadable` | `add`: a following loop's records cannot be read. |
| `registry_unavailable` | The loop registry cannot be read. |
| `configuration_unavailable` | A loop's configuration cannot be loaded. |
| `history_unreadable` | `add`: the history cannot be read. |
| `history_failed` | The change could not be recorded; nothing was written. |
| `invalid_route` | `add`: the route is not valid, with why. |
| `bad_position` | `--to` or `--at` is outside the list. |
| `like_unavailable` | `--like` names a route with no standard form. |
| `effort_unreadable` | `add --like`: the copied Codex route's effort cannot be read; state it with `--effort`. |
| `effort_refused` | `add`: the effort is not one the route's provider takes, or is not within the owner's effort ceiling. |
| `edit_by_hand` | The list or entry cannot be changed line by line. |
| `dangling_link` | `routes.yaml` is a link to a file that does not exist. |
| `busy` | Another change holds the lock (exit 75). |
| `write_failed` | The new list could not be written or put in place. |
| `not_possible` | A loop's own list cannot take the change, with why. |
| `review_again` | What the preview showed has changed (exit 75). |
| `not_following` | `own`: the loop does not follow the standard list. |
| `not_on_first_route` | `follow-standard`: the loop is on one of its fallbacks. |
| `current_not_in_list` | `own`: the loop is on a route the list no longer gives it. |
| `no_route_applies` | `own`: no standard route applies to the loop, so there is nothing to copy. |
| `file_exists` | `own`: the fallbacks file named already exists. |
| `list_missing` | `follow-standard`: no standard list has been written. |
| `model_policy` | The change would switch on a route that a loop's [`model_policy`](configuration.md#model_policy) does not allow: `on`, a route editor change, `add` to the standard list, or `follow-standard`. The text names the loop, the route and what the policy allows. |
| `usage` | The request is malformed. |

The file reason codes above (`not_private`, `not_owned`, `not_regular`, `too_large`, `inside_checkout`, `named_twice`, `unreadable`, `invalid`) are also refusal codes. Refusal texts name no path and carry no raw error.

`routes check --json` prints `kind: "route_check"`: `state`, `problem`, `errors` (what makes an invalid list invalid, naming no path), `routes` (how many), and `loops[]` with the routes that apply to each following loop and those that do not. It exits non-zero for an unreadable or invalid list.

## Reading it

`keepgoing routes list` shows the standard list and, for every registered loop, its effective routes in order. `--loop NAME` or `-c FILE` shows one loop. It only reads: no lock, no probe, nothing written.

`--json` prints one object, `kind: "route_lists"`, `schemaVersion: 1`:

- `standard`: `state` (`ok`, `missing` or `unreadable`), `problem` (the reason code above, when unreadable), `redundancy`, `routes` in order (`id`, `provider`, `model`, `effort`, `group`, `enter`, `probeModel`, `disabled`), `followers`, the names of the loops shown that follow it, and `can`: the changes this caller may make now (`add`, `move`, `remove`, `off`, `on`; only `add` while the list is missing or empty, and no `add` while the history cannot be read). When `can` is empty, `canReason` is `agent_identity`, `list_unreadable` or `history_unreadable`.
- `loops[]`: `loop` (the registered name, also for a loop whose configuration cannot be loaded), `list` (`standard`, `own` or `none`), `listUnreadable`, `listProblem` (the reason code, when `listUnreadable`; `profile_missing` when the list can be read but lacks the loop's profile), `routeProfile`, `handoff` (`on` or `off`), `allowsNewConversation`, `current` (the id of the route the loop is on), `first` (the loop's first route), `routes` in order, `skipped` (`id` and `reason`), `redundancy`, `warnings`, `can` (what this caller may change with `--loop`: `move`, `remove`, `off`, `on` and `follow_standard` for a loop with its own list, `follow_standard` for a `bb`, `claude` or `codex` loop with none, `own` for a following loop; `follow_standard` only while a standard list with routes exists and the loop is on its first route, never for a `cursor`, `process` or `custom` loop, and `own` only while the list can be read and gives the loop routes) with `canReason` when empty (`no_list`, `list_unreadable`, `no_route_applies`, `not_owner`, `agent_identity` for a BB thread and a loop with no recorded owner, `ownership_unknown` or `configuration_unavailable`), and `problem: "configuration_unavailable"` for a loop whose configuration cannot be loaded.
- Each route: `id`, `provider`, `model`, `effort`, `group`, `enter` (`first`, `same_conversation`, `other_conversation`, `new_conversation`, `headless` or `command`), `source` (`loop` for the first route, otherwise `standard` or `own`), `current`, `notInList`, `disabled`, `healthy`, `lastCheck` (`at`, `ok`, `errorClass`) and `usage` as [`fallbacks list`](fallbacks.md#usage-readings) reports it.

The object carries model, group and loop names only. It never includes a conversation ID, an account directory, a working directory or a file path.

## What is verified

Offline fixtures only: resolution for conversation and headless loops, which settings carry over and the budget case, every reason a route is left out, file validation and the file checks, a list that is missing or invalid at load and repaired later, the single pair of reports and an unsettled one, no handoff while unreadable, staying on a removed or switched-off route through a stop, a handoff or a retarget followed at once by a removal, an unreadable list or a stop, refusing saved records the list could not have produced, the read side through the real commands, and the editing commands through the real commands: the exact bytes after each change of a hand-written list with comments, flow and block entries, a symbolic link kept, a refused open file and flow-style list, id reuse refused (also with an unreadable history), person-only changes, `review_again` after the list or a following loop's current route changed, a loop's own list switched off and moved, `routes check`, the timeline note at the next check through `runs.jsonl` and `timeline --json`, the staged write leaving no history after a failed write, dangling links, links into a checkout and a directory folded into one by a link refused, with nothing created there, a torn history record skipped, ids kept by a following loop's records or by the route it is on, also for a loop whose configuration cannot be loaded, and refused when those records cannot be read, a history line with trailing content refused and a spaced torn record still counted, a dry-run check recording nothing, `can` on an empty list and with an unreadable history, an agent refused on an unowned loop's own list and the owner's change in its timeline, and, on every platform including Windows in CI, the edits with `\r\n` line endings and the list replaced 20 times while it is being read. For following and leaving the list: `follow-standard` and `own` there and back with the exact keepgoing.yaml lines, stale results under a shared id cleared, `routes_allow` removed, refusal off the first route, and the `init` offer (asked and defaulting to yes; never in a script without `--routes standard`). No live provider.

## Per-loop panel API

From v0.6.0 nothing serves this API: it was the old panel page's, and
Studio uses [`api/v2/routes`](studio-api.md#routes). The rest describes v0.5.0 and earlier.

A panel started with `--allow-changes` accepts an optional `loop` field on
`api/v1/routes/read`, `prepare`, and `confirm`. Its value is the opaque loop
key returned in the editor's `loops` list, never a loop name or file path.
Without it, the existing standard-list contract is unchanged. With it, `read`
returns only that loop in `editor.loops`; unknown keys refuse instead of
falling back to all loops. Ambiguous loop names and stale configuration/state
directory bindings also refuse rather than selecting a different registration.

For a selected loop, existing-list operations are `move`, `remove`, `off`,
and `on` on its own list, plus a separately reviewed `own` conversion from
the standard list. `own` copies the currently resolved routes into
`fallbacks.yaml` beside the loop configuration and refuses if that file
already exists. The preview includes the core writer's effect and warnings.
Confirm sends the same `op` and `loop` with the single-use form returned by
prepare in `X-Keepgoing-Form`. The review expires after two minutes and binds
the registration identity, route operation, configuration sources and active
route. Replacement registrations or changed sources require a new review.

These endpoints retain full panel mode, session and same-origin guards. A
person or the loop's recorded owning BB thread may edit the loop's list;
a different thread or a thread without a recorded owner cannot. Saving does
not run a provider, load models, test a route, change automatic handoff or
conversation-creation settings, or clear holds and spent allowances. An
already enabled supervisor can use the changed list on its next check.

In v0.4.0, the loop page's **Preferred routes** section wires these per-loop `read`, `models`, `prepare`, and `confirm` endpoints for **+ Add route** (headless CLI routes), **Manage order** (`move`, `off`, `on`, `remove`), and **Use own list...** (`own`), alongside panel mode indicators, prioritized chosen-action/effect reviews with progressive policy disclosures, preserved unknown/partial save uncertainty across failed or unreadable selected-list reads, session-bound async request guards, and collapsed **Terminal commands (advanced)**. Verified with fictional local fixtures in Go, `jsdom`, Chromium and mobile WebKit touch (plain desktop WebKit mouse clicks remain limited by a host/driver pointer issue, and there is no installed or live-provider acceptance). Route probes, handoff toggles, effort overrides, primary replacement, and BB conversation route adds remain CLI-only (`looptender fallbacks` or the Routes page for standard routes). From v0.6.0: Studio API v2 `routes/prepare` and `confirm` take an `add` action for the standard list and for a loop's own headless list, on these same paths ([Studio API](studio-api.md#routes)).

### Add a headless route through the API

Selected-loop `prepare` also accepts `op: "add"`, `account`, `model`, `limit`,
`behavior: "headless"`, and optional `at`. The account must be an existing
Claude Code or Codex catalog selection using inherited login or an explicit
existing directory. The selected CLI and work directory must match the
context resolved from the loop, and the saved account context must still be
current. Missing executables/directories, unavailable contexts, or a loop
without an inferable project refuse without starting anything. A loop that
follows standard routes must first complete a separate `own` review.

`at` counts fallback positions starting at 1, after the primary; omitted or 0
means append as seen at prepare. The generated route ID, positive insertion
position, account revision/context, configuration sources, current route and
planned output are frozen in the form. Confirmation sends only `op` and
`loop`, with that form in `X-Keepgoing-Form`. Changed bindings, list contents,
source reads or resolved CLI paths require a new review. The source checks
also reject temporary changed bytes consumed during planning even when the
file is restored before the check ends.

The panel's add path does not set an effort: nonempty
`effort` is refused for both providers. Studio's does. Browser-supplied IDs, paths, provider
substitutions, probe settings, handoff settings and conversation-creation
options are not accepted. Account consistency is configuration evidence;
login identity, model access, credential contents and quota are not verified.

A panel-created first fallback file has scheduled probes disabled and keeps
automatic handoff off, including when an absent setting would otherwise
default to rate-limit handoff. Existing fallback files retain their probe
policy and configured failover classes: later ordinary checks may test or
select the added candidate. Saving itself runs no model, model discovery,
probe or quota request. The CLI's existing first-file probe defaults are
unchanged.

A failed first-file save removes only its still-matching owned file, and
checks cleanup success. If cleanup fails or a different file occupies the
path, `partial` with stage `fallback_file_retained` requires inspection;
it does not claim rollback or retry automatically. A successful save with a
history error remains `changed` with a diagnostic warning. Forms prevent
process-local replay, not durable exactly-once publication across crashes:
a lost reply requires reading and reconciling the current files before a
new explicit review. These are fictional local fixture guarantees, without
installed/browser, live-provider, power-loss or hostile-writer certification.
