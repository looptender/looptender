# Multi-architecture container image

This directory defines a non-root, multi-architecture (`linux/amd64`, `linux/arm64`) container image recipe and POSIX entrypoint for `looptender`.

**Verification boundary:** Static `Containerfile` checks, `CGO_ENABLED=0` cross-builds for `linux/amd64` and `linux/arm64`, and offline POSIX entrypoint fixtures are verified. Native `docker buildx` builds and runtime container execution on `linux/amd64` and `linux/arm64` remain **unverified**.

## Build

Run from the repository root with Docker Buildx:

```sh
docker buildx build \
  --platform linux/amd64,linux/arm64 \
  --file packaging/container/Containerfile \
  --build-arg VERSION=v0.0.0-dev \
  --tag example.com/looptender:dev \
  .
```

The builder stage uses `--platform=$BUILDPLATFORM` with Go `1.26.11` and compiles `./cmd/looptender` statically (`CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X main.version=${VERSION}"`), matching the release build flags documented in [Testing](../../docs/testing.md#release-builds-without-cgo).

## Run

The container runs as non-root UID/GID `10001:10001` (`HOME=/var/lib/looptender`) with private `0700` mount points:

- `/var/lib/looptender/config` — mount loop configuration read-only (`:ro`)
- `/var/lib/looptender/state` — private (`0700`, owned by `10001:10001`) runtime state volume
- `/var/lib/looptender/work` — working directory for the loop

Example `daemon` run (mounts a read-only configuration file and a private state directory):

```sh
docker run --rm \
  --user 10001:10001 \
  -v /private/example-loop/looptender.yaml:/var/lib/looptender/config/looptender.yaml:ro \
  -v /private/example-loop/state:/var/lib/looptender/state \
  -v /private/example-loop/work:/var/lib/looptender/work \
  example.com/looptender:dev
```

Set `LOOPTENDER_CONFIG` if you mount the configuration file at another path.

### Entrypoint behavior

- **PID-1 init (`tini`):** The image uses `ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/looptender-entrypoint"]`. `tini` reaps zombie child processes left by headless agent turns and forwards `SIGTERM` and `SIGINT` cleanly to `looptender`.
- **Private runtime files:** The entrypoint sets `umask 077` before `exec` so state files created in mounted volumes stay private.
- **Fail-closed default mode:** With no arguments, the entrypoint verifies that `LOOPTENDER_CONFIG` (default `/var/lib/looptender/config/looptender.yaml`) exists and is a readable regular file, then runs `exec /usr/local/bin/looptender daemon -c "$LOOPTENDER_CONFIG"`. If the file is missing or unreadable, it prints an error to stderr and exits nonzero without inventing a configuration.
- **Explicit subcommands:** Passing arguments (such as `version`, `doctor --offline`, `validate`, `status`, `tick`, or `hint`) forwards them directly via `exec /usr/local/bin/looptender "$@"`.

```sh
docker run --rm example.com/looptender:dev version
docker run --rm \
  -v /private/example-loop/looptender.yaml:/var/lib/looptender/config/looptender.yaml:ro \
  example.com/looptender:dev doctor -c /var/lib/looptender/config/looptender.yaml --offline
```

## Security and credential boundaries

- **No secrets or provider CLIs baked in:** This image contains only `looptender`, `tini`, `git`, `ca-certificates`, and the entrypoint. Provider CLIs (such as `claude` or `codex`), API keys, SSH keys, and `.env` files are never copied into the image. To run headless provider turns in a container, derive an image or mount the provider CLI and sign in using the provider's own documented flow; see [Headless sign-in](../../docs/headless-signin.md).
- **No inbound ports exposed:** The `Containerfile` includes no `EXPOSE` directive. Looptender makes outbound requests only unless an operator explicitly opts into a local interface.

## Offline validation

Run the offline POSIX test suite without a container daemon:

```sh
sh packaging/container/container-test.sh
```
