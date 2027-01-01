# Headless sign-in

This guide explains how to sign coding-agent CLIs in on a machine without a local browser — such as a Linux server, VPS, container, or remote macOS/Windows host — and how `looptender doctor` checks login status afterwards.

**Status and verification boundary:** `looptender doctor` login-status parsing, credential-source sanitization, expiry warnings, and redaction are **fixture-tested only** on `main`. Live headless sign-in walkthroughs across Linux, macOS, Windows, and containers (`M5` on the [roadmap](roadmap.md)) remain **unverified**.

## Boundaries

Looptender is a local supervision layer. Its boundaries around authentication never change on a headless machine:

- **No silent sign-in or credential copying.** Looptender never signs in by itself, installs provider CLIs, creates accounts, or copies credential files between machines. You sign in using each provider's own documented CLI command.
- **No credential file reads in `doctor`.** `looptender doctor` runs only each CLI's own read-only status command. It never reads `auth.json`, `.credentials.json`, keychains, or token files. (Outside `doctor`, the only read-only credential inspections in Looptender are Studio's optional local expiry display and the opt-in account router; see [Accounts, plans and provider terms](accounts-and-provider-terms.md#credentials-and-the-account-router-boundary).)
- **No routing around restrictions.** Account restrictions, policy blocks, and authentication failures hold the loop for a person and never trigger failover. See [Accounts, plans and provider terms](accounts-and-provider-terms.md).
- **Same user and environment as the supervisor.** A CLI signed in under your interactive SSH shell is usable by a background service only if the service runs as the same user with the same config directory (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, or default home) and environment.

## How `looptender doctor` checks login status

Run `looptender doctor` after signing in to verify what the supervisor can observe without spending model quota or modifying state:

```sh
looptender doctor -c /private/example-loop/looptender.yaml
looptender doctor -c /private/example-loop/looptender.yaml --json
```

`doctor` runs each enabled headless route's CLI status command with that route's configured `env` and `workdir`, under a 5-second timeout and 64 KiB output cap:

| Provider | Command `doctor` runs | What `doctor` reports | What `doctor` does not claim |
| --- | --- | --- | --- |
| **Claude Code** | `claude auth status --json` | Login presence (`loggedIn`), allowlisted `authMethod` (`credential source: ...`), allowlisted `apiProvider` (`provider: ...`), and optional RFC 3339 `expiresAt` or `tokenExpiresAt`. Warns when logged out, when expiry has passed, or when expiry is within 24 hours; notes `expiry not reported by CLI` when absent. On subscription routes, also warns if `authMethod` is an API-key credential (`api_key`, `console`, `bedrock`, `vertex`, `foundry`) or `"none"`, and notes on `"none"` or logged-out states that headless `claude -p` requires a signed-in subscription (or explicit metered configuration if `-p` defaults to `--bare`). | Does not test server-side token validity, model access, or quota. Never prints `email`, `orgName`, `orgId`, `subscriptionType`, tokens, paths, or raw JSON. |
| **Codex** | `codex login status` | Credential presence only: exit `0` is `ok` and notes that `codex login status` does not report credential source or expiry; any nonzero exit or error is `unavailable`. | Never parses stdout/stderr prose, never reads `auth.json`, and does not distinguish missing login from an unsupported or failing command. |
| **Antigravity** (`adapter: antigravity`) | `agy login --status`, only when `agy --version` reports 1.5.28 or later | Exit `0` is `ok` (signed in), exit `1` is a warning (signed out), and any other exit, error or timeout is `unavailable`, as is an earlier or unrecognized version, for which the command is not run. | Never reads the command's output, a credential or the account's identity, and does not test model access or quota. Checked against stand-in commands; signed out, `agy 1.6.5` exited `1` in a sandboxed run. |
| **Grok Build, print transport** (`adapter: cursor`) | `agent status --format json`, not run when the environment supplies an API key or token, when the executable is the Grok binary, or when its version is not recognized | `ok` only when the reply says the account is authenticated, has an access and a refresh token, and names an account (never displayed). Anything else, or a command that was not run, is `unavailable`. | Does not sign in or out, and does not test model access or quota. |
| **Grok Build, ACP transport** (`adapter: cursor`, `cursor.transport: acp`) | None | Always `unavailable`; the message says whether a stored login file exists for this `GROK_HOME`, and the fix names the `grok login` command to run yourself. `cursor.authenticate: true` adds a warning that it has no effect. | Does not read the file, so it cannot say whether the login works, and does not sign in. When Grok Build says it needs a sign-in, the loop [holds for a person](cursor.md#the-acp-transport). |
| **ACP agents** (`adapter: acp`) | None (no generic login-status command) | Checks executable resolution and version/configuration; login verification depends on the underlying agent CLI. | Does not sign in or query provider login state. |
| **BB** (`adapter: bb`) | None (`agent.<id>.login` is `unavailable`) | Reports that BB-managed provider authentication is not queried by `doctor`. | Does not inspect or change BB's provider login. |

`--offline` skips all CLI status commands. Routes with `extra_args` also report `unavailable` for login status, except a Claude Code route with only `--allowedTools` rules there, because arbitrary turn arguments can override authentication settings. See [Diagnostics](diagnostics.md#headless-login-status) for full check semantics.

## By provider

Use only the provider's own official CLI commands. Command flags and authentication flows can change across CLI releases; verify with `<cli> --help` on your installed version.

### Claude Code

1. **Choose the config directory first.**
   - For the default login, leave `CLAUDE_CONFIG_DIR` unset and register the account as `--selection inherited` in the [accounts catalog](accounts.md#select-an-existing-context).
   - For an isolated account directory, create a private directory (`0700`) outside the project repository and export `CLAUDE_CONFIG_DIR=/private/example/claude-a` before running sign-in.
2. **Sign in without a local browser:**
   - **Browser URL / callback over SSH port forwarding:** When `claude auth login` prints a sign-in URL that redirects to a loopback callback (`http://127.0.0.1:<port>/...`), forward that port from your workstation over SSH before completing sign-in in your local browser (see [Linux headless, SSH, VPS, and containers](#linux-headless-ssh-vps-and-containers) below).
   - **Metered API key (no browser required):** For headless servers where a metered API key or gateway is preferred over a consumer subscription, configure a dedicated account directory with `billing: metered`, a keychain or secret helper (`apiKeyHelper` in that directory's `settings.json`), and a hard provider-side spend cap. Do **not** rely on an exported `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` in your shell: Looptender strips inherited Claude Code billing variables from turns and refuses key-shaped variables in Looptender configuration files. See [API routes](api-routes.md).
3. **Verify:**

   ```sh
   claude auth status --json
   looptender doctor -c /private/example-loop/looptender.yaml
   ```

   For subscription routes, `looptender doctor` (`doctorClaudeLoginWithBasis`) cross-checks `claude auth status --json` against declared subscription billing: it warns if `authMethod` reports an API-key credential (`api_key`, `console`, `bedrock`, `vertex`, `foundry`), and warns on `authMethod: "none"` or a logged-out state with a note that headless `claude -p` requires a signed-in subscription (or explicit metered configuration if `-p` defaults to `--bare`). During supervision, a subscription Claude route also holds if a headless turn reports auth drift or a metered `apiKeySource`.

### Codex

1. **Choose `CODEX_HOME` first.**
   - Leave `CODEX_HOME` unset for the default login, or set `CODEX_HOME=/private/example/codex-a` (`0700`) for a dedicated context.
2. **Sign in without a local browser:**
   - **Device-code sign-in (recommended for headless hosts):** Run the Codex CLI's device-authentication flow (`codex login --device-auth` when supported by your installed CLI version), open the verification URL on another device with a browser, and enter the one-time code.
   - **SSH local port forwarding:** If your CLI version uses a localhost OAuth callback instead of device auth, forward the callback port from your workstation over SSH.
   - **API key sign-in (no browser required):** Pipe your API key into `codex login --with-api-key` inside the target `CODEX_HOME` so the key is stored by Codex itself rather than left in shell history or Looptender configuration. Avoid setting `CODEX_API_KEY` in the supervisor's inherited environment unless you intend every headless Codex turn to bill to that key (`doctor` emits an `agent.<target>.environment.codex_api_key` warning when it is inherited; see [Diagnostics](diagnostics.md#billing-variables-a-headless-turn-would-inherit)).
3. **Verify:**

   ```sh
   codex login status
   looptender doctor -c /private/example-loop/looptender.yaml
   ```

   Remember that `codex login status` confirms credential presence only; it does not report credential source, expiry, or remaining quota.

### ACP agents (`adapter: acp`)

Generic stdio ACP agents (`adapter: acp`) and standalone ACP adapters (such as [Antigravity](antigravity.md) or [Grok Build ACP](cursor.md)) manage authentication through their own CLIs and home directories (for example `GROK_HOME` for Grok Build ACP).

- Authenticate the agent binary directly as the same OS user that runs Looptender, using that tool's documented headless or API-key flow.
- Keep any API keys in the agent's own credential store or secret helper rather than in Looptender's YAML `env` maps, which refuse key-shaped variable names at load and in `validate`.
- Run `looptender doctor -c /private/example-loop/looptender.yaml` to confirm executable resolution, working directory, and permissions. Because ACP defines no standard read-only login-status command, `doctor` cannot verify login presence or expiry for generic ACP agents.

### BB targets (`adapter: bb`)

BB manages provider authentication inside BB's own host environment and selects provider accounts per project rather than per thread.

- Sign in through BB's own controls on the machine hosting the BB agent.
- `looptender doctor` verifies the BB CLI and thread metadata (`bb thread show <id> --json`), but always reports `agent.<id>.login` as `unavailable` for BB routes. Do not expect `doctor` to diagnose BB provider credentials.

## By platform

### Linux headless, SSH, VPS, and containers

1. **Prefer device-code sign-in or a metered API route** when no desktop session or keyring daemon is running.
2. **SSH local port forwarding** for CLIs that bind a loopback OAuth callback:
   - Check which localhost port the CLI listens on (or run the login command once to see the callback port).
   - Connect with port forwarding from your workstation:

     ```sh
     ssh -L 1455:127.0.0.1:1455 example@host.example.com
     ```

   - Run the provider's login command inside the SSH session and open the printed URL in your workstation's browser. Close the forwarded session once sign-in finishes.
3. **Linux keyring and file-backed stores:** Many headless Linux servers and containers have no D-Bus session bus or GNOME Keyring/Secret Service. Check the provider CLI's documentation for its file-backed credential storage, verify that the parent directory (`~/.claude`, `~/.codex`, or your explicit account directory) is owned by the supervisor user with mode `0700`, and keep credentials out of container images and Git repositories.
4. **Containers:** Mount a host-side private volume (owned by the container user, `0700`) for the provider config directory and Looptender state directory rather than baking credentials into an image layer. Sign in interactively in an ephemeral container attached to that volume, verify with `looptender doctor`, and then start the supervising container against the same volume.
5. **systemd user services:** A `systemd --user` service does not read `~/.bashrc` or `~/.zshrc`. If you use an explicit `CLAUDE_CONFIG_DIR` or `CODEX_HOME`, set it on the route in `looptender.yaml` rather than relying on interactive shell exports. If a billing variable was accidentally exported to systemd, remove it with `systemctl --user unset-environment <VAR>` and `~/.config/environment.d/` before restarting supervision.

### macOS

1. **Local macOS user session:** Run the provider's own login command in your terminal. macOS Keychain stores credentials for the logged-in user.
2. **Remote macOS over SSH (headless Mac mini or server):**
   - If the provider CLI stores credentials in the macOS login Keychain, an SSH session may fail with a Keychain lock error until the login Keychain is unlocked for your user (`security unlock-keychain ~/Library/Keychains/login.keychain-db`, entering your macOS login password interactively — never store passwords in scripts or loop configs).
   - If the CLI uses a browser callback, use SSH local port forwarding from your workstation as on Linux.
3. **launchd services:** `launchd` agents do not inherit shell profile exports. Put explicit `CLAUDE_CONFIG_DIR` or `CODEX_HOME` overrides in the route's `env` in `looptender.yaml`, and check `launchctl getenv` if `doctor` reports an unexpected inherited billing variable. Remember that setting `CLAUDE_CONFIG_DIR` to `~/.claude` selects a different login context from leaving it unset ([Accounts](accounts.md#select-an-existing-context)).

### Windows

1. **Interactive PowerShell / Windows Terminal:** Run the provider's login command (`claude auth login`, `codex login`, or `codex login --device-auth`) as the same Windows user account that will run Looptender.
2. **Remote Windows over OpenSSH / WinRM:**
   - Prefer device-code login (`codex login --device-auth`) or an SSH local port forward (`ssh -L <port>:127.0.0.1:<port> example@host.example.com`) when no desktop browser is available on the Windows host.
   - Verify the user profile path (`%USERPROFILE%\.claude`, `%USERPROFILE%\.codex`, or an explicit account directory such as `C:\Users\example\looptender-accounts\claude-a`) is accessible only to your Windows user account. `looptender doctor` inspects Windows DACL metadata and warns on permissive or unreadable ACLs ([Diagnostics](diagnostics.md#windows-dacl-metadata)).
3. **Scheduled tasks and background runs:** Run supervision under the same Windows user account that completed sign-in. User-profile credential stores and Windows Credential Manager entries are scoped to that user account and are not shared with `SYSTEM` or other local accounts.

## Troubleshooting

- **`doctor` reports `warning` (not logged in) after you signed in:** Check that `CLAUDE_CONFIG_DIR` or `CODEX_HOME` in the route's `env` matches the directory you signed in under. For Claude Code, setting `CLAUDE_CONFIG_DIR` to `~/.claude` (`%USERPROFILE%\.claude` on Windows) is a separate context from leaving it unset.
- **`doctor` reports `warning` (credential expiry has passed / expires soon):** Refresh or re-authenticate using the provider's own login command in the same environment and config directory, then re-run `looptender doctor`.
- **`doctor` reports `unavailable` for login status:** Check whether `--offline` was passed, whether the route sets `extra_args`, whether the CLI executable is on `PATH`, or whether the CLI's status command timed out or exited nonzero. Run the CLI's status command directly in the same working directory and environment to inspect its error.
- **`doctor` warns about an inherited billing variable:** Unset the variable where supervision starts (or in your service manager) and restart supervision, or configure a dedicated metered route ([API routes](api-routes.md)).
