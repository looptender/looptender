package control

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fullGoalInput(fill string) GoalSpec {
	refs := make([]string, 32)
	for i := range refs {
		refs[i] = strings.Repeat(fill, 2048/len(fill))
	}
	return GoalSpec{Title: strings.Repeat(fill, 256/len(fill)), ObjectiveRefs: refs, AcceptanceRefs: refs,
		ScopeRefs: refs, AuthorizationRefs: refs, EvidenceRefs: refs,
		NextAction: &GoalNextAction{Summary: strings.Repeat(fill, 1024/len(fill)), Refs: refs}}
}

func TestGoalInputMaximumEncoding(t *testing.T) {
	// A one-byte character can require six JSON bytes. All six arrays and both
	// text fields are full; syntax adds 715 bytes to 394496 * 6 content bytes.
	spec := fullGoalInput("<")
	compact, _ := json.Marshal(spec)
	if len(compact) != 2367691 {
		t.Fatalf("reassess input bound: compact maximum = %d", len(compact))
	}
	formatted, _ := json.MarshalIndent(spec, "", "  ")
	if len(formatted) != 2368779 {
		t.Fatalf("formatted maximum = %d", len(formatted))
	}
	for _, b := range [][]byte{compact, formatted} {
		got, err := ParseGoalSpec(b)
		if err != nil || !reflect.DeepEqual(got, spec) {
			t.Fatalf("valid full specification refused or changed: %v", err)
		}
	}
	// Input capacity is separate from retained history: even a valid spec may
	// expand past 1 MiB when stored. Refuse without creating or replacing history.
	dir := t.TempDir()
	if _, err := WriteGoal(dir, "fictional", "", spec, "", 0); err == nil {
		t.Fatal("escape-heavy store overflow accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, GoalName)); !os.IsNotExist(err) {
		t.Fatal("store overflow created record")
	}
	g, err := WriteGoal(dir, "fictional", "", testGoalSpec(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, GoalName))
	if _, err := WriteGoal(dir, "fictional", "", spec, g.ID, 1); err == nil {
		t.Fatal("store overflow revision accepted")
	}
	after, _ := os.ReadFile(filepath.Join(dir, GoalName))
	if !bytes.Equal(before, after) {
		t.Fatal("store overflow replaced history")
	}
}

func TestGoalInputByteBoundaryAndPrivacy(t *testing.T) {
	good, _ := json.Marshal(testGoalSpec())
	exact := append(append([]byte(nil), good...), bytes.Repeat([]byte(" "), (3<<20)-len(good))...)
	if _, err := ParseGoalSpec(exact); err != nil {
		t.Fatal("exact input boundary refused", err)
	}
	for _, b := range [][]byte{append(exact, ' '), bytes.Repeat([]byte("x"), (3<<20)+1)} {
		if _, err := ParseGoalSpec(b); err == nil || err.Error() != "goal input exceeds maximum size (3 MiB)" {
			t.Fatalf("oversize not refused before decoding: %v", err)
		}
	}
}

func TestGoalInputFieldLimitsAndDecoderCompatibility(t *testing.T) {
	for name, mutate := range map[string]func(*GoalSpec){
		"title":               func(s *GoalSpec) { s.Title = strings.Repeat("x", 257) },
		"summary":             func(s *GoalSpec) { s.NextAction.Summary = strings.Repeat("x", 1025) },
		"objective count":     func(s *GoalSpec) { s.ObjectiveRefs = append(s.ObjectiveRefs, "extra") },
		"acceptance count":    func(s *GoalSpec) { s.AcceptanceRefs = append(s.AcceptanceRefs, "extra") },
		"scope count":         func(s *GoalSpec) { s.ScopeRefs = append(s.ScopeRefs, "extra") },
		"authorization count": func(s *GoalSpec) { s.AuthorizationRefs = append(s.AuthorizationRefs, "extra") },
		"evidence count":      func(s *GoalSpec) { s.EvidenceRefs = append(s.EvidenceRefs, "extra") },
		"next count":          func(s *GoalSpec) { s.NextAction.Refs = append(s.NextAction.Refs, "extra") },
		"reference bytes":     func(s *GoalSpec) { s.ObjectiveRefs = []string{strings.Repeat("x", 2049)} },
		"multibyte reference": func(s *GoalSpec) { s.ObjectiveRefs = []string{strings.Repeat("界", 683)} },
		"blank reference":     func(s *GoalSpec) { s.ObjectiveRefs = []string{" \t\n"} },
	} {
		t.Run(name, func(t *testing.T) {
			s := fullGoalInput("x")
			mutate(&s)
			b, _ := json.Marshal(s)
			if _, err := ParseGoalSpec(b); err == nil {
				t.Fatal("field limit widened")
			}
		})
	}
	// This size-only change retains encoding/json's existing last-value behavior.
	duplicate := []byte(`{"title":"first","title":"last","objectiveRefs":["x"],"acceptanceRefs":["y"]}`)
	got, err := ParseGoalSpec(duplicate)
	if err != nil || got.Title != "last" {
		t.Fatal("duplicate decoding changed", err)
	}
	for _, b := range [][]byte{[]byte(`{"title":"private-fixture"`), append(duplicate, []byte(` {}`)...), []byte(`{"title":"private-fixture","objectiveRefs":["x"],"acceptanceRefs":["y"],"unknown":"secret-fixture"}`)} {
		if _, err := ParseGoalSpec(b); err == nil || strings.Contains(err.Error(), "fixture") {
			t.Fatalf("malformed input accepted or echoed: %v", err)
		}
	}
}
