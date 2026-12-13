//go:build unix

package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func awaitOnlyFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	return f, dir
}

func setControl(t *testing.T, dir string, set func(*control.File)) control.File {
	t.Helper()
	c, err := control.Update(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAwaitOnlyResumeIsRefusedToAgentsAndSupervisedSessions(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.Paused, c.Note = true, true, "publish the example release?" })
	for _, marker := range completionMarkers {
		for _, value := range []string{"thr_example_owner", ""} {
			asPerson(t)
			withReplyChain(t, false)
			t.Setenv(marker, value)
			code, out, errs := f.run("resume", "--await-user-only")
			if code != exitFailed || !strings.Contains(errs, "a person's step") || !strings.Contains(errs, "nothing changed") {
				t.Fatalf("%s=%q: %d %s %s", marker, value, code, out, errs)
			}
		}
	}
	asPerson(t)
	withReplyChain(t, true)
	if code, _, errs := f.run("resume", "--await-user-only"); code != exitFailed || !strings.Contains(errs, "a person's step") {
		t.Fatalf("parent with a marker: %d %s", code, errs)
	}
	after, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !after.AwaitingUser || !after.Paused || after.Note != before.Note || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("a refused request changed the control record: %+v", after)
	}
}

func TestAwaitOnlyResumeKeepsEveryOtherHold(t *testing.T) {
	cases := []struct {
		name   string
		set    func(*control.File)
		check  func(control.File) bool
		remain string
	}{
		{"pause", func(c *control.File) { c.Paused = true }, func(c control.File) bool { return c.Paused && !c.Stop }, "still held: paused"},
		{"stop", func(c *control.File) { c.Stop = true }, func(c control.File) bool { return c.Stop && !c.Paused }, "still held: stop requested"},
		{"completion", func(c *control.File) { c.Completed = true }, func(c control.File) bool { return c.Completed }, "still held: completed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := awaitOnlyFixture(t)
			setControl(t, dir, func(c *control.File) {
				c.AwaitingUser, c.Note = true, "the example hold note"
				tc.set(c)
			})
			asPerson(t)
			withReplyChain(t, false)
			if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "hold:      still set. An answer in the conversation does not lift it") || !strings.Contains(out, "also held: ") {
				t.Fatalf("status before: %s", out)
			}
			code, out, errs := f.run("resume", "--await-user-only")
			if code != exitOK || !strings.Contains(out, "a person cleared the await-user hold (the example hold note)") || !strings.Contains(out, tc.remain) {
				t.Fatalf("%d %s %s", code, out, errs)
			}
			c, err := control.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if c.AwaitingUser || !tc.check(c) || c.Note != "the example hold note" || !c.Enabled {
				t.Fatalf("control after: %+v", c)
			}
			if op := lastControlOperation(t, dir); op != "resume_await_user" {
				t.Fatalf("journal operation %q", op)
			}
			if r := lastControlChange(dir); r.ControlChange.Caller != "terminal" || !r.ControlBefore.AwaitingUser || r.ControlAfter.AwaitingUser {
				t.Fatalf("journal: %+v %+v %+v", r.ControlChange, r.ControlBefore, r.ControlAfter)
			}
			if _, out, _ := f.run("status"); strings.Contains(out, "hold:      still set") {
				t.Fatalf("status after: %s", out)
			}
		})
	}
}

func TestAwaitOnlyResumeAloneLetsTheLoopGoOnAndCannotBeReplayed(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.EpisodeHold, c.Note = true, true, "the example question" })
	asPerson(t)
	withReplyChain(t, false)
	code, out, errs := f.run("resume", "--await-user-only")
	if code != exitOK || !strings.Contains(out, "nothing else holds the loop") || !strings.Contains(out, "a new error episode starts") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	c, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Supervising() || c.Note != "" || c.EpisodeHold {
		t.Fatalf("control after: %+v", c)
	}
	if r := lastControlChange(dir); !r.ControlChange.NewEpisode {
		t.Fatalf("journal: %+v", r.ControlChange)
	}
	code, _, errs = f.run("resume", "--await-user-only")
	if code != exitFailed || !strings.Contains(errs, "not waiting on a person") || !strings.Contains(errs, "nothing changed") {
		t.Fatalf("replay: %d %s", code, errs)
	}
	if again, _ := control.Load(dir); !again.UpdatedAt.Equal(c.UpdatedAt) {
		t.Fatal("a replay changed the control record")
	}
}

func TestAwaitOnlyResumeRefusesArchivedLoopsAndBadFlags(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	asPerson(t)
	withReplyChain(t, false)
	for _, args := range [][]string{{"pause", "--await-user-only"}, {"resume", "--await-user-only", "--keep-stop"}, {"resume", "--await-user-only", "--note", "x"}} {
		if code, _, errs := f.run(args...); code != exitUsage {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	setControl(t, dir, func(c *control.File) { c.Paused = true })
	if code, _, errs := f.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	if code, _, errs := f.run("resume", "--await-user-only"); code != exitFailed || !strings.Contains(errs, "archived") {
		t.Fatalf("archived: %d %s", code, errs)
	}
	if c, _ := control.Load(dir); !c.AwaitingUser || !c.Paused {
		t.Fatalf("archived loop changed: %+v", c)
	}
}
