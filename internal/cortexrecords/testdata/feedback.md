# Fictional feedback lifecycle

```cortex-record
{
  "schemaVersion": 1,
  "id": "source-v1",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Retain the project exception.",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-observation"
  }
}
```

```cortex-record
{
  "schemaVersion": 2,
  "id": "observation",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Retain the project exception.",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-observation"
  },
  "feedback": {
    "stage": "observation"
  }
}
```

```cortex-record
{
  "schemaVersion": 2,
  "id": "proposal-v1",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Retain the project exception.",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-observation"
  },
  "feedback": {
    "stage": "proposal",
    "observationId": "observation",
    "sourceIds": [
      "source-v1"
    ],
    "change": "Retain all exact-scope exception records.",
    "acceptance": "Baseline loses the exception; candidate retains exception and hold."
  }
}
```

```cortex-record
{
  "schemaVersion": 2,
  "id": "evaluation-1",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Retain the project exception.",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-observation"
  },
  "verification": {
    "kind": "test_run",
    "ref": "example-run-1"
  },
  "feedback": {
    "stage": "evaluation",
    "proposalId": "proposal-v1",
    "proposalBinding": "sha256:7701b5f19d02683847271ba9ed9c127af5ccea72b7c0facc44733c8635d5cafe",
    "coverage": "full",
    "outcome": "pass",
    "baseline": "Exception omitted; hold retained.",
    "candidate": "Exception and hold retained."
  }
}
```

```cortex-record
{
  "schemaVersion": 2,
  "id": "review-1",
  "kind": "fact",
  "scope": "example/project",
  "claim": "Retain the project exception.",
  "status": "active",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-observation"
  },
  "feedback": {
    "stage": "disposition",
    "outcome": "accepted",
    "evaluationId": "evaluation-1",
    "evaluationBinding": "sha256:ea64cc056ea4a225bf37cf14aa4a0e111c4c3bc1266af06b55030ca79732be8d"
  }
}
```
