package accounts

// This facade is unconsumed trusted-process plumbing over the offline store.
// It neither authenticates arbitrary imports nor initializes a live catalog.
import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// ErrIngestionMutationUnknown preserves the existing fixed diagnostic while
// allowing the command association to fence cleanup without parsing error text.
var ErrIngestionMutationUnknown = errors.New("quota ingestion: mutationUnknown")

type IngestionBackend interface {
	WithLock(func() error) error
	ReadBounded(int) ([]byte, error)
	Replace([]byte) error
	Confirm() error
	Durable() bool
}

type IngestionBridge struct{ store *quotaIngestionStore }
type IngestionBegin struct {
	bridge *IngestionBridge
	op     *ingestionOperation
	check  IngestionCheck
}
type IngestionTicket struct {
	bridge    *IngestionBridge
	begin     *IngestionBegin
	raw       *ingestionTicket
	revision  uint64
	createdAt time.Time
	binding   IngestionBinding
}
type IngestionCommit struct {
	bridge *IngestionBridge
	op     *ingestionOperation
	check  IngestionCheck
}
type IngestionFail struct {
	bridge *IngestionBridge
	op     *ingestionOperation
}
type IngestionBeginSpec struct {
	StoreID, Epoch, OperationID, IntentID string
	ExpectedRevision                      uint64
	At                                    time.Time
}
type IngestionOperationSpec struct {
	OperationID string
	At          time.Time
}
type IngestionFailSpec struct {
	OperationID, Reason string
	ExpectedRevision    uint64
	At                  time.Time
}
type IngestionBinding struct {
	StoreID, CatalogGeneration, Epoch                                     string
	SelectionID, SelectionRevision, Context, Reader                       string
	MappingRevision, PolicyRevision, Account, Allowance, Scope, Canonical string
	ExpectedRevision                                                      uint64
}
type IngestionCheck func(IngestionBinding) error

type IngestionSample struct {
	ReceiptID, Reader       string
	StartedAt, CompletedAt  time.Time
	Elapsed                 time.Duration
	Parsed, OriginalAttempt []byte
	ConfirmedAt             time.Time
}
type IngestionResult struct {
	OperationID, ReceiptID           string
	AppliedRevision, CurrentRevision uint64
	Historical, CurrentEpoch, Pruned bool
}

