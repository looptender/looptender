# API routes

An API route is a headless Claude Code route whose account is a metered key (a
provider's own API, or a gateway) or a local model server, instead of a plan
login. The [design](design/api-routes.md) has the reasons and the owner's
decisions; this page says what is built and how to add one.

Status: the first part of slice 1, unreleased. A route can declare its billing
basis, `validate` checks the declaration against the route's account
directory, and keys are kept out of Looptender's files and out of the
environment a Claude Code turn inherits. A loop cannot yet allow a metered
route or set spend ceilings, so a metered route is used only as a loop's own
first route and never as a fallback. Nothing here has been verified with a
real provider.

## Billing basis

Every route has one, set with `billing:` on the loop, on a fallback candidate,
or on a route in the [standard list](routes.md):

| `billing` | Meaning | Where it applies |
| --- | --- | --- |
| `subscription` (default) | A plan login with usage windows. Every existing route is this. | Every route. |
| `metered` | A provider's API or a gateway, billed per token or from prepaid credit. | A headless Claude Code route with its own account directory. Left out of every order (`metered_not_allowed`) until a loop can allow it with ceilings. |
| `local` | A model server on this machine, reached at a loopback address. | A headless Claude Code route with its own account directory. |

The default Claude Code login is never an API route: `metered` and `local` need
the route's own account directory (`claude.env.CLAUDE_CONFIG_DIR`, or
`account_dir` in the standard list).

## The key

The key never enters a Looptender file, log, argument, report or state. It
lives with the agent program, in the route's account directory:

- **A keychain helper (recommended).** The account directory's `settings.json`
  sets `apiKeyHelper` to a command you wrote that prints the key, for example
  `security find-generic-password -s example-gateway -w` on macOS. Claude Code
  runs it; Looptender never does.
- **The account directory's own settings.** `settings.json` can set
  `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` in its `env` block. That keeps
  the key in a file on disk, outside Looptender; prefer the helper.

