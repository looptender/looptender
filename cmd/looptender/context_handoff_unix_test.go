//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A loop without propose_handoff_at_tokens has no contextHandoff in
// status --json and no line in status, so its output is unchanged. With
// the key, an estimated reading from the stand-in bb at or above the
// threshold proposes, labelled as BB's estimate.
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
	if !h.Propose || h.Reason != "propose_handoff" || h.Estimated == nil || !*h.Estimated || h.UsedTokens != 48_000 || h.ThresholdTokens != 40_000 {
		t.Fatalf("contextHandoff %+v", h)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "context handoff: propose a handoff: about 48,000 of 200,000 tokens used (estimated by BB, ") {
		t.Fatalf("status with the key:\n%s", text)
	}
}
