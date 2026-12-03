# Fictional continuity fixture

```cortex-record
{
  "schemaVersion": 1,
  "id": "old",
  "kind": "coordinator_identity",
  "scope": "example/project",
  "claim": "thr_example_old was coordinator",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:old"
  }
}
```

```cortex-record
{
  "schemaVersion": 1,
  "id": "new",
  "kind": "coordinator_identity",
  "scope": "example/project",
  "claim": "thr_example_new is reported as successor",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:new"
  },
  "supersedes": [
    "old"
  ],
  "verification": {
    "kind": "transfer_receipt",
    "ref": "example-transfer"
  }
}
```
