package cortexref

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func mustEvaluate(t *testing.T, raw []byte) Result {
	t.Helper()
	res, err := Evaluate(raw)
	if err != nil {
		t.Fatalf("Evaluate refused: %v", err)
	}
	return res
}

func byID(res Result) map[string]Evaluated {
	m := map[string]Evaluated{}
	for _, e := range res.Records {
		m[e.ID] = e
	}
	return m
}

func hasReason(e Evaluated, r ReviewReason) bool {
	for _, x := range e.ReviewReasons {
		if x == r {
			return true
		}
	}
	return false
}

// mutate decodes a fixture generically, applies f and re-encodes it.
func mutate(t *testing.T, name string, f func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(fixture(t, name), &doc); err != nil {
		t.Fatal(err)
	}
	f(doc)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func rec(doc map[string]any, id string) map[string]any {
	for _, r := range doc["records"].([]any) {
		if m := r.(map[string]any); m["id"] == id {
			return m
		}
	}
	panic("no fixture record " + id)
}

func addRecord(doc map[string]any, r map[string]any) {
	doc["records"] = append(doc["records"].([]any), r)
}

func refusalCode(err error) RefusalCode {
	var re *RefusalError
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func TestSupersessionChainAccepted(t *testing.T) {
	res := mustEvaluate(t, fixture(t, "supersession-chain.json"))
	got := byID(res)
	for id, want := range map[string]Standing{"coordinator-v1": StandingSuperseded, "coordinator-v2": StandingSuperseded, "coordinator-v3": StandingCurrent} {
		if got[id].Standing != want {
			t.Errorf("%s standing = %s, want %s", id, got[id].Standing, want)
		}
	}
	if !reflect.DeepEqual(got["coordinator-v1"].SupersededBy, []string{"coordinator-v2"}) || !reflect.DeepEqual(got["coordinator-v2"].SupersededBy, []string{"coordinator-v3"}) {
		t.Errorf("chain edges = %v / %v", got["coordinator-v1"].SupersededBy, got["coordinator-v2"].SupersededBy)
	}
	// Every old claim is retained; supersession hides nothing.
	if len(res.Records) != 3 {
		t.Fatalf("records = %d, want 3", len(res.Records))
	}
	for _, e := range res.Records {
		if e.TrustState != TrustStateUnverified || e.GrantsPermission {
			t.Errorf("%s trust = %s grants=%v", e.ID, e.TrustState, e.GrantsPermission)
		}
	}
	if res.RuntimeAuthority != "none" {
		t.Errorf("runtimeAuthority = %q", res.RuntimeAuthority)
	}
}

func TestRevokedRecordAccepted(t *testing.T) {
	got := byID(mustEvaluate(t, fixture(t, "revoked.json")))
	d := got["docs-freeze"]
	if d.Standing != StandingRevoked || !reflect.DeepEqual(d.RevokedBy, []string{"docs-freeze-withdrawn"}) || !hasReason(d, ReviewRevokedPersonDecision) {
		t.Errorf("docs-freeze = %+v", d)
	}
	// Revocation is not supersession: no successor claim is created.
	if len(d.SupersededBy) != 0 {
		t.Errorf("revocation produced a successor: %v", d.SupersededBy)
	}
	// An edge revokes even when the target still declares active.
	if a := got["draft-artifact"]; a.Standing != StandingRevoked || a.Status != StatusActive {
		t.Errorf("draft-artifact = %s/%s", a.Standing, a.Status)
	}
	if got["docs-freeze-withdrawn"].Standing != StandingCurrent {
		t.Errorf("revoker standing = %s", got["docs-freeze-withdrawn"].Standing)
	}
}

func TestExpiredRecordAccepted(t *testing.T) {
	got := byID(mustEvaluate(t, fixture(t, "expired.json")))
	w := got["review-window"]
	if !w.Expired || w.Standing != StandingExpired || !hasReason(w, ReviewExpiredUnsettled) {
		t.Errorf("review-window = %+v", w)
	}
	// Expiry is not a status and settles nothing: the declared status stays.
	if w.Status != StatusActive || len(w.SupersededBy)+len(w.RevokedBy) != 0 {
		t.Errorf("expiry changed the record: %+v", w)
	}
	if q := got["quota-note"]; q.Expired || q.Standing != StandingCurrent {
		t.Errorf("quota-note = %+v", q)
	}
	h := got["host-note"]
	if h.Expired || !hasReason(h, ReviewExpiryUnknown) || !hasReason(h, ReviewIncompleteRecord) {
		t.Errorf("host-note = %+v", h)
	}
}

// Expiry is read against the document's asOf, never the clock: moving asOf
// before validUntil makes the same record current again.
func TestExpiryUsesDocumentAsOf(t *testing.T) {
	raw := mutate(t, "expired.json", func(doc map[string]any) { doc["asOf"] = "2026-01-20T00:00:00Z" })
	if w := byID(mustEvaluate(t, raw))["review-window"]; w.Expired || w.Standing != StandingCurrent {
		t.Errorf("review-window before validUntil = %+v", w)
	}
	// The boundary instant counts as expired.
	raw = mutate(t, "expired.json", func(doc map[string]any) { doc["asOf"] = "2026-02-01T00:00:00Z" })
	if w := byID(mustEvaluate(t, raw))["review-window"]; !w.Expired {
		t.Errorf("review-window at validUntil not expired")
	}
}

func TestConflictAccepted(t *testing.T) {
	res := mustEvaluate(t, fixture(t, "conflict.json"))
	if !reflect.DeepEqual(res.Conflicts, []ConflictPair{{"branch-claim-a", "branch-claim-b"}}) {
		t.Fatalf("conflicts = %v", res.Conflicts)
	}
	got := byID(res)
	// The later observedAt does not win: both sides stay in conflict.
	for _, id := range []string{"branch-claim-a", "branch-claim-b"} {
		if e := got[id]; e.Standing != StandingConflict || !hasReason(e, ReviewUnresolvedConflict) {
			t.Errorf("%s = %s %v", id, e.Standing, e.ReviewReasons)
		}
	}
	if !reflect.DeepEqual(got["branch-claim-b"].ConflictPeers, []string{"branch-claim-a"}) {
		t.Errorf("conflict not symmetric: %v", got["branch-claim-b"].ConflictPeers)
	}
}

// A conflict stays visible when one side is also superseded or expired.
func TestConflictSurvivesLapse(t *testing.T) {
	raw := mutate(t, "conflict.json", func(doc map[string]any) {
		rec(doc, "branch-claim-a")["validUntil"] = "2026-01-02T00:00:00Z"
	})
	res := mustEvaluate(t, raw)
	a := byID(res)["branch-claim-a"]
	if a.Standing != StandingExpired || !hasReason(a, ReviewUnresolvedConflict) || len(res.Conflicts) != 1 {
		t.Errorf("expired conflict side = %+v, conflicts %v", a, res.Conflicts)
	}
}

func TestMandatoryOmissionAccepted(t *testing.T) {
	res := mustEvaluate(t, fixture(t, "mandatory-omission.json"))
	if len(res.Omissions) != 2 || res.Omissions[0].ID != "obligation-old" || res.Omissions[1].Reason != "withheld_private" {
		t.Fatalf("omissions = %+v", res.Omissions)
	}
	got := byID(res)
	n := got["obligation-new"]
	if n.Standing != StandingCurrent || !hasReason(n, ReviewRelatesToOmitted) {
		t.Errorf("obligation-new = %+v", n)
	}
	s := got["schedule-note"]
	if s.Standing != StandingConflict || !hasReason(s, ReviewRelatesToOmitted) || !hasReason(s, ReviewIncompleteRecord) || s.ObservedAt != nil {
		t.Errorf("schedule-note = %+v", s)
	}
	if !reflect.DeepEqual(res.Conflicts, []ConflictPair{{"schedule-note", "decision-private"}}) {
		t.Errorf("conflicts = %v", res.Conflicts)
	}
}

func TestCompetingSuccessorsNeedDeclaredConflict(t *testing.T) {
	successor := func(conflict bool) []byte {
		return mutate(t, "supersession-chain.json", func(doc map[string]any) {
			r := map[string]any{
				"id": "coordinator-v3b", "kind": "coordinator_identity", "scope": "example/project",
				"claim": "The example coordinator is thread thr_example_four.", "status": "active",
				"observedAt": "2026-02-02T00:00:00Z", "provenance": map[string]any{"kind": "agent_claim", "sourceRef": "example-handoff-4"},
				"supersedes": []any{"coordinator-v2"},
			}
			if conflict {
				r["conflictsWith"] = []any{"coordinator-v3"}
			}
			addRecord(doc, r)
		})
	}
	if _, err := Evaluate(successor(false)); refusalCode(err) != RefusalAmbiguousSupersession {
		t.Errorf("undeclared competing successor: %v", err)
	}
	got := byID(mustEvaluate(t, successor(true)))
	if !reflect.DeepEqual(got["coordinator-v2"].SupersededBy, []string{"coordinator-v3", "coordinator-v3b"}) {
		t.Errorf("declared competing successors = %v", got["coordinator-v2"].SupersededBy)
	}
}

func TestRefusals(t *testing.T) {
	personRevoker := func(id string, targets ...any) map[string]any {
		return map[string]any{"id": id, "kind": "person_decision", "scope": "example/project", "claim": "Withdraw it.", "status": "active",
			"observedAt": "2026-02-20T00:00:00Z", "provenance": map[string]any{"kind": "recorded_person_statement", "sourceRef": "example-chat-9", "verbatimStatement": "Withdraw it."},
			"revokes": targets}
	}
	cases := []struct {
		name    string
		fixture string
		mutate  func(doc map[string]any)
		want    RefusalCode
	}{
		// Supersession.
		{"superseded without successor", "supersession-chain.json", func(d map[string]any) { delete(rec(d, "coordinator-v2"), "supersedes") }, RefusalSupersededNoSuccessor},
		{"supersession cycle", "supersession-chain.json", func(d map[string]any) { rec(d, "coordinator-v1")["supersedes"] = []any{"coordinator-v3"} }, RefusalSupersessionCycle},
		{"supersession self", "supersession-chain.json", func(d map[string]any) { rec(d, "coordinator-v3")["supersedes"] = []any{"coordinator-v3"} }, RefusalSelfReference},
		{"supersession duplicate target", "supersession-chain.json", func(d map[string]any) {
			rec(d, "coordinator-v3")["supersedes"] = []any{"coordinator-v2", "coordinator-v2"}
		}, RefusalDuplicateReference},
		{"supersession cross scope", "supersession-chain.json", func(d map[string]any) { rec(d, "coordinator-v1")["scope"] = "example/other" }, RefusalCrossScope},
		{"supersession dangling", "supersession-chain.json", func(d map[string]any) { rec(d, "coordinator-v3")["supersedes"] = []any{"coordinator-v0"} }, RefusalDanglingReference},
		// Revocation.
		{"revoked without revoker", "revoked.json", func(d map[string]any) { delete(rec(d, "docs-freeze-withdrawn"), "revokes") }, RefusalRevokedNoRevoker},
		{"agent revokes person decision", "revoked.json", func(d map[string]any) {
			r := rec(d, "docs-freeze-withdrawn")
			r["kind"] = "fact"
			r["provenance"] = map[string]any{"kind": "agent_claim", "sourceRef": "example-handoff-9"}
		}, RefusalRevocationOfDecision},
		{"revoke a revoker", "revoked.json", func(d map[string]any) { addRecord(d, personRevoker("undo-withdrawal", "docs-freeze-withdrawn")) }, RefusalRevocationChain},
		{"supersede and revoke one target", "revoked.json", func(d map[string]any) {
			rec(d, "draft-artifact-closed")["supersedes"] = []any{"draft-artifact"}
		}, RefusalOverlappingRelation},
		{"superseded and revoked without conflict", "revoked.json", func(d map[string]any) {
			addRecord(d, map[string]any{"id": "draft-artifact-v2", "kind": "work_artifact", "scope": "example/project", "claim": "Example PR 43 carries the docs change.",
				"status": "active", "observedAt": "2026-02-13T00:00:00Z", "provenance": map[string]any{"kind": "agent_claim", "sourceRef": "example-handoff-2"},
				"supersedes": []any{"draft-artifact"}})
		}, RefusalAmbiguousLapse},
		// Expiry.
		{"validUntil not after observedAt", "expired.json", func(d map[string]any) { rec(d, "review-window")["validUntil"] = "2026-01-05T00:00:00Z" }, RefusalInvalidValidityWindow},
		{"expired is not a status", "expired.json", func(d map[string]any) { rec(d, "review-window")["status"] = "expired" }, RefusalInvalidField},
		{"asOf missing", "expired.json", func(d map[string]any) { delete(d, "asOf") }, RefusalMissingField},
		{"asOf without offset", "expired.json", func(d map[string]any) { d["asOf"] = "2026-03-01T00:00:00" }, RefusalInvalidField},
		{"validUntil present and declared incomplete", "expired.json", func(d map[string]any) {
			rec(d, "host-note")["validUntil"] = "2026-04-01T00:00:00Z"
		}, RefusalContradictoryIncomplete},
		// Conflict.
		{"conflict dangling", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["conflictsWith"] = []any{"branch-claim-z"} }, RefusalDanglingReference},
		{"conflict self", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["conflictsWith"] = []any{"branch-claim-a"} }, RefusalSelfReference},
		{"conflict cross scope", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-b")["scope"] = "example/other" }, RefusalCrossScope},
		// Omissions and incomplete records.
		{"undeclared omission", "mandatory-omission.json", func(d map[string]any) { d["omissions"] = d["omissions"].([]any)[1:] }, RefusalDanglingReference},
		{"complete coverage with omissions", "mandatory-omission.json", func(d map[string]any) { d["coverage"] = "complete" }, RefusalCompleteWithOmissions},
		{"omission collides with record", "mandatory-omission.json", func(d map[string]any) {
			d["omissions"].([]any)[0].(map[string]any)["id"] = "schedule-note"
		}, RefusalDuplicateID},
		{"omission in another scope", "mandatory-omission.json", func(d map[string]any) {
			d["omissions"].([]any)[0].(map[string]any)["scope"] = "example/other"
		}, RefusalCrossScope},
		{"omission unknown reason", "mandatory-omission.json", func(d map[string]any) { d["omissions"].([]any)[0].(map[string]any)["reason"] = "forgotten" }, RefusalInvalidField},
		{"omission missing kind", "mandatory-omission.json", func(d map[string]any) { delete(d["omissions"].([]any)[0].(map[string]any), "kind") }, RefusalMissingField},
		{"empty omissions list", "mandatory-omission.json", func(d map[string]any) {
			d["omissions"] = []any{}
			delete(rec(d, "obligation-new"), "supersedes")
			delete(rec(d, "schedule-note"), "conflictsWith")
		}, RefusalInvalidField},
		{"silent missing observedAt", "mandatory-omission.json", func(d map[string]any) { delete(rec(d, "schedule-note"), "incomplete") }, RefusalMissingField},
		{"silent missing provenance", "conflict.json", func(d map[string]any) { delete(rec(d, "branch-claim-a"), "provenance") }, RefusalMissingField},
		{"person decision without provenance", "revoked.json", func(d map[string]any) {
			r := rec(d, "docs-freeze")
			delete(r, "provenance")
			r["incomplete"] = []any{"provenance"}
		}, RefusalIncompletePersonChoice},
		{"person decision without verbatim", "revoked.json", func(d map[string]any) {
			delete(rec(d, "docs-freeze")["provenance"].(map[string]any), "verbatimStatement")
		}, RefusalMissingVerbatim},
		{"unknown incomplete facet", "expired.json", func(d map[string]any) { rec(d, "host-note")["incomplete"] = []any{"claim"} }, RefusalInvalidField},
		// Strict document shape.
		{"unknown field", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["priority"] = "high" }, RefusalUnknownField},
		{"case-aliased field", "conflict.json", func(d map[string]any) {
			r := rec(d, "branch-claim-a")
			r["Claim"] = r["claim"]
			delete(r, "claim")
		}, RefusalUnknownField},
		{"null value", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["validUntil"] = nil }, RefusalInvalidField},
		{"empty relation list", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-b")["supersedes"] = []any{} }, RefusalInvalidField},
		{"unsupported version", "conflict.json", func(d map[string]any) { d["referenceVersion"] = 2 }, RefusalUnsupportedVersion},
		{"wrong scalar type", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["claim"] = 7 }, RefusalInvalidField},
		{"appliesTo own scope", "conflict.json", func(d map[string]any) { rec(d, "branch-claim-a")["appliesTo"] = []any{"example/project"} }, RefusalInvalidField},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Evaluate(mutate(t, tc.fixture, tc.mutate))
			if got := refusalCode(err); got != tc.want {
				t.Fatalf("code = %q (err %v), want %q", got, err, tc.want)
			}
			if res.Records != nil || res.Omissions != nil {
				t.Fatalf("refusal leaked a partial result")
			}
		})
	}
}

