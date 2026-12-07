// Package cortexrecords implements the pure, offline parser, validator, and
// conflict-preserving handoff projector for optional Cortex Markdown memory
// records.
//
// It performs zero filesystem I/O, zero network calls, and imports no
// supervision, control, or adapter packages. Every parsed record represents an
// unverified supplied claim from local Markdown text; self-declared provenance
// labels and verbatim text never establish authenticated authority, runtime
// control state, or human permission.
package cortexrecords

import (
	"fmt"
	"time"
)

const (
	// SchemaVersion is the original record and summary schema version.
	SchemaVersion = 1

	// FeedbackSchemaVersion adds typed feedback; v1 remains unchanged.
	FeedbackSchemaVersion = 2

	// TrustBoundary is emitted on every summary and private report to make
	// explicit that offline records are unverified supplied claims.
	TrustBoundary = "offline_supplied_claims_unverified"

	// RuntimeAuthority is always "none": offline memory records never grant
	// permission or alter loop routes, holds, or approvals.
	RuntimeAuthority = "none"

	// TrustStateUnverified is assigned to every evaluated record regardless of
	// its self-declared provenance kind.
	TrustStateUnverified = "unverified_supplied_claim"

	// Input and structure bounds. MaxInputRecords bounds the complete validated
	// set, sized so a realistic one-record-per-item WORK file fits; the byte
	// bounds cap parse cost. Packets bound what they include (MaxPacketRecords).
	MaxFiles             = 32
	MaxTotalBytes        = 16 << 20
	MaxFileBytes         = 2 << 20 // 2 MiB
	MaxBlockBytes        = 32 * 1024
	MaxInputRecords      = 4096
	MaxJSONDepth         = 6
	MaxIDBytes           = 64
	MaxScopeBytes        = 128
	MaxClaimBytes        = 1024
	MaxSourceRefBytes    = 256
	MaxRecordedByBytes   = 128
	MaxStatementBytes    = 1024
	MaxEvidenceRefBytes  = 256
	MaxRefsPerRecord     = 32
	MaxRelativePathBytes = 1024
)

// RecordKind classifies the subject of a record.
type RecordKind string

const (
	KindCoordinatorIdentity RecordKind = "coordinator_identity"
	KindLaneObligation      RecordKind = "lane_obligation"
	KindWorkArtifact        RecordKind = "work_artifact"
	KindControlNote         RecordKind = "control_note"
	KindPersonDecision      RecordKind = "person_decision"
	KindFact                RecordKind = "fact"
)

// RecordStatus is the declared lifecycle status of a record.
type RecordStatus string

const (
	StatusActive      RecordStatus = "active"
	StatusSuperseded  RecordStatus = "superseded"
	StatusResolved    RecordStatus = "resolved"
	StatusUnknown     RecordStatus = "unknown"
	StatusConflict    RecordStatus = "conflict"
	StatusNeedsReview RecordStatus = "needs_review"
)

// ProvenanceKind is the self-declared origin category of a supplied record.
// None of these values authenticate the actual author or runtime control state.
type ProvenanceKind string

const (
	ProvenanceAgentClaim              ProvenanceKind = "agent_claim"
	ProvenanceRecordedPersonStatement ProvenanceKind = "recorded_person_statement"
	ProvenanceControlReference        ProvenanceKind = "control_reference"
	ProvenanceArtifactReceipt         ProvenanceKind = "artifact_receipt"
)

// EvidenceKind names the supplied verification evidence category.
type EvidenceKind string

const (
	EvidenceNone                EvidenceKind = "none"
	EvidenceSupervisorIdle      EvidenceKind = "supervisor_idle"
	EvidenceSupervisorCompleted EvidenceKind = "supervisor_completed"
	EvidenceLaneCompleted       EvidenceKind = "lane_completed"
	EvidenceTransferReceipt     EvidenceKind = "transfer_receipt"
	EvidenceMergedPR            EvidenceKind = "merged_pr"
	EvidenceControlSnapshot     EvidenceKind = "control_snapshot"
	EvidenceTestRun             EvidenceKind = "test_run"
	EvidencePersonConfirmation  EvidenceKind = "person_confirmation"
)

// EvidenceState classifies how supplied evidence is treated offline.
// Offline inspection never claims universal verification sufficiency.
type EvidenceState string

const (
	EvidenceStateNone                   EvidenceState = "none"
	EvidenceStateSuppliedUnverified     EvidenceState = "supplied_unverified"
	EvidenceStateNotCorrectnessEvidence EvidenceState = "not_correctness_evidence"
)

