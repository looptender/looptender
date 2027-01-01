//go:build unix

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/reply"
)

func TestReplyRefusedWhenTheRecordIsFull(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
	old := time.Now().Add(-reply.KeepFor - time.Hour)
	full := reply.File{Version: reply.Version}
	for range 4 * reply.MaxPerDay * 31 {
		r, err := reply.New("words", reply.SurfaceTerminal, reply.Binding{Target: "thread-example"}, old)
		if err != nil {
			t.Fatal(err)
		}
		r.Text, r.Status, r.SettledAt = "", reply.Withdrawn, old
		full.Replies = append(full.Replies, r)
	}
	if _, err := reply.Update(dir, func(stored *reply.File) (bool, error) { *stored = full; return true, nil }); err != nil {
		t.Fatal(err)
	}
	code, _, errs := f.reply(replyWords)
	if code != exitFailed || !strings.Contains(errs, reply.ErrRecordFull.Error()) || !strings.Contains(errs, "nothing stored") {
		t.Fatalf("%d %s", code, errs)
	}
	if got := storedReplies(t, dir); len(got) != len(full.Replies) {
		t.Fatalf("%d replies stored, want %d", len(got), len(full.Replies))
	}
}
