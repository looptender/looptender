package cortexref

import "time"

const (
	ReferenceVersion = 1

	TrustStateUnverified = "unverified_supplied_claim"

	RuntimeAuthority = "none"

	MaxDocumentBytes    = 16 << 20
	MaxEntries          = 4096
	MaxJSONDepth        = 6
	MaxIDBytes          = 64
	MaxScopeBytes       = 128
	MaxRevisionBytes    = 64
	MaxClaimBytes       = 1024
	MaxSourceRefBytes   = 256
	MaxRecordedByBytes  = 128
	MaxStatementBytes   = 1024
	MaxEvidenceRefBytes = 256
	MaxRefsPerList      = 32
)

type Kind string

const (
	KindCoordinatorIdentity Kind = "coordinator_identity"
	KindLaneObligation      Kind = "lane_obligation"
	KindWorkArtifact        Kind = "work_artifact"
	KindControlNote         Kind = "control_note"
	KindPersonDecision      Kind = "person_decision"
	KindFact                Kind = "fact"
)

var Kinds = []Kind{KindCoordinatorIdentity, KindLaneObligation, KindWorkArtifact, KindControlNote, KindPersonDecision, KindFact}

type Status string

const (
	StatusActive      Status = "active"
	StatusSuperseded  Status = "superseded"
	StatusRevoked     Status = "revoked"
	StatusResolved    Status = "resolved"
	StatusUnknown     Status = "unknown"
	StatusConflict    Status = "conflict"
	StatusNeedsReview Status = "needs_review"
)

var Statuses = []Status{StatusActive, StatusSuperseded, StatusRevoked, StatusResolved, StatusUnknown, StatusConflict, StatusNeedsReview}

type ProvenanceKind string

const (
	ProvenanceAgentClaim              ProvenanceKind = "agent_claim"
	ProvenanceRecordedPersonStatement ProvenanceKind = "recorded_person_statement"
	ProvenanceControlReference        ProvenanceKind = "control_reference"
	ProvenanceArtifactReceipt         ProvenanceKind = "artifact_receipt"
)

var ProvenanceKinds = []ProvenanceKind{ProvenanceAgentClaim, ProvenanceRecordedPersonStatement, ProvenanceControlReference, ProvenanceArtifactReceipt}

type EvidenceKind string

var EvidenceKinds = []EvidenceKind{"none", "supervisor_idle", "supervisor_completed", "lane_completed", "transfer_receipt", "merged_pr", "control_snapshot", "test_run", "person_confirmation"}

type Coverage string

const (
	CoverageComplete Coverage = "complete"
	CoveragePartial  Coverage = "partial"
)

var Coverages = []Coverage{CoverageComplete, CoveragePartial}

type OmissionReason string

var OmissionReasons = []OmissionReason{"withheld_private", "out_of_scope", "not_collected", "bound_exceeded"}

type Facet string

const (
	FacetObservedAt Facet = "observedAt"
	FacetProvenance Facet = "provenance"
	FacetValidUntil Facet = "validUntil"
)

var Facets = []Facet{FacetObservedAt, FacetProvenance, FacetValidUntil}

type Standing string

const (
	StandingCurrent     Standing = "current"
	StandingResolved    Standing = "resolved"
	StandingUnknown     Standing = "unknown"
	StandingNeedsReview Standing = "needs_review"
	StandingConflict    Standing = "conflict"
	StandingExpired     Standing = "expired"
	StandingSuperseded  Standing = "superseded"
	StandingRevoked     Standing = "revoked"
)

type ReviewReason string

const (
	ReviewUnresolvedConflict       ReviewReason = "unresolved_conflict"
	ReviewSupersededPersonDecision ReviewReason = "asserted_supersession_of_person_decision"
	ReviewRevokedPersonDecision    ReviewReason = "revoked_person_decision"
	ReviewExpiredUnsettled         ReviewReason = "expired_unsettled"
	ReviewExpiryUnknown            ReviewReason = "expiry_unknown"
	ReviewIncompleteRecord         ReviewReason = "incomplete_record"
	ReviewUnverifiedCompletion     ReviewReason = "unverified_completion_claim"
	ReviewExplicitNeedsReview      ReviewReason = "explicit_needs_review"
	ReviewNotCorrectnessEvidence   ReviewReason = "supervisor_state_not_correctness_evidence"
	ReviewRelatesToOmitted         ReviewReason = "relates_to_omitted_record"
)

type RefusalCode string

