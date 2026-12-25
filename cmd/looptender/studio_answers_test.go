package main

import (
	"net/http"
	"slices"
	"testing"
)

func TestStudioNotThereAnswersKeepTheTextsStudioCompares(t *testing.T) {
	want := []string{
		"No memory store is named.",
		"No such memory store.",
		"No such record.",
		"No shared rules file.",
		"No such lane.",
	}
	var got []string
	for _, err := range studioNotThereAnswers {
		got = append(got, err.Error())
		if studioMemoryErrorStatus(err) != http.StatusNotFound {
			t.Errorf("%q is not a 404", err)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("answers = %q, want %q", got, want)
	}
	for _, err := range []error{errStudioMemoryUnread, errStudioMemoryShareRead, errStudioLaneUnread} {
		if slices.Contains(want, err.Error()) || studioMemoryErrorStatus(err) != http.StatusServiceUnavailable || studioLaneErrorStatus(errStudioLaneUnread, http.StatusNotFound) != http.StatusServiceUnavailable {
			t.Errorf("a failed read reads as not there: %q", err)
		}
	}
}

func TestStudioLaneFileAnswersSeparateMissingFromUnread(t *testing.T) {
	for _, c := range []struct {
		err    error
		text   string
		status int
	}{
		{errStudioNoReport, "This lane has no report.md yet.", http.StatusNotFound},
		{errStudioReportUnread, "This lane's report.md cannot be read.", http.StatusServiceUnavailable},
		{errStudioWorkEvents, "This lane's event log could not be read.", http.StatusServiceUnavailable},
	} {
		if got := studioLaneErrorStatus(c.err, http.StatusTeapot); c.err.Error() != c.text || got != c.status {
			t.Errorf("%q is a %d, want %q as a %d", c.err, got, c.text, c.status)
		}
	}
}
