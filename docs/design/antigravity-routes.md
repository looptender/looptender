# Antigravity in route lists

Status: design, 2026-12-11. Built in two pull requests: the model, the Opus rule and limit detection first, then fallbacks both ways.

The owner asked for the best way to put Antigravity (`agy`) in a route list, to behave like the other providers: at a proven limit, the next route in the person's order, and back again when the window resets. This note records what `agy` offers, what was checked and how, and what looptender builds on it.

## What was checked

All checks ran against `agy` 1.5.28 on macOS arm64 on 2026-12-11, in throwaway directories. No prompt was sent, so no model quota was used. The public documentation ([install](https://antigravity.google/docs/install/), [CLI reference](https://antigravity.google/docs/cli/reference/), [headless](https://antigravity.google/docs/cli/headless/), [ACP](https://antigravity.google/docs/ide/extensions/acp), [usage](https://antigravity.google/docs/cli/commands/usage), [plans](https://antigravity.google/docs/plans/)) was read the same day.

| Question | Answer | Source |
| --- | --- | --- |
| A1: can a login be chosen per launch? | **No supported way.** The documentation keeps one login in the operating system's keyring. `agy acp` has undocumented `--gemini-dir` and `--app-data-dir` flags, but a fresh `--gemini-dir` still reached the person's login (`session/new` succeeded), so the login is not stored there. Only a different `HOME` hid the login (`agy login --status` exit 1; ACP `session/new` answered `-32000 "Authentication required"`), because it also hides the keychain. That changes the whole environment the agent and its tools run in, so it is not a login selector. | docs, help, local run |
| A2: is there an endpoint override for the subscription login? | **Not documented.** `GOOGLE_GEMINI_BASE_URL` is documented only for the Gemini API key path. `agy acp --help` lists an undocumented `--cloud_code_endpoint`; nothing is built on it. | docs, help |
| A3: what does a limit look like? | **Not documented, and not distinguishable.** No error code, stop reason or headless status is documented for a spent quota. The 1.5.28 binary and changelog point to a generic turn error: a JSON-RPC error such as `-32603` with a prose message, the same shape as any other failure. No structured field tells a limit from a policy block or an account restriction. The documented, model-free reading is `/usage`: one row per window with what is left and when it resets, for two model groups (Gemini, and Claude and GPT), each with a 5-hour and a weekly window. | docs, live `/usage` |
| Can looptender choose the model? | **Yes, exactly.** `session/new` and `session/resume` return ACP `configOptions` with the current `model` and `thought_level`. `session/set_config_option` changes them and answers with the new values; an unknown model is refused with `-32602`. A resumed session starts on the default model again, so the model is set on every turn. | local run |
| Can a model be confirmed without a session? | **Yes.** `agy models` lists the account's model IDs (with an effort suffix) and `agy login --status` exits 0 only when signed in. Neither sends a prompt or creates a conversation. | local run |

## Decisions

1. **One Antigravity login per device.** Without a per-launch login, two Antigravity subscriptions cannot be switched by looptender. The accounts catalog keeps accepting only `inherited` for Antigravity. A route list can hold Antigravity routes on that one login, but one never hands off to another: guided setup puts an Antigravity primary in the `antigravity` group, candidates default to it, and a handoff skips candidates in the active route's group. An Antigravity route hands off only to a route in another group, at a limit read from `/usage` (decision 3). Remaining caveat, stated once: *a second Antigravity login on the same device is not supported, because `agy` offers no way to choose a login per launch.*
2. **The route names its model; Opus is refused.** `antigravity.model` and `antigravity.effort` are set with `session/set_config_option` before every prompt, and the prompt is sent only after the agent echoes the requested values. Whether or not a model is configured, the session's model is read from `configOptions`; if it is not reported, or it is an Opus model, no prompt is sent. Configuration naming Opus is refused at validation (owner rule, 2026-12-10: Antigravity's third-party quota is too small to keep a loop going).
3. **No limit is inferred; the reading is shown.** Because nothing structured tells a limit from a restriction, every Antigravity failure but a refusal stays `unknown`, which holds and never moves the work. After a prompt answered with a JSON-RPC error (never a crash, stop reason or held turn), the adapter takes one `/usage` reading within two minutes of the turn ending, saves it with the turn, and shows a spent window for the route's model family as evidence. A spent window alone does not prove the turn hit it: other work on the same login can spend it while the turn failed for another reason. Instead (coordinator decision, 2026-12-11), the limit is a fact of the reading itself: while the session is idle, a fresh reading (at most ten minutes old) showing the route's family spent with a future reset makes the route a `rate_limit` before any prompt is sent. A limit reached mid-turn is noticed only at the next reading; see [Antigravity](../antigravity.md#usage-limits).
4. **A refusal is never a limit.** An ACP `stopReason` of `refusal` is recorded as `refused`, which continues in the same session with spacing and never hands off. `/usage` is not read for it.
5. **Fallbacks both ways.** The primary-only rule is lifted for a route that names `antigravity.model`.
   - **Antigravity first, then others.** An Antigravity route at a limit read before a send (decision 3) waits for a near reset or hands off to the next route. Switch-back probes it with a model-free probe: signed in (`agy login --status`), the model listed (`agy models`), and room in the model family's windows (`/usage`).
   - **Antigravity as a fallback.** An Antigravity candidate is probed the same way. Its first handoff starts a new ACP conversation with the brief; a later handoff to it resumes that conversation.
   - A deferred permission hold still blocks every send to that target. The probe does not read holds, so a candidate with one can be probed healthy; its send is refused and counts as a rejected takeover.
6. **Nothing here depends on BB.** The adapter, probe and limit reading run the `agy` CLI directly.

## Rejected: a limit read after a failed turn

An option was built and removed before review (coordinator decision, 2026-12-11): `antigravity.limit_after_failure` would have let a failed turn that stays `unknown` become a usage limit when a fresh reading showed the model family spent. It is rejected and must not be built elsewhere. `agy` answers a policy block or an account restriction with the same kind of error as a spent quota, so whenever the window happened to be spent, a refusal or a restriction would move the work to another route, which AGENTS.md forbids. A failed turn on Antigravity stays `unknown` and holds; only a reading taken while the session is idle can make a limit.

## Not run live

- No real Antigravity quota was spent, so the limit path has not been seen end to end: what `agy acp` answers at a spent window, and whether `/usage` then reports exactly 0 left, are not captured.
- AI credit overages (`useG1Credits`) let a turn continue after a window is spent; a turn that succeeds is never read as a limit, so overages are left to the person's setting.
- Linux and Windows `agy` were not run.
