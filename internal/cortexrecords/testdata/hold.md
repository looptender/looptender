# Fictional continuity fixture

```cortex-record
{
  "schemaVersion": 1,
  "id": "hold",
  "kind": "person_decision",
  "scope": "example/project",
  "claim": "Historical statement requests a hold",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "recorded_person_statement",
    "sourceRef": "example-person-note",
    "verbatimStatement": "Hold the example deployment."
  }
}
```

```cortex-record
{
  "schemaVersion": 1,
  "id": "runtime",
  "kind": "control_note",
  "scope": "example/project",
  "claim": "Supplied snapshot reports awaitingUser=false; not a live observation",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "control_reference",
    "sourceRef": "example-runtime-capture"
  },
  "supersedes": [
    "hold"
  ],
  "verification": {
    "kind": "control_snapshot"
  }
}
```
