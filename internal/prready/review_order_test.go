package prready

import "testing"

func TestReviewRefusalReasonIsStable(t *testing.T) {
	s := fixture()
	s.PR.Reviews = conn(
		Review{ID: "review1", State: "CHANGES_REQUESTED", SubmittedAt: "2026-01-01T00:00:00Z", Author: &struct{ Login string }{"example-reviewer"}, Commit: &OID{head}},
		Review{ID: "review2", State: "APPROVED", SubmittedAt: "2026-01-01T00:00:00Z", Author: &struct{ Login string }{"example-approver"}, Commit: &OID{base}},
	)
	for i := 0; i < 200; i++ {
		if r := evaluate(s); r.Reason != "changes_requested" {
			t.Fatalf("run %d: reason %q", i, r.Reason)
		}
	}
}
