//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
)

const replyWords = "Use the staging database for the migration test, not production."

func withReplyChain(t *testing.T, agent bool) {
	t.Helper()
	withReviewLevelChain(t, agent)
	old := replyChain
	replyChain = reviewLevelChain
	t.Cleanup(func() { replyChain = old })
}

func (f *fixture) reply(stdin string, args ...string) (int, string, string) {
	old := replyStdin
	replyStdin = strings.NewReader(stdin)
	defer func() { replyStdin = old }()
	return f.run(append([]string{"reply"}, args...)...)
}

func storedReplies(t *testing.T, dir string) []reply.Reply {
	t.Helper()
	r, err := reply.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r.Replies
}

func TestReplyRefusedForAgentsAndSupervisedSessions(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	for _, marker := range completionMarkers {
		for _, value := range []string{"thr_example", ""} {
			asPerson(t)
			withReplyChain(t, false)
			t.Setenv(marker, value)
			code, out, errs := f.reply(replyWords)
			if code != exitFailed || !strings.Contains(errs, "a reply is a person's") || !strings.Contains(errs, "nothing stored") || strings.Contains(out+errs, replyWords) {
				t.Fatalf("%s=%q: %d %s %s", marker, value, code, out, errs)
			}
		}
	}
	asPerson(t)
	withReplyChain(t, true)
	for _, args := range [][]string{nil, {"--list"}, {"--withdraw", "reply_00000000000000000000000000000000"}, {"--resume"}} {
		if code, _, errs := f.reply(replyWords, args...); code != exitFailed || !strings.Contains(errs, "a reply is a person's") {
			t.Fatalf("parent with a marker %v: %d %s", args, code, errs)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, reply.FileName)); !os.IsNotExist(err) {
		t.Fatalf("a refused reply was stored: %v", err)
	}
}

func TestReplyFromATerminalReachesTheBBThreadOnce(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
	code, out, errs := f.reply(replyWords + "\n")
	if code != exitOK || !strings.Contains(out, "queued for loop example-loop") || !strings.Contains(out, fmt.Sprintf("%d bytes", len(replyWords))) || strings.Contains(out, replyWords) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if !strings.Contains(out, "next check") {
		t.Fatalf("when: %s", out)
	}
	stored := storedReplies(t, dir)
	if len(stored) != 1 || stored[0].Text != replyWords || stored[0].Surface != reply.SurfaceTerminal || stored[0].Target != state.Primary {
		t.Fatalf("%+v", stored)
	}
	if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "replies:   1 waiting, 0 sent today") || strings.Contains(out, replyWords) {
		t.Fatalf("status: %s", out)
	}
	if code, out, _ := f.reply("", "--list"); code != exitOK || !strings.Contains(out, stored[0].ID) || !strings.Contains(out, "waiting") || strings.Contains(out, replyWords) {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, out, _ := f.reply("", "--list", "--show"); code != exitOK || !strings.Contains(out, "| "+replyWords) {
		t.Fatalf("list --show: %d %s", code, out)
	}

	tick := f.tick()
	if tick["reason"] != "a person's reply is waiting" {
		t.Fatalf("tick: %v", tick)
	}
	told := f.read("thr_primary.told")
	if strings.Count(told, replyWords) != 1 || !strings.Contains(told, "A person replied to this loop from a terminal with `looptender reply`") || !strings.Contains(told, "Continue the fictional loop.") {
		t.Fatalf("told: %q", told)
	}
	if strings.Index(told, replyWords) > strings.Index(told, "Continue the fictional loop.") {
		t.Fatalf("reply after the standing prompt: %q", told)
	}
	f.tick()
	if strings.Count(f.read("thr_primary.told"), replyWords) != 1 {
		t.Fatal("reply delivered twice")
	}
	if got := storedReplies(t, dir); got[0].Status != reply.Sent || got[0].Text != "" {
		t.Fatalf("after delivery: %+v", got)
	}

	_, out, _ = f.run("status", "--json")
	var st struct {
		Replies *replyStatus `json:"replies"`
	}
	if json.Unmarshal([]byte(out), &st) != nil || st.Replies == nil || st.Replies.Pending != 0 || st.Replies.SentToday != 1 || strings.Contains(out, replyWords) {
		t.Fatalf("status --json: %s", out)
	}
	_, out, _ = f.reply("", "--list", "--json")
	var list replyList
	if json.Unmarshal([]byte(out), &list) != nil || len(list.Replies) != 1 || list.Replies[0].Status != reply.Sent || list.Replies[0].Text != "" {
		t.Fatalf("list --json: %s", out)
	}
	for _, name := range []string{state.LogName, state.FileName, "incidents.jsonl"} {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); strings.Contains(string(b), "staging database") {
			t.Fatalf("reply text in %s", name)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() || e.Name() == reply.FileName {
			continue
		}
		if b, _ := os.ReadFile(filepath.Join(dir, e.Name())); strings.Contains(string(b), "staging database") {
			t.Fatalf("reply text in %s", e.Name())
		}
	}
	f.hooks.mu.Lock()
	events, _ := json.Marshal(f.hooks.events)
	f.hooks.mu.Unlock()
	if strings.Contains(string(events), "staging database") {
		t.Fatal("reply text in a report")
	}
}

