# Fixture provenance and re-recording

Recorded fixtures carry most of Looptender's offline test evidence, and they can go stale silently when an upstream CLI, API, or internal contract evolves. To make provenance and staleness visible, every checked-in fixture data file is listed in [`testdata/fixture-provenance.json`](../testdata/fixture-provenance.json) and checked by `TestFixtureProvenance` in `internal/adapter/conformance/fixture_provenance_test.go`.

## Honest scope

The provenance manifest establishes **where a fixture came from, which version or contract it represents, when it was last captured or authored, and how to re-record it**.

It does **not** establish live compatibility with a current provider, API, or host environment:

- A synthetic fixture (`synthetic_from_docs` or `synthetic_internal`) tests Looptender's parser or UI against a documented or internal shape; it does not prove that a live upstream tool emits that exact shape today.
- A live-captured fixture (`recorded_live_redacted`) proves only that the recorded upstream version emitted that redacted shape on its `capturedDate`.
- Live verification stays separate and is tracked in [testing.md](testing.md) and the release verification walkthroughs.

## Manifest schema and inclusion rules

`testdata/fixture-provenance.json` is a sorted JSON document (`version: 1`) with one entry per tracked fixture file under `fixtures` (sorted lexicographically by `path`):

| Field | Meaning |
| --- | --- |
| `path` | Repo-relative POSIX path to an existing fixture data file. |
| `upstream` | Identifier for the upstream tool, protocol, API, or internal Looptender contract (for example `github-api`, `noise-protocol`, `looptender-panel`, `looptender-cortex`, `looptender-fc3`, `bb-plugin`). |
| `upstreamVersion` | Pinned upstream release, protocol/API version, or contract identifier (for example `github-rest-2022-11-28`, `Noise_IK_25519_AESGCM_SHA256+Noise_IKpsk2_25519_AESGCM_SHA256`, `fc3-contract-v1`, `internal`, or `unrecorded-synthetic` when an upstream shape was authored synthetically without a pinned release number). Never fabricate an upstream CLI release number. |
| `capturedDate` | ISO calendar date (`YYYY-MM-DD`) when the fixture was captured or last updated. |
| `captureMethod` | One of four allowlisted values (defined below). |
| `rerecordProcedure` | Pointer (`docs/fixture-provenance.md#<anchor>`) to the matching re-record procedure in this document. |

### Allowlisted `captureMethod` values

- `recorded_live_redacted`: Captured from a real upstream run and redacted using the sanitization checklist below. Use this value only when a real live run actually produced the payload.
- `spec_vector`: Derived from a published protocol specification, test-vector corpus, or frozen contract schema (for example Noise Protocol vectors or frozen FC3 contract vectors).
- `synthetic_from_docs`: Authored synthetically from documented upstream API or CLI shapes (for example GitHub GraphQL/REST pull request delivery payloads).
- `synthetic_internal`: Authored synthetically for Looptender's own internal contracts, schemas, golden outputs, or panel/Studio UI fixtures.

### Deterministic file inclusion rules

`TestFixtureProvenance` walks the repository and enforces a 1:1 match between `testdata/fixture-provenance.json` and checked-in fixture data files:

- **Included roots**:
  - `testdata/**`
  - `internal/*/testdata/**`
  - `cmd/looptender/testdata/**`
  - `integrations/bb-plugin-keepgoing/*.fixture.json`
