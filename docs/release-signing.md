# Release signing records

From v0.6.0, each release published by [`release.yml`](../.github/workflows/release.yml) carries a Traceweave CI signing record next to its archives. Releases up to and including v0.5.0 have none. The record is made by Traceweave's reusable signing workflow, called at a pinned commit of [`connorburgess/traceweave-spec`](https://github.com/connorburgess/traceweave-spec) (`3e5140be11ef244bf7e3d04f81d6b4edcaef3e5d`). That workflow is a draft on Traceweave's side: its formats, inputs and reason codes are not frozen.

## What a record shows, and what it does not

A record shows that a one-time key signed a statement naming exact bytes (each release file, a release manifest and the tagged commit's git tree manifest), and that GitHub issued an OIDC token to this repository's release workflow run, naming that one signature. Verifying it needs Python 3.11 or later, git and a clone of the two repositories. No paid service, account or network call is needed to verify; it runs offline.

It does not show who wrote the code, that the code is correct or safe, that every step of the run was benign, or when anything was written. The time in the token is GitHub's clock alone. It is not Apple code signing or notarization; the archives are still neither.

The record's binding holds the expired GitHub token, which names the repository, workflow, tag, commit and run, and the GitHub account that pushed the tag.

## What the workflow does

A tag push runs three jobs:

1. **Build and check** (`contents: read`) builds the archives and `checksums.txt` and uploads them as the run artifact `release-files`.
2. **Sign** (`contents: read`, `id-token: write`) calls `traceweave-sign-reusable.yml` in release mode on `release-files`. It signs each file, waits until the token has expired, and uploads the record as the run artifact `traceweave-record`.
3. **Publish** (`contents: write`, no `id-token`) runs only when Sign succeeded. It waits until the token has expired, checks `checksums.txt` again, checks that the files are exactly those the signed release manifest names, with the same SHA-256 and size (`scripts/check-release-manifest.py`), and creates the GitHub release with the archives, `checksums.txt` and three record files: `<tag>.traceweave-bundle.json`, `<tag>.traceweave-ci-binding.json` and `<tag>.traceweave-release-manifest.txt`.

The workflow has no other permissions and uses no secrets.

**Who can start a release.** Anyone who can push tags to this repository can start the workflow, and a `v*` tag publishes a release. Today that is the owner only; there is no tag ruleset. A trial tag's Publish job also holds `contents: write`, though its only write step is skipped.

**An outside dependency.** Signing runs code from `connorburgess/traceweave-spec` at the pinned commit. If that repository stops being public, or the commit stops being fetchable, Sign fails and no release is published until the pin changes or a maintainer publishes by hand.

**Fail closed.** If signing fails for any reason, Publish does not run and no release is created. An unsigned release is never published by this workflow. A maintainer fixes the cause and re-runs the workflow, or deletes and re-pushes the tag, or decides to publish by hand and says so in the release notes.

## Trial tags

A tag named `release-signing-trial-*` runs the same three jobs without tests, without the native smoke checks and without creating a release. It shows that signing works on real CI before a release depends on it. The last one before v0.6.0 was `release-signing-trial-3`, and v0.6.0 is the first release with a record ([both runs](release-verification.md#release-signing-records-from-v060)). Trial records are run artifacts only, kept 90 days.

## Verifying a release

1. Download the release's archives, `checksums.txt` and the three record files.
2. Clone this repository and fetch `main`. Clone `connorburgess/traceweave-spec` separately and confirm the pinned commit is on its `main`:

   ```sh
   git clone https://github.com/connorburgess/traceweave-spec && cd traceweave-spec
   git merge-base --is-ancestor 3e5140be11ef244bf7e3d04f81d6b4edcaef3e5d origin/main && echo "on main"
   ```

3. Write a policy with one `ciIdentities` entry in the shape of Traceweave's [`spec-repo-policy.json`](https://github.com/connorburgess/traceweave-spec/blob/3e5140be11ef244bf7e3d04f81d6b4edcaef3e5d/records/ci/spec-repo-policy.json): `repositoryId` `1450789372` and `repositoryOwnerId` `356492347` (confirm both with GitHub), `workflowRefs` `["looptender/looptender/.github/workflows/release.yml"]`, `jobWorkflowRefs` `["connorburgess/traceweave-spec/.github/workflows/traceweave-sign-reusable.yml"]`, `jobWorkflowShas` the pinned commit, `issuer` `https://token.actions.githubusercontent.com`, `maxTokenLifetimeSeconds` `3600`, `events` `["push"]`, `refs` `["refs/tags/v*"]`, `runnerEnvironments` `["github-hosted"]`, and GitHub's issuer keys from a snapshot you trust.
4. From the Traceweave clone:

   ```sh
   python3 -I tools/verify_repo_signature.py \
     --bundle <tag>.traceweave-bundle.json --binding <tag>.traceweave-ci-binding.json \
     --release-manifest <tag>.traceweave-release-manifest.txt \
     --artifact keepgoing_<version>_linux_amd64.tar.gz \
     --policy policy.json --repo ../looptender --main-ref refs/remotes/origin/main \
     --repository looptender/looptender \
     --job-workflow-ref connorburgess/traceweave-spec/.github/workflows/traceweave-sign-reusable.yml@3e5140be11ef244bf7e3d04f81d6b4edcaef3e5d \
     --mode release
   ```

   Pass `--artifact` once for each file you downloaded. Exit 0 means every check passed; exit 1 names the check that refused. The verifier also requires the tagged commit to be reachable from `main`.
