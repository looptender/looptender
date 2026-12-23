//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

func awaitOnlyFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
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

func loadControl(t *testing.T, dir string) control.File {
	t.Helper()
	c, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fixture) awaitOnly(since string) (int, string, string) {
	return f.run("resume", "--await-user-only", "--since", since)
}

func sinceOf(t *testing.T, dir string) string {
	t.Helper()
	s := control.HoldSince(loadControl(t, dir))
	if s == "" {
		t.Fatal("no await-user hold to name")
	}
	return s
}

func unchanged(t *testing.T, dir string, before control.File) {
	t.Helper()
	if after := loadControl(t, dir); controlDigest(after) != controlDigest(before) {
		t.Fatalf("a refused request changed the control record:\n%+v\n%+v", before, after)
	}
}

func directAwaitOnly(t *testing.T, f *fixture, since string) (int, string) {
	t.Helper()
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return awaitOnlyResume(env{ctx: context.Background(), stdout: &out, stderr: &out}, cfg, "", since), out.String()
}

func TestAwaitOnlyResumeIsRefusedToAgentsAndSupervisedSessions(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.Paused, c.Note = true, true, "publish the example release?" })
	since := sinceOf(t, dir)
	for _, marker := range completionMarkers {
		for _, value := range []string{"thr_example_owner", ""} {
			asPerson(t)
			withReplyChain(t, false)
			t.Setenv(marker, value)
			code, out, errs := f.awaitOnly(since)
			if code != exitFailed || !strings.Contains(errs, "a person's step") || !strings.Contains(errs, "nothing changed") {
				t.Fatalf("%s=%q: %d %s %s", marker, value, code, out, errs)
			}
		}
	}
	asPerson(t)
	withReplyChain(t, true)
	if code, _, errs := f.awaitOnly(since); code != exitFailed || !strings.Contains(errs, "a person's step") {
		t.Fatalf("parent with a marker: %d %s", code, errs)
	}
	unchanged(t, dir, before)
}

func TestAwaitOnlyResumeRefusesTheLoopsOwnSupervisedSession(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	t.Setenv(control.SupervisedLoopVar, dir)
	code, out := directAwaitOnly(t, f, sinceOf(t, dir))
	if code != exitFailed || !strings.Contains(out, "nothing changed") {
		t.Fatalf("%d %s", code, out)
	}
	unchanged(t, dir, before)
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
			since := sinceOf(t, dir)
			want := "hold:      still set; an answer in the conversation does not lift it, and the loop continues when the hold is cleared. Clear only this hold: looptender resume --await-user-only --since " + since + " -c "
			if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, want) {
				t.Fatalf("status before: %s", out)
			}
			code, out, errs := f.awaitOnly(since)
			if code != exitOK || !strings.Contains(out, "a person cleared the await-user hold (the example hold note)") || !strings.Contains(out, tc.remain) {
				t.Fatalf("%d %s %s", code, out, errs)
			}
			c := loadControl(t, dir)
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

func TestAwaitOnlyResumeClearsOnlyTheHoldItNames(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "question A" })
	sinceA := sinceOf(t, dir)
	if code, out, errs := f.awaitOnly(sinceA); code != exitOK || !strings.Contains(out, "(question A)") {
		t.Fatalf("hold A: %d %s %s", code, out, errs)
	}
	holdB := setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "question B the person never saw" })
	sinceB := sinceOf(t, dir)
	if sinceA == sinceB {
		t.Fatal("two holds share one time")
	}
	code, out, errs := f.awaitOnly(sinceA)
	if code != exitFailed || !strings.Contains(errs, "is not the one set now") || !strings.Contains(errs, "nothing changed") ||
		!strings.Contains(errs, "The hold set now is from "+sinceB+" (question B the person never saw)") ||
		!strings.Contains(errs, "--await-user-only --since "+sinceB+" -c ") || strings.Contains(out, "cleared") {
		t.Fatalf("rerun with A's time: %d %s %s", code, out, errs)
	}
	unchanged(t, dir, holdB)
	if code, _, errs := f.run("resume", "--await-user-only"); code != exitFailed || !strings.Contains(errs, "The hold set now is from "+sinceB) {
		t.Fatalf("no --since: %d %s", code, errs)
	}
	unchanged(t, dir, holdB)
	if code, out, errs := f.awaitOnly(sinceB); code != exitOK || !strings.Contains(out, "(question B the person never saw)") {
		t.Fatalf("hold B: %d %s %s", code, out, errs)
	}
	code, _, errs = f.awaitOnly(sinceB)
	if code != exitFailed || !strings.Contains(errs, "not waiting on a person") || !strings.Contains(errs, "nothing changed") {
		t.Fatalf("replay: %d %s", code, errs)
	}
}

