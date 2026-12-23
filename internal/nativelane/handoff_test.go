package nativelane

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestHandoffFieldsMatchTheSchema(t *testing.T) {
	var tags []string
	ty := reflect.TypeOf(control.AssignmentHandoff{})
	for i := 0; i < ty.NumField(); i++ {
		tags = append(tags, strings.Split(ty.Field(i).Tag.Get("json"), ",")[0])
	}
	if !reflect.DeepEqual(tags, HandoffFields) {
		t.Fatalf("schema fields %v, listed %v", tags, HandoffFields)
	}
}

func TestTheInstructedExampleIsAcceptedForItsLane(t *testing.T) {
	text := HandoffInstructions("docs")
	var example string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "{") {
			example = line
		}
	}
	if _, err := control.ParseLaneHandoff([]byte(example), "docs"); err != nil {
		t.Fatalf("the example the lane is given is refused: %s", example)
	}
	if _, err := control.ParseLaneHandoff([]byte(example), "other"); err == nil {
		t.Fatal("the example was accepted for another lane")
	}
	if !strings.Contains(text, "Stop only processes you started, by their recorded process or task ID; never by name or pattern.") {
		t.Fatal("the lane is not told which processes it may stop")
	}
	if !strings.Contains(text, "looptender assignment handoff --draft --file") {
		t.Fatal("the lane is not told how to check its handoff")
	}
}

func TestARejectedHandoffSaysWhy(t *testing.T) {
	valid := `{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example/evidence.md"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}`
	cases := []struct {
		name, body, want string
	}{
		{"its own shape", `{"lane":"docs","status":"merged","summary":"fictional","pr":12,"branch":"cb/example","head":"abc","report":"report.md"}`, "fields the lane handoff schema does not define: branch, head, lane, pr, report, status, summary"},
		{"missing fields", `{"assignment":"docs","declaredBy":"docs"}`, "missing required fields: assignmentRevision, declaredAt, outcome, availability, blocker, evidenceRefs"},
		{"another lane", strings.Replace(valid, `"declaredBy":"docs"`, `"declaredBy":"tests"`, 1), "declaredBy is not this lane's ID"},
		{"bad outcome", strings.Replace(valid, `"outcome":"complete"`, `"outcome":"merged"`, 1), "a field has a value"},
		{"not an object", `["docs"]`, "not one JSON object"},
		{"odd field name", `{"bad name!":1}`, "a field the lane handoff schema does not define"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if err := os.MkdirAll(OutDir(dir, "docs"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(HandoffPath(dir, "docs"), []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		h := readHandoff(dir, "docs")
		if h.Valid || !strings.Contains(h.Problem, c.want) {
			t.Fatalf("%s: %+v, want %q", c.name, h, c.want)
		}
	}
	dir := t.TempDir()
	if h := readHandoff(dir, "docs"); h.Valid || h.Problem != "no handoff file was written" {
		t.Fatalf("missing file: %+v", h)
	}
	if err := os.MkdirAll(filepath.Dir(HandoffPath(dir, "docs")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HandoffPath(dir, "docs"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if h := readHandoff(dir, "docs"); !h.Valid || h.Outcome != "complete" || h.Problem != "" {
		t.Fatalf("valid handoff: %+v", h)
	}
}

func TestALegacyHandoffIsRefusedWithItsReasonAndPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(LaneDir(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LegacyHandoffPath(dir, "docs"), []byte(`{"assignment":"docs","declaredBy":"docs"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	problem, path := HandoffNotAccepted(dir, "docs")
	if !strings.Contains(problem, "missing required fields: assignmentRevision") || path != LegacyHandoffPath(dir, "docs") {
		t.Fatalf("legacy handoff: %q from %s", problem, path)
	}
	if err := os.Remove(LegacyHandoffPath(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere.json"), LegacyHandoffPath(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if problem, path := HandoffNotAccepted(dir, "docs"); problem != "the handoff path is not a regular file" || path != LegacyHandoffPath(dir, "docs") {
		t.Fatalf("legacy symlink: %q from %s", problem, path)
	}
	if err := os.Remove(LegacyHandoffPath(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if problem, path := HandoffNotAccepted(dir, "docs"); problem != "no handoff file was written" || path != HandoffPath(dir, "docs") {
		t.Fatalf("neither file: %q from %s", problem, path)
	}
}
