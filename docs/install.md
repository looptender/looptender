# Installing looptender

How to install a release or a development build, and which name the executable has in each. The [README](../README.md#install) has the short version.

## Packages

**Check the version before setup.** The [quick start](../README.md#quick-start) covers v0.6.0. The Homebrew formula installs v0.6.0 since 2026-12-30. The tap is updated after each release, so it can lag behind a new one; the release archive and the pinned Go command below always give the version they name.

**Upgrading an existing installation?** Only v0.5.0 supports a direct upgrade to v0.6.0. Follow the [upgrade instructions](releases/v0.6.0.md#upgrading-from-v050) to stop supervision and back up your loops and accounts before replacing the executable. Saved state moves one way. For older releases, follow the [v0.5.0 upgrade notes](releases/v0.5.0.md#upgrading-from-v040) first.

### macOS version

v0.6.0 needs **macOS 13 or newer**, and so do builds of `main`: they are built with Go 1.27, which no longer supports macOS 12. The menu app already needs macOS 13. On macOS 12, stay on v0.5.0. Homebrew's formula declares the same minimum.

### Release archive

1. Download the archive for your platform (macOS, Linux or Windows) and `checksums.txt` from the [v0.6.0 release](https://github.com/looptender/looptender/releases/tag/v0.6.0).
2. [Verify the SHA-256 checksum](releases/v0.6.0.md#check-your-download) before unpacking. The archives are not signed or notarized by Apple. From v0.6.0 a [signing record](release-signing.md#verifying-a-release) shows which workflow run signed them.
3. Unpack the archive and put its executable on your `PATH`. Check that `keepgoing version` prints `v0.6.0`. Use `keepgoing` (`keepgoing.exe` on Windows) in place of `looptender` in the examples. On Windows, read [who can open Looptender's files, and what is not supported](windows.md).

The [package verification record](release-verification.md) identifies the paths tested. Some platforms still lack a native installation walkthrough.

### Go 1.27.5 or newer

```sh
go install github.com/looptender/looptender/cmd/looptender@v0.6.0
```

The Go command above installs the released v0.6.0 source as `looptender`; `@main` installs the current source the same way, and `@latest` selects the newest tagged release. v0.3.0 and later declare the module path `github.com/looptender/looptender`; v0.2.0 and earlier declared `github.com/connorburgess/keepgoing-agents`, which this command does not install.

**Before using `@main` with existing loops**, stop supervision and back up
each loop’s state directory and the accounts directory. `main` declares
state format 19. v0.6.0 (format 12) ignores
[account holds](operations.md#a-plan-or-billing-refusal-holds-one-account)
and drops what a later format added.
A running daemon refuses to adopt a build with a lower format. To [roll back](operations.md#upgrading-and-rolling-back),
stop supervision and record any holds and sends since the backup. Restore
the matching backups and the older executable. The backup omits later
sends and holds. Reapply those holds and verify the remaining send
allowance before restarting. If you cannot account for the changes,
leave supervision stopped.

Go builds report `dev` because they lack the release build label. Check the module version with `go version -m /path/to/looptender`. Existing schedulers need the executable named by their saved command, and a source install creates no `keepgoing` alias.

### Homebrew on macOS or Linux

```sh
brew install looptender/tap/looptender
looptender version
```

If the version is older than `v0.6.0`, use the [release archive](#release-archive) for a new setup. If both executables are on your `PATH`, use the full path to the unpacked `keepgoing` to avoid running the older copy.

The [Homebrew formula](https://github.com/looptender/homebrew-tap) installs a prebuilt `keepgoing` binary and provides `looptender` as a symlink to it. Consult the tap for its pinned release and checksums. Both names run the same released code. Installation and upgrade fixtures passed on macOS arm64; Intel macOS and Linux remain unverified. Existing installations need their tap receipt and command conflicts checked before changing packages; see the tap's [installation guidance](https://github.com/looptender/homebrew-tap#existing-installations).

[CLI v0.6.0 and BB plugin v0.7.0](releases/v0.6.0.md) are released from one tag. The plugin has a separate [pinned installation path](../integrations/bb-plugin-keepgoing/README.md#install). Homebrew does not install it. If you installed the plugin from a local path, [update it with a path install](../integrations/bb-plugin-keepgoing/README.md#install) of the new build, which keeps its settings: BB refuses the Git install until you remove the plugin, and removing it deletes them.

## Packaging tooling (source only)

The following installers, recipes and manifest generators are in the v0.6.0 source. No package made with them is published. None of them are live-verified on native release installs yet; treat them as source-only previews until their native install checks pass.

- [POSIX release installer (`scripts/install.sh`)](../scripts/install.sh) — checksum-verifying POSIX release installer; offline loopback fixtures are verified on Ubuntu Linux and macOS in CI, while live GitHub release URL download remains unverified.
- [Multi-architecture container recipe (`packaging/container/README.md`)](../packaging/container/README.md) — non-root `linux/amd64` and `linux/arm64` container recipe with `tini` init; built and run in CI on both architectures with a stand-in agent and no network. No image is published; a machine restart and a real provider remain unverified.
- [Windows Scoop and Winget manifest generator (`packaging/windows/README.md`)](../packaging/windows/README.md) — renders checksum-pinned Scoop `looptender.json` and Winget `1.6.0` manifests; offline unit-tested only, while native Windows `scoop` and `winget` installs remain unverified.
- [Linux `.deb` and `.rpm` packaging (`packaging/linux/README.md`)](../packaging/linux/README.md) — reproducible `.deb` builder and `.rpm` `.spec` generator with no service-enabling maintainer scripts; offline unit-tested only, while native `dpkg`/`apt` and `rpmbuild`/`dnf` installs remain unverified.

## Development build

On macOS/Linux, keep a source build separate from the installed release:

```sh
git clone https://github.com/looptender/looptender.git
cd looptender
revision=$(git rev-parse HEAD)
mkdir -p "$HOME/.local/bin"
go build -trimpath -ldflags "-X main.version=dev-$revision" \
  -o "$HOME/.local/bin/looptender-dev" ./cmd/looptender
"$HOME/.local/bin/looptender-dev" version
```

Substitute that absolute binary path for `looptender` in the examples. Record its revision when testing; building does not replace an existing loop's executable or timer. See [binary smoke checks](release-verification.md#check-an-actual-binary-without-provider-calls).

## Manual memory resources

v0.4.0 and source builds embed the exact canonical memory helpers and their
manifest in the executable, including ordinary `go install` builds. Copying the
binary or invoking its Homebrew-style alias preserves its resource identity;
there is no adjacent helper directory to install. Release generation checks bind
the payload to its authored source. This is not a claim that an earlier installed
Homebrew package contains the feature before upgrading to v0.4.0.

`memory inspect` and `memory brief` still require an existing trusted Python 3.9+
`python3` on PATH on macOS/Linux. They never download or install it. The inspected
Homebrew formula installs only the binary, alias and notices, with no Python
dependency; a package installation alone therefore cannot guarantee memory
execution. Windows memory commands remain unsupported. A missing interpreter
only makes manual memory unavailable; existing setup/configuration/supervision
remain independent. See [commands and failure behavior](project-work.md#native-memory-preview-inspection-and-brief-source-only).

Changing binary bytes does not update running processes, configure memory for
existing loops or prove all-loop consumption. Real release/tap upgrade, reader
compatibility and ordinary existing/new-loop rollout remain separate acceptance.

## The BB plugin

Plugin v0.7.0, the released one, runs `looptender` from the BB server's `PATH`, or `keepgoing` when only that is there; to name a path explicitly, set `looptenderPath`. A value saved under `keepgoingPath` is still used while `looptenderPath` is empty. The plugin's source is `integrations/bb-plugin-keepgoing`; see its [installation guide](../integrations/bb-plugin-keepgoing/README.md#install).

## Uninstall

looptender keeps nothing outside your user account. Undo what you set up, in this order, then remove the files.

1. **Each loop.** `looptender stop -c CONFIG`, then `looptender archive -c CONFIG`. A loop's background daemon exits at its next check once it is archived (`looptender daemon-shutdown -c CONFIG` ends it at once). A loop run by a service also needs `looptender service remove -c CONFIG`; `archive` leaves the service in place and names this command. `looptender panel list` shows every registered loop and its configuration path.
2. **Anything else you turned on.** `looptender router off` if you turned on subscription switching; it removes the router's service once no session has used it for an hour, so remove the program only after that. `looptender schedule disable ID` for each [owned schedule](schedules.md) (`looptender schedule list` shows them), `looptender telegram disconnect` for the Telegram bot, after `looptender telegram service uninstall` if you installed its service (`disconnect` does not remove it), and `looptender studio remote off` if you reach Studio from your phone.
3. **The panel.** `looptender panel stop`.
4. **What looptender changed elsewhere, if you used it.** Do this while you still have the program. Uninstalling it undoes none of these.
   - `looptender cortex link` replaced a project's Claude Code memory folder with a link to Cortex. `looptender cortex unlink` puts a private copy back. If you delete the Cortex folder first, the link points at nothing.
   - `looptender router on` wrote an address into Claude Code's `settings.json`, or a `looptender.config.toml` profile into a Codex folder. `looptender router off` puts the provider's own address back and deletes the profile. A profile you changed since is left in place and named.
   - `looptender accounts connect` made a new login folder for each account. The login in it stays until you sign out with the provider's own command or delete the folder.
   - `looptender cortex pack apply` (from v0.6.0) added a marked section to a project's `AGENTS.md`. Delete the section by hand.
   - Lanes and coordinators started by looptender made Git worktrees, and lanes made branches, in your repositories. Remove them with `git worktree remove` and `git branch -d`.
   - From v0.6.0 on macOS, `looptender cloud connect` and a lane-record signing key each keep an item in your Keychain. `looptender cloud disconnect` removes the first. Delete the second, named `looptender lane records`, in Keychain Access.
5. **The program.** `brew uninstall looptender`, or delete the `looptender` that `go install` wrote (in `$(go env GOPATH)/bin`), or the `keepgoing` from a release archive. The BB plugin: `bb plugin uninstall keepgoing`. The menu-bar app: delete it from where you put it.
6. **Your files.** The per-user directories hold the loop registry, the standard route list, the loops `init` created, session claims and the panel's files: on macOS `~/Library/Application Support/looptender`; on Linux `~/.config/looptender` and `~/.local/state/looptender` (or under `$XDG_CONFIG_HOME` and `$XDG_STATE_HOME`); on Windows `looptender` in `%AppData%` and in `%LOCALAPPDATA%`. A computer set up before the rename uses `keepgoing` in place of `looptender`. Cortex project memory is in `~/.config/looptender/projects` unless you chose [another root](project-work.md#where-cortex-lives). A loop set up with `init --directory` lives where you put it. Delete what you no longer want.
