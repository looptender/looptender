# Security

## Reporting a vulnerability

Use GitHub private vulnerability reporting on this repository. Do not open a public issue for a security problem. Include the version, the configuration shape with secrets removed, and steps to reproduce.

## What this tool touches

This is a summary for people reviewing Looptender's reach. "From v0.6.0" means not in v0.5.0 or earlier. The linked pages have the details and limits.

### Your repositories

Looptender never edits project code, commits, pushes or merges. The agents it runs can do these things, within the permissions you give them. Looptender itself changes a repository only in these ways:

- **Starter rules (from v0.6.0).** `cortex pack apply`, which `cortex init` offers to run in a terminal, adds the [rules you choose](docs/cortex-pack.md) to a marked section of the project's `AGENTS.md`, and stages and commits nothing.
- **Lanes.** Once a person enables [Looptender lanes](docs/native-lanes.md) for a loop, `lanes spawn` creates a branch and a Git worktree for each lane. For a Codex lane with [lane Git](docs/native-lanes.md#git-for-codex-lanes) on (from v0.6.0), it creates a separate repository in the lane's folder instead, which reads your repository's objects and writes nothing in your repository.
- **Coordinator launch (from v0.6.0).** Confirming a [coordinator launch](docs/studio-api.md#starting-a-coordinator-from-work) in Studio creates one detached worktree.
- **Lane cleanup.** After a person approves it in the panel, [lane cleanup](docs/lane-disk.md#cleanup-a-person-frees-what-the-inventory-lists) removes finished lanes' worktrees with `git worktree remove`, never forced. Ignored files in a worktree go with it; branches and commits stay. It also deletes those lanes' build-cache folders in thread storage.

If you keep Looptender's memory or records in a repository, it writes those files there too.

### Other files it writes

- Its own configuration, state and records, in its own directories or the ones you name.
- [Cortex](docs/project-work.md) project memory. `cortex link` replaces a Claude Code memory folder with a link to it and keeps a backup of a folder that held files.
- Account folders made by [`accounts connect`](docs/accounts.md#connect-a-subscription-from-a-terminal). For Codex, it writes one setting there before the provider's sign-in.
- While the [account router](docs/design/router.md#the-boundary-with-its-evidence) is on, a pointer in Claude Code's `settings.json` or a profile file in a Codex home. Turning it off restores what was there when nothing else changed the file since. In a `settings.json` you edited meanwhile, it removes only its own keys. If the pointer itself was changed, or the Codex profile was edited, it leaves the file as it is and does not say so.
- Service files for launchd or systemd, when a service is installed.
- [Personal skill files](docs/studio-api.md#personal-skill-documents) you create or edit in Studio, after a review (from v0.6.0).

### What it sends

- **Agent prompts.** Wakes, handoffs and lane briefs go to the agents and providers you configured, through their own tools, BB or sessionpipe. [Ask](docs/ask.md#privacy-and-history) sends your question and what its tools read. The optional [turn audit](docs/cortex-audit-turns.md) sends selected excerpts of your Claude Code conversations to a model.
- **Account router, off by default.** It forwards the requests of the sessions you point at it to that session's provider.
- **Reports, when configured.** [Webhook reports](docs/operations.md#webhook-reports) go to the address you set. If that address answers with a redirect, some reports follow it, and a 307 or 308 sends the report to the new address: those in the standard and text formats for events such as a wake or a handoff. The ntfy, Slack, Discord and Pushover formats, and events such as completion or a limit wait, never follow one. The default scheme signs them; the others use a token or a secret URL. Since v0.5.0, reports can also go through BB's push plugin. From v0.6.0, [away mode](docs/away-mode.md) notices sent through Slack, Discord, ntfy, Pushover or BB push carry this computer's name.
- **Telegram, when paired.** [Alerts and status cards](docs/telegram.md#modes-and-privacy-boundaries) go to the Telegram Bot API, which is not end-to-end encrypted. If you run the poller, the paired user can also pause, stop and resume loops. From v0.6.0 they can start and end away mode and answer some [permission prompts](docs/away-mode.md#permission-prompts-from-the-phone).
- **A connectivity check, on by default.** Before a wake (from v0.6.0) and certain recovery steps, in `doctor` unless you pass `--offline`, and after a failure in `ci-wait` or `net-retry`, it sends one `GET https://api.github.com/zen` with no identifier. `doctor` also looks up the name `github.com`. For loops and `doctor` you can [change the check or turn both off](docs/operations.md#network-outages); for `ci-wait` and `net-retry` you can only [replace it](docs/operations.md#net-retry). [What `status`, `validate` and `doctor` send](docs/diagnostics.md#what-goes-over-the-network) is listed.
- **Remote Studio, off by default.** [Its default setup](docs/studio-remote.md#turn-it-on) embeds Tailscale's library. While it runs, the library contacts Tailscale's coordination service and may pass encrypted traffic through Tailscale's relays. It also uploads its own diagnostic logs to `log.tailscale.com`; in v0.5.0 Looptender does not switch this off and has no setting for it. From v0.6.0, Looptender [switches these uploads off](docs/studio-remote.md#what-the-node-stores-and-sends), so Tailscale support cannot see that node's logs. The library gets the HTTPS certificate from Let's Encrypt, whose certificates are listed in public logs with the machine's tailnet name, which includes this computer's name. With [`--transport serve`](docs/studio-remote.md#using-tailscale-serve-instead), your own Tailscale app makes these connections instead.
- **GitHub reads.** Some commands and checks read pull requests and CI results through your `gh` login.
- **No update check.** Neither the menu nor any command checks for a new Looptender release. The provider tools, `bb`, `gh` and other programs it runs can make requests of their own.
- **Hosted Studio prototype, off by default (from v0.6.0).** Each push sends a [fixed list of fields](docs/cloud-protocol.md#the-field-list) to the address you give it. Connecting also sends the platform, a public key and, only if you chose to send names, the device's name; turning it off sends one note with the time.

### What it starts and listens on

- Agent turns for the loops, [schedules](docs/schedules.md), lanes and Ask questions you set up, plus probes and usage reads through the provider tools.
- Background checks, and [user services](docs/services.md) that restart them. The router and the Telegram poller can also run as services.
- The panel, Studio, the router and the daemon's status endpoint listen on `127.0.0.1` only. [Remote Studio](docs/studio-remote.md) is off until you turn it on, and is served over your own tailnet to paired devices.

### Secrets

- Webhook secrets come from environment variables or a file you name. The Telegram bot token comes from the environment or a private file that `telegram setup` writes.
- The router reads access tokens from the provider tools' own stores, including the macOS Keychain. It keeps them in memory only and never refreshes or copies a login. Studio can read a login file to check its expiry.
- Looptender stores two secrets of its own without your turning anything on: a random key for each running daemon's local status endpoint, written again at every start, and a key per loop for its lane records (`lanes.key`), written when the loop first records lanes. Both stay in the loop's private state directory. The others belong to features you turn on: an optional [key for signing lane records](docs/native-lanes.md#signing-a-record) (from v0.6.0), the hosted prototype's device secrets (from v0.6.0), and remote Studio's tailnet identity. For the router it stores its local certificate, whose key stays in memory, and a digest of each client secret; the secret itself is in the settings or profile file the router points.
- It does not write the secrets it reads to logs or reports. Do not put secrets in prompts or hold notes: prompts go to the provider, and a report can carry a hold's note.
