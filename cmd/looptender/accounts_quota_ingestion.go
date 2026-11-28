package main

// Unconsumed fixture-only bridge. No command, scheduler or runtime path constructs
// this association; a ticket or supplied checkpoint grants no provider authority.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

type accountQuotaIngestion struct{ state *accountQuotaIngestionState }
type accountQuotaIngestionState struct {
	mu                    sync.Mutex
	busy, claimed, closed bool
	beginReady            bool
	commitUnknown         bool
	dir, salt             string
	env                   []string
	selected              accountQuotaSelection
	binding               accounts.IngestionBinding
	bridge                *accounts.IngestionBridge
	begin                 *accounts.IngestionBegin
	ticket                *accounts.IngestionTicket
	beginRevision         uint64
	receipt               *accountQuotaReceipt
	commit                *accounts.IngestionCommit
	failure               *accounts.IngestionFail
}

func newAccountQuotaIngestion(dir string, catalog accounts.File, selected accountQuotaSelection, env []string,
	bridge *accounts.IngestionBridge, checkpoint accounts.IngestionBinding, spec accounts.IngestionBeginSpec) (*accountQuotaIngestion, error) {
	e := accounts.Find(&catalog, selected.Entry.ID)
	bound, ok := accounts.Bound(catalog, selected.Entry, env)
	if bridge == nil || e == nil || !ok || bound != selected.Bound || !accounts.SameSelection(*e, selected.Entry) || catalog.Salt == "" ||
		selected.Entry.Provider != "codex" || checkpoint.StoreID != spec.StoreID || checkpoint.Epoch != spec.Epoch ||
		checkpoint.ExpectedRevision != spec.ExpectedRevision || checkpoint.SelectionID != selected.Entry.ID ||
		checkpoint.SelectionRevision != selected.Entry.Revision || checkpoint.Context != selected.Bound ||
		checkpoint.Reader != "codex-account-rateLimits-read/v1" || checkpoint.Canonical != selected.Entry.ID {
		return nil, accounts.ErrChanged
	}
	s := &accountQuotaIngestionState{dir: dir, salt: catalog.Salt, env: append([]string(nil), env...), selected: selected, binding: checkpoint, bridge: bridge}
	// Immutable copies, never a callback into association state/locks.
	check := accountQuotaIngestionCheck(dir, catalog.Salt, selected, append([]string(nil), env...), checkpoint, nil)
	begin, err := bridge.PrepareBegin(spec, check)
	if err != nil {
		return nil, err
	}
	s.begin = begin
	return &accountQuotaIngestion{state: s}, nil
}

