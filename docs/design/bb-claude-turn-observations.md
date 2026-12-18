# BB Claude Code turn observations for service-supervised loops

> Five minutes ago, a BB turn for Example Atlas reported the directory saved as Studio Blue. The route names Studio Green. Current login unknown.

**Needs decision.** This fictional diagnostic would give a person investigating a usage limit two directory selections to compare. A directory cannot identify the signed-in account or establish whose limit applied. Someone can change logins without changing directories. Nothing here installs a hook or enables collection.

## What works today

Run `looptender route-account note -c CONFIG` in the configured loop’s own BB Claude Code thread to [record its directory selection](../accounts.md#which-account-a-bb-route-is-observed-on). A supervisor started there can also report its starting environment. Later checks retain that original time. The generated launchd and systemd services clear `BB_THREAD_ID`, so their supervisors cannot make a new observation. An earlier note can still exist.

The note records inherited selection or a keyed digest of an explicit directory. Naming the usual default path explicitly still counts as explicit. An inherited selection can also match a saved directory a person marked as the default. Status distinguishes no saved match from an unknown result, such as several matches or settings that could select another login. The 24-hour freshness limit does not delete the note.

When a directory differs from the route, current status wording can attribute the limit to the matching account. The directory alone cannot support that claim. The proposed diagnostic would show the discrepancy and leave limit attribution unknown.

## What BB can tell us

The public declarations for [the pinned BB plugin SDK](../../integrations/bb-plugin-keepgoing/package.json) (0.6.104) list only `message.dispatch` in `PluginHookSignatures`. It decides admission, can run repeatedly before execution and can fail a send. Keep observation out of that path.

Separately, `PluginThreadEventPayloads` describes notifications. A dispatched queue entry may precede execution. Active and idle describe thread state. Idle can carry assistant text. A failed turn can lack a turn ID. None supplies the Claude process’s directory or reliably binds every completed turn to a current session. These are declaration findings. Runtime delivery and ordering remain unverified.

## Decisions for the owner

1. **Is partial coverage useful?** Prefer one dated local diagnostic, even if interrupted or failed turns are missed. If every turn must be covered, defer. Never present the last sample as the current login.
2. **Where may observation run?** Prefer a separate, opt-in Claude Code turn-end observer, independent of the [Cortex Stop check](../cortex-check-turn.md#claude-code-stop-hook). Require a metadata-only interface and independently verifiable session and turn ordering first. No such binding has been established. Keep the manual path until then.
3. **What may persist?** Prefer one private record per enrolled loop, separate from manual notes. Expire it after 24 hours and delete on next local access or disable. Dormant files can outlast expiry. If deletion by a fixed deadline is required, defer until that guarantee exists.

## Boundaries for any implementation

A person reviews the executable, scope, data and removal steps before opting in on one device for one service-supervised loop and its primary BB Claude thread. Reject other projects, lanes, fallbacks and providers. Resolve the destination from private enrollment. Local markers can be forged. A report has no authority over routes, account placement, permissions, holds, wakes or sends.

Use only the executing process’s selection and minimal binding metadata. Never accept a caller-supplied path or timestamp. Require equivalent safeguards against competing login selectors. If those checks need credential values or unapproved reads, return unknown. Never inspect messages, transcripts or credentials. Never export or log payloads, paths or identifiers. Store only selection, keyed digest where applicable, source, time and opaque replay protection. A reader with the key can test guessed paths.

Recheck enrollment, route and session generation before writing and displaying. A transfer or rebind invalidates the sample. Reject delayed turns from replaced sessions, even with newer timestamps. Duplicates cannot refresh age. Conflicting samples for one turn, uncertain ordering, unreadable evidence or timestamps over one minute ahead mean unknown. Show disagreement with manual or stated evidence separately. Never silently replace it.

Bound failures and timeouts. Skip capture silently without blocking a turn, retrying or modifying Cortex. Disable revokes enrollment before cleanup, prevents pending writes from completing and hides results immediately. Remove only this observer and its record and key. Report cleanup failures locally. Require fresh consent to restart.

## Evidence required

Use fictional fixtures to prove process context, session replacement, missed callbacks and turn ordering. Compare an enrolled turn with a cleared service environment and a sibling thread. Test default versus explicit paths, ambiguous matches, competing selectors, both clock boundaries, replay, conflicting notes and disable during a write. Inject unsafe storage and timeouts. Verify forbidden readers never run, private data stays out of output and supervision and Cortex behave identically with observation off or failing. Live acceptance remains open.
