package state

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func switchTerms() map[string]any {
	return map[string]any{
		"version":     1,
		"id":          "switch-example",
		"route":       "primary",
		"provider":    "claude-code",
		"set":         map[string]any{"model": "example-large", "effort": "high"},
		"lanes":       map[string]any{"model": "example-large", "effort": "medium"},
		"by":          "command",
		"confirmedAt": "2030-01-02T15:00:00Z",
		"endsAt":      "2030-01-03T03:00:00Z",
	}
}

func switchInForce() map[string]any {
	m := switchTerms()
	m["state"] = "in_force"
	m["beforeModel"] = map[string]any{"value": "example-medium", "source": "observed"}
	m["beforeEffort"] = map[string]any{"value": "medium", "source": "configured"}
	m["appliedAt"] = "2030-01-02T15:04:00Z"
	return m
}

func writeSwitch(t *testing.T, name string, v any) string {
	t.Helper()
	dir := t.TempDir()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadModelSwitch(t *testing.T) {
	if s, err := LoadModelSwitch(t.TempDir()); s != nil || err != nil {
		t.Fatalf("no file: %v %v", s, err)
	}
	s, err := LoadModelSwitch(writeSwitch(t, ModelSwitchName, switchInForce()))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	want := decide.SwitchRecord{
		State: decide.SwitchInForce, Route: "primary", Provider: "claude-code",
		Model:       decide.SwitchPart{Set: "example-large", Before: "example-medium"},
		Effort:      decide.SwitchPart{Set: "high", Before: "medium"},
		ConfirmedAt: start, EndsAt: start.Add(12 * time.Hour),
	}
	if got := s.Decision(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	window := config.SwitchWindow{Route: "primary", Provider: "claude-code", Model: "example-large", Effort: "high", From: start.Add(4 * time.Minute), Until: start.Add(12 * time.Hour)}
	if got := s.Window(); got == nil || *got != window {
		t.Fatalf("window %+v, want %+v", got, window)
	}
	s.ModelStoodDown = true
	window.Model = ""
	if got := s.Window(); got == nil || *got != window {
		t.Fatalf("window with a part stood down %+v, want %+v", got, window)
	}
	s.State = decide.SwitchRevertUnconfirmed
	if got := s.Window(); got != nil {
		t.Fatalf("a switch being put back has a window: %+v", got)
	}
}

func TestLoadModelSwitchStates(t *testing.T) {
	const at = "2030-01-03T03:02:00Z"
	for state, want := range map[string]struct{ applied, ended bool }{
		"pending": {false, false}, "apply_unconfirmed": {true, false}, "in_force": {true, false}, "revert_unconfirmed": {true, false},
		"reverted": {true, true}, "ended_left": {true, true}, "ended_elsewhere": {true, true}, "stood_down": {true, true},
		"expired": {false, true}, "refused": {false, true},
	} {
		for _, applied := range []bool{false, true} {
			for _, ended := range []bool{false, true} {
				m := switchInForce()
				m["state"] = state
				if !applied {
					delete(m, "appliedAt")
				}
				if ended {
					m["endedAt"] = at
				}
				_, err := LoadModelSwitch(writeSwitch(t, ModelSwitchName, m))
				if ok := applied == want.applied && ended == want.ended; ok != (err == nil) {
					t.Errorf("%s applied=%v ended=%v: %v", state, applied, ended, err)
				}
			}
		}
	}
}

func TestLoadModelSwitchKeepsAReplacedValue(t *testing.T) {
	m := switchInForce()
	delete(m, "appliedAt")
	m["state"], m["replacedModel"] = "pending", "example-other"
	s, err := LoadModelSwitch(writeSwitch(t, ModelSwitchName, m))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Decision().Model; got != (decide.SwitchPart{Set: "example-large", Before: "example-medium", Replaced: "example-other"}) {
		t.Fatalf("got %+v", got)
	}
	m["state"], m["endedAt"] = "reverted", "2030-01-03T03:02:00Z"
	if _, err := LoadModelSwitch(writeSwitch(t, ModelSwitchName, m)); err != nil {
		t.Fatalf("a replacement put back before it applied: %v", err)
	}
}

func TestLoadModelSwitchRefusesBadRecords(t *testing.T) {
	terms := map[string]map[string]any{
		"another version":      {"version": 2},
		"no id":                {"id": ""},
		"an id with a path":    {"id": "../example"},
		"a bad route":          {"route": "example route"},
		"no provider":          {"provider": ""},
		"names nothing":        {"set": map[string]any{}},
		"a bad model":          {"set": map[string]any{"model": "example large"}},
		"a model like a flag":  {"set": map[string]any{"model": "--example"}},
		"a bad effort":         {"set": map[string]any{"effort": "High!"}},
		"an empty lane part":   {"lanes": map[string]any{}},
		"a bad lane model":     {"lanes": map[string]any{"model": "example large"}},
		"set by a thread":      {"by": "thread"},
		"no confirmation time": {"confirmedAt": "0001-01-01T00:00:00Z"},
		"under 15 minutes":     {"endsAt": "2030-01-02T15:14:59Z"},
		"over 72 hours":        {"endsAt": "2030-01-05T15:00:01Z"},
		"ends before it began": {"endsAt": "2030-01-02T14:00:00Z"},
		"an unknown field":     {"example": true},
	}
	records := map[string]map[string]any{
		"an unknown state":            {"state": "example"},
		"no state":                    {"state": ""},
		"in force, nothing to return": {"beforeModel": nil},
		"an unknown source":           {"beforeModel": map[string]any{"value": "example-medium", "source": "guess"}},
		"observed nothing":            {"beforeModel": map[string]any{"value": "", "source": "observed"}},
		"applied before it was set":   {"appliedAt": "2030-01-02T14:59:59Z"},
		"applied at the end":          {"appliedAt": "2030-01-03T03:00:00Z"},
		"before for an unnamed part":  {"set": map[string]any{"model": "example-large"}},
		"a bad replaced model":        {"replacedModel": "example large"},
	}
	refused := func(kind, name string, base, change map[string]any, load func(string) error, file string) {
		t.Helper()
		maps.Copy(base, change)
		if err := load(writeSwitch(t, file, base)); err == nil {
			t.Errorf("%s, %s: accepted", kind, name)
		}
	}
	record := func(dir string) error { _, err := LoadModelSwitch(dir); return err }
	request := func(dir string) error { _, err := LoadModelSwitchRequest(dir); return err }
	for name, change := range terms {
		refused("request", name, switchTerms(), change, request, ModelSwitchRequestName)
		base := switchInForce()
		if name == "a bad model" || name == "a model like a flag" {
			delete(base, "beforeEffort")
		}
		if name == "a bad effort" {
			delete(base, "beforeModel")
		}
		refused("record", name, base, change, record, ModelSwitchName)
	}
	for name, change := range records {
		refused("record", name, switchInForce(), change, record, ModelSwitchName)
	}
	refused("request", "a state", switchTerms(), map[string]any{"state": "in_force"}, request, ModelSwitchRequestName)
}

func TestLoadModelSwitchBounds(t *testing.T) {
	for _, ends := range []string{"2030-01-02T15:15:00Z", "2030-01-05T15:00:00Z"} {
		m := switchTerms()
		m["endsAt"] = ends
		r, err := LoadModelSwitchRequest(writeSwitch(t, ModelSwitchRequestName, m))
		if err != nil {
			t.Fatalf("%s: %v", ends, err)
		}
		if got := r.Decision(); got.State != decide.SwitchPending || got.Model.Set != "example-large" || got.Effort.Set != "high" {
			t.Fatalf("%s: %+v", ends, got)
		}
	}
}

func TestLoadModelSwitchRefusesUnsafeFiles(t *testing.T) {
	good, err := json.Marshal(switchInForce())
	if err != nil {
		t.Fatal(err)
	}
	for name, write := range map[string]func(path string) error{
		"a directory": func(p string) error { return os.Mkdir(p, 0o700) },
		"not JSON":    func(p string) error { return os.WriteFile(p, []byte("example"), 0o600) },
		"two values":  func(p string) error { return os.WriteFile(p, append(good, good...), 0o600) },
		"empty":       func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"over the limit": func(p string) error {
			return os.WriteFile(p, append(good, strings.Repeat(" ", maxModelSwitchBytes)...), 0o600)
		},
		"readable by all": func(p string) error { return os.WriteFile(p, good, 0o644) },
		"a symbolic link": func(p string) error {
			target := filepath.Join(filepath.Dir(p), "example.json")
			if err := os.WriteFile(target, good, 0o600); err != nil {
				return err
			}
			return os.Symlink(target, p)
		},
	} {
		if runtime.GOOS == "windows" && (name == "readable by all" || name == "a symbolic link") {
			continue
		}
		dir := t.TempDir()
		if err := write(filepath.Join(dir, ModelSwitchName)); err != nil {
			t.Fatal(err)
		}
		if s, err := LoadModelSwitch(dir); s != nil || err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestModelSwitchGivesUpAfterTheSameTimeAsTheStepDown(t *testing.T) {
	if decide.ModelSwitchUnconfirmedFor != UnconfirmedFor {
		t.Fatalf("%v and %v differ", decide.ModelSwitchUnconfirmedFor, UnconfirmedFor)
	}
}
