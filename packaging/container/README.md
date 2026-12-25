# Multi-architecture container image

This directory defines a non-root, multi-architecture (`linux/amd64`, `linux/arm64`) container image recipe and POSIX entrypoint for `looptender`.

**Verification boundary:** the [`Container` workflow](../../.github/workflows/container.yml) builds the image natively on hosted `linux/amd64` and `linux/arm64` Ubuntu runners and runs it with Docker, a stand-in agent and no network ([what it checks](#checks-in-a-real-container)). Still open: a restart of the machine, a published image, and any run with a real provider. No image is published; build your own.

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

Both base images are pinned by digest, so Debian and Go fixes in them arrive only when someone [updates the pins](#updating-the-base-images).

The builder stage uses `--platform=$BUILDPLATFORM` with Go `1.27.5` and compiles `./cmd/looptender` statically (`CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X main.version=${VERSION}"`), matching the release build flags documented in [Testing](../../docs/testing.md#release-builds-without-cgo).

### Updating the base images

Nothing updates the digests automatically. Check them before a release, and when Debian or Go publishes a security fix:

1. Ask the registry which digest each tag has now, and compare it with the `FROM` lines in `Containerfile`:

   ```sh
   docker buildx imagetools inspect golang:1.27.5-bookworm --format '{{.Manifest.Digest}}'
   docker buildx imagetools inspect debian:bookworm-slim --format '{{.Manifest.Digest}}'
   ```

2. If one differs, replace the digest after `@` and keep the tag. This is the digest of the multi-architecture index, so one value serves both architectures; do not use the digest of a single platform.
3. For a new Go version, change the `golang` tag and digest together with every other [Go pin](../../docs/testing.md); `python3 scripts/ci-workflow-test.py` fails if they differ.
4. Run `sh packaging/container/container-test.sh`, which refuses a base image without a digest. It does not check whether a digest is current.
5. Open a pull request. The change starts the `Container` workflow, which builds and runs the image with the new base on both architectures.

`ca-certificates`, `git` and `tini` and the packages they pull in are not pinned; a build without cached layers installs Debian's current versions. Packages already in the base image change only with its digest.

## Run

The container runs as non-root UID/GID `10001:10001` (`HOME=/var/lib/looptender`) with private `0700` mount points:

- `/var/lib/looptender/config` — mount loop configuration read-only (`:ro`)
- `/var/lib/looptender/state` — private (`0700`, owned by `10001:10001`) runtime state volume
- `/var/lib/looptender/work` — working directory for the loop

The state and work directories must belong to `10001:10001`. A new named Docker volume gets that owner from the image; a directory you mount from the machine needs `chown` first.

Enable the loop once, on the same state directory, then start supervision:

```sh
docker run --rm \
  -v /private/example-loop/looptender.yaml:/var/lib/looptender/config/looptender.yaml:ro \
  -v /private/example-loop/state:/var/lib/looptender/state \
  -v /private/example-loop/work:/var/lib/looptender/work \
  example.com/looptender:dev enable -c /var/lib/looptender/config/looptender.yaml
```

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

### Stopping and replacing the container

- **Stop:** `docker stop` ends supervision with exit code 0. A turn in progress does not outlive its container: Docker ends it. The next container on the same state counts that turn and re-prompts its saved session. If the very first turn was cut off before the agent reported a session, the loop holds for a person instead of starting a second conversation.
- **Replace:** a new container on the same state and work volumes keeps the loop's holds, send counts, history and session.
- **One at a time:** a second container on the same state volume exits with code 75 and supervises nothing. The lock covers containers on one machine that share the volume; a network volume shared between machines is not verified.
- **Not kept:** only the mounted directories survive. The loop registry and session claims that Looptender writes under `/var/lib/looptender/.config` go away with the container.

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

## Checks in a real container

With Docker running, build the image as above for your own platform (`--load --platform linux/amd64`, for example), then run:

```sh
python3 -I packaging/container/runtime-test.py example.com/looptender:dev --version v0.0.0-dev
```

It takes about half a minute, gives every container `--network none`, uses a fictional loop with a stand-in for `claude`, and removes the containers and volumes it created. It checks that:

- the image runs as `10001:10001`, reports the version it was built with, and refuses to start without a configuration;
- children that outlive their turn are left to PID 1 and reaped;
- checks and turns run, every process is non-root and state files are private;
- a second container on the same volume is refused while the first supervises;
- `docker stop` exits 0 within Docker's default 10 seconds, also during a turn;
- a new container on the same volumes continues with the same hold, send count and history, and after `resume` with the same session.

The `Container` workflow runs this on pull requests that change this directory, weekly, and by hand. It then builds an image without `tini` and requires the reaping check, and only that check, to fail. It signs in to no registry, pushes nothing and uploads no artifact.