func TestReplyRefusals(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
	for _, tc := range []struct {
		name, text, say string
	}{
		{"empty", "\n", "empty"},
		{"too long", strings.Repeat("a", reply.MaxBytes+1), "longer than"},
		{"too long with a newline at the limit", strings.Repeat("a", reply.MaxBytes+1) + "\n", "longer than"},
		{"escape sequence", "a\x1b[2Jb", "control character"},
		{"carriage return", "a\r\nb", "control character"},
	} {
		if code, out, errs := f.reply(tc.text); code != exitFailed || !strings.Contains(errs, tc.say) || !strings.Contains(errs, "nothing stored") || out != "" {
			t.Fatalf("%s: %d %s %s", tc.name, code, out, errs)
		}
	}
	if code, _, errs := f.reply(strings.Repeat("a", reply.MaxBytes) + "\n"); code != exitOK {
		t.Fatalf("at the limit: %s", errs)
	}
	for i := 1; i < reply.MaxPending; i++ {
		if code, _, errs := f.reply(fmt.Sprintf("answer %d", i)); code != exitOK {
			t.Fatal(errs)
		}
	}
	if code, _, errs := f.reply("one too many"); code != exitFailed || !strings.Contains(errs, "already has 4 replies waiting") {
		t.Fatalf("pending cap: %d %s", code, errs)
	}
	stored := storedReplies(t, dir)
	if len(stored) != reply.MaxPending {
		t.Fatalf("%d stored", len(stored))
	}
	if code, out, _ := f.reply("", "--withdraw", stored[0].ID); code != exitOK || !strings.Contains(out, "withdrawn") {
		t.Fatalf("withdraw: %d %s", code, out)
	}
	if code, _, errs := f.reply("", "--withdraw", stored[0].ID); code != exitFailed || !strings.Contains(errs, "no longer waiting") {
		t.Fatalf("withdraw twice: %d %s", code, errs)
	}
	if code, _, _ := f.reply("", "--withdraw", "not-an-id"); code != exitUsage {
		t.Fatalf("bad id: %d", code)
	}
	if code, _, _ := f.reply("x", "--list", "--resume"); code != exitUsage {
		t.Fatalf("two modes: %d", code)
	}
	if code, _, _ := f.reply("x", "--show"); code != exitUsage {
		t.Fatalf("--show without --list: %d", code)
	}
}

