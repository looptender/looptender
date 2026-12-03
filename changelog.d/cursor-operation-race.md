Serialize the existing Grok Build cursor adapter's Observe and Send operations
through session and launch-version publication. Sender admission prevents new
readers overtaking a pending send, with a one-second caller-capped wait for an
existing observation and immediate refusal of another sender. Exact incomplete
admission state permits one checked initialization before observation. Generation
changes and old-version removal failures refuse before delivery; post-start
cleanup errors retain the spent attempt. Migration uses matching admission
probes, refuses timed-out acquisition with settlement unknown, and preserves
actual moved/rebased facts and skips final cleanup on release failure, leaving
any remaining continuation state untouched.
Stop remains available for an existing owned wrapper; mixed-version writers,
orphan output and installed/live platform acceptance remain outside this change.
