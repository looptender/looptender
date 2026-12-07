package incident

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func returnTick(n int, outcome string) Record {
	r := retentionTick(n)
	r.Outcome = outcome
	r.DryRun = outcome == "dry_run"
	r.Returned = &Return{FromKey: TargetKey("fictional-fallback"), Reason: ReturnRemoved}
	return r
}

func TestAReturnToThePrimaryIsAKeyEventAndIsNeverFolded(t *testing.T) {
	for _, outcome := range []string{"succeeded", "dry_run", "failed"} {
		if tier := clean(returnTick(0, outcome)).Tier; tier != TierKey {
			t.Fatalf("%s: tier %s", outcome, tier)
		}
	}
	m := newMemJournal()
	m.add(t, retentionTick(0))
	m.add(t, retentionTick(1))
	m.add(t, returnTick(2, "succeeded"))
	m.add(t, retentionTick(3))
	m.add(t, retentionTick(4))
	j := m.flush(t)
	if !hasSequence(j, 3) {
		t.Fatalf("the return was folded: %+v", j.Records)
	}
	for _, r := range j.Records {
		if r.Sequence == 3 && (r.Returned == nil || r.Collapsed != nil || r.Tier != TierKey) {
			t.Fatalf("%+v", r)
		}
		if r.Sequence != 3 && r.Returned != nil {
			t.Fatalf("a return was attached to another check: %+v", r)
		}
	}
	if repeatable(returnTick(5, "dry_run")) {
		t.Fatal("a return is repeatable")
	}
}

func TestReturnIsCleanedToItsVocabulary(t *testing.T) {
	r := returnTick(0, "succeeded")
	r.Returned = &Return{FromKey: "fictional-fallback", Reason: "PRIVATE reason text"}
	got := clean(r).Returned
	if got == nil || got.FromKey != "unavailable" || got.Reason != "unavailable" {
		t.Fatalf("%+v", got)
	}
	for _, reason := range []string{ReturnRemoved, ReturnDisabled, ReturnNoCreatedThread} {
		r.Returned = &Return{FromKey: TargetKey("fictional-fallback"), Reason: reason}
		if got := clean(r).Returned; got.Reason != reason || got.FromKey != TargetKey("fictional-fallback") {
			t.Fatalf("%+v", got)
		}
	}
	for _, kind := range []string{"control", "retarget", "probe", "unavailable"} {
		r := returnTick(0, "succeeded")
		r.Kind = kind
		if got := clean(r).Returned; got != nil {
			t.Fatalf("%s kept a return: %+v", kind, got)
		}
	}
	r.Returned = &Return{FromKey: "x", Reason: "y"}
	clean(r)
	if r.Returned.FromKey != "x" || r.Returned.Reason != "y" {
		t.Fatalf("%+v", r.Returned)
	}
}

func manualProbe(results ...ProbeResult) Record {
	return Record{Kind: "probe", CheckStartedAt: retentionStart, Build: "v0.1.5", Outcome: "probes_saved",
		Probes: Probes{Availability: "captured", Results: results}}
}

func TestManualProbeRecords(t *testing.T) {
	pass := ProbeResult{TargetKey: TargetKey("fictional-a"), Tier: "manual", OK: true, ErrorClass: "none"}
	fail := ProbeResult{TargetKey: TargetKey("fictional-b"), Tier: "exact", ErrorClass: "rate_limit"}
	dir := t.TempDir()
	r := manualProbe(pass, fail)
	r.Action, r.Cause, r.Adapter, r.TargetKey, r.Observation = "handoff", "limit_wait", "bb", TargetKey("primary"), Observation{Availability: "observed", State: "error"}
	r.LimitWaitReport, r.Lanes, r.Returned = "requested", LaneWork{Retried: 1}, &Return{Reason: ReturnRemoved}
	mustAppend(t, dir, r)
	mustAppend(t, dir, manualProbe(pass))
	j := loadAccounted(t, dir)
	if len(j.Records) != 2 {
		t.Fatalf("%+v", j.Records)
	}
	got := j.Records[0]
	if got.Kind != "probe" || got.Tier != TierCondition || got.Action != "none" || got.Cause != "other" || got.Outcome != "probes_saved" ||
		got.Adapter != "unavailable" || got.TargetKey != "unavailable" || got.Observation.Availability != "not_observed" ||
		got.LimitWaitReport != "none" || got.Lanes != (LaneWork{}) || got.Returned != nil || got.Collapsed != nil {
		t.Fatalf("%+v", got)
	}
	if len(got.Probes.Results) != 2 || got.Probes.Results[0] != pass || got.Probes.Results[1] != fail {
		t.Fatalf("%+v", got.Probes)
	}
	if j.Records[1].Tier != TierActivity {
		t.Fatalf("a passing manual check: %+v", j.Records[1])
	}
	if err := Append(dir, manualProbe()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty probe record appended: %v", err)
	}
	empty := manualProbe(pass)
	empty.Probes.Availability = "unavailable"
	if err := Append(dir, empty); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("uncaptured probe record appended: %v", err)
	}
}