- **Included data extensions**: `.json`, `.jsonl`, `.md`, `.golden`, `.yaml`, `.yml`.
- **Excluded paths and files**:
  - `testdata/fixture-provenance.json` itself.
  - Helper scripts and compiled/source programs (`.mjs`, `.go`, `.c`, `.py`, `.sh`).
  - Documentation files inside `testdata/` named `README.md` or `INTEGRATED.md`.
  - `internal/scenario/testdata/released/**`: self-versioned multi-file state snapshots generated from tagged release binaries by `internal/scenario/testdata/released/generate.sh`, `internal/scenario/testdata/released/v0.4.0/generate.sh` and `internal/scenario/testdata/released/v0.5.0/generate.sh` (covered under [re-recording release upgrade fixtures](#re-recording-release-upgrade-fixtures)).

Adding a new fixture data file without adding its provenance entry, or removing a fixture file without removing its entry, fails `go test -race ./internal/adapter/conformance -run TestFixtureProvenance`.

## Mandatory public-repository sanitization checklist

Before committing any new or re-recorded fixture (especially any `recorded_live_redacted` payload), verify every item below:

1. **No credentials or secrets**: remove bearer tokens, cookies, API keys, webhook URLs, OAuth codes, session secrets, private keys, and signed URLs.
2. **No personal paths or hostnames**: replace any local home directory (`/Users/<name>`, `/home/<name>`, `C:\Users\<name>`), real machine hostname, or private disk volume with fictional placeholders (`example-host.example.com`, `/example/repo`).
3. **No real transcripts, prompts, or project metadata**: strip real agent conversation text, private prompts, real repository names, real GitHub logins, and real BB thread IDs. Use fictional loop names (`example-loop`), fictional thread IDs (`thr_example_primary`), and `example.com` addresses.
4. **Preserve structural fidelity**: keep exact JSON field names, nullability, enum values, HTTP/CLI error codes, and nesting so the parser exercises the real contract shape.
5. **Update provenance honestly**: update `upstreamVersion`, `capturedDate`, and `captureMethod` in `testdata/fixture-provenance.json` in the same commit, and run `go test -race ./internal/adapter/conformance -run TestFixtureProvenance`.

## Re-recording procedures by fixture family

### Re-recording GitHub API delivery fixtures

Applies to `internal/prready/testdata/delivery/*.json`.

1. Inspect the query and REST endpoints in `internal/prready/ready.go` (`prArguments` uses GitHub GraphQL v4 via `gh api --hostname github.com graphql`; `apiArguments` uses GitHub REST `GET repos/<owner>/<repo>/<path>`).
2. To refresh against a live GitHub response, run the same read-only `gh api` calls against a public or throwaway pull request, note the `X-GitHub-Api-Version` response header (today `2022-11-28` for REST) and capture date, then apply the sanitization checklist above to replace repository names, SHAs, logins, IDs, and URLs with fictional placeholders (`example-org/example-app`, `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`, `example-reviewer`).
3. If updating synthetically from GitHub's API documentation instead of a live response, keep `captureMethod` as `synthetic_from_docs`. If captured from a live response and redacted, change `captureMethod` to `recorded_live_redacted`.
4. Update `capturedDate` and `upstreamVersion` in `testdata/fixture-provenance.json`, then run `go test -race ./internal/prready/...` and `go test -race ./internal/adapter/conformance -run TestFixtureProvenance`.

### Re-recording Noise protocol vectors

Applies to `internal/relay/testdata/noise-vectors.json`.

1. Fetch the public-domain Cacophony test vectors (`vectors/cacophony.txt`, The Unlicense) for the exact Noise protocol names used by `internal/relay` (`Noise_IK_25519_AESGCM_SHA256` and `Noise_IKpsk2_25519_AESGCM_SHA256`).
2. Extract only the protocol entries exercised by `internal/relay`, keeping the `source` field accurate.
3. Keep `captureMethod` as `spec_vector`, update `upstreamVersion` if the protocol set changes, update `capturedDate`, and run `go test -race ./internal/relay/...`.

### Re-recording FC3 contract fixtures

Applies to `testdata/fc3-contract/*.json`.

1. Update the schema and contract vectors together with `docs/design/fc3-shared-paths-contract.md` whenever the FC3 shared-paths contract revision changes.
2. Ensure all example URLs and identifiers stay fictional (`https://example.com/...`) and deterministic.
3. Update `upstreamVersion` (currently `fc3-contract-v1`) and `capturedDate` in `testdata/fixture-provenance.json`, and run the FC3 contract test suite alongside `TestFixtureProvenance`.

### Re-recording panel and Studio UI fixtures

Applies to `cmd/looptender/testdata/dock_page_variant_keys.json`, `cmd/looptender/testdata/dock_pr_delivery_retained_invalid.json`, `cmd/looptender/testdata/quota_provenance_588_*.json`, and `cmd/looptender/testdata/studio-memory/**/*.md`.

1. Update the JSON or Markdown fixture to match the changed panel/Studio schema or view contract in `cmd/looptender`.
2. Keep every account label, loop name, timestamp, and memory document fictional and free of personal paths or real quota readings.
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run `go test -race ./cmd/looptender/...`.

### Re-recording lane overhead fixtures

Applies to `cmd/looptender/testdata/laneoverhead/*.json`.

1. Update `baseline.json`, `candidate.json`, `bindings.json`, and `capture.json` when the lane-overhead attribution or assignment-binding format changes.
2. Keep all loop names, thread IDs (`thr_example_*`), and config/state paths (`/private/example/...`) fictional.
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run `go test -race ./cmd/looptender/...`.

### Re-recording BB plugin fixtures

Applies to `integrations/bb-plugin-keepgoing/coordinator-names.fixture.json`.

1. Update the shared naming vectors when coordinator display-name or loop-ID rules change across Go and the BB plugin.
2. Keep all project names and folder paths fictional (`/work/lantern-api`, `example-notes`).
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run both the Go naming tests and the BB plugin unit tests.

### Re-recording Ask and Cloud snapshot fixtures

Applies to `internal/ask/testdata/snapshot.json` and `internal/cloud/testdata/full-snapshot.json`.

1. Update the snapshot JSON when the Studio/panel snapshot schema changes.
2. Keep every loop name, account label, hostname (`fictional-host.example.com`), and private marker explicitly fictional (`SECRET-*` sentinel strings in `internal/cloud/testdata/full-snapshot.json` exist specifically to assert redaction and must never be replaced with real values).
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run `go test -race ./internal/ask/... ./internal/cloud/...`.

### Re-recording Cortex and turn-audit fixtures

Applies to `internal/cortexrecords/testdata/*.md`, `internal/cortexref/testdata/*.json`, and `internal/turnaudit/testdata/turn_audit_day.json`.

1. Update the synthetic records, reference graphs, or daily turn-audit transcripts when the Cortex record schema, CXT1 reference contract, or turn-audit classifier changes.
2. Never paste real conversation transcripts or private project prompts into `turn_audit_day.json` or Cortex record fixtures; author minimal fictional examples only.
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run `go test -race ./internal/cortexrecords/... ./internal/cortexref/... ./internal/turnaudit/...`.

### Re-recording supervisor golden fixtures

Applies to `internal/supervise/testdata/sent_bytes_main.golden`.

1. Update the golden file only when an intentional change modifies the exact wake, nudge, re-prompt, handoff, or switch-back bytes sent by the supervisor.
2. Inspect the full diff of `sent_bytes_main.golden` to confirm no unintended wording or framing change leaked into wakes.
3. Update `capturedDate` in `testdata/fixture-provenance.json` and run `go test -race ./internal/supervise/...`.

### Re-recording release upgrade fixtures

Applies to `internal/scenario/testdata/released/**` (excluded from the per-file manifest because each directory is a self-versioned multi-file state tree).

1. Run `internal/scenario/testdata/released/generate.sh <work-dir>` (for `v0.1.0` through `v0.1.5`) or `internal/scenario/testdata/released/v0.4.0/generate.sh <work-dir>` or `internal/scenario/testdata/released/v0.5.0/generate.sh <work-dir>`, from the repository root with all release tags fetched and `<work-dir>` outside any checkout.
2. The first script builds each tagged release binary. The v0.4.0 and v0.5.0 scripts download the published archive and check it and its executable against pinned SHA-256 values. Each script drives its binary against the offline stand-in `bb` with fictional loop names and thread IDs.
3. Inspect `git diff` to ensure no local paths outside the fictional loop config leaked, then run `go test -race ./internal/scenario/...`.

### Re-recording adapter stand-in fixtures

Claude Code, Codex, ACP, Cursor, Antigravity, and BB adapter tests primarily use inline Go stand-in responses in `internal/adapter/conformance/` and `internal/scenario/standin/` rather than checked-in JSON files. See [testing.md](testing.md#stand-in-executables-in-tests) for the stand-in harness rules.

When refreshing an inline stand-in payload after an upstream CLI change:

1. Run the real CLI locally in a disposable directory with a fictional prompt to observe the current structured JSON output, exit code, and version (`--version`).
2. Compare the observed JSON event types, fields, and error codes against the parser and stand-in in `internal/adapter/*` and `internal/adapter/conformance/`.
3. Update the inline stand-in payload with minimal fictional data (never copy real prompts, transcripts, tokens, or account identifiers) and record the observed CLI version and date in the PR description and [testing.md](testing.md).
4. Run `go test -race ./internal/adapter/... ./internal/scenario/...`.
