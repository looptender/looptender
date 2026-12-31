package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestUsageLimitIsItsOwnRecord(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	u := &UsageLimit{Target: "primary", Provider: "claude-code", Window: decide.LimitWindow{Key: "seven_day", Label: "Weekly"}, ResetsAt: at.Add(48 * time.Hour), ObservedAt: at}
	if err := SaveUsageLimit(dir, u); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, UsageLimitFileName))
	if err != nil {
		t.Fatal(err)
	}

	old := []byte(`{"lastCheck":{"at":"2026-01-05T08:55:00Z"},"agentId":"thr_example1"}` + "\n")
	if err := os.WriteFile(filepath.Join(dir, "state.json"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, st); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["usageLimit"]; ok {
		t.Fatalf("state.json carries the usage limit: %s", b)
	}
	after, err := os.ReadFile(filepath.Join(dir, UsageLimitFileName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("a state.json rewrite changed the record: %s %v", after, err)
	}
	got, err := LoadUsageLimit(dir)
	if err != nil || got == nil || got.Window != u.Window || !got.ResetsAt.Equal(u.ResetsAt) {
		t.Fatalf("%+v %v", got, err)
	}

	if err := SaveUsageLimit(dir, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadUsageLimit(dir); got != nil || err != nil {
		t.Fatalf("not removed: %+v %v", got, err)
	}
	if err := SaveUsageLimit(dir, nil); err != nil {
		t.Fatalf("removing an absent record: %v", err)
	}
}

func TestUsageLimitRecordHoldsOtherRoutes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, UsageLimitFileName)
	at := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	own := UsageLimit{Target: "example-b", Provider: "codex", ResetsAt: at.Add(time.Hour), ObservedAt: at}
	if err := json.Unmarshal([]byte(`{"moveWindows":["seven_day_opus","seven_day_sonnet"]}`), &own); err != nil {
		t.Fatal(err)
	}
	other := UsageLimit{Target: "primary", Provider: "claude-code", ResetsAt: at.Add(48 * time.Hour), ObservedAt: at}

	if err := SaveUsageLimit(dir, &own, other); err != nil {
		t.Fatal(err)
	}
	latest, others, err := LoadUsageLimits(dir)
	if err != nil || latest == nil || !reflect.DeepEqual(*latest, own) || len(others) != 1 || !reflect.DeepEqual(others[0], other) {
		t.Fatalf("%+v %+v %v", latest, others, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"moveWindows":["seven_day_opus","seven_day_sonnet"]`)) {
		t.Error("missing rejected windows")
	}
	var older UsageLimit
	if err := json.Unmarshal(b, &older); err != nil || !reflect.DeepEqual(older, own) {
		t.Fatalf("a build without the list reads %+v %v", older, err)
	}

	if err := SaveUsageLimit(dir, nil, other); err != nil {
		t.Fatal(err)
	}
	latest, others, err = LoadUsageLimits(dir)
	if err != nil || latest != nil || len(others) != 1 {
		t.Fatalf("%+v %+v %v", latest, others, err)
	}
	if b, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	older = UsageLimit{}
	if err := json.Unmarshal(b, &older); err != nil || older.Target != "" || !older.ResetsAt.IsZero() {
		t.Fatalf("a build without the list reads another route's limit as the loop's: %+v %v", older, err)
	}

	for _, damaged := range []string{`{"others":[]}`, `{"others":[{}]}`, `{"others":[{"target":"primary"}]}`, `{"target":"primary","others":[{"target":"example-b","resetsAt":"2026-01-07T09:00:00Z"}]}`, string(b[:len(b)/2])} {
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if latest, others, err := LoadUsageLimits(dir); err == nil {
			t.Errorf("%s read as %+v %+v", damaged, latest, others)
		}
	}
}