// PresentationState is the offline display state derived from declared status,
// asserted supersession edges, conflicts, and review flags. It is for human
// presentation only, never a runtime permission or authority decision.
type PresentationState string

const (
	PresentActive             PresentationState = "active"
	PresentAssertedSuperseded PresentationState = "asserted_superseded"
	PresentResolvedUnverified PresentationState = "resolved_unverified_review_needed"
	PresentUnknown            PresentationState = "unknown"
	PresentUnresolvedConflict PresentationState = "unresolved_conflict"
	PresentNeedsReview        PresentationState = "needs_review"
)

// ReviewReason is a fixed, privacy-safe code explaining why a record needs
// operator review.
type ReviewReason string

const (
	ReviewSupervisorNotCorrectness           ReviewReason = "supervisor_state_not_correctness_evidence"
	ReviewUnverifiedCompletion               ReviewReason = "unverified_completion_claim"
	ReviewAssertedSupersessionOfPersonChoice ReviewReason = "asserted_supersession_of_person_decision"
	ReviewExplicitNeedsReview                ReviewReason = "explicit_needs_review"
	ReviewUnresolvedConflict                 ReviewReason = "unresolved_conflict"
)

// RefusalCode is a fixed, privacy-safe refusal code safe for default output.
type RefusalCode string

const (
	RefusalInputBound            RefusalCode = "input_bound_exceeded"
	RefusalRecordBound           RefusalCode = "record_bound_exceeded"
	RefusalInvalidUTF8           RefusalCode = "invalid_utf8"
	RefusalInvalidPath           RefusalCode = "invalid_relative_path"
	RefusalMalformedFence        RefusalCode = "malformed_fence"
	RefusalMalformedJSON         RefusalCode = "malformed_json"
	RefusalDuplicateKey          RefusalCode = "duplicate_key"
	RefusalUnknownField          RefusalCode = "unknown_field"
	RefusalJSONDepth             RefusalCode = "json_depth_exceeded"
	RefusalTrailingData          RefusalCode = "trailing_json_data"
	RefusalUnsupportedSchema     RefusalCode = "unsupported_schema"
	RefusalInvalidScope          RefusalCode = "cross_scope_reference"
	RefusalInvalidField          RefusalCode = "invalid_field"
	RefusalMissingVerbatim       RefusalCode = "missing_verbatim_statement"
	RefusalDuplicateID           RefusalCode = "duplicate_record_id"
	RefusalSelfReference         RefusalCode = "self_reference"
	RefusalDuplicateReference    RefusalCode = "duplicate_reference"
	RefusalDanglingReference     RefusalCode = "dangling_reference"
	RefusalSupersessionCycle     RefusalCode = "supersession_cycle"
	RefusalAmbiguousSupersession RefusalCode = "ambiguous_supersession"
)

// RefusalError carries a fixed, privacy-safe Code and SafeMessage alongside an
// optional PrivateDetail that may include relative paths or record IDs. Callers
// MUST NOT emit PrivateDetail unless --private is explicitly set.
type RefusalError struct {
	Code          RefusalCode
	SafeMessage   string
	PrivateDetail string
	// RecordID is the supplied ID of the record at fault, when one specific,
	// already-validated record is. It is private supplied text: callers MUST
	// NOT emit it unless --private is explicitly set.
	RecordID string
}

func (e *RefusalError) Error() string {
	if e == nil {
		return ""
	}
	if e.SafeMessage != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.SafeMessage)
	}
	return string(e.Code)
}

func refuse(code RefusalCode, safeMsg, privateDetail string) *RefusalError {
	return &RefusalError{
		Code:          code,
		SafeMessage:   safeMsg,
		PrivateDetail: privateDetail,
	}
}

// MarkdownFile is one in-memory local Markdown file passed to Evaluate.
type MarkdownFile struct {
	RelativePath string
	Content      []byte
}

// Provenance holds the self-declared origin fields of a record.
type Provenance struct {
	Kind              ProvenanceKind `json:"kind"`
	SourceRef         string         `json:"sourceRef"`
	RecordedBy        string         `json:"recordedBy,omitempty"`
	VerbatimStatement string         `json:"verbatimStatement,omitempty"`
}

// Verification holds optional supplied evidence metadata on a record.
type Verification struct {
	Kind EvidenceKind `json:"kind"`
	Ref  string       `json:"ref,omitempty"`
}