func TestManualProbeRecordsAreCapped(t *testing.T) {
	m := newMemJournal()
	m.add(t, retentionTick(0))
	for i := 1; i <= MaxProbeRecords+5; i++ {
		r := manualProbe(ProbeResult{TargetKey: TargetKey("fictional-a"), Tier: "manual", ErrorClass: "rate_limit"})
		r.CheckStartedAt = retentionStart.Add(time.Duration(i) * time.Hour)
		m.add(t, r)
	}
	j := m.flush(t)
	probes := 0
	for _, r := range j.Records {
		if r.Kind == "probe" {
			probes++
		}
	}
	if probes != MaxProbeRecords || !hasSequence(j, 1) || !hasSequence(j, uint64(MaxProbeRecords+6)) || hasSequence(j, 2) || j.Pruned.Condition.Count != 5 {
		t.Fatalf("probes %d pruned %+v records %+v", probes, j.Pruned, j.Records)
	}
}

func TestSchemaThirteenAddsReturnsAndManualProbes(t *testing.T) {
	current := fmt.Sprintf(`"schemaVersion":%d`, SchemaVersion)
	dir := t.TempDir()
	mustAppend(t, dir, returnTick(0, "succeeded"))
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil || !strings.Contains(string(b), current) {
		t.Fatalf("%s %v", b, err)
	}
	old := strings.Replace(string(b), current, `"schemaVersion":12`, 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	j := loadAccounted(t, dir)
	if len(j.Records) != 1 || j.Records[0].Returned != nil {
		t.Fatalf("%+v", j.Records)
	}
	dir = t.TempDir()
	mustAppend(t, dir, manualProbe(ProbeResult{TargetKey: TargetKey("fictional-a"), Tier: "manual", OK: true}))
	b, _ = os.ReadFile(filepath.Join(dir, FileName))
	old = strings.Replace(string(b), current, `"schemaVersion":12`, 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("schema 12 probe record loaded: %v", err)
	}
}

func TestSchemaFourteenAddsContextBytes(t *testing.T) {
	current := fmt.Sprintf(`"schemaVersion":%d`, SchemaVersion)
	dir := t.TempDir()
	r := retentionTick(0)
	r.ContextBytes = 2600
	mustAppend(t, dir, r)
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil || SchemaVersion < 14 || !strings.Contains(string(b), current) || !strings.Contains(string(b), `"contextBytes":2600`) {
		t.Fatalf("%s %v", b, err)
	}
	if j := loadAccounted(t, dir); j.Records[0].ContextBytes != 2600 {
		t.Fatalf("%+v", j.Records[0])
	}
	old := strings.Replace(string(b), current, `"schemaVersion":13`, 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if j := loadAccounted(t, dir); j.Records[0].ContextBytes != 0 {
		t.Fatalf("schema 13 kept a length: %+v", j.Records[0])
	}
	newer := strings.Replace(string(b), current, fmt.Sprintf(`"schemaVersion":%d`, SchemaVersion+1), 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a newer journal loaded: %v", err)
	}
	r.ContextBytes = -5
	dir = t.TempDir()
	mustAppend(t, dir, r)
	if j := loadAccounted(t, dir); j.Records[0].ContextBytes != 0 {
		t.Fatalf("negative length kept: %+v", j.Records[0])
	}
}
