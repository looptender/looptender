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
	if err := MarkDelivered(dir, b.Key, []string{fresh.ID}, now); err != nil {
		t.Fatal(err)
	}
	for _, m := range mustList(t, dir, b.Key).Messages {
		if m.ID == old.ID {
			t.Fatal("an expired message was kept")
		}
	}
	read, err := Read(dir, b.Key, "", a.Name, now)
	if err != nil || len(read) != 1 || read[0].Body != "fresh report" {
		t.Fatalf("read: %+v %v", read, err)
	}
	if len(mustList(t, dir, b.Key).Messages) != 0 {
		t.Fatal("a read message was kept")
	}
	if _, err := Read(dir, b.Key, "", a.Name, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read twice: %v", err)
	}
}

func TestQueuedMessagesAreReadableAfterAnUncertainWake(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	m, _ := send(dir, a, b, "report", t0)
	if err := MarkDelivered(dir, b.Key, []string{m.ID}, t0); err != nil {
		t.Fatal(err)
	}
	if err := Requeue(dir, b.Key, []string{m.ID}, t0); err != nil {
		t.Fatal(err)
	}
	if got, _ := Deliverable(dir, b.Key, t0); len(got) != 1 {
		t.Fatal("a requeued message is not carried again")
	}
	if got, err := Read(dir, b.Key, m.ID, "", t0); err != nil || len(got) != 1 {
		t.Fatalf("read a queued message by ID: %v", err)
	}
	m2, _ := send(dir, a, b, "second", t0)
	if _, err := Withdraw(dir, a.Key, b.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir, b.Key, m2.ID, "", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a queued message from a withdrawn pair was readable: %v", err)
	}
}

func TestOneMalformedEntryDoesNotStopDelivery(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	if _, err := send(dir, a, b, "good report", t0); err != nil {
		t.Fatal(err)
	}
	path := boxPath(dir, b.Key)
	raw, _ := os.ReadFile(path)
	bad := strings.Replace(string(raw), `"messages": [`, `"messages": [`+"\n"+`    {"id": "msg_ffffffffffffffffffffffffffffffff", "body": "\u001b"},`, 1)
	if bad == string(raw) {
		t.Fatal("fixture did not change")
	}
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Deliverable(dir, b.Key, t0)
	if err != nil || len(got) != 1 || got[0].Body != "good report" {
		t.Fatalf("deliverable: %+v %v", got, err)
	}
	if box := mustList(t, dir, b.Key); box.Unreadable != 1 {
		t.Fatalf("unreadable %d", box.Unreadable)
	}
	if err := MarkDelivered(dir, b.Key, []string{got[0].ID}, t0); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "msg_ffffffffffffffffffffffffffffffff") {
		t.Fatal("the malformed entry was dropped")
	}
}

func checkSize(t *testing.T, path string) {
	t.Helper()
	if info, err := os.Stat(path); err != nil || info.Size() > MaxFileBytes {
		t.Fatalf("mailbox size %v over %d: %v", info.Size(), MaxFileBytes, err)
	}
}

