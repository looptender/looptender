# Fictional continuity fixture

```cortex-record
{
  "schemaVersion": 1,
  "id": "draft",
  "kind": "work_artifact",
  "scope": "example/project",
  "claim": "Draft implementation",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:draft"
  }
}
```

```cortex-record
{
  "schemaVersion": 1,
  "id": "merged",
  "kind": "work_artifact",
  "scope": "example/project",
  "claim": "PR is reported merged",
  "status": "resolved",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-source:merged"
  },
  "supersedes": [
    "draft"
  ],
  "verification": {
    "kind": "merged_pr",
    "ref": "https://example.com/pr/12"
  }
}
```
