package main

import (
	"testing"

	"github.com/looptender/looptender/internal/nativelane"
)

func TestStudioRefusesALaneBranchARecordCannotPublish(t *testing.T) {
	for branch, ok := range map[string]bool{"cb/docs-lane": true, "lt/docs": true, "lt/x+y": false, "lt/é": false, "lt/x,y": false, "lt/docs.lock": false} {
		if studioLaneBranchOK(branch) != ok {
			t.Errorf("%q: %v", branch, !ok)
		}
	}
	lane := nativelane.Lane{ID: "docs"}
	if _, _, err := studioCheckpointSuccessorDefaults(lane, "chk-abcdef", "", "lt/x+y"); err == nil {
		t.Error("a successor branch a record cannot publish was accepted")
	}
	if _, branch, err := studioCheckpointSuccessorDefaults(lane, "chk-abcdef", "", ""); err != nil || branch != "lt/docs-c-abcdef" {
		t.Errorf("default successor branch %q %v", branch, err)
	}
}
