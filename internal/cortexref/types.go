// Package cortexref implements the CXT1 Cortex semantic/reference contract:
// a pure, offline validator for one experimental JSON reference document.
//
// The contract is encoding-neutral. The JSON document is the experiment's
// single editable reference; any derived representation must decode to the
// same validated Document value (see docs/design/cortex-reference-contract.md).
// This package performs no I/O, imports no supervision or adapter package and
// does not change the existing cortexrecords Markdown convention. Every record
// is an unverified supplied claim: nothing here authenticates an author, grants
// permission or changes a route, hold or approval.
package cortexref

import (
	"fmt"
	"time"
)

const (
	// ReferenceVersion is the only accepted document version.
	ReferenceVersion = 1

	// TrustStateUnverified is assigned to every evaluated record.
	TrustStateUnverified = "unverified_supplied_claim"

	// RuntimeAuthority is always "none".
	RuntimeAuthority = "none"

	// Bounds. They match the cortexrecords bounds where a concept is shared.
	MaxDocumentBytes    = 16 << 20
	MaxEntries          = 4096 // records plus omissions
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

// Kind classifies a record's subject. Same values as cortexrecords.
type Kind string

const (
	KindCoordinatorIdentity Kind = "coordinator_identity"
	KindLaneObligation      Kind = "lane_obligation"
	KindWorkArtifact        Kind = "work_artifact"
	KindControlNote         Kind = "control_note"
	KindPersonDecision      Kind = "person_decision"
	KindFact                Kind = "fact"
)

// Kinds lists every accepted Kind in declaration order.
var Kinds = []Kind{KindCoordinatorIdentity, KindLaneObligation, KindWorkArtifact, KindControlNote, KindPersonDecision, KindFact}

// Status is a record's declared status. It adds "revoked" to the
// cortexrecords values. Expiry is derived from validUntil, never declared.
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

// Statuses lists every accepted Status.
var Statuses = []Status{StatusActive, StatusSuperseded, StatusRevoked, StatusResolved, StatusUnknown, StatusConflict, StatusNeedsReview}

// ProvenanceKind is the supplied origin category. Same values as cortexrecords.
type ProvenanceKind string

const (
	ProvenanceAgentClaim              ProvenanceKind = "agent_claim"
	ProvenanceRecordedPersonStatement ProvenanceKind = "recorded_person_statement"
	ProvenanceControlReference        ProvenanceKind = "control_reference"
	ProvenanceArtifactReceipt         ProvenanceKind = "artifact_receipt"
)

// ProvenanceKinds lists every accepted ProvenanceKind.
var ProvenanceKinds = []ProvenanceKind{ProvenanceAgentClaim, ProvenanceRecordedPersonStatement, ProvenanceControlReference, ProvenanceArtifactReceipt}

// EvidenceKind names supplied verification evidence. Same values as cortexrecords.
type EvidenceKind string

// EvidenceKinds lists every accepted EvidenceKind.
var EvidenceKinds = []EvidenceKind{"none", "supervisor_idle", "supervisor_completed", "lane_completed", "transfer_receipt", "merged_pr", "control_snapshot", "test_run", "person_confirmation"}

// Coverage declares whether the document claims to hold every record of its
// subject. It is a supplied claim, never verified.
type Coverage string

const (
	CoverageComplete Coverage = "complete"
	CoveragePartial  Coverage = "partial"
)

// Coverages lists every accepted Coverage.
var Coverages = []Coverage{CoverageComplete, CoveragePartial}

// OmissionReason says why a known record is absent from the document.
type OmissionReason string

// OmissionReasons lists every accepted OmissionReason.
var OmissionReasons = []OmissionReason{"withheld_private", "out_of_scope", "not_collected", "bound_exceeded"}

// Facet names a record field that may be declared unknown with "incomplete".
type Facet string

const (
	FacetObservedAt Facet = "observedAt"
	FacetProvenance Facet = "provenance"
	FacetValidUntil Facet = "validUntil"
)

// Facets lists every Facet that may be declared incomplete.
var Facets = []Facet{FacetObservedAt, FacetProvenance, FacetValidUntil}

// Standing is the derived reading of one record. Precedence, highest first:
// revoked, superseded, expired, conflict, then the declared status.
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

// ReviewReason is a fixed code explaining why a record needs a reader's review.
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

// RefusalCode is a fixed, privacy-safe refusal code. A refusal rejects the
// whole document; no partial result is returned.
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

// RefusalError carries a fixed Code. RecordID is supplied private text and
// must not be printed without an explicit private mode.
type RefusalError struct {
	Code     RefusalCode
	RecordID string
}

func (e *RefusalError) Error() string {
	if e.RecordID != "" {
		return fmt.Sprintf("cortex reference refused: %s (record %s)", e.Code, e.RecordID)
	}
	return "cortex reference refused: " + string(e.Code)
}

func refuse(code RefusalCode) error { return &RefusalError{Code: code} }

func refuseRecord(code RefusalCode, id string) error {
	return &RefusalError{Code: code, RecordID: id}
}

// Provenance is supplied source attribution. Nothing here is authenticated.
type Provenance struct {
	Kind              ProvenanceKind `json:"kind"`
	SourceRef         string         `json:"sourceRef"`
	RecordedBy        string         `json:"recordedBy,omitempty"`
	VerbatimStatement string         `json:"verbatimStatement,omitempty"`
}

// Verification is optional supplied evidence metadata.
type Verification struct {
	Kind EvidenceKind `json:"kind"`
	Ref  string       `json:"ref,omitempty"`
}

// Record is one validated reference record. A nil pointer or empty list means
// the field was absent; an absent required facet is listed in Incomplete.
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

// Omission declares a known record that the document does not carry.
type Omission struct {
	ID     string         `json:"id"`
	Scope  string         `json:"scope"`
	Kind   Kind           `json:"kind"`
	Reason OmissionReason `json:"reason"`
}

// Document is the validated semantic value of one reference. Two
// representations are semantically equal exactly when they decode to equal
// Document values.
type Document struct {
	ReferenceVersion int        `json:"referenceVersion"`
	Revision         string     `json:"revision"`
	AsOf             time.Time  `json:"asOf"`
	Coverage         Coverage   `json:"coverage"`
	Records          []Record   `json:"records"`
	Omissions        []Omission `json:"omissions,omitempty"`
}

// Evaluated is one record with its derived reading.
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

// ConflictPair names both sides of one declared conflict, in record order.
// Either side may be an omitted record.
type ConflictPair struct {
	First  string `json:"first"`
	Second string `json:"second"`
}

// Result is the derived reading of a valid Document. Omissions are carried
// whole: a consumer that drops one loses information the contract requires.
type Result struct {
	Document         Document       `json:"document"`
	Records          []Evaluated    `json:"records"`
	Conflicts        []ConflictPair `json:"conflicts"`
	Omissions        []Omission     `json:"omissions"`
	RuntimeAuthority string         `json:"runtimeAuthority"`
}
