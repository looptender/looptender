# Fictional saved PR observation QA

`python3 tools/panel-pr-delivery-browser-fixture/server.py` serves only checked-out
assets and canned fictional JSON on an ephemeral loopback port. It reads no
runtime/configuration/catalog, calls no provider/GitHub, and rejects POST. It is
not the actual Go endpoint and does not establish auth, filesystem or live
acceptance. Use `--case cached|historical|pending|not_recorded|unavailable|cleared|long|unsupported`
to choose one finite response at startup. The success fixture retains an exact PR beyond JavaScript's safe
integer range, maximum revision, separate source-read time and capture time.

Use only an explicitly authorized, owned local headless browser session. Verify
`body.dataset.fictionalPrDelivery === "true"` before interacting. Never use an
installed panel or a shared browser profile. Stop the owned helper/session after
QA. No browser is launched by this helper.

At 320/390/1440 in light and dark themes, check keyboard/focus, collapsed generic
label, identifiers-off privacy, explicit read loading/result, complete SHA and
exact decimal wrapping/selection, and freshness-at-read wording. Turning IDs on,
navigating or refreshing must not read the PR endpoint; only its button may.
Toggle IDs off to clear every result immediately; toggle back on to require a
new explicit click. Retained evidence must say “Read earlier; freshness shown
at read” after refresh, never “fresh now”. Capture fictional-only screenshots.

Detailed schema/refusal/busy and deliberately late fetch
responses are exercised by `cmd/looptender/testdata/dock_pr_delivery_check.mjs`
through the required-mode actual-page harness, not by pretending these canned
responses are full coverage. A future browser QA receipt must distinguish
actual executed cases from these instructions, and Chromium from other engines
or physical devices. No rendered/browser acceptance is implied by fixture source.
