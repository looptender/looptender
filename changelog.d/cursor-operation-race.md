Serialize the existing Grok Build cursor adapter's Observe and Send operations
through session and launch-version publication. Contention reports unknown or
no-start, generation changes refuse before mutation, and failed old-version
removal blocks launch. Migration recognizes existing target operation locks.
Stop remains available for an existing owned wrapper; mixed-version writers,
orphan output and installed/live platform acceptance remain outside this change.
