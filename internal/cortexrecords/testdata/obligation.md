# Fictional continuity fixture

```cortex-record
{
  "schemaVersion": 1,
  "id": "lane",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Lane reports its implementation complete",
  "status": "resolved",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:lane"
  },
  "verification": {
    "kind": "lane_completed"
  }
}
```

```cortex-record
{
  "schemaVersion": 1,
  "id": "obligation",
  "kind": "lane_obligation",
  "scope": "example/project",
  "claim": "Native acceptance is still unfinished",
  "status": "unknown",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:obligation"
  }
}
```
