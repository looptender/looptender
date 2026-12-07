# Example records

```cortex-record
{"schemaVersion":1,"id":"route-order-2030-01-01","kind":"person_decision","scope":"example/batch","claim":"Put codex-a first for the example batch loop.","status":"superseded","observedAt":"2030-01-01T08:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"example-chat","recordedBy":"example-coordinator","verbatimStatement":"put codex-a first for batch"}}
```

```cortex-record
{"schemaVersion":1,"id":"route-order-2030-01-03","kind":"person_decision","scope":"example/batch","claim":"Keep codex-a as the last route for the example batch loop.","status":"active","observedAt":"2030-01-03T08:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"example-chat","recordedBy":"example-coordinator","verbatimStatement":"codex-a goes last for batch"},"supersedes":["route-order-2030-01-01"]}
```

```cortex-record
{"schemaVersion":1,"id":"example-run-reconcile","kind":"lane_obligation","scope":"example/batch","claim":"Before changing batch rounding, run the reconciliation fixture and record its result.","status":"active","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-handoff"},"fireOn":{"wake":true}}
```

```cortex-record
{"schemaVersion":1,"id":"example-tag-check","kind":"lane_obligation","scope":"example/batch","claim":"Check the changelog before tagging an example release.","status":"active","observedAt":"2030-01-02T01:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-handoff"},"fireOn":{"commands":["git tag"]}}
```
