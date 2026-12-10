package config

import (
	"errors"
	"fmt"
)

func (c Candidate) SwitchesInPlace() bool {
	return c.Adapter == "bb" && c.BB != nil && c.BB.SwitchInPlace && c.BB.Thread != ""
}

func (l Loop) checkInPlace(fb *Fallbacks) error {
	if fb == nil {
		return nil
	}
	primary := l.PrimaryCandidate()
	routes := append([]Candidate{primary}, fb.Candidates...)
	var errs []error
	for i, c := range fb.Candidates {
		if !c.SwitchesInPlace() {
			continue
		}
		if primary.Adapter != "bb" || primary.BB == nil || primary.BB.Thread != c.BB.Thread {
			errs = append(errs, fmt.Errorf("candidates[%d].bb.switch_in_place needs bb.thread to be the loop's own thread (loop.bb.thread): a switch in place changes the model of the conversation the loop is in", i))
			continue
		}
		if c.Provider != "" && primary.Provider != "" && c.Provider != primary.Provider {
			errs = append(errs, fmt.Errorf("candidates[%d].bb.switch_in_place: provider %s differs from the loop's provider %s, and a BB thread keeps its provider", i, c.Provider, primary.Provider))
			continue
		}
		for _, r := range routes {
			if r.ID == c.ID || r.Adapter != "bb" || r.BB == nil || r.BB.Thread != c.BB.Thread {
				continue
			}
			name := "fallback " + r.ID
			if r.ID == "primary" {
				name = "the primary (loop.bb)"
			}
			if c.BB.Model != "" && r.BB.Model == "" {
				errs = append(errs, fmt.Errorf("candidates[%d].bb.switch_in_place: %s is on the same thread and sets no bb.model, so moving back to it could not set the thread's model back", i, name))
			}
			if c.BB.Reasoning != "" && r.BB.Reasoning == "" {
				errs = append(errs, fmt.Errorf("candidates[%d].bb.switch_in_place: %s is on the same thread and sets no bb.reasoning, so moving back to it could not set the thread's reasoning level back", i, name))
			}
		}
	}
	return errors.Join(errs...)
}
