package loopmsg

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

func loops(t *testing.T) (string, Loop, Loop, Loop) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "messages")
	a := LoopOf(filepath.Join(root, "state-a"), "example-app")
	b := LoopOf(filepath.Join(root, "state-b"), "example-api")
	c := LoopOf(filepath.Join(root, "state-c"), "example-docs")
	return dir, a, b, c
}

func allow(t *testing.T, dir string, from, to Loop) {
	t.Helper()
	if _, err := Allow(dir, from, to, "person", t0); err != nil {
		t.Fatal(err)
	}
}

func send(dir string, from, to Loop, body string, now time.Time) (Message, error) {
	return Send(dir, SendRequest{From: from, To: to, Kind: KindReport, Body: body}, now)
}

func TestSendNeedsAPairAndWritesNothingWithout(t *testing.T) {
	dir, a, b, _ := loops(t)
	if _, err := send(dir, a, b, "fictional report", t0); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("no pair: %v", err)
	}
	if _, err := os.Stat(boxPath(dir, b.Key)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused send wrote the box: %v", err)
	}
	allow(t, dir, a, b)
	if _, err := send(dir, b, a, "the reverse direction", t0); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a pair is directed: %v", err)
	}
	m, err := send(dir, a, b, "fictional report", t0)
	if err != nil || m.State != StateQueued || m.To.Key != b.Key {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := send(dir, a, a, "to itself", t0); !errors.Is(err, ErrSelf) {
		t.Fatalf("self: %v", err)
	}
}