func TestReplyAndResume(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.reply(replyWords, "--resume"); code != exitFailed || !strings.Contains(errs, "not waiting on a person") {
		t.Fatalf("not held: %d %s", code, errs)
	}
	for _, set := range []func(*control.File){
		func(c *control.File) { c.AwaitingUser, c.Paused = true, true },
		func(c *control.File) { c.AwaitingUser, c.Stop = true, true },
	} {
		if _, err := control.Update(dir, set); err != nil {
			t.Fatal(err)
		}
		if code, _, errs := f.reply(replyWords, "--resume"); code != exitFailed || !strings.Contains(errs, "does not lift") {
			t.Fatalf("pause or stop: %d %s", code, errs)
		}
		if _, err := control.Update(dir, func(c *control.File) { c.Paused, c.Stop = false, false }); err != nil {
			t.Fatal(err)
		}
	}
	if len(storedReplies(t, dir)) != 0 {
		t.Fatal("a refused --resume stored its reply")
	}

	if code, out, errs := f.reply(replyWords); code != exitOK || !strings.Contains(out, "not sent until a person resumes the loop") {
		t.Fatalf("reply alone to a held loop: %d %s %s", code, out, errs)
	}
	if c, _ := control.Load(dir); !c.AwaitingUser {
		t.Fatal("replying alone resumed the loop")
	}
	f.tick()
	if strings.Contains(f.read("thr_primary.told"), replyWords) {
		t.Fatal("sent while held")
	}
	if code, out, errs := f.reply("Skip the second question.", "--resume"); code != exitOK || !strings.Contains(out, "await-user hold was resumed") {
		t.Fatalf("reply and resume: %d %s %s", code, out, errs)
	}
	if c, _ := control.Load(dir); c.AwaitingUser {
		t.Fatal("not resumed")
	}
	f.tick()
	told := f.read("thr_primary.told")
	if strings.Count(told, replyWords) != 1 || strings.Count(told, "Skip the second question.") != 1 || strings.Index(told, replyWords) > strings.Index(told, "Skip the second") {
		t.Fatalf("told: %q", told)
	}
}

func TestResumeGuardIsCheckedUnderTheControlLock(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Stop = true, true }); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	e := env{ctx: context.WithValue(context.Background(), resumeGuardKey{}, func(c control.File) error {
		if why := replyRefusal(cfg, replyLoopFacts{ctl: c}, true); why != "" {
			return errors.New(why)
		}
		return nil
	}), stdout: &out, stderr: &errb}
	if code := controlCmd(e, cfg, "resume", ""); code == exitOK || !strings.Contains(errb.String(), "does not lift a stop") {
		t.Fatalf("%d %s", code, errb.String())
	}
	if c, _ := control.Load(dir); !c.Stop || !c.AwaitingUser {
		t.Fatalf("a stop set before the resume was undone: %+v", c.Summary())
	}
}