func NewIngestionBridge(backend IngestionBackend, sessionID string) (*IngestionBridge, error) {
	if backend == nil || !backend.Durable() {
		return nil, ingestionError("unsupportedDurability")
	}
	if !ingestionID(sessionID) {
		return nil, errIngestionInvalid
	}
	return &IngestionBridge{store: &quotaIngestionStore{backend: backend, session: sessionID}}, nil
}
func ingestionBridgeBinding(f ingestionFile, epoch string, expected uint64) IngestionBinding {
	e, ok := ingestionCurrent(f, epoch)
	if !ok {
		return IngestionBinding{}
	}
	return IngestionBinding{StoreID: f.StoreID, CatalogGeneration: f.CatalogGeneration, Epoch: e.ID,
		SelectionID: e.SelectionID, SelectionRevision: e.SelectionRevision, Context: e.Context, Reader: e.Reader,
		MappingRevision: e.MappingRevision, PolicyRevision: e.PolicyRevision, Account: e.Account,
		Allowance: e.Allowance, Scope: e.Scope, Canonical: e.Canonical, ExpectedRevision: expected}
}
func ingestionBridgeResult(a ingestionAck) IngestionResult {
	return IngestionResult{a.OperationID, a.ReceiptID, a.AppliedRevision, a.CurrentRevision, a.Historical, a.CurrentEpoch, a.Pruned}
}
func (b *IngestionBridge) valid() bool { return b != nil && b.store != nil }
func (b *IngestionBridge) PrepareBegin(in IngestionBeginSpec, check IngestionCheck) (*IngestionBegin, error) {
	if !b.valid() || check == nil || !ingestionID(in.StoreID) || !ingestionDigest(in.Epoch) || !ingestionID(in.OperationID) || !ingestionID(in.IntentID) || !ingestionTime(in.At) {
		return nil, errIngestionInvalid
	}
	op := b.store.prepare(ingestionInput{Kind: "begin", StoreID: in.StoreID, Epoch: in.Epoch,
		OperationID: in.OperationID, IntentID: in.IntentID, ExpectedRevision: in.ExpectedRevision, At: in.At}, nil)
	return &IngestionBegin{b, op, check}, nil
}
func (b *IngestionBridge) ApplyBegin(begin *IngestionBegin) (IngestionResult, *IngestionTicket, error) {
	if !b.valid() || begin == nil || begin.bridge != b || begin.check == nil {
		return IngestionResult{}, nil, ingestionError("associationUnavailable")
	}
	a, err := b.store.applyChecked(begin.op, begin.check)
	if err != nil {
		return IngestionResult{}, nil, err
	}
	var ticket *IngestionTicket
	if a.Ticket != nil {
		ticket = &IngestionTicket{b, begin, a.Ticket, a.AppliedRevision, a.createdAt, a.binding}
	}
	return ingestionBridgeResult(a), ticket, nil
}
func (b *IngestionBridge) validTicket(t *IngestionTicket) bool {
	return b.valid() && t != nil && t.bridge == b && t.begin != nil && t.begin.bridge == b &&
		t.raw != nil && t.raw.owner == b.store && t.revision != 0 && ingestionTime(t.createdAt)
}
func (b *IngestionBridge) PrepareCommit(t *IngestionTicket, sample IngestionSample, in IngestionOperationSpec, check IngestionCheck) (*IngestionCommit, error) {
	if !b.validTicket(t) || check == nil || !ingestionID(in.OperationID) || !ingestionTime(in.At) {
		return nil, ingestionError("associationUnavailable")
	}
	// Bound before copying/decoding. Canonical typed bytes preserve -0 and
	// optional fields; neither display rounding nor the latest cache is proof.
	if !ingestionID(sample.ReceiptID) || sample.Reader != t.binding.Reader || !ingestionReader(sample.Reader) ||
		len(sample.OriginalAttempt) == 0 || len(sample.OriginalAttempt) > MaxBytes || len(sample.Parsed) == 0 || len(sample.Parsed) > ingestionMaxEnvelope ||
		!QuotaJSONUnique(sample.OriginalAttempt) || !ingestionTime(sample.StartedAt) || !ingestionTime(sample.CompletedAt) || !ingestionTime(sample.ConfirmedAt) ||
		sample.StartedAt.Before(t.createdAt) || sample.CompletedAt.Before(sample.StartedAt) || sample.ConfirmedAt.After(in.At) || sample.Elapsed < 0 || sample.Elapsed > 5*time.Second {
		return nil, errIngestionInvalid
	}
	var attempt QuotaAttempt
	d := json.NewDecoder(bytes.NewReader(sample.OriginalAttempt))
	d.DisallowUnknownFields()
	if d.Decode(&attempt) != nil || !ingestionTime(attempt.At) || !validQuotaAttempt(attempt) || attempt.Reason != "" || attempt.Details == nil ||
		!bytes.Equal(ingestionJSON(attempt), sample.OriginalAttempt) || !bytes.Equal(ingestionJSON(attempt.Details), sample.Parsed) ||
		attempt.At.Before(sample.CompletedAt) || attempt.At.After(sample.ConfirmedAt) || attempt.Details.Partial || attempt.Details.Omitted != 0 {
		return nil, errIngestionInvalid
	}
	meters := 0
	for _, bucket := range attempt.Details.Buckets {
		if bucket.Partial {
			return nil, errIngestionInvalid
		}
		meters += len(bucket.Windows)
		if bucket.Individual != nil {
			meters++
		}
	}
	wall := sample.CompletedAt.Sub(sample.StartedAt)
	if meters == 0 || wall-sample.Elapsed > time.Second || sample.Elapsed-wall > time.Second {
		return nil, errIngestionInvalid
	}
	sum := sha256.Sum256(sample.Parsed)
	r := ingestionReceipt{ID: sample.ReceiptID, Sequence: t.raw.sequence, SessionID: t.raw.session, Epoch: t.raw.epoch,
		Reader: sample.Reader, StartedAt: sample.StartedAt, CompletedAt: sample.CompletedAt, ElapsedNS: int64(sample.Elapsed),
		Parsed: append([]byte(nil), sample.Parsed...), ParsedSHA256: hex.EncodeToString(sum[:]),
		Publication: ingestionPublication{SelectionID: t.binding.SelectionID, SelectionRevision: t.binding.SelectionRevision,
			Context: t.binding.Context, AttemptAt: attempt.At, AttemptSHA256: ingestionHash("quota-ingestion/publication/v1", sample.OriginalAttempt)}}
	r.RecordSHA256 = ingestionReceiptHash(r)
	if len(ingestionJSON(r)) > ingestionMaxEnvelope || ingestionPreflight(r.Parsed) != nil {
		return nil, errIngestionInvalid
	}
	op := b.store.prepare(ingestionInput{Kind: "commit", StoreID: t.raw.storeID, OperationID: in.OperationID,
		ExpectedRevision: t.revision, At: in.At, Receipt: &r}, t.raw)
	return &IngestionCommit{b, op, check}, nil
}
func (b *IngestionBridge) ApplyCommit(op *IngestionCommit) (IngestionResult, error) {
	if !b.valid() || op == nil || op.bridge != b || op.check == nil {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	a, err := b.store.applyChecked(op.op, op.check)
	return ingestionBridgeResult(a), err
}
func (b *IngestionBridge) PrepareFail(t *IngestionTicket, in IngestionFailSpec) (*IngestionFail, error) {
	if !b.validTicket(t) || !ingestionID(in.OperationID) || !ingestionTime(in.At) || !ingestionReason(in.Reason) {
		return nil, ingestionError("associationUnavailable")
	}
	op := b.store.prepare(ingestionInput{Kind: "fail", StoreID: t.raw.storeID, OperationID: in.OperationID,
		ExpectedRevision: in.ExpectedRevision, At: in.At, Reason: in.Reason}, t.raw)
	return &IngestionFail{b, op}, nil
}
func (b *IngestionBridge) ApplyFail(op *IngestionFail) (IngestionResult, error) {
	if !b.valid() || op == nil || op.bridge != b {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	a, err := b.store.apply(op.op)
	return ingestionBridgeResult(a), err
}
func (b *IngestionBridge) status(op *ingestionOperation) (IngestionResult, error) {
	if !b.valid() || op == nil || op.owner != b.store {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	var in ingestionInput
	if json.Unmarshal(op.input, &in) != nil {
		return IngestionResult{}, errIngestionInvalid
	}
	a, err := b.store.status(in.StoreID, in.OperationID, op.digest)
	return ingestionBridgeResult(a), err
}
func (b *IngestionBridge) StatusBegin(op *IngestionBegin) (IngestionResult, error) {
	if op == nil || op.bridge != b {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	return b.status(op.op)
}
func (b *IngestionBridge) StatusCommit(op *IngestionCommit) (IngestionResult, error) {
	if op == nil || op.bridge != b {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	return b.status(op.op)
}
func (b *IngestionBridge) StatusFail(op *IngestionFail) (IngestionResult, error) {
	if op == nil || op.bridge != b {
		return IngestionResult{}, ingestionError("associationUnavailable")
	}
	return b.status(op.op)
}