func TestAwaitOnlyResumeStartsANewEpisodeAndEndsTheQuestion(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	earlier := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	if err := state.Save(dir, state.File{Reprompts: 3, LastRepromptAt: earlier, Nudges: 3, LastSendAttemptAt: earlier}); err != nil {
		t.Fatal(err)
	}
	const question = "q_0123456789abcdef0123456789abcdef"
	setControl(t, dir, func(c *control.File) {
		c.AwaitingUser, c.EpisodeHold, c.Note = true, true, "the example question"
		c.Question = &control.Question{Version: 1, ID: question, Kind: "refusal", RaisedAt: earlier}
	})
	code, out, errs := f.awaitOnly(sinceOf(t, dir))
	if code != exitOK || !strings.Contains(out, "nothing else holds the loop") || !strings.Contains(out, "a new error episode starts") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	c := loadControl(t, dir)
	if !c.Supervising() || c.Note != "" || c.EpisodeHold || c.Question != nil {
		t.Fatalf("control after: %+v", c)
	}
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Reprompts != 0 || !st.LastRepromptAt.IsZero() || st.Nudges != 0 || st.ResumeEpisodes != 1 {
		t.Fatalf("the spent episode was kept: %+v", st)
	}
	if r := lastControlChange(dir); r.ControlChange.Operation != "question_withdrawn" || r.ControlChange.QuestionID != question {
		t.Fatalf("the question's end was not recorded: %+v", r.ControlChange)
	}
	j, err := incident.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	newEpisode := false
	for _, r := range j.Records {
		if r.ControlChange != nil && r.ControlChange.Operation == "resume_await_user" {
			newEpisode = r.ControlChange.NewEpisode
		}
	}
	if !newEpisode {
		t.Fatal("the journal does not say a new episode started")
	}
}

func TestAwaitOnlyResumeRefusals(t *testing.T) {
	cases := []struct {
		name string
		set  func(*control.File)
		want string
	}{
		{"superseded", func(c *control.File) { c.SupersededBy = "example-next" }, "superseded"},
		{"pending transfer", func(c *control.File) {
			c.PendingTransfer = &control.PendingBBTransfer{Version: 1, ID: "transfer_example", From: "thr_primary", To: "thr_alt"}
		}, "transfer"},
		{"invalid ownership", func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "not-a-thread", Generation: 1} }, "invalid loop ownership metadata"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := awaitOnlyFixture(t)
			before := setControl(t, dir, func(c *control.File) {
				c.AwaitingUser = true
				tc.set(c)
			})
			code, out := directAwaitOnly(t, f, control.HoldSince(before))
			if code == exitOK || !strings.Contains(out, tc.want) {
				t.Fatalf("%d %s", code, out)
			}
			unchanged(t, dir, before)
		})
	}
}

func TestAwaitOnlyResumeRefusesAConsistentPendingTransfer(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, strings.Replace(string(b), "  fallbacks: fallbacks.yaml\n", "", 1), 0o600)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	pending := &control.PendingBBTransfer{Version: 1, ID: "move_0123456789abcdef0123456789abcdef", From: "thr_primary", To: "thr_alt",
		Before: cfg.SourceDigest(), After: strings.Repeat("a", 64)}
	if !pending.Valid() {
		t.Fatal("the fixture's pending transfer is not valid")
	}
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser, c.PendingTransfer = true, pending })
	if err := checkTransferSources(cfg, false); !errors.Is(err, control.ErrTransferPending) {
		t.Fatalf("the earlier check should name the pending transfer: %v", err)
	}
	code, out := directAwaitOnly(t, f, control.HoldSince(before))
	if code == exitOK || !strings.Contains(out, "transfer is pending") {
		t.Fatalf("%d %s", code, out)
	}
	unchanged(t, dir, before)
}

func TestAwaitOnlyResumeRefusesATransferThatBeganAfterTheEarlierCheck(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	held := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	pending := &control.PendingBBTransfer{Version: 1, ID: "move_0123456789abcdef0123456789abcdef", From: "thr_primary", To: "thr_alt",
		Before: strings.Repeat("b", 64), After: strings.Repeat("a", 64)}
	var during control.File
	old := awaitOnlyChecked
	awaitOnlyChecked = func(string) {
		var err error
		if during, err = control.Update(dir, func(c *control.File) { c.PendingTransfer = pending }); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { awaitOnlyChecked = old })
	code, out := directAwaitOnly(t, f, control.HoldSince(held))
	if code == exitOK || !strings.Contains(out, "transfer is pending") {
		t.Fatalf("%d %s", code, out)
	}
	unchanged(t, dir, during)
}

