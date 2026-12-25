package telegram

import (
	"strings"
	"testing"
	"time"
)

func TestPhoneTextNamesTheLabelledDevice(t *testing.T) {
	empty, _ := FormatStatusMessage("laptop", nil, time.Time{})
	if !strings.HasSuffix(empty, "\nNo registered loops on laptop.") {
		t.Error(empty)
	}
	if got := NoLoopsText(""); got != "No registered loops." {
		t.Error(got)
	}
	review, _, err := FormatResumeReviewMessage(ResumeReview{Device: "laptop", Loop: "example-loop", RegistrationID: "loop_0123456789abcdef0123456789abcdef", TicketID: "resume_fedcba9876543210fedcba9876543210", Paused: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(review, "Confirming clears these holds on laptop.") || strings.Contains(review, "this device") {
		t.Error(review)
	}
}
