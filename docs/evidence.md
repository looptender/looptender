# Support tiers and evidence

This page records what is verified today across target platforms and supported agents, so support claims point to dated repository evidence rather than unverified assumptions. It implements **EV1 — Evidence page** and **EV2 — Support tiers** from [the roadmap](roadmap.md#evidence-and-platforms) and complements the per-behaviour [adapter capability matrix](adapters.md#matrix) and [release verification](release-verification.md#v050-release-preparation).

## How support tiers work

Tier placement is determined strictly by recorded evidence in [`docs/evidence-matrix.json`](evidence-matrix.json). No platform or platform × agent row may claim a tier without meeting its gate:

| Tier | Label | Promotion gate |
| --- | --- | --- |
| `tier-1` | **Tier 1 — Live-verified** | Full live install-to-completion, outage, and recovery walkthrough passed on that platform and agent, backed by a dated record (`YYYY-MM-DD`), a valid repository link, and `fullWalkthroughPassed: true`. |
| `tier-2` | **Tier 2 — Native CI & fixture-verified** | Native automated tests and fixtures run in CI on that OS and architecture; no full live walkthrough completed. Partial live observations are recorded with their exact dates, links, and remaining gaps. |
| `tier-3` | **Tier 3 — Cross-compiled / partial** | Cross-compiled release archive or scoped diagnostic CI jobs only on that platform; full native CI matrix, native archive smoke, or service/reboot verification unrun. |
| `tier-4` | **Tier 4 — Planned / unverified** | No continuous native CI or live verification yet (cross-compiled release archive or planned target only). |

Additional rules enforced by `go test ./internal/evidence/...`:

- **No row may claim `tier-1` on partial live evidence alone.** Today, **0 rows** claim `tier-1`: partial live observations (such as the [2026-11-13 Cursor CLI walkthrough](cursor.md#live-walkthrough-c4), the [2026-11-14 unplanned BB outage](testing.md#observed-once-a-real-outage-2026-11-14), the [2026-11-19 to 2026-11-21 Antigravity checks](antigravity.md#manual-recovery-of-permission-held-local-tests), and the [2026-11-24 Sessionpipe observed-session run](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)) are recorded under `tier-2` with their exact remaining gaps.
- **An agent row cannot outrank its platform.** A platform × agent entry on a `tier-3` or `tier-4` platform cannot claim a stronger tier than its host platform.
- **Every evidence link is checked.** Every relative documentation path and heading anchor in `docs/evidence-matrix.json` and this page must resolve to an existing file and heading in the repository.

## How this page is kept true

The tables between `<!-- BEGIN:EVIDENCE-MATRIX -->` and `<!-- END:EVIDENCE-MATRIX -->` below are generated deterministically from [`docs/evidence-matrix.json`](evidence-matrix.json). To update them after recording new verified evidence, edit `docs/evidence-matrix.json` and run:

```sh
KEEPGOING_UPDATE_EVIDENCE_DOC=1 go test ./internal/evidence -run TestEvidenceDocumentMatchesMatrix
```

`go test ./internal/evidence/...` fails if `docs/evidence-matrix.json` has unknown fields, invalid ISO dates, broken links or anchors, tier-rule violations, missing M5 platforms or registered adapters, or if `docs/evidence.md` drifts from the generated output.

## Evidence matrix

<!-- BEGIN:EVIDENCE-MATRIX -->
Updated: `2026-12-19` · Release reference: `v0.5.0` · Rows: 32 platform × agent entries across 5 M5 target platforms (`tier-1`: 0, `tier-2`: 20, `tier-3`: 10, `tier-4`: 2).

### M5 target platforms

| Platform | Support tier | Last passing live run | Versions tested | CI, install, and verification boundary |
| --- | --- | --- | --- | --- |
| macOS arm64 | Tier 2 — Native CI & fixture-verified | 2026-11-24 ([Partial live runs (latest: Sessionpipe 2026-11-24)](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)) | looptender v0.5.0-rc.1 / main, Go 1.26.11, macOS 26.4 (macos-26 CI) | CI: Other checks (macos-26) race suite for macOS packages, cgo-free release smoke, setup/memory/recovery smoke scripts, Swift menu tests. Install/service: Homebrew tap verified on macOS arm64 for v0.3.0 (v0.5.0 formula update pending); LaunchAgent service/reboot unverified live. Boundary: Partial live observations exist for BB outage (2026-11-14), Cursor CLI C4 (2026-11-13), Antigravity (2026-11-19 to 2026-11-21), and Sessionpipe (2026-11-24); no M5 full install-to-reboot walkthrough has passed. |
| Linux x86_64 headless server | Tier 2 — Native CI & fixture-verified | None recorded | looptender v0.5.0 rehearsal / main, Go 1.26.11, ubuntu-24.04 CI | CI: Race partitions 0-2 (full Go suite), Other checks (ubuntu-24.04), BB plugin typecheck, Rollback to previous release, release archive smoke. Install/service: Release archive smoke and v0.4.0-to-v0.5.0 upgrade proof ran in ubuntu-24.04 CI; deb/rpm/script install and systemd reboot unverified live. Boundary: Full native CI race suite, scenario suite, rollback check, and release smoke pass with stand-ins only; no live provider walkthrough or installed systemd service/reboot check. |
| Windows 11 x64 | Tier 3 — Cross-compiled / partial | None recorded | looptender v0.5.0 archive, Go 1.26.11, windows-2022 scoped CI | CI: Four scoped Windows access diagnostics jobs on windows-2022 (storage/controls, tasks/setup, adapters/accounts/runs, processes). Install/service: Cross-compiled ZIP archive only; Scoop/winget install, Windows Task Scheduler service backend (research only), and reboot unverified. Boundary: Scoped Windows CI covers ACLs, snapshots, runners, conformance, and selected takeover scenarios; full Go suite, daemon upgrade/rollback, native archive smoke, and live walkthrough unrun. |
| Linux arm64 | Tier 4 — Planned / unverified | None recorded | v0.5.0 cross-compiled archive (Go 1.26.11); no continuous native CI | CI: No hosted CI job; cross-compiled by scripts/build-release.sh only. Install/service: Cross-compiled tarball only; no native archive smoke, package install, or systemd reboot run. Boundary: Cross-compiled release archive only (historical M3 Ubuntu 26.04 ARM64 VM pass is not continuous CI or an M5 walkthrough); native hardware CI, service/reboot, and live run unverified. |
| Container | Tier 4 — Planned / unverified | None recorded | None recorded | CI: No container image build or CI job. Install/service: Planned M2/M5 multi-architecture image with init/entrypoint; not yet built or published. Boundary: Planned target only; no published container image, entrypoint lifecycle check, CI run, or live walkthrough. |

### Platform × agent matrix

| Platform | Agent | Support tier | Last passing live run | Versions tested | Verification boundary |
| --- | --- | --- | --- | --- | --- |
| macOS arm64 | BB thread · Claude Code | Tier 2 — Native CI & fixture-verified | 2026-11-14 ([Unplanned real outage (partial)](testing.md#observed-once-a-real-outage-2026-11-14)) | looptender v0.2.0-v0.5.0-rc.1, Go 1.26.11, macOS arm64 | Native macOS CI fixtures and recovery smoke; partial live evidence (2026-11-14 outage wait/re-prompt on BB automation, scratch thread wake/stop/model switch, runs check). Timed 5-minute walkthrough, live lane outage recovery, and installed service/reboot unverified. |
| macOS arm64 | BB thread · Codex | Tier 2 — Native CI & fixture-verified | None recorded | looptender v0.2.0-v0.5.0-rc.1, Go 1.26.11, macOS arm64 | Native macOS CI fixtures and recovery smoke; undated live coordinator observation, probes, and permissions noted in adapters matrix. No dated live walkthrough, live Codex BB limit classification, handoff, stop, or service/reboot run. |
| macOS arm64 | Claude Code headless | Tier 2 — Native CI & fixture-verified | None recorded | Claude Code 2.1.318 (undated probe), looptender v0.2.0-v0.5.0-rc.1, Go 1.26.11 | Native macOS CI fixtures and recovery smoke; undated live probe and doctor login check only. Multi-turn exact resume, real usage-limit capture, cross-account handoff, live outage, and service/reboot unverified. |
| macOS arm64 | Codex headless | Tier 2 — Native CI & fixture-verified | None recorded | Codex CLI (undated probe and rate-limit snapshot), looptender v0.2.0-v0.5.0-rc.1, Go 1.26.11 | Native macOS CI fixtures and recovery smoke; undated live probe and app-server rate-limit snapshot only. Multi-turn exact resume, cross-account handoff, live outage, and service/reboot unverified. |
| macOS arm64 | Grok Build (formerly Cursor) headless or ACP | Tier 2 — Native CI & fixture-verified | 2026-11-13 ([Cursor CLI walkthrough C4 (partial)](cursor.md#live-walkthrough-c4)) | Cursor CLI 2026.09.18-9a7762b (print); grok 1.0.106 (usage check); macOS 26.4 arm64 | Partial live print-mode walkthrough (first turn, exact resume, owned stop, usage-limit stderr); permission rejection, live outage, experimental ACP transport, newer Grok Build builds, and service/reboot unverified. |
| macOS arm64 | Antigravity ACP | Tier 2 — Native CI & fixture-verified | 2026-11-21 ([Manual permission-hold recovery (partial)](antigravity.md#manual-recovery-of-permission-held-local-tests)) | agy 1.5.13 (live CLI and walkthrough), agy 1.5.28 (model-reset check), macOS arm64 | Partial live CLI checks (2026-11-19), installed two-turn/resume/stop walkthrough (2026-11-20), and manual permission-hold recovery (2026-11-21); unattended permission recovery, live handoff/switch-back, outage, and service/reboot unverified. |
| macOS arm64 | Generic ACP | Tier 2 — Native CI & fixture-verified | None recorded | Stand-in ACP v1 stdio agent, Go 1.26.11, macOS arm64 | Native macOS CI and adapter conformance fixtures only; no live ACP provider run. |
| macOS arm64 | Generic process | Tier 2 — Native CI & fixture-verified | None recorded | Local stand-in scripts, Go 1.26.11, macOS arm64 | Native macOS CI fixtures and recovery smoke only; no live provider wrapper run. |
| macOS arm64 | Sessionpipe (observed) | Tier 2 — Native CI & fixture-verified | 2026-11-24 ([First live observed-session run (partial)](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)) | sessionpipe 0.18.2, Claude Code 2.1.326, looptender main 8fc05870, macOS arm64 | Partial live lab verified tier-0 observation and doctor against headless Claude Code; live wake delivery, real receiver/board, interactive sessions, and service/reboot unverified. |
| macOS arm64 | Agent defined in configuration | Tier 2 — Native CI & fixture-verified | None recorded | Stand-in defined agent, Go 1.26.11, macOS arm64 | Native macOS CI fixtures only; no real agent has been run from a custom definition. |
| Linux x86_64 headless server | BB thread · Claude Code | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, Node 22 (BB plugin), ubuntu-24.04 CI | Native Linux race CI, scenario suite, BB plugin contract fixtures, rollback check, and release archive smoke with stand-ins only; no live BB or systemd/reboot run. |
| Linux x86_64 headless server | BB thread · Codex | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, Node 22 (BB plugin), ubuntu-24.04 CI | Native Linux race CI, scenario suite, BB plugin contract fixtures, rollback check, and release archive smoke with stand-ins only; no live BB or systemd/reboot run. |
| Linux x86_64 headless server | Claude Code headless | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI, v0.5.0 release rehearsal | Native Linux race CI, scenario suite, and release archive setup/recovery smoke with stand-ins only; no live Claude Code walkthrough or installed systemd/reboot run. |
| Linux x86_64 headless server | Codex headless | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI, v0.5.0 release rehearsal | Native Linux race CI, scenario suite, and release archive setup/recovery smoke with stand-ins only; no live Codex walkthrough or installed systemd/reboot run. |
| Linux x86_64 headless server | Grok Build (formerly Cursor) headless or ACP | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI | Native Linux race CI, scenario suite, and recovery smoke (--include-cursor) with stand-ins only; no live Cursor/Grok Build CLI or systemd/reboot run on Linux. |
| Linux x86_64 headless server | Antigravity ACP | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI | Native Linux race CI and adapter conformance fixtures with stand-in ACP agent only; no installed agy CLI or live run on Linux. |
| Linux x86_64 headless server | Generic ACP | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI | Native Linux race CI and adapter conformance fixtures with stand-in stdio ACP agent only; no live run. |
| Linux x86_64 headless server | Generic process | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI, v0.5.0 release rehearsal | Native Linux race CI and release archive recovery smoke with stand-in scripts only; no live provider wrapper or systemd/reboot run. |
| Linux x86_64 headless server | Sessionpipe (observed) | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI | Native Linux race CI with fixture event files and stand-in sessionpipe CLI only; no live observed session or receiver run on Linux. |
| Linux x86_64 headless server | Agent defined in configuration | Tier 2 — Native CI & fixture-verified | None recorded | Go 1.26.11, ubuntu-24.04 CI | Native Linux race CI and scenario suite with stand-in defined agent only; no real agent run. |
| Windows 11 x64 | BB thread · Claude Code | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI covers transfer, takeover scenarios without Unix hooks, and state/control replacement; full Go suite, Windows service backend, archive smoke, and live BB run unrun. |
| Windows 11 x64 | BB thread · Codex | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI covers transfer, takeover scenarios without Unix hooks, and state/control replacement; full Go suite, Windows service backend, archive smoke, and live BB run unrun. |
| Windows 11 x64 | Claude Code headless | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs native headless runner lifecycle, owned cancellation, and conformance fixtures; full Go suite, Windows service backend, archive smoke, and live run unrun. |
| Windows 11 x64 | Codex headless | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs native headless runner lifecycle, owned cancellation, and conformance fixtures; full Go suite, Windows service backend, archive smoke, and live run unrun. |
| Windows 11 x64 | Grok Build (formerly Cursor) headless or ACP | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs Cursor admission lock, guided setup, doctor, and recovery fixtures; full Go suite, archive smoke, and live Cursor/Grok Build run on Windows unrun. |
| Windows 11 x64 | Antigravity ACP | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs Antigravity turn snapshot, detached runner, and conformance fixtures; full Go suite, installed agy CLI, and live run on Windows unrun. |
| Windows 11 x64 | Generic ACP | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs runner and adapter conformance fixtures; full Go suite, archive smoke, and live ACP run unrun. |
| Windows 11 x64 | Generic process | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs process delivery history and detached background startup fixtures; full Go suite, archive smoke, and live run unrun. |
| Windows 11 x64 | Sessionpipe (observed) | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs Sessionpipe report gate, explicit resume, and ACL diagnostic fixtures; full Go suite and live observed session on Windows unrun. |
| Windows 11 x64 | Agent defined in configuration | Tier 3 — Cross-compiled / partial | None recorded | Go 1.26.11, windows-2022 scoped CI | Scoped Windows CI runs shared runner and conformance fixtures; Unix-only definition shell fixtures, full Go suite, and live run unrun. |
| Linux arm64 | All registered adapters | Tier 4 — Planned / unverified | None recorded | v0.5.0 cross-compiled archive (Go 1.26.11); no hosted CI | Cross-compiled release archive only; no hosted Linux arm64 CI, native archive smoke, installed systemd service/reboot, or live provider walkthrough. |
| Container | All registered adapters | Tier 4 — Planned / unverified | None recorded | None recorded | Planned M2/M5 target; no published container image, init/entrypoint verification, CI run, or live walkthrough. |
<!-- END:EVIDENCE-MATRIX -->

## Related records

- [Adapter capability matrix](adapters.md#matrix) — behaviour-by-behaviour adapter capabilities and test references.
- [Release verification](release-verification.md#v050-release-preparation) — release archive digests, upgrade/rollback proofs, and per-platform CI records.
- [Integrations](integrations.md#agent-providers) — provider, scheduler, and reporting verification notes.
- [Testing](testing.md#scenario-suite-t2) — offline scenario suite, live outage procedure, and dated live observations.
