# Capturing a real refusal for a fixture

Status: **procedure only; nothing has been captured.** The owner agreed in
principle to one capture (question 8 of the
[account-scoped holds design](account-scoped-holds.md)) and starts it, or not,
when they choose. No agent, lane, check or test runs any of this.

## What it would settle

Looptender treats one code, `billing_error`, as "this account's plan or
billing". Every other refusal holds the whole provider, because no captured
answer shows a field that tells a plan gap from a real restriction. One answer
from Claude Code for an account whose plan does not include it would show:

- whether the refusal comes at sign-in, before any turn, or as a failed turn;
- the HTTP status and codes in the fields Looptender reads from a headless
  result today: `api_error_status`, `api_error`, `terminal_reason`, `subtype`
  and `stop_reason`;
- the value of `api_error_type`, which it does not read, and of the streamed
  `error` and rate-limit status, which its own headless turns do not ask for;
- whether any of them differs from a bare 403.

It would not show what a restricted person sees. **Never provoke a
restriction.** That side stays unknown unless one happens by itself.

## What not to do

- Do not open an account, change or cancel a plan, or use someone else's
  account to get a refusal. Use an account the owner already holds.
- Do not repeat the turn, and do not send anything that breaks a provider's
  rules.
- Do not run it through Looptender, a BB thread or an agent. Looptender would
  record a hold for the whole provider, and an agent would see the raw answer.
- Do not save, paste or photograph the raw output. It can hold an email
  address, an organisation, a session ID and a request ID.

## What the owner would do

About ten minutes, in an ordinary terminal, with `jq` installed.

1. **Pick the account:** one they already hold whose plan does not include
   Claude Code. If they have none, stop here; question 3 of the design, a person
   narrowing the hold, remains the way.
2. **Sign it in, in a folder of its own**, so the everyday login is untouched:

   ```sh
   mkdir -m 700 "$HOME/refusal-capture" && cd "$HOME/refusal-capture"
   mkdir -m 700 login work && cd work
   env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN CLAUDE_CONFIG_DIR="$HOME/refusal-capture/login" claude
   ```

   Complete the provider's own sign-in, then exit without sending a message. If
   sign-in itself is refused, that is the finding: note "refused at sign-in" and
   the version, and go to step 6.
3. **Save the filter** below as `$HOME/refusal-capture/keep.jq`.
4. **Send one turn** with a fictional prompt. The raw answer goes only into the
   filter, never to the screen or a file:

   ```sh
   cd "$HOME/refusal-capture/work"
   claude --version
   env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN CLAUDE_CONFIG_DIR="$HOME/refusal-capture/login" \
     claude -p 'Reply with the word ready.' --tools "" --no-session-persistence \
     --output-format stream-json --verbose 2>/dev/null | jq -Rc -f "$HOME/refusal-capture/keep.jq"
   ```

   It may take some minutes: against a stand-in endpoint, Claude Code retried a
   403 for about four minutes. If the turn succeeds, the plan includes the
   product: stop, there is no refusal to capture.
5. **Read every line that is printed.** It should hold only field names, codes,
   numbers and true or false. Anything else means the filter missed something:
   do not share it.
6. **Hand over** those lines, the version and the date.
7. **Clean up:** sign that login out with the provider's own command, then
   delete the `refusal-capture` folder.

### The filter

```jq
def code:
  if type == "string" then (if test("^[a-z][a-z0-9_]{0,63}$") then . else "(removed)" end)
  elif type == "number" or type == "boolean" or type == "null" then .
  else "(removed)" end;
fromjson? | objects
| select(.type == "result" or .type == "rate_limit_event" or .error != null)
| ({type, subtype, is_error, api_error_status, api_error, api_error_type, terminal_reason, stop_reason, error,
    rate_limit_status: (.rate_limit_info.status? // null)} | map_values(code))
  + {fields: (keys_unsorted | map(code) | sort)}
```

It keeps the values of ten named fields, and only when they look like a code,
a number or true/false. Of every other field it keeps the name alone, so a new
field can be noticed without its content. Lines that are not JSON are dropped.
It was tried on an invented stream with planted addresses, tokens and
message text, and none came through. It has not met a real answer.

## What happens to the result

1. The lines become a small fixture under the
   [provenance rules](../fixture-provenance.md), as `recorded_live_redacted`,
   with the version and date. The sanitization checklist there applies again.
   The kind of plan is stated in general words; whose account it was is not.
2. If a field tells a plan refusal apart, a separate reviewed change adds that
   one code to the closed list, with the fixture as its test. One capture shows
   one version on one day, so a code that could also mean a restriction stays
   provider-wide.
3. If no field does, the design page says so and nothing else changes.

## If a refusal happens by itself

Nothing extra is needed. The loop's `error-evidence.json` already keeps the
source, category, code, HTTP status and exit code, and no message text
([diagnostics](../diagnostics.md)). `looptender status --json` shows them. Copy
those five values before resuming, because the next check without an error
removes the file. If the provider's message says the account or person is
restricted, follow the provider's process; do not retry to learn more.

## Codex

There is nothing to capture yet. In the source of version 0.177.4, a plan that
does not include usage, a used-up quota and a usage limit all become the same
code, `usageLimitExceeded`. A capture would show that code again. It becomes
worth doing when Codex reports a plan refusal separately.