func accountQuotaIngestionCheck(dir, salt string, selected accountQuotaSelection, env []string, want accounts.IngestionBinding, original []byte) accounts.IngestionCheck {
	env = append([]string(nil), env...)
	original = append([]byte(nil), original...)
	return func(got accounts.IngestionBinding) error {
		if got != want {
			return accounts.ErrChanged
		}
		catalog, err := accounts.Load(dir)
		if err != nil || catalog.Salt != salt {
			return accounts.ErrChanged
		}
		fresh, err := accountQuotaCapture(dir, selected.Entry.ID, env)
		if err != nil || !selected.same(fresh) {
			return accounts.ErrChanged
		}
		if original != nil {
			cache, err := accounts.LoadQuota(dir)
			if err != nil {
				return accounts.ErrChanged
			}
			matched := false
			for _, row := range cache.Entries {
				if row.ID == selected.Entry.ID && row.Revision == selected.Entry.Revision && row.Context == selected.Bound && row.Success != nil {
					attempt, ae := json.Marshal(row.Attempt)
					success, se := json.Marshal(row.Success)
					matched = ae == nil && se == nil && bytes.Equal(attempt, original) && bytes.Equal(success, original)
				}
			}
			if !matched {
				return accounts.ErrChanged
			}
		}
		// Last local check before the cooperating ingestion replacement. No RPC,
		// publisher or nested acquisition of the accounts/store lock is allowed.
		fresh, err = accountQuotaCapture(dir, selected.Entry.ID, env)
		if err != nil || !selected.same(fresh) {
			return accounts.ErrChanged
		}
		return nil
	}
}
func (a *accountQuotaIngestion) start() (*accountQuotaIngestionState, error) {
	if a == nil || a.state == nil {
		return nil, accounts.ErrChanged
	}
	s := a.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil, accounts.ErrChanged
	}
	s.busy = true
	return s, nil
}
func (s *accountQuotaIngestionState) finish() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }
func (a *accountQuotaIngestion) applyBegin() (accounts.IngestionResult, error) {
	s, err := a.start()
	if err != nil {
		return accounts.IngestionResult{}, err
	}
	defer s.finish()
	result, ticket, err := s.bridge.ApplyBegin(s.begin)
	if err != nil {
		s.mu.Lock()
		s.beginReady = false
		s.mu.Unlock()
		return accounts.IngestionResult{}, err
	}
	s.mu.Lock()
	s.beginReady = ticket != nil
	if ticket != nil && s.ticket == nil {
		s.ticket, s.beginRevision = ticket, result.AppliedRevision
	}
	// Recovered handles never reset the claim or replace the original ticket.
	s.mu.Unlock()
	return result, nil
}
func (a *accountQuotaIngestion) acquire(ctx context.Context, authorize func() error, run accountQuotaRun, now func() time.Time, clock quotaReceiptClock) (accounts.QuotaView, error) {
	if a == nil || a.state == nil || authorize == nil || run == nil || now == nil {
		return accounts.QuotaView{}, accounts.ErrChanged
	}
	s := a.state
	s.mu.Lock()
	eligible := !s.busy && !s.closed && !s.claimed && s.ticket != nil && s.beginReady
	s.mu.Unlock()
	if !eligible {
		return accounts.QuotaView{}, accounts.ErrChanged
	}
	// Supplied permission check is separate from tickets and outside all locks.
	if err := authorize(); err != nil {
		return accounts.QuotaView{}, err
	}
	s.mu.Lock()
	if s.busy || s.closed || s.claimed || s.ticket == nil || !s.beginReady {
		s.mu.Unlock()
		return accounts.QuotaView{}, accounts.ErrChanged
	}
	s.claimed, s.busy = true, true // irreversible, even on pre-transport refusal
	s.mu.Unlock()
	defer s.finish()
	result, err := accountQuotaRefreshReceipt(ctx, s.dir, s.selected.Entry.ID, &s.selected, run, s.env, now, clock)
	if err != nil {
		return result.view, err
	}
	if result.receipt == nil || !s.selected.same(result.receipt.binding) {
		return result.view, accounts.ErrChanged
	}
	s.mu.Lock()
	s.receipt = result.receipt // only this invocation's return; no import setter
	s.mu.Unlock()
	return result.view, nil
}
func (a *accountQuotaIngestion) prepareCommit(spec accounts.IngestionOperationSpec) error {
	s, err := a.start()
	if err != nil {
		return err
	}
	defer s.finish()
	s.mu.Lock()
	r, ticket, revision := s.receipt, s.ticket, s.beginRevision
	blocked := s.closed || s.commit != nil || !s.claimed
	s.mu.Unlock()
	if blocked || r == nil || ticket == nil || !s.selected.same(r.binding) {
		return accounts.ErrChanged
	}
	attempt, confirmedAt := r.publicationCopy()
	if attempt == nil {
		return accounts.ErrChanged
	}
	original := r.publicationBytesCopy()
	parsed := r.parsedCopy()
	if sha256.Sum256(parsed) != r.digest {
		return accounts.ErrChanged
	}
	want := s.binding
	want.ExpectedRevision = revision // original durable Begin revision, not new candidate revision
	check := accountQuotaIngestionCheck(s.dir, s.salt, s.selected, s.env, want, original)
	op, err := s.bridge.PrepareCommit(ticket, accounts.IngestionSample{ReceiptID: hex.EncodeToString(r.id[:]), Reader: r.reader,
		StartedAt: r.startedAt, CompletedAt: r.completedAt, Elapsed: r.elapsed, Parsed: parsed,
		OriginalAttempt: original, ConfirmedAt: confirmedAt}, spec, check)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.commit = op
	s.mu.Unlock()
	return nil
}
func (a *accountQuotaIngestion) applyCommit() (accounts.IngestionResult, error) {
	s, err := a.start()
	if err != nil {
		return accounts.IngestionResult{}, err
	}
	defer s.finish()
	s.mu.Lock()
	op := s.commit
	blocked := s.closed
	s.mu.Unlock()
	if blocked || op == nil {
		return accounts.IngestionResult{}, accounts.ErrChanged
	}
	result, err := s.bridge.ApplyCommit(op)
	s.mu.Lock()
	if errors.Is(err, accounts.ErrIngestionMutationUnknown) {
		s.commitUnknown = true
	} else if err == nil {
		s.commitUnknown = false
	}
	s.mu.Unlock()
	return result, err
}
func (a *accountQuotaIngestion) prepareFail(spec accounts.IngestionFailSpec) error {
	s, err := a.start()
	if err != nil {
		return err
	}
	defer s.finish()
	s.mu.Lock()
	ticket := s.ticket
	blocked := s.failure != nil || s.closed || s.commitUnknown
	s.mu.Unlock()
	if blocked || ticket == nil {
		return accounts.ErrChanged
	}
	op, err := s.bridge.PrepareFail(ticket, spec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.failure, s.closed = op, true
	s.mu.Unlock()
	return nil
}
func (a *accountQuotaIngestion) applyFail() (accounts.IngestionResult, error) {
	s, err := a.start()
	if err != nil {
		return accounts.IngestionResult{}, err
	}
	defer s.finish()
	s.mu.Lock()
	op := s.failure
	s.mu.Unlock()
	if op == nil {
		return accounts.IngestionResult{}, accounts.ErrChanged
	}
	return s.bridge.ApplyFail(op)
}
