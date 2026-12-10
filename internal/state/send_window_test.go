package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSendWindowRenewsTheAllowanceAndKeepsTheLifetimeCount(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC)
	tell := func(action, target string) error {
		limit := int64(3)
		if action == "stop" || action == "report:example" {
			limit = 0
		}
		_, err := Reserve(dir, limit, 0, SendIntent{At: at, Action: action, Target: target})
		return err
	}
	window := func() (Ledger, *SendWindow) {
		t.Helper()
		l, err := LoadLedger(dir)
		if err != nil {
			t.Fatal(err)
		}
		w, err := LoadSendWindow(dir)
		if err != nil || w == nil {
			t.Fatalf("%+v %v", w, err)
		}
		return l, w
	}
	if err := RebaseSendWindow(dir, SendWindowBase{Generation: 2, Target: "primary", LogSeq: 7}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct{ action, target string }{{"wake", "primary"}, {"stop", "primary"}, {"report:example", "primary"}, {"nudge", "fallback"}, {LaneRetryAction, "primary"}} {
		if err := tell(s.action, s.target); err != nil {
			t.Fatal(err)
		}
	}
	l, w := window()
	if w.Unmatched != 1 || *l.Used != 3 || w.Lifetime(*l.Used) != 3 || w.Number != 0 || w.Seq != l.Seq {
		t.Fatalf("%+v %+v", l, w)
	}
	if err := tell("wake", "primary"); !errors.Is(err, ErrSendLimit) {
		t.Fatalf("an unattended loop was not held at the cap: %v", err)
	}
	if err := RenewSendWindow(dir, "person_message", at, SendWindowBase{Generation: 2, Target: "primary", LogSeq: 10}); err != nil {
		t.Fatal(err)
	}
	l, w = window()
	if *l.Used != 0 || w.Lifetime(*l.Used) != 3 || w.Number != 1 || w.Cause != "person_message" || !w.OpenedAt.Equal(at) || w.Unmatched != 0 || w.BaseSeq != 10 || w.Seq != l.Seq {
		t.Fatalf("%+v %+v", l, w)
	}
	if err := tell("wake", "primary"); err != nil {
		t.Fatal(err)
	}
	if err := RenewSendWindow(dir, "transfer", at.Add(time.Hour), SendWindowBase{Generation: 3, Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	if err := RebaseSendWindow(dir, SendWindowBase{Generation: 3, Target: "fallback", LogSeq: 1}); err != nil {
		t.Fatal(err)
	}
	l, w = window()
	if *l.Used != 0 || w.Lifetime(*l.Used) != 4 || w.Number != 2 || w.Cause != "transfer" || w.Target != "fallback" || w.BaseSeq != 1 {
		t.Fatalf("a rebase lost the window or a renewal lost the count: %+v %+v", l, w)
	}
}

func TestASendTheWindowDidNotSeeLeavesItOutOfStep(t *testing.T) {
	dir := t.TempDir()
	if err := RebaseSendWindow(dir, SendWindowBase{Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, SendWindowName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake", Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, SendWindowName), before, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake", Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	l, _ := LoadLedger(dir)
	w, err := LoadSendWindow(dir)
	if err != nil || w.Unmatched != 0 || w.Seq == l.Seq {
		t.Fatalf("a window that missed a send kept counting as if in step: %+v %+v %v", w, l, err)
	}
}

func TestNoWindowRecordChangesNothingAboutSends(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, SendsName), []byte(`{"version":1,"used":5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake", Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	w, err := LoadSendWindow(dir)
	if err != nil || w != nil || w.Lifetime(6) != 6 {
		t.Fatalf("a send opened a window: %+v %v", w, err)
	}
}

func TestSendWindowRejectsAnImpossibleWindowAndLeavesIt(t *testing.T) {
	for _, data := range []string{
		`{}`,
		`{"version":2,"number":0,"target":"primary","seq":0}`,
		`{"version":1,"number":-1,"target":"primary","seq":0}`,
		`{"version":1,"number":1,"target":"primary","seq":0}`,
		`{"version":1,"number":0,"cause":"resume","target":"primary","seq":0}`,
		`{"version":1,"number":1,"cause":"resume","earlier":-2,"target":"primary","seq":0}`,
		`{"version":1,"number":0,"target":"primary","unmatched":-1,"seq":0}`,
		`{"version":1,"number":0,"target":"primary","baseSeq":-1,"seq":0}`,
		`{"version":1,"number":0,"target":"primary","baseSeq":10,"own":[10],"seq":0}`,
		`not json`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, SendWindowName)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSendWindow(dir); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("accepted %s", data)
		}
		if err := RenewSendWindow(dir, "resume", time.Now(), SendWindowBase{}); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("renewed %s: %v", data, err)
		}
		if err := RebaseSendWindow(dir, SendWindowBase{}); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("rebased %s: %v", data, err)
		}
		if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake"}); err != nil {
			t.Fatalf("an unreadable window stopped a send: %v", err)
		}
		if after, _ := os.ReadFile(path); string(after) != data {
			t.Fatalf("rewrote %s", data)
		}
		if used, _ := LoadSends(dir); used != 1 {
			t.Fatalf("used %d", used)
		}
	}
}

func TestOwnSendsAreMatchedBySequenceOrStayUnmatched(t *testing.T) {
	dir := t.TempDir()
	if err := RebaseSendWindow(dir, SendWindowBase{Target: "primary", LogSeq: 100}); err != nil {
		t.Fatal(err)
	}
	wake := func() {
		t.Helper()
		if _, err := Reserve(dir, 500, 0, SendIntent{Action: "wake", Target: "primary"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		name      string
		seq       int64
		delivered bool
	}{{"delivered with a sequence", 104, true}, {"queued, no sequence", 0, true}, {"refused before BB recorded it", 0, false}, {"a sequence from before the window", 90, true}} {
		wake()
		if err := SettleOwnSend(dir, "primary", step.seq, step.delivered); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	if err := SettleOwnSend(dir, "fallback", 105, true); err != nil {
		t.Fatal(err)
	}
	w, err := LoadSendWindow(dir)
	if err != nil || len(w.Own) != 1 || w.Own[0] != 104 || w.Unmatched != 2 {
		t.Fatalf("%+v %v", w, err)
	}
	for i := range int64(maxOwnSends + 2) {
		wake()
		if err := SettleOwnSend(dir, "primary", 200+i, true); err != nil {
			t.Fatal(err)
		}
	}
	w, err = LoadSendWindow(dir)
	if err != nil || len(w.Own) != maxOwnSends || w.Unmatched != 5 {
		t.Fatalf("a full list dropped an own send instead of keeping it counted: own %d, unmatched %d, %v", len(w.Own), w.Unmatched, err)
	}
}
