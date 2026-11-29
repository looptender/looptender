package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func bridgeTest(t *testing.T) (*IngestionBridge, *ingestionMemory, ingestionFile) {
	t.Helper()
	s, memory := ingestionTestStore(t)
	f := ingestionRead(t, s)
	b, err := NewIngestionBridge(memory, s.session)
	if err != nil {
		t.Fatal(err)
	}
	return b, memory, f
}
func bridgeBegin(t *testing.T, b *IngestionBridge, f ingestionFile, check IngestionCheck) *IngestionBegin {
	t.Helper()
	op, err := b.PrepareBegin(IngestionBeginSpec{f.StoreID, f.Epochs[0].ID, ingestionTestID(200), ingestionTestID(201), f.Revision, f.WallHighWater.Add(time.Millisecond)}, check)
	if err != nil {
		t.Fatal(err)
	}
	return op
}
func bridgeSample(t *testing.T, ticket *IngestionTicket) (IngestionSample, IngestionOperationSpec) {
	t.Helper()
	at := ticket.createdAt
	details := &QuotaDetails{Buckets: []QuotaBucket{{Key: "codex", Windows: []QuotaMeter{{Name: "primary", UsedPercent: math.Copysign(0, -1)}}}}}
	attempt := QuotaAttempt{At: at.Add(3 * time.Millisecond), Details: details}
	sample := IngestionSample{ReceiptID: ingestionTestID(302), Reader: ticket.binding.Reader,
		StartedAt: at.Add(time.Millisecond), CompletedAt: at.Add(2 * time.Millisecond), Elapsed: time.Millisecond,
		Parsed: ingestionJSON(details), OriginalAttempt: ingestionJSON(attempt), ConfirmedAt: at.Add(4 * time.Millisecond)}
	return sample, IngestionOperationSpec{ingestionTestID(301), at.Add(5 * time.Millisecond)}
}
func TestIngestionBridgeCheckedFailureHasNoAcknowledgedState(t *testing.T) {
	for _, kind := range []string{"begin", "commit"} {
		t.Run(kind, func(t *testing.T) {
			b, mem, f := bridgeTest(t)
			begin := bridgeBegin(t, b, f, func(got IngestionBinding) error {
				if got.ExpectedRevision != f.Revision || got.SelectionID != f.Epochs[0].SelectionID {
					t.Fatal("candidate revision or binding leaked", got)
				}
				return nil
			})
			var commit *IngestionCommit
			calls := 0
			check := func(got IngestionBinding) error { calls++; return errors.New("fixture refused") }
			if kind == "begin" {
				begin.check = check
			} else {
				_, tk, err := b.ApplyBegin(begin)
				if err != nil {
					t.Fatal(err)
				}
				sample, spec := bridgeSample(t, tk)
				commit, err = b.PrepareCommit(tk, sample, spec, check)
				if err != nil {
					t.Fatal(err)
				}
			}
			before := append([]byte(nil), mem.data...)
			replaces, confirms, begun := mem.replaces, mem.confirms, len(b.store.begun)
			var got IngestionResult
			var err error
			if kind == "begin" {
				var tk *IngestionTicket
				got, tk, err = b.ApplyBegin(begin)
				if tk != nil {
					t.Fatal("ticket escaped checker refusal")
				}
			} else {
				got, err = b.ApplyCommit(commit)
			}
			if err == nil || got != (IngestionResult{}) || calls != 1 || !bytes.Equal(before, mem.data) || mem.replaces != replaces || mem.confirms != confirms || len(b.store.begun) != begun {
				t.Fatal("checker mutated/acknowledged state", got, err, calls)
			}
		})
	}
}
func TestIngestionBridgeBeginRecoveryKeepsOriginalOperation(t *testing.T) {
	for _, fault := range []string{"beforeReplace", "afterReplace", "directorySync", "ack"} {
		t.Run(fault, func(t *testing.T) {
			b, mem, f := bridgeTest(t)
			calls := 0
			begin := bridgeBegin(t, b, f, func(IngestionBinding) error { calls++; return nil })
			mem.fault = fault
			ack, tk, err := b.ApplyBegin(begin)
			if !errors.Is(err, ErrIngestionMutationUnknown) || tk != nil || ack != (IngestionResult{}) {
				t.Fatal("uncertain Begin acknowledged", ack, err)
			}
			mem.fault = ""
			recovered, first, err := b.ApplyBegin(begin)
			if err != nil || first == nil || recovered.AppliedRevision != 2 || first.binding.ExpectedRevision != 1 {
				t.Fatal("original Begin not recovered", recovered, err)
			}
			_, second, err := b.ApplyBegin(begin)
			if err != nil || second == nil || first == second || first.begin != second.begin {
				t.Fatal("handle/provenance distinction lost")
			}
			want := 1
			if fault == "beforeReplace" {
				want = 2
			}
			if calls != want {
				t.Fatal("historical retry reverified", calls)
			}
			cloned := *begin
			cloned.op = b.store.prepare(bridgeInputForTest(begin.op), nil)
			_, copiedTicket, err := b.ApplyBegin(&cloned)
			if err != nil || copiedTicket != nil {
				t.Fatal("cloned operation reconstructed ticket", err)
			}
			other, _ := NewIngestionBridge(mem, b.store.session)
			foreign := bridgeBegin(t, other, f, func(IngestionBinding) error { t.Fatal("historical check ran"); return nil })
			_, copiedTicket, err = other.ApplyBegin(foreign)
			if err != nil || copiedTicket != nil {
				t.Fatal("restart recreated ticket", err)
			}
		})
	}
}
func bridgeInputForTest(op *ingestionOperation) ingestionInput {
	var in ingestionInput
	_ = json.Unmarshal(op.input, &in)
	return in
}
func TestIngestionBridgeImmutableSampleAndHistoricalRetry(t *testing.T) {
	b, mem, f := bridgeTest(t)
	begin := bridgeBegin(t, b, f, func(IngestionBinding) error { return nil })
	_, tk, err := b.ApplyBegin(begin)
	if err != nil {
		t.Fatal(err)
	}
	sample, spec := bridgeSample(t, tk)
	original := append([]byte(nil), sample.Parsed...)
	calls := 0
	commit, err := b.PrepareCommit(tk, sample, spec, func(got IngestionBinding) error {
		calls++
		if got.ExpectedRevision != 2 {
			t.Fatal("incremented candidate revision used", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sample.Parsed[0] = '!'
	sample.OriginalAttempt[0] = '!'
	ack, err := b.ApplyCommit(commit)
	if err != nil || ack.Historical || ack.AppliedRevision != 3 {
		t.Fatal(ack, err)
	}
	stored, _ := b.store.load()
	if !bytes.Equal(original, stored.Receipts[0].Parsed) || !bytes.Contains(original, []byte(`-0`)) || stored.Receipts[0].ProviderObservedAt != nil {
		t.Fatal("receipt bytes/provenance changed")
	}
	// A historical retry must not call a now-refusing verifier or replace data.
	commit.check = func(IngestionBinding) error { t.Fatal("historical verification ran"); return errors.New("changed") }
	n := mem.replaces
	history, err := b.ApplyCommit(commit)
	if err != nil || !history.Historical || history.AppliedRevision != 3 || mem.replaces != n || calls != 1 {
		t.Fatal("historical commit reapplied", history, err)
	}
	retire := b.store.prepare(ingestionInput{Kind: "retireEpoch", StoreID: f.StoreID, Epoch: f.Epochs[0].ID, ExpectedRevision: 3, OperationID: ingestionTestID(400), At: spec.At}, nil)
	if _, err = b.store.apply(retire); err != nil {
		t.Fatal(err)
	}
	history, err = b.StatusCommit(commit)
	if err != nil || !history.Historical || history.CurrentRevision != 4 || history.CurrentEpoch {
		t.Fatal("historical status became current", history, err)
	}
}
func TestIngestionBridgeStrictCASAndExplicitFail(t *testing.T) {
	b, _, f := bridgeTest(t)
	_, tk, err := b.ApplyBegin(bridgeBegin(t, b, f, func(IngestionBinding) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	sample, spec := bridgeSample(t, tk)
	checks := 0
	commit, err := b.PrepareCommit(tk, sample, spec, func(IngestionBinding) error { checks++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	// A compact write still advances the FULL store, even without receipt changes.
	other := b.store.prepare(ingestionInput{Kind: "compact", StoreID: f.StoreID, ExpectedRevision: 2, OperationID: ingestionTestID(401), At: tk.createdAt}, nil)
	if _, err = b.store.apply(other); err != nil {
		t.Fatal(err)
	}
	if _, err = b.ApplyCommit(commit); err == nil || checks != 0 {
		t.Fatal("CAS rebased or checked before CAS", err, checks)
	}
	fail, err := b.PrepareFail(tk, IngestionFailSpec{ingestionTestID(402), "storeConflict", 3, spec.At})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.ApplyFail(fail); err != nil {
		t.Fatal(err)
	}
	stored, _ := b.store.load()
	if len(stored.Receipts) != 0 || stored.Requests[0].Reason != "storeConflict" {
		t.Fatal("failure inserted receipt or lost pending history")
	}
}
func TestIngestionBridgeCheckerInsideBackendLock(t *testing.T) {
	b, mem, f := bridgeTest(t)
	entered, release, writer := make(chan struct{}), make(chan struct{}), make(chan struct{})
	begin := bridgeBegin(t, b, f, func(IngestionBinding) error { close(entered); <-release; return nil })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, _, err := b.ApplyBegin(begin); err != nil {
			t.Error(err)
		}
	}()
	<-entered
	started := make(chan struct{})
	go func() { close(started); _ = mem.WithLock(func() error { close(writer); return nil }) }()
	<-started
	select {
	case <-writer:
		t.Error("cooperating writer entered during check")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	select {
	case <-writer:
	case <-time.After(time.Second):
		t.Fatal("writer did not settle")
	}
}
func TestIngestionBridgeSampleRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*IngestionSample, *IngestionOperationSpec)
	}{
		{"wrong id", func(s *IngestionSample, _ *IngestionOperationSpec) { s.ReceiptID = "bad" }},
		{"reader", func(s *IngestionSample, _ *IngestionOperationSpec) { s.Reader = "other" }},
		{"start", func(s *IngestionSample, _ *IngestionOperationSpec) { s.StartedAt = s.StartedAt.Add(-time.Hour) }},
		{"elapsed", func(s *IngestionSample, _ *IngestionOperationSpec) { s.Elapsed = 6 * time.Second }},
		{"clock", func(s *IngestionSample, _ *IngestionOperationSpec) { s.CompletedAt = s.StartedAt.Add(-time.Second) }},
		{"confirmation", func(s *IngestionSample, _ *IngestionOperationSpec) { s.ConfirmedAt = s.CompletedAt.Add(-time.Second) }},
		{"future confirmation", func(s *IngestionSample, _ *IngestionOperationSpec) { s.ConfirmedAt = s.ConfirmedAt.Add(time.Hour) }},
		{"parsed", func(s *IngestionSample, _ *IngestionOperationSpec) { s.Parsed = []byte(`{}`) }},
		{"oversize", func(s *IngestionSample, _ *IngestionOperationSpec) {
			s.OriginalAttempt = []byte(strings.Repeat(" ", MaxBytes+1))
		}},
		{"duplicate", func(s *IngestionSample, _ *IngestionOperationSpec) {
			s.OriginalAttempt = append([]byte(`{"at":"2031-01-02T03:04:05Z",`), s.OriginalAttempt[1:]...)
		}},
		{"unknown", func(s *IngestionSample, _ *IngestionOperationSpec) {
			s.OriginalAttempt = append([]byte(`{"unknown":true,`), s.OriginalAttempt[1:]...)
		}},
		{"offset publication", func(s *IngestionSample, _ *IngestionOperationSpec) {
			var attempt QuotaAttempt
			_ = json.Unmarshal(s.OriginalAttempt, &attempt)
			attempt.At = attempt.At.In(time.FixedZone("fixture-offset", 3600))
			s.OriginalAttempt = ingestionJSON(attempt)
		}},
		{"changed sign", func(s *IngestionSample, _ *IngestionOperationSpec) {
			s.OriginalAttempt = bytes.ReplaceAll(s.OriginalAttempt, []byte(`-0`), []byte(`0`))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, f := bridgeTest(t)
			_, tk, err := b.ApplyBegin(bridgeBegin(t, b, f, func(IngestionBinding) error { return nil }))
			if err != nil {
				t.Fatal(err)
			}
			sample, spec := bridgeSample(t, tk)
			tc.mutate(&sample, &spec)
			if _, err = b.PrepareCommit(tk, sample, spec, func(IngestionBinding) error { return nil }); err == nil {
				t.Fatal("invalid sample accepted")
			}
		})
	}
	if _, err := NewIngestionBridge(nil, ingestionTestID(1)); err == nil {
		t.Fatal("nil backend accepted")
	}
	if _, err := NewIngestionBridge(&ingestionMemory{}, ingestionTestID(1)); err == nil {
		t.Fatal("unsupported durability accepted")
	}
}

func TestIngestionBridgeCommitAndFailAcknowledgementFaults(t *testing.T) {
	for _, kind := range []string{"commit", "fail"} {
		for _, fault := range []string{"beforeReplace", "afterReplace", "directorySync", "ack"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				b, mem, f := bridgeTest(t)
				_, tk, err := b.ApplyBegin(bridgeBegin(t, b, f, func(IngestionBinding) error { return nil }))
				if err != nil {
					t.Fatal(err)
				}
				sample, spec := bridgeSample(t, tk)
				var apply func() (IngestionResult, error)
				checks := 0
				if kind == "commit" {
					op, err := b.PrepareCommit(tk, sample, spec, func(IngestionBinding) error { checks++; return nil })
					if err != nil {
						t.Fatal(err)
					}
					apply = func() (IngestionResult, error) { return b.ApplyCommit(op) }
				} else {
					op, err := b.PrepareFail(tk, IngestionFailSpec{spec.OperationID, "failedRead", 2, spec.At})
					if err != nil {
						t.Fatal(err)
					}
					apply = func() (IngestionResult, error) { return b.ApplyFail(op) }
				}
				before := append([]byte(nil), mem.data...)
				mem.fault = fault
				if ack, err := apply(); err == nil || ack != (IngestionResult{}) {
					t.Fatal("uncertain acknowledgement escaped", ack, err)
				}
				if fault == "beforeReplace" && !bytes.Equal(before, mem.data) {
					t.Fatal("pre-replace changed source")
				}
				mem.fault = ""
				ack, err := apply()
				if err != nil || ack.Historical != (fault != "beforeReplace") {
					t.Fatal("fault recovery", ack, err)
				}
				stored, _ := b.store.load()
				if stored.Revision != 3 || len(stored.Requests) != 1 || (kind == "commit" && len(stored.Receipts) != 1) || (kind == "fail" && len(stored.Receipts) != 0) {
					t.Fatal("recovery duplicated or lost history")
				}
				want := 0
				if kind == "commit" {
					want = 1
					if fault == "beforeReplace" {
						want = 2
					}
				}
				if checks != want {
					t.Fatal("historical check repeated", checks)
				}
			})
		}
	}
}
func TestIngestionBridgeOtherSelectionCannotRebaseCommit(t *testing.T) {
	mem := &ingestionMemory{durable: true}
	s := &quotaIngestionStore{backend: mem, session: ingestionTestID(100)}
	initial := ingestionTestInitial()
	e := initial.Epochs[0]
	e.SelectionID = ingestionTestID(20)
	e.Canonical = e.SelectionID
	e.Account = "other-account"
	e.Allowance = "other-allowance"
	e.ID = ingestionEpochHash(e)
	initial.Epochs = append(initial.Epochs, e)
	sortIngestion(&initial)
	initialize := s.prepare(ingestionInput{Kind: "initialize", OperationID: ingestionTestID(101), StoreID: initial.StoreID, Initial: &initial, At: initial.WallHighWater}, nil)
	if _, err := s.apply(initialize); err != nil {
		t.Fatal(err)
	}
	f := ingestionRead(t, s)
	b, _ := NewIngestionBridge(mem, s.session)
	_, ticket, err := b.ApplyBegin(bridgeBegin(t, b, f, func(IngestionBinding) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	sample, spec := bridgeSample(t, ticket)
	checked := false
	commit, err := b.PrepareCommit(ticket, sample, spec, func(IngestionBinding) error { checked = true; return nil })
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.PrepareBegin(IngestionBeginSpec{StoreID: f.StoreID, Epoch: f.Epochs[1].ID, OperationID: ingestionTestID(450), IntentID: ingestionTestID(451), ExpectedRevision: 2, At: ticket.createdAt}, func(IngestionBinding) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = b.ApplyBegin(other); err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), mem.data...)
	if _, err = b.ApplyCommit(commit); err == nil || checked || !bytes.Equal(before, mem.data) {
		t.Fatal("other selection write rebased original commit", err, checked)
	}
}

func TestIngestionBridgePrivateCheckerRefusalHasNoAcknowledgement(t *testing.T) {
	for _, kind := range []string{"begin", "commit"} {
		t.Run(kind, func(t *testing.T) {
			b, mem, f := bridgeTest(t)
			begin := bridgeBegin(t, b, f, func(IngestionBinding) error { return nil })
			op := begin.op
			if kind == "commit" {
				_, ticket, err := b.ApplyBegin(begin)
				if err != nil {
					t.Fatal(err)
				}
				sample, spec := bridgeSample(t, ticket)
				commit, err := b.PrepareCommit(ticket, sample, spec, func(IngestionBinding) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				op = commit.op
			}
			before := append([]byte(nil), mem.data...)
			begun := len(b.store.begun)
			ack, err := b.store.applyChecked(op, func(IngestionBinding) error { return ErrChanged })
			if !errors.Is(err, ErrChanged) || ack != (ingestionAck{}) || !bytes.Equal(before, mem.data) || len(b.store.begun) != begun {
				t.Fatal("private acknowledgement escaped checker failure", ack, err)
			}
		})
	}
}
