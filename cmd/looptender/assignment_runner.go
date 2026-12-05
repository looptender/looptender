package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func assignmentDigest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%d:", len(part))
		io.WriteString(h, part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Selection identity uses the absolute spelling chosen by the operator. The
// evidence additionally binds the resolved files and bytes actually inspected.
func assignmentRunner(path string) *control.AssignmentSelection {
	selected, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	s := &control.AssignmentSelection{Lane: "acp_" + assignmentDigest("antigravity_acp", selected, "primary"), State: "unavailable"}
	c, err := config.LoadCaptured(selected, config.CaptureOptions{})
	if err != nil || !c.Complete || c.Config.Loop.Adapter != "antigravity" {
		return s
	}
	runtime, err := filepath.EvalSymlinks(c.Config.Loop.StateDir)
	if err != nil {
		return s
	}
	target := filepath.Join(runtime, "targets", "primary")
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || resolved != target {
		return s
	}
	inputs := []string{c.Config.SourcesDigest(), runtime, target}
	for _, source := range c.Sources {
		resolved, err := filepath.EvalSymlinks(source.Path)
		if err != nil {
			return s
		}
		inputs = append(inputs, string(source.Kind), resolved, source.SHA256)
	}
	a, err := runner.Dir(target).InspectAntigravityAssignment()
	if err != nil {
		return s
	}
	inputs = append(inputs, a.Session, a.Revision)
	s.Session = &control.AssignmentSession{Backend: "antigravity_acp", Reference: a.Session, ExecutionOwner: "runner", Observation: "prompt_reservation", Evidence: assignmentDigest(inputs...)}
	s.State = "observed"
	return s
}

func matchAssignmentSession(row control.AssignmentRow, declared string, selected *control.AssignmentSelection) bool {
	if row.Spec.Lane != declared {
		return false
	}
	binding := row.Spec.SessionBinding()
	if binding.Backend == "bb" {
		return selected == nil && binding.Reference == declared
	}
	return selected != nil && selected.State == "observed" && selected.Lane == declared && selected.Session != nil && *selected.Session == binding
}
