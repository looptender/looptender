# Accounts in the panel

**Released in v0.3.0; expanded in v0.4.0.** The persistent Accounts view lists contexts explicitly
selected in a private device-local catalog. It shows the owner-chosen name,
provider, selection mode and retained status evidence. It does not discover
every account on the computer or turn route group names into verified accounts.

Login wording is scoped to the selected CLI: "Selected CLI reports login" or
"Selected CLI reports no login". It does not classify every BB session or a
provider account globally. Another running session can have a different context.

**View recorded usage** opens Routes.
Those readings belong to configured route groups and retain their own source
and age. Where a route explicitly names a catalog entry, that association is
owner-assigned rather than verified account identity; selected-context quota
readings remain separate. Read ended windows and unavailable states honestly;
an old limit reading does not establish current exhaustion. Selecting an
account does not assign its ID to a route group or usage identity. The link
reads only the existing recorded projection; it does not invoke BB usage APIs
or refresh provider measurements, including APIs whose refresh:false option
may still contact a provider.

By default, page refresh reads retained catalog and quota evidence only and
executes no provider command. The Accounts header shows the running panel's mode
before you click (`Full mode`, `Controls mode`, `Read-only mode`, or
`Read-only dock`), keeps explanatory help and manual check commands folded, and
separates per-card secondary identity/model details behind disclosure. In
controls or read-only modes, unavailable sign-in and selection-review actions
offer an explicit guidance panel naming the macOS account submenu entry
(**Manage Account in Studio…** from menu 0.4.0) and terminal commands
for a panel with changes allowed. Sign-in actions and non-full guidance also render
independently alongside any retained active, ended, or rejected historical quota
without discarding cached readings or provenance. In v0.4.0, the panel and menu can service explicitly enabled
[automatic usage](#automatic-selected-context-usage) through the running updated menu or a non-offline panel/dock process, including a read-only panel; the prior per-selection authorization permits
only these model-free reads and does not enable any account or loop controls. In a panel started with `--allow-changes` (`Full mode`), supported sign-in offers **Connect…** / **Reconnect…** (showing **Sign-in waiting…** without re-starting while active), unavailable platform sign-in states device support limits directly, and an explicit reviewed
**Refresh subscription quota** action contacts the selected Codex CLI without a
model request. Supported Darwin arm64 panels also offer **Retrieve usage** for the inspected native Claude image, with provider freshness always unknown. Same-selection recovery for either provider is a separate local revision review, never a provider read. The read-only and controls panels offer no such provider action. The `accounts` commands below do not start
a loop, enroll a route or copy credentials, and only `accounts connect` starts a
sign-in: the provider's own, run by a person in a terminal. Otherwise complete
provider sign-in in the official provider tool first. (Installed binaries, native menu builds, and live provider sign-in acceptance remain separate from this UI work.)

## Planned orchestration and Accounts experience

The selected-context catalog, configured routes and verified provider account identity are different facts. An owner-chosen name or `account` assignment is descriptive; several entries can name the same effective context or share an allowance. BB chooses its account context per project and offers no per-thread account selection. A catalog entry cannot make a BB thread run on a different account.

[Automatic selected-context usage](#automatic-selected-context-usage) is implemented in v0.4.0 (#572), with explicit grants and bounded model-free reads. It does not route work, pool allowances or distribute lanes. Updating source does not update an installed menu/CLI, enable existing entries, or certify live polling; rollout, opt-in and installed/provider acceptance remain separate.

**Planned:** retain a useful configurable Accounts list (sorting, filtering, grouping and selection details) alongside a native macOS HOME graph of loops, lanes, accounts and configured fallback relations. The current native app is a menu-bar accessory; no Dock settings or HOME window is implemented. Windows/Linux desktop equivalents are deferred; portable CLI and panel behavior remain in scope.

The first source-only pooling slice is an unconsumed [pure `internal/poolplan` preview](poolplan.md): caller-supplied fresh structured Codex evidence bound to explicit account/allowance IDs and complete occupancy. It has no reader, CLI, reservation, adapter binding or dispatch and does not switch accounts. Real pooling needs explicit membership, supported account/context binding, allowance-window identities, reserves and shared reservations; fresh quota alone is not permission to move work. Shared Low / Medium / High / Unleashed profiles must preview independent scope, holds, spend, reserve, effort and concurrency caps. Unknown/stale data cannot justify increased work or silently refreshed capacity. Neither profiles nor a graph clear holds, grant spending, select BB accounts per thread or add conversation-creation authority. See the [orchestration policy and build order](design/orchestration-policy.md).

Planned pool capacity uses managed-work slots, never quota-percent-to-turn estimates; reserve thresholds cannot guarantee remaining external quota. Changed selection/authentication invalidates bound observations/grants but must retain existing charged reservations until explicit reconciliation. Reset alone does not clear exhaustion: future ingestion needs immutable observation/reset/window provenance and a known-boundary observation fence; the pure preview cannot authenticate caller inputs.

## Add an account, a subscription or a model

The short version. Run these in a terminal of your own, not inside a BB agent
thread: a BB thread is refused for the standard route list, and for a loop
that has no recorded owner. Released builds name the command `keepgoing`;
`looptender` is the same program. Names and paths are examples.

Two lists are involved. The **accounts catalog** is the accounts you name
(the panel's Accounts page). A **loop's routes** are the order it works
through when the one it is on runs out. Adding an account to the catalog
does not put it in any loop. The commands below name a loop by the name
`looptender registry list` shows; `-c FILE` with its configuration file works
in place of `--loop NAME` everywhere.

**Another subscription of a provider you already use.** Sign in to it in a
new, empty directory with the provider's own tool (for Claude Code, run it
with `CLAUDE_CONFIG_DIR` set to that directory; for Codex, `CODEX_HOME`), then
name it:

    looptender accounts add --label "personal-pro" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/claude-personal

This adds one entry and prints its ID. It never signs in, reads a credential,
calls a model, or changes a loop or route.

**Another provider.** The same, with `--provider codex` and its `CODEX_HOME`.
A provider that manages its own login, such as Grok Build or BB:

    looptender accounts add --label "example-cursor" --provider cursor \
      --selection externally_managed

**An API key.** Give it its own entry and label. If a CLI uses it, sign in with
the key in its own directory and add that directory as above. Otherwise:

    looptender accounts add --label "api-team" --provider other \
      --selection externally_managed

The key is never a field; looptender never stores or reads it.

**Put an account or model into a loop's order, and reorder it.**

    looptender fallbacks add --loop example-loop          # guided questions
    looptender fallbacks move claude-personal-pro --to 1 --loop example-loop
    looptender fallbacks list --loop example-loop

The guided questions list your named accounts for the provider; pick one by
number. Each command previews and writes only after you answer yes; nothing
runs. Two things to know. A new route counts as not healthy, and is not handed
off to, until a check of it passes, either the loop's scheduled checks or one
you run now:

    looptender fallbacks check --id claude-personal-pro --exact --dry-run --loop example-loop   # free preview
    looptender fallbacks check --id claude-personal-pro --exact --loop example-loop             # one real request

The second sends one real request on that account, which uses its quota and
may cost money. And automatic handoff stays off until you turn it on:

    looptender fallbacks handoff on --loop example-loop

To keep one order for every loop instead, use the [standard route list](routes.md):
`routes add`, `routes move`, then `routes follow-standard --loop NAME`.

**Say which account a route uses.** Picking a named account in the guided
`init` or `fallbacks add` states it. With flags, `--account ID` does the same
on `init` (the loop's first route), `fallbacks add` (a new fallback) and
`routes add` (the standard list). For a route that already exists, add
`account: ID` to it by hand, then run `looptender validate -c FILE`. See
[below](#say-which-account-a-route-uses). It is your statement and changes
nothing about how the route runs.

**Check an account again.** `looptender accounts check --id ID`, then
`looptender accounts list`. This runs the CLI's version and login-status
commands, plus Codex's bounded plan read when login is reported (the provider's
status command may contact its account service). It
never signs in or calls a model, and it does not establish quota or which
account a login really is.

## Select an existing context

Examples use fictional labels and directories. Substitute existing directories;
never move an authenticated directory to match an account name.

    looptender accounts add --label "Example studio" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/claude-a \
      --cli /usr/local/bin/claude --workdir /projects/example --json

    looptender accounts add --label "Example workshop" --provider codex \
      --selection inherited --cli /usr/local/bin/codex \
      --workdir /projects/example --json

The command returns an opaque connection ID and revision. Omitting selection
uses inherited environment and provider defaults. Inherited is not an isolated
login or a stable subscription identity. Explicit directory selects the existing
CLAUDE_CONFIG_DIR or CODEX_HOME context. The environment can still supply other
authentication inputs; selection does not override arbitrary credential sources.

**Warning: the default Claude Code login is `inherited`, not an explicit
directory.** Claude Code treats CLAUDE_CONFIG_DIR set to its default directory
(`~/.claude`, `%USERPROFILE%\.claude` on Windows) as a different login context from the default login, with the
variable unset. An explicit_directory entry for `~/.claude` can therefore report
no login while you are signed in. `accounts add` and `accounts update` print a
warning for such an entry (they still save it), and
[doctor](diagnostics.md#stated-accounts) flags an existing one. Use
`--selection inherited` for the default login. This was observed for Claude
Code; it is not claimed for Codex, so a CODEX_HOME at `~/.codex` gets no
warning.

Claude Code and Codex have status checks for their selected executable.
Grok Build, BB and other providers may be selected as externally_managed entries,
without CLI, account-directory or working-directory flags. `externally_managed`
is the only selection BB and other providers accept, and `add` and `update`
choose it when `--selection` is left out; any other selection is refused with a
message naming the flag. BB and other cards say external or unsupported; use
their own controls. This is not generic API authentication.

**A second Grok Build login (since v0.5.0).** Grok Build keeps each login in its
own `GROK_HOME`. Sign in with Grok Build's own login command in a new folder
(`GROK_HOME=FOLDER grok login`), then add that folder:

    looptender accounts add --label "example-grok-b" --provider cursor \
      --selection explicit_directory --account-dir FOLDER

The entry takes no `--cli` or `--workdir`. A route that runs with
`cursor.transport: acp` and `env: {GROK_HOME: FOLDER}` is bound to it. `accounts
check` on such an entry records not checked and runs nothing: Grok Build has no
status command for a home, and looptender never reads the stored login. The
[grok probe](cursor.md#the-acp-transport) completes the `initialize` handshake
there without a model request or sign-in. looptender records the `GROK_HOME`
each conversation was started under and never resumes it under another, so
moving to another login always starts a new conversation, and changing a
route's `GROK_HOME` holds the loop until a person resets its session.

**Catalog schema 3 (since v0.5.0).** Adding the first Grok Build account
directory promotes the private `accounts.json` to schema 3, and it stays at 3
even if that entry is removed later. Only such an entry promotes it: a
catalog without one keeps its schema, and reading a catalog never rewrites it.
v0.4.0 and earlier refuse a schema-3 catalog as a whole, so
every account command and the panel's Accounts view fail under it, including
`accounts remove`. That makes adding a Grok Build account directory one-way
for older builds:

- **Before adding one,** stop every older reader that shares the catalog,
  including a running panel and daemon, keep a private copy of `accounts.json`
  outside the checkout, upgrade them all, and restart them on the new binary.
- **To roll back,** stop the new readers and writers, restore that copy, and
  restart the older binaries. Anything recorded after the copy is lost. Do not
  relabel a schema-3 file or delete the entry by hand to make an older build
  accept it.

**Catalog schema 4 (from v0.6.0): the default login is a listed account.**
When this computer's default Claude Code login (`~/.claude`, CLAUDE_CONFIG_DIR
unset) is signed in to the same subscription as a Claude Code account that has
a login folder of its own, a person can say so from Studio instead of adding
the default login as a second account. That sets `"defaultLogin": true` on
that one entry. At most one entry carries it, only a Claude Code
`explicit_directory` entry can, and while it is set no `inherited` Claude Code
entry can be added, nor an `explicit_directory` Claude Code entry whose folder
is `~/.claude` (`accounts add` refuses both and names the way out). Nothing
reads a credential or compares accounts to decide it: the person's choice is
the only source, and it is never checked. Because it may be wrong or go stale
(the default login signed in again to another subscription), it is used only
where being wrong is harmless:

- subscription switching never moves a session in `~/.claude` to the marked
  account and lists that account once. A `~/.claude` session moves only on its
  own limit; a limit or refusal it meets is never recorded against the marked
  account, and the marked account's own readings never move it. See
  [the router design](design/router.md#the-default-login-mark);
- usage that a route or BB thread records on the default login is listed under
  the marked account, labelled as the default login as stated, not checked;
- Studio shows the marked account with a visible "default login · not checked"
  chip, with Change and Clear, each a person-only reviewed step.

Drift cannot be proven without reading login metadata. The default login's
files change on every token refresh, so a new sign-in cannot be told from a
refresh by modification time or size, and Looptender does not read login
content. `looptender router status` does give a hint: when the default login's
rate-limit readings and the marked account's were taken close together and are
far apart, the marked account's line says "readings disagree, check the default
login mark". It compares only readings the router already has, so no hint does
not mean the mark is right. It changes nothing: a person decides whether to
change or clear the mark. While switching is on and the router answers, the
account's row in Studio shows the same hint. See
[when the readings disagree](design/router.md#when-the-readings-disagree).

The mark promotes `accounts.json` to schema 4 while it is set. Clearing it
writes the lowest schema the remaining catalog needs: 1, or 2 with plan
evidence, or 3 with a Grok Build home. v0.4.0 reads schemas 1 and 2, v0.5.0 reads
1 to 3, and each refuses anything newer as a whole. After clearing, v0.5.0 can
read the catalog again unless an entry needs schema 5, and v0.4.0 can read the catalog
again unless a Grok Build home keeps it at schema 3. Leaving schema 4 is the
one time a catalog can drop below 3: a Grok Build home added and removed while
the mark was set no longer counts, so clearing writes 1 or 2. Before installing an older
build, clear the mark from Studio or with `looptender accounts default-login
--clear` (person only, refused in a BB thread or supervised session), and
answer the step again after upgrading. Clearing while switching is on leaves
sessions on the default login without switching until it is named again.

**Catalog schema 5 (from v0.6.0): an account's billing basis.** A Claude Code
`explicit_directory` entry may record who pays for its turns and where the
agent program finds the key, never the key itself:

    looptender accounts add --label "example-gateway" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/accounts/example-gateway \
      --billing metered --key-source keychain_helper

`--billing` is `subscription` (the default, stored as no field), `metered` or
`local`; `--key-source` is `tool_store` (the agent program's own login store)
or `keychain_helper` (the directory's `settings.json` runs a helper that reads
the keychain). A metered entry needs a key source; a local one may have none.
A key in the environment is not a key source yet, and a command or the key
itself is refused. The default-login entry and any other provider are
refused. `accounts update` keeps the basis unless `--billing` or
`--key-source` is given, clears it if the entry stops being a Claude Code
account directory, and clears the key source when `--billing subscription`
is given. A metered or local entry is never in the account router's set and
is never offered by Studio's subscription switching: switching moves
subscriptions only. A route that names the entry with `account:`
must declare the same `billing`, or `validate` refuses it
(`billing_mismatch`). Studio's account cards carry `billing` (always) and
`keySource` (when set); showing them is a later Studio change. See
[API routes](api-routes.md).

What is written when: only a write that leaves some entry with `billing` or
`keySource` set writes schema 5. Reading never rewrites the file, and any
other write to a catalog with no such entry writes the schema it wrote before.
Setting an entry back to subscription (`accounts update --billing
subscription`) writes the lowest schema the rest of the
catalog needs (4 with the default-login mark, 3 with a Grok Build home, 2 with
plan evidence, otherwise 1). The command that first writes schema 5 says so
in a notice.

**An older build cannot read a schema-5 catalog, and its account router will
not start on one.** A build without this change refuses the whole file, as it
refuses any schema it does not know: `accounts list` prints "accounts:
catalog unavailable", Studio's Accounts page and usage readings have no
catalog, and `validate` warns that the catalog could not be read but does not
stop supervision. Its account router prints "router: cannot load accounts
catalog" and exits when it starts. A router already running keeps its last
reading until its next restart (a service restart, a reboot or a reinstall),
and then does not start; while a login's `settings.json` still points at the
router's front, sessions on that login cannot reach the provider until the
router runs again or switching is turned off (not verified live). The command
that writes the catalog and the router's service can be different builds:
the service runs the program recorded when it was installed, so writing
schema 5 with a newer command breaks an older router service at its next
restart. The notice names that program when it differs from the command's
own; whether it is new enough cannot be read from the router's recorded
state, so the command does not refuse.

To roll back, in this order:

1. With this build, set every metered or local entry back to subscription
   (`looptender accounts update --id ID --expect REVISION ... --billing
   subscription`). The catalog is written at its earlier schema.
2. With the older build, check that `looptender accounts list` lists the
   catalog.
3. Install the older build and let the router restart on it.

Or restore a copy of `accounts.json` taken before the first such entry was
added (anything recorded after the copy is lost). Do not lower
`schemaVersion` by hand: a file with billing fields under an older number is
refused by both builds.
`looptender accounts default-login` with no flag shows which account is marked.
"Person only" here is based on the environment: the command and the Studio
steps are refused when `BB_THREAD_ID` or the supervised-loop variable is set,
and Studio also needs a person's Studio session. That stops a supervised
agent's own process, not a process of the same user that clears those
variables or edits `accounts.json` directly. Clearing the mark does not lift a
refusal hold the router has on the default login; see
[the router design](design/router.md#the-default-login-mark).
Removing the marked account, or changing its selection to `inherited`, removes
the mark with it.

No migration or rollback has been run for this change.

**Grok Build (since v0.5.0).** `accounts check` on an externally_managed Grok Build entry
(an account directory naming a `GROK_HOME` records not checked and runs nothing) finds `agent` on
the PATH of the environment the check runs in, runs `agent --version` and
`agent status --format json`, and names the executable it ran in its output
(`executable` in `--json`; the panel's result line), never in the catalog.
Neither command sends a prompt or uses allowance. The entry reads signed in
only when Grok Build reports `authenticated`, an access and a refresh token, and
an account identity; the identity is never stored or shown. Stored
credentials without an identity (the CLI answers that way offline), a
partial login, a failed or unrecognised status reply all record a failed
check, never "not signed in"; Grok Build's own `unauthenticated` reply records
not signed in. When `CURSOR_API_KEY` or `CURSOR_AUTH_TOKEN` is set the status
command is not run, because it describes the stored login, not that
credential. The recorded version is the date part of Grok Build's version
(`2026.09.18`), so earlier looptender builds still read the catalog. The
panel offers Check for a Grok Build account but never runs it on its own: no
Grok Build build is pinned, so the check runs whatever `agent` is on PATH.

    looptender accounts add --label "Example external" --provider bb \
      --selection externally_managed --json

No credentials, email or provider account identifiers are accepted as fields.
Choose a plain-text label of up to 120 UTF-8 bytes. For example, 40 copies
of the Thai letter `ก` use all 120 bytes. A label does not prove account identity.
The catalog holds at most 64 entries.

## Remove an account from the catalog

From v0.6.0, in Studio, open **Accounts**, choose the provider and select
**Remove…** under the account name. Review the references before confirming.
This requires a local session with changes enabled. In a build without the
button, use `looptender accounts list` to find the connection ID, then run
the command below.

    looptender accounts remove --id CONNECTION_ID [--revision REVISION] [--json]

Removes only the catalog entry from `accounts.json` (and requires `--revision`
to match when supplied). It never touches, signs out, or deletes provider
credentials, logins, or configuration directories on disk, and it reports any
registered loop routes that still name the removed account ID so you can update
them or check with `looptender doctor`. When the panel is started with
`--allow-changes`, each account card on the Accounts page also offers a reviewed
**Remove from catalog** action with the same guarantees.

## Choose the order Accounts shows

    looptender accounts order [--json]
    looptender accounts order --set ID_OR_HANDLE,ID_OR_HANDLE,... [--json]
    looptender accounts order --id ID_OR_HANDLE --move up|down|first|last [--json]
    looptender accounts order --reset

The first form prints the order the Accounts page, `accounts list` and the
panel show entries in. `--set` puts the named entries first, in that order,
and keeps the rest after them in their current order; `--move` moves one entry;
`--reset` goes back to the order the entries were added in. An entry added
later shows last; a removed one drops out.

This is display order only. It is kept in `display-order.json` beside the
catalog, a private file of its own, so the catalog is never rewritten for it:
no entry's revision, binding or evidence changes, and an older build that
reads the catalog is unaffected. Route order, preferred routes and loops never
read it. An unreadable order file is ignored for display (entries show in
catalog order) and replaced by the next `--set` or `--move`.

In a panel started with `--allow-changes`, Accounts shows a handle and ↑ ↓
buttons on each card. Drag a card by its handle with a pointer, or use the
buttons from the keyboard, a screen reader or touch (the handle is a drag grip
only and is hidden from assistive technology); while the order is display-only
the page saves the whole order as soon as a row moves, with no Save button, and
shows Saving…, Saved or why it failed under the moved row's buttons. When the
order is linked to the default route order, moving opens a review that lists the
loops it changes; only routes of the same provider trade places
([default routing](accounts-default-routing.md#default-account-priority-order)). Moving is offered on the unfiltered list only. The personal
usage reserve slider in the same table saves when you let go of it, the same way.

## Explicit status check

    looptender accounts check --id CONNECTION_ID --json
    looptender accounts list --json

The Accounts page names this command in its footnote and in a card's
"To check again" line.
Run it yourself to record a new observation for one entry; the panel never runs
it. CONNECTION_ID is the opaque ID that accounts add returned, also listed by
accounts list.

Check runs only the selected executable's version command, then Claude's
auth status --json or Codex's login status. After Codex reports login, it also
starts the selected `codex app-server`, sends `initialize`, `initialized`, and
`account/read` with `{"refreshToken":false}`, then terminates that owned process.
Each command has a five-second deadline and 64 KiB stdout limit; stderr is
discarded. The commands do not
receive the variables of the session that ran the check (the list below). Version output must
match the existing diagnostic version format. A recognized version string is
not a guarantee about every release's behavior. No sign-in, explicit token
refresh or model request runs.

For an entry with no check yet, the Accounts page can show that a login file is
missing or expired. On Windows it shows neither, because Looptender does not
read login files there. Run the check instead.
The provider's own status command may contact its account service.

Claude uses the existing diagnostic loggedIn/exit semantics; Codex exit zero
reports credentials present and a nonzero exit is ambiguous. No account identity
is inferred. Only allowlisted broad Claude subscriptionType strings and Codex
ChatGPT planType values become reported plan evidence.
Raw max displays as Max. Unknown plan values are discarded; no numeric tier,
capacity or quota is inferred. Codex retains only the plan value, fixed
`codex account/read` source and
observation time, plus an allowlisted unavailable reason; email, account IDs,
credentials and raw RPC/error data are discarded. Plus, Pro and other known
tiers are labels, never capacity claims. Null accounts, API keys, unknown tiers,
unsupported older CLIs, malformed responses and failed/timed-out reads have
distinct unavailable reasons. Older login-only snapshots say to check again.
A successful login check stays independent of a failed plan read. A transient
plan failure preserves an earlier plan as stale with its original time and
`plan.reason`; an authoritative null, API-key or unrecognized plan clears it.
Unsupported or malformed responses withhold the plan as unavailable.
A Claude card without a plan says why: "Claude Code's status reported no
recognized plan." after a login,
"No plan is read without a login." after none, and "Not checked" before any
check. Claude checks with no reported plan need no action; the card's JSON carries the
reason as `plan.missing` (`not_recognized`, `no_login`, `not_checked`,
or the specific Codex plan-read reason). A check that established no login
leaves the plan Unavailable.

The catalog records no model: a route chooses the model, and a check never
calls one. The page says so in one line instead of showing configured and
actual response model rows; `configuredModel` and `observedModel` stay in the
JSON with `missing: not_recorded`. A requested/probe model or configuration
fingerprint is not an actual response model or verified account identity.

The page's Routes row says whether a route [names the entry](#say-which-account-a-route-uses),
from the routes the panel read ("A route names this account."). When none
does, it says "No route names this account yet. Add `account: <ID>` to a route
to link it", with the ID filled in under **Show identifiers**. When not every
loop or route could be read, it says the answer is not known rather than
none. The panel data carries this as the card's `routes` (`named`, `none`,
`unknown`); `accounts list` does not read routes and leaves it out.

When routes name the entry, the Routes row lists each of them, the loops that
use each, and each route's own recorded usage reading; readings of different
routes are never merged. It says once "assigned by you · identity not
verified", and under a BB thread route "assigned by you · not verified for BB
threads (account set per project)". A route that names the entry but whose
check found a mismatch is still listed, says what its check says in place of
"assigned by you", and its reading is not counted for the entry. The card's
summary is from those readings, never merged: if any route's reading had a
window used up that has not ended, the newest such, naming its route when the
card has more than one ("opus-example: Five-hour allowance was out when read
2 h ago · resets in 3 h"); otherwise "Not out when read 2 h ago" from the
newest reading, or that no reading is recorded.
Being out is information, not a warning.

### Which login: a fingerprint, never the identity

Released in v0.4.0.
- **What is kept.** For a Claude entry, `accounts check` also keeps a fingerprint of the login that `claude auth status --json` reports: the account's email address and organisation, keyed with the catalog's own salt (HMAC-SHA256, 128 bits). The identity is never stored, printed or sent. The fingerprint means nothing outside this catalog. It is kept in `account-logins.json` beside the catalog, a record older builds never read, with the check that saw it and the different fingerprint before it, if the login changed.
- **What it says.** Each account card (`accounts list --json`, the panel's Accounts) gains `login`:
  - `same_as`: "Same login as <other label>." when another entry of that provider has the same fingerprint, so two entries are one subscription;
  - `changed`: "A different login than when checked on <date>." when the entry's directory was logged in to another account since its previous check, so its label may name the old login;
  - `checked` otherwise.
- **When it is checked.**
  - Each `accounts check`.
  - Automatically when a check finds the loop's active target at a usage limit and its route states the entry (`account`). That runs the same cheap check (the CLI's `--version` and `auth status`, with no model request), at most once an hour per entry, and never on a dry run.
  - A route that states no account is not checked, because which login it uses is not known.
- **Codex** reports no identity in `login status`, so its entries have no fingerprint.

### Routes with unknown accounts

Only catalog entries count as selected accounts in the Accounts page and
sidebar. Routes that do not explicitly name a catalog entry appear in a
separate **Routes with unknown accounts** section, with their configured
context, loops and each route's own recorded usage reading. Configuration
contexts are not additional accounts: several routes may use one selected
account, and the page cannot tell without an explicit binding. Provider,
model, group and inherited or matching directories do not establish an
account identity or a distinct subscription. The page offers no inferred
account match or per-context command to register another account.

These rows come only from loop configurations and the catalog. Nothing on
the computer is searched, no provider is called, and nothing is adopted.
After checking which account a route uses, assign it explicitly with
`account: <ID>` in its loop configuration. The bounded panel data retains
`accountUses` (catalog cards first, then configuration contexts; route and
loop keys only); these contexts are presentation groups, not account counts.

Above the cards, **Add an account** gives the `accounts add` command to copy
for three cases: another subscription of a provider you use (sign in with the
provider's own tool in a new folder, then name that folder as an
explicit_directory entry), a provider that manages its own login (Grok Build, BB:
externally_managed; a second Grok Build login is an explicit_directory entry naming
its `GROK_HOME`), and an API key (its own entry; the key is never taken).
Values the page cannot know are placeholders (`ACCOUNT_LABEL`, `PROVIDER`,
`FOLDER`), each explained in one line. It is open when there are no accounts,
under three sentences on what an account, a route and a loop's order are, and
closed otherwise. The page runs none of these commands.

A check's successful command exit means its minimized observation was saved;
it does not mean login passed. Inspect auth state and reason. Missing/corrupt
storage or a concurrent selection change refuses the operation. An overlapping
check for the same selection returns skipped. A recognized absent login,
unavailable result, timeout or cancellation is recorded as such. A latest
check that produced no login result, including one refused because the context
changed, preserves the previous recognized observation and its original time.
The card keeps showing that login and plan with their own age, not as refreshed,
with one line, marked "Needs you", saying when the latest check ran and why it
gave no result, for example "could not be compared: the context differs from
the selection". A
card with no earlier recognized observation shows Unavailable and the reason.

Nothing checks again on its own, so the page shows each observation's age in
plain words ("Checked 3 h ago") and never as a warning. A login or plan
observation older than 24 hours adds "· check again to confirm", and the card
shows the check command to copy (its connection ID appears only with
**Show identifiers**). Warning style, with the words "Needs you", is
kept for what a person must act on: no login reported, a latest check that
failed (timed out, was cancelled, or did not establish a result), or a changed
context. A card whose provider is externally managed, or that was never
checked, is not a warning. Age is not health, quota, account-identity
verification or permission to act. Ordinary page refresh never refreshes login
evidence.

In the data, each evidence keeps `freshness` (`stale` five minutes after the
observation, and always for an observation kept after a failed check) for
existing consumers, and adds
`ageSeconds` and `checkAgain`. Each card adds `needsPerson` and, when it is
true, `attention`: `no_login`, `check_failed` or `context_changed`.

Each card also carries `status`, the one plain line the Accounts page shows
first: `state` is `signed_in`, `not_signed_in`, `needs_review`,
`check_failed`, `not_checked` or `unsupported`, with `text`, and, when
something would change it, `action` (`review_selection`, `sign_in` or `check`)
and `actionText`. `needs_review` comes from whether the reader's own
environment matches the entry's binding, so a card that reports a login from
the session that added it still says it needs review in a panel where that
binding does not hold, and a context change recorded by another session's
check is not repeated where the binding does hold. The line never states a
quota; quota windows (used share, reset time and reading age) appear only from
a saved reading, and otherwise the card says why there is none.
`looptender accounts add` and `update` print the same line under each entry.

## Several accounts of one provider

One person can keep several accounts of the same provider apart. Each account
is a separate catalog entry with its own login context and its own label. The
label is plain text you choose. looptender never derives, generates or checks
it, and it is not evidence of which account a context is signed in to. See
[Accounts, plans and provider terms](accounts-and-provider-terms.md) for the
dated operational reading of credentials, refusals, restrictions and
multi-account plan rules.

**Confirmation when configuring a second subscription of the same provider (from v0.6.0).**
Using multiple subscription accounts of the same provider may conflict with
provider terms; a metered API route (`billing: metered`) or another provider
avoids that risk. When `init`, `fallbacks add` or `routes add` would leave a
loop or the standard route list with two or more distinct subscription accounts
of the same provider (different account directories, default login plus an
explicit account directory, or different catalog account IDs), the command asks
once interactively for explicit confirmation before writing, and non-interactive
runs (`--non-interactive` or `routes add --yes`) refuse without
`--confirm-second-account`. Adding another provider, another model on the same
account, or a `metered` or `local` route does not prompt. `looptender doctor`
also emits one advisory `routes.second_account` warning when a loop or the
standard route list configures two or more subscription accounts of the same
provider, without failing valid configurations.

**Several Claude Code subscriptions.** Sign in to each one in its own config
directory with the official Claude Code tool, then add one explicit_directory
entry per directory. The directory is the CLAUDE_CONFIG_DIR that entry selects.
The default login (`~/.claude`, with CLAUDE_CONFIG_DIR unset) is an `inherited`
entry: an explicit directory is for a second, separate config directory, and
naming `~/.claude` explicitly selects a different login context (see the
warning above):

    looptender accounts add --label "work" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/claude-work \
      --cli /usr/local/bin/claude --workdir /projects/example --json

    looptender accounts add --label "personal" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/claude-personal \
      --cli /usr/local/bin/claude --workdir /projects/example --json

**Switching between them at a limit.** With two or more Claude Code
subscriptions connected, the "Switch subscriptions at a limit" switch on
Studio's Accounts page lets a session at its limit continue on the next one
with room. The first time it is turned on, the same reviewed step installs the
router's background service (two launchd jobs on macOS, two systemd user
services on Linux) and then points `~/.claude/settings.json` at it; no
terminal is needed. If this computer's default Claude Code login is not an
account yet, and it would be the first or second subscription, the same dialog
asks for a name and adds it first, reading no credential. It refuses, naming
the setting, when a setting or variable such as `apiKeyHelper` or
`CLAUDE_CODE_OAUTH_TOKEN` can choose that login. Only a person can turn it on, from Studio opened outside
BB. Turning it on is also the opt-in to spreading: while it is on, a new
conversation may start on another of your subscriptions of the same provider
when the first is near its limit or its usage reading is old, and the review
says so. Turning it off leaves the service installed and idle. See
[turning it on](design/router.md#turning-it-on-as-built).

**Several Codex accounts.** Use a separate CODEX_HOME for each account and add
one explicit_directory entry per home, in the same way. Codex keeps its
credentials under that home ([fallbacks](fallbacks.md)), so separate homes are
separate logins. The check reports only whether credentials are present: exit
zero means present and any other exit is ambiguous. The separate structured
`account/read` distinguishes a ChatGPT plan from an
API-key account without retaining identity. Neither read verifies which
provider account the owner meant; real-account acceptance remains unrun.

**An API key beside a subscription.** Give the key its own entry with its own
label, for example "api-team". If you use the key through the provider CLI, sign
in with it in its own config directory or CODEX_HOME and add an
explicit_directory entry for that directory. If it reaches the CLI only through
the inherited environment, the entry is inherited, which is not an isolated
login. A key used with no supported CLI can be an externally_managed entry with
--provider other. In every case the key itself is never a field: looptender
never stores or reads it, and the entry records only the label and the
selected context. A Claude Code key in its own account directory can also be
recorded as a metered account with `--billing metered --key-source`
("Catalog schema 5" above).

**Route account groups are separate labels.** A route's group (shown in the
panel as its account group) is also free text you choose. It names the usage
limit the route draws on and is not checked against any login or against these
entries. A route can name an entry with its own `account` field (below); the
group stays a separate label either way.

**BB thread routes have no per-thread account.** BB selects the config directory
per project, not per thread, so neither a route nor a catalog entry can pin a BB
thread to an account. A local probe for a BB route reads the CLI on this
computer, which is BB's login only when they share it
([fallbacks](fallbacks.md)).

## Which account a BB route is observed on

BB runs its agents itself and reports no account for a thread, so a BB route that
states no account used to read "Unassigned · Account unknown" everywhere. Two things can
be observed without reading any credential: the Claude directory (`CLAUDE_CONFIG_DIR`),
or its absence, in the environment BB gives a Claude Code thread; and, when `accounts use`
or Studio asks, BB's own settings for the thread (below). Looptender records that per loop and
says what it shows, with how old it is:

    account (a BB Claude thread): running on the directory of Example studio · login last checked 2030-01-01 (seen 5 min ago, in a BB thread's turn)

- **It is a directory, never the account.** A directory can be logged in to another
  account at any time, and BB can be given another directory at any time. The words are
  always "the directory of <label>", with the date that entry's login was last checked
  (`accounts check`), and whether that check found a different login than the one before.
- **It is as old as it says.** BB applies the directory to each agent process when it
  starts, so what one process saw says nothing about a later one. Two sources, and both
  carry their age on every surface (the first can also run as a hook):
  - `looptender route-account note -c CONFIG`, run in the loop's own BB Claude thread,
    records what that thread runs with at that turn. This is the better source. From
    v0.7.0 a [hook you add](#record-it-at-each-turn) can do the same at each turn.
  - A supervisor started from the loop's own BB Claude thread records the directory it was started
    with, **dated at the supervisor's start**. A process's environment does not change
    after it starts, so later checks do not make it newer: "seen 9 h ago, in the
    environment a supervisor was started with" means exactly that. It never replaces a
    newer observation.

  Both record only when `BB_THREAD_ID` is the thread the loop's configuration names. A
  supervisor or command run from another thread (a coordinator starting a lane's
  supervisor, for example) records nothing: that thread's project can give BB another
  directory.
- **No `CLAUDE_CONFIG_DIR` is the default login; any value is a directory.** A BB
  Claude thread with no directory in its environment is on Claude Code's default login.
  Both sources record that the variable was unset (no directory is stored), and it
  matches only the catalog's `inherited` Claude Code entry. A thread with
  `CLAUDE_CONFIG_DIR` set to any value, `~/.claude` included, is recorded as that
  directory and matches only an `explicit_directory` entry naming it: Claude Code keeps
  the login of a named directory under a different key from the default login's, even
  when the directory is `~/.claude`. Matching uses the router's own rule for that key
  (`ClaudeKeychainService` with `ClaudeSelectedDirectory`), not a copy. With no matching
  entry it reads as no saved account, and the suggested command adds one with
  `--selection inherited` or `--selection explicit_directory`.
  A supervisor run as a service has BB's thread variables cleared, so it records
  nothing; `route-account note` from the thread does, typed or as the
  [hook](#record-it-at-each-turn).
- **Anything else that can choose the login records nothing.** A directory says which
  login Claude Code uses only when nothing else chooses one, so the check fails closed,
  by parts of names rather than a fixed list. For Claude Code, any `ANTHROPIC_*`
  variable (except the model names) and `AWS_BEARER_TOKEN_BEDROCK` reads as a choice, and
  so does any `CLAUDE_*` or `CLAUDE_CODE_*` variable whose name after the prefix
  contains `OAUTH`, `API_KEY`, `KEY`, `TOKEN`, `AUTH`, `CREDENTIAL`, `ACCOUNT`,
  `SECURE`, `LOGIN`, `PROFILE`, `BEDROCK`, `VERTEX`, `FOUNDRY` or `CONFIG`, or starts
  with `USE_`. `CLAUDE_CONFIG_DIR` itself is the directory, and
  `CLAUDE_CODE_MESSAGING_TOKEN`, which a Claude Code session's harness sets for its own
  messages, is not a login. For Codex, any `OPENAI_*` or `CODEX_*` variable other than
  `CODEX_HOME` and the sandbox markers reads as a choice. Claude Code's settings files
  are read too, for key names only: `settings.json` and `settings.local.json` in the
  directory in use and in the thread's working directory and each folder above it
  (under `.claude`), and the managed settings file. A top-level key whose name contains
  `auth`, `key`, `token`, `login`, `credential`, `helper`, `provider`, `account`,
  `profile` or `base_url` (except `includeCoAuthoredBy`, a commit setting), an `env` key
  that reads as a choice or `CLAUDE_CONFIG_DIR`, or a file that cannot be read, records
  nothing (a settings path that is not a regular file, or a link to one, counts as
  unreadable and is never opened, so a pipe or device there cannot stall a check), and `route-account note` names what it found. Values are read only as part of
  parsing the file; they are never used, kept or shown.

  When a record is read, the settings of the account it matches are checked again
  (Claude Code's `settings.json` and `settings.local.json` in that account's directory and the managed file;
  Codex's `config.toml` in its directory and the system files
  `/etc/codex/managed_config.toml` and `/etc/codex/requirements.toml`, by the same key
  names), so a setting added since the record makes the loop "unknown". The project's
  own settings are checked only when the record is made. Claude Code's macOS
  managed-preferences profile is not read, so a login chosen there is not seen.
- **Only from that provider's own thread.** An observation is recorded only where the
  environment is a BB thread (`BB_THREAD_ID`) running Claude Code (`CLAUDECODE`).
  Nothing is inferred for another provider from it. **Codex threads record nothing** (no
  marker has been verified on a Codex thread); they are placed only from BB's own
  settings, below. A supervisor run as a service records nothing either.
- **A directory cannot be passed in.** The command takes no directory and no provider:
  it records only what the calling thread's own environment shows.
- **It is only what a local process reported.** Looptender cannot check that the process
  really was a BB thread: anything running as you can set those variables, or write the
  file. So the line is a dated, sourced report, shown for a person to read; nothing
  decides on it. It is also one thread's report, or one supervisor's start, not a
  statement about every thread BB runs: a session that began before BB was given another
  directory still reports the old one.
- **BB's own settings, when Studio or `accounts use` asks.** A BB thread whose route
  states no account is checked against BB's settings. Only `accounts use` and a panel process not
  started with `--offline` (the one Studio starts) ask BB, on any read of that process's
  data, whichever page or client makes it; checks, `status`, `panel list`,
  control reviews, the remote view and `--offline` never do, and show only recorded
  observations. `accounts use` and Studio's Accounts page place loops with the same
  function, from the same registry, records and settings, so they show the same
  placement; the only difference is that Studio never waits for BB (below).
  - **Finding bb.** Studio's panel runs with the system's PATH, where a bare `bb` (a
    Node script on macOS) usually cannot be found or run. When the configured `bb` is a
    bare name that is not on the caller's PATH, the read uses the program a loop's
    supervisor last ran and the PATH it ran it with (`bb-program.json`, below), then the
    path the supervisor recorded in `state.json` (`bbPath`) on its own. A `bb` that is
    found (a path in the configuration, or a bare name on the caller's PATH) but starts
    with `#!/usr/bin/env node` while `node` is not on the caller's PATH is run with the
    PATH of a `bb-program.json` that names the same file; with no such record it is run
    as it is, fails, and its loops read "BB not read". Either program
    must have the configured name and still be an executable regular file owned by you
    or root and not writable by everyone. `bb-program.json` must be a private regular
    file of yours (not a link); otherwise it is ignored. From its PATH only folders that
    exist, are named by a clean absolute path, are owned by you or root and that no
    group or other user can write are kept, so `bb`'s `#!/usr/bin/env node` can only
    find `node` in such a folder. A Homebrew folder writable by the `admin` group is
    left out this way. With none of these, the read fails and the loops read
    "unknown". Every loop with the same bare name uses the same program.
  - **Settings that choose a login make the account unknown.** When BB's machine
    variables (`bb machine env list`, for every project or for the thread's project)
    name any variable from the login-related families above, the loop reads "unknown",
    even with a record: a recorded directory does not win over a setting that chooses
    the login another way. BB shows names, not values. The project folder BB gives the
    thread (`bb thread list`, one call per 200 threads), and each folder above it, are read the same way: Claude
    Code's `.claude/settings.json` and `settings.local.json` and Codex's
    `.codex/config.toml`, by key names only and by the same rule as above: a key or
    table name containing `auth`, `key`, `token`, `login`, `credential`, `helper`,
    `provider`, `account`, `profile` or `base_url` (outside `mcp_servers`, which starts
    tools, not Codex's login). So are the account's own settings: `settings.json` in its
    Claude Code directory and the managed settings file, or `config.toml` in its Codex
    directory and Codex's managed and requirements files under `/etc/codex`. Any of
    these, or a file that cannot be read, reads "unknown".
  - **A record that disagrees with BB's settings is unknown.** A record of the default
    login while BB's settings now name `CLAUDE_CONFIG_DIR` (or `CODEX_HOME`), or a
    record of a named directory while they name none, reads "unknown": BB's threads
    may have moved since the record. A record that agrees with them stands.
  - **Settings that cannot be read make the account unknown.** A failed `bb` command,
    more than one machine, a thread on another machine, a plugin that can add
    variables of its own or cannot be read, or no reading yet all read "unknown".
  - **With no record, the default login.** A loop with no record for its provider (a
    Codex thread, or a Claude thread nothing has been noted from) is placed on the
    default login, `~/.claude` or `~/.codex`, only when the settings were read and name
    none of the variables above, nor `CLAUDE_CONFIG_DIR` or `CODEX_HOME`.

  A plugin adds a provider variable from its code (`experimental_contributeEnv`), not
  from its manifest, so looptender reads each enabled plugin's JavaScript and
  TypeScript files for that call, leaving out type declarations (`.d.ts`), `.git` and
  the plugin SDK (any `node_modules/@get-bb` folder, so a plugin that kept its own code
  there would not be found). A link directly inside a `node_modules/.bin` folder (a
  package's command shim, such as `tsc` or `esbuild`) is skipped: not followed, not
  read and not a failure. Any other linked file or folder in a plugin counts as
  unreadable.
  A plugin with more than 5,000 such files, a file over 16 MB or more than 256 MB of them
  in all reads as unknown. Each plugin's folder is read at most once every ten minutes,
  and the result is reused in between, whether it found the call, found nothing, or could
  not finish (over a cap, a link, a read error); a read cut short by a cancelled request
  is not kept. The list of enabled plugins is read every time.

  The account is then the one catalog entry of that provider on the default login, by
  the same rule as a record of an unset directory: for Claude Code only an `inherited`
  entry (an `explicit_directory` entry naming `~/.claude` is a different login); for
  Codex an `inherited` entry or one naming `~/.codex`, since Codex keeps its login in
  the directory. Two such entries read "ambiguous" and none reads as no saved account. In `accounts use` the loop is
  `observed` with `observedSource` `bb_environment` ("from BB's settings" in text), dated
  when the settings were read. `accounts use` waits for the read. Studio's Accounts page
  never waits: it uses the last read, at most three minutes old, and starts a new one in
  the background when the last is more than two minutes old, so the first view after a
  start, or after a quiet spell, reads "unknown". Settings changed in BB since the last
  read are not seen until the next one.

  One read asks BB for the machine (`bb machine list`), then its variables and its
  plugins at the same time (`bb machine env list` and `bb plugin list`, with the plugin
  read above), then every thread at once (`bb thread list --thread …`, at most 200 per
  call), then each project's variables once, at most four projects at a time. A thread
  BB does not list, or lists twice, reads "unknown". The machine and folder of each
  thread come from the `environmentHostId` and `environmentPath` fields of that list,
  which `bb thread list --help` does not document (bb 0.51.0 returns them); a `bb` that
  leaves them out makes every thread read "unknown", never a placement. `accounts use` reads plugins every
  time it runs, since each run is a new process; the ten-minute reuse applies within
  Studio's panel.

  Gaps remain. The environment BB itself was started from cannot be read, so a login
  variable set in the shell that started BB is not seen and the placement can be wrong.
  BB shows variable names, not values, so a `CLAUDE_CONFIG_DIR` (or `CODEX_HOME`) that
  BB's settings still name but now point somewhere else is not seen: the record stands
  until the thread notes again, and the line's age says how old it is. Variables set
  with `bb-app env set`, and a login chosen in Claude Code's macOS managed-preferences
  profile, are not read either.
  A plugin that adds variables through a helper of another name, or from code outside
  its folder, is not found. A supervisor started from another thread records nothing for
  the loop (above), so such a loop depends on its own thread's note, typed or from the
  hook, or on these settings.
- **What is kept.** `route-account.json` in the loop's state directory: the provider, a
  digest of the directory under a random key kept in the same file, the time and the
  source. The path is not stored in plain text, and none appears in status, the panel or
  the menu. That is not the same as unrecoverable: anyone who can read the file can
  test a guessed directory against the digest. The file is private (mode 0600; a record
  others may read, or a link, is not trusted). It is not part of the state format; an
  older build ignores it.
- **When it says unknown.** Nothing observed; the observation is more than a day old;
  the record or the catalog cannot be read; more than one entry names the directory;
  a setting or variable can choose the login; or BB's settings cannot be read or
  disagree with the record (see BB's own settings above).
  A stored observation dated in the future (a clock that jumped) reads "unknown" and is
  replaced by the next capture.
  Each says which, and how to observe again.
- **A directory no saved account names.** Status and the map say so and give the command
  that saves it, to run in a BB thread:
  `looptender accounts add --label NAME --provider claude-code --selection explicit_directory --account-dir "$CLAUDE_CONFIG_DIR"`.
- **Where it shows.** `status` (text and `routeAccount` in JSON); the old page's map (from v0.6.0 only in
  `dock` on Windows), where such a route hangs off that account with an **Observed** badge instead of
  **Unassigned** (or **No saved account**), with the age in its description; and the
  line of a loop waiting on a usage limit in `panel list` and the menu: "A BB Claude
  thread was on the directory of Example studio 3 h ago (weekly limit (all models),
  resets 5 Jan 04:00 UTC); Example workshop has 62% left, read 20 min ago." Labels are
  cut to 16 characters on that line so the whole of it fits the menu's row.
- **When it differs from the route.** A route that states an account keeps the person's
  statement: the loop is still counted on that account. When a fresh observation names a
  different saved account, or a directory no saved account names, the observation is
  shown next to it as a mismatch. For example, `status` says "using the directory for
  Example B, but its route names Example A · unclear whose limits apply · login never
  checked". The directory alone cannot tell you whose limits apply. The JSON
  `routeAccount` carries `configured` and `differs: true`. The old page's map shows
  **Check mismatch** and Studio shows the explanation in the loop's `accountNote`.
  There is no mismatch warning if nothing was observed, the accounts match, or
  both entries have the same recorded login fingerprint. Status and the map describe
  the loop's current route, which may differ from its first one.
- **What it does not do.** Nothing decides on it, nothing is switched, and no model provider is
  contacted; only BB's own list commands are run, when `accounts use` or Studio asks. Looptender has no control over which directory BB uses.

### Record it at each turn

From v0.7.0. A loop supervised by a service has nothing that records its thread's
directory unless someone runs `route-account note` there. A Claude Code hook can do it at
each turn. It is opt-in: print the settings and add them yourself, because looptender
never writes to a harness's settings.

```sh
looptender cortex hook print claude-code --route-account
```

This adds one entry to the [Cortex snippet](cortex-check-turn.md#turning-it-on):

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "looptender route-account note --hook claude-code </dev/null >/dev/null 2>&1 || true",
            "timeout": 5,
            "async": true
          }
        ]
      }
    ]
  }
}
```

Put it in the `hooks` section of the user settings in the directory BB gives the
project's threads, or in the project's `.claude/settings.local.json`. One entry serves
every loop. If you want only this hook, copy only the `UserPromptSubmit` entry.

- **What it records.** The same observation as `route-account note -c CONFIG`, by the
  same rules and in the same file, shown in the same words ("in a BB thread's turn"). It
  finds the loop from `BB_THREAD_ID` in looptender's own session records. The same
  observation is written again only once it is ten minutes old, so the age shown can be
  up to ten minutes more than the time since the last turn.
- **When it records nothing.** No loop, or more than one, has recorded this thread
  (a loop that used the thread earlier counts); the loop is not a BB loop on Claude Code,
  or its configuration names another thread or state directory; something else can choose
  the login; or a file it needs cannot be read or written. It says nothing in any of these
  cases. To see why, run `looptender route-account note -c CONFIG` in the thread; when
  that does record, the session records are the difference.
- **What it does not do.** It prints nothing, always exits 0 and does not read the
  prompt. It reads no credential and no transcript, runs no other program, makes no
  network or model call, and switches nothing. No check, send, route choice, hold or
  switch reads the record.
- **To remove it,** delete the entry. The last observation reads "unknown" after a day.

Tested with fixtures only. That Claude Code runs a settings-file hook in a thread BB
drives, and that the hook sees `CLAUDECODE` there, has not been checked; if either is
false, the hook records nothing and the line keeps reading "unknown". There is no hook
for Codex threads.

### In use and next, on Studio's Accounts page

Studio shows, per provider, the account in use and the next one at a limit, and marks
those two rows. Both come from structured state only:

- **In use.** Every account a loop is placed on by a stated route account or an
  observation above, including BB's own settings for a BB thread with no record: the
  same placement `accounts use` gives. With subscription switching on and the router answering, also the
  Claude Code subscription the router last answered on, if within the last hour, named
  "(router)" beside the loops' accounts. The router's answer can be for any session in
  the directories it covers, including one that is not a loop, so it never hides or
  replaces a loop's account, and an account in use is never "next". With neither,
  "unknown", followed by why, counted over that provider's loops: "In use: unknown
  (no saved account: 4 loops; observation too old: 1 loop)". The reasons are those
  `accounts use --json` gives each unknown loop (`reason`), in words: "reading BB"
  (`read_pending`, the background read has not finished), "BB not read"
  (`bb_unreachable`, `bb` could not run or did not report one machine), "BB settings
  unverified", "no saved account", "observation too old", "not observed" and the
  others above. A provider no loop runs on reads "In use: no loop runs on it", but
  only when every loop was read. Each account placed by an observation shows its age ("seen 3 h ago", the
  oldest when several loops are on it), and the router's answer shows when it was
  given ("answered 5 min ago"); a stated account shows none.
- **Next.** Where work goes when the account in use is full, by the router's own rules:
  an account is full from 98% used in any window and avoided from 90%, the same
  thresholds the router uses (one function in `internal/router/route` serves both).
  - **With switching on and the router answering,** next is the router's own answer: the
    account the router would place new work on if the one it last answered on were full,
    from its own readings, holds and balancing, among Claude Code subscriptions only
    (`router status --json` reports it as `next`, with each subscription's `room`).
    Accounts it passes over are named: used up, paused (held after a limit, turned off,
    or waiting for a person), nearly full, or "login held". A subscription the provider
    restricted (a 403 with the provider's structured error) is never next: the router
    keeps the restriction across restarts and Studio's Accounts data shows it on the
    account as `restrictedAt`, the time it was first seen, with a line under subscription
    switching; `restrictionUnsaved` marks one the router could not save yet, which a
    restart would end. Only a person lifts it, from an ordinary terminal, with `looptender router
    retry --account <label> --lift-restriction`; a BB thread or supervised session is
    refused, and no successful request, usage reset or new login lifts it
    ([router design](design/router.md#claude-code-on-macos-as-built)). The
    router's own login state counts too, as when it places work: a subscription whose
    login it holds (unreadable, denied, expired, waiting for a person) is passed over
    and named "login held" whatever its room reads (`loginHeld` in `router status
    --json`), and one whose login it has not read yet makes next "unknown", because the router
    cannot say whether it could use it (`nextState` `unknown` in `router status
    --json`). An older router that reports no next, an answer that depends on the model
    (a model-only window past 90%), or a next that is an account a loop is on also reads
    "unknown".
  - **Otherwise** (Codex, Antigravity, or Claude Code with switching off), the line says
    "Next in order: …": the first account of that provider in the person's order, other than
    the ones in use, whose fresh reading is under 90% in every window; failing that, the
    first under 98%, marked "nearly full". Used-up accounts are passed over and named
    ("Next: Claude 2, after used-up Example C"); they keep their place in the order and
    come back when they reset. An account without a fresh reading before the answer, or a
    model-only window past 90%, makes next "unknown"; no account with room is "none". The
    order is never changed.

## Say which account a route uses

A route can state which catalog entry it uses, with an optional `account`
field holding the entry's ID (the 32 hexadecimal characters `accounts add`
prints). It goes on a loop's first route (`loop.account`), on a fallback in
`fallbacks.yaml`, or on a route in the [standard list](routes.md). Commands
write it for you: `routes add --account ID` for the standard list, and
`init --account ID` and `fallbacks add --account ID` for a loop's first route
and its fallbacks (v0.4.0). The guided `init` and `fallbacks add` list the
catalog's entries for the route's provider by name, and picking one by number
uses its directory, suggests a group made from its name, and states it. A
directory typed instead states nothing. Setup refuses an entry that `validate`
would reject, and also one it cannot compare but that does not fit: an entry
on the normal login for a route with its own directory, and, for a BB thread,
an entry for neither BB nor the thread's provider. The refusal names the
entries that fit.

    loop:
      adapter: claude
      provider: claude-code
      group: work
      account: 0123456789abcdef0123456789abcdef   # the "work" entry
      claude: {workdir: /projects/example, env: {CLAUDE_CONFIG_DIR: /private/example/claude-work}}

**Upgrade first.** Configuration files are read strictly: a looptender build
from before this field refuses a whole loop configuration or `fallbacks.yaml`
that contains `account`, naming the unknown field, and cannot supervise, show
or check that loop until the field is removed. It reads such a `routes.yaml` as
invalid: every loop that follows the list then has no other routes to hand off
to, and the `routes` commands refuse to change it. Add `account`
only after every build that reads the file knows it: the loop's supervisor
(its daemon or service), the panel, the BB plugin's CLI and the menu's CLI,
and for `routes.yaml` every loop that follows it. Check with
[`looptender build list`](operations.md#list-the-builds-in-use) (from v0.6.0; before,
the old page's Versions view), which lists each place a build runs and whether
it is behind, and with `doctor`, whose `supervisor.live_version` check compares the running
daemon's build with this one. Run `validate` with each of those builds if you
are unsure.

It is your statement. looptender never sets, derives or guesses it, and it
does not change how a route runs, is tested, is chosen or how its usage is
recorded. Nothing refuses to run because a route has no `account`.

`validate` and `doctor` compare it with the catalog, for consistency only:

- The ID must be in the catalog, the entry must be for the route's provider
  (an `other` entry stands for any provider the catalog has no word for, such
  as a defined agent), and when both the route and the entry name an account
  or config directory (`CLAUDE_CONFIG_DIR`, `CODEX_HOME` or `GROK_HOME` in the
  route's environment, and the entry's directory) they must be the same
  directory, compared after resolving the route's symbolic links. A Grok Build
  route whose entry names a login folder must set `GROK_HOME`, because without
  it Grok Build uses its default login.
  For a headless or command route a mismatch is a configuration error:
  `validate` exits 1 and `doctor` reports `agent.<route>.account` as an error.
- A BB thread route's statement is accepted as given, because BB has no
  account per thread. It is shown as "assigned by you; not verified". An ID
  that is not in the catalog is a warning.
- A catalog that cannot be read is a warning in `doctor` (`accounts.catalog`)
  and `validate`, never a refusal. A running loop never reads the catalog.
- No credential is read and no provider command is run. Messages name the
  entry's ID and label, never a directory.

`status --json` carries, on `primaryAgent` and `targetAgent`, and the panel
data carries, on each route of a loop (`catalogAccount`), an `account` object:
`id` and `label` of the entry the route names, `assigned` (`by_you` or
`none`) and `check` (`consistent`, `not_verified`, `not_in_catalog`,
`provider_mismatch`, `directory_mismatch` or `catalog_unavailable`). For a
route that names no entry it carries `context` instead: a hash of the
provider, how the account is selected (its directory, `inherited`,
`bb_thread` or `externally_managed`) and the quota group, computed as usage
identities are, so no path is included. Two routes with the same `context`
select the same account context as configured; that does not make them the
same account, and different contexts are not said to be different accounts.
The label and ID are shown as they are in the Accounts view. A loop's page
shows a route that names a consistent entry as "on *Label* · assigned by you ·
identity not verified" (for a BB thread route, "not verified for BB threads"),
and a route that names none as "Not assigned to an account." with its account
group. Each route on Routes retains its own dated probe reading and windows;
a shared context never selects one route's windows for another. Routes keep
their configured group and route labels, and Routes does not group them under
a catalog account label. Selected-context subscription quota on Accounts is separate evidence,
never a substitute for route readings.

## Change a selection deliberately

List JSON includes a private-command revisions map. Review the current entry,
then supply its expected revision and the complete replacement selection:

    looptender accounts update --id CONNECTION_ID --expect CURRENT_REVISION \
      --label "Example revised name" --provider claude-code \
      --selection explicit_directory --account-dir /private/example/claude-a \
      --cli /usr/local/bin/claude --workdir /projects/example --json

Update retains the opaque ID, assigns a new revision and clears old status.
It does not rename/move a provider directory. A changed context is not silently
accepted by check: review and update it explicitly first.

### Following the Claude Code launcher

Claude Code installs each version as its own file (for example
`~/.local/share/claude/versions/2.1.341`), points a launcher at the current one
(`~/.local/bin/claude`), and deletes old versions on its own, often several times a
week. looptender follows the launcher, so a Claude Code selection keeps working
across updates without being changed:

- A selection that names the launcher itself (the last component a symbolic link
  named `claude`, in a directory not reached through a link) is resolved to the
  build the launcher names at each check, review and read. `accounts add` and
  `accounts update` keep such a launcher as given instead of resolving it.
- A selection that names a versioned file in the standard layout,
  `…/.local/share/claude/versions/<version>`, follows `…/.local/bin/claude` from the
  same `.local` directory when that launcher names a file in the same `versions`
  directory, but only once the recorded version no longer exists. A version that
  is still installed stays pinned. Nothing is rewritten: the selection keeps its
  recorded path, and so its binding.
- Any other path is used as recorded, as before.

Newer versions install as an app bundle: `versions/<version>` is then a link into
`versions/bundles/<version>@<build>/claude.app`. Looptender takes the version it
shows from that folder's name. `accounts add` and `accounts update` record the
program inside the bundle when given `versions/<version>`, and such a selection
follows the launcher by the same rules as a versioned file.

The binding records the selection's path, so it holds across updates. The selection
snapshot and the usage grant's stamp record the resolved build's own file, so an
update counts as a changed program: a read in progress when the build changes is
not published, and a default usage grant is issued again for the new build. Every
read runs only a private copy of the resolved build whose signature was verified, as
described in [selected-context reads](#read-selected-context-subscription-quota).

In Studio, a Claude Code row whose program is missing (a path outside that layout,
or one with no launcher to follow) offers **Use current Claude Code…**. It points
that selection at the Claude Code launcher found on the search path or in
`~/.local/bin`, as `accounts update --cli` would, through a review and a
confirmation. It is offered only when the launcher names a build the usage reader
admits (signed by Anthropic and at least the minimum version), shows only versions
(no paths), keeps every other field, and runs the sign-in check once afterwards. If
the version cannot be read from the install, the row says so and names
`looptender accounts update --cli` instead. It
is a person's action, in a local Studio started with `--allow-changes`.

The sign-in check (`--version`, `auth status --json`) runs the resolved build.
Sign-in through looptender (`accounts connect` and the panel's Connect) follows
the launcher the same way and runs only a signature-verified private copy; see
below.

### Following the standalone Codex

**From v0.7.0, fixture-tested only.** The standalone Codex installs each version in
its own folder (for example
`~/.codex/packages/standalone/releases/0.177.4-aarch64-apple-darwin/bin/codex`),
points `~/.codex/packages/standalone/current` at the newest one, with
`~/.local/bin/codex` going through it, and removes older folders. looptender
follows it the way it follows Claude Code:

- A selection that names the launcher itself (a symbolic link named `codex`, in a
  directory not reached through a link, that goes to
  `…/.codex/packages/standalone/current/bin/codex`) is resolved at each check,
  review and read. `accounts add` and `accounts update`
  keep such a launcher as given.
- A selection that names a release, `…/packages/standalone/releases/<version>/bin/codex`,
  follows `current` from the same `standalone` directory, but only once the recorded
  program no longer exists and only to a release in the same `releases` directory. A
  release that is still installed stays pinned. Nothing is rewritten: the selection
  keeps its recorded path, and so its binding.
- Any other path is used as recorded. Other links, such as npm's or one straight to
  a release, are resolved when the account is added.
- With a custom `CODEX_HOME`, the launcher is not kept: the release it names is
  recorded, and is followed as above once it is gone.
- If a recorded launcher later goes somewhere else, the account says its program is
  missing. Select the current program with `looptender accounts update`.

An update counts as a changed program, as for Claude Code. looptender does not check
Codex's signature: sign-in checks and quota reads run the release as installed.

Codex installed as a Homebrew cask is followed in the same way, in Homebrew's
default prefixes only (`/opt/homebrew`, `/usr/local` and
`/home/linuxbrew/.linuxbrew`). Homebrew links `<prefix>/bin/codex` to
`<prefix>/Caskroom/codex/<version>/bin/codex`, points the link at the new version on
an upgrade and removes the old folder. That link is kept as the launcher, and a
selection that names a version which is gone follows the link of the same prefix. A
version that is still installed stays pinned.

In Studio, a Codex row whose program is missing offers **Use current Codex…** when a
launcher is found on the search path, in `~/.local/bin` or in Homebrew's prefixes. It makes the same
change as **Use current Claude Code…**, without the signature and version
conditions. The review names the program it will use, and confirm uses that one.
Without such a launcher, the row says to use `looptender accounts update --cli`.


Context binding includes provider, canonical executable (or the Claude Code
or Codex launcher, above) and working directory,
selection mode/account directory, home/config locations and the environment
variables that can select the selected provider's login. Values are
fingerprinted with a per-catalog keyed digest, never copied into storage.

The panel, the native menu, a terminal and an agent thread all start
looptender with different environments; the panel, for one, starts with only
`PATH`, `HOME`, `USER`, locale and `XDG_` locations. Fingerprint definition 4
binds the inputs below and leaves out the per-session ones that made an entry
look changed in every other session. The list is what was found by reading the
provider tools' own variable names (Claude Code 2.1.326, Codex 0.163.0 and
the installed `agy`), not a proof that nothing else can select a login: a
later release may read a new variable, and an unknown name in a tool's own
namespace stays bound for that reason.

| Class | Bound for | Variables |
|---|---|---|
| Configuration locations | every provider | `HOME`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME` |
| Effective user name | every provider | `USER`, as Claude Code resolves it for its macOS keychain item: the value when set and non-empty, else the operating system's user name, and one fixed account name for a value outside `[a-zA-Z0-9._-]`. So a panel that passes `USER` and a menu app without it agree when they would read the same item. The other tools also read `USER`; whether it selects their login was not established, so it is bound for them too. |
| Configuration directory | an inherited selection of that provider; an explicit selection binds its own directory instead | `CLAUDE_CONFIG_DIR`, `CODEX_HOME` |
| Credential and backend families | the provider they configure | Claude Code: `ANTHROPIC_*` (including `ANTHROPIC_CONFIG_DIR`); Codex: `OPENAI_*`; Antigravity: `GEMINI_*` |
| Cloud credentials, projects and endpoints | every provider | `AWS_*`, `GOOGLE_*`, `AZURE_*`, `CLOUDSDK_*` (such as `CLOUDSDK_CONFIG`, `CLOUDSDK_CORE_PROJECT`), `GCLOUD_*`, `GCE_METADATA_*` (the metadata credential endpoint), `CLOUD_ML_REGION`, `CLOUD_CODE_URL` (Antigravity's backend) |
| The tool's own namespace | the provider it belongs to; an unknown name stays bound | Claude Code: `CLAUDE_*` (such as `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_SECURESTORAGE_CONFIG_DIR`); Codex: `CODEX_*` (such as `CODEX_API_KEY`); Antigravity: `AGY_*`, `ANTIGRAVITY_*` |

Not bound:

- Session identity, tool invocation and per-session model options in a tool's
  namespace, each checked in the tool not to select authentication: the
  caller-session list that supervised turns already drop (see
  [what a supervised session inherits](operations.md#what-a-supervised-session-inherits)),
  `CLAUDE_AGENT_SDK_VERSION`, `CLAUDE_CODE_CHILD_SESSION`,
  `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_REMOTE_SESSION_ID`,
  `CLAUDE_CODE_BRIDGE_SESSION_ID`, `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID`,
  `CLAUDE_CODE_EXECPATH`, `CLAUDE_CODE_TMPDIR`, `CLAUDE_TMPDIR`,
  `CLAUDE_EFFORT`, `CLAUDE_CODE_EFFORT_LEVEL`, `CLAUDE_CODE_DISABLE_1M_CONTEXT`,
  `CODEX_TOOL_CALL_ID`, `CODEX_THREAD_ID`, `CODEX_SANDBOX` and
  `CODEX_SANDBOX_NETWORK_DISABLED`. Exact names only, in any letter case on
  Windows; Unix excludes only the exact case. A near name such as
  `CLAUDE_CODE_SESSION_ID_EXTRA`, or `CODEX_SESSION_ID`, stays bound.
- Another provider's variables: `CLAUDE_CONFIG_DIR` does not select a Codex
  login, and `OPENAI_API_KEY` does not select a Claude Code one.
- `LOGNAME`, which none of the tools reads.
- Proxies and CA bundles (`HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`,
  `NODE_EXTRA_CA_CERTS` and the others): they carry requests and do not choose
  the credentials sent. A sandboxed agent session sets its own proxy, which
  made every check from one look like a changed context. A proxy whose
  certificate is trusted can still change what a status or quota command
  reports; the binding never attested identity.

**What the binding does not cover.** Some inputs are passed to the
provider's command, can change what it reports, and are not bound. These are
the ones known so far; the list is not complete:

- `PATH`. Claude Code reads its macOS keychain item by running `security` by
  name, so a different `PATH` that finds another `security` can return
  another credential. Binding `PATH` would make every terminal, panel and
  menu app differ, which is the problem this binding was changed to fix; the
  executable itself is bound by its canonical path.
- Variables that change which code a tool loads: `DYLD_*`, `LD_PRELOAD`,
  `NODE_OPTIONS`.
- Proxies and CA settings: `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`,
  `NO_PROXY` (and their lower-case forms), `SSL_CERT_FILE`,
  `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`,
  `NODE_TLS_REJECT_UNAUTHORIZED`, `NODE_USE_SYSTEM_CA`. A proxy with a trusted
  certificate can change what a status or quota command reports.
- Codex model-provider keys: a Codex `config.toml` may name any variable as a
  model provider's `env_key`. Such a name is not bound unless it falls in a
  bound class. `codex login status` reads `auth.json`, `OPENAI_API_KEY` and
  `CODEX_API_KEY`, which are covered.
- On Linux, the secret-service session a keyring login is read through:
  `DBUS_SESSION_BUS_ADDRESS` and `XDG_RUNTIME_DIR`, for a Codex or Antigravity
  login kept in a keyring.
- Claude Code's remote and runner modes (`SESSION_INGRESS_URL`,
  `SELF_HOSTED_RUNNER_*`), which were not checked either way.
- Anything a later tool release starts to read.

So a binding that holds is not proof that the same login answered: it says
only that the bound inputs did not change. Run checks and the panel from
environments you control.

All of these variables still pass through to the provider's command as
before; only `envvar.SupervisorSession` is removed from execution.

An inherited selection reads its login from whatever environment runs the
check. If a terminal or agent thread sets `CLAUDE_CONFIG_DIR` and the panel
does not, the two would run different logins, and the binding correctly
differs. To use one account from several environments, select its directory
explicitly (`--selection explicit_directory --account-dir FOLDER`); the
binding then holds wherever the other bound inputs are the same.

**Definition-3 bindings (v0.3.0).** A binding recorded by v0.3.0 is accepted
only where its own rule still matches exactly: the next check from such an
environment records the definition-4 digest in its place, and quota saved
under it stays readable until then. That includes Antigravity entries, whose
check asks no CLI but still records the binding. Elsewhere the drift guard
cannot be verified, so the entry needs one explicit review, as definition-2
bindings do; after that it compares under definition 4 in every environment
with the same bound inputs.

**Definition-2 bindings require review.** A valid tagged definition-2 catalog
binding is never silently accepted or rewritten: review and explicitly update
the same selection (even if its paths are unchanged), then refresh quota.
Definition-2 quota cache evidence is not reused under a newer binding. Reads do
not modify either file. In a panel with changes allowed, open Accounts and choose
**Review selection for this panel…**. The review retains the exact provider,
label, executable, account-directory selection and working directory; it binds
a new revision to that panel's startup environment. Review the displayed paths
and authentication mode: inherited authentication may differ from a terminal,
and this action does not verify account identity. Confirmation clears prior
login/plan observations and invalidates prior quota. It makes no provider call,
changes no login/default or loop control, and does not refresh quota. Review
**Refresh subscription quota…** separately afterward. The native menu opens
Studio with changes allowed through **Open Studio**. In v0.5.0,
**Manage Account in Panel…** opens the old panel page. From v0.6.0,
**Manage Account in Studio…** opens that account in Studio with changes
allowed. The menu cannot revise a selection itself. Read-only panels offer guidance without a write action.

The single-use review pins the current revision, startup caller, effective
context and native path identities. Drift, a concurrent check/refresh, expiry or
replay refuses publication; a lost reply is never retried automatically. This
recovery supports selected Claude Code and Codex contexts; it makes no provider call. Claude retrieval afterward still requires its separately reviewed platform, native-image and isolation checks. The guard-tag family is retained so definition-2 readers also
refuse newer bindings instead of treating them as pre-tag legacy.
Authentication, provider, executable, directory, home/config
and other environment checks remain; the actual execution environment
and caller authority are unchanged.

**Entries recorded before keyed tags.** Earlier builds bound those session
variables too, and their digests cannot be recomputed without the old values.
A digest carries a keyed guard tag, so this build
recognizes an earlier one without a new stored field (older builds refuse
unknown fields). The first check of such an entry by this build is not reported
as a changed context: it runs, and records the current digest in place of the
earlier one, keeping the entry's revision and its previous observation. From
then on the binding compares exactly. That first check therefore cannot detect
an authentication-environment change made between the earlier selection and
that check; the provider, executable, working directory and account directory
are verified as before. To bind deliberately instead, review the entry and
use an explicit revision-bound same-selection update before checking. An older
build checking an entry bound by this build reports a changed context.
Environment duplicates use last-wins semantics. Windows names are compared
case-insensitively, including provider prefixes. Unix names
remain case-sensitive. Explicit account-directory overrides
use those same platform name semantics in both fingerprinting and execution.
Paths are revalidated before and after checks; status is committed only if
the selected revision/context still match under the catalog lock.
This detects input/context changes, not credential rotation inside provider
storage; this check never inspects credentials and claims no permanent account
identity. Executable version and provider output shapes remain separately checked.

## Private storage and caller boundaries

The catalog is accounts/accounts.json under the existing per-user Looptender
configuration directory, including its legacy-directory selection rules.
Metadata and retained observations share one atomic private record, at most
1 MiB. On Unix, the catalog directory must be owner-only and files 0600;
ownership, regular-file, size, schema and revision guards reject unsafe data.
The reader uses snapshot LstatRecord/OpenRecord semantics: on Windows an
existing publication marker with a missing primary means unavailable, never a
new empty catalog. The opened handle is validated and read with a hard byte
limit; checked shared handles allow atomic replacement while a reader remains
open. Genuine never-created absence stays empty without creating files.
On Windows, Looptender sets no permissions: the catalog has
[those of its folder](windows.md#who-can-read-looptenders-files).

The display order chosen with `accounts order` is display-order.json in the
same directory (0600, at most 64 KiB, IDs only), written by its own lock.

Active provider-wide restriction holds are stored in `provider-restrictions.json`
in the same directory (`0600`, at most 64 KiB, written atomically under its own
lock `provider-restrictions.lock`). It records only the canonical provider key
(such as `claude-code`, `codex`, `antigravity`, `cursor`), the UTC timestamp
when the restriction was first seen, the loop name, and sanitized structured
`evidence.Detail` fields — never transcripts, prompts, secrets, or filesystem
paths. Any loop observing `restricted` on a non-dry-run check records its
canonical provider there so every route on that provider holds for a person;
corrupt or unreadable files fail closed rather than silently clearing holds.
Only a person from an ordinary terminal outside BB and supervised sessions may
clear a recorded provider restriction with
`looptender accounts clear-restriction --provider <provider>` (fixture-tested
only).

From v0.7.0, `account-holds.json` in the same directory (`0600`, at most
64 KiB, written under the same lock) keeps, for each restricted provider, the
catalog ID of the account that was refused, when the refused route stated one,
and the time of the restriction it belongs to. An entry whose time does not
match the recorded restriction is ignored, so a restriction that an earlier
release recorded never takes an older account. Clearing the restriction removes
its entry. `several` marks that another account, or a route that states none,
was refused while the restriction stood. A person may replace the restriction
with a hold on the one refused account, with
[`looptender accounts narrow-restriction`](operations.md#holding-only-the-refused-account)
or in Studio;
the hold is saved before the restriction is removed.

The same file keeps holds on single accounts, for refusals about
[one account's plan or billing](operations.md#a-plan-or-billing-refusal-holds-one-account):
the account's catalog ID, its provider, when the refusal was first seen, the
loop name, the same sanitized evidence fields, and whether a signal or a person
set the hold. It holds no name, prompt, message text, secret or path. An
unreadable file holds every loop. Only a person may clear a hold: with
**Clear…** on Studio's Accounts page, or from an ordinary terminal outside BB
and supervised sessions with `looptender accounts clear-hold --account <id>`;
`looptender status` prints the ID.

Optional --directory selects another private location outside a Git checkout.
Reads create nothing. Writers serialize with a nonwaiting lock and flush an
atomic replacement; corruption is refused rather than repaired or truncated.
Checks use a separate per-selection lock while the external command runs,
then re-read and validate the revision before committing.

Metadata operations preserve the actual inherited BB_THREAD_ID privately, as
the recorded caller; it is not passed to the provider's status commands.
They do not impersonate a person, drop the recorded caller identity, relax person-only
standard-route edits or grant loop/control/build/answer authority. The browser
receives only the allowlisted display projection: no raw CLI
output, environment values, context fingerprints, caller identity or revisions.
With identifiers shown, it also receives an account's directory, up to a length limit;
with them hidden, no private path.
The catalog and selected CLI contexts must be configured explicitly; no home
directory/account enumeration occurs.

Panel startup caller/class, read-only defaults and reuse rules are unchanged.
This slice had no browser mutation endpoint. Since then, Studio's Accounts
page can [connect](#connect-an-account-in-the-panel), remove and
check accounts and change their usage updates. Secret capture, OAuth callbacks, paid tests and
automatic route enrollment are still not built. #233 authority dependencies,
Open at Login and website holds remain.

## Verification and remaining acceptance

Fictional fixture tests cover bounded private storage, corruption/permission
refusals, atomic readers, context/revision changes, concurrent checks, exact
status argv, caller preservation, version/status ambiguity, timeout/cancellation,
plan allowlisting, private-output exclusion and no subprocesses on refresh.
Local stand-ins exercise actual process execution/output limits. Chromium
fixtures exercise native disclosure and focus after completed refresh, empty
and unavailable states, stale evidence, markup rendered as text, duplicate long
names and 64 cards at widths from 320 to 2560 px.

This is not live account acceptance. No real catalog was populated or provider
called for implementation. Real selected-account confirmation, installed-panel
opening, Safari/Firefox, screen-reader speech and Windows execution remain
unverified. The owner should be notified accounts are running only after a
separately authorized live opening actually shows their selected cards.

Native Windows regression coverage for marked-missing refusal, genuine absence
and held-reader replacement is wired into the Windows adapters, accounts and runs job (`windows-runs`):
the whole internal/accounts package runs with race detection, followed by
TestAccounts command fixtures. Local Windows cross-compilation is not native
execution; native reproduction and acceptance remain pending CI.

### Codex plan read verification

The protocol follows [official app-server authentication documentation](https://learn.chatgpt.com/docs/app-server).
The plan allowlist follows Codex CLI 0.163.0's generated `GetAccountResponse`
`PlanType` enum, excluding `unknown`; future values stay unavailable until reviewed.
No shared adapter/package boundary changes. Panel refresh remains snapshot-only.
The reader accepts private catalog schemas 1 to 5 (schemas 3, 4 and 5 are described in
"Catalog schema 3", "Catalog schema 4" and "Catalog schema 5" under [Select an existing context](#select-an-existing-context)). Schema 1 remains
unchanged for legacy-compatible writes: no-op updates, Claude-only checks and
observations with no plan omit absent `planObservedAt` and `planReason` fields.
Reading a catalog never upgrades or rewrites it.

A write that records either new field or a newly recognized plan tier promotes
the entire catalog to schema 2. This includes a Codex `pro` timestamp even though
old readers recognize the word `pro`, and a failed or no-plan Codex read that
records only `planReason`. Schema 2 stays at version 2 if evidence is later
cleared. Schema 1 containing new metadata or tiers, a schema below 3 containing a Grok
Build login folder, unsupported future schemas, and malformed catalogs are refused without rewriting them. The CLI/panel JSON
projection retains its existing schema; this version change concerns private
`accounts.json` storage only.

All old strict readers reject the whole schema-2 catalog, not just Codex evidence.
Mixed old/new readers are unsupported after promotion. Before the first production
plan check, stop the old catalog readers (including running panels), preserve a
private schema-1 metadata backup outside the checkout, upgrade every reader and
writer, and restart readers with the updated binary. Keep acceptance checks in a
private scratch catalog until that deployment is coordinated. No credentials
need to be copied. A no-op update to a schema-1 Claude-only catalog does not
require that migration.

To roll back, stop the updated readers and writers, restore the matching private
pre-upgrade schema-1 catalog backup, then restart the old binaries. Restoring it
loses observations/catalog edits recorded after the backup. If no compatible
backup exists, keep the new reader and review recovery; do not relabel a schema-2
file or strip fields to make an old reader accept it. No production migration or
rollback has been run for this change.

After review, a person may explicitly check a selected catalog entry and print
only its plan (substitute the catalog ID; this records an observation):

```sh
id=CONNECTION_ID
looptender accounts check --id "$id" --json | jq -r --arg id "$id" '.accounts.cards[] | select(.id == $id) | (.plan.value // .plan.text)'
```

Coordinator acceptance of the earlier implementation read Plus through a private
scratch metadata catalog with host access. The schema compatibility correction
has fixture evidence only; production catalog/panel and live migration/rollback
remain untested and unchanged.

## Read selected-context subscription quota

After selecting an existing Codex context, explicitly read its subscription
windows without a model request:

```sh
looptender accounts usage --id ACCOUNT_ID --json
```

Use the same effective environment as the catalog selection. This command uses
exactly its configured executable, working directory and account-directory
selection. Inherited contexts must still match the retained environment
fingerprint. A panel started with `--allow-changes` offers the same read after
an inline review and confirmation on that Accounts card. Ordinary page refresh,
`accounts list` and route observations never trigger it. A read-only panel
starts no manual retrieval; in v0.4.0 it may service separately
authorized automatic usage reads as described below.

The [official Codex app-server protocol](https://learn.chatgpt.com/docs/app-server)
exchange is `initialize`, `initialized`, then
`account/rateLimits/read` with `excludeResetCreditDetails:true`. It does not
start a login, explicitly refresh tokens, open credential files, call a model
or call the separate token-usage endpoint. The official CLI may perform its
own ordinary authentication/network work. The read has a fifteen-second deadline,
a 64 KiB stdout bound, discarded stderr, strict response correlation and owned
process cleanup. A rejected or unsupported CLI returns unavailable evidence.

**Codex timestamp provenance:** current source records `QuotaAttempt.At` from
local time after the RPC/parse attempt and projects a successful value as
`observedAt`, with `fresh`/`stale` based on its local age. Those existing field
names do not establish a provider-authenticated measurement time or proof that
the provider freshly measured quota. Recent retrieval and provider freshness
remain different facts. The [additive provenance v1 source contract](#quota-summary-provenance-v1-source-contract)
makes that distinction explicit without changing those historical fields. It
establishes neither a runtime evidence assembler nor operational pooling.

The supported Codex response can expose several metered buckets. Up to eight
are retained separately, with primary and secondary windows where present,
including fractional percentages, duration and reset times. The legacy single
bucket is used only when the bucket map is absent or null; an explicitly empty
map has no supported quota evidence. The legacy bucket is never added a second
time. Individual limits retain decimal used/limit values in provider
units and their reported remaining percentage. Credits retain availability,
unlimited status and a bounded decimal balance; the response supplies no
currency, so no currency or percentage is invented. A nullable ordinary-usage
permission remains unknown; percentages and reset times never establish access.
No reserve-experiment capability or reset-credit consumption is requested.

Unknown or malformed parts are visibly partial or unavailable; missing values
are never zero. A reported zero is preserved. Raw provider display names,
account IDs, email addresses, banners and plan/model aliases are discarded.
Known Codex labels and generic additional-bucket labels keep independent rows
without implying a model, subscription identity or quota pooling. Plan and
login evidence remain independent. Changing credentials inside the same
selected directory cannot be detected as an identity change by this mechanism.

**Experimental Claude selected-context reads** use a separate, explicitly
initiated native control exchange. It runs only Anthropic's own signed Claude
Code, on macOS. The selected program is first resolved through the Claude Code
launcher where one applies (see [following the Claude Code launcher](#following-the-claude-code-launcher)).
Looptender supports both the Claude Code app bundle and older single-file builds.
For a single-file build, the resolved file is opened nonblocking without following a final symlink,
checked to be a regular file, hashed (SHA-256) through that open handle, and copied
through it into a private directory named by that hash (mode 0700, the copy 0500),
inside a per-user directory that must be a real directory owned by the user with mode
0700. It is under `TMPDIR` when that is set (on macOS a per-user directory), and
otherwise under the user's cache directory, never a shared `/tmp`, where another user
could take the name first and block reads. `/usr/bin/codesign --verify --strict`
then checks that copy against the requirement `anchor apple generic`, a
Developer ID certificate chain, leaf organizational unit `Q6L2SF6YDW` and
identifier `com.anthropic.claude-code`, and `codesign --display` must report that
identifier and team and the hardened-runtime flag. Only that verified copy is
launched; replacing the selected path afterwards cannot substitute another
program. An unsigned, ad-hoc signed, modified or other-team build is refused
with `unverified_cli` before anything runs, and its copy is removed.

The verified copy is kept, one per build, so a read does not copy and check
300 MB every time. Each process that reads usage keeps in memory the identity of
the selected file (device, inode, size, modification and change times) with its
hash, and the identity of each copy it verified itself. A later read in that
process runs the copy without checking it again only while both identities are
unchanged and the directories are still private. Anything else is checked again:
a changed selected file is hashed again, and a different hash means another
build, which gets its own copy and its own signature check. A copy this process
has not verified (one another process made, or one whose identity changed) is
opened without following a symlink, must be a regular file of mode 0500 with one
link, owned by the user, must hash to the build's hash, and must pass the
signature check, before it runs. A copy whose hash does not match is removed and
that read is refused with `unverified_cli`; the next read makes a fresh copy.
Trust is never written to disk: a new process checks the signature of a kept copy
once before using it.

macOS cannot start a program from an open file, so the copy is started by its path.
The copy's identity (including its change time, which a rename or a rename back also
changes) is checked again immediately before and immediately after it starts; if
either differs, the started process is stopped before it is sent anything and the read
is refused. The private directory's time is updated only after the read ends. What
this cannot exclude: another process running as the same user can swap a file in for
the instant of the start. That program then runs briefly as the user, receives no
request, and its output is never used. A process running as the user could run that
program anyway, so this guards the reading, not the account. Copies unused for a day are removed when another build is
copied.

Measured on an Apple silicon Mac on 2026-12-11 (Claude Code 2.1.341, a 314 MB
build; a few reads each, not a load test): before this change a read took about
2.8 s of wall time and about 0.5 s of CPU (0.17 s copying and hashing in
looptender, 0.15 s in `codesign`, 0.2 s in Claude Code) and wrote 314 MB. With a
kept copy it takes 0.5–0.9 s and about 0.13 s of CPU and writes nothing; the first
read in a new process that finds a kept copy hashes and checks it (about 0.9 s,
0.55 s of CPU). Most of the old wall time was the first launch of a freshly
written executable, which every read paid; the cause on the system side was not
measured. Other platforms have no verifier yet
and refuse. Builds are not admitted by digest. The check is offline: it does
not ask whether the certificate was revoked or the build notarized. A FIFO replacement cannot stall
the read before its deadline. The image is
removed only after the owned child exits. No wrapper is substituted and no login
or default is changed.
The process stays parked with `--await-claim`, safe mode, disabled hooks, no
session persistence, empty tools and strict empty MCP configuration. It receives
only `initialize`, a disabled-hook-policy check, then
`get_usage` with `skip_behaviors:true`. It never receives `claim_session`, a user
message, resume, hook response or model request. The version comes from the
verified copy's own `initialize` reply and must be 2.1.326 or later, so an older
signed build is refused; a file name is never trusted for it. A signature says
who built a program, not how it behaves, so these exchange checks are the guard
on behaviour for every build: a later build that answers differently is refused
(`isolation_unavailable` or `schema_unavailable`), never guessed at. An unrecognized version,
managed/unreadable hook policy, unexpected conversation/control request, malformed
response or incorrect correlation refuses the read. Runtime preload injection
also refuses. The pinned native UI invalidation notification is discarded without
a response; other unexpected frames refuse. The selected environment and caller provenance are retained.
The fifteen-second deadline, 64 KiB output bound and owned-child cleanup apply.

Claude's experimental reply conceals whether quota came from a provider request,
a cache or seeded evidence, and strips provider observation time and some error
provenance. Successful output therefore has source `claude:get_usage`,
`retrievedAt` and freshness `provider_unknown`, **never `observedAt` or fresh**.
A new retrieval does not establish new provider evidence. Looptender shows the five-hour and weekly windows when reported, including
the OAuth apps week and each model’s own week. A missing window has no reading.
A full OAuth apps week may block the login. A model’s own week applies only to
that model when deciding whether to move before a limit. An unreadable limit or
conflicting readings for one window make the reading incomplete. Unrelated fields
do not. Looptender keeps the model name, percentage and reset time for a model
window and discards spending, breakdowns and subscription details. Existing dated Claude route observations remain separate.
No live authenticated read is established by the offline fixture evidence.

Claude evidence uses a separate private `claude-subscription-quota.json`, schema
1, bounded to the same 1 MiB and 64-selection limits. Its timestamps are named
`retrievedAt`. It neither promotes the catalog nor rewrites the Codex cache;
older binaries ignore that file. The additive shared summary includes
`retrievedAt`/`provider_unknown`. Matching web and native readers show “Retrieved”
and “Provider freshness unknown”, including after a successful read; failed
refreshes retain the original retrieval timestamp. The panel advertises Claude
retrieval only on Darwin arm64, where the inspected native image can run. This
is a platform prerequisite, not admission of the selected executable: wrappers,
unreviewed images, preload injection or unavailable isolation still refuse.
Other platforms can show saved evidence but offer no Claude refresh action.
By default there is no automatic refresh, login, account switch or model call.
Separately enabled background usage is described below. Do not claim
installed-panel acceptance from a source-only change.

**Antigravity selected-context reads** run the selected `agy` CLI with
`--print /usage --mode plan --output-format json` in read-only plan mode, with
empty stdin, discarded stderr, a 15-second deadline and a 64 KiB stdout bound.
Only `inherited` selections are supported for `antigravity`; `explicit_directory`
is rejected because no separate-account directory variable has been verified for
`agy`. The parser requires `status: "SUCCESS"`, `num_turns: 0`,
`command.name: "usage"`, explicit `remaining_fraction` values in `[0, 1]` and
RFC3339 reset timestamps. Recognized buckets (`gemini-weekly`, `gemini-5h`,
`3p-weekly`, `3p-5h`) keep their own percentages and reset times; unknown extra
buckets mark the reading partial with an omitted count. A bucket that was never
used (`remaining_fraction: 1`) may carry the reset time `1970-01-01T00:00:00Z`
(seen with `agy 1.5.20`): no window has started, so it is kept with no reset
time, shown as not reported, never as a date in 1970. Any other reset before
2000, or that epoch on a bucket with use, refuses the reading as
`schema_unavailable`. Because the reply may be
cached and carries no provider observation timestamp, successful output has
source `agy:/usage`, `retrievedAt` and freshness `provider_unknown`, **never
`observedAt` or fresh**. Antigravity evidence is stored separately in private
`antigravity-subscription-quota.json` (schema 1) and never overwrites Codex or
Claude caches. Panel selection recovery supports rebinding unchanged inherited
Antigravity selections. No live `agy` CLI or authenticated read is established
by the offline fixture evidence.

The Accounts page shows compact named windows before expansion. Expanded rows
show used and remaining values, independent reset timestamps, source, read age,
partial evidence and failed refreshes. In v0.4.0, compact rows also
show remaining percentages, reset countdowns and reading age. While Accounts is
visible, labels update every 15 seconds and on returning to the tab, including
when saved-page reads are paused or fail. Reset timestamps use local time; hover
a time label for its exact timestamp. Passing a reset marks the window ended
and hides its meter; it never replenishes quota or establishes access. A new
provider reading is needed to confirm availability; manual retrieval is reviewed, while separately enabled automatic reads use the existing per-selection grant. Codex readings
older than 30 minutes are labelled older; Claude and Antigravity provider
freshness stays unknown. Login/plan check ages advance independently, with an
older-check label after five minutes and a check-again reminder after 24 hours.
Missing quota is labelled unavailable and does not itself imply sign-in is
needed. **Read now** reads saved evidence, **Check login now** checks login/plan,
and the separate reviewed quota action retrieves usage. The native menu shows the same saved
summary in account submenus, capped at six accounts/eight details per submenu
with explicit omitted counts; the panel lists the remaining details. Neither
page polling nor native menu polling contacts providers by default. In v0.4.0,
Accounts can service separately authorized [automatic usage](#automatic-selected-context-usage)
in an independent running menu-owned child or panel/dock worker. Native output
(`panel list --json`, key `accountQuotas`) carries, per account, an `id` that
is the account's handle and not its catalog ID: a keyed digest of the ID under
the catalog's own salt, the same shape (32 lowercase hex characters), stable
for this catalog, and resolvable only by it. The menu passes it to `panel
--account` to open or connect one particular account, and treats it as
optional; `panel --account` accepts a catalog ID or a handle. The output also
carries the label as the person named it, the provider and the saved summary.
It contains no catalog IDs, account-directory paths or provider account
identities. The handle and label are private to the computer: do not copy
native output into public fixtures, issues or documentation.

The private `subscription-quota.json` cache remains bounded to 1 MiB and 64
entries. A refresh writes quota-cache schema 2 for separate bucket/unit data;
schema 1 remains readable without rewriting it on reads and is marked partial
because it cannot establish additional buckets. Older quota readers reject
schema 2 as unavailable. Back up this private cache before downgrading; no
automatic migration repair or rollback rewrite is performed. Catalog schema is
unchanged. Stored data includes opaque catalog ID/revision/context bindings,
bounded meter keys and typed quota detail, successful read time and attempt
failure evidence; it never stores executable/account paths or raw payloads.
The native additive `panel list` contract is optional for older CLIs, strictly
bounded and reads saved evidence by default; explicit automatic-usage grants
permit bounded background acquisition independently of projection. This source change does not establish
installed or live provider acceptance.

Reads run outside the catalog writer lock. Checks and quota reads for one
selection share a single-flight guard. Publication revalidates the ID, revision,
effective context, canonical executable and directory snapshots under the
catalog lock. A removed/replaced selection, changed executable or directory,
older response, symlink, unsafe permissions or corrupt/future cache is refused
without replacing evidence. External non-cooperating edits after validation
remain outside the lock contract. Corrupt cache bytes are preserved; inspect
and back them up privately before an operator removes the cache to start over.
No automatic repair or provider retry occurs. After a lost reply, read the
cached state before explicitly retrying.

A successful reading retains its original timestamp. Codex evidence is marked
stale after 30 minutes; Claude provider freshness remains unknown at every age; an ended reset is shown as an ended window and needs a fresh
read. A later failed refresh has a separate time/reason and never makes old
windows fresh. Future-dated or context-mismatched evidence is withheld. These
are subscription-quota observations for the selected context, not turn token
usage, route availability, or a promise of entitlement. They do not attach the
selection to any route, repoint a thread, change a default, or influence
supervision.

Fictional RPC/cache/panel fixtures cover correlation, bounds, timeout, selected
environment, privacy, failed-refresh retention, concurrency and review fences.
Native installed-panel and cross-platform process acceptance remain separate;
platform compilation alone is not native execution evidence.

The public quota view serializes the shared summary once; raw typed bucket
storage stays private to the cache and Go projection. Legacy window fields
remain for compatibility. Both interfaces retain the summary's independent
rows, source, dates, missing/partial state and failed-read context.

The main web report advertises saved account availability, selected count and
an opaque snapshot reference, without full account cards or duplicate quota
summaries. From v0.6.0 this web report is served by `dock` on Windows only.
Only its Accounts page reads `GET api/v1/saved-accounts?reference=…`
under the same token/session, origin and read-method safeguards. That endpoint
returns only the already-projected snapshot, never reads provider files, starts
a registry read, queries a provider or writes anything. It keeps at most the
latest snapshot for each of the two identifier views, for 30 seconds, with a
1 MiB response cap. Superseded, expired or unknown references return a conflict;
the page says the saved read failed and offers the existing Read now action.
The companion adds no polling timer or provider refresh. Explicit automatic-usage
grants are serviced by a separate worker owned by a running menu/panel/dock process; collection never waits for provider IO.

A new main report invalidates delayed replies for earlier references; changing
the identifier view also prevents applying a reply for the previous view.
Missing and failed companion reads stay explicit and do not block the
overview or imply zero quota. A first read, or the first read after a person's
change (a quota read, a selection review, a removal) or after changing the
identifier view, says it is reading; a periodic read keeps the previous cards of
the same identifier view in place until its own snapshot arrives, so the page
does not empty and lose its scroll position on every read. Reports without a reference retain the prior
inline Accounts rendering. Native continues to project directly from the same
Go evidence, with no dependency on this browser endpoint and unchanged old-CLI
fallback.

The web hard response ceiling remains the existing 8 MiB. The combined widest
registry/route-list plus 64 detailed quota fixture requires the existing main
6 MiB regression threshold; all quota rows remain obtainable in the separate
1 MiB response. Native remains bounded to 1 MiB.

### Quota summary provenance v1 (source contract)

As of 2026-11-27, the additive producer
[#588](https://github.com/looptender/looptender/pull/588) has landed on main in
[`1c38291e`](https://github.com/looptender/looptender/commit/1c38291ec47b4d01bf01b90dabc834034986b0c5).
The strict native/CLI consumer [#589](https://github.com/looptender/looptender/pull/589)
has landed in [`3282d990`](https://github.com/looptender/looptender/commit/3282d9905b1ab0362ffa2c864f12bbc7e6447442),
and the strict web consumer [#590](https://github.com/looptender/looptender/pull/590)
has landed in [`9dcf7948`](https://github.com/looptender/looptender/commit/9dcf79487ffa5ee6f24a43cbce1077fb1588de16).
These are landed source changes, not evidence of released or installed
capability. This reference preserves the historical reviewed evidence pins for
producer [`0f5c60a9`](https://github.com/looptender/looptender/blob/0f5c60a99cc230dfd1f17f4230f98e381e6c211f/internal/accounts/quota_details.go),
native [`b2feafc4`](https://github.com/looptender/looptender/blob/b2feafc412f320cd13c94c51cd55bc388d85f45d/integrations/macos/Sources/KeepgoingMenuCore/Quota.swift)
and web [`719e5bfb`](https://github.com/looptender/looptender/blob/719e5bfb2db2e37357378c3e6ea0ccde22e98407/cmd/looptender/dockui/dock.js)
independently; deployment must establish which producer and consumers are in use.

The producer adds this object inside a **reported quota summary**, not at the
account-card root or in the private quota cache:

```json
{
  "provenance": {
    "version": 1,
    "retrievedAt": "2030-03-04T12:00:02Z",
    "providerObservedAt": null
  }
}
```

This is a summary fragment with a fictional timestamp, not a complete response.
The public paths are `quota.summary.provenance` on an account card and
`accountQuotas.accounts[].summary.provenance` in native `panel list --json`.
Its three required members are:

| Member | Meaning in v1 |
| --- | --- |
| `version` | Numeric `1`. |
| `retrievedAt` | Retained local successful retrieval-completion timestamp. It must match the historical summary timestamp as the same instant, including fractional precision. |
| `providerObservedAt` | Explicit JSON `null`. No current supported reader supplies a verified provider measurement time. A non-null value requires a new reviewed contract. |

The producer keeps Codex's summary `observedAt` and `fresh`/`stale` for wire
compatibility; these describe local retrieval age only. For Claude/Antigravity,
summary `retrievedAt` and `provider_unknown` remain unchanged. Provenance does
not rewrite cache schemas or turn failed-attempt time, page-read time or the
next eligible fetch into a successful retrieval. Failed reads keep any earlier
successful timestamp; reset passing does not prove refill.

The pinned strict consumers accept **absent** `summary.provenance` through the
legacy source/provider/timestamp checks, with provider time and freshness still
unknown. They reject **present** malformed or unsupported provenance without
legacy fallback: null, missing/extra members, unsupported version, invalid time,
non-null provider time or disagreement with the historical timestamp. Their raw
JSON boundaries also reject ambiguous duplicate member names along the
quota-summary/provenance path, including escaped-equivalent keys. Existing
source/provider/timestamp consistency checks still apply. Older consumers do
not thereby gain the new strict validation or corrected labels.

The source CLI text from #589 says **Last successful fetch … (local retrieval
time); provider observation time and freshness unknown**. The source native
menu distinguishes local successful-fetch time from unavailable provider
observation time; the source web consumer uses **Retrieved** (or legacy
**Local read**) with **Provider freshness unknown**. JSON retains the historical
fields. See the [native saved-quota contract](../integrations/macos/README.md#saved-account-quota)
for the separately versioned companion behavior.

Neither recent retrieval nor provenance v1 proves provider freshness, refill,
account identity, live thread account binding, route availability or permission
to pool work. Automatic acquisition opt-ins and holds remain independent.
No runtime assembler, reservation, account switching or operational pooling is
established by these producer/consumer changes or this documentation.

## Connect a subscription from a terminal

One command connects another subscription of a provider you already use:

```sh
looptender accounts connect --provider claude-code --label "spare"
looptender accounts connect --provider codex --label "spare"
```

**Google SSO and email sign-in:** choose the service (`claude-code` or `codex`),
then choose Google or email on that provider's sign-in page if offered for your
account. Looptender opens the provider-owned flow; it does not choose the identity
provider, collect passwords, exchange Google tokens, or connect one Google login
to every service. Use the sign-in method required by that service and account.
A Google identity is not evidence of a subscription, separate account quota or
current usage availability. Existing platform and executable restrictions below
still apply; this guidance does not add a new sign-in implementation.

What it does, in order:

1. It makes a new private directory for the login inside the account catalog's
   directory. It never uses a directory a session already runs in. For Codex it
   writes `cli_auth_credentials_store = "file"` to that directory's
   `config.toml`, so the login is kept in that directory's `auth.json`.
2. It runs the provider's own sign-in in that directory (`claude auth login`,
   or Codex's sign-in). You finish it in your browser. looptender does not see,
   ask for or copy the login. It prints the provider's sign-in
   address in case no browser opens.
3. It asks the provider's tool whether the sign-in worked.
4. It adds the directory to the catalog under your label, as an
   `explicit_directory` entry.

- **Run it yourself, in a terminal.** It opens a sign-in on your screen. It
  refuses in an agent's session, under a supervisor, or when its input or
  output is not a terminal (with `--json`, only its input must be one).
- **Where the executable comes from:** the first entry of that provider already
  in the catalog supplies the executable and working directory; `--like` names
  another entry to take them from, and `--cli` and `--workdir` name them
  directly, which is how the first entry of a provider is connected.
- **It refuses, before any sign-in:**
  - an empty label, a label longer than 120 UTF-8 bytes, or a label containing
    a control character or spaces at either end
  - a label another account already uses
  - a shell that sets a provider's authentication variable (run it from a plain
    terminal);
  - a provider executable it cannot admit. For Claude Code that is a program
    without Anthropic's signature, or a version older than 2.1.326; any signed
    later version is admitted, checked against this release or not. The message names it
    and says how to sign in yourself and use `accounts add` instead.
- **Antigravity:** Looptender does not implement isolated Antigravity sign-in.
  Use the provider's own sign-in interface; changing its shared login may affect
  existing sessions. This is a limit of the current Looptender integration, not
  a claim that the provider can never support multiple accounts. No sign-in is
  started by this command. Its historical JSON reason `one_login_per_computer`
  is retained for compatibility. The existing inherited selection and explicit
  usage read do not supply an isolated additional-account flow.
- **The same account twice:** for Claude Code, the command then compares the
  new login with the Claude Code logins already connected, by the catalog's
  keyed login fingerprint (never the identity itself). If it is the same
  account as one of them, it says which, says that it adds no second quota,
  and takes the new entry out again; the signed-in directory is kept and
  named. To compare, it runs the catalog's own check (`claude auth status`) on
  the new entry and on any other Claude Code entry not checked before.
- **After connection:** the text result prints `accounts check` and `accounts
  usage` commands with the new entry's exact ID and catalog directory. Run the
  login check when needed, then request usage separately; neither command is run
  by the printed guidance. A login check establishes only the structured login
  evidence it reports. Usage can remain unavailable or old. Automatic usage
  updates need no opt-in: they are [on by default](#usage-kept-current-by-default)
  until you pause them for the device or the account, and the result says so
  and names the command that pauses them. No routes or holds are changed.
  If the card's status is `needs_review`, review the selection for the
  intended execution environment first. With the binding holding, a check
  recorded elsewhere (`attention` `context_changed`) clears with `accounts
  check`, and quota saved before the latest revision (quota reason
  `context_changed`) clears with `accounts usage`; reviewing again would only
  make another revision. Reconnecting is not
  a substitute for reviewing context drift, and sparse saved data does not prove
  expired credentials. In the panel, use the connected account's usage action;
  the successful connection itself does not fetch quota.
- **Not compared:** Codex logins, because Codex's status names no account,
  and any login whose check fails. The command then says "Not checked", and
  two entries may be one quota.
- **What the provider's tool is given:** a short list of variables and no
  others: where it lives and writes (`PATH`, `HOME`, the temporary and `XDG_`
  directories), who and where you are (user, locale, time zone), what opening
  a browser needs, and the proxy and certificate variables, on purpose, since
  the sign-in has to reach the provider from your network. No token variable
  is passed.
- **If no browser opens:** for Codex the command prints the provider's sign-in
  address. For Claude Code it reads the tool's output, up to 64 KiB, only to
  find the sign-in address and print it, and keeps nothing else from it. It
  also tells you at the start to press Ctrl-C after a minute. It then keeps the private
  directory and prints the two commands that finish by hand: the provider's
  sign-in in that directory, and `accounts add` for it.
- **If the sign-in fails, is cancelled or takes longer than ten minutes:**
  nothing is added. If the provider wrote anything into the private directory
  it is kept, and the message says where it is (`--json` says
  `directoryKept`); an untouched one is removed, together with the one
  configuration file looptender writes for Codex. When a login turns out to be
  an account already connected, its directory is kept signed in and the
  message gives the command to sign it out.
- **Platforms:** as for the panel's Connect: Codex on macOS and Linux, Claude
  Code on macOS arm64. Not Windows.

To take a subscription out of the list:

```sh
looptender accounts disconnect --label "spare"
```

This removes the entry from the catalog and nothing else.

- It refuses when a loop registered on this computer uses the account, in a
  route or in its usage watch, and names each one. A loop that is not
  registered here is not seen. It also refuses when it could not read
  every loop to find out. `--force` disconnects anyway; `looptender doctor`
  then reports the route that names a missing account.
- It does not sign the login out and does not delete its directory. For a
  directory of its own it prints the provider's sign-out command, for you to
  run. For a Grok Build directory it knows no sign-out command: it says the
  login stays signed in under that `GROK_HOME` and leaves signing out to
  Grok Build's own tool. For this computer's own login (an `inherited` entry)
  it prints none, because that would sign out every session using it, and
  says so.

`looptender accounts list` shows each entry with its provider, label and the
last reported login state; `accounts check` refreshes that state and `accounts
usage` reads a subscription's usage windows.

Tested with stand-ins only. No real sign-in was run for this change.

## Connect an account in the panel

The Accounts row offers **Connect Claude** or **Connect Codex** when quota is unavailable. This is an action, not a diagnosis: a missing quota reading can also mean an unsupported source or a failed request. A structured missing-login observation is shown separately as **Sign-in required**.

Open the panel with controls enabled, choose Connect for the intended account, and review the change before starting sign-in. The panel and Studio do not open a browser for you: while the sign-in waits, they show the provider's sign-in address with **Copy link** and **Open link**, so you can paste it into the browser profile you use for that account. The address returns to the sign-in process on this computer, so any browser or profile here works. Finish authentication on the provider's page. Looptender does not ask for your password or copy credentials from another account. Each attempt creates a private, separate provider context. Only confirmed sign-in and an unchanged reviewed selection allow publication to that account's catalog entry. Its label, provider, executable and working directory are retained; routes and held loops are not changed. After a verified sign-in the panel checks the account's sign-in once and reads its usage once where a model-free read exists, so default usage updates start without another click.

For multiple accounts, choose **Connect another Claude account** or **Connect another Codex account**, enter a distinct label, and review the new connection. The existing selection supplies the CLI and working directory; successful sign-in adds a new entry rather than replacing that selection. Duplicate labels and the catalog limit are checked again before publication. Adding the first provider selection still uses the existing explicit catalog setup; the panel does not discover or import other credentials.

If the reply is lost, **Check connection** checks the already reviewed attempt. It never repeats sign-in. Starting a new reviewed sign-in for the same account cancels a sign-in that is still waiting there, so a closed tab never leaves the account locked until the earlier attempt's deadline.

In Studio, closing the dialog or choosing **Cancel sign-in** requests cancellation of that dialog’s pending sign-in only. Sign-in may already have finished. If cancellation is refused or the result is unclear, check the account before trying again. Studio never retries an unknown outcome automatically.

The panel can retain an unused private context after failure rather than risk deleting authentication files of uncertain state. Stopping the panel process stops its owned connection processes; closing a browser tab alone leaves the attempt running until cancellation or its deadline. Opening the native menu, reading status or refreshing the saved account list never starts sign-in.

Codex connection requires a supported standalone native CLI on macOS or Linux. Claude connection is limited to the inspected macOS arm64 native Claude Code artifact and Claude subscription login; Console authentication is excluded. Unsupported binaries, wrappers, platform admission and conflicting authentication overrides refuse before sign-in. The provider may require a person to finish authentication; terminal-only fallback is not silently automated. Windows connection is not enabled. The native Connect row opens the selected account through the existing panel-controls confirmation. Source and fictional tests do not establish live provider acceptance.

## Explicit provider sign-in

A changes-enabled panel can review **Connect Claude** or **Connect Codex** for
an existing catalog selection. The person completes the provider's own browser
sign-in. Navigation, page refresh and status polling never start sign-in. An
unavailable quota reading does not establish that login is missing.

Each attempt creates a new private configuration directory. It never signs in
within an inherited context or overwrites credentials in an existing selected
directory. Verified completion changes only the reviewed row to select the new
directory; its ID, name, provider, executable and working directory stay fixed.
**Connect another account** instead uses that row's executable and working
directory as a template, reviews a new name, and appends a separate catalog ID
on success. Names must be distinct without regard to case; the catalog's
64-selection limit still applies. The template and unrelated rows are retained.
Neither operation changes routes, defaults or any BB connection. After a
verified sign-in the panel runs the account's sign-in check once and, where a
model-free usage read exists, one usage read; no model request runs as part of
Connect.

For Claude Code, a sign-in the panel or Studio starts runs with a private
stand-in for the system `open` (and `xdg-open`) command first on its `PATH`.
The stand-in opens nothing: it passes the address Claude Code would have opened
to the panel through a private pipe. The panel shows it only if it is a Claude
authorize address that returns to `http://localhost:<port>/callback`, and only
if `lsof` shows that port listening in the Claude Code process the panel
started, so a sign-in can only return to that process. It accepts one address
per attempt: a second, different write to the pipe, or anything that fails
those checks, removes the address from view and fails the attempt with "the
sign-in address did not come from the provider's sign-in".

Limit: the pipe cannot tell who wrote to it, and another program running as
the same user can see the pipe and write to it, or stop the Claude Code
process. Such a program can make an attempt fail, but it cannot get a
different address shown, because the address must return to the listener of
the Claude Code process the panel started. A program running as your user can
also read that process's memory or files, which no check here prevents.
Claude Code also prints a second address meant for its paste-a-code fallback;
the panel does not show that one, because it has no way to pass a pasted code
back. If a future Claude Code stops using `open` from `PATH`, the browser opens
as before and no address is shown. `looptender accounts connect` in a terminal
is unchanged: it lets Claude Code open the default browser.

Claude sign-in runs Anthropic's signed Claude Code, 2.1.326 or later, on Darwin
arm64, and its subscription-only `auth login --claudeai` command. The program is
resolved through the Claude Code launcher as for usage reads (a selection or
`--cli` naming `~/.local/bin/claude` is kept as the launcher, and a pruned
version in the installed layout follows it). Its bytes are hashed when the
sign-in is reviewed, and then `codesign` checks the resolved file. When the sign-in
starts, those bytes are copied into a private directory and must hash the same.
That copy must then pass the same `codesign` requirement as the usage reader
(Developer ID, team `Q6L2SF6YDW`, identifier `com.anthropic.claude-code`,
hardened runtime), and report 2.1.326 or later from its own `--version`.
`--version` runs in the new login's configuration directory and signs nothing
in. Only that copy runs `auth login` and `auth status`; anything else is
refused before a sign-in starts. The signature check is offline: it does not
check revocation or notarization. A signature says who built the program, not
how its sign-in behaves: completion still depends on the structured status check
below, and a later build that answers differently fails rather than being
guessed at. The provider
opens the browser itself. Completion additionally requires its structured
status to report a claude.ai login in exactly the new configuration directory.
Console, third-party authentication and manual-code terminal fallback are not
implemented by the panel. Codex sign-in supports standalone native executables
on Darwin/Linux: its documented app-server browser flow must confirm a
file-based credential store, matching login completion and a ChatGPT account.
The new Codex context retains its own `cli_auth_credentials_store = "file"`
setting. Script launchers, unsupported platforms, overridden authentication,
unverified executables and unsupported provider protocols refuse. Explicit
token/API-key/cloud authentication in the panel environment is refused, never
silently removed or borrowed.

Start requires a session-bound, single-use review. Its opaque attempt ID is
allocated in the preview, so a lost start reply can be checked without repeating
sign-in. Status/cancel inspect only the initiating session's owned local attempt.
There is one attempt per selection at a time and at most 16 attempts per panel
lifetime, with a ten-minute deadline. Server exit cancels its owned processes;
restart does not resume or retry sign-in. Cancellation and timeout do not claim
to undo a provider's credential write. Failed, cancelled or uncertain private
contexts are retained without being selected or automatically reused. A person
must inspect an unknown outcome before a new explicit review. No token,
credential content, raw provider error or authorization URL is saved in catalog
or diagnostic logs. Codex continuation links are transient, same-session data.

Catalog publication locks/reloads the catalog and verifies the original
revision, effective context, executable, working directory and original account
directory identities plus the new directory's identity. Drift refuses
publication even if the provider already finished. Existing quota evidence
keeps its old revision and is never reassigned to the new login. This is a
panel/CLI capability requiring a coordinated build upgrade, not a background
supervisor login or an account identity assertion.


## Usage kept current by default

A connected account's saved usage and quota
refresh on their own: the Accounts cards, the menu-bar item and `status` show a recent
reading without a click or a per-account opt-in. It is the worker described in the next
section, granted by default instead of one account at a time.

**What is read, and what it costs.** Only the model-free readers the manual
"Refresh subscription quota…" already uses, and only the readers that verify what
program they are about to run: Codex `account/rateLimits/read` through
`codex app-server`, the isolated native Claude usage exchange (which runs only
Anthropic's signed Claude Code), and Antigravity's read-only `/usage` exchange (after verifying
`agy --version` reports a recognized Antigravity semver token and `agy --help` exposes
`--disable-slash-commands`, `--print`, `--mode`, and `--output-format` before running
`--print /usage --mode plan`). None of these start a model turn, a probe, a login or
a session. A fallback or timing probe, which is a small paid request, is never made by
this.

**Antigravity default polling.** Antigravity has no separate CLI sign-in check, so
connected Antigravity accounts whose selection holds in the current environment and
whose `agy` binary passes the `--version` and `--help` pre-flight checks are granted
by default alongside Codex and Claude Code (until stopped after failed reads, turned off
for the device, or paused for that account). Unrecognized binaries fail pre-flight with
`unverified_cli` without running `--print /usage` and stop default updates
immediately.

A passed pre-flight is remembered in memory by the process that reads, for that
program path and its identity (device, inode, size, modification and change times,
mode and owner of the file the path names), for at most an hour, so a rewrite in place
that keeps the size and modification time still runs both checks again. A read within that hour runs only
`--print /usage`; a changed file, a failed usage read or the end of the hour runs both
checks again. Only a pre-flight followed by a successful usage read is remembered.
Measured on 2026-12-11 (a few reads): a read took about 3.1 s and 0.5 s of CPU in three
processes (`--version` 0.09 s, `--help` 0.08 s, `/usage` 0.35 s of CPU); a read within
the hour takes about 2.8 s and 0.34 s of CPU in one. A Codex read is one
`codex app-server` process, about 0.5 s and 0.23 s of CPU, and has nothing repeated to
remove.

**Which accounts.** An account is read by default only while all of these hold:

- for Codex and Claude Code, its card says **Signed in** from a sign-in check a person
  ran; Antigravity has no sign-in check and is read once bound and verified;
- its selection's binding holds in the process doing the reading, and its program and
  directories are the reviewed ones;
- its provider is Codex, Claude Code, or Antigravity, and that model-free reader is
  available on this platform;
- usage updates are not turned off for the device or for that account.

An account that needs review, is not signed in, whose check failed, whose provider has
not passed a required sign-in check, or whose context changed gets nothing: no grant is
issued, and a default grant it had is revoked. Each card says which of these applies,
and its short label keeps "Updates off" for an off a person chose (this device or this
account); anything else reads "Updates not running" with what is missing, for example
"Updates not running · not signed in". Every such card carries the fixed reason code.

One reason names the program, because a review cannot fix it:

- `program_missing`: the selected executable no longer exists. Claude Code removes old
  versions when it updates, so a selection that names a versioned file stops working
  when that version is pruned. The card's status says so (state `program_missing`,
  ahead of any review). A Claude Code selection in the standard installed layout
  follows the launcher instead (see [following the Claude Code launcher](#following-the-claude-code-launcher)),
  so this appears only when no launcher names a build; the fix is an explicit
  `looptender accounts update` that selects the launcher. A Codex selection
  [follows the standalone Codex](#following-the-standalone-codex) in the same way;
  the reason also appears when its launcher no longer goes there.

`looptender accounts list` run from an agent session (Claude Code, BB or another
harness) sees that session's own `CLAUDE_` and other variables, which are part of the
binding, so a selection can need review there and still hold in the panel. When
the binding holds in the panel's environment, the list says that only the
terminal's environment differs, and asks for a check from the panel or a plain
terminal instead of a review.

**Which selections are on by default, by provider.** From the readers in this build:

| Provider | Usage reader | By default |
| --- | --- | --- |
| Codex | `codex app-server` `account/rateLimits/read`, model-free, every platform | On once a sign-in check says **Signed in** |
| Claude Code | isolated native usage exchange, model-free, macOS arm64 only | On once **Signed in** on macOS arm64; elsewhere not read, labelled "Not read · only a paid probe here": the only reading there is a fallback or timing probe, a small paid request, never made by this |
| Antigravity | read-only `agy --print /usage --mode plan`, model-free, after `--version` and `--help` pre-flight | On once bound and verified |
| Grok Build (formerly Cursor) | `grok usage --json` with the `grok` on PATH, after a `--version` check, run from the home directory with the account's environment (its `GROK_HOME` for a directory entry), at most 15 s and 64 KiB of output; a reading only where Grok answers on its background-service route ([what it returns](cursor.md#the-grok-build-usage-reader)) | On once bound and `grok` is found; the `agent` sign-in check does not gate it. Where Grok answers on its shell route there is no reading: the reply is not the JSON answer, so the read is a failure of unknown cause and backs off like any other |
| BB, other | none | Never; labelled the same way |

A missing or stale reading stays unknown, with its reason and the age of what was saved;
no reading is ever invented for a provider without a reader.
When the selected program is updated in place and everything else still holds, a default
grant is issued again for the new program—including when an earlier manual grant no
longer matches after the in-place upgrade, so accounts are not stranded in "updates
paused" across routine CLI updates (unless paused for that account or turned off for
the device). A matching person grant stays untouched at its 5-minute cadence.

**How often.** An idle account is read about every 15 minutes, plus up to 3 minutes of
jitter so accounts do not start together. An account in use is read again 5 to
6 minutes after its last read started (never sooner than 5 minutes; the jitter of up
to a minute comes from the account and the read's start, so accounts in use seldom
read at the same instant). In use means a running loop uses it (a
registered loop that is enabled and not paused, stopped, held, completed or archived,
whose route names that account or was last observed on it, including other entries
signed in to the same login), or the [account router](design/router.md) answered a
request on it in the last 10 minutes. Which accounts are in use is worked out again at most
once a minute by the process that reads. An account that becomes in use is read 5 to 6
minutes after its last read started, or sooner if its idle schedule is sooner; one that stops being in use has one more read at the
in-use spacing and then returns to 15. A failed read keeps the backoff below whether
or not the account is in use. A grant a person made keeps its 5 minutes. Each read is
one short provider process under a person's login, so an account in use costs about
eleven an hour and an idle one about four. The reading's retrieval time is always shown; for Claude the provider gives no
time of its own and the card keeps saying so.

**When a read fails.** The earlier reading keeps its own time and the card shows the
failure with its reason; a failed read is never shown as zero. The next try waits 30
minutes, then an hour. After six failures in a row, or at once for a failure that
waiting cannot change (the selected program is not one the reader accepts, the reply
has no subscription windows this looptender knows), default updates **stop** for that
account and the card says so (label "Updates stopped after failed reads", never
"selection changed"; the reason code stays in the structured `reason` field, not in the
text). They start again when a person chooses **Poll usage…** (or `--enable`),
when the selection or its program changes, or after any usage read for that account
that works: a read a person starts from the panel, Studio or `looptender accounts usage --id`
clears the stop at once, so the card never says updates stopped next to a reading
seconds old.
After a failure that waiting can change (a timeout, a status the provider did not give,
a reply the reader did not understand, too many failures in a row), they also start
again on their own: six hours after the
stop, one more read is tried by default. That read is the retry's whole budget: if it
fails, updates stop again at once for another six hours; if it works, the stop is
cleared and reads go on at their usual spacing. So an account stopped by a night without
network recovers by itself, at no more than four reads a day while the failures last.
A failure that waiting cannot change (the program is not one the reader accepts, the
reply has no subscription windows this looptender knows) is not retried by waiting. A
reply the reader did not understand is not in that group: a provider's answer can take
a shape for a while that an older reader rejects (an Antigravity `/usage` bucket with an
empty reset time once its window is untouched did this), and after looptender is updated
the next read must be allowed to show it works. Provider text is discarded by the readers:
only an exit code, a JSON field or an HTTP status classifies a read. Output that is not
the provider's structured answer, such as the sentence `grok` prints on its shell route
([what it returns](cursor.md#the-grok-build-usage-reader)), is a failure of unknown cause, so a
refusal cannot be told from another failed status read; that is why the rule is a budget,
and why no failure of any kind is retried without a bound. A failed usage read never
moves work to another route.

**Readings from the account router.** While the account router is on, it sees the
rate-limit headers on every Claude answer it passes on (`anthropic-ratelimit-unified-5h-*`
and `-7d-*`). It keeps the latest per subscription in memory and gives it, with the
time of the answer, in its local status. The panel or dock asks the router for that
status at most every 15 seconds, with a half-second limit, and only when the router is
turned on. Each window keeps the time of the answer that carried it: an answer without a
window's header leaves that window at its earlier time. A header window is used only when
it is newer than the last usage read; when at least one is, the Accounts card shows those
windows in place of the usage read: source `router:response_headers`, labelled "From a
live response … via the account router". Its observation time is that of the oldest
window shown, never the newest answer's ("fresh" for 30 minutes, then "stale"). A header
window older than the usage read never replaces it, as in the router's own routing. The headers
carry only the 5-hour and 7-day windows, so while a header reading is shown, other
windows from the last usage read (for example a model-specific 7-day window) are not
shown, and the reading is marked partial. A usage read that is newer again takes
its place back. A header reading is used only when the last usage read has not refused (it was never
read, or the last read timed out, was cancelled or got no status); a refused read
(`unverified_cli`, `isolation_unavailable`, `quota_unavailable`, an unknown bucket or reply)
stays on the card with its reason. It is never used for an account whose selection needs
review or whose context changed, never for a provider other than Claude Code, and never
saved: it is gone when the router stops. Nothing is read with a token for this. The
headers come from answers the person's own sessions asked for. The macOS menu keeps
showing the last usage read, because its build accepts only the usage readers' sources.

**Who runs it, and when it stops.** The same owners as below: the macOS menu's leased
child, and a non-offline panel or dock process. Nothing is installed or left running for
it. With no menu and no panel open nothing is read, and the cards show the age of what
was saved. A supervisor's check never reads usage.

**Turning it off.**

```sh
looptender accounts usage-polling --default off      # this device: no default updates
looptender accounts usage-polling --default on
looptender accounts usage-polling --id ACCOUNT_ID --disable   # one account
looptender accounts usage-polling --id ACCOUNT_ID --enable    # on again, as your own grant
looptender accounts usage-polling [--json]           # the setting, and the automatic reads on record
```

In the panel, **Pause usage updates…** on a card turns that account off and it stays
off; **Poll usage…** turns it on again. Turning the device setting off revokes
every default grant at once and leaves grants a person made. The device setting has no
control in the panel yet.

A switch turned off is recorded before any grant is removed, and a default grant is
written while the settings are locked against a switch, so a worker that was part-way
through granting cannot leave a grant behind an "off".

**If the settings cannot be read.** While `usage-refresh.json` is damaged nothing is
read automatically, for any account, and `--default on` and the per-account switches
refuse. `--default off` still works: it replaces the file with a new one that says off
for the device. Which grants were default ones is then unknown, so every automatic grant
is removed with it, including any you made yourself; turn those on again with
`--id ACCOUNT_ID --enable`, and `--default on` when you want the default back. The new
file also no longer knows which accounts you had paused: after `--default on` an
eligible account you paused before is read again, so pause it again first
(`--id ACCOUNT_ID --disable` works while the device setting is off).

**Upgrading, updating and downgrading.**

- *Upgrading to this build.* An account you paused in an earlier build has no grant,
  and an earlier build kept no record that the pause was your choice. If it is signed
  in and eligible it is read again by default. Pause it again (the pause now lasts), or
  use `--default off` before starting the menu or a panel.
- *After the selected program is updated.* A default grant is issued for the
  updated program while everything else holds—including when a grant a person made
  earlier no longer matches after the update—so accounts do not stay stranded in "updates
  paused" (unless the device default is off or that account was paused). A matching
  person grant stays untouched at its 5-minute cadence. When a person's grant no longer
  matches and the default cannot take over yet, the card says why, for example "Usage
  updates paused: the selection changed, and it is not signed in", and whether it starts
  again on its own once that clears (needs review, not verified, not signed in, sign-in
  not checked or failed) or needs **Review and enable again…** (the device default is
  off).
- *Downgrading to v0.4.0 or earlier.* The earlier build does not read
  `usage-refresh.json`. It treats every grant in `usage-polling.json` as one a person
  made: default grants keep running, at the 5-minute cadence, without the stop after
  failed reads, and it issues no new ones. It does not know the device or account
  switch. To keep everything off across a downgrade, run `--default off` and pause any
  grant of your own before downgrading.

**What you can see afterwards.** `looptender accounts usage-polling` lists the last 64
automatic reads: the time, the account by the handle `panel list` uses, whether the
grant was the default or a person's, and the outcome with a fixed reason. These reads
belong to no loop, so they are not in any loop's timeline.

**What it does not change.** No routing or timing decision reads these readings because
of this. Two existing opt-ins already read saved account quota where a person turned
them on, the quota `switch_at` threshold and the usage watch; they now see fresher
readings and are otherwise unchanged. Usage-aware timing keeps its own opt-in and its
own probes.

**Records.** The device setting, the accounts turned off, which grants are default ones,
the stops and the last reads are in `usage-refresh.json` in the private accounts
directory, a new strict file. `usage-polling.json` keeps its layout. Neither is part of
a loop's state format or incident journal. An earlier build does not read the new file:
it treats a default grant as an ordinary one (5-minute cadence, no stop), and its
`--disable` is not remembered by a later build's default. If `usage-refresh.json` cannot
be read, nothing is granted or read automatically, a person's own grants included, until
it is repaired or removed, and the cards say the settings are unavailable.

**Limits.** The Claude reader runs only Anthropic's signed Claude Code 2.1.326 or
later, on macOS. A build that fails the signature check reads "unverified CLI"; a
signed build whose usage exchange differs reads as unrecognized; both stop until the
selected program changes (for example after the next Claude Code update). A person who paused an account before this build is not remembered: that
pause removed the grant and left no record, so the default applies until they pause it
again. Fixture-tested only: no live provider read was made for this change.

## Automatic selected-context usage

With [lane moves](native-lanes.md) enabled, a loop check on a Mac with
Apple silicon can also use the existing Claude Code usage grant after
a lane hits a limit without a named window. This is a separate model-free
reading, once per affected login in a check, with one more chance at the
next check if unclear. It does not change the polling schedule, the saved
quota or the grant. Turning off usage updates for the account stops this
reading too.


On Accounts in a panel started with `--allow-changes`, choose **Keep usage
updated…**, review the exact selection and confirm once. Subsequent polls need
no confirmation. **Pause usage updates…** revokes authorization; an already
reserved read may finish, but its completion cannot restore the grant. The CLI
also supports explicit enable, JSON status and revoke:

```sh
looptender accounts usage-polling --id ACCOUNT_ID --enable
looptender accounts usage-polling --id ACCOUNT_ID --json
looptender accounts usage-polling --id ACCOUNT_ID --disable
```

An eligible Codex, Claude Code, or Antigravity account is [granted by default](#usage-kept-current-by-default), and this section describes a grant a person makes themselves (for example at the 5-minute cadence, or when `--default off` is set). Enabling itself contacts no provider.
A private grant binds the current revision, effective authentication context,
executable metadata/file identity and selected directory identities. Changed
selections/environments, replaced directories and updated/replaced executables
invalidate it. For an eligible account whose earlier manual grant no longer matches
solely because the selected executable updated in place while everything else holds,
default updates automatically re-issue a default grant when enabled for the device (and
not paused for that account) rather than leaving updates paused; otherwise, review or
update the selection using its existing rules, then enable again. Revocation works even
after change/removal. Status output omits private
grants and fingerprints. `--directory` selects an existing private catalog for
CLI settings; it does not redirect panel/menu clients from their default catalog.

### Scheduler ownership and lifecycle

An **updated macOS menu, or a non-offline panel/dock process, must remain
running**. Each uses the same scheduler and caches. The menu reads saved state
at startup and on its existing schedule even while closed. An additive
`accountQuotas.workerEligible` flag says only that unchanged supported selections
have explicit grants, including selections beyond the native display cap. It
contains no account identity or new authority. Only a successful eligible read
can start the menu's one child; old CLIs without the flag start none. The child
revalidates all grants before startup and on every tick, and exits when none
remain valid. Collection/rendering never starts or waits for provider IO.

The menu's child runs foreground `accounts usage-worker --owner-stdin` with the
existing scrubbed native-client environment. A fixed bounded handshake and
private stdin pipe bind it to the app's lifetime: closing the pipe, extra input
or EOF after abrupt app death cancels its context and provider work. Normal
exit, sleep and Low Power Mode stop the child; revocation stops the selected
reads and ends the child once no valid grants remain. The native owner can
escalate termination only for that owned Process after three/five seconds. A
worker has a 24-hour maximum lifetime and may be renewed on a subsequent ordinary
saved read. Refused/crashed launches are attempted at most once per five minutes.
No daemon, service, login item, detached process or panel is installed/started.
Dock-only acquisition therefore continues with the menu closed **and the panel
process stopped**, subject to the existing sleep/Low Power Mode rules.

Workers check due work on startup and every 15 seconds, independently of HTTP
reads, menu openings, Accounts navigation and tab visibility. A catalog-wide OS
lock elects one owner; other menu/panel/dock workers stand by and can take over
after exit/crash without resetting persisted cadence/backoff. The owner checks
its lock-file identity and refuses replacement. A separate batch lock, durable
reservation and existing per-selection check guard also fence cross-process
automatic/manual work. Hidden tabs still stop HTTP reads; a panel worker
continues until its existing idle timeout (30 minutes by default, maximum 24
hours) or process shutdown. Polling does not reset idle. A live menu child can
take over after panel shutdown, and vice versa. Sleep prevents timer execution;
wake never invents missing reads or replays a catch-up burst. Menu Low Power
Mode pauses its child; a separately running panel/dock worker is independent.

Accounts and native quota details distinguish off, enabled, failure backoff,
selection-changed pause, unavailable settings and waiting for a running scheduler.
A recent owner heartbeat is scheduler evidence only, never a successful fetch.
Successful fetch time, provider freshness and failed/stale evidence remain in
the quota section. Unknown Claude/Antigravity provider freshness stays unknown.
If an owner crashes, its heartbeat ages out within one minute; graceful shutdown
clears it. Until then scheduler status may briefly show the last known owner.

### Acquisition and retained evidence

The worker uses the same selected, model-free adapters as manual retrieval:
Codex `account/rateLimits/read`, Antigravity `/usage`, and the inspected isolated
native Claude usage exchange on supported Darwin arm64. Existing executable
admission, authentication context revalidation, environment scrubbing and
output/timeout bounds apply. There is no login, account switch, ordinary model
turn, route probe, direct OAuth token extraction or supervision authority.

Automatic attempts are at least five minutes apart, persisted across processes.
Failures back off through 10, 20, 40 and at most 60 minutes; success restores five
minutes. Each worker batch services at most two oldest-due selections within
35 seconds; larger catalogs/slow providers can update later. A reservation is
written before external work so a crash cannot immediately replay an attempt.
Re-enabling an unchanged selection preserves cadence and backoff. Corrupt storage
or unknown identity refuses acquisition without provider fallback.

Failed reads preserve the prior successful observation/retrieval timestamp and
record separate failed-read evidence. Missing quota/reset values stay absent.
**Read now** only reads saved evidence; it does not run or force a provider poll.
The existing two-second report cache may satisfy it. Independently reviewed
manual retrieval remains available. Offline panels/docks own no worker;
`panel list`, control reviews, catalog reads and supervision ticks never acquire
usage. The worker writes the same provider caches consumed by panel and menu.
The separate strict bounded `usage-polling.json` does not promote catalog schemas.

Fixture checks cover worker acquisition without any view requests, clock-driven
cadence, blocked-provider/nonblocking collection, real panel idle shutdown,
cross-process ownership, shared native evidence, menu-owned EOF/crash cancellation, failures/backoff, revocation,
selection/file replacement and strict storage. Live enabling/provider acceptance,
sleep/reboot and native Windows execution remain separate unrun acceptance.


## Offline quota-ingestion bridge

The internal ingestion facade and command-local association are unconsumed source
foundations, exercised only with fictional initialized storage and stand-in Codex
RPC fixtures. They reuse the original invocation's retained request/parse times,
parsed values and complete original cache-publication tuple. Provider measurement
time stays unknown. A recent local read is not proof of replenishment, exhaustive
model coverage, account identity or unused external capacity.

A confirmed Begin can associate at most one detailed read. Recovering another
handle for that same Begin does not reset the claim; uncertain persistence never
causes another read. New retention checks the unchanged native selection and both
current cache records under the injected transaction lock. Historical exact-operation
retries report original persistence rather than manufacturing current evidence.
Any intervening ingestion revision rejects a new Commit; a separate explicit
failure transition preserves history and does not reopen acquisition. An uncertain
Commit fences alternate failure cleanup; only positive acknowledgement of the same
immutable Commit clears that local fence.

There is no production caller, storage initialization, concrete persistence adapter,
live catalog-generation/mapping loader, new CLI, polling grant, reset-policy evaluator,
reservation ledger or work dispatch. Injected durability is fixture evidence, not
verified filesystem crash durability. Declared account/allowance mappings are not
provider identity proof. Existing usage refresh, polling permissions, holds, routing
and public quota/provenance schemas are unchanged; source updates do not adopt this
bridge in an installed application or make pooling operational.

<a id="cross-loop-account-use-summary-unreleased"></a>

## Cross-loop account use summary

Released in v0.5.0.

`looptender accounts use [--json]` and the `accountUse` field of
`looptender panel list --json` summarize which registered loops draw on each
saved account, its retained quota windows, projected time to limit, and any
shared-account warning. Both are strictly read-only: they read the existing
accounts catalog, saved quota caches, login fingerprints, and registered loop
state, make zero provider calls, add no background poller, and change no state
format or loop controls.

- **Login-fingerprint grouping:** catalog entries of the same provider that
  share a recorded login fingerprint (`account-logins.json`) are grouped into
  one shared quota so loops on either entry count together.
- **No guessing:** a loop is placed on an account only when its active route
  states a valid `account:` binding (`stated`) or has a valid `route-account.json`
  observation no older than 24 hours (`observed`). Loops without either stay
  `unknown` (`unknownLoops` in `accounts use --json`). Archived loops are not
  counted as drawing on an account.
- **Projections:** weekly all-models windows reuse `internal/usageburn` rules
  (at least 12 hours elapsed); 5-hour windows use the slope over the trailing
  readings (covering at least 30 minutes when available, requiring at least two
  readings 10 minutes apart, otherwise reporting `"not enough readings"`).
- **Shared-account warning:** raised when at least two loops draw on one account
  and either any active window has under 15% remaining or a window is projected
  to run out before reset within 2 hours. When another saved account of the same
  provider has recorded headroom, it is named with its reading age; looptender
  never suggests an unperformable switch (for BB Claude threads, it explicitly
  notes that BB starts Claude threads in one `CLAUDE_CONFIG_DIR` and looptender
  cannot move a BB thread to another account).
- **`looptender status` and `status --json`:** when the loop's active route draws
  on a saved account (or shared login group) alongside other non-archived loops,
  `looptender status` annotates the `account:` line with
  `shared with N other loop(s)` and prints any active `account warning:` lines;
  `status --json` adds `accountShare` (`handle`, `label`, `provider`, `basis`,
  `sharedWithCount`, `otherLoops`, optional `warning`) without raw catalog IDs,
  emails, or filesystem paths. Read-only, zero provider calls, and fails open
  (`accountShare` omitted, exit status preserved) if the catalog or registry is
  unreadable.
- **Panel (`looptender panel` / dock):** deduplicates `shared_near_limit`
  warnings strictly per shared account group (`sharedAccountNeeds`, at most one
  item per shared account, never one per loop) in Needs attention (`Needs you`),
  and adds concise active-loop and `Shared near limit` indicators (with saved
  evidence caveats in tooltips) on Accounts cards and Setup Map account cards.
  Like `accounts use`, unreadable catalogs or registries fail open cleanly.

