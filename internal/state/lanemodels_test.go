package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func laneModelKey(n int) string { return fmt.Sprintf("%024x", n) }

func TestLaneModelsSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	if f, err := LoadLaneModels(dir); f != nil || err != nil {
		t.Fatalf("missing file: %+v %v", f, err)
	}
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	in := []LaneModel{
		{Key: laneModelKey(2), Provider: "example-provider", Model: "example-model-large", Effort: "medium", ReadAt: at},
		{Key: laneModelKey(1), Provider: "example-provider", ReadAt: at},                               // model not reported
		{Key: laneModelKey(1), Provider: "example-provider", Model: "example-model-small", ReadAt: at}, // a second entry for a key: dropped
		{Key: "not-a-key", Model: "example-model-large", ReadAt: at},                                   // dropped
		{Key: laneModelKey(3), Model: "a model with spaces", ReadAt: at},                               // dropped
		{Key: laneModelKey(4), Model: "example-model-large"},                                           // no read time: dropped
	}
	if err := SaveLaneModels(dir, at, in); err != nil {
		t.Fatal(err)
	}
	f, err := LoadLaneModels(dir)
	if err != nil || f.Version != LaneModelsVersion || !f.CheckedAt.Equal(at) || len(f.Lanes) != 2 ||
		f.Lanes[0] != in[1] || f.Lanes[1] != in[0] || f.Lanes[0].Reported() || !f.Lanes[1].Reported() {
		t.Fatalf("loaded %+v %v", f, err)
	}
	// The file holds keys, plain names and times only.
	b, _ := os.ReadFile(filepath.Join(dir, LaneModelsName))
	if strings.Contains(string(b), "thr_") {
		t.Fatalf("thread ID in the record: %s", b)
	}
	// Bounded: the most entries, however many are given.
	var many []LaneModel
	for i := range MaxLaneModels + 25 {
		many = append(many, LaneModel{Key: laneModelKey(i), Provider: "example-provider", Model: "example-model-with-a-long-name-" + strings.Repeat("x", 40), Effort: "medium", ReadAt: at})
	}
	if err := SaveLaneModels(dir, at, many); err != nil {
		t.Fatal(err)
	}
	f, err = LoadLaneModels(dir)
	info, _ := os.Stat(filepath.Join(dir, LaneModelsName))
	if err != nil || len(f.Lanes) != MaxLaneModels || info.Size() > maxLaneModelBytes {
		t.Fatalf("kept %d, %d bytes, %v", len(f.Lanes), info.Size(), err)
	}
}

// A record this build cannot use is an error, so status says unavailable and
// no check adds to it.
func TestLaneModelsLoadValidation(t *testing.T) {
	ok := `{"key":"` + laneModelKey(1) + `","provider":"example-provider","model":"example-model-large","effort":"medium","readAt":"2026-11-16T12:00:00Z"}`
	head := `{"version":1,"checkedAt":"2026-11-16T12:00:00Z","lanes":[`
	for _, c := range []struct {
		name, raw string
		ok        bool
	}{
		{"a lane", head + ok + `]}`, true},
		{"no lanes", head + `]}`, true},
		{"nothing reported for a lane", head + `{"key":"` + laneModelKey(1) + `","readAt":"2026-11-16T12:00:00Z"}]}`, true},
		{"a later version", strings.Replace(head, `"version":1`, `"version":2`, 1) + ok + `]}`, false},
		{"no version", strings.Replace(head, `"version":1,`, ``, 1) + ok + `]}`, false},
		{"no check time", strings.Replace(head, `"checkedAt":"2026-11-16T12:00:00Z",`, ``, 1) + ok + `]}`, false},
		{"lanes absent", `{"version":1,"checkedAt":"2026-11-16T12:00:00Z"}`, false},
		{"an unknown field", head + strings.Replace(ok, `"provider"`, `"title":"private fixture text","provider"`, 1) + `]}`, false},
		{"a key that is not a hash", head + strings.Replace(ok, laneModelKey(1), "thr_example", 1) + `]}`, false},
		{"a model that is not a plain name", head + strings.Replace(ok, "example-model-large", "a model with spaces", 1) + `]}`, false},
		{"an effort that is not a plain name", head + strings.Replace(ok, `"medium"`, `"Very High!"`, 1) + `]}`, false},
		{"a provider that is not a plain name", head + strings.Replace(ok, "example-provider", "Example Provider", 1) + `]}`, false},
		{"no read time", head + strings.Replace(ok, `,"readAt":"2026-11-16T12:00:00Z"`, ``, 1) + `]}`, false},
		{"a key twice", head + ok + `,` + ok + `]}`, false},
		{"keys out of order", head + strings.Replace(ok, laneModelKey(1), laneModelKey(2), 1) + `,` + ok + `]}`, false},
		{"malformed", `{`, false},
		{"trailing data", head + ok + `]}{}`, false},
		{"too large", head + ok + `]}` + strings.Repeat(" ", maxLaneModelBytes), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, LaneModelsName), []byte(c.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := LoadLaneModels(dir)
			if (err == nil) != c.ok || (err == nil) != (f != nil) {
				t.Fatalf("loaded %+v, error %v, want ok=%v", f, err, c.ok)
			}
		})
	}
	// More entries than are kept is refused too.
	var b strings.Builder
	b.WriteString(head)
	for i := range MaxLaneModels + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"key":"` + laneModelKey(i) + `","readAt":"2026-11-16T12:00:00Z"}`)
	}
	b.WriteString(`]}`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, LaneModelsName), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLaneModels(dir); err == nil {
		t.Fatal("more entries than are kept loaded")
	}
}