A key in the environment Looptender runs in is not used: a Claude Code turn
or check does not inherit `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` or the
other variables that move billing ([configuration](configuration.md#claude)),
whatever the route's basis. A key-shaped name in any agent's `env` is refused
by `validate` and at load, by name, never showing the value.

## How validate decides

`validate` reads the account directory's `settings.json` by names only: whether
`apiKeyHelper` is set, which key variables its `env` block sets (never their
values), and `ANTHROPIC_BASE_URL`, of which only the host is used. The route's
own `env` may set `ANTHROPIC_BASE_URL` instead; set in both places to different
values, it is refused.

| The account directory sets | Basis |
| --- | --- |
| A base URL whose host is a loopback address (`localhost`, `127.0.0.0/8`, `::1`) | `local` |
| A key or helper, and a base URL on any other host | `metered` |
| A key or helper, and no base URL (the provider's own API) | `metered` |
| A base URL and no key or helper | `subscription`: the signed-in login is sent to that endpoint |
| None of these, or no `settings.json` | `subscription` |

A declaration that disagrees is refused, with the reason. An endpoint on
another machine is never `local`: a server you host elsewhere is `metered`
if it bills (an hourly GPU does), and declared so. There is no list of
providers in Looptender: any host works, and a new API or gateway needs no
Looptender release.

## Add an API route

1. **Make an account directory for it**, for example
   `/private/example/accounts/example-gateway`. Never use your default Claude
   Code login.
2. **Put the key where the agent program reads it**: store it in your keychain
   and write the helper command (above). Looptender never sees it.
3. **Write `settings.json` in that directory** with the endpoint the provider
   documents:

   ```json
   {
     "apiKeyHelper": "security find-generic-password -s example-gateway -w",
     "env": {
       "ANTHROPIC_BASE_URL": "https://gateway.example.com/api",
       "ANTHROPIC_API_KEY": ""
     }
   }
   ```

4. **Add the route** with its basis:

   ```yaml
   - id: example-gateway
     provider: claude-code
     model: example-model
     group: example-gateway
     enter: headless
     billing: metered
     account_dir: /private/example/accounts/example-gateway
   ```

   or `looptender routes add --id example-gateway --provider claude-code
   --model example-model --group example-gateway --enter headless
   --billing metered --account-dir /private/example/accounts/example-gateway`.
5. **Run `looptender validate`.** It prints
   `billing (example-gateway): metered via gateway.example.com, matching its
   account directory`, or the reason it disagrees.
6. **Set a cap with the provider** (a per-key limit or a workspace limit). It is
   the real stop; Looptender's own ceilings come in a later part of this slice.

A local model server is the same with `billing: local` and a loopback
`ANTHROPIC_BASE_URL`.

## Endpoints providers document for Claude Code

What each provider's own documentation says, with how far Looptender has
checked it. "Fixture-tested" means the basis `validate` derives for a URL of
that shape is tested with fictional hosts; it says nothing about the
provider's service. No row is verified live.

| Provider | `ANTHROPIC_BASE_URL` documented | Key documented in | Basis | Documented by the provider | Fixture-tested | Verified live | Source |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Anthropic API | none (the default) | `ANTHROPIC_API_KEY`, or `apiKeyHelper` | `metered` | yes, read 2026-12-13 | yes | none yet | [authentication](https://code.claude.com/docs/en/authentication) |
| OpenRouter | `https://openrouter.ai/api` | `ANTHROPIC_AUTH_TOKEN`, with `ANTHROPIC_API_KEY=""` | `metered` | yes, read 2026-12-13 | yes | none yet | [OpenRouter: Claude Code](https://openrouter.ai/docs/guides/guides/claude-code-integration) |
| DeepSeek | `https://api.deepseek.com/anthropic` | `ANTHROPIC_AUTH_TOKEN` on its Claude Code page; `ANTHROPIC_API_KEY` in its API guide, which accepts either header | `metered` | yes, read 2026-12-14 | yes | none yet | [DeepSeek: Claude Code](https://api-docs.deepseek.com/quick_start/agent_integrations/claude_code/), [Anthropic API guide](https://api-docs.deepseek.com/guides/anthropic_api) |
| Ollama | `http://localhost:11434` | `ANTHROPIC_AUTH_TOKEN=ollama` (a placeholder), `ANTHROPIC_API_KEY=""` | `local` | yes, read 2026-12-13 | yes | none yet | [Ollama: Claude Code](https://docs.ollama.com/integrations/claude-code) |
| LM Studio | `http://localhost:1234` | not required | `local` | yes, read 2026-12-13 | yes | none yet | [LM Studio](https://lmstudio.ai/docs/developer/anthropic-compat) |
| vLLM | your server's address (it serves `/v1/messages`) | not required | `local` on loopback, otherwise `metered` | yes, read 2026-12-13 | yes | none yet | [vLLM](https://docs.vllm.ai/en/latest/serving/online_serving/openai_compatible_server/) |

Notes from the same pages, not checked by Looptender:

- OpenRouter warns that Claude Code through it "is only guaranteed to work with
  the Anthropic first-party provider".
- DeepSeek maps model names that start with `claude` to its own models
  (`claude-opus…` to `deepseek-v4-pro`, others to `deepseek-flash`), returns
  `400` for a model name that does not start with `claude`, ignores several
  request fields, and documents `402` for an exhausted balance on its
  [error codes](https://api-docs.deepseek.com/quick_start/error_codes) page.
  Looptender treats a `400` as `unknown`, which never moves work.
- Whether `apiKeyHelper` reaches a gateway the way its documented variable
  does is not verified for any row.
- Cloudflare AI Gateway has an Anthropic endpoint but documents no Claude Code
  setting for its gateway header; it is not listed.

## What is not built yet

The allowance for a metered route (`metered.allow`), the spend ceilings per
route and per loop per day and their hold, the `spend` class for `402`, the
per-turn `--max-budget-usd` from the remaining ceiling, the spend shown in
`status`, `doctor` and Studio, and the on-device check under the loopback
network sandbox. Until then a metered route never becomes a fallback.