const (
	RefusalInputBound              RefusalCode = "input_bound_exceeded"
	RefusalRecordBound             RefusalCode = "record_bound_exceeded"
	RefusalInvalidUTF8             RefusalCode = "invalid_utf8"
	RefusalMalformedJSON           RefusalCode = "malformed_json"
	RefusalDuplicateKey            RefusalCode = "duplicate_key"
	RefusalUnknownField            RefusalCode = "unknown_field"
	RefusalJSONDepth               RefusalCode = "json_depth_exceeded"
	RefusalTrailingData            RefusalCode = "trailing_json_data"
	RefusalUnsupportedVersion      RefusalCode = "unsupported_version"
	RefusalMissingField            RefusalCode = "missing_field"
	RefusalInvalidField            RefusalCode = "invalid_field"
	RefusalMissingVerbatim         RefusalCode = "missing_verbatim_statement"
	RefusalDuplicateID             RefusalCode = "duplicate_record_id"
	RefusalSelfReference           RefusalCode = "self_reference"
	RefusalDuplicateReference      RefusalCode = "duplicate_reference"
	RefusalOverlappingRelation     RefusalCode = "overlapping_relation"
	RefusalDanglingReference       RefusalCode = "dangling_reference"
	RefusalCrossScope              RefusalCode = "cross_scope_reference"
	RefusalSupersessionCycle       RefusalCode = "supersession_cycle"
	RefusalAmbiguousSupersession   RefusalCode = "ambiguous_supersession"
	RefusalSupersededNoSuccessor   RefusalCode = "superseded_without_successor"
	RefusalRevokedNoRevoker        RefusalCode = "revoked_without_revoker"
	RefusalRevocationChain         RefusalCode = "revocation_chain"
	RefusalRevocationOfDecision    RefusalCode = "revocation_of_person_decision"
	RefusalAmbiguousLapse          RefusalCode = "ambiguous_lapse"
	RefusalInvalidValidityWindow   RefusalCode = "invalid_validity_window"
	RefusalContradictoryIncomplete RefusalCode = "contradictory_incomplete"
	RefusalIncompletePersonChoice  RefusalCode = "incomplete_person_decision"
	RefusalCompleteWithOmissions   RefusalCode = "complete_with_omissions"
)

type RefusalError struct {
	Code     RefusalCode
	RecordID string
}

func (e *RefusalError) Error() string {
	return "cortex reference refused: " + string(e.Code)
}

func refuse(code RefusalCode) error { return &RefusalError{Code: code} }

func refuseRecord(code RefusalCode, id string) error {
	return &RefusalError{Code: code, RecordID: id}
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
	ID            string        `json:"id"`
	Kind          Kind          `json:"kind"`
	Scope         string        `json:"scope"`
	AppliesTo     []string      `json:"appliesTo,omitempty"`
	Claim         string        `json:"claim"`
	Status        Status        `json:"status"`
	ObservedAt    *time.Time    `json:"observedAt,omitempty"`
	ValidUntil    *time.Time    `json:"validUntil,omitempty"`
	Provenance    *Provenance   `json:"provenance,omitempty"`
	Verification  *Verification `json:"verification,omitempty"`
	Supersedes    []string      `json:"supersedes,omitempty"`
	ConflictsWith []string      `json:"conflictsWith,omitempty"`
	Revokes       []string      `json:"revokes,omitempty"`
	Incomplete    []Facet       `json:"incomplete,omitempty"`
}

type Omission struct {
	ID     string         `json:"id"`
	Scope  string         `json:"scope"`
	Kind   Kind           `json:"kind"`
	Reason OmissionReason `json:"reason"`
}

type Document struct {
	ReferenceVersion int        `json:"referenceVersion"`
	Revision         string     `json:"revision"`
	AsOf             time.Time  `json:"asOf"`
	Coverage         Coverage   `json:"coverage"`
	Records          []Record   `json:"records"`
	Omissions        []Omission `json:"omissions,omitempty"`
}

type Evaluated struct {
	Record
	Standing         Standing       `json:"standing"`
	SupersededBy     []string       `json:"supersededBy,omitempty"`
	RevokedBy        []string       `json:"revokedBy,omitempty"`
	ConflictPeers    []string       `json:"conflictPeers,omitempty"`
	Expired          bool           `json:"expired"`
	TrustState       string         `json:"trustState"`
	GrantsPermission bool           `json:"grantsPermission"`
	ReviewReasons    []ReviewReason `json:"reviewReasons,omitempty"`
}

type ConflictPair struct {
	First  string `json:"first"`
	Second string `json:"second"`
}

type Result struct {
	Document         Document       `json:"document"`
	Records          []Evaluated    `json:"records"`
	Conflicts        []ConflictPair `json:"conflicts"`
	Omissions        []Omission     `json:"omissions"`
	RuntimeAuthority string         `json:"runtimeAuthority"`
}
