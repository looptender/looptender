# Supervisor checks on an ACP agent that need no model

Status: accepted 2026-12-30: yes to all four questions as recommended, with the limits under [Decided](#decided-2026-12-30). Built by #1700 as `looptender doctor --acp-checks`; [diagnostics](../diagnostics.md#acp-supervisor-checks) describes the command. Where building it settled a detail differently from the proposal, this page now says what the command does.

The [ACP adoption and conformance design](acp-adoption-and-conformance.md) lists eight supervisor-grade checks, to be contributed upstream as a profile of `agentclientprotocol/acp-tck`. That profile drives an agent through whole turns. This note is about the smaller part a person can run locally against the agent they configured, before a loop depends on it, without a prompt, a session or a model request.

## Why

Two real programs were checked on 2026-12-30 through the generic ACP path, without a sign-in and with the network denied (Gemini CLI 0.70.0 and Grok Build 1.0.116). Both showed things that decide how a supervised loop behaves and that only asking the program reveals:

- Neither advertises the `quota` capability, so the `acp` probe reports `unknown` for both and neither is ever chosen automatically, as a fallback or as a switch-back target.
- Asked to reopen a session they do not have, both answer `-32603`, not `-32002`: Gemini CLI to `session/load`, Grok Build to `session/resume`. A loop then re-prompts, up to `errors.max_reprompts`, a request that can never succeed, instead of holding at once with the lost-session reason.
- Grok Build advertises `auth` without `auth.status`. An [earlier probe](../testing.md) sent `auth/status` anyway and received `-32601`.

Doctor’s [capability check](../diagnostics.md#acp-capability-check) reads the advertised capabilities from `initialize`. The optional checks ask each program to reopen a fictional session to see how it reports a lost session. They skip `auth/status` for both programs because neither advertises it.

## What can be asked without a model

Each row but the last is one JSON-RPC request, sent after `initialize` on one connection. None opens a session, none sends a prompt, and the agent is ended afterwards.

| Check | Request | Expected of a supervisable agent | Supervisor-grade check it serves |
| --- | --- | --- | --- |
| Lost session is typed | `session/resume`, or `session/load` when only that is advertised, for a fictional, well-formed session id; not sent when neither is | `-32002` | `fail-closed-resume-and-config` |
| Unknown extension is refused | one request named `_looptender/check` with empty params | `-32601` | `capability-honesty-and-hygiene` |
| Sign-in status answers | `auth/status`, only when `auth.status` is advertised | a result with a sign-in state | `quota-32003-and-auth-32000` |
| Quota status answers | `quota/status`, only when `quota` is advertised | a result, or `-32003`; neither the result's fields nor `resetsAt` is checked | `quota-32003-and-auth-32000` |
| Output stays framed | nothing extra | every line the agent wrote during the checks is an ACP message the probe accepts, within the size limit, and the agent does not end before it answers | `bounded-framing-and-timeout` |

`auth/status` and `quota/status` are requests the `acp` probe already sends for a route with a probe. The first two are new.

What cannot be checked without a model, and stays with the upstream profile and stand-in fixtures: a turn that ends without a terminal result, `-32003` and a refusal answering a prompt, a permission request, cancellation, idempotency, and that a resumed session is the same conversation.

## What the command does

1. **Where.** `looptender doctor --acp-checks`, for `adapter: acp` targets only. Off unless the flag is given. Without the flag `doctor` behaves as before. The checks run only for a target whose capability check passed.
2. **Who.** Only a person. With `--offline`, or from a session carrying a BB thread or supervisor marker (a cooperative check), doctor refuses the flag and runs nothing, where the capability check alone is reported as `unavailable`. No check, daemon or `start` runs it.
3. **What is sent.** The ordinary capability check sends `initialize` with its own `--timeout`. For each target that passes, doctor starts the agent again and sends `initialize` followed by the applicable requests in table order. The reopen request carries a fixed fictional session id, the configured `acp.workdir` as `cwd` and an empty `mcpServers` list. This second process receives at most five requests within a shared limit of five times `--timeout`, for at most six requests across both starts per target. The first unanswered request ends the checks. Doctor never sends `session/new`, `session/prompt`, `authenticate` or `session/set_config_option`.
4. **What is read.** For each answer: whether it is a result or an error, and the error code. For `auth/status`, also whether a sign-in state is present, not which one. Message text and error `data`, `resetsAt` included, are not read, stored or shown.
5. **What is reported.** How many requests were sent, then one finding per check, `ok`, `warning` or `unavailable` (not asked, sign-in required, or unanswered, with the reason), each saying what the result means for a loop: for example, "a discarded session shows as an unknown error and is re-prompted before a person is asked". Nothing is stored. A `--json` report uses doctor's existing shape.
6. **What it changes.** Nothing. No finding changes how a loop runs, which routes are used, or what a turn sends. A wrong answer is never worked around in the runner.
7. **Deviations found** in an outside program are reported upstream as reproductions, as the Gemini CLI one was. Nothing is posted by the check.

## Risks

- **A request the agent handles badly.** A `session/load` for an unknown id could, in some program, create something or write to its store. Nothing in the answers of Gemini CLI and Grok Build suggested it, but what either wrote to its scratch home was not inspected, and that is two programs. This is why the check is opt-in per run and never part of plain `doctor`.
- **A signed-in agent.** The checks send no prompt, but a signed-in agent may contact its provider to answer `quota/status` or `auth/status`. The probe already does this for routes with a probe; here a person asks for it.
- **False comfort.** Passing these says nothing about turns. The report says so.

## Tests

Fixtures only, with the stand-in ACP agent: each check with a conforming and a deviating answer; requests not sent when the capability is absent; the fixed order and the absence of `session/new` and `session/prompt`; refusal from a supervised session and with `--offline`; a request left unanswered, stray output or the agent ending each stopping the checks with the rest `unavailable`. Gemini CLI and Grok Build were run by hand without a sign-in, and [diagnostics](../diagnostics.md#acp-supervisor-checks) records the answers.

## Decided 2026-12-30

The four questions this note asked were decided as recommended:

1. **May `doctor`, on a person's explicit flag, send an ACP agent requests beyond `initialize` that open no session and reach no model?** Yes. It is a new kind of send to an agent, which is why this was a note first.
2. **Is `session/resume` or `session/load` with a fictional id among them?** Yes, only when the method is advertised and only with the flag. It is the check that found a real deviation in both programs.
3. **A flag on `doctor`, or a separate command?** The flag. The checks need the same configuration, the same person-only rule and the same report.
4. **May a deviating answer be more than a `warning`?** No. An agent that fails a check can still be a first route; the finding says what to expect.

Added limits:

- Never `session/new`, `session/prompt` or `authenticate`.
- The flag is refused from a session carrying a BB thread or supervisor marker (the usual cooperative check), with a message saying a person runs it from an ordinary terminal.
- The checks are bounded in time and in the number of requests.
- The docs name the risk that an agent may have a side effect on an unknown session id.
- A finding never changes a loop's routes, holds or controls.
- It is tested with stand-in agents. The real Gemini CLI and Grok Build programs are run only in the loopback sandbox, signed out.
