//go:build unix

package main

import (
	"strings"
	"testing"
)

func TestFinishRunsTheRealPersonCheck(t *testing.T) {
	run := func(t *testing.T, agentAbove bool, set func(t *testing.T)) (int, string, string, *finishRig) {
		r := newFinishRig(t, spSession)
		startFirstSessionByPerson = productionStartFirstSessionByPerson
		asPerson(t)
		withReviewLevelChain(t, agentAbove)
		if set != nil {
			set(t)
		}
		code, out, errOut := r.finish("no\n")
		return code, out, errOut, r
	}
	refused := func(t *testing.T, agentAbove bool, set func(t *testing.T)) {
		t.Helper()
		code, out, errOut, r := run(t, agentAbove, set)
		if code != exitFailed || out != "" || !strings.Contains(errOut, "a person runs it from an ordinary terminal outside BB") {
			t.Errorf("exit %d: %s\n%s", code, errOut, out)
		}
		if all, _ := r.calls(); len(all) > 0 {
			t.Errorf("ran %q", all)
		}
		r.unchanged("a refused caller")
	}
	t.Run("no marker anywhere reaches the review", func(t *testing.T) {
		if _, out, errOut, _ := run(t, false, nil); !strings.Contains(out, "Type yes") {
			t.Fatalf("a person was refused: %s\n%s", errOut, out)
		}
	})
	for _, marker := range completionMarkers {
		t.Run(marker+" set", func(t *testing.T) {
			refused(t, false, func(t *testing.T) { t.Setenv(marker, "example") })
		})
		t.Run(marker+" present and empty", func(t *testing.T) {
			refused(t, false, func(t *testing.T) { t.Setenv(marker, "") })
		})
	}
	t.Run("a marker on a parent process", func(t *testing.T) {
		refused(t, true, nil)
	})
}