func TestStrictEncodingRefusals(t *testing.T) {
	base := string(fixture(t, "conflict.json"))
	cases := map[string]struct {
		raw  string
		want RefusalCode
	}{
		"duplicate key": {strings.Replace(base, `"coverage": "complete",`, `"coverage": "complete", "coverage": "partial",`, 1), RefusalDuplicateKey},
		"trailing data": {base + " {}", RefusalTrailingData},
		"malformed":     {base[:len(base)/2], RefusalMalformedJSON},
		"not an object": {`[]`, RefusalInvalidField},
		"invalid utf8":  {base[:10] + "\xff" + base[10:], RefusalInvalidUTF8},
		"too deep": {strings.Replace(base, `"provenance": {"kind": "agent_claim", "sourceRef": "example-handoff-b"}`,
			`"provenance": {"kind": "agent_claim", "sourceRef": "example-handoff-b", "recordedBy": [[[["x"]]]]}`, 1), RefusalJSONDepth},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Evaluate([]byte(tc.raw)); refusalCode(err) != tc.want {
				t.Fatalf("code = %q (err %v), want %q", refusalCode(err), err, tc.want)
			}
		})
	}
}

// Semantic equality is defined on the decoded Document, not on bytes: key
// order, whitespace and an equivalent timezone offset decode to the same value,
// while a changed relation does not.
func TestSemanticEqualityIsEncodingNeutral(t *testing.T) {
	a, err := Decode(fixture(t, "conflict.json"))
	if err != nil {
		t.Fatal(err)
	}
	respelled := mutate(t, "conflict.json", func(d map[string]any) {
		rec(d, "branch-claim-b")["observedAt"] = "2026-02-01T02:00:00+02:00"
	})
	b, err := Decode(respelled) // json.Marshal also reorders keys and drops whitespace
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("equivalent spellings decoded differently")
	}
	changed, err := Decode(mutate(t, "conflict.json", func(d map[string]any) { delete(rec(d, "branch-claim-a"), "conflictsWith") }))
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(a, changed) {
		t.Fatalf("dropping a relation did not change the semantic value")
	}
}