func TestBodyBounds(t *testing.T) {
	for name, body := range map[string]string{
		"empty":          "",
		"only spaces":    "   \n ",
		"too long":       strings.Repeat("x", MaxBodyBytes+1),
		"control":        "a\x1bb",
		"invalid utf-8":  "a\xffb",
		"carriage, nul":  "a\x00",
		"bell character": "\a",
	} {
		if ValidBody(body) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	for _, body := range []string{"one line", "two\nlines\twith a tab", strings.Repeat("é", MaxBodyBytes/2)} {
		if err := ValidBody(body); err != nil {
			t.Errorf("%q refused: %v", body, err)
		}
	}
}

func TestCapsRefuseWithoutDropping(t *testing.T) {
	dir, a, b, c := loops(t)
	allow(t, dir, a, b)
	allow(t, dir, c, b)
	for i := range MaxPerDay {
		if _, err := send(dir, a, b, "report", t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	before, _ := os.ReadFile(boxPath(dir, b.Key))
	if _, err := send(dir, a, b, "one more today", t0.Add(time.Hour)); !errors.Is(err, ErrDailyCap) {
		t.Fatalf("daily cap: %v", err)
	}
	if after, _ := os.ReadFile(boxPath(dir, b.Key)); !bytes.Equal(before, after) {
		t.Fatal("a refused send changed the box")
	}
	if _, err := send(dir, a, b, "the next UTC day", t0.Add(24*time.Hour)); err != nil {
		t.Fatalf("next day: %v", err)
	}
	for i := 0; i < MaxQueued-MaxPerDay-1; i++ {
		if _, err := send(dir, c, b, "report", t0.Add(24*time.Hour)); err != nil {
			t.Fatalf("fill %d: %v", i, err)
		}
	}
	if _, err := send(dir, c, b, "over the queue", t0.Add(24*time.Hour)); !errors.Is(err, ErrFull) {
		t.Fatalf("queue cap: %v", err)
	}
	box, err := List(dir, b.Key)
	if err != nil || queued(box) != MaxQueued {
		t.Fatalf("queued %d, want %d: %v", queued(box), MaxQueued, err)
	}
	first := box.Messages[0]
	if err := MarkDelivered(dir, b.Key, []string{first.ID}, t0.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := send(dir, c, b, "room again", t0.Add(25*time.Hour)); err != nil {
		t.Fatalf("after one delivery: %v", err)
	}
}

func TestWithdrawnPairStopsDeliveryAndKeepsTheQueue(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	for range 2 {
		if _, err := send(dir, a, b, "report", t0); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := Deliverable(dir, b.Key, t0); err != nil || len(got) != 2 {
		t.Fatalf("before: %d %v", len(got), err)
	}
	if removed, err := Withdraw(dir, a.Key, b.Key); err != nil || !removed {
		t.Fatalf("withdraw: %v %v", removed, err)
	}
	if got, err := Deliverable(dir, b.Key, t0); err != nil || len(got) != 0 {
		t.Fatalf("after withdraw: %d %v", len(got), err)
	}
	if _, err := send(dir, a, b, "after withdraw", t0); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("send after withdraw: %v", err)
	}
	box, _ := List(dir, b.Key)
	if queued(box) != 2 {
		t.Fatalf("withdraw dropped messages: %d queued", queued(box))
	}
	allow(t, dir, a, b)
	if got, _ := Deliverable(dir, b.Key, t0); len(got) != 2 {
		t.Fatalf("allowed again: %d", len(got))
	}
}

func TestExpiryAndRead(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	old, _ := send(dir, a, b, "old report", t0)
	fresh, _ := send(dir, a, b, "fresh report", t0.Add(6*24*time.Hour))
	now := t0.Add(7 * 24 * time.Hour)
	got, err := Deliverable(dir, b.Key, now)
	if err != nil || len(got) != 1 || got[0].ID != fresh.ID {
		t.Fatalf("deliverable: %+v %v", got, err)
	}
	if _, err := Read(dir, b.Key, fresh.ID, "", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a queued message is not readable before delivery: %v", err)
	}
	if err := MarkDelivered(dir, b.Key, []string{fresh.ID}, now); err != nil {
		t.Fatal(err)
	}
	box, _ := List(dir, b.Key)
	for _, m := range box.Messages {
		if m.ID == old.ID && m.State != StateExpired {
			t.Fatalf("old message %s", m.State)
		}
	}
	read, err := Read(dir, b.Key, "", a.Name, now)
	if err != nil || len(read) != 1 || read[0].Body != "fresh report" || read[0].State != StateRead {
		t.Fatalf("read: %+v %v", read, err)
	}
	if _, err := Read(dir, b.Key, "", a.Name, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read twice by sender: %v", err)
	}
	if again, err := Read(dir, b.Key, fresh.ID, "", now); err != nil || len(again) != 1 {
		t.Fatalf("read again by ID: %v", err)
	}
}

func TestTwoWritersOnOneFile(t *testing.T) {
	dir, a, b, c := loops(t)
	allow(t, dir, a, b)
	allow(t, dir, c, b)
	var wg sync.WaitGroup
	errs := make(chan error, 2*MaxQueued)
	for _, from := range []Loop{a, c} {
		wg.Add(1)
		go func(from Loop) {
			defer wg.Done()
			for range MaxQueued / 2 {
				_, err := send(dir, from, b, "concurrent report", t0)
				errs <- err
			}
		}(from)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	box, err := List(dir, b.Key)
	if err != nil || len(box.Messages) != MaxQueued {
		t.Fatalf("%d messages, want %d: %v", len(box.Messages), MaxQueued, err)
	}
	seen := map[string]bool{}
	for _, m := range box.Messages {
		if seen[m.ID] {
			t.Fatalf("duplicate %s", m.ID)
		}
		seen[m.ID] = true
	}
}

func TestACorruptFileRefusesAndIsLeftAlone(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	if _, err := send(dir, a, b, "report", t0); err != nil {
		t.Fatal(err)
	}
	path := boxPath(dir, b.Key)
	corrupt := []byte(`{"schemaVersion":1,"recipient":"` + b.Key + `","messages":[{"id":"oops"}],"sent":[]}`)
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := send(dir, a, b, "report", t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("send: %v", err)
	}
	if _, err := Deliverable(dir, b.Key, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("deliverable: %v", err)
	}
	if err := MarkDelivered(dir, b.Key, []string{"msg_00000000000000000000000000000000"}, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mark: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, corrupt) {
		t.Fatal("a corrupt box was rewritten")
	}
	pairs := filepath.Join(dir, pairsFile)
	if err := os.WriteFile(pairs, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Allow(dir, b, a, "person", t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("allow over corrupt pairs: %v", err)
	}
	if got, _ := os.ReadFile(pairs); string(got) != "not json" {
		t.Fatal("corrupt pairs rewritten")
	}
}

func TestAnOpenDirectoryIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	dir, a, b, _ := loops(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Allow(dir, a, b, "person", t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("open directory: %v", err)
	}
}

func TestHistoryIsBoundedAndQueuedIsKept(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	day := t0
	for len(mustList(t, dir, b.Key).Messages) < MaxHistory+5 || queued(mustList(t, dir, b.Key)) == 0 {
		for range MaxPerDay {
			m, err := send(dir, a, b, "report", day)
			if err != nil {
				t.Fatal(err)
			}
			if err := MarkDelivered(dir, b.Key, []string{m.ID}, day); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := send(dir, a, b, "kept", day.Add(time.Minute)); err == nil {
			t.Fatal("over the daily cap")
		}
		day = day.Add(24 * time.Hour)
		if day.After(t0.Add(10 * 24 * time.Hour)) {
			if _, err := send(dir, a, b, "queued at the end", day); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	box := mustList(t, dir, b.Key)
	if len(box.Messages)-queued(box) > MaxHistory || queued(box) != 1 {
		t.Fatalf("%d messages, %d queued", len(box.Messages), queued(box))
	}
}

func mustList(t *testing.T, dir, key string) Box {
	t.Helper()
	b, err := List(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