func TestAwaitOnlyResumeWaitsForTheCheckLock(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	l, err := lock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs := f.awaitOnly(sinceOf(t, dir))
	l.Release()
	if code != exitSkipped {
		t.Fatalf("%d %s", code, errs)
	}
	unchanged(t, dir, before)
}

func TestAwaitOnlyResumeRefusesAChangedConfiguration(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(b)+"  limits: {max_sends: 500}\n", 0o600)
	var out bytes.Buffer
	code := awaitOnlyResume(env{ctx: context.Background(), stdout: &out, stderr: &out}, cfg, "", sinceOf(t, dir))
	if code != exitFailed || !strings.Contains(out.String(), "configuration changed or is unreadable") {
		t.Fatalf("%d %s", code, out.String())
	}
	unchanged(t, dir, before)
}

func TestAwaitOnlyResumeRefusesAPassedDeadline(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(b)+"  limits: {deadline: '"+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+"'}\n", 0o600)
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	code, _, errs := f.awaitOnly(sinceOf(t, dir))
	if code != exitFailed || !strings.Contains(errs, "deadline") || !strings.Contains(errs, "nothing changed") {
		t.Fatalf("%d %s", code, errs)
	}
	unchanged(t, dir, before)
}

func TestAwaitOnlyResumeRefusesArchivedLoopsAndBadFlags(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	for _, args := range [][]string{{"pause", "--await-user-only"}, {"resume", "--await-user-only", "--keep-stop"}, {"resume", "--await-user-only", "--note", "x"}, {"resume", "--since", "2026-12-14T09:00:00Z"}} {
		if code, _, errs := f.run(args...); code != exitUsage {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	setControl(t, dir, func(c *control.File) { c.Paused = true })
	if code, _, errs := f.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	before := setControl(t, dir, func(c *control.File) { c.AwaitingUser = true })
	if code, _, errs := f.awaitOnly(sinceOf(t, dir)); code != exitFailed || !strings.Contains(errs, "archived") {
		t.Fatalf("archived: %d %s", code, errs)
	}
	unchanged(t, dir, before)
}

func TestAwaitHoldLineIsShownOnlyForAPersonsHold(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	held := control.File{Enabled: true, AwaitingUser: true, UpdatedAt: at}
	want := "hold:      still set, for 3 h; an answer in the conversation does not lift it, and the loop continues when the hold is cleared. Clear only this hold: looptender resume --await-user-only --since 2026-12-14T09:00:00Z -c '/example/loop dir/looptender.yaml'"
	if got := awaitHoldLine(held, false, false, "/example/loop dir/looptender.yaml", "for 3 h"); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	superseded := held
	superseded.SupersededBy = "example-next"
	for name, c := range map[string]struct {
		f                 control.File
		waiting, archived bool
	}{
		"nothing held": {f: control.File{Enabled: true, UpdatedAt: at}},
		"a wait":       {f: held, waiting: true},
		"archived":     {f: held, archived: true},
		"superseded":   {f: superseded},
		"no time":      {f: control.File{Enabled: true, AwaitingUser: true}},
	} {
		if got := awaitHoldLine(c.f, c.waiting, c.archived, "/example/looptender.yaml", "for 3 h"); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestAwaitHeldForReadsTheRecordedHoldTime(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	now := at.Add(3 * time.Hour)
	ctl := control.File{Enabled: true, AwaitingUser: true, UpdatedAt: now.Add(-time.Hour)}
	unrecorded, recorded := t.TempDir(), t.TempDir()
	on := incident.Controls{Enabled: true}
	waiting := incident.Controls{Enabled: true, AwaitingUser: true}
	paused := incident.Controls{Enabled: true, AwaitingUser: true, Paused: true}
	for _, c := range []struct {
		op            string
		at            time.Time
		before, after incident.Controls
	}{{"await-user", at, on, waiting}, {"pause", now.Add(-time.Hour), waiting, paused}} {
		before, after := c.before, c.after
		if err := incident.Append(recorded, incident.Record{Kind: "control", CheckStartedAt: c.at, ControlBefore: &before, ControlAfter: &after,
			ControlChange: &incident.ControlChange{Operation: c.op, Caller: "terminal", SaveObservedAt: c.at}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, dir, want string
		ctl             control.File
		now             time.Time
	}{
		{"recorded before a later pause", recorded, "for 3 h", ctl, now},
		{"no history: the control record's last change", unrecorded, "for at least 1 h", ctl, now},
		{"under a minute", unrecorded, "", ctl, ctl.UpdatedAt.Add(30 * time.Second)},
		{"a clock behind the record", unrecorded, "", ctl, at},
		{"no time", unrecorded, "", control.File{AwaitingUser: true}, now},
	} {
		if got := awaitHeldFor(c.dir, c.ctl, c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