func TestEvaluateDeterministic(t *testing.T) {
	for _, name := range []string{"supersession-chain.json", "revoked.json", "expired.json", "conflict.json", "mandatory-omission.json"} {
		first, _ := json.Marshal(mustEvaluate(t, fixture(t, name)))
		for i := 0; i < 5; i++ {
			again, _ := json.Marshal(mustEvaluate(t, fixture(t, name)))
			if string(first) != string(again) {
				t.Fatalf("%s: nondeterministic result", name)
			}
		}
	}
}

// Error() carries only the fixed code; the supplied record ID stays in the
// field for an explicit private mode.
func TestRefusalErrorNeverPrintsRecordID(t *testing.T) {
	_, err := Evaluate(mutate(t, "supersession-chain.json", func(d map[string]any) { delete(rec(d, "coordinator-v2"), "supersedes") }))
	var re *RefusalError
	if !errors.As(err, &re) || re.RecordID != "coordinator-v1" {
		t.Fatalf("refusal = %#v", err)
	}
	if strings.Contains(err.Error(), "coordinator-v1") || err.Error() != "cortex reference refused: "+string(RefusalSupersededNoSuccessor) {
		t.Fatalf("Error() = %q", err.Error())
	}
}

// A target's standing comes from the edges pointing at it; a source that has
// itself lapsed never restores its target.
func TestLapsedSourceNeverRestoresTarget(t *testing.T) {
	// (a) The successor coordinator-v3 is revoked: coordinator-v2 stays superseded.
	raw := mutate(t, "supersession-chain.json", func(d map[string]any) {
		addRecord(d, map[string]any{"id": "v3-withdrawn", "kind": "control_note", "scope": "example/project", "claim": "The thr_example_three registration was a mistake.",
			"status": "active", "observedAt": "2026-02-05T00:00:00Z", "provenance": map[string]any{"kind": "control_reference", "sourceRef": "example-registry-4"},
			"revokes": []any{"coordinator-v3"}})
	})
	got := byID(mustEvaluate(t, raw))
	if got["coordinator-v3"].Standing != StandingRevoked || got["coordinator-v2"].Standing != StandingSuperseded {
		t.Errorf("revoked successor: v3=%s v2=%s", got["coordinator-v3"].Standing, got["coordinator-v2"].Standing)
	}
	// (b) The revoker draft-artifact-closed is superseded: draft-artifact stays revoked.
	raw = mutate(t, "revoked.json", func(d map[string]any) {
		addRecord(d, map[string]any{"id": "draft-artifact-closed-v2", "kind": "control_note", "scope": "example/project", "claim": "Example PR 42 was closed unmerged on review.",
			"status": "active", "observedAt": "2026-02-14T00:00:00Z", "provenance": map[string]any{"kind": "artifact_receipt", "sourceRef": "example-pr-42b"},
			"supersedes": []any{"draft-artifact-closed"}})
	})
	got = byID(mustEvaluate(t, raw))
	if got["draft-artifact-closed"].Standing != StandingSuperseded || got["draft-artifact"].Standing != StandingRevoked {
		t.Errorf("superseded revoker: revoker=%s target=%s", got["draft-artifact-closed"].Standing, got["draft-artifact"].Standing)
	}
	// An expired revoker does not restore its target either.
	raw = mutate(t, "revoked.json", func(d map[string]any) { rec(d, "draft-artifact-closed")["validUntil"] = "2026-02-20T00:00:00Z" })
	got = byID(mustEvaluate(t, raw))
	if got["draft-artifact-closed"].Standing != StandingExpired || got["draft-artifact"].Standing != StandingRevoked {
		t.Errorf("expired revoker: revoker=%s target=%s", got["draft-artifact-closed"].Standing, got["draft-artifact"].Standing)
	}
}

// List order is part of the value: a permutation is a distinct Document.
func TestListOrderIsSignificant(t *testing.T) {
	two := func(order []any) Document {
		doc, err := Decode(mutate(t, "conflict.json", func(d map[string]any) {
			rec(d, "branch-claim-a")["appliesTo"] = order
		}))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if reflect.DeepEqual(two([]any{"example/a", "example/b"}), two([]any{"example/b", "example/a"})) {
		t.Fatal("permuted appliesTo decoded to the same value")
	}
}
