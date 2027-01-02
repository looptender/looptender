# The roadmap to 1.0, reviewed (design)

Status: **accepted by the owner on 2026-12-30: all twelve questions, two with an adjustment ([decided](#decided-2026-12-30)). Nothing here is built, and this page changes no roadmap text.** Written on 2026-12-30 against `main` at `1bbbc5351`, three days after v0.6.0 was published. It asked the owner twelve questions, each with a recommendation and what it costs. Every 0.x release stays alpha.

Two marks are used throughout:

- **[checked]**: read in the source at that commit, or on GitHub on 2026-12-30.
- **[inferred]**: my reading or estimate. Treat it as an opinion to test.

Nothing in this review was run live. No loop, account, route, schedule or installed build was touched.

## Decided (2026-12-30)

The owner answered all twelve [questions](#9-questions-for-the-owner) on 2026-12-30, relayed by the Looptender coordinator. Ten are as recommended. Questions 5 and 11 carry an adjustment. The rest of this page is kept as it was written, so where it says "recommend", read these answers.

1. **The definition of 1.0:** yes. The journeys in section 1, live on macOS arm64 and Linux, for headless Claude Code and Codex; everything else preview.
2. **The contained journey:** yes, split as in section 8. Looptender and a headless agent unattended inside a Linux machine, with no BB, is a defining journey. Sessionpipe is its read-only window.
3. **Linux x86_64:** decided at the freeze. Until then the default is the honest label, "tested in CI only".
4. **Four releases:** yes. v0.7.0, v0.8.0, v0.9.0 as the freeze, v1.0.0.
5. **No new feature track:** yes, with a change. Until v0.8.0 exits, no new feature track starts outside the three priorities (Sessionpipe, ACP, Looptender inside a machine) and the designs already accepted. The stop list in section 4 otherwise stands.
6. **The computer-use trial:** yes. It moves to after v0.8.0. The Windows work stays as accepted.
7. **ACP:** yes. Grok Build and Antigravity parity stop being goals of their own. The one named agent is chosen when the live turn is authorised.
8. **Sessionpipe at 1.0:** yes. Observation, reporting with one live receiver check, and the opt-in wake proven once. Back stays held.
9. **Restructure the roadmap:** yes, in one reviewed docs change. That change is [the plan to 1.0](../roadmap.md#the-plan-to-10) in the roadmap; the line numbers in section 2 below are those from before it.
10. **No Apple notarization at 1.0:** yes, and the promise says so.
11. **Security and legal review:** yes to the independent lane that reviews the local security boundary. The lawyer's reading is not decided.
12. **One live sitting per release:** yes.

No date is published for any release. These answers approve no tag, install, spend, sign-in or live run; each of those is still asked for separately.

## Summary

**Should the roadmap be re-evaluated? Yes.** The code has outrun the proof, and the roadmap has outrun its own plan.

- The roadmap has **492 boxes: 155 checked, 337 open** [checked]. About 161 of the open ones name code that is already in source or in a release, and 43 of those are open only because nobody has seen the feature work on a real device [inferred, by keyword].
- The evidence table has **50 platform and agent rows. None is live-verified.** 30 are fixture-tested with native CI, 11 are partial, 9 are planned [checked, [evidence](../evidence.md)].
- v0.6.0 met none of its exit criteria as written [checked, [roadmap](../roadmap.md)]. The current plan for v0.7.0 then asks for the same journey on Linux, Windows and every supported agent.
- Writing code is not what limits the project. About 2,000 commits went into v0.6.0 in two weeks [checked]. What limits it is a person's time at a real device with a real account.

**What I recommend, in eight lines:**

1. Define 1.0 as **seven journeys a person can complete from the published docs**, live-verified on two platforms with two agents, and label everything else preview ([section 1](#1-what-10-should-mean-for-a-person-who-installs-it)).
2. Add an eighth journey: **Looptender and a headless agent running unattended inside a contained Linux machine, with no BB.** It serves the owner's three priorities and is the cheapest way to live Linux evidence ([section 8](#8-sessionpipe-acp-and-looptender-inside-a-machine)).
3. Treat Sessionpipe in that journey as **the window out of the machine, read-only**, and prove it with one live receiver check. Its send boundary stays as documented.
4. Make ACP the one protocol path for every agent that is not Claude Code or Codex. **Drop Grok Build and Antigravity parity as goals of their own.** Plan nothing on the open ACP permission proposal.
5. **Start no new feature track until the journeys are seen live.** Section 4 names what to stop.
6. Ship **four releases: v0.7.0, v0.8.0, v0.9.0, v1.0.0**, one theme each. This inserts one release before 1.0 ([section 5](#5-the-sequence-from-v070-to-v100)).
7. Say plainly that **1.0 is not notarized by Apple**, and keep every feature that needs the presence check out of the 1.0 promise.
8. After the decision, **restructure the roadmap in one reviewed docs change**: one table of journeys and their evidence, history moved to the release pages.

**What it needs from the owner:** about one sitting of two to three hours per release for live checks, plus waiting for usage resets [inferred]; a sign-in inside a machine, which is theirs alone; and the twelve answers in [section 9](#9-questions-for-the-owner).

## 1. What 1.0 should mean for a person who installs it

### The definition today

The [working plan](../releases/v0.5.0-plan.md#6-versions-up-to-10-working-plan) describes "stable" as a list of journeys verified live on each platform, a promise about upgrades and saved state, and frozen security and privacy boundaries [checked]. It names macOS arm64 and Linux x86_64 for every journey, and Windows 11 x64 and Linux arm64 for the command-line journeys. It says the exact promises are fixed at v0.8.0.

### Where it over-reaches

- **v0.7.0 asks for every agent on five platforms.** That is the 50-row table, with no row live-verified today [checked].
- **Linux x86_64 is named as a full-journey platform**, yet the only live Linux path on record is an arm64 guest on one Mac [checked, [evidence](../evidence.md)].
- **Grok Build (formerly Cursor) and Antigravity parity** must be "closed or dropped" in v0.7.0. Neither has had a full live journey, and both now sit on the same ACP runner [checked, [availability](../availability.md)].
- **Windows command-line journeys** need a person at a Windows device with a real account. The full test suite passed once on a hosted Windows runner; no live provider run exists [checked].

### What it misses

- A first setup **nobody helped with**. The one recorded walkthrough was with help [checked].
- An upgrade and a way back using **the published archives**. For v0.6.0 this was not run [checked, [release verification](../release-verification.md)].
- A journey with **no BB at all**, named as such.
- **Uninstall**, verified once.
- What "supported" means, and how long saved state is read.
- A statement that the macOS build is **not signed or notarized by Apple**.
- A **security review** of the local product as a whole.

### Proposed definition

> A person with a Claude Code or Codex account, following only the published docs, on a supported device, can do all of this:
>
> 1. **Install** from Homebrew or a published archive, and check what they installed.
> 2. **Set up a first loop without help**, and see two turns and a resume.
> 3. **Leave it.** At a usage limit the loop moves to the next preferred route, and returns to the most preferred route after the reset. A refusal, a policy block or an account restriction holds the loop for a person and never moves it.
> 4. **Pause, stop and resume** from the command line and from Studio.
> 5. **Come back after trouble.** The loop survives a supervisor restart, a device restart under a service, and a network cut.
> 6. **Upgrade** from the previous minor release and **go back**, with published archives and real saved state.
> 7. **Uninstall**, leaving nothing running and nothing changed that the docs did not list.
> 8. **Run it contained** (proposed, [question 2](#9-questions-for-the-owner)): the same loop and agent, unattended, inside a Linux machine, with no BB.

**Supported** means three things. Every journey has a dated live record with a real provider on that platform. The journeys are run again live for every minor release. A defect in a supported journey blocks a release.

**Preview** means it ships, it is documented, it may change or break, and no promise covers it.

| | Supported at 1.0 | Preview at 1.0 |
| --- | --- | --- |
| Platforms | macOS arm64; Linux, proven live on arm64 inside a machine | Linux x86_64 unless one live walkthrough is recorded ([question 3](#9-questions-for-the-owner)); Windows 11 x64; containers |
| Agents | Headless Claude Code and Codex | Everything through ACP except one named agent ([question 7](#9-questions-for-the-owner)); Grok Build; Antigravity; custom adapters |
| Hosts | No host needed. A BB thread on macOS is a supported host, at the BB versions the release names | Sessionpipe observation and wake |
| Features | Supervision, preferred routes and accounts, local Studio, a service, upgrade and rollback. Looptender lanes and owned schedules, each with one live record | Away mode, Telegram, Studio from a phone, Ask, Cortex beyond plain memory, metered API routes, the account router between two subscriptions of one provider, online Studio, the relay, everything that needs the presence check |

The same-provider account router is preview because its risk is not technical ([section 6](#6-risks-outside-the-code)). The journey in step 3 can be met by moving between providers.

## 2. Where the roadmap is out of date

Line numbers are those of [docs/roadmap.md](../roadmap.md) at `1bbbc5351`. I changed none of these [checked, unless marked].

| Where | What is out of date or duplicated | Reference |
| --- | --- | --- |
| Versions table, 14 to 26 | The v0.7.0 row still says "every supported agent" on Linux and Windows. The work accepted for v0.7.0 on 2026-12-27 is narrower and appears only in a snapshot at line 487. | Working plan, section 6 |
| "v0.6.0: what is left", 28 to 50 | Written before the tag. It says the Homebrew formula installs v0.5.0; the tap was updated on 2026-12-30. | Tap pull request 11; #1594 is open to correct the docs |
| "HIGH PRIORITY: conserve subscription usage", 107 to 238 | 0 of 11 boxes checked. It is the first detailed section, yet no version depends on it. | Working plan, section 6 |
| Cortex dual-format, 363 to 381 | CXT2 says "Superseded 2026-12-07" and is still an open box. CXT5 depends on it. | Line 375 |
| Delivery priorities, 428 to 486 | Priority "Add a dock" describes the page Studio replaced. The owner decision on a permissively licensed specification (432) was answered for ACP on 2026-12-19. | [ACP adoption](acp-adoption-and-conformance.md) |
| Five reconciliation snapshots, 487 to 535 | Each says no box was checked or unchecked. They are history and take 50 lines. | Lines 487, 501, 510, 521, 532 |
| "Current release and verification status", 536 to 563 | Describes v0.4.0 and v0.5.0. Line 540 is an open box to publish CLI v0.4.0. v0.6.0 is the latest release. | GitHub releases |
| Section 2, diagnostics | One box is marked a duplicate and stays open. 30 open boxes in the file mark themselves overtaken (24), duplicate (4) or superseded (2) [inferred, by keyword]. | |
| Section 6, 804 to 877 | Headed "Cursor"; the product is Grok Build. The generic ACP runner landed in v0.6.0, which makes the separate parity tracks largely one piece of work. `session adopt` has been "planned" since 2026-11-14. | #1295, #1298, #1301 |
| Scheduled runs, 1071 to 1122 | Line 1086 says it "adds no automatic fresh-session". An owned schedule starts one fresh session per occurrence. Line 1112 says a run's route comes from the loop; an owned schedule names its own route. | AGENTS.md, second case; [schedules](../schedules.md) |
| Menu, Studio, Dock, "Panel feature set", 1133 to 1337 | The panel list has 4 of 39 boxes checked. The old page was removed on macOS and Linux in v0.6.0, and in source Windows now opens Studio read-only. Several items delivered in Studio are still open under the panel. The glossary still calls the panel's name unsettled. | #1501 to #1503, #1518, #1571, #1579 |
| Telegram TG5, 1333 | Open box for chat steering, which the own-interface design calls superseded. | [Own interface](own-interface.md) |
| Section 12 introduction, 1357 to 1360 | Says "keepgoing" and "headless Linux server", and that install is verified only with Homebrew on macOS arm64. 0 of 71 boxes in section 12 are checked, though the network-cut run happened on 2026-12-25, the provider terms page exists and relay fixtures are in source. | [Relay R0](../relay-r0.md) |
| "Order", 1481 to 1508 | 23 entries that the version table replaced. The working plan says so itself. | Working plan, line 176 |
| "Decisions for the owner", 1509 to 1520 | Nine questions; several were answered in December. | |
| "Deliberately out of scope", 1521 to 1538 | Lists "A hosted relay" while the relay design was decided on 2026-12-14. | [Relay](relay.md) |
| Working plan, line 190 | Says conversations are created "only in the four documented cases". AGENTS.md lists five. | AGENTS.md |
| Design status lines | Five design pages say nothing is built where a first slice is in source: relay, Traceweave support, project goal, old panel removal, away mode section 12. I confirmed the relay one; the rest come from a second reading [inferred]. | [Relay R0](../relay-r0.md) |

## 3. The gap between "merged and fixture-tested" and "works for a person"

### The count

| State | Boxes | Mark |
| --- | --- | --- |
| Checked | 155 | [checked] |
| Open, and the roadmap itself marks it overtaken, duplicate or superseded | 30 | [inferred, by keyword] |
| Open, code is in source or a release | about 161 | [inferred, by keyword] |
| of which, open only for live or installed evidence ("Still missing") | 43 | [inferred, by keyword] |
| Open, no code named: parents of groups, planned work, owner decisions | about 146 | [inferred, by keyword] |
| **Total** | **492** | [checked] |

Since the v0.6.0 tag, 24 pull requests have merged to `main` (97 commits) and 11 are open [checked]. No acceptance box moved in that time.

### The ten largest unverified claims

| # | Claim the docs make or imply | What has been seen | The live check |
| --- | --- | --- | --- |
| 1 | A loop returns to the most preferred route after a reset | One move at a limit, 2026-12-25. The return has never been seen. | Leave that loop running through a real reset |
| 2 | A loop moves between two accounts of one provider | Two checks on test folders. Never at a real limit in real work. | One move at a real limit, on accounts the owner chooses |
| 3 | A new person sets up a first loop in five minutes | One walkthrough, with help | One person who did not build it, with only the docs |
| 4 | A loop under a service survives a device restart and a network cut | A network-cut run in a macOS guest with one agent; a restart of a Linux guest with a stand-in | Restart the real Mac with a real loop under the service; repeat the cut with Codex |
| 5 | A person can upgrade and go back | CI against fixtures. Not run with published archives for v0.6.0. | Upgrade a device with real loops, then restore the copy |
| 6 | Looptender lanes work | Fixtures. No real Claude Code lane in a worktree; real Codex turns with lane Git unverified. | One lane per agent, to a handoff |
| 7 | An owned schedule fires a real session | Fixtures | One occurrence on a real route |
| 8 | The actions only a person may take work on an installed build | No person has answered the real presence prompt or a menu confirmation. Away mode, Telegram and Studio from a phone were not tried live. | One sitting on an installed build |
| 9 | It works on Linux and Windows | No live provider run on any platform but macOS arm64. Published Linux arm64, macOS amd64 and Windows programs have never been executed. | The contained journey for Linux; a labelled preview for Windows |
| 10 | A refusal, restriction or plan refusal holds and never moves | Account holds are fixture-tested only [checked]. I found no dated record of a real one being held [inferred]. | One real plan refusal on a second account, which the design already leaves to the owner |

The next five: a Sessionpipe wake delivered to a real session, any real agent through generic ACP, a metered API route with a real charge, Telegram delivery, and install from the tagged BB plugin.

### Which live checks retire the most risk per hour of the owner's time

Times are estimates [inferred].

| Order | Sitting | Owner's time | Retires |
| --- | --- | --- | --- |
| A | Leave one loop through a reset; arrange one same-provider move | 20 minutes, then waiting | 1, 2 |
| B | On the Mac: upgrade with published archives and go back; service and restart; pause, stop and resume from both places | 2 hours | 4, 5, part of 8 |
| C | The contained journey: sign in inside a machine, start it, leave it overnight | 30 minutes, then waiting | 9 for Linux, journey 8, all three priorities |
| D | One lane and one schedule on real routes | 30 minutes | 6, 7 |
| E | A first setup by someone who did not build it | 30 minutes of someone else's time | 3 |

Agents can prepare every one of these alone: the scripts, the checklists, the stand-in runs and the record templates. They cannot run any of them.

## 4. What to cut, defer or merge

The recommendation is less. Each line is a recommendation, not a decision.

**Stop building until the journeys are seen live:**

| Item | Recommendation | Why |
| --- | --- | --- |
| "Every agent on five platforms" as the v0.7.0 goal | Cut. Replace with the definition in section 1 | No row is live-verified; the matrix cannot be closed by one person |
| Grok Build and Antigravity parity | Cut as goals. Both ride the ACP runner and are preview at 1.0 | One runner serves both; neither has a full live journey |
| Further agents, IDE chats, cloud-session targets (K5, K6, K7) | Defer past 1.0 | Each needs its own live walkthrough |
| Loops across devices, devices and reach, fleet coordination | Defer past 1.0, as one section | One owner, mostly one device; 0 of 27 boxes checked |
| Online Studio, the relay beyond its fixtures, teams | Defer past 1.0. The decided designs stand | They need a deployed service, a review and a privacy policy |
| Unleashed and the sealed away state | Leave parked | They need a signed helper, and no date exists for that |
| The computer-use trial | Move after v0.8.0 ([question 6](#9-questions-for-the-owner)) | It was accepted for v0.7.0 three days ago; the contained journey should come first and shares the machine |
| Section 9, independent review and configured stages | Defer past 1.0 | 0 of 5 checked; no journey needs it |
| Cortex lessons loop, memory pack growth, dual format | Defer past 1.0, apart from fixes | Cortex beyond plain memory is preview at 1.0 |
| Telegram chat steering (TG5) and new Telegram features | Cut TG5; freeze the rest | Already marked for retirement |
| New Studio pages and the panel wish-list | Freeze. Fix what the journeys touch | 39 panel items, most never asked for by a journey |
| "Conserve subscription usage" and usage-aware timing beyond what ships | Defer; make no savings claim | The release notes already decline to claim a saving |
| Spend and reaction-time items in section 12 | Defer, except what a journey needs | 0 of 17 checked |

**Keep, and finish:**

- Windows as accepted: Studio read-only and the old panel's removal. Then stop; Windows is preview at 1.0.
- Account holds, check lines, the turn hook, completion from a BB thread: merged, each owes one live check.
- The upstream canary (DR2). Provider tools change monthly, and a 1.0 promise needs early warning.

**Merge:**

- The Dock, V1 to V7 and "Panel feature set" into the Studio list, closing what Studio already does.
- P11 into coordinating lanes, which its sub-items repeat.
- The Sessionpipe items, the protocol transport (K4) and the conformance suite (T1) into one track, "independent of any one harness".
- Evidence and platforms (EV, M) into the release gates, so they stop being a separate list.

## 5. The sequence from v0.7.0 to v1.0.0

Four releases. The current table has three. The added one separates "prove it off BB" from "freeze the promises", which are different kinds of work.

| Version | Theme | Enters when | Exits when |
| --- | --- | --- | --- |
| **v0.7.0** | The macOS journey, proven | Now | Journeys 1 to 6 have live records on macOS arm64 for Claude Code and Codex, including the return after a reset, a restart under the service, and an upgrade from v0.6.0 and back with published archives. The work already accepted for v0.7.0 is merged. No new platform claim. |
| **v0.8.0** | Off BB, inside a machine | v0.7.0 is published | Journey 8 has a live overnight record with Looptender inside the machine as a service. A usage limit inside a machine is classified, not `unknown`. One real agent has run through `adapter: acp`. Sessionpipe has one live receiver check and one live wake. One lane and one schedule have live records. |
| **v0.9.0** | Freeze | v0.8.0 is published | The 1.0 promises are written: stable configuration and output, the saved-state policy, upgrade and rollback tested from the last two minors. An independent security review is done and its findings are fixed or accepted in writing. Uninstall is verified. Preview labels are final. Contributor terms and the provider terms page are re-read. The roadmap is restructured. |
| **v1.0.0** | No new features | A v0.9 build has been the owner's daily build for two weeks with no defect that loses state | Every supported journey is run again, live, on the tagged build on both platforms. |

### Who each release needs

| | Agents alone | The owner's time | An owner decision | Money | Apple account |
| --- | --- | --- | --- | --- | --- |
| v0.7.0 | All code, docs, stand-in runs, checklists | Sittings A and B; installs; the tag | This page | None | No |
| v0.8.0 | Scripts, the ACP conformance profile, fixtures | Sittings C and D; a sign-in inside a machine; a live ACP turn | Questions 2, 7, 8 | Possibly a rented Linux device, [question 3](#9-questions-for-the-owner) | No |
| v0.9.0 | The review lane, the restructure, the policy drafts | Reading the review; sitting E; uninstall | The promises; contributor terms | A lawyer, if wanted ([question 11](#9-questions-for-the-owner)) | No |
| v1.0.0 | The rerun checklists | One long sitting on each platform; the tag | The word "stable" | None | No, if [question 10](#9-questions-for-the-owner) is yes |

### How long

v0.4.0, v0.5.0 and v0.6.0 were 12 and 14 days apart [checked]. Each release above waits on at least one usage reset and one sitting, so two to three weeks each is realistic, which puts 1.0 two to three months out [inferred]. I would not publish a date.

### What would make 1.0 slip

- **The owner's time.** Every exit above is a live check only they can run.
- **Limits cannot be made to order.** The return after a reset needs a real reset.
- **Mac runners.** In 38 recent merge-queue runs, each took 21 to 72 minutes, and 20 were labelled failed. In the one I opened, every test passed and only the first macOS attempt had found no runner [checked for that run; inferred for the rest].
- **Provider tools changing.** The docs name twelve Claude Code versions that evidence was recorded against [checked].
- **Upstream gaps** in Sessionpipe and ACP, listed in section 8.
- **New features.** Each one adds a box that needs a live check.
- **The Apple account**, only if 1.0 is defined to need a signed build. I recommend it is not.

## 6. Risks outside the code

**Provider terms on several accounts and switching.** The project's own [reading](../accounts-and-provider-terms.md) says it is not legal advice, that two or more consumer subscriptions of one provider "may conflict with that provider's terms", and that a provider may restrict an account, which Looptender cannot undo [checked]. Three terms decisions are still open there (TOS3, TOS6, TOS7). The roadmap should keep same-provider switching opt-in and preview at 1.0, define journey 3 so that it is met by moving between providers, decide the three open items before the freeze, and keep re-reading the page at every release.

**Dependence on BB.** The first journey, the coordinator tools and most live evidence run in BB threads. BB does not confirm which thread ran a plugin command, so several checks are cooperative, and a change in the `bb` command's output can break the adapter [checked]. The roadmap should make every defining journey run with no BB, name the BB versions each release was tested with, and put the `bb` output shape in the upstream canary. The owner's stated reason for the three priorities is exactly this: independence from BB and from any one harness.

**The unsigned Mac build.** Release archives are not signed or notarized by Apple and do not include the Touch ID helper; features that need that check stay off in them [checked, [v0.6.0 notes](../releases/v0.6.0.md)]. No date exists for an individual Apple developer account, and none should be planned around. The roadmap should say in the 1.0 promise that the build is distributed through Homebrew and archives with checksums and Traceweave signing records, and is not notarized; and it should keep every presence-gated feature in preview. A command-line program installed by Homebrew is not stopped the way a downloaded app is [inferred]; the install journey should record what a person actually sees.

**One maintainer.** One person holds every live gate, every install and every release, mostly on one device. The docs are 169 pages and about a million words [checked], more than a second person can absorb. The roadmap should add a release runbook a second person could follow, a short "start here" path, and a plain support statement in the README: best effort, one maintainer. Sitting E doubles as the test of whether anyone else can use it.

**Licensing.** The project is source-available under the Sustainable Use License, with a pledge that the local runtime stays source-available and that existing public features do not move behind a paywall [checked, LICENSING.md]. CONTRIBUTING.md says the formal contributor agreement is to be reviewed before 1.0 [checked]. The ACP conformance profile is to be contributed upstream under Apache-2.0, with no change to the project's own licence [checked]. The roadmap should put the contributor-terms review in v0.9.0 and state that a source-available licence may slow adoption by other tools, which the upstream profile is meant to offset.

## 7. What a 1.0 needs that the roadmap lacks

| Item | What exists today | Must-have for 1.0? |
| --- | --- | --- |
| **Upgrade and rollback guarantee** | An outline in the working plan; a rollback CI job against fixtures; the documented way back is a copy taken before upgrading [checked] | **Yes.** Tested with published archives and real state, from the last two minors |
| **Support policy for saved state** | None found [checked, by search] | **Yes.** Half a page: which versions' state is read, for how long, and what a format change does to a running loop |
| **Security review** | Threat models for single features; a review planned only for the hosted service. None for the local product as a whole [checked, by search] | **Yes.** An independent lane reviews the local boundary: the router's credential read, Studio's loopback page, service install, lane permission profiles, request folders. Findings fixed or accepted in writing |
| **Uninstall** | Six steps in [install](../install.md) [checked]. No record of a verified run [inferred] | **Yes.** One verified run. A command that lists what would be left is optional |
| **Telemetry stance** | A non-goal in the roadmap. SECURITY.md lists a connectivity check that is on by default, and no update check [checked] | **Yes.** One sentence in the promise, plus the full list of outbound connections |
| **Provider tool versions** | Versions appear in evidence rows | **Yes.** Which versions of each agent a release was verified with, and the canary |
| **The old names** | `keepgoing` commands, files and variables still work | **Yes, as a decision.** Keep or retire the aliases, written into the freeze |
| **Release runbook** | Release verification pages per release | **Yes.** Includes how to withdraw a bad release |
| **Known limits page** | Spread across many pages | Should have |
| **Docs site** | No plan in the repository [checked, by search] | No. After 1.0. The short "start here" path is the must-have |
| **Accessibility and localisation of Studio** | Not reviewed here | No |

## 8. Sessionpipe, ACP and Looptender inside a machine

The owner asked on 2026-12-30 for three things as standing priorities: as much Sessionpipe compatibility as possible, ACP compatibility alongside it, and Looptender able to run inside a smolvm machine perfectly. Their reason is independence from BB and from any one harness, and a contained machine where agents can run unattended with full permissions.

The existing limits stay as they are. No sign-in or key goes into a machine without the owner. A person creates, starts and stops every machine; Looptender never does. The Sessionpipe send boundary stays as documented.

### Sessionpipe

**Today** [checked, [Sessionpipe](../sessionpipe.md)]:

- **In:** `adapter: sessionpipe` reads tier-0 events. A loop is observed and, by default, never woken.
- **Out:** reports to a receiver, as a best-effort subset of protocol version 1 with bearer authentication.
- **Wake:** opt-in, through `sessionpipe ask`.
- **Back:** nothing is exposed. It is held.

**Unproven or missing:**

- No wake had been delivered to a real session when this was written; [three were on 2027-01-01](../sessionpipe.md#a-wake-in-an-open-chat). Observation was checked live once, on 2026-11-24.
- No installed receiver, phone or upstream conformance check has been tried for reporting.
- At tier 0, every error is `unknown`: no limit, no reset time. So fallbacks, routes and switch-back are refused for this adapter.
- A headless session cannot be woken at all; it reads as gone.
- The conformance fixture skips eleven cases.

**What "as much as possible" would take:** one live wake; one live receiver check; error classes and usage from tier 1, which depends on upstream; signed batches; a rerun of the upstream review, last done on 2026-11-27. Defects found on the way go upstream, each post with the owner's word.

**Where it sits:** the two live checks in v0.8.0; anything that depends on upstream stays preview and is promised by no release.

### ACP

**Today** [checked, [availability](../availability.md), [ACP adoption](acp-adoption-and-conformance.md)]:

- **Antigravity** runs on an ACP adapter with live macOS checks of the handshake, two turns with a resume, usage reads and permission holds.
- **Grok Build** has an experimental ACP transport that has never run against the real tool.
- **Any ACP agent** can be supervised with `adapter: acp` from v0.6.0, set up from a pinned command or a local registry file. Nothing is downloaded or installed.
- ACP's quota error is read as a usage limit with its reset time, and its sign-in error as a hold. Every other ACP failure is `unknown`.
- **Lanes:** ACP routes are refused for Looptender lanes. The [host-neutral lane contract](lanes-every-provider.md) lists seven things a lane needs from any tool: a start, a permission profile, a turn end, a session ID, a limit signal, a handoff file and a stop.
- **Conformance:** decided on 2026-12-19: contribute an unattended-supervision profile to the upstream test kit, eight checks, under Apache-2.0. No code for it is in this repository yet [checked, by search].

**Unproven or missing:**

- No real agent has run through `adapter: acp`.
- No ACP lane exists.
- The conformance profile is not written.
- The upstream permission proposal (agent-client-protocol #3003) is open and unmerged as of 2026-12-30 [checked on GitHub]. **Nothing here depends on it landing.** Until something like it exists, an unattended ACP session meets a permission request the way it does today: the request is cancelled or held for a person, or the person sets the agent's own mode before the run.

**What it would take:**

1. One real ACP agent through the journeys, live. The owner starts that turn.
2. The eight-check profile, with a stand-in agent and a place in the canary. Agents can build this alone; publishing upstream needs the owner's word per post.
3. ACP routes for lanes against the seven-part contract, using only what ACP version 1 carries.
4. A typed class for refusals and restrictions, which is an open upstream proposal. Until then they stay `unknown` and hold.

**Where it sits:** items 1 and 2 in v0.8.0. Item 3 after 1.0 unless the contained journey needs it; it does not. Item 4 follows upstream.

### Looptender inside a machine

There are two shapes, and they are easy to confuse.

| | Looptender on the computer, agent in the machine | Looptender inside the machine |
| --- | --- | --- |
| How | The process adapter and four scripts, per [smolvm](../smolvm.md) | An ordinary Linux install, as a user service |
| Seen live | One overnight run on 2026-12-24: a real agent on a subscription, 16 tasks, about 7.5 hours, no hold, and the token was not found in the machine [checked] | One check: a systemd user service survived a restart of the guest, with a stand-in agent [checked] |
| Known limit | A usage limit reads as `unknown`, because the script does not classify it | None specific; it is the ordinary Linux path |

**Not tested** [checked]: a usage limit under supervision; a user other than root; an installed service with the published scripts; network loss, kill or stop with a real agent; a sleeping computer; more than one machine; any agent but Claude Code; Linux and Windows computers. Nothing restarts a machine after the computer restarts. The published Linux arm64 program has never been executed.

**What "perfectly" would take**, for the second shape:

1. Install from the published Linux arm64 archive inside a machine.
2. A sign-in or key placed there by the owner.
3. Journeys 2 to 6 with a real headless agent: turns, a limit that is classified, pause and stop, a restart of the guest, a network cut, an upgrade and the way back.
4. The same with Codex.
5. A documented way for a person to bring the machine back after the computer restarts.
6. A documented way to reach Studio in the machine from the computer.
7. A user other than root.

**Where it sits:** v0.8.0, as its theme.

### Should the combined journey define 1.0?

The journey asked about is: Looptender plus agents running unattended inside a machine, reached over Sessionpipe, with no BB.

**Recommendation: yes for the machine and for no BB; split the Sessionpipe part.**

- **Inside a machine, no BB: yes, as journey 8.** It is ordinary Linux, so it needs no machine-specific code. It turns Linux evidence from none to live. It proves the product without BB. It gives a place where an agent can hold the full permissions a person set, without touching the person's own device.
- **"Reached over Sessionpipe": read-only at 1.0.** Inside the machine the agent is headless, and Sessionpipe cannot wake a headless session or read its limits [inferred from the documented tiers]. So supervision in that journey goes through the headless or ACP adapters, and Sessionpipe is the window out: reports to a receiver the person runs. That part becomes supported only if a live receiver check passes by the freeze; otherwise it ships as preview. Stop, pause and resume stay with the command line and Studio.
- **Answering or steering over Sessionpipe is not in 1.0** unless the owner lifts that hold by name.

## 9. Questions for the owner

| # | Question | Recommendation | What it costs |
| --- | --- | --- | --- |
| 1 | Define 1.0 as the journeys in section 1, live on macOS arm64 and Linux, for headless Claude Code and Codex, everything else preview? | Yes | Gives up "every agent on five platforms". Windows, Grok Build and Antigravity are preview at 1.0 |
| 2 | Make "Looptender and a headless agent unattended inside a Linux machine, with no BB" a defining journey, with Sessionpipe as its read-only window? | Yes, split as in section 8 | A sign-in inside a machine by the owner; about three sittings; Linux arm64 moves ahead of Linux x86_64 |
| 3 | Linux x86_64 at 1.0: supported after one live walkthrough on a real device, or labelled "tested in CI only"? | Decide at the freeze; default to the honest label | A walkthrough needs a device: small money or a borrowed one, and an hour |
| 4 | Four releases with the themes in section 5, adding v0.9.0 as the freeze? | Yes | 1.0 comes one release later than the current table says |
| 5 | Start no new feature track until v0.8.0 exits, and stop the items listed in section 4? | Yes | Fleet, teams, the relay, Unleashed, further agents and Cortex growth all wait |
| 6 | Move the computer-use trial from v0.7.0 to after v0.8.0, and keep the Windows work as accepted? | Yes | Delays a trial accepted on 2026-12-27; saves its sittings and its capped spend for now |
| 7 | Drop Grok Build and Antigravity parity as goals, and let "ACP supported" mean one named real agent passes the journeys live? | Yes. Name the agent when the live turn is authorised | One live ACP turn the owner starts. Whether a subscription works through an ACP adapter is unverified |
| 8 | Sessionpipe at 1.0: observation, reporting with one live receiver check, and the opt-in wake proven once; back stays held? | Yes | One sitting with a real receiver. Upstream posts each need the owner's word |
| 9 | After these answers, restructure the roadmap in one reviewed docs change? | Yes. An agent writes it | About 20 minutes to read. The 30 overtaken boxes close with references; history moves to release pages |
| 10 | Ship 1.0 without Apple notarization, and say so? | Yes | Presence-gated features are outside the promise. A Mac user sees an unsigned program |
| 11 | Before the freeze: an independent lane reviews the local security boundary; and is a lawyer's reading of the contributor terms and the provider terms page wanted? | Yes to the lane. The lawyer is the owner's call | The lane costs usage only. A lawyer costs money |
| 12 | Agree to one live sitting per release, from a checklist an agent prepares? | Yes | Two to three hours per release, plus waiting for resets |

## 10. What was checked, and what was not

**Read in full or in the sections named:** the roadmap; the working plan, sections 6 and 7; the v0.6.0 plan and release notes; release verification for v0.6.0; availability; evidence; the glossary; AGENTS.md; the Sessionpipe and smolvm pages; the ACP adoption design; the lane contract in "lanes on every provider"; the uninstall steps; SECURITY.md, LICENSING.md and CONTRIBUTING.md at the lines cited. Sixteen design pages were summarised by a second reader, and I confirmed the facts I cite from them where marked.

**Counted by script:** the 492 boxes and their states; the 50 evidence rows by tier; commits and merged pull requests since the tag; the duration and label of 38 merge-queue runs.

**Checked on GitHub on 2026-12-30:** releases; open and merged pull requests; the Homebrew tap change; one merge-queue run job by job; the state of agent-client-protocol #3003.

**Not done:**

- Nothing was run live, and no test was run. This change is one page and one changelog line.
- The split of open boxes beyond the raw count is by keyword. A hand count could move each figure by a few.
- The time estimates and the two-to-three-month span are estimates.
- Only one of the 20 merge-queue runs labelled failed was opened.
- I did not read every design page myself, nor every line of the detailed feature docs.
- I did not verify that an ACP adapter for Claude Code or Codex works with a subscription.
- I did not apply the [capability and documentation review](../testing.md#capability-and-documentation-review) to any feature. This page closes no acceptance box.
