# Installing looptender

How to install a release or a development build, and which name the executable has in each. The [README](../README.md#install) has the short version.

## Packages

With Homebrew on macOS or Linux:

```sh
brew install looptender/tap/looptender
looptender version
```

The [Homebrew formula](https://github.com/looptender/homebrew-tap) installs a prebuilt `keepgoing` binary and provides `looptender` as a symlink to it. Consult the tap for its pinned release and checksums. Both names run the same released code. Installation and upgrade fixtures passed on macOS arm64; Intel macOS and Linux remain unverified. Existing installations need their tap receipt and command conflicts checked before changing packages; see the tap's [installation guidance](https://github.com/looptender/homebrew-tap#existing-installations).

Or download a [release archive](https://github.com/looptender/looptender/releases/tag/v0.3.0) for macOS, Linux or Windows and verify it against the published SHA-256 `checksums.txt` ([how](release-verification.md#v030-release-and-package-evidence)). The archives are unsigned and not notarized, and the executable inside is named `keepgoing`. The [package verification record](release-verification.md) identifies the paths tested; not every OS/architecture has had a native installation walkthrough.

With Go 1.24 or newer:

```sh
go install github.com/looptender/looptender/cmd/looptender@v0.3.0
```

The Go command above installs the released v0.3.0 source as `looptender` (v0.4.0 is in preparation and not yet released); `@main` installs the current source the same way, and `@latest` selects the newest tagged release. v0.3.0 and later declare the module path `github.com/looptender/looptender`; v0.2.0 and earlier declared `github.com/connorburgess/keepgoing-agents`, which this command does not install.

The documentation's examples use `looptender`, which Homebrew and a source install provide. A release archive, including v0.3.0's, provides only `keepgoing`: use that name in the examples, or link `looptender` to it. A `go install` provides only `looptender`. Existing schedulers need the executable named by their saved command, and a source install creates no `keepgoing` alias. Pages that still mark a feature **unreleased** are being reconciled; at the v0.4.0 tag that wording means the feature is in v0.4.0 unless the page says it is planned.

`go install` with `@latest` selects a tagged release, not `main`. These builds report `dev` because they lack the release build label; inspect `go version -m /path/to/looptender` for the module version. Prebuilt archives carry an embedded version label.

The latest release is CLI v0.3.0 with BB plugin v0.4.0, from one tag. CLI v0.4.0 and BB plugin v0.5.0 are in preparation and not yet released ([draft notes](releases/v0.4.0.md)); when v0.4.0 is out, read [upgrading from v0.3.0](releases/v0.4.0.md#upgrading-from-v030) first, because saved state moves one way. The plugin has a separate [pinned installation path](../integrations/bb-plugin-keepgoing/README.md#install); Homebrew does not install it.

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

## Manual memory resources (unreleased)

Unreleased source builds embed the exact canonical memory helpers and their
manifest in the executable, including ordinary `go install` builds. Copying the
binary or invoking its Homebrew-style alias preserves its resource identity;
there is no adjacent helper directory to install. Release generation checks bind
the payload to its authored source. This is not a claim that a published release
or currently installed Homebrew package contains the feature.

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

Plugin v0.5.0, the released one, runs `looptender` from the BB server's `PATH`, or `keepgoing` when only that is there; to name a path explicitly, set `looptenderPath`. A value saved under `keepgoingPath` is still used while `looptenderPath` is empty. The plugin's source is `integrations/bb-plugin-keepgoing`; see its [installation guide](../integrations/bb-plugin-keepgoing/README.md#install).
