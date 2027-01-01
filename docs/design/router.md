# The account router (design)

Status: design, approved by the owner on 2026-11-24 (see [Decisions](#decisions)). Phases 1 to 5 are built. Phase 6 has started for Claude Code on macOS: `looptender router run --accounts <catalog>` reads each Claude Code subscription's login from its keychain item when it is needed, maps each pointed settings file to its home subscription, and routes; it is tested against stand-ins only. Codex is the second provider: the front serves it under `/codex`, the router routes Codex subscriptions whose login is kept in `auth.json`, and `router on --codex-home <dir>` writes a Codex profile that a session uses only when it is started with that profile and the front's certificate ([Codex, as built](#codex-as-built)); tested against stand-ins, plus two owner-approved live checks of a branch build against the provider on test-only directories ([Codex against the provider](#codex-against-the-provider-2026-12-11)). The provider assumptions for Claude Code were checked on 2026-11-24 ([Verification results](#verification-results)): the premise holds, and several parts of this document were changed to match what was seen.

## Why

A person with two subscriptions of the same provider expects looptender to move work to the second one when the first runs out. Today it cannot do that for a conversation that is already running:

- Every Claude Code conversation started by BB runs on one configuration directory, so on one login. looptender has no per-conversation account to change ([accounts.md](../accounts.md): "BB thread routes have no per-thread account").
- The new-conversation takeover moves work to another provider, with a brief instead of the conversation.
- On 2026-11-23 the account behind every conversation reached its 5-hour and then its weekly limit while a second subscription sat almost unused. looptender waited and said nothing.

The router is looptender's own answer: a persistent per-user service that the agent is pointed at, which sends each request to a subscription with room. A similar thing exists in sessionpipe (its "pool"). It works, but while it is on, a stopped daemon means every session gets "connection refused". This design starts from that failure and works outwards.

Basis marks used below:

- **[observed]**: seen happening (the 2026-11-23 incident, or the isolated failure lab of sessionpipe's pool 0.18.2 against a stand-in upstream).
- **[source]**: read in sessionpipe's pool source (`packages/cli/src/pool/`), not run.
- **[unverified]**: an assumption about a provider's tool that this design depends on and that nobody has checked yet. Each one is listed again under [What must be verified](#what-must-be-verified).

## The rule everything else follows

**With the router installed, a session is never worse off than without it.**

In practice:

1. The session keeps its own login. The router adds other subscriptions; it never replaces the one the session started with.
2. When any part of the router is missing, slow, crashed, upgrading or confused, the request goes to the provider unchanged, on the session's own login. The session then behaves exactly as it does today, including the provider's own limit message when that login is out of room.
3. When that is not possible either (nothing is listening at all), the person is told which sessions are affected and the one command that fixes it, and new sessions are pointed back at the provider directly.

Rules that also do not bend:

- A person logs in to each subscription with the provider's official tool. looptender never logs in, never creates an account, and never copies a credential from one store to another.
- Nothing of a request or a response is logged or stored: no body, no header value, no query string, no path beyond its fixed name.
- The listener is loopback only.
- A refusal, a policy block or an account restriction is not a limit. It never causes a move to another account or model (AGENTS.md, "never a way around a provider's safeguards").
- Whether a plan's terms allow using several subscriptions this way is the person's decision. looptender gives no opinion on it, and the router is off until a person turns it on and names the subscriptions it may use. `router on`, `router account add` and the documentation say what to check, in these words: "Using several subscriptions through one router, and moving one conversation between them, may be governed by your plan's terms. Check them for each subscription you add." They also name the practical risk: a provider may treat requests whose login changes mid-conversation as unusual and restrict an account, and that is the one consequence looptender cannot undo.
- Nothing in the core path assumes macOS.

## The parts

```
 Claude Code session ──loopback──▶ front ──HTTPS──▶ provider
   (own login in every request)           │  ▲
                                          │  │ decision, bounded wait
                                          ▼  │
                                         router ── reads ── accounts catalog, usage records,
                                                            each subscription's own login store
```

**The front** is the only thing in the path of a request. It is deliberately dull:

- It accepts a request on loopback, checks it (see [Security](#security-review-of-the-local-listener)), and asks the router one question: "which subscription for this conversation and model?"
- It waits a bounded time for the answer (see [The decision bound](#the-decision-bound)). With an answer naming another subscription, it swaps the request's `Authorization` value for that subscription's and forwards. With no answer, an answer of "your own", or any error, it forwards the request unchanged.
- It holds the connection to the provider itself and streams the response back. The router is never in the byte path, so a router crash cannot cut a stream.
- It reports back to the router, without waiting, only: the conversation key, the model name, the HTTP status, `Retry-After`, and the provider's rate-limit header values. When one request went out twice, its two reports can arrive in either order.
- It reads no file except its start-up record, writes no file, and imports only the Go standard library and one small internal package. A test enforces the import list.

**The router** makes decisions and holds state:

- It knows the person's order of subscriptions, each one's room, which subscription each conversation is on, and each subscription's current access token (in memory only).
- It answers the front over a private channel (a Unix socket in a `0700` directory; on Windows a named pipe restricted to the user). The answer can contain an access token, so the channel is never a TCP port.
- It can be stopped, upgraded or crashed at any time without a session noticing more than "requests go to my own login for a while".

**The pointer** is the group of settings that sends a session to the front, written into the `env` block of a Claude Code `settings.json`:

- `ANTHROPIC_BASE_URL=https://127.0.0.1:<port>`: a fixed address with no secret in it, served with the front's own loopback certificate. A base URL is configuration that a client may show in its status screen, error texts, debug logs and reports that leave the machine, so it must not carry anything secret.
- The client secret in a custom header, through the client's variable for extra request headers (V2, holds). The front removes that header before forwarding.
- The entry that makes the client trust the front's own loopback certificate (V11, holds; see [The loopback certificate](#the-loopback-certificate)).
- `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1`, the setting sessionpipe's pool uses to keep the client behaving as it does against the provider's own address ([source]). Without it a pointed session was seen to send fewer feature flags (V3), so it is required.
- **No token.** The router does not set `ANTHROPIC_AUTH_TOKEN`, so Claude Code keeps using its own login and sends it with every request (V1, holds). This is the difference from sessionpipe's pool that makes rule 2 possible: every request already carries a credential that works without us.

They are separate processes of the same `looptender` binary: `looptender router front` and `looptender router run`.

## Decisions

Recorded 2026-11-24. The owner's answers are quoted; where the owner delegated, the decision is the coordinator's.

| # | Question | Decision | By |
|---|---|---|---|
| D1 | May the router read each subscription's access token? | Yes: read-only from the official tool's store, kept in memory only, as designed. The owner: "You decide. Lets copy sessionpipe?" | Owner delegated; coordinator decided |
| D2 | How far to follow sessionpipe's pool | As direction, not as code: where its mechanism is known to work, use the same mechanism instead of an unverified alternative; keep what makes ours different. None of its source text is copied: its licence is not established. See [What is taken from sessionpipe's pool](#what-is-taken-from-sessionpipes-pool). | Coordinator, from the owner's words in D1 |
| D3 | Plan terms: the wording shown at `router on` and in the docs, and the stated risk of an account being restricted | Accepted as written. The owner: "Fine. I dont think we have legal liability here." looptender still gives no opinion of its own. | Owner |
| D4 | The verification | No sitting is scheduled. The owner logs each spare subscription in to a directory of its own, and the checks are run against directories made for the test. The owner: "i have all my subscriptions we can connect." The real requests of part C are approved, at most four, only after part A shows the approach works, stopping at the first rejection or warning. | Owner; limits by the coordinator |
| D5 | The AGENTS.md sentence (open question 4) | Accepted; it lands with the first code that reads a login. | Coordinator |
| D6 | Another program taking the port (9) | Ship with the fixed port, the held socket and the pointer check; state the window; add the loopback certificate where verification shows it works. | Coordinator |
| D7 | Defaults (6) | Soft 90%, hard 98%, release under 85%, automatic switch-back at cold points. | Coordinator |
| D8 | Scope of the pointer (7) | Only the directory BB uses at first; others one at a time, by a person's command. | Coordinator |
| D9 | The front's last act (8) | Yes: when the front finds its own program gone, it removes the pointer before it stops. | Coordinator |
| D10 | Windows (10) | After the first release; `router on` refuses a multi-user machine there without a flag naming the risk. | Coordinator |
| D11 | A notice on every switch (11) | Off by default. | Coordinator |
| D12 | Which providers | Codex and Antigravity too, not only Claude Code. The owner: "also codex! and antigravity". Order: Claude Code, then Codex, then Antigravity; see [Providers](#providers) for what each allows. | Owner |
| D13 | What a person operates | One switch, not a set of modes. The owner: "we should integrate where it does the thing where it switches between subs when you hit limits etc behavior you can turn on or off to keep going". See [What the person sees](#what-the-person-sees). | Owner |
| D14 | Connecting a subscription | One easy step for every provider. The owner: "lmk when we ready to log into our subs easily". See [Connecting a subscription](#connecting-a-subscription). | Owner |
| D15 | How a Codex session trusts the front's loopback certificate | Codex is switched only for sessions whose launch environment names the front's certificate (`CODEX_CA_CERTIFICATE`): headless routes now; BB's Codex threads only once a supported way for BB to set that variable for its Codex launches is confirmed, never by a machine-wide environment change. Plain `http` on loopback is rejected: a program holding the port would receive the session's ChatGPT login. See [The pointer for Codex](#the-pointer-for-codex-as-built). | Coordinator, 2026-12-11 |
| Open | Idle subscriptions (2): a long-lived token held by looptender, or a spare that sometimes needs a person | For now the conservative choice: a spare that sometimes needs a person. looptender holds no long-lived token; an expired spare login is skipped and `router status` names the command that refreshes it (R7). Revisited after V7. | Coordinator, 2026-12-10 |

Later notes:

- 2026-11-24: V11 held at launch; the loopback certificate is now the default (see [Verification results](#verification-results)). D6 is kept above as it was decided.
- 2026-12-30: `router service install` and Studio set the front up with its certificate by default, and `router on` points sessions only at an `https` front.
- 2026-12-10: D5 carried out: the sentence from open question 4 is in AGENTS.md, in the same change as the first code that reads a Claude Code login from the macOS keychain.

## What is taken from sessionpipe's pool

The pool's mechanism is in use and was exercised in the lab, so where this design needs the same thing it does it the same way. "Lab" means observed with the pool 0.18.2 between a scripted client and a stand-in upstream; "source" means read, and relied on by the pool's users, but not seen with Claude Code itself.

| What | The pool's mechanism | Basis | Here |
|---|---|---|---|
| Pointing Claude Code at a local address | `ANTHROPIC_BASE_URL` in the `env` block of `settings.json`, read at session start | source | The same. |
| Keeping the client's first-party behaviour behind a custom address | `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1` in the same block | source | The same setting is part of the pointer, instead of hoping none is needed (V3 then checks that nothing else differs). |
| Using another subscription for one request | Replace the request's `Authorization` with that subscription's access token | lab | The same. |
| Saying which account a request is for | Rewrite the account part of the body's `metadata.user_id` to the serving account, keeping the session part | lab | **Adopted, replacing the earlier "the front never changes a body".** With another subscription's token and the home account's id, a request names two accounts; the rewrite makes it name the one that serves it. It is the only change the front makes to a body, it is made only on a routed request, and the account id is read with the token and kept in memory only. The catalog still stores no identity. The limits on it are under [Hard rules](#hard-rules). |
| Knowing a subscription's room | The `anthropic-ratelimit-unified-*` headers of each answer, passed through to the client | lab | The same, as the first source. |
| Stickiness | The session id in `metadata.user_id` | lab | The same. |
| A limit answer before the first byte | One retry on the next account; none after the first byte | lab | The same, plus a visible count when the retry also fails. |
| Refusing dangerous paths | No key-making, sign-in or billing paths through the proxy | source | The same idea, narrowed to paths that mint a credential (V16). |

**What stays different, because it is the point:**

- The session's own login is not replaced: the pointer sets no token, so every request can go on unchanged when anything of ours fails. This rests on V1.
- The front and the router are separate; the front fails open and holds the streams.
- looptender does not refresh, store or import logins. The pool holds every account's refresh token.
- A server error never moves a conversation; a move at the soft threshold waits for a cold point.

## If the session's own login does not reach the front

This is the design if V1 is false: Claude Code, pointed at a custom address with no token set, does not send its subscription login there. Then the pointer has to be the pool's, and the first rule has to change. It is written now so that a "false" does not stop the work.

**The pointer** becomes: the base URL, the first-party setting, and `ANTHROPIC_AUTH_TOKEN` set to the client secret. The secret then travels as the request's bearer (no custom header is needed), and the client stops using its own login for requests, as under the pool.

**What follows from that:**

- Every request needs a credential from us, including one for the session's home subscription. "Forward unchanged" no longer exists.
- Nobody refreshes the home subscription's login any more, because the client has stopped using it. The idle-subscription problem then applies to every subscription, so reading the official store is not enough. Each subscription needs a long-lived token made by the official tool and kept by looptender in the system's secret store (the option left open in D-Open). That is a decision for the owner at that point, since looptender would hold credentials.
- The front must be able to serve without the router. At start, and again before expiry, it is given each client's home token and keeps it in memory; if the router has never answered, it reads its own clients' home tokens from the secret store itself. That one read-only reader is the only addition to the front.

**What replaces the first rule:** "A pointed session survives everything that stops sessionpipe's pool except the loss of the front, or of the home tokens the front holds." Concretely:

| Situation | Session |
|---|---|
| Router down, crashed mid-stream, restarting, state lost | Nothing visible: the front serves every request on the client's home subscription with the token it holds. |
| The front cannot get a home token (secret store unreadable, token revoked) | A 503 the client retries, never a 401, and the pointer check removes the pointer after 30 s so new sessions use their own login again. The person is told which subscription and why. |
| Front down | As in the main design: the held socket, the restart, then the pointer check. |
| All subscriptions full | The provider's own answer for the home subscription. |

**What is lost compared with the main design**, and said to the person at `router on`:

- A pointed session depends on the front holding a valid token; its own login is no longer a fallback.
- Whatever the client does only with its own login behaves as it does under the pool.
- looptender holds long-lived tokens.
- Losing the home tokens the front holds (the secret store unreadable when a token must be read again, a token revoked) stops a pointed session, where in the main design it would go on with its own login.
- `router off` is no longer "off at once, without a restart". A running pointed session has no login of its own in its requests, so the front has to keep serving it on its home token until that session ends; only sessions started after `router off` are back on their own login. `router off` says how many sessions are still being served and that the front stays until they end.

Everything else is unchanged: two processes, streams held by the front, the routing rules, the modes, the pointer check, the surfaces. In the code, the front's "own" decision becomes "the home token" and the secret is read from the bearer instead of a header.

## What the person sees

To a person this is one switch: **switch subscriptions at a limit, on or off**. It is off until turned on.

- **On:** `looptender router on`. **Off:** `looptender router off`. The same switch is on Studio's Accounts page; the menu follows.
- **What "on" needs first:** at least two connected subscriptions of one provider ([Connecting a subscription](#connecting-a-subscription)), and the background service. Missing subscriptions: `router on` and the switch say which, and change nothing. A missing or broken service: the Studio switch installs or repairs it as the first step of the same reviewed action; `router on` in a terminal names `router service install` and changes nothing.
- **How it is done is chosen once, in setup, not each time.** The three mechanisms below (looptender's own router, sessionpipe's pool, or nothing) stay underneath. `router on` uses looptender's own unless setup recorded the pool.
- **When it takes effect:**
  - A session started after `router on` is covered.
  - A session that was already running may be covered from its next turn: a running session was seen to follow a change of the base URL in its settings file (V15). But the trust entry for the loopback certificate may be read only when a client starts (V11 was tested at launch only), in which case a running session pointed at the front would fail its handshake. So `router on` does not rely on it: it says how many sessions were already running and that they are covered after a restart, and the front's count of failed handshakes ([The loopback certificate](#the-loopback-certificate)) tells the pointer check if pointing them did harm.
  - `router off` takes effect at once: the front stops routing and forwards everything on the session's own login. It then **rewrites** the pointer, in one write: the address becomes the provider's own, and the extra-headers variable is changed to a value without the client secret. The keys are removed only later. Change, not removal, because a running session was seen to follow a change of the address and of the headers variable but to keep the old address when its key was removed (V15). In the same moment the client secret is rotated, so a copy that any session still sends is already dead: without this, a session back on the provider's own address would send the secret to the provider on every request, which the design forbids. Sessions started after the removal do not touch looptender at all. Whether a session pointed at the provider's own address by this setting behaves exactly like one with no setting is not verified.
- **One line everywhere.** `status`, the panel and the menu each say, in one line: whether switching is on, which subscription this loop is on, and the last switch with its reason. For example: "Subscription switching: on. This loop: spare. Last switch 11:45, main to spare: weekly limit on main, back after Friday 04:00."

**What happens at a limit, in order.** The switch covers the first step. The later steps already exist and each keeps its own opt-in; the switch does not turn them on.

| Step | When | What happens | What the person is told |
|---|---|---|---|
| 1 | A usage window is full on the subscription a conversation is on, and another subscription of the same provider has room | The conversation continues on that one (this design) | "Moved to <label>: <which limit> on <label>, back after <time>." |
| 2 | Every subscription of that provider is full for the model in use, and model step-down is turned on for the loop (#512) | The conversation steps down to the next model, on the subscription with room for it | "All subscriptions are at the <model> limit. Stepped down to <model> until <time>." If step-down is off: "Step-down is off; `looptender model-step` turns it on." The router relies on this step only once #512's open review findings about a step back that was not confirmed are settled. |
| 3 | Nothing of that provider can serve, and a takeover to another provider is armed | A new conversation on the other provider takes over, with a brief | The existing takeover text, plus "every <provider> subscription is at its limit until <time>". If none is armed: the command that arms one. |
| 4 | None of the above | The loop waits for the earliest reset | "All <n> subscriptions are at a limit; the first to have room is <label> at <time>." |

A refusal or a restriction is not a limit and starts none of these steps.

## Connecting a subscription

The switch is only as useful as it is easy to give it a second subscription. Today that takes a person knowing which variable to set for which tool. This part reads no token and does not depend on the router; it is useful by itself for the manual switch.

**What exists and is built on:** the accounts catalog (`looptender accounts add|list|check|usage`), and the panel's **Connect another Claude account** and **Connect another Codex account**, which make a private directory and run the provider's own sign-in in it.

**One command**, and later one button:

```
looptender accounts connect --provider claude-code --label spare
```

1. It makes a new private directory for that login (mode `0700`, under looptender's own configuration directory, never one a session already uses).
2. It runs the provider's **official** sign-in for that directory. The person signs in in their browser. looptender never sees, asks for or copies the credential.
3. It asks the official tool whether the sign-in worked.
4. It checks that the new login is not one already connected, by comparing the keyed login fingerprint from PR #498 (never the identity itself). If it is the same account, it says so plainly: "This is the same account as <label>, so it adds no second quota. Kept nothing." and removes the entry it was about to add.
5. It adds the entry to the catalog under the label, and to the router's set if switching is on. A Codex login is not added to the set by `connect`: it joins by `looptender router account add`, and only a login kept in `auth.json` is read (X7).

- **`looptender accounts disconnect --label spare`** takes the entry out of the catalog and the router's set and prints the official tool's own sign-out command for that directory. It does not sign out or delete the directory by itself.
- **`looptender accounts list`** shows, per subscription: provider, label, whether the login still works, and its usage windows with their age.
- **Per provider:** Claude Code and Codex each allow a login directory of their own (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`), so both can be connected this way. Antigravity documents no separate login directory, so a second Antigravity account cannot be connected beside the first; `connect` says so instead of pretending (see [Providers](#providers)).
- **The engineering rule** that looptender never logs in stands as it does for the panel's Connect: looptender starts the official tool at a person's explicit command, and the person signs in.

## Three modes, chosen per machine

These are how the one switch is carried out, not something a person operates day to day. The owner's requirement: looptender must be able to turn its own router off and use sessionpipe's pool instead. So there is one setting per machine with three values, chosen once in setup (`looptender router mode <own|sessionpipe|off>`) and shown in `status` and `doctor`. `router on` and `router off` move between the chosen mechanism and `off`.

| Mode | Who switches subscriptions | What looptender does |
|---|---|---|
| **`own`** | looptender's router | Everything in this document. |
| **`sessionpipe`** | sessionpipe's pool | Runs no front and no router and writes no pointer. Reads the pool, read-only, and reports it as it would report its own data. |
| **`off`** (the default) | Nobody | Today's behaviour: which limit, which account, the login command, the burn warning, an armed takeover to another provider. |

### Mode `sessionpipe`

- **Detection, read-only.** `sessionpipe pool --json` under a time limit (on, port, listening, accounts with status, room, windows and resets), plus reading whether the configuration directory's settings name the pool's port. looptender never runs `pool on`, `add`, `off` or `rotate`, never edits what the pool wrote, and reads none of its secrets.
- **Shown as our own data would be.** The pool's accounts, the one new sessions get now, each one's room and reset, in `status`, the panel's Accounts view and the menu. Each line says "from sessionpipe's pool" and the reading's age.
- **The pool's exhaustion is the real limit.** One pooled account at its limit is not the loop's limit: no limit wait, no takeover and no model step-down while the pool reports room. When every account is limited, the loop waits until the earliest time the pool gives.
- **Switches.** The pool does not report which account serves a given session ([source]), so looptender can say "the pool's current account changed from <label> to <label>", not "this conversation moved". Saying more needs a small upstream change in sessionpipe.
- **The known failure, said plainly.** `doctor` and `router status` carry a standing line: "In this mode, if sessionpipe's daemon stops, every session pointed at the pool cannot connect. looptender cannot route around that." A check that finds the pool on, settings pointing at it and nothing listening raises the notice `pool_down` with the affected directories and sessionpipe's own command to start it. looptender does not start it, and does not edit the settings sessionpipe wrote.
- **Never fighting it.** In this mode looptender's pointer check is off, its front is not registered as a service, and it never writes a base URL anywhere.

**What "use sessionpipe for the adapter" means per target:**

- **BB targets:** a BB conversation is switched by the pool only if the pool covers the directory BB uses, which the pool does not discover by itself ([source], S14). `doctor` says whether that directory's settings name the pool and, if not, the command the person would run. looptender then supervises as today and applies the three decision changes above.
- **Headless targets** (`adapter: claude`): the agent looptender launches reads the same settings, so it is pooled when its directory is. A route's own `account_dir` still selects the directory; inside a pooled directory the pool, not the route's `account`, decides the subscription, and `status` says so instead of naming the route's account as the one in use. Account fallbacks between two pooled directories are skipped as pointless, with the reason shown.
- **The sessionpipe target** (`adapter: sessionpipe`, observe-only): nothing changes in what looptender may do; it still never sends, wakes or stops. It gains the pool's readings as context on the observed loop ("this session's agent is behind sessionpipe's pool; N accounts, room until <time>"), which today's tier-0 file cannot give. It does not become a way to control the session.

### Switching modes safely

Three properties hold across every change of mode:

1. **Settings always point somewhere that works.** Leaving `own` uses the uninstall order (R12): remove our pointer first, keep the front as a pass-through until no session uses it, then remove the service. The mode is recorded as changed only after the pointer is confirmed gone from every file we wrote.
2. **Never chained, never both.** For one configuration directory there is at most one base URL, so two proxies cannot both be active; the danger is one being pointed at the other, or one overwriting the other.
   - Entering `own`: if a directory's settings already carry a base URL or token we did not write (the pool's, or any other local proxy's), `router on` refuses that directory, names what it found, and changes nothing. It never points our front at another proxy as its upstream; the front's upstream host is fixed.
   - Entering `sessionpipe`: refused while our pointer is still present in any settings file or any session is still using our front; the command says which, and to run `router mode off` first and wait. looptender does not turn the pool on; the person does, afterwards.
   - The pool behaves the same way in the other direction: it skips and reports a settings file whose base URL someone else set ([source]).
3. **The other one enabled by hand is detected.** Every check compares the recorded mode with what the settings and the two listeners actually show:

| Recorded mode | Found | looptender does | The person is told |
|---|---|---|---|
| `own` | A directory's base URL now names the pool or another proxy | Stops routing for that directory (the front passes through anything still arriving); does not rewrite the setting | "<directory> was pointed at <what> outside looptender. It is no longer routed by looptender. Choose: `router mode sessionpipe`, or remove that setting and run `router on`." |
| `own` | The pool is on for other directories | Nothing; they are not ours | One line in `router status` |
| `sessionpipe` | Our pointer in a settings file (an old build, a restore from backup) | Removes our own pointer after confirming the front is not serving it, never touching the pool's | "Removed a leftover looptender router setting from <directory>." |
| `sessionpipe` | The pool is off or has no accounts | Nothing | "Mode is sessionpipe but its pool is off: nothing is switching subscriptions." |
| `off` | The pool is on and covers a supervised directory | Reads it as in mode `sessionpipe` so limits are not misread, without changing the recorded mode | On every `status` and every check, not once: "sessionpipe's pool is switching subscriptions for <directory>, and looptender's limit decisions follow it although the mode is off. Set `router mode sessionpipe` to make that the stated mode." |
| `off` | Our pointer present | As the `sessionpipe` row | The same |

Mode `sessionpipe` and the detection rows need no credential and no listener, so they can be built independently of the router itself; they are phase 2a in the plan.

## The failure model

### How sessionpipe's pool fails

Two inputs: its source, and an isolated lab that ran version 0.18.2 against a stand-in upstream with made-up accounts and broke it on purpose (20 of 21 cases; disk full was not run). "Our answer" points at the row or section of this design that deals with it.

| # | Situation | What a session gets | Basis | Our answer |
|---|---|---|---|---|
| S1 | Its daemon is not running while the pool is on | "connection refused" on every request, at once, until a person acts | [observed] | R1: invisible. The session's own login is in every request and the front forwards it. |
| S2 | A crash leaves `settings.json` naming the dead proxy | Every new and running session refused; only the pool's off command or a daemon start recovers, and a person must run it | [observed] | R6, R11: the pointer check runs in every looptender process, not in the router. |
| S3 | Daemon killed, or stopped politely, while a response is streaming | A 200 that ends early. A polite stop does not drain either. | [observed] | R2: the router is not in the byte path. R5 and [Stopping](#stopping-and-draining): the front drains. |
| S4 | The upstream drops a stream midway | A truncated 200; the pool's log records it as a success | [observed] | R23: the cut is passed on as a broken connection, never as a clean end, and counted as a failure. |
| S5 | The upstream hangs | The client hangs for as long as it is willing to (45 s in the lab): the pool has no time limit | [observed] | R24: bounded connect, first-byte and idle times. |
| S6 | Its port is taken at start | The pool moves to another port and rewrites settings. Sessions already running keep the old port, and their bearer is sent to whatever program now holds it. | [observed] | R25: the port never moves under running sessions; see the security review. This matters more for us, because what travels is the session's real login. |
| S7 | Its secrets file is missing | 401 "unknown bearer", which a client may treat as "sign in again" | [observed] | Rule: the front never answers 401. An internal failure becomes pass-through, or a 503 the client retries. |
| S8 | Its secrets store cannot be read (corrupt file, locked keychain) | 503 with a retry, for every session, although each session's own login might still work | [observed] for the file, [source] for the keychain | R14: own login. |
| S9 | A 429 before the first byte | Retried once on the next account, about 5 ms later. Only once, and never after the first byte; when the retry also fails nothing says so. | [observed] | Kept: one retry, never after the first byte. Added: an exhausted retry is counted and shown (R10). |
| S10 | Two new sessions arrive together while an account is about to cross the threshold | Both land on it, because its numbers arrive only with the answers | [observed] | [Routing](#routing): headroom is reserved for conversations placed since the last reading. |
| S11 | The state file is corrupt at start | It starts; pins and holds are reset; nothing is logged | [observed] | R21: started fresh, said so, file kept aside. |
| S12 | A 401 on an account | The pool refreshes that account's token itself and retries; with a fresh token it rests the account 60 s and moves on | [observed] | R8: we never refresh. Read the store again once, else the session's own login. |
| S13 | A 5xx | Passed through; the account rests 60 s, which moves its sessions to another account if one has room | [observed] pass-through, [source] the move | R18: a 5xx never causes a switch. It is counted per subscription. |
| S14 | Every account is full | The upstream's 429 when an account can still be asked; otherwise the pool's own 429 text | [observed], [source] | R10: always the provider's own answer for the session's own login. |
| S15 | Turning the pool on with no daemon installs a service as a side effect | A settings command that also registers a background job | [observed] | `router on` refuses until `router service install` has been run and the front answers. The Studio switch may install or repair the service, but only as a step its review names (what runs, where it listens, that it outlives BB and Studio), confirmed by a person; nothing is registered at prepare, and a confirm whose review did not name the install asks for a review again. |
| S16 | The pool's listener lives inside a daemon that exits if an unrelated control socket cannot be bound | Pool on, nothing listening | [observed] | The front is its own process and shares no fate with the router or any other part of looptender. |
| S17 | Rotating the pool's bearer | Sessions holding the old one fail after 10 minutes | [source] | A client secret stays valid until its sessions end; an unknown secret is passed through, not refused. |
| S18 | The session's own login is replaced by the pool's bearer | Nothing to fall back to: a single point of failure by construction | [source] | The pointer sets no token. |
| S19 | It holds every account's refresh token and refreshes them itself | A second holder of each login; a refresh race with the official tool can sign a directory out [unverified] | [observed] that it refreshes | [Credentials](#credentials): the official tool refreshes. |
| S20 | The next account's plan lacks the model in use | The upstream's error passes through; the pin stays | [source] | R19. |
| S21 | A switch at 98% happens on the next request, mid-turn | No extra latency, but a full-price prompt on the new account [unverified: not observable with a stand-in] | [observed] timing | Soft threshold and cold points. |
| S22 | Config directories outside the home directory's `.claude*` names are not found | BB's directory is not pooled unless the person runs the command with a variable set | [source] | Directories come from the accounts catalog, never from scanning. |
| S23 | Request metadata is rewritten to name the serving account | Nothing visible; the request names the account that serves it | [observed] | Not a failure: adopted (D2). |

### How ours could fail, what the session experiences, and what the person is told

"Own login" means the request is forwarded unchanged on the login the session started with.

| # | Situation | A running session | The person is told |
|---|---|---|---|
| R1 | Router not running (never started, stopped, crashed) | Nothing visible. When the private channel refuses the connection (nobody is there), the front knows at once, forwards on the session's own login, and asks again only every 5 s. Conversations it already holds a decision for keep it until that subscription's token expires. | Notice `router_down`: "The router is not running; N sessions are on their own login. `looptender router start`". Status, doctor, panel, menu. |
| R2 | Router crashes while a response is streaming | Nothing. The front holds the stream. | As R1. |
| R3 | Router restarting during an install or upgrade | As R1 for the seconds it takes. Conversation-to-subscription pins are on disk, so each conversation returns to the subscription it was on. | Nothing unless it stays down longer than a minute. |
| R4 | Front crashes or is killed | In-flight streams through it are cut: the session sees a broken response and retries it by itself [unverified]. New requests: where the operating system holds the listening socket (launchd, systemd), the connection is accepted and waits for the restarted front, typically well under a second. Elsewhere, connections are refused until the service manager restarts it. | Notice `router_front_restarted` if it restarts more than twice in ten minutes, with the count. |
| R5 | Front replaced during an upgrade | The front is replaced only when its protocol number changed, which is rare, and then **at an idle moment**: the installer asks the running front whether any stream is open and restarts it at the first moment none is, waiting up to 24 h. Until then the old front does not understand the new router and treats it as absent, so requests go on their own login. The restart itself is a pause on a held socket (macOS, Linux) or a short refusal (elsewhere). If no idle moment comes in 24 h, the front is restarted with a 4 s drain and whatever is still open is cut. An earlier draft promised a handover in which the old front finishes its streams while a new one accepts; with the listening socket owned by the service manager's job that needs passing descriptors between processes outside the job, and it is not worth it for an event this rare. | Nothing in the normal case. "The router front is waiting for an idle moment to upgrade; routing is paused" after 10 minutes. If streams were cut: how many. |
| R6 | Front not running and not restartable (service removed, binary deleted by hand, port taken by another program) | Running sessions get "connection refused": this is the one case rule 2 cannot cover. Its real size is small if the repair is done the right way: a running session follows a change of the address in its settings file on its next turn, but keeps the old address when the key is removed (V15). So the pointer check repairs by rewriting the pointer to the provider's own address, and running sessions then return to the provider directly, as new ones do. What remains is the time until the check runs, and any session that does not re-read its settings (interactive sessions and other builds have not been checked). | Every looptender process that runs (supervisors, the menu, any command) checks the pointer. If the front does not answer for 30 s: it rewrites the pointer to the provider's own address, so running and new sessions go direct, and raises `router_front_gone`: "N running sessions point at a router front that is not running. Start it with `looptender router start`, or restart those sessions." See [Fail-open](#fail-open-concretely). |
| R7 | A subscription's access token has expired and nothing refreshed it | Nothing. That subscription is skipped; requests go to the next one with room, or the session's own login. | Notice `router_login_stale`: "<label>: its login has not been refreshed since <time>. Run `<the official tool's command>` in <directory>." |
| R8 | The provider rejects a routed subscription's token (401) | Before any byte reached the session: the front sends the request again once, unchanged, on the session's own login. The 401 never reaches the session, so the session never refreshes its own login because of a borrowed one. | `router_login_stale` for that subscription, which is no longer lent until a person runs `router retry`; its own sessions keep using it. |
| R9 | A subscription is restricted or refused (403, policy, a 401 or a 429) | **When it was lent:** before any byte reached the session, a 401, 403 or 429 is sent again once, unchanged, on the session's own login, and what that login answers reaches the session; the lender's refusal is recorded against the lender only. It is no longer lent after a 401, or after a 403 whose answer carries the provider's structured error (a JSON `error.type`); a 403 without that error (an edge or bot-challenge page) marks nothing, though the request is still sent once on the session's own login. **When it is the session's own:** the provider's answer passes through untouched, no other subscription is tried, and the session is never moved because of it; a 403 on the model request carrying the provider's structured error withholds that subscription from lending and keeps its own sessions on their own login even at a limit; any other 403 marks nothing. | "<label> was refused by the provider. looptender does not route around that; it is not lent until you clear it." |
| R10 | Every subscription is full | The provider's own limit answer for the session's own login passes through, exactly as without a router. The front never invents a limit message. | The existing `limit` notice, extended: "All N subscriptions are at a limit; the first to have room is <label> at <time>." The loop's limit wait uses that time. |
| R11 | Settings left pointing at a dead front after a crash | As R6. | As R6. |
| R12 | Uninstall | `looptender router off` rewrites the pointer to the provider's own address first, then keeps the front running as a plain pass-through until no session has used it for an hour, then removes the service. Running sessions never see a refusal. | `router off` says how many sessions still use the front and when it will go. |
| R13 | The binary is deleted without `router off` | On Unix the running front keeps working until logout or restart, on its own login. After that, R6 with nothing of ours left to repair it. | Only the provider tool's own connection error. This is the residual risk; see [the questions that were put to the owner](#questions-that-were-put-to-the-owner) for the "last act" option. |
| R14 | The login session is gone (as on the evening of 2026-11-23: new processes could not read the keychain or resolve names, running ones were fine) | The front and router are already running with tokens in memory, so routed requests continue until those tokens expire; after that, own login. As built on macOS this no longer holds when launchd ends the login domain: the front and router end with it and start again at the next login ([which launchd domain](#as-built-on-macos-which-launchd-domain)). A session whose own process has the same problem fails as it would without us. | "Cannot read the login for <label> right now" (never "signed out"), using the distinction from PR #508. No one is told to sign in again unless a login was actually read as absent. |
| R15 | Disk full | The front needs no disk. The router keeps deciding from memory and stops saving; a restart then loses pins made since the last save, which costs at most a prompt-cache miss per conversation. The pointer is never written when a write cannot be completed atomically. | The existing `disk` notice, plus "router state not saved since <time>". |
| R16 | Two users on one machine | Each user has their own front, port, client secrets, router and state directory. The private channel is per user. One user's front cannot be asked for another user's tokens. | Nothing. See the security review for a port taken over by another user. |
| R17 | The router's decision is slow (machine overloaded) | A conversation the front already holds a decision for is not affected: no question is asked. A first request waits up to the bound, which grows with observed delay to at most 500 ms, then goes on its own login. If that answer is a 429, the second decision may wait 2 s. Slow answers never stop the front from asking. | Counted; shown in `router status` as "decisions missed". |
| R18 | The provider is unreachable or answers 5xx/529 | The provider's answer passes through; with no connection at all, the front answers 502 and says so. No switch: an unclassified error never causes a move. | Nothing new. |
| R19 | The next subscription cannot use the model | The first such answer passes through once; the pair (subscription, model) is then skipped for that model. | "<label> does not offer <model>" on `router status`. |
| R20 | The home subscription itself is logged out | The session cannot start a request at all; that is the provider tool's own "not logged in". The router is not involved. | The existing account check. |
| R21 | State file damaged or from a newer version | The router starts with empty pins and the order from configuration, and keeps the unreadable file aside. | "Router state could not be read; started fresh. Kept as <name>." |
| R23 | The provider drops a stream midway | The front has already sent a 200, so it cannot change the status. It breaks the connection to the session instead of ending the response cleanly, so the session sees a transport error and applies its own retry, never a response that looks complete. Not retried by the front. | Counted as `stream_cut` against that subscription in `router status`. Never recorded as a success. |
| R24 | The provider hangs | Bounded: 10 s to connect and 15 min to the first response byte. Silence inside a stream is not bounded unless a bound is set: a client was seen to wait four minutes on a silent stream without giving up (V12), and how often the provider sends something is not known, so a bound of two minutes, as first written here, would cut a stream the client would still have waited for. The first-byte bound is deliberately above the client's own request limit (about 10 minutes by default [unverified, V6]), so the front never fails a request the client would still have waited for: a request that is slow to start, such as one that is not streamed and has a long answer, succeeds through the router exactly when it would without it. The bound exists only so that a connection the client has abandoned cannot stay open for ever. On expiry before the first byte: a 504 that names the router and the bound. Inside a stream: as R23. All are configurable; the first-byte bound may never be set below the client's. | Counted as `upstream_timeout`. |
| R25 | The front's port is taken by another program | The front never picks another port and never rewrites the pointer to a new one while sessions run. It keeps trying its own port. Sessions that connect meanwhile reach the other program: where the loopback certificate is in use the handshake fails and no login is sent; otherwise this is the leak the lab observed, limited by the pointer check. | `router_front_gone`, naming the cause: "port <n> is held by another program". The pointer check rewrites the pointer to the provider's own address at once in this case, without the 30 s wait. |
| R26 | A stale private-channel socket file is left by a kill | The router removes it at start after confirming nobody answers on it. The front treats a dead channel as R1. | Nothing. |
| R22 | Clock jumps | Holds and resets are compared against both wall time and the time they were set; a hold set "in the future" is cut to a minute. (Taken from sessionpipe's policy, which handles this well.) | Nothing. |

As built, R5 differs: the front is also replaced when its program changed, and install waits a shorter time ([Installing a new version](#installing-a-new-version-as-built)).

## Fail-open, concretely

### The path of one request

1. The front accepts the connection and checks `Host`, the path and the client secret, and removes the secret's header.
2. It reads the body into memory (up to 32 MiB) and takes two things from it: the model name and the conversation id. Nothing else is parsed or kept.
3. If it holds no decision for this conversation, it asks the router and waits up to the decision bound.
4. It forwards to the provider: with the named subscription's token, or unchanged.
5. **Before any byte has been sent to the session**, at most one more attempt is made, and it never goes on a second borrowed login. If a borrowed login is refused (a 401, a 403 or a 429 of any kind), the front reports the refusal against that subscription and sends the request again, unchanged, on the session's own login; whatever that answers reaches the session. A borrowed 5xx, or any other answer, reaches the session unchanged and is not sent again: a gateway error can come after the provider started the work, and a second send could run the turn twice. If the session's own login answers with its limit answer, the front asks the router once (waiting up to 2 s, because the request has failed already) and, if it names a subscription with room, tries there; if that borrowed attempt is refused too (401, 403 or 429), the session receives its own limit answer, never the lender's refusal; a 5xx from it reaches the session as it is. A refused borrow is recorded against the lender only. A session's own 401, 403 or 429 that is not a limit is passed on as it is and moves nothing. The provider did not run a refused request, so sending it again is safe. After the first byte, and after any connection error once the body was sent, nothing is retried by the front.
6. It streams the response. Rate-limit headers pass through, so Claude Code's own usage display shows the subscription that served the request.
7. It tells the router the outcome and forgets the request.

A request already in flight is never moved. If the router dies during step 6, nothing happens to it. If the front dies during step 6, the stream is cut and the session's own retry applies; no design that sits in the path can do better, which is why the front does so little.

### The decision bound

A fixed 150 ms would fail exactly when routing matters: on a heavily loaded machine every decision could miss it, and the session's own login, perhaps the one at its limit, would serve everything while a spare subscription sat idle. So:

- **Most requests ask nothing.** The front keeps the last decision for each conversation (the subscription, and its token until expiry). Only a conversation's first request, a request after the decision expired, and a retry ask the router. The router sees every outcome and replaces a held decision whenever its own answer changes (a threshold crossed, a cold point reached, a reset); a 429 or 401 drops it. With the router gone, a held decision lasts until its token expires.
- **The first wait adapts.** It starts at 150 ms and follows the router's recent answer times up to 500 ms.
- **The retry waits longer.** After the session's own limit answer before the first byte, up to 2 s. A refused borrow does not ask: it goes on the session's own login.
- **A slow router is still asked.** Only a refused channel (no router at all) makes the front stop asking, for 5 s at a time.
- **Misses are counted** and shown, with the load at the time, so "routing was skipped because the machine was overloaded" is visible rather than silent.

### What the front may answer by itself

A client acts on status codes, so the front's own answers are few and fixed:

- **Never 401 and never 429.** Those mean "sign in again" and "you are at a limit" to the client, and only the provider may say them.
- **403** for a guard failure (wrong `Host`, an `Origin` header, a refused path): these are not the client's requests.
- **503 with `Retry-After`** when the front itself cannot forward (out of connections, shutting down past its drain).
- **502** when no connection to the provider can be made.
- **504** for R24.
- Everything else is the provider's answer, unchanged.

Any internal failure that is not one of these becomes pass-through.

### Stopping and draining

- On a stop signal the front stops accepting, and finishes its open streams for up to 4 s before exiting when it runs as a service (`--drain 4s` in the service's command; an upgrade waits for an idle moment first, R5), 20 s when it was started by hand, 60 s for `looptender router stop` (`--now` skips it). It says how many streams it waited for and how many it cut.
- Connections arriving during the drain wait on the held socket (macOS, Linux) until the next front starts, and are refused briefly elsewhere. This is why the drain is short.
- The 4 s fit inside what the service managers allow before they kill a process: 5 s in the launchd job, which is also launchd's own default (observed on macOS 15 and 26.4), and 10 s in the systemd unit. So the front ends by itself and is not killed. They also fit inside the 6 s Studio has to put a service back after a failed repair, and the 10 s Looptender waits for `launchctl` or `systemctl`. A service set up before this has the old 20 s until it is installed again.
- The router stops at once; nothing depends on it.

### Alternatives compared

| Approach | Router down | Front down | In-flight request | Verdict |
|---|---|---|---|---|
| **A. One process that routes and forwards** (sessionpipe's shape) | Refused connections | same thing | Cut on any restart, including every upgrade | Rejected: this is the failure the owner named. |
| **B. A front that forwards, and goes direct when the router does not answer in a bound** | Invisible | Refused until restarted | Survives router restarts; cut only if the front dies | Adopted, with C for what it cannot cover. Needs the session's own login in each request to have somewhere to go; see the pointer. |
| **C. Supervisors rewrite the setting back to direct** | Does not help running sessions (the setting is read at start) | Helps new sessions only | Not affected | Adopted as the backstop for R6 and R11, not as the main mechanism. |
| **D. The operating system holds the listening socket** (launchd `Sockets`, a systemd `.socket` unit) | n/a | Connections wait instead of being refused while the front restarts | Not affected | Adopted where the system offers it. Not available on Windows or without a service manager; nothing depends on it. |
| **E. No listener: swap the login inside the directory** | n/a | n/a | n/a | Rejected earlier: copies credentials between stores, switches every session at once, needs restarts. |
| **F. No listener: a credential helper setting that prints another subscription's token** | n/a | n/a | n/a | Rejected: hands a credential to the client as if it were its own, cannot react to a limit before the request fails, and changes what kind of login the client believes it has [unverified]. |

So: **B + C + D**. B makes a dead router invisible. D shrinks a dead front to a pause on macOS and Linux. C limits a permanently dead front to the sessions already running, and tells the person about exactly those.

### The pointer check (C in detail)

- **Who runs it:** every supervisor on its normal check, the menu's heartbeat, `doctor`, and any `looptender router` command. It is a loopback request to the front's health path with a 1 s limit.
- **When it acts:** the pointer in a settings file names our front (our port and a secret we issued), and the front has not answered for 30 s, and one attempt to start it through the service manager has failed.
- **What it does:** rewrites the pointer in that settings file, in one write: the address becomes the provider's own and the extra-headers variable loses the client secret, both of which running sessions follow (V15). It rotates the client secret at the same moment, so nothing a session still sends is worth anything, and records what it changed so `router on` can issue a new pointer. The keys themselves are removed, restoring the bytes that were there before when the rest of the file is unchanged, once no session that read the pointer is left, or at `router off`.
- **It also acts on failed handshakes.** The front counts connections that fail the TLS handshake. Several from loopback with none succeeding means clients are pointed at the front and do not trust its certificate (a build where the trust entry does not take, or a running session that read the address but not the trust entry). The check treats that as "front unusable", exactly as a front that does not answer, and repairs the same way. It must not act on the count alone: any local program can open connections that fail a handshake and so raise it. The rule that un-points needs a second sign that sessions are really affected (no handshake completing while pointed sessions are known to be running, or the check's own connection through the client's trust settings failing), and the slice that builds the check must say which.
- **What it never does:** touch a base URL it did not write (other local proxies also live on loopback), touch any other setting, or restart a session.
- **Putting the pointer back** after a repair is automatic only once the front has answered continuously for 10 minutes; otherwise it waits for a person.

#### The pointer check, as built

It is built on macOS and Linux, with these differences from the text above:

- **Who runs it.** A supervisor's daemon starts it with each check and, while a front is silent, asks again every 5 seconds beside its other work. `looptender tick` does the same after its own check, for at most 45 seconds. The menu's heartbeat, `router retry` and `router account` each ask once and act on what the shared record says. **`doctor` and `router status` only report**, for everyone: they write no file, say when the front is silent or its port is held, and name `looptender router off` as the way to go direct now. This differs from the design above, which has `doctor` and any `looptender router` command run the repair; both are documented as read-only. `router on` refuses when the front does not answer, `router off` removes the pointer itself, and `router service` does not run the check. A dry run does not run it.
- **The 30 seconds** are kept in `pointer-check.json` in the router's directory, so separate processes share them. One answer clears them. Two failed answers more than two minutes apart, or a clock set back, start them again. The front is asked once more just before anything is written.
- **No attempt to start the front.** Looptender does not start or install anything here; launchd or systemd already restarts a registered front, and the 30 seconds leave time for that.
- **What counts as not answering:** a refused connection, no complete answer within 1 second, or a connection that ends without one. An answer over HTTP that is not the front's, or a TLS certificate other than the one the pointer names, counts as another program holding the port, and the pointer is rewritten at once (R25). Any other failure, such as a sandbox that blocks the connection or a certificate file that cannot be read, is uncertain: it changes nothing, is reported, and starts the 30 seconds again.
- **Failed handshakes.** The second sign asked for above is the check's own connection, made with the certificate file the pointer names. The front's count of failed handshakes is not used.
- **What it writes.** Only the address and Looptender's own header line of a pointer it recorded, with the secret rotated. The file is compared again just before it is replaced; a file that changed, is a link, cannot be read, or carries another address or secret is left and named. If the pointer state cannot be saved, the settings file is put back. `router on`, `router off` and the check take one lock, so two never write at once.
- **In an agent's session** (`BB_THREAD_ID` or the supervised-loop variable set) `router retry`, `router account` and the menu's heartbeat change no pointer. This is a cooperative check. Supervisors are not agents and run it wherever they were started.
- **What the person is told.** `router status` names each file, since when and why, and the `router on` command that points it at the router again. `doctor`, the panel's notices (`router_front_gone`) and Studio's switch say that sessions go direct and are not switched.
- **Putting the pointer back is not automatic.** It always waits for a person: `router on`, or the switch turned off and on.

Codex reads its profile when it starts; whether a running Codex session follows the rewrite is not verified. Nothing here has been run against a real front, a real service or a real login.

## Keeping it alive

The commands `looptender router front` and `looptender router run` are the product. Registration with a service manager is a thin helper around them (`looptender router service install|remove|status`), following the existing `looptender service` code. Studio's switch calls the same install when the service is missing or broken ([Turning it on, as built](#turning-it-on-as-built)). As built, launchd or systemd holds the front's port ([Who holds the port](#who-holds-the-port-as-built)), and the front is also kept running (`KeepAlive`, or `Restart=always`).

| | Front | Router |
|---|---|---|
| **macOS** | A launchd job with a `Sockets` entry for the loopback port, so launchd holds the socket and starts the front on demand and at login. Same launchd domain as loop services, the login domain, so it outlives BB but not a logout ([As built on macOS](#as-built-on-macos-which-launchd-domain)). | A launchd job with `KeepAlive`. |
| **Linux** | A systemd user `.socket` unit plus a `.service`. Surviving logout needs lingering, which is the person's setting; `router service status` says whether it is on, and never turns it on. | A systemd user service with `Restart=always`. |
| **Windows** | A per-user scheduled task at logon with restart on failure, as proposed in [windows-services.md](../windows-services.md). No socket holding: a front restart is a short refusal that the client's own retry covers [unverified]. looptender has no Windows service code today, so this is new work. | The same kind of task. |
| **Anything else** (containers, other init systems) | Run the two commands under whatever supervises processes there. `router status` reports them by answering, not by how they were started. | |

### Who holds the port, as built

`looptender router service install`, and Studio's install or repair, have the service manager open `127.0.0.1:<port>` and hand the listening socket to the front. No other program can open the port while the service is loaded, also while the front is down or keeps failing.

- **macOS.** The front's job has a `Sockets` entry. The front asks for the socket with `launch_activate_socket`, called without cgo.
- **Linux.** A `looptender-router-front-<id>.socket` unit beside the front's service, which requires it. Start limits are off for both, because a limit reached would put the socket unit in a failed state and free the port; the service still waits 5 seconds between starts.
- **The front** is started with `--held-port`. It takes exactly one listening socket, on `127.0.0.1` and its own port. If there is none, or another one, it exits with an error and never opens the port itself. Started by hand without that option, it opens the port as before.
- **While the front is down,** new connections wait for the next front instead of being refused. launchd can take up to 30 seconds to start it again, systemd about 5. The pointer check still counts a front that does not answer within a second as not answering, so a supervisor or the menu sends sessions direct after 30 seconds. With neither running, a session waits until its own time limit, where it used to fail at once.
- **`router service status`** says who holds the port (`portHeldBy` in `--json`):
  - `service_manager`. On Linux systemd says that the socket unit is listening. launchd offers no stable way to ask, so on macOS this router's own front says it, in its answer over its own certificate (`heldPort` on the health path).
  - `front`: the front opened the port itself, in a service set up by an earlier version or started by hand.
  - `other_program`: on Linux, the socket unit is not listening and something else is.
  - `nobody`: the service is loaded but the port is not open. Status gives the command that sets it up again.
  - `unknown`: nothing above can be shown, for example on macOS while the front does not answer.
- **After an install,** the command checks who holds the port. When nobody does, or on Linux another program does, the install fails, stops the services and says what to do. When systemd cannot be asked, it says that the holder is unknown and does not fail. On macOS the check can only see that something listens.
- **Install.** If another program holds the port, install names the port and changes nothing. Otherwise it stops the old front, waits up to 10 seconds for the port, and has the service manager open it. If it does not come free, install fails, leaves the services stopped and says so. On macOS the port counts as free when it refuses connections, so a program that listens on every address counts as holding it, and a session's half-closed connection to the old front, which can keep Looptender from opening the port for up to about a minute, does not. While launchd holds the port, a program on every address cannot be seen; install finds it after it has stopped the services.
- **A service from an earlier version** keeps working and keeps opening the port itself until a person installs it again or turns switching on in Studio (off and on again when it is on), whose review shows the repair.
- **When the port is not held.** Any program on the computer can open the port at these times, and the certificate is what sessions rely on:
  - for a moment during every install on macOS, also one that changes nothing;
  - for a moment during an install over a service from an earlier version, and during a repair in Studio. On Linux, a later install that changes only the front keeps the port held;
  - after an install that failed and left the services stopped, until someone installs again;
  - before the service is loaded, after it is removed or unloaded, and after a logout where the service does not outlive one. A program of the same user that may control its services can unload it.
- **What the free-port check cannot see.** On Linux, a program that has the port but does not listen is found only when systemd fails to open it, after the front was stopped. On macOS, a packet filter that refuses connections to the port makes it count as free.
- **Not checked.** A restart, a logout and a login of a real machine with this setup, on macOS or Linux.

### Whose front answers on the port

A front answering on this router's port is not proof that it is this router's: another router folder, for example one left from a trial, can have a front on the same port. Then this folder's own front cannot start, launchd still lists it as loaded, and this folder's router still answers on its private socket. Sessions pointed at that port refuse it, because it serves another certificate.

- **What proves it.** The front's certificate, whose key is in this router folder and readable by this user only. Looptender accepts a front as this folder's only when the connection is made with that certificate, and pointed sessions trust that certificate for the front's address, so they refuse any other program there before a request is sent. A front served without TLS is never accepted as this folder's. Before using `front-cert.pem`, every check compares it with the certificate kept beside the key in `front-key.pem`. When they differ, or `front-key.pem` is missing, cannot be read or can be read by others, the front is not accepted, and the pointer check sends sessions direct. Installing the service again starts the front again, which makes the file again. A front that v0.6.0 or earlier started with `--tls` never wrote that file, so it is not accepted until then.
- **How a front says which folder it serves.** Its answer on the health path carries `folder`, next to the protocol number and the count of open requests: 16 hexadecimal digits, a digest of the folder's device and inode numbers. It also carries `heldPort` when the service manager handed the front its port. The front works the digest out for each answer and Looptender works it out for its own folder, so nothing is stored and a folder that was deleted and made again is a different one. It is not made from the path, the user name, an account or a credential. The health path had nothing to compare before, and the folder keeps no record of the front's process or start time.
- **What the digest is for.** Only for naming the problem: a front without TLS that gives another folder's digest is reported as a router of another router folder. Any program can read the digest, so it never makes a front count as this folder's.
- **Where it is applied:** Studio's switch (its problems while switching is on, the review, and the wait after an install or repair), `router on`, `router status`, `router service status` (`frontPort` in `--json`: `own`, `other_folder`, `unknown`, `no_certificate`, `unproven`, `not_answering` or `other_program`) and `doctor`.
- **What happens.** For another folder's front, the reports say so and what a person can do: stop that router, or give this one a free port. Looptender cannot name the folder. `router on` and Studio refuse, and Studio installs or repairs nothing. An unknown front is reported as unknown with the command that restarts it; `router on` refuses, and Studio offers the repair, which restarts both processes on macOS and Linux.
- **A front with another certificate.** It is reported as a port held by another program, or serving a certificate pointed sessions do not trust. Sessions refuse it, so the pointer check that supervisors and the menu run sends them direct at once.
- **A service set up without TLS.** `router status`, `router service status`, `doctor` and Studio say so. Settings an earlier version pointed at it over `http` are sent direct by the first pointer check that a supervisor or the menu runs, as for a front with another certificate, without asking the front; their sessions are not switched until a person moves the service. Until that first check after an upgrade, a session an earlier version pointed still uses the old address. Nothing changes the service by itself: `router on` refuses, and `router service install` refuses while settings are still pointed at it. A person moves it by turning switching off and on again in Studio, whose review shows the repair, or with `looptender router off`, `looptender router service install` and `looptender router on`. A session that was running all along can keep the old `http` address after `router off`. The front no longer answers that, so its turn fails with "API Error: Connection dropped (ECONNRESET). Check the gateway set in ANTHROPIC_BASE_URL, then try again." Nothing is forwarded, and it works again on its next turn once switching is on, or after a restart (seen with Claude Code 2.1.354 against a stand-in).
- **What does not change.** `router on` with `--front-url` or `--allow-unstarted` does not ask the front.

### As built on macOS: which launchd domain

The router and the front are registered in the login domain, `gui/<uid>`, with no `LimitLoadToSessionType`, as loop services are.

**What is documented.** `launchctl(1)` says a user domain may exist without a logged-in user, that the `gui` and `user` domains have discrete sets of services, and that `Background` agents may be loaded independently of a GUI login. Apple's TN2083 says a job without `LimitLoadToSessionType` counts as `Aqua`, and that an array of types gives independent instances. No page found says whether a `Background` agent in `~/Library/LaunchAgents` is loaded at login or after a restart.

**What was observed**, on one Mac (macOS 26.4, 2026-12-23) after a restart and a login:

- launchd created `user/<uid>`, loaded agents into it, then did the same for `gui/<uid>`. No label was in both.
- Every `Background` agent found in `user/<uid>` came from `/System/Library/LaunchAgents`. The one `Background` agent in `~/Library/LaunchAgents`, the Telegram poller's, was in neither domain.
- System agents that list both `Aqua` and `Background` were in `user/<uid>` only; for one of them launchd logged that the login domain refused the second copy. So a list that adds `Aqua` to `Background` is not a safe fix: nothing shows where launchd would put such an agent from `~/Library/LaunchAgents`.
- Loop services, which set no type, were back in `gui/<uid>`.

**What is lost.** Earlier versions used `user/<uid>` with `Background` so that losing the login session would not end the router. In the login domain a logout, or a lost login session, ends the router and the front until the next login at the Mac's own screen. BB and loop services end then too; a session started another way, for example over SSH, does not. `router service install` refuses, and changes nothing, when the user is not logged in at the screen.

**While the front is not running, pointed sessions break until the pointer check sends them direct.** Their settings name the front's address, so each request gets "connection refused", or waits where the service manager holds the port ([Who holds the port](#who-holds-the-port-as-built)). Claude Code was seen to retry that for about three minutes (V6). The [pointer check](#the-pointer-check-as-built) sends them direct after 30 seconds, but only while a supervisor, the menu or a command that runs it is there to do so. Otherwise the way out is `looptender router service install`, or `looptender router off`.

**An install from an earlier version.** `router service status`, `router status` and `doctor` say when the service is "installed but not loaded, for example after a restart", or was loaded by an earlier version and is not expected to load again, and give the one `looptender router service install` command, with the recorded settings, that fixes it. In `--json` the second state is `loaded_until_restart`. Install removes both copies in the old domain and checks that they are gone before it starts anything; if one stays, it puts the old files back and starts nothing, so two copies never run. Turning switching on in Studio treats a service from an earlier version as one to repair, in the same reviewed step.

**Not verified:** a restart with the new property lists on a real Mac, and a running router moved from the old domain on a real Mac. Both are covered with a stand-in `launchctl` only.

### Installing a new version, as built

After `looptender router service install` both services run the installed program, except where the Linux points below say otherwise:

- **macOS.** Install unloads both jobs and loads them again, as before.
- **Linux.** Install restarts the router when its unit changed, or when the program it runs is not the installed one. That cuts nothing (R3). It restarts the front for a changed unit or an unusable key file at once, as before, and for a changed program only at an idle moment. When nothing changed, it restarts neither.
- **How a changed program is known.** Install compares the SHA-256 digest of the program each service is running, read through `/proc/<pid>/exe` for the process systemd names, with that of the installed file. That link leads to the program the process was started from, also after the file at its path was replaced or deleted. It needs no record from an earlier install and nothing from the running version. When it cannot be read, install leaves that service running, says so and gives the `systemctl --user restart` command.
- **The idle moment (R5).** Install asks the front how many requests are open and restarts it when there are none. It waits up to 30 seconds, not the 24 hours planned in R5, because a person is waiting for the command. If the front is busy, or slow to answer, for that long, it keeps running the earlier version. The install succeeds and says how many requests were open at the front's last answer. Run it again when no session is working. The front and router keep working together while their protocol number is the same; when it differs, sessions go on their own login until the front is replaced (R5).
- **A front that is not there** is restarted after those 30 seconds: every attempt to reach it was refused or reset. A connection that opens and then gets no answer in time does not count, because the held port accepts connections for a front that is only slow.
- **A request that never ends** keeps the front on the earlier version. `systemctl --user restart <front unit>` replaces it anyway and cuts every request open through it; the sessions have to send them again. The install message names the unit.
- **A service set up with `--tls=false`** answers over plain HTTP, so the count is not proven to come from this front. A wrong answer can make install restart the front while requests are open, or leave the earlier version running; nothing else depends on it.
- **A slow restart.** Install gives systemd 30 seconds for each restart; the units allow 10 seconds to stop. If systemd has not confirmed a restart by then, install fails but stops nothing and puts nothing back: the new units stay, the port stays held, and sessions wait or use their own login until the service is back. The message gives the command to run if it does not come back.

**Checked by a live test on a hosted Linux runner only:** an install over v0.6.0, a new program at the same path, a front with an open request, and a router that takes longer than 10 seconds to stop. **Not checked under a real systemd:** a restart that systemd does not confirm within 30 seconds, and a front that is slow to answer. Tests with a stand-in service manager cover those.

## Credentials

### Where each login lives and who refreshes it

- **Each subscription has its own configuration directory**, created by a person: `CLAUDE_CONFIG_DIR=<directory> claude auth login`. These are the accounts catalog's `explicit_directory` entries (and `inherited` for the default directory).
- **The login stays in the store the official tool chose**: on macOS a keychain item named for the directory; elsewhere a credentials file inside the directory [unverified for current versions on Linux and Windows].
- **The official tool refreshes it.** The router never calls a token endpoint and never writes to any login store. A second party refreshing the same login can invalidate the first one's copy [unverified], which would sign a directory out; not refreshing avoids the whole class.

### What the router reads, and when

- Only when the decision is "another subscription" does the router need that subscription's access token. It reads it from that subscription's own store at that moment, keeps it in memory until the expiry stored next to it, and reads again after that.
- It reads the access token and its expiry. It does not read the refresh token into its own state, and never passes it anywhere.
- The front receives a token only inside a decision, uses it for that one request, and may keep it in memory for the same conversation until its expiry so that a router restart does not move the conversation. Neither process writes a token to disk, a log, an environment variable, a command line or a notice.
- When the session's own subscription is chosen (the common case), nothing is read at all: the request passes through.

### Claude Code on macOS, as built

- **Which subscriptions.** Every Claude Code entry of the accounts catalog given to `router run --accounts`, in the person's saved account order (`looptender accounts order`). An `explicit_directory` entry is that directory; an `inherited` entry is Claude Code's default directory. Only the subscriptions in the router's set are used (step 5 of [Connecting a subscription](#connecting-a-subscription)); it is kept in `router.json` and survives `router off`. The one-step `router on` fills it with the connected Claude Code subscriptions it names, `accounts connect` adds a new one while switching is on, and `router account add|remove|list` changes it. A router state with no set (one written before the set existed) uses no subscription: the explicit `router on` fills an empty set from the catalog it is given and prints it, and a subscription connected later is used only after it joins the set. `router run` checks the catalog, its order and the set before every decision and status, so a change applies to the next request without a restart. A Studio confirm applies only the plan shown at prepare; if the set, catalog or order changed in between, it asks the person to review again.
- **Which is a session's own.** A pointed settings file belongs to the subscription whose directory holds it. A settings file in a directory that is no catalog entry is never routed: its requests pass through.
- **The login.** The keychain item Claude Code wrote for that directory (`Claude Code-credentials`, with a suffix for a directory other than the default), read with `/usr/bin/security` under a 5-second limit, only when a decision names that subscription and no unexpired copy is held. The access token and its expiry are kept in memory; the refresh token is parsed past and dropped.
- **The account id** for the one body rewrite: `oauthAccount.accountUuid` from that directory's `.claude.json` (the home directory's for the default one), read at the same moment, kept in memory only, never shown.
- **Which client a request is.** `router front` reads the client secrets' digests (never a secret) from `pointer-state.json` in the router's private directory. It checks the file's time and size on every request and reads it again when it changed, so a settings file pointed after the front started is recognised. This is a second file the front reads besides its start-up record, read-only.
- **When the login cannot be used,** the subscription is skipped and the request goes on, on the next subscription with room or on the session's own login. The failed read is remembered, so the keychain is not asked again on every request: after a refusal or an unanswered prompt the subscription is held until a person runs `looptender router retry` (so a person who clicked Deny is not asked again); after any other failure it is read again after five minutes at the earliest. At most one read per subscription runs at a time. `router status` names the subscription, what the person can do, and how the hold ends:

| Seen | `router status` says | Request | Read again |
|---|---|---|---|
| No item | no login found, and the sign-in command for its directory | passes through | after 5 minutes |
| Keychain locked (no screen to ask) | the keychain is locked | passes through | after 5 minutes |
| A permission prompt nobody answered in 5 s | the keychain asked and nobody answered | passes through | after `router retry` |
| Access refused | keychain access was refused | passes through | after `router retry` |
| Login expired | expired and not refreshed, and the command that opens Claude Code in that directory so it refreshes itself | passes through | after 5 minutes |
| No account id | the account id cannot be read; sign in again | passes through | after 5 minutes |

Tests never run `/usr/bin/security`: the store is replaced by a stand-in, and the classification of its exit codes is a table test.

- **What `router status` shows about routing.** Besides the login, each subscription shows whether the router still offers it and why not: at its usage limit (`limit`, with the time the limit ends when the provider gave one), its login refused on a borrowed request (`auth_refused`), restricted by the provider (`restricted`), or turned off. A subscription not offered is never described as able to take requests. It also shows how many routed requests it served and when it last did, and the last answer that refused a borrowed request with it: the status code and the provider's error type (a single word, taken from the answer's `error.type`; anything else is left out), and when. Nothing else of a request or an answer is kept. These are held in the router's memory only, are lost when it stops, and are dropped for a subscription that leaves the set. `router retry`, which a person runs from an ordinary terminal, also lends again a subscription held after its login was refused when lent; it does not lift a usage limit, and keeps the record of the last refusal. It does not lift a restriction. A restriction is the one exception to memory only: the router saves each restricted subscription with the time it was first seen in `router.json` (`restricted`, keyed by the catalog's entry id, or `default-login` for the stated default login's refusal hold, which never restricts the marked account; see [The default login mark](#the-default-login-mark)), reads it back when it starts, and puts it back if another writer of `router.json` dropped it. After a restart, a crash or an upgrade the subscription stays restricted: it is not lent, it is never chosen for a new conversation, for spreading or for a switch back, and its own sessions stay on their own login and are never moved. `router status` shows it as restricted with the time seen (`restrictedAt` in `--json`), and so does Studio's Accounts data (`restrictedAt` on the account, and a line under subscription switching). It stays recorded while the subscription is out of the router's set or switching is off. Only a person lifts it, with `looptender router retry --account <label> --lift-restriction` from an ordinary terminal, after checking the account with the provider; inside a BB thread or a supervised session the command is refused. Nothing else lifts it: not a successful request, not a usage reset, not a refused or renewed login, not `router retry` without the flag, not leaving and rejoining the set. A lift that cannot be saved leaves the restriction in place. A restriction that cannot be saved (the directory is not writable, or `router.json` cannot be read) still holds in memory, and the router tries to save it again before every decision and status; until a save succeeds, `router status` shows it as "not saved: ends at restart" (`restrictionUnsaved` in `--json` and in Studio's Accounts data), because a restart in that state would end it. Only a 403 whose answer carries the provider's structured error (a JSON `error.type`) records one; a usage limit, a 429 that is not a limit, a 401, a 5xx, a timeout or an unclassified answer never does. Lifting is person-only by convention, not by a boundary an agent running as the same user cannot cross. An agent can lift a restriction in three ways today: by writing the `lift` request to the router's socket itself, since the channel accepts any process of the same user; by running the command with `BB_THREAD_ID` and the supervised-loop variable cleared from its environment, since the refusal only checks that they are set; or by editing `restricted` out of `router.json` while the router is stopped (while it runs, the router puts it back). That is the same weakness `router retry`, `router on` and `router off` have. Closing it needs the lift to be a Studio action a person confirms with presence (a dock click plus Touch ID or a password, as enrollment grants do), with the router accepting a lift only from that action, and the restriction kept where the agent's user cannot rewrite it; none of that is built.
- **Reading a refusal.** The front reads at most the first 64 KiB of a refused answer to a borrowed request, decoding it when the answer is gzip-compressed, and passes the answer on unchanged. An answer in an encoding the front cannot decode (zstd, which Codex asks for) has no error type and, for Codex, is not taken as a usage limit, so it does not move the request. Decoding zstd would need a dependency outside the standard library, which the front does not take. This gap is open, and the follow-up waits for the rerun. If the provider sends its limit answer compressed with zstd, a Codex session at its limit is shown the limit and is not moved, and the choice is between taking that dependency into the front and having the front ask the provider only for `gzip` on routed Codex requests. Neither is decided.

### Turning it on, as built

The person's steps, once:

1. Connect each subscription with `looptender accounts connect --provider claude-code --label <name>`. The default directory, which BB's Claude threads use when BB's `CLAUDE_CONFIG_DIR` is unset or is that folder, can be named from the switch itself (below), or from a terminal with `looptender accounts add --provider claude-code --selection inherited --label <name>`.
2. Turn on the "Switch subscriptions at a limit" switch on Studio's Accounts page. It is a person-only review: prepare shows every step and changes nothing; confirm carries them out.
   - **The service, if needed.** When no router service is recorded, or the recorded one is broken (no fixed port, another looptender executable, a binary replaced at the recorded path since it was registered (its size and modification time differ), a record that does not match this user, or, checked when the review is prepared, a unit that is not loaded or a router or front that does not answer, or a front that does not say which router folder it serves), the first step installs or repairs it with the same code as `looptender router service install`: two launchd jobs (`KeepAlive`, `RunAtLoad`) in `~/Library/LaunchAgents` registered in the `gui/<uid>` domain on macOS, or two systemd user services on Linux, running the looptender that Studio runs. Studio refuses when that looptender is a build inside a Git checkout or Go's build cache, since a service must not run a file that can be cleaned away. launchd or systemd owns them, not BB or Studio, so quitting or restarting either leaves the router running; `BB_THREAD_ID` and `LOOPTENDER_SUPERVISED_LOOP` are cleared in their environment. The front listens on a fixed loopback port for this user (28000 plus the user id modulo 1000, outside the ephemeral ranges), and the router reads the catalog Studio shows. A repair keeps the recorded port only. Studio always sets up the provider's own upstream and a front with its own loopback certificate, treats a recorded service without TLS as one to repair, and refuses to turn switching on over a recorded service with its own upstream (that stays a terminal choice, `router service install --upstream`). The review names install or repair, the executable, the front's address and the catalog, and confirm proceeds only if every one of those values, and the plan, is still what was shown. A load that launchd refuses right after the old job was removed is tried again, up to four times. Confirm then waits up to 12 seconds for both to answer, and the whole confirm, including any rollback, is bounded at 26 seconds so its result reaches Studio within the panel's 30-second reply limit. If a load fails or they do not answer, what this attempt registered is taken down and its files removed, so no job is left restarting at every login; a repair writes the previous files back and registers the previous jobs again if they were registered before. Switching stays off and the result says which of these happened. If the service answers but `router on` then fails, the working service stays installed and switching stays off.
   - **On.** Then, as `looptender router on`: it points `~/.claude/settings.json` at the front. Before it changes anything it checks that at least two Claude Code subscriptions are in the set, the directory is one of them, and the front and the router answer. The review shows the plan-terms line.
   - **The default login, if needed.** When this computer's default Claude Code login (`~/.claude`, `CLAUDE_CONFIG_DIR` unset) is not an account and no account is marked as it, and naming it would make at least two subscriptions (counting it as one, so one connected subscription is enough), `prepare` returns the outcome `needs_default_login` before it counts subscriptions, with `choices`: the Claude Code accounts that have a login folder of their own. The same dialog then shows "Step 1 of 2 · Default Claude Code login", the question "Which account is the default claude login?", one radio per listed account and "New account" with a name field; picking a listed account shows "Not checked · adds no account" as visible text, and the login folder is a tooltip. **Picking a listed account** (`add_default_login` with `account`) adds no entry: it marks that account `defaultLogin` in the catalog (schema 4, see [Accounts](../accounts.md)). `routerHomeSubscription` then answers that account for `~/.claude` when no entry's own folder is `~/.claude`, so the account is listed and ordered once, and a default-folder session is never moved to it; what else the mark does, and does not, is in [The default login mark](#the-default-login-mark). Nothing compares logins or reads an account id to decide it; the person's choice is the only source. Studio shows it on the account's row and lets a person change or clear it there (`set_default_login`, `clear_default_login`), and `looptender accounts default-login --clear` clears it from a terminal. Each mark review says that older looptender builds refuse the accounts file until the mark is cleared. **A new name** (`add_default_login` with `label`) adds the login as an `inherited` account, as before; it is refused while an account is marked. A name that is empty, longer than 120 bytes, padded with spaces or already taken returns `name_refused`, and the field stays up. Both are refused, naming the setting or variable but never its value, when a login setting in that login's `settings.json` or the managed settings (such as `apiKeyHelper`) or a login variable where Studio runs (such as `CLAUDE_CODE_OAUTH_TOKEN`) can choose how Claude Code signs in, because such a login cannot be tracked as one subscription. The new-name review names the account, its `inherited` selection, the catalog, and the program and working directory, taken from an existing Claude Code account or else found on `PATH` with the home directory as the working directory, and checked to exist, as `accounts add` checks them. Each review says that no credential is read and nothing signs in. Confirm adds or marks the account, and adds it to the router's set when the router keeps one. Confirm asks for a review again if the catalog, the set, the name or the program changed. If the account is added or marked but the set cannot be written, the outcome is `added_not_in_set`: the page refreshes and the switch then offers the set step. Then the dialog opens the review for turning switching on again. When the default login is an account (or a marked one) but not in the router's set, and adding it would make at least two in the set, the outcome is `needs_router_set` and the dialog offers "Add it to the router's set" (`add_to_router_set`) in the same way. All are refused, like the switch, unless a person's Studio session asks, outside a BB thread and a supervised session. Switching stays off until its own review is confirmed.
   - **Who.** The Studio session must be a person's, and the Studio process must not run inside a BB thread or a supervised session (`BB_THREAD_ID` or the supervised-loop variable set): `prepare` refuses there in both directions, and `confirm` refuses there when turning on (turning off cannot reach confirm without a prepare), as do `router on` and `router service install` themselves. Nothing turns switching on by itself: `looptender install` never registers or enables the router.
   - **From a terminal**, the same is `looptender router service install`, then `looptender router on`. `router on` never installs the service; when it is missing it says so and changes nothing.

`looptender router off`, or the same switch, rewrites the pointer back. The switch leaves the service installed: with no settings pointing at it, it forwards nothing, and removing it would unload the front under any request still streaming through it. `looptender router service remove` takes it away. `router status` and the Accounts page show the state, the order and any subscription whose login cannot be used; when the router stops answering while switching is on, the page says to turn the switch off and on again, which repairs it.

### The default login mark

The mark is a person's statement that the default login (`~/.claude`) is signed in to a listed account. Nothing checks it, and it can be wrong from the start or go stale when the default login signs in again to another subscription. So the router uses it only where being wrong is harmless, which makes it nearly display-only for routing:

- **Never moved to the marked account.** A default-folder session counts as on the marked account, so `Decide` always excludes that account for it. If the statement is wrong, the session only misses one candidate.
- **Moved only on its own limit.** A default-folder session stays on its own login until a response on that session is a structured limit (429 with a limit). Then it moves to the next subscription with room until the limit's `Retry-After`, or the short hold when there is none. The marked account being limited, read from the marked account's own sessions, never moves it.
- **Its readings are its own.** Limits, rate-limit windows and refusals seen on a default-folder session are kept apart as the default login's (`DefaultLogin` in the router's status, under the marked account and labelled "as stated by a person, not checked"). They are never recorded against the marked account, so a default-folder signal never moves the marked account's own sessions, and they never decide another session's move.
- **A refusal holds.** A restriction, refusal or policy block (403 with an error type) on a default-folder session is never charged to the marked account and moves nothing: that session holds on its own login, as an unattributed default-login signal. The hold is saved in the router's state under the reserved key `default-login`, the way a subscription's restriction is, so it survives a restart. Only a person lifts it, with `looptender router retry --default-login --lift-restriction`; `--account` always names a subscription, so one labelled `default-login` is lifted by its label as usual. `router status` names it under the marked account, and Studio shows "default login refused · held" on that account's row. The marked account itself is not restricted by it. Clearing the mark does not lift it: with no account marked, the hold has no routing effect, and `router status` and the line under subscription switching in Studio show it as left over; it applies again if an account is marked, until a person lifts it.

**What "only a person" means here.** The person check on the lift, on `accounts default-login --clear` and on the Studio mark steps is based on the environment: they are refused when `BB_THREAD_ID` or the supervised-loop variable is set, and the Studio steps also need a person's Studio session. That stops a supervised agent's own process. It does not stop a process of the same user that clears those variables, and the router socket's `lift` request has no person check at all: any process of the same user can send it. This is the same protection, with the same gap, as for a subscription's restriction (#1051; see [What `router status` shows about routing](#claude-code-on-macos-as-built)). A lift bound to a person's presence is not built.

Usage that a route or BB thread records on the default login is listed under the marked account in `accounts use` and Studio, labelled as the default login as stated, not checked.

Drift cannot be proven without reading login metadata. The default login's files (`~/.claude.json`, `.credentials.json`, the keychain item) are rewritten on every token refresh and often in between, so neither a modification time nor a size tells a new sign-in from a refresh. Looptender does not read login content to decide anything, so a stale mark stays until a person changes or clears it. What the router can do is say when its own readings make the mark doubtful.

#### When the readings disagree

`router status` adds "readings disagree, check the default login mark" to the marked account's line (`readingsDisagree` under that account's `defaultLogin` in `--json`) when the latest readings of the default login and of the marked account differ too much to be one subscription. Two readings are compared only when all of these hold:

- they are of the same window (five-hour or seven-day), and not a window for one model;
- they were recorded at most 2 minutes apart;
- both give a reset time, and neither reset has passed.

They disagree when the used shares are at least 30 percentage points apart in either window.

**What the numbers rest on.** They are reasoned, not measured: no real account's readings were used. Two readings of one subscription should differ only by what was used between them. The router records a reading when the answer ends, although the provider sent it when the answer began, so a long answer's reading can be older than its recorded time by the length of that answer. With a 10-minute answer and the 2-minute interval, a false hint needs 30 points used in about 12 minutes, which is a whole five-hour window in about 40 minutes. The seven-day window moves far more slowly.

**What it misses.** The choice is to miss a disagreement rather than report a false one. Nothing is said when the two subscriptions happen to be at similar use, when one of them has no reading, or when their latest readings are further apart in time. Only the latest readings are kept, so the hint can come and go as either side is used, and it ends at the reset. Differing reset times alone are not reported. If the provider resets a window early between the two readings, the hint can be wrong until either is read again.

It is a hint only: it makes no request, reads no login or account identifier, and never changes routing, the mark or an account. While switching is on and the router answers, the Studio API sends it as `defaultLoginReadingsDisagree` and the marked account's row in Studio shows it ([#1079](https://github.com/looptender/looptender/issues/1079)).

### The idle-subscription problem

A subscription nobody is running sessions in has nobody refreshing its token. Access tokens are short-lived, so a spare subscription's token will usually be expired at the moment it is first needed. Three ways to deal with it:

1. **Ask the official tool to refresh.** The router runs the official tool in that directory, with a time limit, in a way that makes it refresh its own login without a model request. Whether such an invocation exists is [unverified]; the accounts check and the usage read already run the tool in a directory and are the candidates.
2. **A long-lived token made by the official tool.** The person runs the tool's own long-lived token command once per subscription and gives the result to looptender, which keeps it in the operating system's secret store. No refresh, no shared store, the same on every system. But looptender then holds a credential, which it has never done.
3. **Refresh it ourselves** with the stored refresh token and write the result back. Rejected: it writes into a store we do not own and races the official tool.

**Proposed:** 1, if the verification finds a refresh that costs no model request. Otherwise the owner chooses between 2 and living with R7 (a spare subscription that needs a person to wake it). This is the first open question.

### Hard rules

- Loopback only; the token-carrying channel between front and router is not a network port.
- A per-client secret gates everything except plain pass-through (below).
- Nothing of a request or response is logged or stored. The only per-request facts that leave the front are: conversation key, model name, status code, `Retry-After`, rate-limit header values. On disk the conversation id is kept only as a keyed hash.
- Another subscription's token is attached only to the provider's message paths (an allowlist). Only paths under the provider's one fixed address are forwarded at all. For Claude Code that is an allowlist of two prefixes (`/v1/` and `/api/`); for Codex it is every path under that address except those a refusal list matches. On those, every path that is not a message path goes through unchanged on the session's own login. Paths that mint a credential (making a key, exchanging or granting a token), and billing paths, are always refused. The refusal is by what a path does, not by a name it contains: Claude Code also makes read-only calls with the session's own login under the provider's sign-in prefix (account settings, roles, file upload) [unverified which, V16], and refusing those would leave a pointed session worse off than without the router.
- No credential is copied between stores. No token appears in `status`, `doctor`, a notice, the panel, the timeline or a report.
- The front changes one thing in a body and nothing else: on a routed request, the account named in `metadata.user_id` becomes the serving subscription's (see [What is taken from sessionpipe's pool](#what-is-taken-from-sessionpipes-pool)). It never rewrites the model or the prompt, and never changes a request that goes on the session's own login. The rewrite is bound by these rules:
  - Only the account part inside the `user_id` string is replaced, in place. The body is never decoded and written out again: every other byte is identical, and a test holds that.
  - A request is routed only when the rewrite is possible. A body that is not JSON, has no `user_id`, or has one of an unexpected shape goes on the session's own login, unchanged.
  - A request whose body is over the size cap is never routed.
  - An account id is never logged or stored, under the same rule as a token.
  - The rewrite covers `user_id` and nothing else. Anything else in a request that names the home account is V13, and V13 failing stops routing; the front does not grow more rewrites to get around it.


### The boundary, with its evidence

Each sentence below is what the code does today, with the test or source that shows it. Tests run against stand-ins: a fake keychain, fictional login files and a stand-in provider. README.md, [the roadmap](../roadmap.md#deliberately-out-of-scope) and [accounts.md](../accounts.md) point here instead of restating it.

| What looptender does or never does | Backed by |
|---|---|
| **In the request path.** The front forwards the requests of sessions a person pointed at it (`router on`; for Codex, only launches started with `-p looptender`). No other part of looptender forwards a model request. | `internal/router/front`; `TestRouterEndToEndCLIAndStandin`; source: `front.go` is the only place that sends a request to a provider host |
| **Forwards only to the provider.** One fixed upstream per provider profile; only the provider's API path prefixes are forwarded; paths that mint a credential (key creation, token exchange or grant) and billing paths are refused with 403. | `TestPathsAreJudgedPlain`, `TestCodexProfile` |
| **Leaves the session's own login alone.** A request that is not routed goes on with the session's own `Authorization` unchanged, including when the router is absent or slow. | `TestRouterAbsentGoesOnOwnLogin`, `TestSlowDecisionGoesOnOwnLogin` |
| **Lends a login only on message paths.** Another subscription's login replaces the session's only for a known client on a message path (`/v1/messages` for Claude Code; `POST /responses` and `/responses/compact` for Codex). | `TestOnlyAKnownClientOnAMessagePathIsRouted`, `TestCodexProfile` |
| **Reads a login read-only, only when it routes.** When a decision names a subscription and no unexpired copy is held, the router reads that subscription's access token, its expiry and its account id: Claude Code on macOS from the keychain item Claude Code wrote (`/usr/bin/security find-generic-password`), elsewhere from `.credentials.json` in its directory; Codex from `auth.json` in its home, only when that home's `config.toml` selects the file store. | `TestClaudeKeychainStore`, `TestClaudeFileStore`, `TestCodexFileStore`, `TestRouterRoutesClaudeKeychainLogins`, `TestRouterRoutesCodexFileLogins` |
| **Never keeps a refresh token.** The parsed login has no refresh-token field, so it is dropped while reading. | Source: `claudePayload` in `internal/router/login`, `codexAuthPayload` in `login/codex.go`; `TestClaudeFileStore` and `TestCodexFileStore` check that no error text carries it |
| **Never writes, refreshes or copies a login.** The login reader, the decision and the limit packages contain no file write and no HTTP client; the front cannot import `os`. No login is written to another store or file. | Source: no `os.WriteFile`, `os.Create`, `os.OpenFile`, `os.Rename`, `os.Remove` or `net/http` in `internal/router/{login,core,route,limits}` outside tests; `TestFrontImportsOnlyTheStandardLibrary`. **Not a test:** no test compares a login store's bytes before and after routing. |
| **Holds tokens in memory only.** Tokens and account ids never appear in the router's or the front's output or in `router status`. On disk the router keeps `router.json` (on or off and the set's labels), `pointer-state.json` (client-secret digests and pointer records; those this version writes hold no value of the settings, see [State that persists](#state-that-persists)), the front's loopback certificate and key, and the pointers it wrote. | `TestRouterRoutesClaudeKeychainLogins`, `TestRouterRoutesCodexFileLogins`, `TestRouterEndToEndCLIAndStandin` (output and status checked for every token, secret and account id); `TestServerLogsNowhere`; source: `routerStateFile`, `pointerStateFile` in `cmd/looptender/router.go` |
| **Writes outside its own directory only the pointer.** `router on` edits the `env` block of the pointed Claude Code `settings.json`, or writes `looptender.config.toml` in a Codex home; `router off` restores what was there. | `TestPointAndRemoveRestoreTheOriginalBytes`, `TestPointLeavesEveryOtherByte`, `TestCodexProfileFile` |
| **Never routes around a refusal.** Only an answer classified as a usage limit moves a session. A refusal of the session's own login, a 403, a 429 that is not a limit, or a cut answer leaves it on its own login. A 403 the provider types as a restriction or permission error also takes that subscription out of the order, and a session so restricted is not moved even at its limit. That restriction is saved in the router's state and survives a restart until a person lifts it (`looptender router retry --account <name> --lift-restriction`). A refusal on a session of the stated default login is held the same way, under `default-login`, and never restricts the marked account ([The default login mark](#the-default-login-mark)). | `TestOwnRefusalNeverMovesTheSession`, `TestObserveOnlyALimitHolds`, `TestChoose` ("a restricted subscription is out of the order") |
| **Never mixes providers.** A session is served only by subscriptions of its own provider. | `TestProvidersAreNeverMixed` |
| **Spreads, but in the person's order, and only while a person has switching on.** A new conversation goes to the first subscription in the person's order with known room; while that subscription's reading is older than a few minutes or within five points of the soft threshold, new conversations are spread across subscriptions with room. Turning the router on is the opt-in to this (owner, 2026-12-12), and the review for turning it on, and `router on`, say so. | `TestPlacementsSpreadBeforeTheNextReading`, `TestStaleReadingSpreadsNewConversations` |
| **Removes the session's organisation from a borrowed Codex request.** | `TestCodexBorrowDropsTheSessionsOrganisation` |
| **Is turned on only by a person.** `router on` and `router off` refuse inside a BB thread. `looptender install` never registers or enables the router. | `TestRouterStatusReadOnly` (the `BB_THREAD_ID` refusal); for `install`, source only |
| **Never signs in or creates an account.** The router has no sign-in path. `accounts connect`, which a person runs in a terminal, starts the provider's own sign-in in a new directory; the person finishes it in the browser. For Codex it first writes `cli_auth_credentials_store = "file"` to that new directory's `config.toml`. | Source: `accountConnectClaude`, `accountConnectCodex` in `cmd/looptender/accounts_connect_provider.go` |

One other part reads a login file: Studio's Accounts page reads a Codex account's `auth.json`, and off macOS a Claude Code account's `.credentials.json`, to show whether the login file is present or expired. It decodes only the expiry: `claudeAiOauth.expiresAt` for Claude Code; for Codex the access token's `exp` claim, which means decoding the token string to reach it, and not the account id. It returns a fixed state word, keeps nothing and runs no provider command (`login.LocalFileState`; `TestLocalFileStateReadsOnlyPresenceAndExpiry`, `TestAttachLocalAccountStatusReadsFilesWithoutCLICalls`).

Not shown by any test: that Claude Code on Linux or Windows still keeps its login in `.credentials.json`; that a provider accepts a borrowed login in live use beyond the dated checks above; that a `-p looptender` Codex launch is never worse off (it fails while the front is down, as [the pointer for Codex](#the-pointer-for-codex-as-built) says).

## Routing

The decision is a pure function with table tests, like the existing decision engine: `(order, state, conversation, model, now) → subscription or "own"`.

- **The person's order.** One ordered list of catalog entries, set with `looptender router order`. Where a person already keeps the standard route list ([routes.md](../routes.md)), the router's default order is the order in which its accounts first appear there.
- **Sticky per conversation.** A conversation stays on the subscription that last served it while that one has room. Pins are saved, expire after a week unused, and are capped in number.
- **New conversations** go to the first subscription in order that is known to have room. A subscription of which nothing has been read yet is unknown, which is not "has room": it is never preferred to one known to have room, and new conversations are never spread onto it. It is used, in the person's order, when nothing known has room, which is how a spare that was never used gets its first request.
- **Two thresholds**, because a switch is not free:
  - **Soft (default 90% of any window):** new conversations go elsewhere. A pinned conversation moves only at a **cold point**: its first request after it has been quiet for longer than its prompt cache lasts. That lifetime is taken from the request's cache settings, never from a fixed guess: five minutes where a request names no longer one, and the longer one where it does. One hour is what is expected of the extended lifetime, not something verified here (see V9: the one observation that looked like a long-lived cache has another explanation). A rule by cost (move when what would be written anew is small) may replace the fixed time once the cost of a move has been measured across accounts.
  - **Hard (default 98%, or the provider answering 429 with its unified status `rejected`):** the conversation moves on its next request, mid-turn if need be. Stopping is worse than a cache miss.
- **Switch-back after a reset.** When a more preferred subscription has room again, new conversations use it at once, and pinned conversations return at their next cold point. Never mid-turn: nothing is gained by it.
- **What a switch costs a session:**
  - *Prompt cache:* a cache belongs to the account and the content, not to a conversation (V9): two routed requests of a new conversation were both full cache reads of something written earlier on the same subscription by another session. So a move costs less than the whole context when the serving subscription already holds the shared start of the prompt (system prompt and tools, about 18,000 tokens in the check) from its other sessions; what is always written anew is the conversation's own history. Whether a cache also follows a conversation across accounts was not observable; the provider documents caches as separate per organisation, so the design assumes it does not.
  - *Model availability:* plans differ. The router keeps, per subscription, the models it has seen refused as unavailable, and a catalog entry may declare its models. A subscription that cannot serve the conversation's model is skipped for it (R19).
  - *Account-level settings:* anything the provider applies per account (retention, organisation policy) follows the serving subscription request by request. `router status` names the serving subscription per conversation so this is never hidden.
  - *The person's settings, hooks and instructions:* unchanged. The session never leaves its configuration directory; only the credential on the wire changes. This is how the "carry the person's safeguards or refuse" rule is met: nothing has to be carried.
- **Room** is read from, in order of freshness: the rate-limit headers on that subscription's own responses (exact, free); the usage-limit record (PR #489) and the usage-burn readings (PR #496) that supervisors already write; the catalog's usage read for idle subscriptions. Every reading has an age, and an old reading is shown as old. As built, the router keeps the latest header reading and the time it last served a request for each subscription in memory and gives both in its local status (`windows`, `readAt`, `servedAt`); the Accounts page shows a header reading that is newer than the usage read, and a subscription served in the last 10 minutes is read every 5 minutes ([Accounts](../accounts.md#usage-kept-current-by-default)). `rooms.json` is not built yet, so nothing of this survives a restart.
- **What never causes a switch:** a refusal, a policy answer, a 403, a 5xx or 529, a network error, an answer the front cannot classify.
- **Headroom for what has not been counted yet.** A subscription's numbers arrive only with its answers, so several conversations placed at the same moment can overshoot (S10). Each conversation placed on a subscription since its last reading counts as an estimated share of its tightest window, and when the reading is older than a few minutes or within five points of the soft threshold, new conversations are spread across subscriptions with room instead of all going to the first.
- **No trading back and forth.** A subscription that caused a move counts as full until its window resets or a fresh reading (from an answer, not an estimate) shows it below 85%. Two nearly full subscriptions therefore cannot pass conversations between them on noisy readings.
- **The cost of a hard switch is shown.** `router status` lists each switch with the size of the request that was sent uncached and the change in the new subscription's window around it, so a large context moving mid-turn is visible as the share of a window it spent.
- **Holds.** A 429 holds a subscription until the reset it names (believed for at most an hour without a named reset time); the hold is saved.
- **A session's own refusal moves nothing.** Only a limit answer on a session's own login can move that session. Its own 401 (for Codex, the routine sign before it refreshes its login), its own 403 and its own 429 that is not a limit reach the session as the provider sent them; its next requests stay on its own login. An own 403 on the model request whose answer carries the provider's own structured error (a JSON `error.type`) also withholds that subscription from being lent to other sessions; a 403 on any other path, or one without that error (an edge or bot-challenge page, for instance), marks nothing, and while it is withheld the session itself is never routed, at a limit or not: a restriction is not routed around. A subscription refused when lent (a borrowed 401) is withheld from lending only; its own sessions keep using it.

## State that persists

In the per-user state directory, under `router/`, written with the existing private-file, lock and atomic-write helpers:

| File | Holds | Never holds |
|---|---|---|
| `router.json` | on/off, the order, thresholds, the front's port, the pointer's record of what it wrote where; as built, on/off, the set and each provider restriction with the time it was first seen, until a person lifts it | secrets |
| `pointer-state.json` | as built: a digest of each client secret and, per pointed settings file, its path and mode, the address and certificate file written there, digests of the file before and after, and which bytes the pointer inserted (position, length and any blank space they replaced) | in a record this version writes: the settings themselves, or any value in them. A record from an earlier version holds a copy of the settings file until it is rewritten, see [below](#state-that-persists) |
| `front-cert.pem`, `front-key.pem` | the front's own loopback certificate, and the same certificate with its key, made on this device, both `0600` | anything of a login |
| `front-certificate.lock` | nothing: an empty file that fronts lock while they read or make the pair | anything |
| `pointer-check.json` | as built, for a front that is not answering: its loopback address, its certificate file, and when the silence began and was last seen | secrets |
| `clients.json` | one entry per client: a hash of its secret, the settings file it was written to, its home subscription | the secret itself after first issue |
| `pins.json` | keyed hash of conversation id → subscription, last used | conversation ids, anything of a request |
| `rooms.json` | per subscription: windows with used percentage and reset, holds, models seen unavailable, each with its time | tokens, identities |
| `events.jsonl` | switches and failures as fixed kinds with counts and labels, size-capped | paths, prompts, tokens |

**Restoring a settings file.** `router off` cuts the inserted bytes out again and compares the result with the digest of the file as it was, so an untouched file comes back byte for byte. When a person changed the file meanwhile, or the digest does not match, it removes only the pointer's own keys and header line. Records written by an earlier looptender have another format. They still restore the same way, and are rewritten at the next `router off`, `router on` or Studio switch; the pointer check does not convert them. Until then such a record keeps its copy of the settings file, also when the file was changed since. Two kinds keep it longer, until switching is turned off or that file is pointed again: one whose file only the copy can restore byte for byte (the earlier version wrote the person's header value in another form), and one whose file held only blank space, where the copy is that blank space. Before going back to an earlier looptender, run `looptender router off`: an earlier build can only remove the pointer's own keys from a newer record, not restore the file byte for byte, and leaves `{}` where there was no settings file before.

Besides its certificate and key, the front reads its own start-up record (port, channel path, protocol number).

## Per-conversation and per-lane choice, without BB changing

BB starts every conversation in one directory, so the pointer and client secret are the same for all of them. What differs per request is the conversation id. Three grains follow:

1. **Per launch.** A headless route starts the agent itself, so it sets its own client secret in the launch environment, and a client can carry its own order ("this loop: spare subscription first").
2. **Per conversation.** `looptender router pin --conversation <id> --account <label>`, and the same from the panel. A supervisor already knows which conversation it supervises; mapping a BB thread to its Claude Code conversation id uses names only (the session file's name under the directory's `projects/`), never transcript text.
3. **Per lane.** A coordinator's loop can give its lanes an order of their own ("lanes on the spare subscription, the coordinator on the main one"), resolved to per-conversation pins by the supervisor. This is also the answer to sixteen lanes draining one window: the router spreads new lane conversations by room, and the burn warning says so before the window ends.

BB needs no change. If BB later offers a per-thread account, the router does not conflict with it: a thread in another directory is simply another client.

## How it uses what exists

- **Accounts catalog** (`internal/accounts`): the list of subscriptions is the catalog's entries; the router adds no second list. An entry opts in with `looptender router account add --id <id>`.
- **Login fingerprint** (PR #498): two entries with the same login fingerprint are one subscription. The router counts them once and says so, instead of "switching" between two names for one quota (the state the catalog was in after 2026-11-23). An entry whose fingerprint changed since it was added leaves the rotation until a person confirms it.
- **Usage-limit record** (`usage-limit.json`): the router writes the same record when it sees a limit, so status, the panel and the `limit` notice keep one source. With the router on, a supervisor reads "is there room anywhere?" from the router before treating one subscription's limit as the loop's limit.
- **Usage-burn** (`internal/usageburn`): burn is projected per subscription and for the set ("at this rate all subscriptions are used up in about 9 h").
- **status:** a `router` block: running or not, front and router separately, the pointer per settings file, each subscription's room and age, the serving subscription for this loop's conversation, decisions missed. `status --json` carries the same.
- **doctor:** checks, each with its fix: front answers; router answers; pointer present and ours; pointer not stale; each subscription's login readable; two entries are not one login; service registered; lingering (Linux).
- **Panel and menu:** an Accounts view row per subscription with "serving N conversations"; the menu's reason line names a switch ("moved to <label> at 11:45: weekly limit on <label>; back after <time>").
- **The supervised conversation itself:** the front never adds anything to a request, so the agent is not told through the model. When a loop's own conversation was moved, the supervisor's next wake to it carries one fixed line: "looptender's router moved this conversation to another subscription at <time> because of <which limit>; the usage display now shows that subscription." Conversations without a loop get the notice only.
- **Notices:** new kinds `router_down`, `router_front_gone`, `router_login_stale`, `router_switched` (off by default; one per switch, grouped), alongside the extended `limit`.

## Model step-down

PR #512 adds an opt-in step-down: at one model's weekly limit, the loop changes the conversation's model through BB and changes it back after the reset. It is the right mechanism and stays.

- **The router decides, the client's own control acts.** The front never rewrites the model in a request: the client would believe it is talking to one model while another answers, and context size and features differ by model. A step-down is carried out as #512 does it, or by the launch arguments of a headless route.
- **Order of preference at a model-specific limit**, unless the person's order says otherwise:
  1. the same model on another subscription with room (the conversation keeps its model; costs a cache miss);
  2. the next model on the same subscription (#512; keeps the cache's account, changes the model);
  3. the next model on another subscription.
- **How they fit:** with the router off, #512 works exactly as written. With the router on, #512's check asks the router first, and steps down only when the router answers that no subscription has room for that model. Its record (`model-step.json`) is unchanged, and the step back waits for the earliest reset among subscriptions.
- **A condition:** the router makes step-backs more frequent, so #512's open review finding (a step back that overrides a model the person chose meanwhile) must be fixed before the two are connected.

## Providers

The owner wants switching for Codex and Antigravity subscriptions as well as Claude Code (D12). What follows for the two others comes from their public documentation and, for Codex, its public source, read on 2026-11-24. For Codex, what the stand-in checks of 2026-11-24 and 2026-12-11 showed is marked [observed]; everything else is [unverified].

### What is the same for every provider

- the decision (`internal/router/route`): order, pins, soft and hard thresholds, cold points, holds, the latch, spreading;
- the front's core (`internal/router/front`): the bounded wait for a decision, forwarding unchanged on any failure, holding the stream, one retry before the first byte, bounds, draining;
- state, the pointer check, the three mechanisms, the one switch, the surfaces, connecting a subscription.

### What each provider brings as its own adapter

A provider is described to the front and the router by a profile:

| A profile says | Claude Code | Codex | Antigravity |
|---|---|---|---|
| **How the agent is pointed at a local address** | `ANTHROPIC_BASE_URL` in the `env` block of `settings.json`, with the first-party setting | A custom model provider entry in the Codex home's `config.toml` with `requires_openai_auth = true` (keeps the ChatGPT sign-in), `supports_websockets = false` (the model request is then a POST; it is also what 0.173.0 assumes for a custom entry that does not say) and `http_headers` for the client secret [observed]. The bare `openai_base_url` also keeps the sign-in; it first asks for a WebSocket and, refused, sends the POST [observed]. | **No documented way.** The only endpoint override is for API-key use, not for the Google-account subscription. |
| **Whether the session's own login reaches the front** | V1, holds | The ChatGPT bearer and the `chatgpt-account-id` header reach the custom base URL, on the model request and on `/models` [observed, X1] | Does not apply |
| **The real upstream** | the provider's API host, message paths | `chatgpt.com/backend-api/codex`: `POST /responses` (streamed) and `GET /models` were seen; `/responses/compact` and others are named in the client [source]. Every other call goes to `chatgpt.com` or `auth.openai.com` directly, never to the base URL [observed, X3] | Not documented |
| **Where the login lives** | per configuration directory: a keychain item on macOS, a credentials file elsewhere | per Codex home: `auth.json`, or the system keyring, by the `cli_auth_credentials_store` setting | the system keyring, as profiles shared by its app, CLI and editor extensions |
| **Who refreshes it** | Claude Code | the Codex CLI, shortly before expiry, at least about weekly, and whenever the provider answers it 401; it reads `auth.json` again before refreshing [observed]. Its documentation warns that a second user of the same login can invalidate the first one's refresh | Not documented |
| **Reading it without copying** | the access token and expiry, read-only, memory only | the same from `auth.json`, without a prompt [observed, X7]; the expiry is inside the token. A keyring login is not read: that subscription is skipped and `router status` says how to keep it in a file | Not possible in a supported way |
| **A login directory chosen at launch** | `CLAUDE_CONFIG_DIR` | `CODEX_HOME` | None documented: fixed paths under the home directory |
| **Naming the account in a request** | the account part of `metadata.user_id` in the body | the `chatgpt-account-id` header, which must change with the token; no body change | Not documented |
| **Identifying a conversation** | the session part of `metadata.user_id` (or a header) | the `session-id` header, equal to `thread-id` [observed]; the body is read for the model only | a conversation id in its own output, not on the wire as far as documented |
| **Room and resets** | `anthropic-ratelimit-unified-*` headers | `x-codex-primary-*` and `x-codex-secondary-*` headers: `used-percent`, `window-minutes`, `reset-at` [names from the client, values unverified]; a usage call on the ChatGPT backend | its own `/usage` command, which the catalog already reads; five-hour and weekly windows |
| **A limit answer** | 429 whose `anthropic-ratelimit-unified-status` is `rejected`; when that overall status is present it alone decides (`allowed` is not a limit even if a window's status says `rejected`, as when overage serves), and only without it does a window's `anthropic-ratelimit-unified-<window>-status` of `rejected` count (the unified headers also come on ordinary answers, with the status `allowed`, so their presence alone says nothing; `overage-status` is not read); any other 429 is not a limit, on every path | 429 whose body has error type `usage_limit_reached`; the client shows it once as the usage limit with its reset time and does not retry [observed against a stand-in; the provider's answer observed, X6]. Any other 429 is not a limit, on every path the front forwards | Not documented |
| **Trusting the front's loopback certificate** | a settings value or the launch environment (V11) | the launch environment only: `CODEX_CA_CERTIFICATE` (or `SSL_CERT_FILE`), which adds to the system's roots [observed for trust, source for adding]; `config.toml` has no such setting | Does not apply |
| **A long-lived token from the official tool** | exists | only for business and enterprise workspaces | none for a subscription login |

### Codex

Codex fits the same shape, and more easily than Claude Code: it keeps its own sign-in behind a custom base URL, names the conversation and the account in headers, and reports its windows in headers, so the front changes no body for it. Its list, with the results of [the stand-in checks of 2026-12-11](#codex-against-stand-ins-2026-12-11):

- X1: the ChatGPT bearer and account id are really sent to a custom base URL. **Holds.**
- X2: whether a custom base URL still uses the WebSocket form of the request, which the front does not forward. **Settled:** a custom provider entry sends a POST.
- X3: which other calls (usage, sign-in refresh) go to other hosts and so never pass the front. **Answered:** only the model request and `/models` reach the base URL.
- X4: the provider accepts a request whose bearer and `chatgpt-account-id` were both changed to another subscription's. **Holds** [observed, second live check, 2026-12-11].
- X5: what a switch costs: whether the prompt cache key is per account. Not answered; it needs the provider's cached-token count.
- X6: the exact header names and the limit answer, against a real response. **Answered** [observed, both live checks]. The client's side holds against a stand-in.
- X7: that reading `auth.json` or the keyring from another program works without a prompt. **Holds for `auth.json`**; the keyring is not read.

#### Codex, as built

- **The front** serves Codex under the path prefix `/codex` on the same port, with its own profile and its own upstream (`https://chatgpt.com/backend-api/codex`). A Codex session's base URL is the front's address followed by `/codex`. Everything under the prefix is forwarded, on the session's own login, except paths that mint a credential or touch billing, which are refused; only `POST /responses` and `POST /responses/compact` may carry another subscription's login. A routed request has its `Authorization` and `chatgpt-account-id` replaced together and its body left as it is. A serving account id that is not in the expected form sends the request on the session's own login instead.
- **The limit answer.** On a 429 on any path, routed or passed through (`/models` and every other path under `/codex` included), the front reads at most 64 KiB of the answer. Only an error of type `usage_limit_reached` counts as a limit. On the session's own login it may move the request once to a subscription with room, as for Claude Code. Any other 429 on the session's own login, or one whose answer cannot be read in that size, passes through untouched, holds nothing and moves nothing (`unknown` never causes a move). A borrowed 401, 403 or 429 goes once on the session's own login (step 5 of [The path of one request](#the-path-of-one-request)).
- **The router** keeps one order across providers and never mixes them: a session is served only by subscriptions of its own subscription's provider, and the front names the provider of every question and outcome. A Codex session's own subscription is the catalog entry whose Codex home holds the pointed `config.toml` (an `inherited` entry is `~/.codex`). Room is read from the `x-codex-*` headers; a window is recognised by its length (300 minutes, 10,080 minutes), and anything else is not read.
- **The login** is read from `auth.json` in the subscription's Codex home, only when a decision names it: the access token, its expiry from inside the token, and the account id. The refresh token is never read into the router's state, nothing is written, and nothing is refreshed. Codex refreshes its own login whenever the provider answers it 401 (seen against the stand-in), so the rule that the front never answers 401 itself, and sends a request whose borrowed login was answered 401 again on the session's own login (R8), is what keeps a borrowed login from ever making a session refresh. A spare's login is refreshed only by Codex running in that spare's home, as without the router.
- **Joining the set.** A Codex subscription joins the router's set only by `looptender router account add --account <label>`; `accounts connect` does not add one by itself.
- **The pointer** is described below. It is a profile of its own, so no `config.toml` is edited.

#### The pointer for Codex, as built

Codex trusts an extra certificate only from its launch environment (`CODEX_CA_CERTIFICATE`), never from its configuration, so a pointer that every launch of a Codex home reads would make a launch without that variable fail its handshake: worse off than without the router. Hence D15, and a pointer that only a launch which asks for it reads:

- **A profile file of looptender's own.** Codex 0.173 layers `$CODEX_HOME/<name>.config.toml` over the person's configuration when it is started with `-p <name>` [observed]. `looptender router on --codex-home <dir>` writes `<dir>/looptender.config.toml` (mode `0600`): `model_provider = "looptender"` and a `[model_providers.looptender]` entry with the front's `https` address followed by `/codex`, the client secret in `http_headers`, `requires_openai_auth = true` and `supports_websockets = false`. The pointer never reads or changes the person's `config.toml`. The router's login reader reads it, read-only, for one setting: `cli_auth_credentials_store`, to know whether the login is in `auth.json` (read) or the keyring (not read). A file of that name that looptender did not write is refused.
- **Who it covers.** Only a session started with `-p looptender` and `CODEX_CA_CERTIFICATE` naming the router's certificate. `router on` prints both, and a headless Codex loop carries them in its own `extra_args` (`["-p", "looptender"]`) and `env`, which a person sets. Every other launch of that home, BB's Codex threads among them, reads no profile and is unchanged.
- **BB's Codex threads.** BB's Codex provider settings (`bb plugin config provider-codex`) offer memory and native subagents only (2026-12-11). BB does have a thread environment that a person manages: `bb machine env set NAME [--project <id>]` (or Settings → Environment variables, and Project settings → Advanced settings for one project) stores a variable for every thread or for one project's threads. The value is read from stdin and never shown again, and it applies from the next agent turn. BB's Codex provider resolves `CODEX_HOME` from that environment [BB guide, read-only; not tried]. A person can therefore give BB's Codex threads `CODEX_CA_CERTIFICATE` there. That alone does not switch them: the profile is read only with `-p looptender`, and neither BB nor Codex offers a variable that selects a profile (`codex --help`, `codex app-server --help`, 0.173). Two ways would close the gap, and neither is built or decided:
  - BB offers a profile or extra arguments for its Codex launches.
  - A person points BB's threads of one project at a Codex home used only by BB, through `CODEX_HOME` in the same project environment, with the pointer in that home's own `config.toml` and the certificate variable beside it. Every launch of that home would carry the certificate, so the reason for D15 would not apply to it. This changes where the pointer lives and needs a decision first.

  Until then BB's Codex threads are not switched. looptender does not set BB's environment itself, and would do so only through a person's action in Studio that has been reviewed. A machine-wide variable (`launchctl setenv` and the like) is not used.
- **Keeping the built-in behaviour.** Codex decides that a provider is OpenAI's by its `name`, and only then compresses the request body and sends `x-codex-routing-hint` [source, observed]. The entry is therefore named `OpenAI`, and repeats the built-in provider's `supports_standalone_web_search`, `include_internal_metadata` and the organisation and project headers (`OpenAI-Organization`, `OpenAI-Project`, from the session's environment when set). The front removes those two from a request it sends with another subscription's login, so nothing of the session's own organisation travels with the lender's. Against the stand-in, the model request then carried the same headers as one on the built-in provider, except `version`, and was sent as a POST where the built-in provider asks for a WebSocket first. The address deliberately does not end in `/backend-api/codex`: with that ending Codex first asks `chatgpt.com` directly where to route the workspace [observed], which could send requests past the front.
- **What the front cannot read.** The model request's body is compressed, so the front does not learn the model from it, and the router decides for Codex without one. A model a subscription cannot serve is therefore not skipped ahead of time (R19 applies only after the provider's answer).
- **Off.** `router off` first rewrites the profile to the provider's own address with the secret removed and rotated, then deletes the file. A profile someone changed since it was written is left as it is and named. A launch with `-p looptender` goes only through the front: while the front is not running it fails, with no fall back to its own login, unlike a launch without the profile. After `router off` such a launch no longer finds the profile. `router on` and `router off` both say so, and the person removes `-p looptender` and the certificate variable from those launches, headless loops' `extra_args` and `env` included.
- **Still to verify:** X5 (see [Codex against the provider](#codex-against-the-provider-2026-12-11)), and whether a running Codex session reads its profile again.

### Antigravity

Antigravity does not fit the proxy shape, and the design does not force it to.

- Its subscription traffic cannot be pointed at a local address in any documented way, so there is nothing for a front to forward.
- It documents no way to choose a login at launch either: one login, kept in the system keyring and shared by its app, CLI and extensions. The accounts catalog reflects this already: it accepts only the `inherited` selection for Antigravity, so two Antigravity entries are two labels for one login, not two subscriptions.
- **What switching means there, then:** a person signs out and in with the official tool (`/logout`, then sign in), and looptender's part is everything around that: it shows each window's use and reset from the usage command the catalog already reads, warns before a window runs out, names the moment and the exact command, and at the limit goes on to the later steps of the order in [What the person sees](#what-the-person-sees) (a smaller model, then a takeover to another provider). looptender does not sign out or in.
- If Antigravity later documents a login directory or profile chosen at launch, it becomes a catalog `explicit_directory` provider and gains switching **at launch** (a headless route starting on the subscription with room), which the catalog and routes already model. Switching inside a running conversation would still need an endpoint override.
- Its own list: A1, any supported way to select a login per launch; A2, any endpoint override for the subscription login; A3, what its limit answer looks like through `agy`.
- Answered on 2026-12-11 with `agy` 1.5.28 in [Antigravity in route lists](antigravity-routes.md): A1, no supported way (one keyring login; the undocumented data-directory flags do not separate it); A2, none documented for the subscription login; A3, not documented and not distinguishable from a restriction, so a failure stays unknown and the `/usage` reading is shown as evidence only.

### Grok Build

Grok Build (formerly Cursor; its identifiers in looptender stay `cursor`) was added to the list by the owner on 2026-12-11. What follows was read on 2026-12-11 from its public documentation ([settings reference](https://docs.grok.com/build/settings/reference), [enterprise](https://docs.grok.com/build/enterprise), [network configuration](https://docs.grok.com/build/agents-window/enterprise/network-configuration), [headless scripting](https://docs.grok.com/build/cli/headless-scripting)) and from the help of the installed CLI (`grok` 1.0.106), run with network access denied. Nothing was signed in, read from a login, or sent to the provider. **[docs]** is the public documentation, **[help]** the CLI's own help text; everything is [unverified] until a stand-in check shows it.

| A profile says | Grok Build |
|---|---|
| **A usage or quota reading** | `grok usage [--json]`: "Print your plan's usage limit", which "needs Grok's background service" [help]. The documentation pages read do not mention it. Run on 2026-12-11, it took Grok's shell route, which refuses without reading the account: exit 1, no connection, no reading, so what it reports (windows, resets) is still not known ([the check](../cursor.md#grok-usage-on-1-0-106)). |
| **A login directory chosen at launch** | `GROK_HOME`, default `~/.grok`: "Home for config, auth, sessions, skills, plugins, and logs" [docs]. No flag for it [help]. |
| **Where the login lives** | `auth.json` in that home [docs, named on the enterprise page only]; a keyring is not mentioned. |
| **Who refreshes it** | The browser and device-code logins are "Refreshable" [docs]; that the CLI refreshes them itself is implied, not stated. |
| **How the agent is pointed at a local address** | `GROK_XAI_API_BASE_URL` is "for API-key auth" only. A `base_url` under `[model.<id>]` in `config.toml` is a "Provider endpoint", and `GROK_MODELS_BASE_URL` / `GROK_MODELS_LIST_URL` move the model list [docs]. Whether any of them carries the grok.com subscription login to another address is **not documented**. |
| **The real upstream** | Subscription inference and settings go to `cli-chat-proxy.grok.com`, sign-in to `auth.x.ai`; `api.x.ai` only with an API key [docs]. Inference streams over HTTP/2 bidirectional streaming by default, falling back to HTTP/1.1 server-sent events [docs]. |
| **Identifying a conversation** | A session id can be chosen at start (`--session-id <uuid>`) [help]; whether it appears on the wire is not documented. |
| **Naming the account in a request** | Not documented. |
| **A limit answer** | Not documented: no status, error type or reset time. |
| **A long-lived token** | `XAI_API_KEY` is API-key use, billed apart from the subscription; none for a subscription login is documented. |

**Whether a router profile is possible.** Not on what is documented. Grok Build has the two things the catalog needs to connect a second subscription beside the first (a login directory per launch, and a usage command), but none of the three things the front needs is documented for the subscription login: an endpoint override that keeps that login, a way to tell which conversation and account a request belongs to, and a structured limit answer. A profile would need, in order:

- G1: an override that sends subscription inference, with its own login, to a loopback address. A stand-in check with a made-up login in a `GROK_HOME` made for the test can answer it without a request to the provider, as X1 did for Codex.
- G2: a transport the front can forward. The front forwards one request and streams one answer; HTTP/2 bidirectional streaming is new ground for it, so the client must fall back to server-sent events behind the front, or the front grows a second transport.
- G3: the login read from `auth.json` without a prompt and without refreshing it.
- G4: the conversation and the account named in the request, so routing can be sticky and the account swapped with the login.
- G5: a limit answer that can be told apart from every other error, and the forms of `grok usage --json`.
- And a second Grok Build login of another account. The owner has one, so there is nothing to switch to yet.

G1 was checked with a stand-in on 2026-12-11 ([Grok Build through ACP](grok-build-acp.md#inside-a-conversation-through-the-router-g1)): `--cli-chat-proxy-base-url` sent an external-auth login's token and its inference (`POST /responses`, HTTP/1.1 to an `http://` address) to the stand-in. A grok.com browser or device-code login was not tested, so G1 stays open for the subscription login. That note recommends switching at launch through `GROK_HOME` before this profile.

**Until then**, Grok Build is treated as Antigravity is: looptender shows its usage from `grok usage --json` on installs where Grok answers on the daemon route, and nothing where it refuses ([the reader](../cursor.md#grok-usage-reader)), warns before a window runs out, and at the limit goes on to the later steps of the order (a smaller model, then a takeover to another provider). Its catalog entries stay `externally_managed`, as [accounts.md](../accounts.md) describes.

### Order

Claude Code first, because it is the owner's daily limit and its first slice exists. Then Codex, as a second profile on the same front: X1 and X2 hold, and the front and router parts are built; the pointer is a profile a launch opts into ([D15](#decisions)). Antigravity last, and as the smaller job described above, not as a router provider.

### Between providers

Moving a conversation from one provider to another stays a takeover with a brief. A header swap cannot continue a conversation on another provider's model. The router and the takeover meet in one place: the takeover is considered only when the router reports no room on any subscription of the provider (step 3 of the order).

### What in the first slice is Claude-specific

The routing decision carries nothing of a provider. The front's types are neutral (`Ask`, `Decision`, `Outcome`, `Decider`), and what it knows of a provider is a profile: the paths it forwards, refuses and routes; the conversation and account headers; the limit header prefix; the headers removed with another login; a body reader for the model; a body rewrite (Claude Code only); and how a 429 is classified (Claude Code by a unified status of `rejected`, Codex by the answer's error type; a 429 that is not classified as a limit is reported as not a limit on every path, and holds and moves nothing). The outcome carries a positive limit flag set only by that classification; the router holds or moves on that flag alone, so a 429 whose body is cut midway is never turned into a limit by the cut. A profile is served at the root (Claude Code) or under a path prefix with its own upstream (Codex under `/codex`). Still specific to Claude Code: the pointer, `router on` and its checks, the keychain reader, and the test stand-in's credential kinds.

## Security review of the local listener

| Threat | Defence |
|---|---|
| A web page calling the port | `Host` must be `127.0.0.1:<port>` or `localhost:<port>`; no CORS answers; requests carrying `Origin` are refused. Same guards as the panel's listener. |
| Another local program of the same user | It could already read that user's logins; the listener gives it nothing new. The client secret still stops accidental use. |
| Another user on the machine connecting to the port | Without a valid client secret a request is never given another subscription's token. It is forwarded unchanged or refused, which gives the caller nothing it did not bring. |
| Any other program holding the port when the front is not (observed with sessionpipe's pool, S6) | The serious one: sessions would send their own login to it. **The default defence is TLS on loopback with the front's own certificate** (V11, holds): a client told to trust that certificate was seen to refuse another certificate on the same port, with the handshake failing before any request or login was sent. A program without the key cannot stand in for the front. In addition: the port is fixed per user, outside the ephemeral range, and never moves under running sessions (R25); the system holds the socket from login where it can (D); the pointer check rewrites the pointer at once when the port is held by something that is not our front. |
| What the listener must never become, restated for the metadata rewrite | The rewrite makes a routed request name the account whose token it carries. It is never used to make a request name an account other than the one serving it. |
| The client secret leaking | It is never sent to the provider: the front removes its header, and when a session is pointed back at the provider's own address the same write takes the secret out of the headers variable and the secret is rotated. It travels in a request header, never in the URL, so it does not appear where a client shows or reports its base URL. The front removes the header before forwarding, so the provider never receives it. The settings file is made `0600` when the pointer is written; a directory others can write is refused. The secret only selects routing; it is not a provider credential and cannot mint one. `router rotate` issues a new one; the old stays valid until its sessions end. |
| Using the listener to reach other hosts or sensitive paths | One fixed upstream host per provider profile; a path allowlist; credential-minting and billing paths refused (V16). |
| Request smuggling and header leaks through the front | Ordinary reverse-proxy hygiene, each with a test: hop-by-hop and `Proxy-*` headers are removed; a request whose length is stated twice with different values is refused; one with both a chunked body and a stated length is read as chunked, as the standard says, and sent on as one request with one framing, so the provider can never read it two ways (the Go standard library drops the stated length before a handler can see it, so refusing it would mean parsing connections by hand in the one process that must stay dull); the upstream `Host` is fixed, never taken from the request; header size and count are capped; a session that goes silent while sending a request body is cut off after two minutes of silence, a bound on silence and not on the whole upload, so a large body on a slow connection is not cut; the client secret's header is never forwarded; nothing from the provider's answer is used to choose where to connect (no redirects followed); a proxy named in the environment is used only for an `https` upstream, where it carries an encrypted tunnel and sees no header (never using one would cut the front off on a network that requires it, where the session alone would still work). |
| Answer headers that identify the serving account | The provider's answers carry `anthropic-organization-id` and `anthropic-workspace-id`. The front passes answer headers through unchanged, these included, so the client sees the serving subscription's, as it sees its limit headers. The front never logs, stores or reports them: only the limit headers go to the router. |
| Tokens in memory | Access tokens only, until expiry; never in a core dump setting we control, a log or an error text. Errors name the subscription's label, never a value. |
| Large or slow requests exhausting the front | Body cap, header and idle time limits, a cap on concurrent requests per client. Over a cap the request is passed through unbuffered (no retry) rather than refused. |
| Private channel abuse | A Unix socket in a `0700` directory, peer user checked; a named pipe with a user-only access list on Windows. |
| The loopback certificate itself being misused | See below: it is a leaf that cannot sign anything, valid only for loopback names, and never enters a system trust store. |
| What the listener must never become | A way to disguise which account is asking. The front attaches a subscription's real token, makes the request name that subscription's account (the one rewrite above), and changes nothing else. |

### The loopback certificate

- **It can be set from settings.** It was expected that a client running on Node would read an extra trusted certificate only from its launch environment. Checked (V11): Claude Code accepted the certificate when it was named by `NODE_EXTRA_CA_CERTS` in a settings `env` value as well as in the launch environment. The settings value in that check was given per launch. Checked again on 2026-12-30 with Claude Code 2.1.354 against a stand-in on loopback, with a made-up token, a scratch home and every other connection refused: the entry in a `settings.json` file works at launch; a running session follows on its next turn when its settings gain an `https` address and the entry together; with another certificate on the port the handshake fails and no request is sent.
- **It is kept across restarts.** In the same check a running session failed when the front came back with a new certificate at the same path, until its settings were written again, and went on when the front came back with the same one. So the front makes the certificate and its key once per router folder and reads them again at each start. `front-key.pem` holds the pair, written in one step; `front-cert.pem` is a copy of the certificate alone, which the front writes again when it is missing or different. It makes a new pair only when the pair is missing, damaged, readable by others, not valid yet (a clock that was ahead), or within 30 days of its end (397 days). A front that is running looks every hour, writes `front-cert.pem` again when it differs from its own certificate, and makes the new pair itself: the connection that finds the certificate due is still answered with the old one while that is valid, and later ones with the new one. If the new pair cannot be saved, it goes on with the old one and tries again after five minutes; `router status`, `doctor` and Studio say that the certificate was not renewed and when it ends. Fronts started on the same folder take a lock for this and share one pair. Sessions running when the certificate changes need a restart, or switching turned off and on.
- **Limits.** Settings that already carry their own `NODE_EXTRA_CA_CERTS` are refused by `router on` and Studio's switch, and left as they are: the variable names one file, and the router's certificate needs it. The refusal says to remove that setting by hand first; it can be put back after `router off`. While it is out, those sessions do not trust the certificates it named. Adding certificates to `front-cert.pem` does not work, because the front writes its own copy again when it starts. The key is a file in the router's folder that only this user can read, so a program running as this user can read it too. How a running Codex session takes a changed certificate is not verified.
- **Where else that variable can be set.** Claude Code's documentation gives the order, highest first: managed settings, the command line, a project's `settings.local.json`, a project's `settings.json`, the user's `settings.json`; an `env` entry in any of them replaces the value from the shell ([settings](https://code.claude.com/docs/en/settings), [environment variables](https://code.claude.com/docs/en/env-vars)). The user-against-shell and project-against-user cases were also seen in the 2026-12-30 check.
  - *Managed settings.* `router on` and Studio's switch read this computer's `managed-settings.json` and the files in `managed-settings.d` beside it, and refuse when one sets `NODE_EXTRA_CA_CERTS`, `ANTHROPIC_BASE_URL` or `ANTHROPIC_CUSTOM_HEADERS`. The refusal names the file and the variable, never the value. A file there that cannot be read, is not JSON or is larger than 1 MB is passed over, so it blocks nobody; if Claude Code does read it, its sessions refuse the front. Managed settings that reach Claude Code another way (a device-management profile, or the organisation's server) are not seen. Turning switching off never asks about managed settings.
  - *The shell.* `router on` and Studio's review say so when `NODE_EXTRA_CA_CERTS` is set where they run: while switching is on, sessions trust the router's certificate instead of the certificates it names. A value set only in another shell is not seen.
  - *A project.* A project's own settings are not read. If they set `NODE_EXTRA_CA_CERTS`, sessions in that project refuse the front, and their turns fail before a request is sent. Remove it there, or turn switching off.
  - *Claude Desktop.* The documentation says a session there can ignore the settings value when its environment already sets the variable. Not tried.
- **Going back to an earlier version.** Run `looptender router off` and `looptender router service remove` first, then install the service again with the earlier version. An earlier version does not keep the certificate, and its Studio does not repair a service set up with one.
- **When the trust entry does not take,** every pointed session would fail its handshake, which is worse than no router. The fallback is concrete: the front counts failed handshakes, the pointer check treats them as "front unusable" and un-points ([The pointer check](#the-pointer-check-c-in-detail)), and the person is told "sessions do not trust the router's certificate on this build; switching is off until this is fixed". `router on` first makes one connection of its own through the client's trust settings where it can, and refuses if that fails.
- **What the certificate is.** Trusting a file is a risk of its own: if it were a certificate authority, anyone who obtained its key could sign a certificate for the provider's own host and read every connection of that user's client. So:
  - a self-signed **leaf** certificate, marked as not a certificate authority, which cannot sign others;
  - valid only for `127.0.0.1` and `localhost`;
  - an ECDSA key, kept `0600` in the state directory, made on this machine when the front first starts, never made from a login, and never leaving it;
  - never added to the system's or the keychain's trust store; the only thing that trusts it is the one client setting;
  - `router off` and the pointer check remove the trust entry together with the pointer, and `router service remove` deletes the certificate and its key once no settings are pointed at the front. `router off` keeps them, because the service stays installed.

## Phased plan

Each phase is one or two small draft pull requests.

1. **Decision function.** `internal/router/route`: order, pins, soft and hard thresholds, cold points, switch-back, holds, model availability, "what never causes a switch". Pure, table tests. No I/O.
2. **The front against stand-in upstreams.** `internal/router/front` and a hidden command: listener, guards, bounded decision call, pass-through on every failure, one retry before the first byte, streaming, drain. Tokens are test strings; upstreams and the router are local test stand-ins. Tests are the failure model: router absent, router killed mid-stream, slow decision, 429 and 401 before the first byte, 5xx, a stream cut by the upstream, a hung upstream, a stop signal with streams open, the port already taken, two conversations placed at once, body over the cap, wrong `Host`, wrong secret.
   - **2a, independent of 1 and 2:** the mode setting, mode `sessionpipe` (reading the pool, the decision changes, the standing warning, `pool_down`) and the detection table. No listener, no credential.
   - **Then, before anything else is built: the supervised verification** of the provider assumptions ([What must be verified](#what-must-be-verified)). V1 is the premise of rule 2; if it is false, the front, the pointer and the fail-open path all change, and phases 3 to 5 would be built on the wrong shape.
3. **Router process, private channel, state**, and `looptender router status`. Still stand-ins.
4. **The pointer**: write and remove with byte-exact restore, the pointer check, `router on|off`, the uninstall order. Tested in temporary directories only.
5. **Services** on macOS and Linux. Windows follows the first release.
6. **Reading a real login.** Claude Code on macOS is built ([as built](#claude-code-on-macos-as-built)); Linux and Windows readers and Codex follow. Before it: V1, V3, V8, V13 and V14 answered, AGENTS.md amended (open question 4), and the owner's answers to questions 1 to 4. It holds the per-system store readers, the idle-subscription decision, and the verifications below, run with the owner.
7. **Surfaces**: doctor, panel, menu, notices, the usage records.
8. **Per-conversation and per-lane choice**; the #512 hand-off.
9. **Other providers.**

**The smallest first slice** is phases 1 and 2: the front and the routing decision against stand-in upstreams. It reads no credential, writes no setting, registers no service and is reachable only from tests and a hidden command, so it can merge before any decision about credentials. It proves the claim the whole design rests on, that a dead or slow router is invisible to a session.

**Size, honestly.** sessionpipe's pool is about 2,700 lines of TypeScript without tests, for one provider and one process. Ours has two processes, three operating systems and the surfaces:

- phases 1 and 2: about 1,500 to 2,000 lines of Go including tests;
- phases 3 to 5: about 3,000 to 4,000, of which Windows service support is new ground for the project;
- phases 6 to 8: about 2,500 to 3,500;
- in all, expect the upper end of 10 to 14 pull requests and about five weeks of lane time at the current review and CI pace for macOS and Linux, not counting Windows or a second provider. The independent review judged the earlier "three to five weeks including Windows" optimistic, and it was. The live steps in phase 6 need the owner present, and each [unverified] item that turns out false costs a redesign of its part.

## Verification results

Checked on 2026-11-24 with a harness kept outside the repository: a stand-in for the provider's API that records names, kinds and lengths only, and a sink given to the client as its proxy for every other host, which refuses each connection and records the host name. Sessions were throwaway non-interactive sessions of Claude Code 2.1.326 in the directory of a second subscription ("the spare"), pointed by their launch environment or by a per-launch settings value. No directory that a real session uses was pointed or edited. No token, account id or e-mail address was written to any file or output.

In the stand-in checks nothing reached the provider: the stand-in was the only upstream, and the sink refused every other connection (about 11 per session, all to the provider's API host directly). Seven real requests were then sent in two short runs, described below.

**Three caveats on everything in this section:**

1. It was seen in non-interactive (print mode) sessions on one build of Claude Code. Interactive sessions and other builds are untested.
2. Where a result says "from settings", the value was given per launch with the client's settings flag, not written into a settings file of the spare's directory. Only V15 used a real `settings.json`, in a directory made for the test.
3. Accepted requests today say nothing about what the provider does over days of routed traffic. The first real use should be the owner's own loops, switched on by the owner, and watched.

| # | Result | What was seen | What it changed here |
|---|---|---|---|
| V1 | **Holds** | With no token variable, the session sent a bearer of the subscription-login kind to the custom address, from the launch environment and from a settings value. | The main design stands. [If the session's own login does not reach the front](#if-the-sessions-own-login-does-not-reach-the-front) is not needed for Claude Code. |
| V2 | **Holds** | A header named in the client's extra-headers variable arrived on every request. | The client secret travels as designed. |
| V3 | **False without the extra setting** | Without the first-party setting, four feature flags are missing from requests; with it they are sent. The reported context window was the same. | The setting is part of the pointer. Full parity with a direct session is still unproven: a direct request cannot be seen. |
| V4 | **Holds, in another shape** | The conversation is in a header, `x-claude-code-session-id`. `metadata.user_id` is a JSON object inside a string with three keys: an account id, a device id and a session id. | The front takes the conversation from the header. The rewrite is one value, the account id, replaced in place by one of the same length. |
| V5 | **Holds** | A request with the other subscription's token and the account id rewritten in place was accepted, four times in two runs. | Routing works as designed for Claude Code. |
| V6 | **Observed** | A cut stream: retried about ten times, then asked again without streaming. A 500: retried about eleven times over two and a half minutes. A refused connection: retried for about three minutes. A 401: one retry, then a failure within three seconds. A 429 with limit headers: no retry. No answer at all: still waiting after 130 s. | A front restart of seconds is covered by the client's own retries on every system. The front must never answer 401. |
| V7 | Not run | Needs an expired token. | The idle-subscription question stays open. |
| V8 | **Holds where tested** | macOS: reading the spare's login item (value discarded, exit status only) worked without a prompt from a terminal and from a launchd job in the logged-in domain. | A job with nobody at the screen was not established: starting one in the background domain did not work the way it was tried. Linux and Windows not run. |
| V9 | **Partly** | Routed requests are cached normally on the serving subscription. The first routed request of a new conversation was already a full cache read. What wrote that cache is not known: the earlier run of this check, about 25 minutes before, is one candidate, but the main subscription is the owner's live one and any of its sessions with the same start of prompt could have written it minutes earlier. So this shows a cache is shared across conversations of an account; it does not show how long a cache lives. | The cost of a switch was rewritten, and the cold point now takes the cache lifetime from the request ([Routing](#routing)). Whether a cache follows a conversation across accounts was not observable: the spare was at its weekly limit, so its own requests were refused and wrote nothing to compare. |
| V10 | **Holds for the names** | See the list below. An ordinary answer carried the weekly headers and not the five-hour ones. | A reading is merged into what is known of a subscription, not put in its place. The values were not recorded, so their forms are unverified; the reader accepts one form and treats anything else as unknown. |
| V11 | **Holds at launch** | A self-signed leaf certificate that cannot sign others, valid for loopback only, was accepted when named in the launch environment and in a settings value. Untrusted, the connection was opened, the handshake failed, and no request and no login were sent. | TLS on loopback is the default defence for the port ([Security review](#security-review-of-the-local-listener)), with a fallback when the trust entry does not take. A session that gains the entry while running was not tested. |
| V12 | **No bound seen on the client** | The client waited four minutes on a silent stream. | The front's silence bound is off unless set (R24). How often the provider sends something is still unknown. |
| V13 | **Holds as far as tested** | No request header names an account. Three headers carry an id that is neither account's: the session's, the prompt's and the single request's. The account is named only inside `metadata.user_id`, beside a device id. Routed requests that changed nothing else were accepted. | The one-value rewrite is enough. This rests on four requests. |
| V14 | **Partly** | A served 429 with limit headers is shown as the session's own limit; a new session afterwards worked, so nothing was stored across sessions. "Almost full" headers changed nothing visible. | Passing the serving subscription's headers through is right for a 429. Inside one long interactive session: not tested. |
| V15 | **Holds for a change, false for a removal** | A running session of two turns followed a change of the base URL in its `settings.json` on its second turn. In a second test the key was removed between the turns: the second turn still went to the old address. (Made-up token, a directory made for the test, the stand-in only.) | The pointer check and `router off` rewrite the pointer first (the provider's own address, and the headers variable without the client secret) and remove the keys later ([What the person sees](#what-the-person-sees), R6). A third test changed only the headers variable between two turns: the second turn carried the new value. |
| V16 | **Partly** | The only path asked of the base URL is the message path. Everything else the client does goes to the provider's host directly. | The front's path refusals cannot break those calls. The paths of an interactive session (status and usage screens, attaching a file) are not known, including whether any ends in a slash, which the front refuses. |

**The real requests.** One session in the spare's directory, pointed at the harness in a mode that forwards only to the provider's API host over TLS, with a fixed cap on requests and a check before each routed request that it names exactly one account. The spare was at its weekly limit.

| Run | # | Sent as | Status |
|---|---|---|---|
| 1 | 1 | the spare's own login, unchanged | 429 |
| 1 | 2 | the same request, the main subscription's token, account id rewritten | 200 |
| 1 | 3 | next turn, the main subscription again | 200 |
| 1 | 4 | next turn, back on the spare's own login | 429 |
| 2 | 1 | the spare's own login | 429 |
| 2 | 2 | the main subscription, rewritten; client-reported usage: cache write 0, cache read 18,004 | 200 |
| 2 | 3 | next turn, the main subscription; cache write 0, cache read 18,044 | 200 |

No answer carried a header that looked like a warning. The session did not notice the change of subscription: its own subscription was at its limit, and its turns succeeded.

**Limit header names on real answers**, all beginning `anthropic-ratelimit-unified-`: `status`, `reset`, `representative-claim`, `fallback-percentage`, `overage-status`, `overage-disabled-reason`, `7d-status`, `7d-reset`, `7d-utilization`; on a 429 also `5h-status`, `5h-reset`, `5h-utilization`, `7d-surpassed-threshold`, `upgrade-paths`, with `retry-after` and `x-should-retry`.

**Codex, first look** (CLI 0.163.0, two throwaway sessions against the stand-in only; nothing reached a provider):

| # | Result | What was seen |
|---|---|---|
| X1 | **Holds** | With a custom base URL the session sent its ChatGPT login and a `chatgpt-account-id` header to the stand-in. |
| X2 | **Settled** | By default the model request is a WebSocket upgrade, with no fall back to a POST when refused. A custom provider entry with `supports_websockets = false` sends `POST /responses` instead, keeps the sign-in, and carries a client header. The conversation is named in `session-id` and `thread-id` headers. |
| X3 | Partly | Besides the model request the session asks the base URL for `/models`; everything else goes to the provider's host directly. |
| X7 | **Holds for the file store** | The login is a file readable by the same user, with tokens valid for days. The keyring store was not tried. |
| X4 to X6 | Not run | They need a request with a second account's login. The two Codex logins available were the same account signed in twice, so there was nothing to switch between. |

**Where the figures come from.** The statuses and header names are from the harness's record. The two cache-read counts, the "about 25 minutes" between the runs, the feature flags (including the extended-lifetime one) and the client versions are from the clients' own output or from the times the runs were made, not from a record file.

**Codex names the account in a header** (`chatgpt-account-id`), not in the body, so its rewrite is a header swapped with the login and its body is never changed.

### Codex against stand-ins (2026-12-11)

Codex CLI 0.173.0, `codex exec` sessions in a Codex home made for the test, holding a made-up ChatGPT login (an `auth.json` with fictional tokens and a fictional account id). Each session was pointed by a custom provider entry in that home's `config.toml` at a stand-in on loopback that records header names, the kind and length of the credential and whether it carries the expected fictional account id, never a value. A sink given to the client as its proxy refused every other connection and recorded the host. No real Codex home was read or changed.

**What went wrong first.** Codex sends some of its own calls without the proxy setting. In the first three sessions those calls reached `chatgpt.com` directly, about four connections per session, carrying only the fictional token. Every later session ran under a macOS sandbox profile that allowed loopback connections only, and the client's own log showed no connection beyond loopback.

| # | Result | What was seen |
|---|---|---|
| X1 | **Holds** | The ChatGPT bearer (a token of the login's kind, of its length) and `chatgpt-account-id` with the login's account id arrived on `POST /codex/responses` and `GET /codex/models`, with the client-secret header named in `http_headers`. No other header and nothing in the body named the account, the user or the e-mail address. |
| X2 | **Settled** | A custom provider entry sends `POST /responses`, with or without `supports_websockets = false`. The bare `openai_base_url` asks for a WebSocket first and, answered 426, sends the POST. |
| X3 | **Answered** | Only `/models` and `/responses` reached the base URL. Everything else (connectors, usage and telemetry calls, sign-in refresh) went to `chatgpt.com`, `ab.chatgpt.com` or `auth.openai.com` directly. |
| X6, client side | **Holds against a stand-in** | A 429 with error type `usage_limit_reached` was shown once as "You've hit your usage limit … try again at <time>", with no retry. |
| X7 | **Holds for `auth.json`** | A file of the same user, read without a prompt; its access token carries its expiry. The keyring store was not tried and is not read. |
| Refresh | **Observed** | A 401 on the model request made Codex refresh its own login with `auth.openai.com` (and, refused, retry and refresh again until it gave up). Without a 401 and with a login that was not near expiry, `auth.json` was left untouched. Codex reads `auth.json` again before it refreshes. |
| Certificate | **Holds from the launch environment** | With `CODEX_CA_CERTIFICATE` naming the front's kind of leaf certificate, an `https` base URL on loopback worked; without it the handshake failed, no request was sent, and the client kept reconnecting. `config.toml` offers no such setting. |
| Profile | **Holds** | With `-p looptender`, `$CODEX_HOME/looptender.config.toml` layered over a `config.toml` that names no provider sent the session to the stand-in over `https` with `CODEX_CA_CERTIFICATE` set. Without `-p`, nothing reached the stand-in. |
| Provider name | **Observed** | An entry named `OpenAI` made the request compressed and carry `x-codex-routing-hint`, as on the built-in provider; any other name sent neither. With a base URL ending in `/backend-api/codex`, Codex asked `chatgpt.com` for workspace routing first and, refused, failed the turn. |
| X4, X5, X6 | See below | Three real requests, 2026-12-11. |

**Still unverified:** how long a prompt cache lives; a session that gains the trust entry while running, and the trust entry in a settings file; a session pointed at the provider's own address by the setting; interactive sessions; other Claude Code builds; a job with nobody at the screen reading a login (V8); whether the official tool can refresh an idle login without a model request (V7); whether a cache follows a conversation across accounts (V9); the forms of the limit header values (V10); the paths an interactive session asks for (V16); whether a cache follows a routed Codex request (X5), whether the provider ever compresses Codex's limit answer, whether a running Codex session reads `config.toml` again, and Codex's paths for voice and other WebSocket calls, which the front does not forward; and what the provider does with routed traffic over time.

### Codex against the provider (2026-12-11)

The owner allowed at most four real requests between two Codex logins of different accounts and different plans, stopping at the first rejection, warning or unexpected answer. The front and the router ran from this branch's build on loopback with a router directory, catalog and pointer record made for the check; neither login's `config.toml` or `auth.json` was written, and no profile was written into either home. A small client read the first login's `auth.json` into memory, replayed the request body captured from the stand-in (the one-word prompt, sent uncompressed) to the front's `https` address with the client secret, and printed only the status, the `x-codex-*` rate headers, the names of the other `x-codex-*` headers, the error type of a refusal, whether the stream completed and whether the provider reported any cached input. The router's order put the second login first, so a new conversation from the first login's session would be placed on it.

| # | Request | What was seen |
|---|---|---|
| 1 | Client secret, new conversation | 200, completed. The router counted the decision as routed to the second login, but the rate headers matched those of request 3, which carried the first login's plan type. |
| 2 | No client secret, the same conversation | 200, completed, passed through on the first login. |
| 3 | Client secret, new conversation | 200, completed, plan type of the first login. The router did not route it, although its order put the second login first. |

Three requests were sent; the fourth was not. Request 3 was sent before the result of request 1 had been understood.

**What happened to request 1.** Replaying the same three requests at a stand-in, with made-up logins whose account ids have the same form, routed requests 1 and 3 to the second login. Against the provider, request 3 stayed on the first login, so after request 1 the router had stopped offering the second login, and the answers that reached the client all came from the first login. The front missed no decisions. At the time, the only answers to a borrowed login that the front retried on the session's own login without showing the client anything were a 401 and a 429 with `usage_limit_reached`; now a borrowed 401, 403 or 429 of any kind is. Request 1 was therefore most likely refused on the second login, with a 401 or as that login's usage limit, and then served on the first login. Which of the two it was was not recorded, because the front tells the router and nobody else.

| # | Result |
|---|---|
| X4 | **Not answered.** The one request routed to the second login was most likely refused or answered at that login's limit, and was served on the session's own login instead, which is the designed fall back. Whether the provider accepts a bearer and `chatgpt-account-id` from another account remains open. The second check below answered it. |
| X5 | **Not answered.** All three answers came from one account. Each reported cached input, the first included, under a prompt cache key that account had not used before, so part of a prompt is cached without that key. |
| X6 | **Header forms answered; limit answer not seen.** The rate headers are `x-codex-primary-used-percent` (an integer, `0`), `x-codex-primary-window-minutes` (`10080`), `x-codex-primary-reset-at` (Unix seconds), `x-codex-primary-reset-after-seconds`, and the same four for `secondary`, where the window was `0`, the reset time empty and the percentage `0`: that plan had one weekly window and no five-hour window. Also present: `x-codex-active-limit`, `x-codex-primary-over-secondary-limit-percent`, `x-codex-credits-unlimited`, `x-codex-credits-balance`, `x-codex-credits-has-credits`, `x-codex-plan-type`, `x-codex-safety-buffering-enabled`, `x-codex-safety-buffering-faster-model` and `x-codex-turn-state`. The router reads the weekly window and skips the empty one. No 429 reached the client. |

**What the check showed about the router, and what changed.** A subscription the router had stopped offering after a 401 or a limit still showed in `router status` as "login readable, can take requests", and nothing recorded which login served a routed request or why a borrowed login was refused, so a person could not tell from the router's own output that routing was not taking place. `router status` now shows why a subscription is not offered, how many routed requests each served, and the status and error type of the last refused borrow (see [Claude Code on macOS, as built](#claude-code-on-macos-as-built)), and a rerun reads them there. The front also forwards Codex's `Accept-Encoding: zstd,gzip`, which the replay above did not send: a usage-limit answer compressed with zstd cannot be read by the front and is passed to the session without a move. The rerun below answered it for one answer: the limit answer came uncompressed.

#### Second live check (2026-12-11, owner-approved rerun)

This check ran in the real direction, at most four requests, on this branch's build at `9b410b79` with its new status.
- **Session's own login:** the used-up login, at 100% of its weekly window.
- **Borrowed login:** a login of another account, on a different plan, with room.
- **Router order:** the lender first.
- **Before any request:** the used-up login's token was checked in memory and was valid; neither login was refreshed or written, and no profile was placed in either home.
- **The client:** sent the same one-word request with Codex's headers, including `Accept-Encoding: zstd,gzip`. It printed only the status, `Content-Encoding`, the `x-codex-*` rate headers and the other header names, the error type, and whether the stream completed.
- **Which login served:** read from `router status`.

| # | Request | What was seen |
|---|---|---|
| 1 | Client secret, new conversation | 200, completed. `router status`: the lender served 1 routed request, no refusal. The answer's plan type was the lender's. |
| 2 | Client secret, same conversation | 200, completed. The lender served 2; the front reused its decision for the conversation without asking the router again. |
| 3 | No client secret, same conversation, on the used-up login | 429 with error type `usage_limit_reached`, not compressed although compression was offered. `x-codex-primary-used-percent: 100`, weekly window, reset in about 17 hours, plan type the used-up login's. |

Three requests were sent; the fourth was not needed.

| # | Result |
|---|---|
| X4 | **Holds.** A request from a session on one account, sent with another account's bearer and `chatgpt-account-id`, was served by that other account, twice in one conversation. |
| X5 | **Not answered.** It needs the provider's cached-token count, which the check did not print, and a second login with room. |
| X6 | **Answered.** The limit answer is a 429 with error type `usage_limit_reached` and the full rate headers, the used percentage `100`. It came uncompressed, so the front reads it and moves the request. Whether the provider ever compresses it is not known; a zstd limit answer would not be moved. |

The first check's request 1 is consistent with this. A session on the account with room was placed on the used-up login first, was answered with its usage limit, and the front fell back to the session's own login, as designed.

### BB's Claude threads against stand-ins (2026-12-10)

`TestRouterBBThreadAcrossALimit` runs the real `router run` and `router front` in process against a stand-in provider and a stand-in keychain, with fictional tokens and account ids. A temporary home stands in for the person's, with `~/.claude` as BB's directory and main's subscription, and a second subscription, spare, in a directory of its own; `router on` is run with no flags.

| Step | Seen |
|---|---|
| Main answers 429 with its unified status `rejected` | The same request goes to spare; the thread gets a 200 |
| The thread's next turn | Straight to spare; main is not asked |
| A new thread while main is held | Spare |
| A new thread after main's reset | Main again (switch-back; a pinned thread returns at its next cold point, which this test does not wait for) |
| The router stopped | A new thread passes through on its own login; with that login at its limit, the provider's own 429 reaches the thread |
| `router off` | BB's settings file is gone again, as before `router on` |

This is the shape of a BB Claude thread's requests as V1 to V5 saw them; BB itself and a real provider are not involved.

### Live check of subscription switching in BB (to run)

Not run. The coordinator schedules it with the owner (D4: the owner's own subscriptions, each logged in to a directory of its own, at most four real requests, stopping at the first rejection or warning). It checks the as-built path on one Mac: two Claude Max subscriptions, BB's Claude threads, the first at its limit. Account names stay out of this public document; below the first subscription is **main** (the one BB's threads use) and the second is **spare**.

**Before: the owner, at a terminal outside BB (about 10 minutes, no model request).**

1. Install the build under test and check it: `looptender version`.
2. Confirm which directory BB's Claude threads use. Since 2026-12-10 it is the default `~/.claude`; check that the BB project has no `CLAUDE_CONFIG_DIR` setting. If it has one, use `--claude-dir <that directory>` in step 7 instead.
3. Log main in to that directory, if it is not already: `claude auth login` (or `CLAUDE_CONFIG_DIR=<directory> claude auth login`). Then `looptender accounts add --provider claude-code --selection inherited --label main`.
4. Connect spare to a directory of its own: `looptender accounts connect --provider claude-code --label spare`. Sign in with the second subscription in the browser. It must not say "same account".
5. No keychain dialog is expected: on 2026-11-24 reading the item Claude Code wrote worked without one from a terminal and from a launchd job (V8). If one appears at any point, choose **Deny** and stop; the router then holds spare until `looptender router retry`, and every thread stays on its own login.
6. `looptender router service install`, then `looptender router service status`: both units registered, answering.
7. `looptender router on`. It prints the plan-terms line, "Subscription switching is on for Claude Code sessions that use …", and "Order: main, spare." If it refuses, it names the missing step; do that step and run it again. (Or turn it on from Studio's Accounts page: the switch, then **Turn on**.)
8. `looptender router status`: on, answering, pointed 1, main "not needed yet", spare "not needed yet".
9. Quit and reopen BB so its Claude threads start with the pointer (sessions already running are covered only after they restart).

**Part A: no real limit needed (no extra requests beyond ordinary use).**

10. Send one message in a new BB Claude thread. It answers as before. `router status`: decisions go up, routed 0; main is the one serving.
11. Stop the router only: `launchctl kill TERM gui/$(id -u)/<core label from router service status>` (launchd restarts it; to keep it down, `router service remove` and re-install afterwards). Send a message in the same thread: it answers on main, unchanged (router down means pass-through). Start it again.
12. `looptender router off`, send a message: answers. `~/.claude/settings.json` is back to its earlier bytes. `looptender router on` again.

**Part B: the switch at a real limit (at most four real requests, the coordinator counts them).** Run only when main is at a usage limit by itself (do not exhaust it on purpose), and stop at the first rejection, warning or unexpected answer.

13. With main at its limit, send one message in a BB Claude thread (request 1 is main's 429, request 2 is the same request on spare). The thread answers without a limit message. `router status`: routed 1, spare "login readable".
14. Send one more message in the same thread (request 3): it goes to spare directly.
15. Start a new BB Claude thread and send one message (request 4): it goes to spare while main is held.
16. After main's window resets, a new thread goes to main again; an old thread returns to main at its next cold point. This needs no extra request beyond ordinary use; check it with `router status` the next day.

**Record for each step:** pass or fail, the time, and `router status` output with labels only. Never record a token, an account id, an e-mail address or a request body.

**Stop and turn it off (`looptender router off`) on:** any 401 or 403 in a routed turn, any warning from the provider, a keychain dialog during a turn, a thread that hangs or shows a connection error, or anything the person did not expect.

## What must be verified

This is the list as it stood before the checks above; results are in [Verification results](#verification-results). No login, account switch or settings change was made to write it.

| # | Assumption | If false |
|---|---|---|
| V1 | Claude Code sends its own subscription login to a custom `ANTHROPIC_BASE_URL` when no token variable is set | The pointer must also set a token, as sessionpipe does; the front then needs the home login to go direct, which weakens rule 2. This is the most important one. |
| V2 | Claude Code adds headers named in a settings variable to every request it sends to the base URL | The client secret has no safe carrier; the front then treats every caller as one client (no per-client order), and a path secret is the worse fallback. |
| V3 | With the pointer's settings, a session has the same context window, models, features and usage display as against the provider's own address. sessionpipe's pool needs an extra, undocumented-looking setting for this, so the plain assumption is probably false without it. | Any difference that remains is a "worse off than without the router" case while the router is healthy, which breaks the first rule. Mode `own` does not ship until the difference is zero or the owner accepts a named one. |
| V4 | The conversation id is readable from a header or from `metadata.user_id` | Stickiness falls back to per client. |
| V5 | The provider accepts a routed request whose `metadata.user_id` was rewritten to the serving account, as sessionpipe's pool sends it | The router stops and the owner decides; an unrewritten request is not tried instead, since it is the less consistent of the two. |
| V6 | What Claude Code does when a stream is cut, and when a connection is refused (retries, how many, how long) | R4 and the Windows restart gap are worse than stated. |
| V7 | An invocation of the official tool refreshes a directory's login without a model request | Idle-subscription option 1 falls; see credentials. |
| V8 | Where the login is stored on Linux and Windows today; and that a background job with nobody at the screen can read the macOS keychain item Claude Code wrote, without a prompt (the item's access list may name only the program that wrote it, and a prompt cannot be answered at the login window) | Phase 6's readers change. If a prompt is needed, reading from the official store works only while someone is logged in at the screen, which pushes the idle-subscription choice towards option 2. |
| V9 | Prompt caches are not shared between accounts; the cache lifetime in use | The cold-point default changes; the rule stays. |
| V10 | The rate-limit header names and the 429 shape for each window | Room falls back to the usage read until corrected. |
| V11 | Claude Code can be told, from settings, to trust one extra leaf certificate for a loopback `https` base URL. Probably false from settings (see [The loopback certificate](#the-loopback-certificate)); also check it from the launch environment. | Expected. The port-takeover defence is the pointer check, with a residual window (R25), and the pointer uses plain `http` on loopback. |
| V12 | The provider sends something on an open stream at least every two minutes | The idle bound in R24 is raised or dropped. |
| V13 | Nothing else in a request ties it to the home account: no account, organisation or session-bound header beyond what V5 covers, and the provider does not bind a token to the client's context | A swapped request may be rejected or flagged. That is a provider safeguard acting on the person's accounts, not a routing failure: the router stops and the owner decides. |
| V14 | Claude Code does not act on the served subscription's rate-limit headers as if they were its own login's (warnings, slowing itself, a stored "limit reached") | A session could behave worse with the router than without. The front would then pass through the home subscription's last known values instead, or none. |
| V16 | Which paths Claude Code calls on the base URL besides the message paths, and which of them the front's refusals would block | A refusal that blocks a call the session makes for itself is narrowed to the paths that mint a credential. Until this is checked, the first slice's broader refusal (anything under the sign-in prefix) must not be pointed at by a real session. |
| V15 | Whether Claude Code re-reads the `env` block of `settings.json` during a session | If it does, the pointer check also repairs running sessions (R6). If not, the gap stays as stated. Either answer is acceptable; it sizes the gap. |

**How each is checked, and who must be there.** The stand-in upstream from phase 2 records, for each request, only header names, the kind of credential, the length of its prefix and its length: never a value.

| Check | How | Owner present |
|---|---|---|
| V2, V4 | Read from a stand-in session that has no login at all (a made-up token variable for that one run) | No |
| V1, V3, V6, V11, V12 (client side), V14, V15, V16 | One throwaway session with a real login, pointed at the stand-in on loopback. The login reaches our stand-in in a header, so this touches a credential. | Yes |
| V5, V9, V10, V12 (provider side), V13 | One real request to the provider on a spare subscription, sent through the front by hand | Yes |
| V7, V8 | Run by the owner in a terminal, and once from a background job | Yes |

Everything can be prepared beforehand. Only the first row runs without the owner.

## Questions that were put to the owner

Answered on 2026-11-24; see [Decisions](#decisions). Kept as asked, for the record. Question 2 is still open.


1. **Reading logins.** May the router read each opted-in subscription's access token from the official tool's own store, read-only, kept in memory only? This is the first time looptender would read a credential.
2. **Idle subscriptions.** If no free refresh by the official tool exists (V7): a long-lived token held by looptender in the system's secret store, or a spare subscription that sometimes needs a person to wake it?
3. **Plan terms.** Routing several subscriptions through one router is yours to decide per account. The design keeps the router off until turned on and each subscription out until added. Is anything more wanted, for example a line in `router on` that says so?
4. **AGENTS.md.** The engineering rules say looptender "never copies credentials". The router copies none between stores, but it reads them and attaches one subscription's token to another session's request, which is a new kind of handling. Proposed sentence, to land with phase 6: "The router reads a subscription's access token read-only from the official tool's own store, keeps it in memory only, and attaches it only to allow-listed provider paths; it never refreshes, stores or copies a credential." Agreed?
5. **The verification session** (the table under "What must be verified"): when, and on which subscription? It comes right after phase 2 and before anything else is built.
6. **Defaults.** Soft 90%, hard 98%, automatic switch-back at cold points, hysteresis at 85%, the decision bound as described. Any of these different?
7. **Scope of the pointer.** Only BB's directory at first, or every Claude Code directory in the catalog?
8. **The front's last act (R13).** Should the front, when it finds its own binary gone, remove the pointer itself before it stops? It is the only file write the front would ever do.
9. **Another program taking the port.** The lab showed sessionpipe's pool sending its bearer to whatever held the old port; here it would be the session's real login. The loopback certificate would close it but probably cannot be set from settings (V11). Proposed: ship with the fixed port, the held socket and the pointer check, state the window, and add the certificate wherever verification shows it works. Agreed?
10. **Windows.** Proposed: after the first release, and with a warning against multi-user machines unless the loopback certificate (V11) works there.
11. **`router_switched` notices.** Off by default as proposed, or on?
