//go:build unix

package main

import (
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestAwaitUserWarnsWhenCallerIsNotVerifiedAsOwner(t *testing.T) {
	for _, tc := range []struct {
		name   string
		owned  bool
		caller string
		warn   bool
	}{
		{"empty caller", true, "", true},
		{"different thread", true, "thr_exampleother", true},
		{"own thread", true, "thr_exampleowner", false},
		{"unowned", false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOOPTENDER_WEBHOOK_URL", "")
			t.Setenv("LOOPTENDER_WEBHOOK_SECRET", "")
			f := newFixture(t)
			t.Setenv("BB_THREAD_ID", tc.caller)
			if _, err := control.Update(archiveFixtureDir(t, f), func(c *control.File) {
				c.Enabled = true
				if tc.owned {
					c.Ownership = &control.Ownership{ThreadID: "thr_exampleowner", Generation: 1}
				}
			}); err != nil {
				t.Fatal(err)
			}
			code, out, errs := f.run("await-user", "--note", "fictional question")
			if code != exitOK || out != "example-loop: awaiting user\nThis loop stays on hold after the question is answered. It continues when the hold is cleared.\n" || !ctlOf(t, f).AwaitingUser {
				t.Fatalf("await-user: %d %q %q", code, out, errs)
			}
			want := ""
			if tc.warn {
				want = "warning: await-user saved the question but could not verify the caller as the owning thread. --withdraw is unavailable. Only a person can resume this hold.\n"
			}
			if errs != want {
				t.Error("unexpected or private diagnostic")
			}
		})
	}
}
