//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestAwaitUserDeniedStatusReadback(t *testing.T) {
	for _, tc := range []struct {
		name, record, state string
		paused              bool
	}{
		{"paused", `{"enabled":true,"paused":true}`, "paused", true},
		{"unheld", `{"enabled":true}`, "enabled", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOOPTENDER_WEBHOOK_URL", "")
			t.Setenv("LOOPTENDER_WEBHOOK_SECRET", "")
			f := newFixture(t)
			dir := filepath.Join(f.dir, "state")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			lockPath := filepath.Join(dir, "control.lock")
			write(t, lockPath, "", 0400)
			if file, err := os.OpenFile(lockPath, os.O_RDWR, 0); err == nil {
				file.Close()
				t.Skip("fixture can write read-only files")
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
			lock, err := os.Stat(lockPath)
			if err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(dir, control.FileName)
			write(t, record, tc.record, 0600)
			checkRecord := func() {
				t.Helper()
				current, err := os.Stat(lockPath)
				if err != nil || !os.SameFile(current, lock) || current.Mode() != lock.Mode() {
					t.Fatal("control lock changed or unreadable", err)
				}
				after, err := os.ReadFile(record)
				if err != nil || !bytes.Equal(after, []byte(tc.record)) {
					t.Fatal("control record changed or unreadable", err)
				}
			}

			const note = "fictional private question"
			code, out, errs := f.run("await-user", "--note", note)
			if code != exitFailed || out != "" || strings.Contains(errs, dir) || strings.Contains(errs, note) {
				t.Fatalf("unexpected await-user result, exit %d", code)
			}
			for _, want := range []string{
				"await-user request failed (permission denied opening the control lock)",
				"Check looptender status for this loop before assuming a hold or retrying",
				"Report the failure to the person",
				"Never grant write access to the state folder",
			} {
				if !strings.Contains(errs, want) {
					t.Errorf("missing %q", want)
				}
			}
			checkRecord()

			code, out, errs = f.run("status", "--json")
			if code != exitOK {
				t.Fatalf("status exit %d: %s", code, errs)
			}
			var status map[string]json.RawMessage
			if err := json.Unmarshal([]byte(out), &status); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := json.Unmarshal(status["controlState"], &state); err != nil || state != tc.state {
				t.Errorf("controlState = %q, want %q", state, tc.state)
			}
			var fields map[string]any
			if err := json.Unmarshal(status["control"], &fields); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]bool{"enabled": true, "paused": tc.paused, "awaitingUser": false} {
				if got := fields[key]; got != want {
					t.Errorf("control.%s = %v, want %t", key, got, want)
				}
			}
			checkRecord()
			if events := f.hooks.types(); events != "" {
				t.Errorf("unexpected reports: %s", events)
			}
		})
	}
}
