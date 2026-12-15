//go:build unix

package main

import (
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
)

func TestAnotherLoopsSessionIsNeverRecordedAsThePerson(t *testing.T) {
	for _, tc := range []struct {
		name, operation string
		held            bool
		act             func(*fixture, string) (int, string, string)
	}{
		{"resume", "resume", true, func(f *fixture, _ string) (int, string, string) { return f.run("resume") }},
		{"resume of one question", "resume_await_user", true, func(f *fixture, dir string) (int, string, string) {
			code, out := directAwaitOnly(t, f, sinceOf(t, dir))
			return code, out, out
		}},
		{"wait", "wait", false, func(f *fixture, _ string) (int, string, string) {
			return f.run("wait", "--until", "host-session", "--note", "fictional outage")
		}},
	} {
		for _, supervised := range []bool{false, true} {
			f, dir := awaitOnlyFixture(t)
			if tc.held {
				if code, _, errs := f.run("await-user", "--note", "fictional question"); code != exitOK {
					t.Fatal(errs)
				}
			}
			want := "terminal"
			if supervised {
				t.Setenv(control.SupervisedLoopVar, t.TempDir())
				want = "unavailable"
			}
			if code, _, errs := tc.act(f, dir); code != exitOK {
				t.Fatalf("%s, supervised %v: exit %d %s", tc.name, supervised, code, errs)
			}
			j, err := incident.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			last := j.Records[len(j.Records)-1].ControlChange
			if last == nil || last.Operation != tc.operation || last.Caller != want {
				t.Fatalf("%s, supervised %v: recorded %+v, want %s by %s", tc.name, supervised, last, tc.operation, want)
			}
			if tc.held && j.LastPersonResume().IsZero() != supervised {
				t.Fatalf("%s, supervised %v: counts as a person's resume = %v", tc.name, supervised, supervised)
			}
			if tc.operation == "wait" {
				if h, err := control.LoadSelfHold(dir, control.WaitFileName); err != nil || h == nil || h.Caller != want {
					t.Fatalf("wait, supervised %v: hold %+v %v", supervised, h, err)
				}
			}
			t.Setenv(control.SupervisedLoopVar, "")
		}
	}
}
