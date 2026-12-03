# Fictional continuity fixture

```cortex-record
{
  "schemaVersion": 1,
  "id": "east",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Service is in the east",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "https://example.com/east"
  },
  "conflictsWith": [
    "west"
  ]
}
```

```cortex-record
{
  "schemaVersion": 1,
  "id": "west",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Service is in the west",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "https://example.com/west"
  }
}
```
