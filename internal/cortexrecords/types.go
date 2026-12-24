package cortexrecords

import (
	"fmt"
	"time"
)

const (
	SchemaVersion = 1

	FeedbackSchemaVersion = 2

	ImportSchemaVersion = 3

	TrustBoundary = "offline_supplied_claims_unverified"

	RuntimeAuthority = "none"

	TrustStateUnverified = "unverified_supplied_claim"

	MaxFiles             = 32
	MaxTotalBytes        = 16 << 20
	MaxFileBytes         = 2 << 20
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

type RecordKind string

const (
	KindCoordinatorIdentity RecordKind = "coordinator_identity"
	KindLaneObligation      RecordKind = "lane_obligation"
	KindWorkArtifact        RecordKind = "work_artifact"
	KindControlNote         RecordKind = "control_note"
	KindPersonDecision      RecordKind = "person_decision"
	KindFact                RecordKind = "fact"
)

type RecordStatus string

const (
	StatusActive      RecordStatus = "active"
	StatusSuperseded  RecordStatus = "superseded"
	StatusResolved    RecordStatus = "resolved"
	StatusUnknown     RecordStatus = "unknown"
	StatusConflict    RecordStatus = "conflict"
	StatusNeedsReview RecordStatus = "needs_review"
)

type ProvenanceKind string

const (
	ProvenanceAgentClaim              ProvenanceKind = "agent_claim"
	ProvenanceRecordedPersonStatement ProvenanceKind = "recorded_person_statement"
	ProvenanceControlReference        ProvenanceKind = "control_reference"
	ProvenanceArtifactReceipt         ProvenanceKind = "artifact_receipt"
	ProvenanceImport                  ProvenanceKind = "import"
)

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

type EvidenceState string

const (
	EvidenceStateNone                   EvidenceState = "none"
	EvidenceStateSuppliedUnverified     EvidenceState = "supplied_unverified"
	EvidenceStateNotCorrectnessEvidence EvidenceState = "not_correctness_evidence"
)

type PresentationState string

const (
	PresentActive             PresentationState = "active"
	PresentAssertedSuperseded PresentationState = "asserted_superseded"
	PresentResolvedUnverified PresentationState = "resolved_unverified_review_needed"
	PresentUnknown            PresentationState = "unknown"
	PresentUnresolvedConflict PresentationState = "unresolved_conflict"
	PresentNeedsReview        PresentationState = "needs_review"
)

type ReviewReason string

const (
	ReviewSupervisorNotCorrectness           ReviewReason = "supervisor_state_not_correctness_evidence"
	ReviewUnverifiedCompletion               ReviewReason = "unverified_completion_claim"
	ReviewAssertedSupersessionOfPersonChoice ReviewReason = "asserted_supersession_of_person_decision"
	ReviewExplicitNeedsReview                ReviewReason = "explicit_needs_review"
	ReviewUnresolvedConflict                 ReviewReason = "unresolved_conflict"
)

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

type RefusalError struct {
	Code          RefusalCode
	SafeMessage   string
	PrivateDetail string
	RecordID      string
	Field         string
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

type MarkdownFile struct {
	RelativePath string
	Content      []byte
}

type Provenance struct {
	Kind              ProvenanceKind `json:"kind"`
	SourceRef         string         `json:"sourceRef"`
	RecordedBy        string         `json:"recordedBy,omitempty"`
	VerbatimStatement string         `json:"verbatimStatement,omitempty"`
}

type Verification struct {
	Kind EvidenceKind `json:"kind"`
	Ref  string       `json:"ref,omitempty"`
}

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

type ConflictPair struct {
	First  ConflictSide `json:"first"`
	Second ConflictSide `json:"second"`
}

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

type Result struct {
	Summary       Summary           `json:"summary"`
	Feedback      []FeedbackItem    `json:"feedback,omitempty"`
	Records       []EvaluatedRecord `json:"records"`
	Conflicts     []ConflictPair    `json:"conflicts"`
	UnknownIDs    []string          `json:"unknownIds"`
	ReviewNeedIDs []string          `json:"reviewNeededIds"`
	Warnings      []Warning         `json:"warnings,omitempty"`
}
