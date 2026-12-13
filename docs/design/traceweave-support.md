# Lane records and Traceweave signing (design, needs decision)

Status: decided by the owner on 2026-12-13 ("Agtreee with all", to the eight
questions in §8 with their recommendations and the AGENTS.md sentence in §4),
and "so this is kinda a test more than anything". No code; nothing here is
built. The work is a trial: each slice is small, opt-in and claims no more
than it was checked to do.

The owner, 2026-12-13: "we should have first class traceweave support as well
(see traceweave) for signing code". Then: "lanes should record this might be a
roadmap kinda thing because im not sure how mmuch traceweave dan sign but
looptender it coudl sign i think. read about traceweave or chat wi th the
coordinator to see what we should do", and "and whether its ci/cd or acp or
something".

This design reads that as: **each lane leaves a record of what it produced, and
Looptender attests that record**, with Traceweave as the open format and free
offline verifier where it fits. Looptender attests its own supervision record:
what it started and what it observed from structured sources. It does not sign
code or commits, does not sign as the person, and does not vouch for what the
code does or who wrote it.

## 1. Traceweave, in its own words

- "An open, non-commercial specification for recognising your own work when it
  turns up somewhere else, and for producing evidence of the match that anyone
  can re-run and check." (spec README)
- Two tracks: candidate similarity (fingerprints, catalogues, reports), and
  cryptographic registration: "these exact bytes existed, and my key signed a
  statement naming them, no later than time T" (registration record §1).
- A registration is an in-toto statement in a DSSE envelope, signed with
  Ed25519, with optional RFC 3161 and OpenTimestamps time evidence, verified
  offline under the verifier's own trust policy.
- "A registration does **not** show authorship, originality, ownership or
  permission." "First to register is not first to create."
- CI signing: "keyless signing via GitHub OIDC". Each run gets a short-lived
  identity from GitHub, no secret is stored, and the record names the
  repository and workflow (CI signing design, owner-approved 2026-12-07).

**Maturity, as of 2026-12-13, read from its own repositories:**

| Piece | State |
| --- | --- |
| Specification | Experimental draft `0.1.0-draft.1`, public, Apache-2.0 / CC BY 4.0. Registration format `traceweave-registration-draft-5`, "normative for conformance of this draft version". No released spec version. |
| Registration (sign, verify, render) | Implemented in Go and Rust (`register`, `verify-registration`) in an implementation repository that is "experimental", "local only: no remote, no releases". The Go module path is a placeholder. The Rust `register` takes the private key on the command line (`--key-hex`), which the CI design itself says must change before a runner uses it. |
| Time evidence | Specified and checked against real-format vectors. Clients for RFC 3161 and OpenTimestamps exist only on unmerged branches. Contacting any time service needs the Traceweave owner's approval (REG.3). |
| CI signing | Design approved 2026-12-07 (CI.0: keyless via GitHub OIDC, Sigstore off, nothing hosted); the specification repository named as the trial repository on 2026-12-12. Live there only: a copied standard-library signer (`tools/ci-sign/`) signs each push to `main`, records kept 90 days as run artifacts, checked by `tools/verify_repo_signature.py`. Four pushes signed, two independently verified, by the Traceweave coordinator's count on 2026-12-13. No release signed yet; the first is held for the Traceweave owner. CI.2–CI.5 and CI.7 open. No reusable action is published. |
| Release signing | A verify-only local pilot ("It does not sign, generate/load keys, publish, enable CI"). |
| Holds on the Traceweave side | A hosted service, a production signing key and further live OpenTimestamps stamps stay with the Traceweave owner. There is no registry or resolver: a `tw1-` reference carries no content or identity. |
| What a third party can depend on today | The public specification repository at a pinned commit (271ba98 on `roadmap-v2` at the time of writing): its schemas, test vectors, `test-vectors/registration/check_registration.py`, `tools/verify_repo_signature.py` and `tools/ci-sign/`, all standard-library Python. Nothing with a release, a version promise or a stable command line; no release date is set for the implementation. |