func TestReplyResumeFailureSaysWhatHappenedToTheReply(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	queue := func(status string) string {
		r, err := reply.New(replyWords, reply.SurfaceTerminal, reply.Binding{Target: state.Primary}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reply.Update(dir, func(rf *reply.File) (bool, error) {
			rf.Replies = append(rf.Replies, r)
			if status != reply.Pending {
				*rf = reply.Mark(*rf, []string{r.ID}, status, time.Now())
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	for _, tc := range []struct {
		name   string
		held   bool
		status string
		says   string
		kept   bool
	}{
		{"still held", true, reply.Pending, "was not kept either", false},
		{"resumed anyway", false, reply.Pending, "stays queued", true},
		{"already taken", true, reply.Unknown, "already been taken for sending", true},
	} {
		os.Remove(filepath.Join(dir, reply.FileName))
		if _, err := control.Update(dir, func(c *control.File) { c.Enabled, c.AwaitingUser = true, tc.held }); err != nil {
			t.Fatal(err)
		}
		id := queue(tc.status)
		var out, errb bytes.Buffer
		if code := replyResumeFailed(env{ctx: context.Background(), stdout: &out, stderr: &errb}, cfg, id); code != exitFailed || !strings.Contains(errb.String(), tc.says) {
			t.Fatalf("%s: %d %s", tc.name, code, errb.String())
		}
		if kept := len(storedReplies(t, dir)) == 1; kept != tc.kept {
			t.Fatalf("%s: kept %v", tc.name, kept)
		}
	}
}

func TestArchivingDropsWaitingReplyText(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	if _, err := control.Update(dir, func(c *control.File) { c.AwaitingUser = true }); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.reply(replyWords); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	got := storedReplies(t, dir)
	if len(got) != 1 || got[0].Status != reply.NotSent || got[0].Text != "" {
		t.Fatalf("%+v", got)
	}
	b, _ := os.ReadFile(filepath.Join(dir, reply.FileName))
	if strings.Contains(string(b), "staging database") {
		t.Fatal("reply text kept after archiving")
	}
}

func TestAnArchiveLandingWhileAReplyIsStoredIsRefused(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	asPerson(t)
	withReplyChain(t, false)
	if _, err := control.Update(dir, func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	old := replyNow
	replyNow = func() time.Time {
		if _, _, err := control.ArchiveLoop(dir, "", time.Now(), nil); err != nil {
			t.Fatal(err)
		}
		return time.Now()
	}
	t.Cleanup(func() { replyNow = old })
	if code, _, errs := f.reply(replyWords); code != exitFailed || !strings.Contains(errs, "while the reply was being stored") {
		t.Fatalf("%d %s", code, errs)
	}
	if len(storedReplies(t, dir)) != 0 {
		t.Fatal("stored after an archive landed")
	}
}

func TestListingAnArchivedLoopRetriesTheTextRemoval(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	asPerson(t)
	withReplyChain(t, false)
	if _, err := control.Update(dir, func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(dir, "", time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	r, err := reply.New(replyWords, reply.SurfaceTerminal, reply.Binding{Target: state.Primary}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reply.Update(dir, func(rf *reply.File) (bool, error) {
		rf.Replies = append(rf.Replies, r)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.reply("", "--list", "--show"); code != exitOK || strings.Contains(out, "staging database") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	got := storedReplies(t, dir)
	if len(got) != 1 || got[0].Status != reply.NotSent || got[0].Text != "" {
		t.Fatalf("%+v", got)
	}
}

func TestALiveLoopWithALapsedOrUnreadableArchiveRecordKeepsItsReplies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record func(t *testing.T, dir string)
	}{
		{"lapsed record", func(t *testing.T, dir string) {
			if _, err := control.Update(dir, func(c *control.File) { c.Paused = true }); err != nil {
				t.Fatal(err)
			}
			if _, _, err := control.ArchiveLoop(dir, "", time.Now(), nil); err != nil {
				t.Fatal(err)
			}
			record, err := os.ReadFile(filepath.Join(dir, control.ArchiveFileName))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := control.UnarchiveLoop(dir, nil); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), record, 0o600); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := control.Update(dir, func(c *control.File) { c.Paused = false }); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable record", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, control.ArchiveFileName), "not json", 0o600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			dir := archiveFixtureDir(t, f)
			asPerson(t)
			withReplyChain(t, false)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			tc.record(t, dir)
			if c, _ := control.Load(dir); !c.Supervising() {
				t.Fatal("the loop is not live")
			}
			if code, _, errs := f.reply(replyWords); code != exitOK {
				t.Fatalf("a live loop's reply was refused: %d %s", code, errs)
			}
			if code, _, errs := f.reply("", "--list"); code != exitOK {
				t.Fatal(errs)
			}
			got := storedReplies(t, dir)
			if len(got) != 1 || got[0].Status != reply.Pending || got[0].Text != replyWords {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestReplyToAnArchivedLoopIsRefused(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.reply(replyWords); code != exitFailed || !strings.Contains(errs, "archived") {
		t.Fatalf("archived: %d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, reply.FileName)); !os.IsNotExist(err) {
		t.Fatal("stored")
	}
}
