//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestContextHandoffOnlyWithTheKey(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	write(t, filepath.Join(f.bbDir, "thr_primary.context"), `{"usage":{"estimated":true,"modelContextWindow":200000,"usedTokens":48000}}`, 0o600)
	if v := f.tick(); v["action"] != "wake" {
		t.Fatalf("wake: %v", v)
	}
	_, out, _ := f.run("status", "--json")
	var v map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["contextWindow"] == nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, ok := v["contextHandoff"]; ok {
		t.Fatalf("contextHandoff without the key: %s", v["contextHandoff"])
	}
	if _, text, _ := f.run("status"); strings.Contains(text, "context handoff") {
		t.Fatalf("status without the key:\n%s", text)
	}

	cfg, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(cfg)+"  context_window:\n    propose_handoff_at_tokens: 40000\n", 0o600)
	_, out, _ = f.run("status", "--json")
	var w struct {
		ContextHandoff *contextHandoff `json:"contextHandoff"`
	}
	if err := json.Unmarshal([]byte(out), &w); err != nil || w.ContextHandoff == nil {
		t.Fatalf("%v: %s", err, out)
	}
	h := w.ContextHandoff
	if h.Propose || h.Reason != "host_compaction_unknown" || h.HostCompaction != "unknown" || h.Host != "" || h.Estimated == nil || !*h.Estimated || h.UsedTokens != 48_000 || h.ThresholdTokens != 40_000 {
		t.Fatalf("contextHandoff %+v", h)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "context handoff: no proposal: this target's host, which BB did not name, is not known to lack automatic compaction") {
		t.Fatalf("status with the key:\n%s", text)
	}
}

func TestContextHandoffCheckAndStatusAgree(t *testing.T) {
	f := newFixture(t)
	cfg, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(cfg)+"  context_window:\n    propose_handoff_at_tokens: 40000\n", 0o600)
	f.run("enable")
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"idle","providerId":"claude-code"}}`, 0o600)
	write(t, filepath.Join(f.bbDir, "thr_primary.context"), `{"usage":{"estimated":true,"modelContextWindow":200000,"usedTokens":48000}}`, 0o600)
	if v := f.tick(); v["action"] != "wake" {
		t.Fatalf("wake: %v", v)
	}
	dir := filepath.Join(f.dir, "state")
	st, err := state.Load(dir)
	if err != nil || st.Context == nil || st.Context.Latest.Provider != "claude-code" || st.Context.Latest.UsedTokens != 48_000 {
		t.Fatalf("reading %v %+v", err, st.Context)
	}
	if st.Context.HandoffProposed != nil {
		t.Fatalf("a crossing recorded on a host that compacts on its own: %+v", st.Context.HandoffProposed)
	}
	handoff := func() *contextHandoff {
		t.Helper()
		_, out, _ := f.run("status", "--json")
		var w struct {
			ContextHandoff *contextHandoff `json:"contextHandoff"`
		}
		if err := json.Unmarshal([]byte(out), &w); err != nil || w.ContextHandoff == nil {
			t.Fatalf("%v: %s", err, out)
		}
		return w.ContextHandoff
	}
	if c := handoff(); c.Propose || c.Rule != "host" || c.Reason != "host_compacts" || c.Host != "claude-code" || c.HostCompaction != "yes" || c.ProposedAt != nil {
		t.Fatalf("status after the check: %+v", c)
	}
	st.Context.HandoffProposed = &state.ContextHandoff{Threshold: 40_000, UsedTokens: 45_000, At: st.Context.Latest.At.Add(-time.Minute)}
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	if c := handoff(); c.Propose || c.Reason != "host_compacts" || c.ProposedAt != nil {
		t.Fatalf("status with an earlier build's crossing: %+v", c)
	}
	f.tick()
	if st, err = state.Load(dir); err != nil || st.Context == nil || st.Context.HandoffProposed != nil {
		t.Fatalf("the next check kept an earlier build's crossing: %v %+v", err, st.Context)
	}
}
