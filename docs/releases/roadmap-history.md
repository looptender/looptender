# Roadmap history

This page keeps parts of the [roadmap](../roadmap.md) that were records of earlier passes. They were moved here on 2026-12-30, when the roadmap was restructured around [the plan to 1.0](../roadmap.md#the-plan-to-10), and are unchanged apart from links adjusted for this folder. Nothing here is a plan. A box shown here keeps the state it had when it was moved; open work is tracked in the roadmap.

## The version table before 2026-12-30

Replaced by [the plan to 1.0](../roadmap.md#the-plan-to-10).

The [working plan](v0.5.0-plan.md#6-versions-up-to-10-working-plan) sets the exit criteria for each version. The owner agreed to this order on 2026-12-12 and can revise it. The detailed sections below still follow their earlier order. The exact promises for 1.0 will be fixed at v0.8.0.

| Version | What an installer can rely on | Draws on |
| --- | --- | --- |
| v0.5.0 | Studio, account switching and Cortex to try on macOS; alpha | Studio S1–S7, Accounts, Cortex, Preferred routes |
| v0.6.0 | One journey on macOS: set up, run, switch accounts at a limit, return. Seen live: a first headless setup with help, and one move from Codex to Claude Code. Not live: the return | Next: first loop in five minutes; delivery priorities 0–1; section 7; Studio S8 |
| v0.7.0 | The same journey on Linux, Windows and every supported agent | Section 6; section 12 evidence, platforms and reach; schedules; lanes |
| v0.8.0 | Upgrades and rollback promised and tested; boundaries frozen | Section 12 provider terms and owner decisions; contributor terms; the cloud field list, protocol and account boundary ([accounts and online Studio](../design/accounts-and-online-studio.md)) |
| v1.0.0 | Stable: the promises hold until 2.0 | All of the above |

Every 0.x release is alpha. The version number says what a release promises as a whole; the evidence labels (implemented, fixture-tested, installed on one device, live-verified) say how far one feature has been proven.

## Reconciliation snapshots

Later upkeep passes add their snapshot at the top.

### Reconciliation snapshot — 2026-12-30 (after the roadmap restructure)

Reconciled with main at `65a8292ff` (the [#1627](https://github.com/looptender/looptender/pull/1627) merge), for the 18 pull requests merged since the pass below that no snapshot listed. No box was checked or unchecked, and one open box was added. The latest release is v0.6.0; everything below is on main for v0.7.0 and in no release. No provider or real agent was run.

- **The plan.** The [review of the roadmap to 1.0](../design/roadmap-to-1-0-review.md) was accepted ([#1597](https://github.com/looptender/looptender/pull/1597)) and the roadmap restructured around it ([#1601](https://github.com/looptender/looptender/pull/1601)).
- **Inside a machine.** [A guide and scripts](../smolvm-inside.md) run Looptender as a service in a smolvm machine ([#1602](https://github.com/looptender/looptender/pull/1602)), and a machine stop now shuts it down cleanly ([#1613](https://github.com/looptender/looptender/pull/1613)). Both were run on one Mac with a stand-in agent. `init` names a connectivity check it cannot reach ([#1612](https://github.com/looptender/looptender/pull/1612)), so `init` now makes [one network request](../diagnostics.md#what-goes-over-the-network).
- **ACP.** An agent that offers only `session/load` can be resumed ([#1598](https://github.com/looptender/looptender/pull/1598)), and a stopped turn is cancelled before its process is ended ([#1604](https://github.com/looptender/looptender/pull/1604)).
- **Sessionpipe.** The observed path is checked against the real program ([#1599](https://github.com/looptender/looptender/pull/1599)), the reader's tests run in a required Windows job ([#1609](https://github.com/looptender/looptender/pull/1609)), the guide shows how to watch a session ([#1627](https://github.com/looptender/looptender/pull/1627)), and the [parity design](../design/sessionpipe-parity.md) was accepted, with nothing built ([#1624](https://github.com/looptender/looptender/pull/1624)).
- **Lanes and models.** `lanes spawn` follows the model policy and the effort ceiling ([#1595](https://github.com/looptender/looptender/pull/1595)) and the loop's controls ([#1629](https://github.com/looptender/looptender/pull/1629)). An ordinary wake can say that no lane is working ([#1586](https://github.com/looptender/looptender/pull/1586)). A person can set a model for a while on one BB loop ([#1583](https://github.com/looptender/looptender/pull/1583), [#1600](https://github.com/looptender/looptender/pull/1600)).
- **Checks.** The race tests run in four partitions with room before their limits ([#1607](https://github.com/looptender/looptender/pull/1607)). The weekly runs fired on schedule for the first time and passed: [Windows](https://github.com/looptender/looptender/actions/runs/52104403131) and [Linux ARM](https://github.com/looptender/looptender/actions/runs/52088089277) on 2026-12-27, and [the container](https://github.com/looptender/looptender/actions/runs/52535922704) on 2026-12-29.
- **Plugin.** The BB plugin on main is 0.8.0; the released one is 0.7.0 ([#1596](https://github.com/looptender/looptender/pull/1596)).

### Reconciliation snapshot — 2026-12-30 (after the Homebrew update)

Reconciled with main at `1bbbc5351` (the [#1585](https://github.com/looptender/looptender/pull/1585) merge), for the eight pull requests merged since the pass below and its own. No box in this file was checked or unchecked. The latest release is v0.6.0; everything below except the release follow-up is on main for v0.7.0 and in no release. It is tested with fixtures and stand-ins only, and nothing was run live.

- **Release follow-up.** Homebrew's formula installs v0.6.0 ([tap PR #11](https://github.com/looptender/homebrew-tap/pull/11)), and one device ran the published v0.6.0 build ([record](../release-verification.md#v060-release-and-package-evidence)). Neither is live acceptance.
- **Finishing a loop from a sandboxed BB thread.** The [accepted design](../design/bb-thread-completion.md) ([#1577](https://github.com/looptender/looptender/pull/1577)) is built in three parts: the program takes a [request bound to the thread](../native-lanes.md#a-bb-threads-request-through-the-plugin) and the loop's supervisor decides on it ([#1581](https://github.com/looptender/looptender/pull/1581)), the BB plugin gains [`bb looptender complete` and `await-user`](../operations.md#ask-from-a-sandboxed-bb-thread) ([#1588](https://github.com/looptender/looptender/pull/1588)), and an agent in the loop's thread gets a tool that asks the same ([#1590](https://github.com/looptender/looptender/pull/1590)). BB does not confirm which thread ran a command. No live loop has been finished this way, and on Linux and Windows the sandbox is expected to stop the commands.
- **Accounts.** A plan or billing refusal [holds one account](../operations.md#a-plan-or-billing-refusal-holds-one-account) instead of the whole provider when its code is `billing_error` and the route states its account; every other restriction still holds the provider. Studio neither shows nor clears these holds, and no provider's real refusal has been captured ([#1585](https://github.com/looptender/looptender/pull/1585)). An opt-in Claude Code hook [records which account directory](../accounts.md#record-it-at-each-turn) a BB loop's thread runs with at each turn; it has not been seen in a live BB thread ([#1582](https://github.com/looptender/looptender/pull/1582)).
- **Diagnostics.** `looptender timeline --checks` prints [one line per check](../diagnostics.md#one-line-per-check), the first of five stages of its [design](../design/check-lines.md) ([#1584](https://github.com/looptender/looptender/pull/1584)).
- **Tests.** Short limits in the worktree tests no longer cover real Git reads, which had failed once on a slow runner ([#1593](https://github.com/looptender/looptender/pull/1593)).

### Reconciliation snapshot — 2026-12-28 (first pass after v0.6.0)

Reconciled with main at `ae8a29027` (the [#1575](https://github.com/looptender/looptender/pull/1575) merge), for the 16 pull requests merged since the v0.6.0 tag. No box was checked or unchecked. The latest release is v0.6.0; everything below is on main for v0.7.0 and in no release. It is tested with fixtures and stand-ins only. This pass checked no installed build and ran nothing live.

- **Release follow-up.** The [release record](../release-verification.md#v060-release-and-package-evidence) covers the published v0.6.0, and the rollback check in CI now runs it ([#1591](https://github.com/looptender/looptender/pull/1591)).
- **Supervision.** A provider restriction a person cleared is no longer recorded again from the same refused turn, a [known limit in v0.6.0](../operations.md#a-restriction-holds-the-whole-provider) ([#1589](https://github.com/looptender/looptender/pull/1589)). A paused, stopped or held loop stops showing an old outage once its daemon sees the network back ([#1564](https://github.com/looptender/looptender/pull/1564)). `complete` and `await-user` say why a sandboxed BB thread was refused, and `doctor` and the setup wizard warn about it earlier; such a thread [still cannot complete its loop](../operations.md#which-bb-permission-modes-let-a-thread-complete-its-loop) ([#1575](https://github.com/looptender/looptender/pull/1575)).
- **First setup.** `init` suggests a valid name and prints shorter commands, idle checks say what was and was not seen, and `start --foreground` prints one plain line per check on a terminal ([#1573](https://github.com/looptender/looptender/pull/1573)). `init` says why a BB thread was not confirmed and refuses its ID as a provider label ([#1574](https://github.com/looptender/looptender/pull/1574)). A reply typed at a terminal says how to finish ([#1551](https://github.com/looptender/looptender/pull/1551)). No timed setup has been repeated with these changes.
- **Names.** Places that still showed a loop's ID now show its name ([#1565](https://github.com/looptender/looptender/pull/1565)), and a new loop's ID holds the project and the role only ([#1557](https://github.com/looptender/looptender/pull/1557)). Studio's own pages, the text Core writes for Studio's reviews, and alerts that leave the device still use the ID in places.
- **Studio on Windows.** `looptender studio` [starts there](../windows.md#studio-on-windows), read-only ([#1571](https://github.com/looptender/looptender/pull/1571)), then opens the default browser and answers Ask ([#1579](https://github.com/looptender/looptender/pull/1579)). No person has used it on a Windows device.
- **Router and Telegram.** The router check tells this folder's front from another router folder's ([#1572](https://github.com/looptender/looptender/pull/1572)). The Telegram status card lists loops that wait for a person first and archived ones last ([#1576](https://github.com/looptender/looptender/pull/1576)).
- **Privacy.** Reports follow no redirect, Ask refuses when its daily count cannot be read, `router off` names the files it left, and the remote audit records three more refusals and counts records it could not write ([#1568](https://github.com/looptender/looptender/pull/1568)).
- **Tests.** The live network check runs as [one command](../live-network-cut.md#run-the-legs-with-one-command), which no live run has used yet ([#1566](https://github.com/looptender/looptender/pull/1566)). Child test processes no longer leave temporary folders behind ([#1570](https://github.com/looptender/looptender/pull/1570)).
- **Designs accepted on 2026-12-27, not built:** the [computer-use trial](../design/computer-use-trial.md), the [removal of the old panel](../design/old-panel-removal.md), [Unleashed and machines](../design/unleashed-and-machines.md) (questions 1 to 3) and [Studio's form](../design/studio-form.md). Each has its planned item below.

### Reconciliation snapshot — 2026-12-25 (upkeep pass)

Reconciled with main at `a89cccc12` (the [#1536](https://github.com/looptender/looptender/pull/1536) merge), for work merged since the pass below ([#1524](https://github.com/looptender/looptender/pull/1524), [#1525](https://github.com/looptender/looptender/pull/1525)). No box was checked or unchecked. The latest release was then v0.5.0. Everything below shipped in v0.6.0, tested with fixtures and stand-ins. This pass checked no installed build and ran nothing live.

- **Windows.** Looptender notices a file replaced while it checks it, a claim left by a crashed supervisor and a record it has cleared ([#1533](https://github.com/looptender/looptender/pull/1533)). [A new page](../windows.md) says who can read its files there and what is not supported ([#1535](https://github.com/looptender/looptender/pull/1535)). Batch files in folders with special characters run, with exact arguments ([#1536](https://github.com/looptender/looptender/pull/1536)). The whole Go suite passed on hosted Windows Server 2022 in [a temporary workflow](https://github.com/looptender/looptender/actions/runs/51675439178): 5,719 passed, 284 skipped, none failed. No scheduled or required check runs it, and nothing ran on Windows 10 or 11 or with a real agent, so T4 and M5 stay open.
- **Linux ARM and the container.** Two new workflows run weekly and by hand; the container one also runs on pull requests that change its files. Both passed on `main` at `f1ce37b4a`, started by hand: [Linux ARM](https://github.com/looptender/looptender/actions/runs/51637787384) and [Container](https://github.com/looptender/looptender/actions/runs/51637793631) ([#1529](https://github.com/looptender/looptender/pull/1529), [#1527](https://github.com/looptender/looptender/pull/1527)). They use hosted runners and stand-in agents. No image is published, and no service or reboot was tested on an ARM device, so K8, M2 and M3 stay open.
- **Studio and `client`.** Studio edits **Switch at** on a loop's own route list ([#1519](https://github.com/looptender/looptender/pull/1519)). `client prepare-resume` says whether its resume renews the no-progress limit ([#1523](https://github.com/looptender/looptender/pull/1523)).
- **Checks and release.** The nightly canary opens its issue only for something a person can act on, and Claude Code 2.1.358 is a recorded version ([#1528](https://github.com/looptender/looptender/pull/1528)). The v0.6.0 release steps were rehearsed before the freeze, with nothing tagged ([#1526](https://github.com/looptender/looptender/pull/1526)).

### Reconciliation snapshot — 2026-12-24 (upkeep pass)

Reconciled with main at `c54fd6af` (the [#1517](https://github.com/looptender/looptender/pull/1517) merge). No box was checked or unchecked. The latest release was then v0.5.0. Everything below shipped in v0.6.0, tested with fixtures and stand-ins. This pass checked no installed build and ran nothing live.

- **Toolchain.** Builds use Go 1.27.5, so v0.6.0 needs macOS 13 or newer ([#1440](https://github.com/looptender/looptender/pull/1440)).
- **Supervision.** An idle wake waits while the network is down ([#1472](https://github.com/looptender/looptender/pull/1472)). `daemon-shutdown` works after a configuration edit ([#1491](https://github.com/looptender/looptender/pull/1491)). Every loop with a headless Codex route has a request folder, where a sandboxed session can ask for a person or say it is finished ([#1490](https://github.com/looptender/looptender/pull/1490), [#1507](https://github.com/looptender/looptender/pull/1507)).
- **Lanes.** No lane starts on a route recorded at a usage limit ([#1483](https://github.com/looptender/looptender/pull/1483)). Fault tests cover interrupted lanes and damaged lane, schedule, limit and permission records ([#1479](https://github.com/looptender/looptender/pull/1479), [#1481](https://github.com/looptender/looptender/pull/1481), [#1515](https://github.com/looptender/looptender/pull/1515)).
- **Studio.** The snapshot carries loop history, lane disk and notices, and the pinned Studio shows them ([#1501](https://github.com/looptender/looptender/pull/1501), [#1502](https://github.com/looptender/looptender/pull/1502), [#1503](https://github.com/looptender/looptender/pull/1503)).
- **Remote Studio.** Merged after that commit, at `da0cf3be`: Tailscale 1.106.7, with the library's diagnostic log uploads off ([#1443](https://github.com/looptender/looptender/pull/1443)). Not tried on a real tailnet.
- **Upgrade.** Going from v0.5.0 to a newer build and back is tested with the published v0.5.0 executable ([#1497](https://github.com/looptender/looptender/pull/1497)).

### Reconciliation snapshot — 2026-12-23 (upkeep pass)

Reconciled with main at `2a5cafa7` (the [#1409](https://github.com/looptender/looptender/pull/1409) merge) for work merged since 2026-12-19. No box was checked or unchecked. The latest release was then v0.5.0, and everything below shipped in v0.6.0 with fixture tests. This pass checked no installed build and ran nothing live. Snapshots older than the one below are in this file's history.

- **Supervision.** A stall nudge is skipped when input is already queued, which raises the build-adoption state format to 12 ([#1385](https://github.com/looptender/looptender/pull/1385)). A registered loop still blocks a second one on a transferred thread when its configuration is missing or invalid ([#1381](https://github.com/looptender/looptender/pull/1381)). `status` and `await-user` say that answering a question does not end the hold ([#1414](https://github.com/looptender/looptender/pull/1414)).
- **Lanes.** Lane request admission is serialized ([#1393](https://github.com/looptender/looptender/pull/1393)). A stronger or unrecognised Claude model needs confirmation for a new lane ([#1400](https://github.com/looptender/looptender/pull/1400)) and for a checkpoint handoff ([#1406](https://github.com/looptender/looptender/pull/1406), [#1422](https://github.com/looptender/looptender/pull/1422)).
- **Studio and the menu.** A coordinator can start on a signed-in account ([#1394](https://github.com/looptender/looptender/pull/1394), [#1404](https://github.com/looptender/looptender/pull/1404)), and one whose start is unclear stays under Needs you ([#1405](https://github.com/looptender/looptender/pull/1405)). An agent schedule can be added, saved disabled ([#1398](https://github.com/looptender/looptender/pull/1398), [#1422](https://github.com/looptender/looptender/pull/1422)). Every macOS menu row opens Studio with the same access ([#1396](https://github.com/looptender/looptender/pull/1396)). Ask offers the current Claude models ([#1399](https://github.com/looptender/looptender/pull/1399)).
- **Away mode.** A permission prompt notice that failed is sent again, and `away status` names the ones that did not arrive ([#1402](https://github.com/looptender/looptender/pull/1402)).

**Release labels.** Many items in this file were written before the v0.5.0 tag (`294eaddb`, 2026-12-13) and once said "unreleased". A pull request merged before that tag is in v0.5.0; one merged after it, up to the v0.6.0 tag (`2592a2ef`, 2026-12-27), is in v0.6.0; one merged after that tag is on main for v0.7.0, with the BB plugin at v0.8.0, and in no release. "Installed from main at" a commit means one device ran that build; it is not live acceptance.

### Reconciliation snapshot — 2026-12-14 (roadmap audit)

Reconciled with main at `e8bfc754` (the [#1139](https://github.com/looptender/looptender/pull/1139) merge), against a read-only audit of every unchecked box. No box was checked or unchecked. Corrections: v0.5.0 and BB plugin v0.6.0 were published from one tag on 2026-12-13, so the 2026-12-12 snapshot's "no release has been tagged since v0.4.0" is out of date; Homebrew still installs v0.3.0; Studio's Routes, Approvals, Settings and Schedules (S3, S4, S6, S7) and most of loop detail (S5) exist and are in v0.5.0; Cortex Stage 1b (CXT4) has run. Each box that waits only for live or installed evidence now names what is missing and who can produce it. Boxes overtaken by Studio, by later designs or by duplicates are marked, not checked or deleted; closing them is the owner's or the coordinator's call. Draft decision PRs [#1133](https://github.com/looptender/looptender/pull/1133) and [#1142](https://github.com/looptender/looptender/pull/1142) are tied to the boxes they affect.

## Release and verification status up to v0.5.0

Two boxes left this section when it moved. The box for publishing CLI v0.4.0 was [closed as superseded](../roadmap.md#closed-without-building). The box for the tagged plugin installation is still open, under the roadmap's [release gates](../roadmap.md#release-gates).

The [release record](../release-verification.md#v060-release-and-package-evidence) covers the published CLI v0.6.0 archives at `2592a2ef`; the [rehearsal record](../release-verification.md#v060-release-rehearsal) covers the checks before the tag. The macOS menu app 0.4.0 is source only. See [remaining checks](v0.6.0-plan.md#8-what-v060-left-open) for Homebrew, the separate plugin install and live walkthroughs.

- [x] Publish CLI v0.3.0 and BB plugin v0.4.0 source from one tag, and verify CLI package parity. All six published archives passed checksum and exact-inventory checks; the downloaded macOS arm64 executable passed both stand-in smoke scripts. Homebrew fresh, upgrade, alias and legacy-upgrade checks passed. See [v0.3.0 evidence](../release-verification.md#v030-release-and-package-evidence). Tagged plugin installation and live walkthroughs remain open.

- [x] Publish CLI v0.2.0 and BB plugin v0.3.0 from one tag, and verify CLI package parity. All six downloaded archives passed checksum and exact-inventory checks, and the downloaded macOS arm64 executable passed both smoke scripts with stand-ins. The Homebrew formula, with its licence field changed, passed a fresh macOS arm64 install. See [v0.2.0 evidence](../release-verification.md#v020-release-and-package-evidence).
- [x] Publish CLI v0.1.5 and BB plugin v0.2.0 source from the checked tag, and verify CLI package parity. All six downloaded archives passed checksum/content checks; native macOS/Linux package smoke checks use stand-ins. Homebrew passed a fresh macOS arm64 installation and goal-setup/help assertions. See [published evidence](../release-verification.md#v015-release-and-package-evidence).

Use the [tagged release and package evidence](../release-verification.md#v040-release-and-package-evidence) when interpreting the implementation checkboxes below.

| Surface | Availability | Verification boundary |
| --- | --- | --- |
| Goal records/context, BB transfer CLI, registry and client controls | Released in v0.1.4 CLI archives and Homebrew | Offline fixtures; package installation does not verify live provider adoption or transfer |
| Goal-aware setup, send provenance and goal-help correction | Released in CLI v0.1.5 and matching Homebrew | Offline fixtures and package checks; live onboarding remains open |
| Recovery and reliability changes, the panel, run discovery, defined agents, Cursor | Released in CLI v0.2.0 and matching Homebrew | Offline fixtures and package checks; network-aware recovery observed once in a real outage ([record](../testing.md#observed-once-a-real-outage-2026-11-14)), lanes and the full procedure not; see the [v0.2.0 notes](v0.2.0.md#what-is-fixture-tested-and-what-is-live) |
| BB plugin goal setup/transfer/status additions, Continue-existing, and service startup | v0.5.0 published in v0.4.0 tag (v0.4.0 in v0.3.0; v0.3.0 in v0.2.0; v0.2.0 in v0.1.5); separate Git installation | SDK/DOM fixtures and bundle checks; live deployment remains unverified |
| Native macOS menu preview | Menu-bar accessory; no Dock settings/HOME window; developer build; pauses, stops and resumes a loop after a native confirmation showing the panel's review; no packaged installer | Native build, unit and real-CLI fixture checks; no confirmation answered by a person; accessibility and live adoption remain incomplete |
| Telegram remote channel | Released in CLI v0.3.0 (`TG1`–`TG4`): `looptender telegram setup\|status\|test\|poll\|topics\|service\|disconnect` and outbound `loop.report.format: telegram`; `TG5` planned ([design](../telegram.md)) | Offline HTTP stand-ins and independent terminal QR decoding only; phone scanning, a real background service and live Telegram Bot API verification remain open; opt-in local `doctor --telegram` pairing diagnostics are implemented |
| Automatic selected-context usage | Implemented in v0.4.0 (#572) as an explicit selection grant; v0.5.0 makes it on by default for every connected, reviewed selection with a model-free reader ([details](../accounts.md#usage-kept-current-by-default)), reads an account a running loop uses about every 5 minutes instead of 15 (#996) and adds a Grok Build reader where `grok usage --json` answers (#997), both installed from main at `a4aad826`; updated menu or non-offline panel/dock worker required | Offline ownership/cadence/cancellation fixtures; release does not establish rollout, opt-in or installed/live acceptance |
| Full BB pilot and headless recovery journey | Acceptance unfinished | Existing partial live observations do not close the walkthrough gates |

Existing user authorization and repository merge policy remain in effect. Review workflows may require stronger gates for explicitly designated sensitive work, but a model recommendation or a timeout never grants new authority. This reassessment does not add a blanket human-approval requirement to already authorized routine work.

## The order list of section 12

Replaced by [the plan to 1.0](../roadmap.md#the-plan-to-10).

The [owner priorities](../roadmap.md#owner-priorities-and-implementation-boundaries) guide the next product slices: useful-work coverage, account polling acceptance plus real pooling/distribution, HOME/Accounts and bounded shared intensity, with native macOS first. The list below preserves the wider dependency backlog; it is not a serial queue that blocks independent offline work while a live or person-gated item waits. Reconcile implementation and evidence before selecting a slice; an unchecked item may already have partial source support.

1. N1, with H1: phone notification presets.
2. EV3: a repeatable live network-cut run.
3. M4, B6, DR6, B3: credentials and billing on a new machine.
4. TOS8, FC10, B9: the honest-limits documentation pass.
5. M1: Windows in the full CI matrix, plus the ARM runners.
6. M2, M3: an install path and a service path on every platform.
7. V5b, with V5a and V4e: a paired browser as a panel-only device, after recovery is proven.
8. M5, EV1, EV2, EV6: the tested-on matrix, the evidence page, support tiers and scheduled VM runs.
9. H5a, H3a: fleet status by outward snapshot, and headless enrolment.
10. DR2, DR1, DR5: the upstream canary, tested versions and the failed-is-not-healthy case.
11. E1, E2, E6: the wake hint, the wake on a headless turn's exit, and its measurement.
12. B1, B2, B4: the usage ledger, per-loop limits and a device-wide daily budget.
13. TOS3, TOS1, TOS2, TOS6, TOS5, TOS4, TOS7: the account guard rails.
14. E3: the BB plugin as an event forwarder.
15. FC1, FC2, FC5, FC7: delivery state, the base-moved notice, `pr-ready` and the needs-you list.
16. N2: reply actions through the notifier.
17. B5, B7, B8: the hold threshold, the overage guard and documented reading sources.
18. DR4, DR3, DR8, DR7: unrecognised-shape counters, fixture provenance, capability checks and the ACP statement. DR9 is done in K5's own line.
19. EV4, EV5: the weekly live canary and the public recovery log.
20. E4, E5, E7: opt-in hooks and examples without a resident daemon.
21. FC6, FC8, FC3, FC4, FC9: the review-backlog bound, flags, lane overlap, collision keys and the duplicate-goal warning.
22. V5c: the panel as a home-screen web app.
23. B10, B11: probe usage history and usage in the completion report.
