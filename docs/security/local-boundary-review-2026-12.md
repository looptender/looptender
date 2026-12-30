# Local boundary review, December 2026

An independent lane reviewed how Looptender keeps its local parts closed to
sandboxed agents, other users of the same computer, crafted files and web
pages. This is the [release gate](../roadmap.md#release-gates) for v0.9.0.

**Result: the gate stays open.** Five findings were reported privately and are
withheld until a release carries the fixes. One low finding, a wrong statement
in a design page, is described below.

The withheld findings are not limited to the parts this page leaves out, so do
not read the list of sound checks as clearing an area.

## Scope

The review read `main` at `65a8292ff` on 2026-12-30.

| Area | Promise reviewed | Main source |
| --- | --- | --- |
| The router's credential read | Reads an access token read-only, keeps it in memory, and attaches it only to allowed provider paths ([router boundary](../design/router.md#the-boundary-with-its-evidence)) | `internal/router` |
| Studio's loopback page | Another web page or another user gets nothing without a session ([panel](../dock.md)) | `cmd/looptender/panel_server.go`, `dock.go`, `panel_peer.go` |
| Service install | Manages only the definitions it recorded, bound to one state directory ([services](../services.md)) | `cmd/looptender/service*.go`, `router_service.go` |
| Lane permission profiles | A lane gets only the folders and network access shown when lanes were enabled ([native lanes](../native-lanes.md)) | `internal/nativelane` |
| Request folders | A request is bounded, checked again and started at most once ([request rules](../native-lanes.md#a-codex-coordinator-requests-the-supervisor-starts)) | `internal/nativelane/request*.go` |

## Method

- Compared each promise in `AGENTS.md`, `SECURITY.md` and the pages above with
  the code.
- Considered four attackers: an agent's session (sandboxed or not), another
  user of the computer, a crafted file, and a web page in the person's browser.
- Reproduced findings with temporary Go tests, fictional repositories, stand-in
  listeners and `codex sandbox`. No provider was called, no real login was read,
  and no service, menu or Studio was started.
- Ran the existing tests named below on macOS 26.4 (arm64) with Go 1.27.5.

## Findings

### Withheld

Five findings were reported privately to the project and are withheld until a
release carries the fixes. This page will describe them after that.

### Low: the router design says its certificate key is saved to disk

- **Where:** [`docs/design/router.md`](../design/router.md), lines 796 and 798.
- **Difference:** the page says the front's private key is kept in the state
  directory and deleted by `router off`. The code never writes the key.
  `internal/router/loopcert/loopcert.go:19-43` makes it in memory, and
  `cmd/looptender/router_processes_unix.go:130-140` writes only the
  certificate. `SECURITY.md:53` describes this correctly.
- **Effect:** none on security, since the code is stricter than the page. A
  reader could look for a key file that does not exist.
- **How to check:** read those two source ranges. No test was written.
- **Proposed fix:** correct the two lines in the design page.

## Checked and found sound

Each row covers only the behavior it names.

| Checked | Evidence |
| --- | --- |
| The front refuses foreign hosts and origins, credential and billing paths, and requests with conflicting lengths | `TestGuards`, `TestPathsAreJudgedPlain`, `TestConflictingLengthsAreRefused` |
| Another subscription's login is used only for a known client on a message path | `TestOnlyAKnownClientOnAMessagePathIsRouted`, `TestCodexProfile` |
| The login reader checks a login file's owner, mode, links and size, and holds after a failed read | `TestClaudeFileStore`, `TestCodexFileStore`, `TestFailedReadsAreHeld` |
| The router's private channel refuses a peer with another user ID | `TestPeerOfAnotherUserIsRefused` (simulated peer) |
| Studio refuses requests without a session, from another origin or for another host | `TestPanelKeepsEveryNetworkCheck`, `TestPanelChangeRequestsPassEveryCheck` |
| A Studio opening code works once and expires | `TestPanelOpeningAddressWorksOnceAndBecomesASessionCookie`, `TestPanelOpeningAddressExpiresAndIsBounded` |
| Studio treats a connecting process it cannot identify as an agent | `TestPanelPeerUnknownIsAgent`, `TestPeerChainAgent` |
| Service commands refuse a definition they did not record or that was changed | `TestServiceRefusesUnmanagedAndChangedArtifacts` |
| Paths are escaped in a launchd definition, and a service refuses a changed state directory | `TestLaunchdDefinitionEscapingAndPlistValidation`, `TestServiceDaemonRefusesStateDirectoryChange` |
| A Codex lane profile names only that lane's own folders and refuses unsafe state folders | `TestCodexLaneProfileGivesOnlyTheLanesOwnFolders`, `TestCodexLaneProfileRefusesUnsafeStateFolders` |
| Lane requests are bounded, refused when ambiguous, and started at most once | `TestRequestsAreBoundedAndNeverJam`, `TestAmbiguousLaneRequestsNeverStart`, `TestStartRequestedStartsEachRequestAtMostOnce` |
| A sandboxed Codex session cannot remove, move or replace its request folder with a link | Tried under `codex sandbox` (Codex 0.177.4, `workspace-write`, macOS): both `rmdir` and `mv` were refused |

## Limits the docs already state

These are known and documented, so they are not counted as findings.

- A program running as the person can read Studio's private directory and redeem
  a person's opening before the browser does ([panel](../dock.md)).
- The checks for a BB thread or supervised session are cooperative. A process
  that detaches from its parents leaves the chain they inspect.
- Any program running as the person can use the lane signing key
  ([signing a record](../native-lanes.md#signing-a-record)).

## Not checked

- A second operating-system account. Statements about other users come from
  reading the code and from simulated peers.
- Linux and Windows. All runs were on macOS.
- Live services, a real provider session through the router, and a real agent
  turn in a lane.
- Browsers. Studio's protections were tested with HTTP requests, not with a
  hostile page in Safari, Chrome or Firefox.
- [Remote Studio](../studio-remote.md), the Telegram poller and the BB plugin,
  which are outside this gate.

## Before the gate closes

1. Fix each finding, or have the owner accept it in writing.
2. Run each private reproduction again on the fixed commit.
3. Describe the withheld findings here once a release carries the fixes.
