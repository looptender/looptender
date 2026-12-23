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
