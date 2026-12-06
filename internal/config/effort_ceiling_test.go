package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCeilingDirection(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{"", "", CeilingSame},
		{"high", "high", CeilingSame},
		{"", "max", CeilingLower}, // any ceiling is more restrictive than none
		{"", "high", CeilingLower},
		{"high", "medium", CeilingLower},
		{"high", "minimal", CeilingLower},
		{"high", "xhigh", CeilingRaise},
		{"low", "max", CeilingRaise},
		{"high", "", CeilingRaise}, // clearing
		{"unreadable", "minimal", CeilingRaise},
		{"unreadable", "", CeilingRaise},
	} {
		if got := CeilingDirection(tc.from, tc.to); got != tc.want {
			t.Errorf("CeilingDirection(%q, %q) = %s, want %s", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestEffortCeilingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", EffortCeilingFileName)
	if c, err := LoadEffortCeiling(path); err != nil || c.Effort != "" {
		t.Fatalf("absent: %+v %v", c, err)
	}
	who := TimingChanger{By: "person", Caller: "person", Via: "command"}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	if _, err := SetEffortCeiling(path, "extreme", who, at); err == nil {
		t.Fatal("a level off the scale was saved")
	}
	if _, err := SetEffortCeiling(path, "high", TimingChanger{}, at); err == nil {
		t.Fatal("a change with no caller was saved")
	}
	for i := 0; i < EffortCeilingHistoryLimit+3; i++ {
		lvl := EffortScale[i%len(EffortScale)]
		if _, err := SetEffortCeiling(path, lvl, who, at.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	c, err := LoadEffortCeiling(path)
	if err != nil || len(c.History) != EffortCeilingHistoryLimit {
		t.Fatalf("history: %d %v", len(c.History), err)
	}
	last := c.History[len(c.History)-1]
	if c.Effort != last.To || last.From != c.History[len(c.History)-2].To {
		t.Fatalf("history chain: %+v", c.History[len(c.History)-2:])
	}
	for _, bad := range []string{"{", `{"version":2,"effort":"high"}`, `{"version":1,"effort":"extreme"}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadEffortCeiling(path); err != ErrEffortCeilingUnreadable {
			t.Errorf("%s: %v", bad, err)
		}
	}
	saved, err := SetEffortCeiling(path, "", who, at)
	if err != nil || saved.Effort != "" || saved.History[0].From != "unreadable" {
		t.Fatalf("replace unreadable: %+v %v", saved, err)
	}
}

// Every configured route and the lanes a new-conversation route starts are
// compared; a switched-off route too; an unstated effort is not refused.
func TestEffortCeilingRoutes(t *testing.T) {
	cfg := &Config{}
	cfg.Loop.Agent = Agent{Adapter: "bb", Provider: "claude-code", BB: &BB{Thread: "thr_example", Model: "claude-fable-5-1", Reasoning: "high"}}
	cfg.FallbackSet = &Fallbacks{Candidates: []Candidate{
		{ID: "same-high", Agent: Agent{Adapter: "bb", Provider: "claude-code", BB: &BB{Thread: "thr_example_b", Model: "claude-fable-5-1", Reasoning: "high"}}},
		{ID: "off-xhigh", Disabled: true, Agent: Agent{Adapter: "bb", Provider: "claude-code", BB: &BB{Thread: "thr_example_c", Model: "claude-fable-5-1", Reasoning: "xhigh"}}},
		{ID: "unstated", Agent: Agent{Adapter: "bb", Provider: "codex", BB: &BB{Thread: "thr_example_d"}}},
		{ID: "odd", Agent: Agent{Adapter: "bb", Provider: "example-provider", BB: &BB{Thread: "thr_example_e", Model: "example-model", Reasoning: "turbo"}}},
		{ID: "new-thread", Agent: Agent{Adapter: "bb", Provider: "claude-code", BB: &BB{NewThread: true, Model: "claude-fable-5-1", Reasoning: "medium", ChildModel: "claude-sonnet-5-5", ChildReasoning: "max"}}},
	}}
	if cfg.EffortCeilingRoutes("") != nil {
		t.Fatal("compared with no ceiling")
	}
	want := map[string]string{
		"primary/loop": CeilingWithin, "same-high/loop": CeilingWithin, "off-xhigh/loop": CeilingAbove,
		"unstated/loop": CeilingUnstated, "odd/loop": CeilingOffScale,
		"new-thread/loop": CeilingWithin, "new-thread/lanes": CeilingAbove,
	}
	got := cfg.EffortCeilingRoutes("high")
	if len(got) != len(want) {
		t.Fatalf("routes: %+v", got)
	}
	for _, r := range got {
		if w := want[r.ID+"/"+r.Role]; r.Verdict != w {
			t.Errorf("%s/%s: %s, want %s", r.ID, r.Role, r.Verdict, w)
		}
		if r.Refused() != (r.Verdict == CeilingAbove || r.Verdict == CeilingOffScale) {
			t.Errorf("%s: refused %v", r.ID, r.Refused())
		}
	}
	// One step higher, only the max lanes and the off-scale route remain.
	refused := 0
	for _, r := range cfg.EffortCeilingRoutes("xhigh") {
		if r.Refused() {
			refused++
		}
	}
	if refused != 2 {
		t.Fatalf("at xhigh %d refused, want 2", refused)
	}
}