// Record is a single parsed and schema-validated Cortex Markdown record.
type Record struct {
	SchemaVersion int           `json:"schemaVersion"`
	ID            string        `json:"id"`
	Kind          RecordKind    `json:"kind"`
	Scope         string        `json:"scope"`
	AppliesTo     []string      `json:"appliesTo,omitempty"`
	FireOn        *FireOn       `json:"fireOn,omitempty"`
	Claim         string        `json:"claim"`
	Status        RecordStatus  `json:"status"`
	ObservedAt    time.Time     `json:"observedAt"`
	Provenance    Provenance    `json:"provenance"`
	Supersedes    []string      `json:"supersedes,omitempty"`
	ConflictsWith []string      `json:"conflictsWith,omitempty"`
	Verification  *Verification `json:"verification,omitempty"`
	Feedback      *Feedback     `json:"feedback,omitempty"`
}

// EvaluatedRecord is one validated record annotated with offline presentation,
// conflict, supersession, and review-needed metadata.
type EvaluatedRecord struct {
	Record
	RelativePath         string            `json:"relativePath"`
	BlockIndex           int               `json:"blockIndex"`
	TrustState           string            `json:"trustState"`
	GrantsPermission     bool              `json:"grantsPermission"`
	PresentationState    PresentationState `json:"presentationState"`
	AssertedSupersededBy []string          `json:"assertedSupersededBy,omitempty"`
	ConflictPeers        []string          `json:"conflictPeers,omitempty"`
	EvidenceState        EvidenceState     `json:"evidenceState"`
	DecisionPreserved    bool              `json:"decisionPreserved,omitempty"`
	ReviewNeeded         bool              `json:"reviewNeeded"`
	ReviewReasons        []ReviewReason    `json:"reviewReasons,omitempty"`
}

// ConflictSide preserves one side of an unresolved conflict verbatim.
type ConflictSide struct {
	ID             string         `json:"id"`
	RelativePath   string         `json:"relativePath"`
	Kind           RecordKind     `json:"kind"`
	Scope          string         `json:"scope"`
	Claim          string         `json:"claim"`
	Status         RecordStatus   `json:"status"`
	ObservedAt     time.Time      `json:"observedAt"`
	ProvenanceKind ProvenanceKind `json:"provenanceKind"`
	SourceRef      string         `json:"sourceRef"`
	TrustState     string         `json:"trustState"`
}

// ConflictPair preserves both sides of an unresolved conflict without silent
// last-write-wins resolution.
type ConflictPair struct {
	First  ConflictSide `json:"first"`
	Second ConflictSide `json:"second"`
}

// Summary contains ONLY fixed allowlisted constants and counts. It carries
// zero supplied record IDs, scopes, sourceRefs, filenames, paths, or prose, so
// it is safe to emit by default without --private.
type Summary struct {
	SchemaVersion           int                    `json:"schemaVersion"`
	TrustBoundary           string                 `json:"trustBoundary"`
	RuntimeAuthority        string                 `json:"runtimeAuthority"`
	Redacted                bool                   `json:"redacted"`
	ScannedFiles            int                    `json:"scannedFiles"`
	PlainMarkdownFiles      int                    `json:"plainMarkdownFiles"`
	RecordFiles             int                    `json:"recordFiles"`
	RecordCount             int                    `json:"recordCount"`
	ActiveCount             int                    `json:"activeCount"`
	AssertedSupersededCount int                    `json:"assertedSupersededCount"`
	ResolvedCount           int                    `json:"resolvedCount"`
	UnknownCount            int                    `json:"unknownCount"`
	ConflictRecordCount     int                    `json:"conflictRecordCount"`
	UnresolvedConflictPairs int                    `json:"unresolvedConflictPairs"`
	ReviewNeededCount       int                    `json:"reviewNeededCount"`
	CountsByKind            map[RecordKind]int     `json:"countsByKind"`
	CountsByStatus          map[RecordStatus]int   `json:"countsByStatus"`
	CountsByProvenanceKind  map[ProvenanceKind]int `json:"countsByProvenanceKind"`
	ReviewReasonCounts      map[ReviewReason]int   `json:"reviewReasonCounts,omitempty"`
	WarningCounts           map[WarningCode]int    `json:"warningCounts,omitempty"`
}

// Result is the full offline evaluation result. Callers must emit Summary alone
// unless --private is explicitly enabled.
type Result struct {
	Summary       Summary           `json:"summary"`
	Feedback      []FeedbackItem    `json:"feedback,omitempty"`
	Records       []EvaluatedRecord `json:"records"`
	Conflicts     []ConflictPair    `json:"conflicts"`
	UnknownIDs    []string          `json:"unknownIds"`
	ReviewNeedIDs []string          `json:"reviewNeededIds"`
	Warnings      []Warning         `json:"warnings,omitempty"`
}