Traceweave's own rule, recorded in its memory as the coordinator's reading of
the owner's 2026-11-24 decision: keep the spec, local tool, record formats and
verification free and open, and never design anything where a paid service is
required to verify a record. This design keeps that.

## 2. What "first-class support for signing code" could mean

| | Meaning | Looptender does | The agent or person does | Stays out |
| --- | --- | --- | --- | --- |
| **A** | **Lane record, attested by Looptender** (the owner's direction) | Writes a record when a lane settles, from its own structured records; later signs it with a device key; shows the result in Studio | The person creates the key, chooses to publish a record | Signing commits; any claim about the code's content or author |
| B | Lane's own Traceweave registration | Carries and shows a verification result the lane produced | The lane runs Traceweave `register` with a key the person gave it | Looptender holding or passing that key |
| C | Studio verifies Traceweave records | Runs a pinned verifier as an external command and shows its structured result | The person supplies the policy and records | Treating "verified" as a judgement of the work |
| D | Looptender's own releases signed | Nothing at runtime; the release workflow calls Traceweave's CI action | The owner approves the workflow and the first signed release | Any change to the supervisor |
| E | Provenance of a commit (which loop, lane and route made it) | Same record as A, keyed by branch head | Optional trailer in a tag message, written by a person | Looptender writing a trailer or a note into the repository |
| F | Commit manifests on every push of a lane branch | Nothing | The repository's own CI, with Traceweave's action | Looptender in the CI path |

A and E are one feature: the record names the branch head, so it answers
"which loop, lane and route produced this commit" without writing to the
repository. B is what a lane can already do by hand once Traceweave releases a
CLI. C follows from A. D and F belong to Traceweave's CI track and need nothing
from Looptender's supervisor.

**Recommendation:** A (with E inside it), then C, then D when Traceweave ships
release mode. B and F are left to the repository owner.

## 3. The lane record

One JSON document per settled Looptender lane, written by Looptender from its
own records only: the lanes record, the runner's structured turn result, Git
metadata it already reads, and the lane's handoff document.

| Field | Source | Published form |
| --- | --- | --- |
| `recordVersion` | fixed, `looptender-lane-record-draft-1` | as is |
| `repository` | the lane's remote URL, read from Git | as is, only when the remote is on the person's allow-list; otherwise a SHA-256 |
| `base` | the `--base` commit at spawn | commit id |
| `head` | the branch head when the lane settled | commit id and branch name |
| `pullRequest` | the number, if a structured source gives one | number |
| `loop`, `lane` | loop and lane ids | ids only, never a display name the person typed |
| `route` | provider and model of the route used | provider and model; the account label never appears |
| `startedAt`, `settledAt` | the lanes record | RFC 3339, recorded by Looptender, claimed not proved |
| `outcome` | settled state and class (`settled` with outcome, `no_handoff`, `error` with class) | as is |
| `handoffSha256`, `reportSha256` | SHA-256 of the exact bytes of the lane's handoff document and `report.md` | digests only |
| `treeManifestSha256` | optional: SHA-256 of Traceweave's `traceweave-git-tree-manifest-v1` bytes at `head` | digest only |
| `looptender` | build version and commit of the Looptender that wrote it | as is |

**Never in a record that can be published:** account names or labels, login
fingerprints, private paths (state directory, worktree path, config path),
prompt or brief text, transcript or report text, hostnames, the person's name or
e-mail. A worktree path or brief is shown in Studio locally and never enters
the record. The record holds digests of the handoff and report so a person who
keeps those files can prove they are the ones the record names, without
publishing them.

**What the unsigned record says:** this Looptender, on this device, recorded
that it started this lane on this route from this base, and when the lane
settled, observed this head, this outcome and these file digests. The handoff
and report are the lane's own writing; the record shows only that Looptender
saw those bytes, not that what they say is true.

**What a verifier learns from a signed record,** in Traceweave's terms: only
that a key signed a statement naming the record's bytes (registration §1, §11).
Studio shows a verification only with Traceweave's §11 allow-list lines, for
example:

> Registration of looptender-lane-record (SHA-256 3f9a1c07…be21).
> Signature by key 5d1e0a9c47b2f3e18a6d0c95b7e4f201: valid; signer trusted under your policy.
> No proved time for key 5d1e0a9c47b2f3e18a6d0c95b7e4f201.
> It does not show who created the content, that it is original, that the registrant was first to create it, who owns it, or that its use is permitted.
> First to register is not first to create.
> Comparing the times of two registrations does not show which was made first.

and, because an agent's work is involved, the §19.5 sentence: "A registration
made by or through an agent shows which key signed it and, for a hosted
witness, which authenticated caller presented the digest; it does not show
whether a person or an agent created the content, or on whose behalf." With no
time evidence, the record's `startedAt` and `settledAt` are shown only as
"Creation time claimed by the registrant, not proved".

**What it does not show:** that the code is correct, safe, original or written
by the agent; that the lane did the work; that the branch was pushed or merged;
that the person approved anything; who wrote which line. A lane can commit
anything, including code it copied; the record names bytes, not their origin.

## 4. The key, if Looptender signs

| Question | Proposal |
| --- | --- |
| What it is | One Ed25519 key per device for lane records. It signs lane records and nothing else. Traceweave calls this identity option I0: "Whoever holds this key signed it." Traceweave has no "tool key acting for a person" option and says such delegation cannot be evidenced (§19.5), so the key names no person. One key links every record it signs once any are disclosed; a key per loop (Traceweave's I0′) avoids that at the cost of more keys to keep (question 4). |
| Who signs | The Looptender check that settles the lane, never the lane: the lane runs as the agent and has no access to the key. Otherwise the signature would only prove the agent said it. |
| Who creates it | Only a person, by an explicit step in Studio or an ordinary terminal (`looptender records key create`), refused in a supervised session, a BB thread or an agent session, with the same cooperative check `lanes enable` uses. Looptender never creates one on its own and never imports, copies or derives one from another store (an SSH key, a Git signing key, a provider login). |
| Where it lives | macOS: the login Keychain, as a non-exportable item where the platform allows; otherwise a mode-0600 file in Looptender's own state directory, outside every repository. Never on a command line, in an environment variable, a log or a report. Linux and Windows: the file form until a platform store is designed. |
| How it is shown | By the first 32 hex digits of the SHA-256 of the public key, as Traceweave §11 requires, with the device name. The public key can be exported for a verifier's policy. |
| Rotation and retirement | A person runs rotate or retire. Traceweave's key events (§8) are specification text with no released implementation another signer can use, so for now the change is a dated local note and verifiers update their policy by hand. Key events come later, if Traceweave releases them. |
| Compromise | A person marks it compromised; Looptender stops signing at once and shows every record signed by it as "signed by a key reported compromised". |
| Which records get signed | Only lane records of loops where a person turned signing on. Off by default. |
| What a verifier learns | That whoever holds that key signed a statement naming the record's bytes. With a policy that trusts the key, that this device's Looptender wrote the record. Nothing about who wrote the code. |
| What it never does | Sign a commit, a tag, a pull request or a release; sign as the person; sign anything an agent hands it. |

A signature made with a person's own key (their Git or SSH key) stays a
person's step; Looptender never asks for one or uses one.

### Fit with AGENTS.md

| Rule | Fit |
| --- | --- |
| "It never edits, commits to, or merges repositories" | Fits. The record lives in Looptender's state directory. Publishing it in a repository is the person's commit, never Looptender's. Building a tree manifest reads Git objects only. |
| "never reads transcript text to make a decision" | Fits. Every field comes from structured records. The handoff and report are hashed as bytes, not read. |
| "never extends its own reach … never creates accounts, signs in by itself, copies credentials" | **Tension, resolved by the sentence below.** A key Looptender holds is a new credential, even if it is its own and created only by a person. It is not a provider credential and opens no account, but the rule does not yet say a tool key may exist. |
| Paid service not needed to verify (Traceweave) | Fits, if time evidence stays optional and verification runs offline with a public verifier. |

The sentence added to AGENTS.md, approved by the owner on 2026-12-13 (question 3):

> Looptender may hold one signing key per device for its own lane records, created only by a person's explicit step that agents, BB threads and supervised sessions are refused; it signs only records of what Looptender itself started and observed, never a commit, tag, release or anything an agent supplies; it never copies, imports or derives that key from another credential, never sends it anywhere, and publishes a record only when a person does.

## 5. Where recording and signing happen

| | Who holds the key | What a verifier can trust | Offline | Depends on |
| --- | --- | --- | --- | --- |
| **1. On the device, by Looptender when a lane settles** | A per-device key a person created (I0) | The device key signed this record; trust is the verifier's choice of that key | Fully: record, sign and verify with no network | Nothing for an unsigned record. For a Traceweave-format signature: a pinned draft-5 and either Traceweave's verifier or Looptender's own draft-5 signer, checked against Traceweave's vectors |
| **2. In CI/CD** (a workflow step on the pull request head or on push) | Nobody: GitHub OIDC gives a short-lived identity, and Traceweave binds a fresh key to it | GitHub issued a token naming this signature to a job of repository R running workflow W at commit S. Names the commit, not the lane | Verification offline against a JWKS snapshot the verifier fetched; signing needs GitHub | Traceweave's public action (not published), CI.4 completing, and Traceweave refusing `pull_request` events by design, so CI signs pushes and releases, not PR heads |
| **3. Over ACP** | Whoever signs before sending; ACP itself signs nothing | Only what the record's own signature says. A record in an agent's `_meta` is the agent's claim | Verification yes, from the record itself; ACP peers may drop `_meta` they do not understand | No Looptender lane runs over ACP yet (`lanes spawn` refuses ACP routes); a Looptender-named extension method; no ACP provenance proposal exists |
| **4. Mix: Looptender records locally, CI verifies or co-signs** | Device key for the lane record; OIDC for the commit manifest | Two independent statements about the same `head`: the device says which lane produced it, GitHub says which workflow saw it | Each verifies offline on its own | Both of the above |

**What exists in Traceweave for (2):** the approved CI signing design; a live
standard-library signer in the specification repository signing its own pushes
to `main`; a public verifier script; a JWKS archive; test vectors for the
binding. Not yet: the reusable action, release mode in use, PR-head signing
(refused by design: "Verifiers refuse `pull_request*` events and `refs/pull/*`
refs whatever the policy says"), or any repository other than the specification
repository.

**What exists for (3),** from the ACP coordinator (checked against the ACP
repository's `main`, 2026-12-13) and the Looptender ACP lane (checked against
Looptender `main` at 7530f70e):

- ACP's `_meta` is the sanctioned place for implementation data on the types
  that define it (`PromptRequest`, `PromptResponse`, `session/update`
  notifications, the capability objects); custom fields at the root of a spec
  type are not allowed. Keys use a reverse-DNS prefix, for example
  `com.example/lane-record`.
- Method names starting with `_` are reserved for extensions, for example
  `_com.example/lane-record`. An unknown custom request gets `-32601`, and an
  extension is advertised in the `_meta` of the capability object at
  `initialize`, so the caller checks before calling.
- There is no ACP proposal on provenance or attestation of an agent's output.
- Looptender is the ACP client. It reads only `stopReason` from a prompt
  result, sends no `_meta` and no extension method anywhere, and keeps no text
  per turn. No Looptender lane runs over ACP today.
- So a record placed in the agent's `PromptResponse._meta` would be the
  agent's own declaration, not Looptender's. A `_meta` Looptender puts on a
  request only informs the agent. A Looptender lane record needs no ACP
  extension at all: it is built after the turn from Looptender's own records.
  If another ACP client ever needs to fetch one, the clean shape is a custom
  request advertised as a capability, never a piggyback on `session/prompt`;
  proxies are not required to keep unknown `_meta`, so a receiver verifies the
  record's own signature offline rather than trusting its arrival.

ACP is transport, not trust: the signature comes from (1) or (2).

**Recommendation: (1) first, then (4).** Looptender writes and later signs the
lane record on the device, because only Looptender saw which loop, lane and
route ran, and it works offline today with no unreleased dependency for the
unsigned slice. When Traceweave's action ships, a repository may add CI commit
signing on its own; Studio then shows both results side by side for the same
head. ACP is not needed for the record; an ACP extension to fetch one is a
later, optional slice once lanes run over ACP, and any standard provenance
field goes to the ACP coordinator as a rule 12 note first.

## 6. What waits for Traceweave, and what can be built now

| Item | Can be built now against a pinned draft | Waits for Traceweave |
| --- | --- | --- |
| Unsigned lane record | Yes; Looptender's own format | — |
| Signing in draft-5 format | Yes, against a pinned spec commit and its vectors, with a stand-in key and Traceweave's public standard-library checker as the test oracle; marked draft | A released record version before calling it stable |
| A `contentKind` for an operations record | Use `other` today; the Traceweave coordinator confirms a lane record as a subject, with the tree manifest as a second subject, is within draft-5 | A dedicated kind, which the Traceweave coordinator would not add before draft-5 settles (R1) |
| Key events for rotation | — | Confirmation that a non-Traceweave signer may emit them (R3) |
| Time evidence | — | REG.3 and the Traceweave owner's approval of time services; off by default here |
| Studio verification through Traceweave's CLI | Against a stand-in verifier | A released, pinned CLI with a stable result shape (R2) |
| Looptender's own release signing | — | Traceweave's public action and release mode (CI.4 releases, CI.5 audit) |

### Requests to Traceweave

Its coordinator records each for the Traceweave owner, who accepts or refuses
it; none is needed for slices 1 to 3. On 2026-12-13 it said what it plans,
none of it merged or decided: R1 as a non-normative clarification (a tool
operations record as `contentKind: other`, a second subject allowed); R4 as
`register --key-file PATH` (mode 0600, no symlink) and `--key-stdin`; R2 as a
versioned JSON verification result; R5 as keyless CI signing offered as a
reusable workflow (`workflow_call`) pinned by commit SHA. A released CLI stays
blocked on the Traceweave owner.

**Pin for slice 2:** specification commit 271ba98 (`roadmap-v2`, equal to
`main` at the time), `spec/registration-record.md` draft-5, fixtures in
`test-vectors/registration/`, checked with `python3 -I -B tools/validate.py`.
A better pin (an exact version string, a single-bundle check command and a
hashed vector index) is planned in Traceweave's consumer-kit work; slice 2
moves to it when it merges and does not wait for it. As built, slice 2 is
pinned to specification commit `8e6c4f70576ff1cc9fa904ffd1ca899d5ac91b6e`
and checked one bundle at a time with
`python3 -I -B tools/check_registration_bundle.py`; on the Traceweave
coordinator's advice it leaves out `claims` (§4.6) and does not claim the
in-toto adapter profile, which requires `claims.createdAt` (RD23).

- **R1.** Confirm in the specification that a supervision record may be a
  draft-5 subject (`contentKind: other`, subject name `looptender-lane-record`),
  answered informally yes by the Traceweave coordinator; a dedicated kind only
  after draft-5 settles. Note: the in-toto adapter checker restricts
  `contentKind` to `text`, `source-code`, `image` and `other`, while the
  Traceweave coordinator described it as a free string; `other` passes both.
- **R2.** A released verifier command line with a stable, documented JSON
  result, that a tool can pin by version and digest.
- **R3.** Whether key events (§8) may be used by a signer outside Traceweave's
  own tools, and whether a tool key acting for a person is I0 or needs its own
  identity option.
- **R4.** A stdin or file-descriptor key input for `register`, already listed
  as a prerequisite in the CI design §5.
- **R5.** Release mode of the CI action usable by another repository, for
  Looptender's own releases.

## 7. Slices, smallest first

1. **Unsigned lane record.** Written at settle, kept in the lane's folder,
   shown in `lanes show` and Studio, with a published-form export that drops
   everything in the "never" list. No key, no Traceweave dependency.
2. **Device key and signature.** The person-only key step, signing only for
   loops where a person turned it on, in the pinned draft-5 format, checked
   against Traceweave's public vectors. Needs the AGENTS.md sentence.
3. **Studio verification.** Verify a record and show the result as structured
   fields with Traceweave's §11 wording, through a pinned external verifier or
   Looptender's own checked one. Never a decision input.
4. **Looptender's own release signing,** when Traceweave's release mode is
   usable by another repository: a change to `.github/workflows/release.yml`
   only, approved by the owner, with records as release assets.
5. Later, if the ACP answers support it: the record's digest in a namespaced
   `_meta` object.

## 8. Owner decisions, 2026-12-13

All eight recommendations were accepted ("Agtreee with all"), as a trial ("so
this is kinda a test more than anything"):

1. Meaning: a lane record attested by Looptender, then a Studio check, then
   Looptender's own release signing.
2. Where: on the device first.
3. The AGENTS.md sentence in §4: approved and added to AGENTS.md.
4. Key: the macOS login Keychain, one key per device.
5. Repository address in a published record: hashed unless the person
   allow-lists the repository.
6. Format: Traceweave draft-5, marked draft.
7. Time evidence: no outside timestamp services yet.
8. Roadmap: the row is added.

## 9. Questions as they were put to the owner

1. **Which meaning.** Recommendation: A, a lane record attested by Looptender
   (with commit provenance inside it), then Studio verification, then signed
   Looptender releases. Answered in part by "lanes should record … looptender
   it coudl sign".
2. **Where it happens.** Recommendation: on the device first; CI verification
   or CI commit signing added by a repository later; ACP only as transport.
3. **The AGENTS.md sentence** in §4, allowing one person-created device key for
   Looptender's own records. Recommendation: yes, with that wording.
4. **Where the key lives, and how many.** Recommendation: the macOS login
   Keychain, a 0600 file in Looptender's state directory elsewhere until a
   platform store is designed; one key per device, with a key per loop
   (Traceweave's I0′) as the alternative if records signed under one key must
   not be linkable.
5. **Publishing.** Records stay local; a person exports one. Should the
   repository URL ever appear in a published record, or always as a digest?
   Recommendation: digest unless the person allow-lists the repository.
6. **Format.** Sign in Traceweave draft-5 now, marked draft, or keep
   Looptender's own signed format until Traceweave releases? Recommendation:
   draft-5 now, so verification stays Traceweave's free open verifier, with the
   record version marked draft.
7. **Time evidence.** Recommendation: none, until Traceweave's owner approves
   time services; the record's times stay "claimed by Looptender".
8. **Roadmap.** Add the roadmap entry under "Coordinating lanes" as planned,
   after v0.5.0. Recommendation: yes; slice 1 can start without slice 2's
   decision.

## Sources

- Traceweave specification, public repository, `roadmap-v2` at 271ba98:
  README, `spec/registration-record.md` (draft-5: §1, §4, §5, §7, §8, §11,
  §13, §14, §19), `research/drafts/ci-signing-design.md`, ROADMAP CI rows,
  `tools/ci-sign/`, `tools/verify_repo_signature.py`.
- Traceweave implementation repository README (experimental, local only, no
  releases) and its verify-only release-signing pilot.
- Answers on 2026-12-13 from the Traceweave coordinator (what signs today,
  pinning, fit, identity, time evidence, CI release mode, what it wants from
  Looptender), the ACP coordinator (`_meta`, extension methods, no provenance
  proposal) and the Looptender ACP lane (what Looptender reads and sends over
  ACP). The Traceweave coordinator's statements on direction are its reading,
  not Traceweave owner decisions; it wants from Looptender only a pinned
  external verifier shown verbatim with the §11 and §19.5 wording, and never a
  claim of authorship or correctness from a signature.
