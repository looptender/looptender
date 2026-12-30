# Supervisor checks on an ACP agent that need no model

Status: accepted 2026-12-30 (coordinator decision #271, deciding for lanes on the owner's delegation): yes to all four questions as recommended, with the limits under [Decided](#decided-2026-12-30). This page does not say it has been built.

The [ACP adoption and conformance design](acp-adoption-and-conformance.md) lists eight supervisor-grade checks, to be contributed upstream as a profile of `agentclientprotocol/acp-tck`. That profile drives an agent through whole turns. This note is about the smaller part a person can run locally against the agent they configured, before a loop depends on it, without a prompt, a session or a model request.

## Why

Two real programs were checked on 2026-12-30 through the generic ACP path, without a sign-in and with the network denied (Gemini CLI 0.70.0 and Grok Build 1.0.116). Both showed things that decide how a supervised loop behaves and that only asking the program reveals:

- Neither advertises the `quota` capability, so neither can be a fallback candidate or a switch-back target.
- Gemini CLI answers `session/load` for a session it does not have with `-32603`, not `-32002`. A loop then re-prompts a load that can never succeed, instead of holding with the lost-session reason.
- Grok Build advertises an `auth` capability without `auth.status` and answers `auth/status` with `-32601`.

The first is visible in `initialize`, which the capability check proposed for `doctor` already reads. The other two need one more request each. Today a person learns them from a held loop.

## What can be asked without a model

Each row is one JSON-RPC request on a connection that sent `initialize` and nothing else. None opens a session, none sends a prompt, and the agent is ended afterwards.

| Check | Request | Expected of a supervisable agent | Supervisor-grade check it serves |
| --- | --- | --- | --- |
| Lost session is typed | `session/load` (or `session/resume`) for a fictional, well-formed session id, only when that method is advertised | `-32002` | `fail-closed-resume-and-config` |
| Unknown extension is refused | one request named `_looptender/check` with empty params | `-32601` | `capability-honesty-and-hygiene` |
| Sign-in status answers | `auth/status`, only when `auth.status` is advertised | a well-formed result | `quota-32003-and-auth-32000` |
| Quota status answers | `quota/status`, only when `quota` is advertised | a well-formed result, or `-32003` with a valid `resetsAt` | `quota-32003-and-auth-32000` |
| Output stays framed | nothing extra: every line the agent wrote during the checks is a JSON-RPC frame within the size limit | no stray output | `bounded-framing-and-timeout` |

The last two requests are the ones the `acp` probe already sends for a route with a probe. The first two are new.

What cannot be checked without a model, and stays with the upstream profile and stand-in fixtures: a turn that ends without a terminal result, `-32003` and a refusal answering a prompt, a permission request, cancellation, idempotency, and that a resumed session is the same conversation.

## Proposal

1. **Where.** `looptender doctor --acp-checks`, for `adapter: acp` targets only. Off unless the flag is given. Without the flag `doctor` behaves as it does today.
2. **Who.** As for the capability check: only for a person, never with `--offline`, never from a session carrying a BB thread or supervisor marker (a cooperative check), never from a check, a daemon or `start`.
3. **What is sent.** `initialize`, then only the requests in the table that the agent's own capabilities allow, in a fixed order, each with a short timeout, with fictional values Looptender generates. No `session/new`, no `session/prompt`, no `authenticate`, no `session/set_config_option`.
4. **What is read.** For each answer: whether it is a result or an error, and the error code. For `quota/status` and `auth/status`, the same fields the probe reads. Message text and `data` beyond `resetsAt` are not read, stored or shown.
5. **What is reported.** One finding per check, `ok`, `warning` or `unavailable` (not asked, with the reason), each saying what the result means for a loop: for example, "a discarded session shows as an unknown error and is re-prompted before a person is asked". Nothing is stored. A `--json` report uses doctor's existing shape.
6. **What it changes.** Nothing. No finding changes how a loop runs, which routes are used, or what a turn sends. A wrong answer is never worked around in the runner.
7. **Deviations found** in an outside program are reported as reproductions through the upstream coordinator, as the Gemini CLI one was. Nothing is posted by the check.

## Risks

- **A request the agent handles badly.** A `session/load` for an unknown id could, in some program, create something or write to its store. Gemini CLI and Grok Build did not, as far as their answers and scratch homes showed, but that is two programs. This is why the check is opt-in per run and never part of plain `doctor`.
- **A signed-in agent.** The checks send no prompt, but a signed-in agent may contact its provider to answer `quota/status` or `auth/status`. The probe already does this for routes with a probe; here a person asks for it.
- **False comfort.** Passing these says nothing about turns. The report must say so.

## Tests

Fixtures only, with the stand-in ACP agent: each check with a conforming and a deviating answer; requests not sent when the capability is absent; the fixed order and the absence of `session/new` and `session/prompt`; refusal from a supervised session and with `--offline`; a timeout on any request ending the checks with the rest `unavailable`. Each new test shown failing without its change. A by-hand run against Gemini CLI and Grok Build without a sign-in, recorded as such.

## Questions

1. **May `doctor`, on a person's explicit flag, send an ACP agent requests beyond `initialize` that open no session and reach no model?** Recommended: yes, as proposed. It is a new kind of send to an agent, which is why this is a note and not a pull request.
2. **Is `session/load` or `session/resume` with a fictional id acceptable among them?** Recommended: yes, only when the method is advertised, only with the flag. It is the one check that found a real deviation.
3. **A flag on `doctor`, or a separate command?** Recommended: the flag. The checks need the same configuration, the same person-only rule and the same report.
4. **Should a deviating answer ever be more than a `warning`?** Recommended: no. An agent that fails a check can still be a first route; the finding says what to expect.

## Decided 2026-12-30

All four answers are yes, as recommended: the flag on `doctor` may send requests beyond `initialize`; a `session/load` or `session/resume` for a fictional id is among them, only when advertised; it is a flag and not a separate command; a deviating answer is never more than a `warning`. Added limits:

- Never `session/new`, `session/prompt` or `authenticate`.
- The flag is refused from a session carrying a BB thread or supervisor marker (the usual cooperative check), with a message saying a person runs it from an ordinary terminal.
- The checks are bounded in time and in the number of requests.
- The docs name the risk that an agent may have a side effect on an unknown session id.
- A finding never changes a loop's routes, holds or controls.
- It is tested with stand-in agents. The real Gemini CLI and Grok Build programs are run only in the loopback sandbox, signed out.