func TestReviewersTwentyOneMessageScenarioDoesNotJam(t *testing.T) {
	dir, a, b, c := loops(t)
	allow(t, dir, a, c)
	allow(t, dir, b, c)
	var sent []Message
	for _, from := range []Loop{a, b} {
		size := MaxBodyBytes
		for size > 0 {
			m, err := send(dir, from, c, strings.Repeat("<", size), t0)
			if errors.Is(err, ErrDailyCap) || errors.Is(err, ErrFull) {
				break
			}
			if errors.Is(err, ErrTooLarge) {
				size /= 2
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			sent = append(sent, m)
		}
	}
	if len(sent) < 21 {
		t.Fatalf("only %d messages queued", len(sent))
	}
	path := boxPath(dir, c.Key)
	checkSize(t, path)
	var ids []string
	for _, m := range sent {
		ids = append(ids, m.ID)
	}
	if err := MarkDelivered(dir, c.Key, ids, t0.Add(time.Minute)); err != nil {
		t.Fatalf("mark delivered: %v", err)
	}
	checkSize(t, path)
	if got, err := Deliverable(dir, c.Key, t0.Add(time.Minute)); err != nil || len(got) != 0 {
		t.Fatalf("carried again after delivery: %d %v", len(got), err)
	}
	if got, err := Read(dir, c.Key, "", a.Name, t0.Add(2*time.Minute)); err != nil || len(got) == 0 {
		t.Fatalf("read: %v", err)
	}
	if _, err := send(dir, a, c, "x", t0.Add(24*time.Hour)); err != nil {
		t.Fatalf("a short send the next day: %v", err)
	}
	if _, err := Deliverable(dir, c.Key, t0.Add(8*24*time.Hour)); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if err := MarkDelivered(dir, c.Key, nil, t0.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	checkSize(t, path)
}

func TestAMailboxAtTheByteCapStillChangesState(t *testing.T) {
	dir, _, c, _ := loops(t)
	body := strings.Repeat("\u2028x", MaxBodyBytes/4)
	var senders []Loop
	for i := range 12 {
		l := LoopOf(filepath.Join(dir, "..", "sender", string(rune('a'+i))), "example-sender-"+string(rune('a'+i)))
		allow(t, dir, l, c)
		senders = append(senders, l)
	}
	path := boxPath(dir, c.Key)
	refusedForSize := false
	for round := 0; round < 20 && !refusedForSize; round++ {
		now := t0.Add(time.Duration(round) * time.Minute)
		for _, from := range senders {
			_, err := send(dir, from, c, body, now)
			if errors.Is(err, ErrTooLarge) {
				refusedForSize = true
				break
			}
			if errors.Is(err, ErrFull) {
				box := mustList(t, dir, c.Key)
				var ids []string
				for _, m := range box.Messages {
					if m.State == StateQueued {
						ids = append(ids, m.ID)
					}
				}
				if err := MarkDelivered(dir, c.Key, ids, now); err != nil {
					t.Fatalf("mark delivered while filling: %v", err)
				}
				continue
			}
			if err != nil && !errors.Is(err, ErrDailyCap) {
				t.Fatal(err)
			}
			checkSize(t, path)
		}
	}
	if !refusedForSize {
		t.Fatal("the byte cap was never reached")
	}
	box := mustList(t, dir, c.Key)
	var queuedIDs, all []string
	for _, m := range box.Messages {
		all = append(all, m.ID)
		if m.State == StateQueued {
			queuedIDs = append(queuedIDs, m.ID)
		}
	}
	now := t0.Add(3 * time.Hour)
	if err := MarkDelivered(dir, c.Key, queuedIDs, now); err != nil {
		t.Fatalf("mark delivered at the cap: %v", err)
	}
	checkSize(t, path)
	if err := Requeue(dir, c.Key, all, now); err != nil {
		t.Fatalf("requeue at the cap: %v", err)
	}
	checkSize(t, path)
	if err := MarkDelivered(dir, c.Key, all, now); err != nil {
		t.Fatalf("mark again at the cap: %v", err)
	}
	checkSize(t, path)
	if got, err := Read(dir, c.Key, "", senders[0].Name, now); err != nil || len(got) == 0 {
		t.Fatalf("read at the cap: %v", err)
	}
	if _, err := send(dir, senders[0], c, "short", now.Add(24*time.Hour)); err != nil {
		t.Fatalf("room after reading: %v", err)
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
	corrupt := []byte(`{"schemaVersion":1,"recipient":"` + b.Key + `","messages":[`)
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

func TestTheUnreadCapRefusesAndDropsNothing(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	var ids []string
	day := t0
	for len(ids) < MaxUnread {
		for range MaxPerDay {
			if len(ids) == MaxUnread {
				break
			}
			m, err := send(dir, a, b, "report", day)
			if err != nil {
				t.Fatal(err)
			}
			if err := MarkDelivered(dir, b.Key, []string{m.ID}, day); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, m.ID)
		}
		day = day.Add(24 * time.Hour)
	}
	if _, err := send(dir, a, b, "one too many", day); !errors.Is(err, ErrUnread) {
		t.Fatalf("over the unread cap: %v", err)
	}
	box := mustList(t, dir, b.Key)
	if Unread(box) != MaxUnread || queued(box) != 0 {
		t.Fatalf("%d unread, %d queued", Unread(box), queued(box))
	}
	got, err := Read(dir, b.Key, ids[0], "", day)
	if err != nil || len(got) != 1 {
		t.Fatalf("the oldest unread message was lost: %v", err)
	}
	if _, err := send(dir, a, b, "room again", day); err != nil {
		t.Fatalf("after a read: %v", err)
	}
}

func TestBodiesAreStoredWithoutHTMLEscaping(t *testing.T) {
	dir, a, b, _ := loops(t)
	allow(t, dir, a, b)
	if _, err := send(dir, a, b, "a <b> & c", t0); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(boxPath(dir, b.Key))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "a <b> & c") {
		t.Fatalf("body was escaped: %s", raw)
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
