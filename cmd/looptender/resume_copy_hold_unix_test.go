//go:build unix

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/control"
)

func copyAnswered(t *testing.T, dir string) (released func() bool) {
	t.Helper()
	target := filepath.Join(dir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	b, err := json.Marshal(map[string]any{"startedAt": at, "endedAt": at.Add(time.Minute), "outcome": sessionpipe.WakeAnsweredByCopy})
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(target, "sessionpipe-ask.json")
	write(t, record, string(b), 0o600)
	return func() bool {
		t.Helper()
		var r struct{ Outcome string }
		raw, err := os.ReadFile(record)
		if err = errors.Join(err, json.Unmarshal(raw, &r)); err != nil {
			t.Fatal(err)
		}
		return r.Outcome != sessionpipe.WakeAnsweredByCopy
	}
}

func TestOnlyAPersonsResumeReleasesTheHoldAfterACopyAnswered(t *testing.T) {
	for _, tc := range []struct {
		name     string
		set      func(*testing.T)
		args     []string
		released bool
	}{
		{name: "a person's resume", released: true},
		{name: "a person clearing only the await-user hold", args: []string{"--await-user-only"}, released: true},
		{name: "another loop's supervised session", set: func(t *testing.T) { t.Setenv(control.SupervisedLoopVar, "/example/other-loop") }},
		{name: "a parent process with a marker", set: func(t *testing.T) { withReplyChain(t, true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			holdAtProgressLimit(t, f, dir)
			released := copyAnswered(t, dir)
			if tc.set != nil {
				tc.set(t)
			}
			args := append([]string{"resume"}, tc.args...)
			if len(tc.args) > 0 {
				args = append(args, "--since", control.HoldSince(ctlOf(t, f)))
			}
			if code, out, errs := f.run(args...); code != exitOK {
				t.Fatalf("resume: %d %s %s", code, out, errs)
			}
			if got := released(); got != tc.released {
				t.Fatalf("released %t, want %t", got, tc.released)
			}
		})
	}
}
