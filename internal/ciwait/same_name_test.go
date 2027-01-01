package ciwait

import (
	"context"
	"fmt"
	"testing"
)

func workflowRun(id, workflowID int, workflow, status, conclusion string) string {
	return fmt.Sprintf(`{"id":%d,"workflow_id":%d,"head_sha":%q,"status":%q,"conclusion":%q,"name":%q}`, id, workflowID, sha, status, conclusion, workflow)
}

func TestWorkflowsSharingANameAreEachCounted(t *testing.T) {
	f := &fakeGH{
		lists: []string{
			"[" + workflowRun(22, 1, "Checks", "completed", "success") + "," + workflowRun(21, 2, "Checks", "in_progress", "") + "," + workflowRun(20, 1, "Checks", "completed", "cancelled") + "]",
			"[" + workflowRun(22, 1, "Checks", "completed", "success") + "," + workflowRun(21, 2, "Checks", "completed", "failure") + "," + workflowRun(20, 1, "Checks", "completed", "cancelled") + "]",
		},
		jobs: map[string]string{"21": `{"jobs":[]}`, "22": `{"jobs":[]}`},
	}
	rep, err := Wait(context.Background(), f.gh, opts())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Conclusion != "failure" || rep.ExitCode() != ExitFailure || len(rep.Runs) != 2 || rep.Runs[0].ID != 21 || rep.Runs[1].ID != 22 {
		t.Fatalf("%+v", rep)
	}
	if s := rep.Runs[1].Superseded; len(s) != 1 || s[0] != 20 || len(rep.Runs[0].Superseded) != 0 {
		t.Fatalf("superseded: %+v", rep.Runs)
	}
}
