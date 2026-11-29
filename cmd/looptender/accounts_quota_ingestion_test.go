package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

// Fictional preinitialized bytes only, not a second validator or a production
// initializer. The actual facade/store strictly decodes and validates this seed.
type commandIngestionMemory struct {
	mu       sync.Mutex
	dir      string
	data     []byte
	fault    string
	replaces int
}

func (m *commandIngestionMemory) Durable() bool { return true }
func (m *commandIngestionMemory) WithLock(fn func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, err := lock.AcquireNamed(m.dir, "accounts")
	if err != nil {
		return err
	}
	defer g.Release()
	err = fn()
	if err == nil && m.fault == "ack" {
		return errors.New("fictional acknowledgement loss")
	}
	return err
}
func (m *commandIngestionMemory) ReadBounded(n int) ([]byte, error) {
	if m.fault == "read" {
		return nil, errors.New("fictional read failure")
	}
	if len(m.data) > n {
		return append([]byte(nil), m.data[:n]...), nil
	}
	return append([]byte(nil), m.data...), nil
}
func (m *commandIngestionMemory) Replace(b []byte) error {
	m.replaces++
	if m.fault == "beforeReplace" {
		return errors.New("fictional pre-replace failure")
	}
	m.data = append([]byte(nil), b...)
	if m.fault == "afterReplace" {
		return errors.New("fictional post-replace failure")
	}
	return nil
}
func (m *commandIngestionMemory) Confirm() error {
	if m.fault == "confirm" {
		return errors.New("fictional barrier failure")
	}
	return nil
}
func (m *commandIngestionMemory) setFault(s string) { m.mu.Lock(); m.fault = s; m.mu.Unlock() }
func (m *commandIngestionMemory) snapshot() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.data...)
}
func commandIngestionID(n int) string { return fmt.Sprintf("%032x", n) }
func commandIngestionHash(domain string, b []byte) string {
	sum := sha256.Sum256(append([]byte(domain+"\x00"), b...))
	return hex.EncodeToString(sum[:])
}
func commandIngestionFixture(t *testing.T, reply string, beginAt time.Time) (*accountQuotaIngestion, *commandIngestionMemory, string, accounts.Entry) {
	t.Helper()
	dir, entry := receiptFixture(t, reply)
	catalog, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := accountQuotaCapture(dir, entry.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	// Canonical ordered v1 fixture, using only public catalog IDs and declared
	// fictional mapping/policy values. No backend or epoch loader is installed.
	created := beginAt.Add(-time.Second).Format(time.RFC3339Nano)
	digest := strings.Repeat("1", 64)
	epoch := fmt.Sprintf(`{"id":"","selectionId":%q,"selectionRevision":%q,"context":%q,"reader":"codex-account-rateLimits-read/v1","mappingRevision":%q,"policyRevision":%q,"account":"fictional-account","allowance":"fictional-allowance","scope":"configured-meter","canonical":%q,"createdAt":%q,"retired":false,"predecessor":null}`, entry.ID, entry.Revision, selected.Bound, digest, digest, entry.ID, created)
	epochID := commandIngestionHash("quota-ingestion/epoch/v1", []byte(epoch))
	epoch = strings.Replace(epoch, `"id":""`, `"id":"`+epochID+`"`, 1)
	storeID := commandIngestionID(1)
	seed := fmt.Sprintf(`{"version":1,"storeId":%q,"revision":1,"catalogGeneration":%q,"wallHighWater":%q,"nextSequence":1,"epochs":[%s],"requests":[],"receipts":[],"fences":[],"seen":[],"mutations":[{"operationId":%q,"kind":"initialize","inputSha256":%q,"intentId":null,"appliedRevision":1,"receiptId":null}]}`, storeID, digest, created, epoch, commandIngestionID(100), digest)
	mem := &commandIngestionMemory{dir: dir, data: []byte(seed)}
	bridge, err := accounts.NewIngestionBridge(mem, commandIngestionID(101))
	if err != nil {
		t.Fatal(err)
	}
	binding := accounts.IngestionBinding{StoreID: storeID, CatalogGeneration: digest, Epoch: epochID, SelectionID: entry.ID, SelectionRevision: entry.Revision, Context: selected.Bound, Reader: "codex-account-rateLimits-read/v1", MappingRevision: digest, PolicyRevision: digest, Account: "fictional-account", Allowance: "fictional-allowance", Scope: "configured-meter", Canonical: entry.ID, ExpectedRevision: 1}
	a, err := newAccountQuotaIngestion(dir, catalog, selected, os.Environ(), bridge, binding, accounts.IngestionBeginSpec{StoreID: storeID, Epoch: epochID, OperationID: commandIngestionID(200), IntentID: commandIngestionID(201), ExpectedRevision: 1, At: beginAt})
	if err != nil {
		t.Fatal(err)
	}
	return a, mem, dir, entry
}
func commandIngestionStandard(t *testing.T) (*accountQuotaIngestion, *commandIngestionMemory, string, accounts.Entry) {
	return commandIngestionFixture(t, `{"id":2,"result":`+receiptQuotaResult+`}`, receiptPublicationTime().Add(-time.Second))
}
func commandIngestionAllowed() error { return nil }
func commandIngestionCommitSpec() accounts.IngestionOperationSpec {
	return accounts.IngestionOperationSpec{OperationID: commandIngestionID(300), At: receiptPublicationTime().Add(2 * time.Second)}
}
func commandIngestionRead(t *testing.T, a *accountQuotaIngestion, run accountQuotaRun) {
	t.Helper()
	if _, err := a.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock()); err != nil {
		t.Fatal(err)
	}
}
func TestQuotaIngestionActualFixedRPCToRetainedStore(t *testing.T) {
	a, mem, dir, _ := commandIngestionStandard(t)
	if r, err := a.applyBegin(); err != nil || r.AppliedRevision != 2 {
		t.Fatal(r, err)
	}
	calls := 0
	commandIngestionRead(t, a, func(ctx context.Context, p, c string, e []string, w string) ([]byte, error) {
		calls++
		if !mem.mu.TryLock() {
			t.Fatal("provider IO under backend lock")
		}
		mem.mu.Unlock()
		guard, err := lock.AcquireNamed(dir, "accounts")
		if err != nil {
			t.Fatal("provider IO under accounts lock", err)
		}
		guard.Release()
		return accountQuotaRead(ctx, p, c, e, w)
	})
	r := a.state.receipt
	original := r.parsedCopy()
	attempt := r.publicationBytesCopy()
	if err := a.prepareCommit(commandIngestionCommitSpec()); err != nil {
		t.Fatal(err)
	}
	if ack, err := a.applyCommit(); err != nil || ack.Historical || ack.AppliedRevision != 3 || ack.ReceiptID != hex.EncodeToString(r.id[:]) {
		t.Fatal(ack, err)
	}
	var retained struct {
		Revision uint64 `json:"revision"`
		Receipts []struct {
			ID                 string     `json:"id"`
			Parsed             []byte     `json:"parsed"`
			ProviderObservedAt *time.Time `json:"providerObservedAt"`
			Publication        struct {
				AttemptSHA256 string `json:"attemptSha256"`
			} `json:"publication"`
		} `json:"receipts"`
	}
	if json.Unmarshal(mem.snapshot(), &retained) != nil || retained.Revision != 3 || len(retained.Receipts) != 1 || !bytes.Equal(retained.Receipts[0].Parsed, original) || retained.Receipts[0].ProviderObservedAt != nil || retained.Receipts[0].Publication.AttemptSHA256 != commandIngestionHash("quota-ingestion/publication/v1", attempt) || calls != 1 {
		t.Fatal("actual receipt mapping lost original proof")
	}
	if _, err := a.applyCommit(); err != nil {
		t.Fatal("historical retry", err)
	}
	if calls != 1 {
		t.Fatal("historical retry acquired again")
	}
}
func TestQuotaIngestionRecoveredBeginAndCopiesShareOneClaim(t *testing.T) {
	a, mem, _, _ := commandIngestionStandard(t)
	mem.setFault("ack")
	if ack, err := a.applyBegin(); err == nil || ack != (accounts.IngestionResult{}) {
		t.Fatal("unknown Begin acknowledged", ack, err)
	}
	var calls atomic.Int32
	run := func(ctx context.Context, p, c string, e []string, w string) ([]byte, error) {
		calls.Add(1)
		return accountQuotaRead(ctx, p, c, e, w)
	}
	if _, err := a.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock()); err == nil || calls.Load() != 0 {
		t.Fatal("unknown Begin acquired")
	}
	mem.setFault("")
	if ack, err := a.applyBegin(); err != nil || !ack.Historical {
		t.Fatal("original recovery", ack, err)
	}
	copyA := *a
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = copyA.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock())
		}()
	}
	wg.Wait()
	if calls.Load() != 1 || a.state.receipt == nil {
		t.Fatal("copies duplicated/lost acquisition", calls.Load())
	}
	first := a.state.ticket
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	if a.state.ticket != first {
		t.Fatal("recovered handle replaced association")
	}
	if _, err := copyA.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock()); err == nil || calls.Load() != 1 {
		t.Fatal("recovered ticket reset claim")
	}
}
func TestQuotaIngestionSupersededOriginalPublicationRefuses(t *testing.T) {
	for _, kind := range []string{"identical new At", "failed attempt", "same At changed legacy", "native replacement", "salt replacement"} {
		t.Run(kind, func(t *testing.T) {
			a, mem, dir, entry := commandIngestionStandard(t)
			if _, err := a.applyBegin(); err != nil {
				t.Fatal(err)
			}
			commandIngestionRead(t, a, accountQuotaRead)
			if err := a.prepareCommit(commandIngestionCommitSpec()); err != nil {
				t.Fatal(err)
			}
			s := a.state
			switch kind {
			case "identical new At":
				if _, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, accountQuotaRead, os.Environ(), func() time.Time { return receiptPublicationTime().Add(time.Second) }); err != nil {
					t.Fatal(err)
				}
			case "failed attempt":
				failed := func(context.Context, string, string, []string, string) ([]byte, error) {
					return nil, context.DeadlineExceeded
				}
				if _, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, failed, os.Environ(), func() time.Time { return receiptPublicationTime().Add(time.Second) }); err != nil {
					t.Fatal(err)
				}
			case "same At changed legacy":
				attempt, _ := s.receipt.publicationCopy()
				attempt.Windows = []accounts.QuotaWindow{{Name: "primary", UsedPercent: 38}}
				if err := accounts.PublishQuota(dir, s.selected.Entry, s.selected.Bound, *attempt, s.env, func() error { return nil }); err != nil {
					t.Fatal(err)
				}
			case "native replacement":
				old, err := os.ReadFile(entry.CLI)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(entry.CLI, entry.CLI+".old"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(entry.CLI, old, 0700); err != nil {
					t.Fatal(err)
				}
			case "salt replacement":
				if err := accounts.Update(dir, func(f *accounts.File) error { f.Salt = commandIngestionID(999); return nil }); err != nil {
					t.Fatal(err)
				}
			}
			before := mem.snapshot()
			n := mem.replaces
			if ack, err := a.applyCommit(); err == nil || ack != (accounts.IngestionResult{}) || mem.replaces != n || !bytes.Equal(before, mem.snapshot()) {
				t.Fatal("superseded original retained", ack, err)
			}
		})
	}
}
func TestQuotaIngestionPreTransportRefusalSpendsClaim(t *testing.T) {
	for _, kind := range []string{"check busy", "selection changed", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			a, _, dir, entry := commandIngestionStandard(t)
			if _, err := a.applyBegin(); err != nil {
				t.Fatal(err)
			}
			var guard *lock.Lock
			if kind == "check busy" {
				var err error
				guard, err = accounts.CheckGuard(dir, entry.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			if kind == "selection changed" {
				if err := accounts.Update(dir, func(f *accounts.File) error { f.Entries[0].Revision = commandIngestionID(900); return nil }); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			if kind == "cancelled" {
				cancel()
			}
			defer cancel()
			calls := 0
			run := func(ctx context.Context, p, c string, e []string, w string) ([]byte, error) {
				calls++
				return accountQuotaRead(ctx, p, c, e, w)
			}
			_, _ = a.acquire(ctx, commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock())
			if guard != nil {
				guard.Release()
			}
			first := calls
			if !a.state.claimed {
				t.Fatal("pre-transport failure reset claim")
			}
			if _, err := a.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock()); err == nil || calls != first {
				t.Fatal("failure allowed second acquisition")
			}
			if kind != "cancelled" && calls != 0 {
				t.Fatal("binding/busy guard allowed RPC")
			}
		})
	}
}
func TestQuotaIngestionNoReceiptFromCacheOrBadTransport(t *testing.T) {
	for _, reply := range []string{`{"id":3,"result":` + receiptQuotaResult + `}`, `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":1,"usedPercent":2}}}}`, `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":20},"unknown":true}}}`, `{"id":2,"error":{"code":-32601}}`} {
		t.Run(reply[:12], func(t *testing.T) {
			a, mem, _, _ := commandIngestionFixture(t, reply, receiptPublicationTime().Add(-time.Second))
			if _, err := a.applyBegin(); err != nil {
				t.Fatal(err)
			}
			before := mem.snapshot()
			if _, err := a.acquire(context.Background(), commandIngestionAllowed, accountQuotaRead, receiptPublicationTime, normalReceiptClock()); err == nil {
				t.Fatal("bad transport supplied receipt")
			}
			if a.prepareCommit(commandIngestionCommitSpec()) == nil || !bytes.Equal(before, mem.snapshot()) {
				t.Fatal("bad transport became ingestion")
			}
		})
	}
	a, _, dir, entry := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	if _, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, accountQuotaRead, os.Environ(), receiptPublicationTime); err != nil {
		t.Fatal(err)
	}
	if a.prepareCommit(commandIngestionCommitSpec()) == nil {
		t.Fatal("ordinary cache synthesized receipt")
	}
}
func TestQuotaIngestionDefaultClockAndCommitUncertainty(t *testing.T) {
	a, mem, _, _ := commandIngestionFixture(t, `{"id":2,"result":`+receiptQuotaResult+`}`, time.Now().UTC().Add(-time.Second))
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.acquire(context.Background(), commandIngestionAllowed, accountQuotaRead, time.Now, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.prepareCommit(accounts.IngestionOperationSpec{OperationID: commandIngestionID(300), At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	mem.setFault("afterReplace")
	if ack, err := a.applyCommit(); err == nil || ack != (accounts.IngestionResult{}) {
		t.Fatal("unknown Commit acknowledged")
	}
	mem.setFault("")
	// A changed display cache does not rewrite historical persistence or rerun a
	// NEW-operation checker. This retry does not claim current evidence usability.
	if err := accounts.Update(a.state.dir, func(f *accounts.File) error { f.Entries[0].Revision = commandIngestionID(901); return nil }); err != nil {
		t.Fatal(err)
	}
	ack, err := a.applyCommit()
	if err != nil || !ack.Historical || ack.AppliedRevision != 3 {
		t.Fatal("historical recovery reverified", ack, err)
	}
}
func TestQuotaIngestionClaimRemainsAfterExplicitFail(t *testing.T) {
	a, mem, _, _ := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	commandIngestionRead(t, a, accountQuotaRead)
	if err := a.prepareFail(accounts.IngestionFailSpec{OperationID: commandIngestionID(400), Reason: "failedRead", ExpectedRevision: 2, At: receiptPublicationTime().Add(2 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	mem.setFault("ack")
	if _, err := a.applyFail(); err == nil {
		t.Fatal("unknown failure acknowledged")
	}
	mem.setFault("")
	if ack, err := a.applyFail(); err != nil || !ack.Historical {
		t.Fatal(ack, err)
	}
	if _, err := a.acquire(context.Background(), commandIngestionAllowed, accountQuotaRead, receiptPublicationTime, normalReceiptClock()); err == nil {
		t.Fatal("Fail reopened acquisition")
	}
	if _, err := os.Stat(filepath.Join(a.state.selected.Entry.Workdir, "receipt-request-read")); err != nil {
		t.Fatal("fixed RPC did not actually run", err)
	}
}

func TestQuotaIngestionDeclaredCheckpointIsNotLiveProof(t *testing.T) {
	a, mem, dir, entry := commandIngestionStandard(t)
	catalog, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := a.state.binding
	want.MappingRevision = strings.Repeat("2", 64)
	other, err := newAccountQuotaIngestion(dir, catalog, a.state.selected, os.Environ(), a.state.bridge, want, accounts.IngestionBeginSpec{StoreID: want.StoreID, Epoch: want.Epoch, OperationID: commandIngestionID(800), IntentID: commandIngestionID(801), ExpectedRevision: 1, At: receiptPublicationTime().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	before := mem.snapshot()
	if ack, err := other.applyBegin(); err == nil || ack != (accounts.IngestionResult{}) || !bytes.Equal(before, mem.snapshot()) || other.state.ticket != nil {
		t.Fatal("declaration bypassed current epoch", ack, err)
	}
	if _, err = os.Stat(filepath.Join(entry.Workdir, "receipt-request-read")); !os.IsNotExist(err) {
		t.Fatal("Begin check performed provider IO")
	}
}
func TestQuotaIngestionPermissionCallbackCannotReenterToDuplicate(t *testing.T) {
	a, _, _, _ := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	run := func(ctx context.Context, p, c string, e []string, w string) ([]byte, error) {
		calls++
		return accountQuotaRead(ctx, p, c, e, w)
	}
	innerErr := error(nil)
	permit := func() error {
		_, innerErr = a.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock())
		return nil
	}
	if _, err := a.acquire(context.Background(), permit, run, receiptPublicationTime, normalReceiptClock()); err == nil || innerErr != nil || calls != 1 {
		t.Fatal("reentrant permission lost single claim", err, innerErr, calls)
	}
}

func TestQuotaIngestionUnknownCommitFencesCleanup(t *testing.T) {
	for _, fault := range []string{"beforeReplace", "afterReplace", "confirm", "ack"} {
		t.Run(fault, func(t *testing.T) {
			a, mem, _, _ := commandIngestionStandard(t)
			if _, err := a.applyBegin(); err != nil {
				t.Fatal(err)
			}
			commandIngestionRead(t, a, accountQuotaRead)
			if err := a.prepareCommit(commandIngestionCommitSpec()); err != nil {
				t.Fatal(err)
			}
			mem.setFault(fault)
			if _, err := a.applyCommit(); !errors.Is(err, accounts.ErrIngestionMutationUnknown) {
				t.Fatal("unstructured/known unknown outcome", err)
			}
			mem.setFault("")
			before := mem.snapshot()
			if err := a.prepareFail(accounts.IngestionFailSpec{OperationID: commandIngestionID(450), Reason: "failedRead", ExpectedRevision: 2, At: commandIngestionCommitSpec().At}); err == nil || !bytes.Equal(before, mem.snapshot()) {
				t.Fatal("unknown Commit permitted alternate cleanup")
			}
			if _, err := a.applyCommit(); err != nil || a.state.commitUnknown {
				t.Fatal("same immutable Commit could not reconcile", err)
			}
		})
	}
}
func TestQuotaIngestionUnknownBeginRetryFencesOldHandle(t *testing.T) {
	a, mem, _, _ := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	mem.setFault("confirm")
	if _, err := a.applyBegin(); !errors.Is(err, accounts.ErrIngestionMutationUnknown) {
		t.Fatal(err)
	}
	mem.setFault("")
	calls := 0
	run := func(ctx context.Context, p, c string, e []string, w string) ([]byte, error) {
		calls++
		return accountQuotaRead(ctx, p, c, e, w)
	}
	if _, err := a.acquire(context.Background(), commandIngestionAllowed, run, receiptPublicationTime, normalReceiptClock()); err == nil || calls != 0 {
		t.Fatal("old handle bypassed latest uncertain Begin")
	}
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	commandIngestionRead(t, a, run)
	if calls != 1 {
		t.Fatal("recovery failed", calls)
	}
}

func TestQuotaIngestionHistoricalStatusCannotClearUnknownCommit(t *testing.T) {
	a, mem, _, _ := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	commandIngestionRead(t, a, accountQuotaRead)
	if err := a.prepareCommit(commandIngestionCommitSpec()); err != nil {
		t.Fatal(err)
	}
	mem.setFault("ack")
	if _, err := a.applyCommit(); !errors.Is(err, accounts.ErrIngestionMutationUnknown) {
		t.Fatal(err)
	}
	mem.setFault("")
	status, err := a.state.bridge.StatusCommit(a.state.commit)
	if err != nil || !status.Historical {
		t.Fatal(status, err)
	}
	if _, err = a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	if !a.state.commitUnknown || a.prepareFail(accounts.IngestionFailSpec{OperationID: commandIngestionID(451), Reason: "failedRead", ExpectedRevision: 3, At: commandIngestionCommitSpec().At}) == nil {
		t.Fatal("diagnostic/Begin status cleared Commit uncertainty")
	}
	if a.prepareCommit(accounts.IngestionOperationSpec{OperationID: commandIngestionID(452), At: commandIngestionCommitSpec().At}) == nil {
		t.Fatal("uncertain Commit changed operation identity")
	}
	if _, err = a.applyCommit(); err != nil || a.state.commitUnknown {
		t.Fatal("same immutable Commit did not reconcile", err)
	}
}
func TestQuotaIngestionKnownRefusalAfterUnknownDoesNotClearFence(t *testing.T) {
	a, mem, dir, entry := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	commandIngestionRead(t, a, accountQuotaRead)
	if err := a.prepareCommit(commandIngestionCommitSpec()); err != nil {
		t.Fatal(err)
	}
	mem.setFault("beforeReplace")
	if _, err := a.applyCommit(); !errors.Is(err, accounts.ErrIngestionMutationUnknown) {
		t.Fatal(err)
	}
	mem.setFault("")
	failed := func(context.Context, string, string, []string, string) ([]byte, error) {
		return nil, context.DeadlineExceeded
	}
	if _, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, failed, os.Environ(), func() time.Time { return receiptPublicationTime().Add(time.Second) }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.applyCommit(); !errors.Is(err, accounts.ErrChanged) {
		t.Fatal("expected subsequent known refusal", err)
	}
	if !a.state.commitUnknown || a.prepareFail(accounts.IngestionFailSpec{OperationID: commandIngestionID(451), Reason: "failedRead", ExpectedRevision: 2, At: commandIngestionCommitSpec().At}) == nil {
		t.Fatal("known refusal cleared earlier uncertainty")
	}
}

func TestQuotaIngestionOriginalParsedDigestCannotBeReplaced(t *testing.T) {
	a, mem, _, _ := commandIngestionStandard(t)
	if _, err := a.applyBegin(); err != nil {
		t.Fatal(err)
	}
	commandIngestionRead(t, a, accountQuotaRead)
	before := mem.snapshot()
	a.state.receipt.digest[0] ^= 1
	if err := a.prepareCommit(commandIngestionCommitSpec()); err == nil || a.state.commit != nil || !bytes.Equal(before, mem.snapshot()) {
		t.Fatal("original parsed digest silently replaced")
	}
}
