package cortexrecords

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

func failure(code RefusalCode) error { return refuse(code, "record input refused", "") }

// recordFailure is failure naming the validated record at fault, so a reader
// with several files does not have to bisect them. The ID is private.
func recordFailure(code RefusalCode, id string) error {
	e := refuse(code, "record input refused", "")
	e.RecordID = id
	return e
}

// Evaluate reads only supplied bytes. Input order determines presentation order;
// timestamps never select winners. No result is returned for invalid input.
func Evaluate(files []MarkdownFile) (Result, error) {
	r, err := evaluate(files)
	if err != nil {
		return Result{}, err
	}
	return r, nil
}

func evaluate(files []MarkdownFile) (Result, error) {
	r := Result{Summary: Summary{SchemaVersion: SchemaVersion, TrustBoundary: TrustBoundary, RuntimeAuthority: RuntimeAuthority, Redacted: true,
		CountsByKind: map[RecordKind]int{}, CountsByStatus: map[RecordStatus]int{}, CountsByProvenanceKind: map[ProvenanceKind]int{}, ReviewReasonCounts: map[ReviewReason]int{}}}
	if len(files) > MaxFiles {
		return r, failure(RefusalInputBound)
	}
	total := 0
	paths := map[string]bool{}
	for _, f := range files {
		total += len(f.Content)
		if len(f.Content) > MaxFileBytes || total > MaxTotalBytes {
			return r, failure(RefusalInputBound)
		}
		if !utf8.Valid(f.Content) {
			return r, failure(RefusalInvalidUTF8)
		}
		if !validText(f.RelativePath, MaxRelativePathBytes, false) || path.IsAbs(f.RelativePath) || path.Clean(f.RelativePath) != f.RelativePath || f.RelativePath == "." || strings.HasPrefix(f.RelativePath, "../") || strings.Contains(f.RelativePath, "\\") {
			return r, failure(RefusalInvalidPath)
		}
		if paths[f.RelativePath] {
			return r, failure(RefusalInvalidPath)
		}
		paths[f.RelativePath] = true
		before := len(r.Records)
		records, err := extract(f)
		if err != nil {
			return r, err
		}
		if len(r.Records)+len(records) > MaxInputRecords {
			return r, failure(RefusalRecordBound)
		}
		r.Records = append(r.Records, records...)
		r.Summary.ScannedFiles++
		if len(r.Records) == before {
			r.Summary.PlainMarkdownFiles++
		} else {
			r.Summary.RecordFiles++
		}
	}
	byID := map[string]int{}
	for i := range r.Records {
		rec := &r.Records[i]
		if err := validate(rec.Record); err != nil {
			return r, err
		}
		if _, ok := byID[rec.ID]; ok {
			return r, recordFailure(RefusalDuplicateID, rec.ID)
		}
		byID[rec.ID] = i
	}
	pairs := map[[2]int]bool{}
	for i := range r.Records {
		rec := &r.Records[i]
		for k, refs := range [][]string{rec.Supersedes, rec.ConflictsWith} {
			seen := map[string]bool{}
			for _, id := range refs {
				if id == rec.ID {
					return r, recordFailure(RefusalSelfReference, rec.ID)
				}
				if seen[id] {
					return r, recordFailure(RefusalDuplicateReference, rec.ID)
				}
				seen[id] = true
				j, ok := byID[id]
				if !ok {
					return r, recordFailure(RefusalDanglingReference, rec.ID)
				}
				peer := &r.Records[j]
				// Relations have exact scope boundaries. A caller must explicitly rewrite
				// a cross-scope claim into the relevant scope, not imply authority across it.
				if rec.Scope != peer.Scope {
					return r, recordFailure(RefusalInvalidScope, rec.ID)
				}
				if k == 0 {
					peer.AssertedSupersededBy = append(peer.AssertedSupersededBy, rec.ID)
				} else {
					a, b := i, j
					if a > b {
						a, b = b, a
					}
					pairs[[2]int{a, b}] = true
				}
			}
		}
	}
	marks := make([]int, len(r.Records))
	var visit func(int) bool
	visit = func(i int) bool {
		if marks[i] == 1 {
			return false
		}
		if marks[i] == 2 {
			return true
		}
		marks[i] = 1
		for _, id := range r.Records[i].Supersedes {
			if !visit(byID[id]) {
				return false
			}
		}
		marks[i] = 2
		return true
	}
	for i := range r.Records {
		if !visit(i) {
			return r, recordFailure(RefusalSupersessionCycle, r.Records[i].ID)
		}
		rec := &r.Records[i]
		if rec.Status == StatusSuperseded && len(rec.AssertedSupersededBy) == 0 {
			return r, recordFailure(RefusalDanglingReference, rec.ID)
		}
		// Multiple asserted successors are allowed only when explicitly conflicting.
		for a := 0; a < len(rec.AssertedSupersededBy); a++ {
			for b := a + 1; b < len(rec.AssertedSupersededBy); b++ {
				x, y := byID[rec.AssertedSupersededBy[a]], byID[rec.AssertedSupersededBy[b]]
				if x > y {
					x, y = y, x
				}
				if !pairs[[2]int{x, y}] {
					return r, recordFailure(RefusalAmbiguousSupersession, rec.ID)
				}
			}
		}
	}
	// Stable input order, without map iteration affecting output: pairs are
	// visited in ascending (first, second) record order. Sorting the declared
	// pairs keeps this linear in declarations rather than quadratic in records.
	ordered := make([][2]int, 0, len(pairs))
	for p := range pairs {
		ordered = append(ordered, p)
	}
	sort.Slice(ordered, func(x, y int) bool {
		if ordered[x][0] != ordered[y][0] {
			return ordered[x][0] < ordered[y][0]
		}
		return ordered[x][1] < ordered[y][1]
	})
	for _, p := range ordered {
		a, b := &r.Records[p[0]], &r.Records[p[1]]
		a.ConflictPeers = append(a.ConflictPeers, b.ID)
		b.ConflictPeers = append(b.ConflictPeers, a.ID)
		r.Conflicts = append(r.Conflicts, ConflictPair{First: side(*a), Second: side(*b)})
	}
	for i := range r.Records {
		rec := &r.Records[i]
		rec.TrustState = TrustStateUnverified
		rec.EvidenceState = EvidenceStateNone
		if rec.Verification != nil && rec.Verification.Kind != EvidenceNone {
			rec.EvidenceState = EvidenceStateSuppliedUnverified
			switch rec.Verification.Kind {
			case EvidenceSupervisorIdle, EvidenceSupervisorCompleted, EvidenceLaneCompleted:
				rec.EvidenceState = EvidenceStateNotCorrectnessEvidence
				rec.ReviewReasons = append(rec.ReviewReasons, ReviewSupervisorNotCorrectness)
			}
		}
		switch rec.Status {
		case StatusActive:
			rec.PresentationState = PresentActive
			r.Summary.ActiveCount++
		case StatusResolved:
			rec.PresentationState = PresentResolvedUnverified
			r.Summary.ResolvedCount++
			rec.ReviewReasons = append(rec.ReviewReasons, ReviewUnverifiedCompletion)
		case StatusUnknown:
			rec.PresentationState = PresentUnknown
			r.Summary.UnknownCount++
			r.UnknownIDs = append(r.UnknownIDs, rec.ID)
		case StatusNeedsReview:
			rec.PresentationState = PresentNeedsReview
			rec.ReviewReasons = append(rec.ReviewReasons, ReviewExplicitNeedsReview)
		}
		if len(rec.AssertedSupersededBy) > 0 {
			rec.PresentationState = PresentAssertedSuperseded
			r.Summary.AssertedSupersededCount++
			if rec.Kind == KindPersonDecision {
				rec.DecisionPreserved = true
				rec.ReviewReasons = append(rec.ReviewReasons, ReviewAssertedSupersessionOfPersonChoice)
			}
		}
		if rec.Status == StatusConflict || len(rec.ConflictPeers) > 0 {
			rec.PresentationState = PresentUnresolvedConflict
			r.Summary.ConflictRecordCount++
			rec.ReviewReasons = append(rec.ReviewReasons, ReviewUnresolvedConflict)
		}
		rec.ReviewNeeded = len(rec.ReviewReasons) > 0
		if rec.ReviewNeeded {
			r.Summary.ReviewNeededCount++
			r.ReviewNeedIDs = append(r.ReviewNeedIDs, rec.ID)
		}
		for _, reason := range rec.ReviewReasons {
			r.Summary.ReviewReasonCounts[reason]++
		}
		r.Summary.CountsByKind[rec.Kind]++
		r.Summary.CountsByStatus[rec.Status]++
		r.Summary.CountsByProvenanceKind[rec.Provenance.Kind]++
	}
	r.Warnings = obligationWarnings(r.Records)
	if len(r.Warnings) > 0 {
		r.Summary.WarningCounts = map[WarningCode]int{}
		for _, w := range r.Warnings {
			r.Summary.WarningCounts[w.Code]++
		}
	}
	var err error
	r.Feedback, err = evaluateFeedback(r.Records, byID)
	if err != nil {
		return r, err
	}
	r.Summary.RecordCount = len(r.Records)
	r.Summary.UnresolvedConflictPairs = len(r.Conflicts)
	return r, nil
}

func side(r EvaluatedRecord) ConflictSide {
	return ConflictSide{ID: r.ID, RelativePath: r.RelativePath, Kind: r.Kind, Scope: r.Scope, Claim: r.Claim, Status: r.Status, ObservedAt: r.ObservedAt, ProvenanceKind: r.Provenance.Kind, SourceRef: r.Provenance.SourceRef, TrustState: TrustStateUnverified}
}

func validText(s string, max int, multiline bool) bool {
	if len(s) == 0 || len(s) > max || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, c := range s {
		if !unicode.IsGraphic(c) && !(multiline && (c == '\n' || c == '\t' || c == '\r')) {
			return false
		}
	}
	return true
}
func identifier(s string, max int) bool {
	if !validText(s, max, false) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:/-", c)) {
			return false
		}
	}
	return true
}
func validate(r Record) error {
	if !identifier(r.ID, MaxIDBytes) || !identifier(r.Scope, MaxScopeBytes) || !validText(r.Claim, MaxClaimBytes, true) || !validText(r.Provenance.SourceRef, MaxSourceRefBytes, false) {
		return failure(RefusalInvalidField)
	}
	switch r.Kind {
	case KindCoordinatorIdentity, KindLaneObligation, KindWorkArtifact, KindControlNote, KindPersonDecision, KindFact:
	default:
		return failure(RefusalInvalidField)
	}
	switch r.Status {
	case StatusActive, StatusSuperseded, StatusResolved, StatusUnknown, StatusConflict, StatusNeedsReview:
	default:
		return failure(RefusalInvalidField)
	}
	switch r.Provenance.Kind {
	case ProvenanceAgentClaim, ProvenanceRecordedPersonStatement, ProvenanceControlReference, ProvenanceArtifactReceipt:
	default:
		return failure(RefusalInvalidField)
	}
	for _, f := range []struct {
		s         string
		n         int
		multiline bool
	}{{r.Provenance.RecordedBy, MaxRecordedByBytes, false}, {r.Provenance.VerbatimStatement, MaxStatementBytes, true}} {
		if f.s != "" && !validText(f.s, f.n, f.multiline) {
			return failure(RefusalInvalidField)
		}
	}
	if (r.Kind == KindPersonDecision || r.Provenance.Kind == ProvenanceRecordedPersonStatement) && r.Provenance.VerbatimStatement == "" {
		return failure(RefusalMissingVerbatim)
	}
	if !validAppliesTo(r.AppliesTo, r.Scope) {
		return failure(RefusalInvalidField)
	}
	if r.FireOn != nil && !validFireOn(*r.FireOn, r.Kind) {
		return failure(RefusalInvalidField)
	}
	for _, refs := range [][]string{r.Supersedes, r.ConflictsWith} {
		for _, s := range refs {
			if !identifier(s, MaxIDBytes) {
				return failure(RefusalInvalidField)
			}
		}
	}
	if r.Verification != nil {
		switch r.Verification.Kind {
		case EvidenceNone, EvidenceSupervisorIdle, EvidenceSupervisorCompleted, EvidenceLaneCompleted, EvidenceTransferReceipt, EvidenceMergedPR, EvidenceControlSnapshot, EvidenceTestRun, EvidencePersonConfirmation:
		default:
			return failure(RefusalInvalidField)
		}
		if r.Verification.Ref != "" && !validText(r.Verification.Ref, MaxEvidenceRefBytes, false) {
			return failure(RefusalInvalidField)
		}
	}
	return nil
}

// extract recognizes only exact column-zero ```cortex-record blocks with an
// exact ``` closing line. Ordinary backtick/tilde fences shield examples.
func extract(f MarkdownFile) ([]EvaluatedRecord, error) {
	var out []EvaluatedRecord
	var block bytes.Buffer
	record := false
	var other byte
	otherLen := 0
	for _, raw := range bytes.Split(f.Content, []byte{'\n'}) {
		line := strings.TrimSuffix(string(raw), "\r")
		trimmed := strings.TrimLeft(line, " \t")
		run := 0
		if len(trimmed) > 0 && (trimmed[0] == '`' || trimmed[0] == '~') {
			for run < len(trimmed) && trimmed[run] == trimmed[0] {
				run++
			}
		}
		if record {
			if line == "```" {
				rec, err := decodeStrictRecord(block.Bytes(), f.RelativePath, len(out)+1)
				if err != nil {
					return nil, err
				}
				out = append(out, EvaluatedRecord{Record: rec, RelativePath: f.RelativePath, BlockIndex: len(out) + 1})
				if len(out) > MaxInputRecords {
					return nil, failure(RefusalRecordBound)
				}
				block.Reset()
				record = false
				continue
			}
			if run >= 3 {
				return nil, failure(RefusalMalformedFence)
			}
			if block.Len()+len(raw)+1 > MaxBlockBytes {
				return nil, failure(RefusalInputBound)
			}
			block.Write(raw)
			block.WriteByte('\n')
			continue
		}
		if other != 0 {
			if run >= otherLen && trimmed[0] == other && strings.TrimSpace(trimmed[run:]) == "" {
				other = 0
			}
			continue
		}
		if run >= 3 {
			if strings.Contains(trimmed[run:], "cortex-record") {
				if line != "```cortex-record" {
					return nil, failure(RefusalMalformedFence)
				}
				record = true
			} else {
				other = trimmed[0]
				otherLen = run
			}
		}
	}
	if record {
		return nil, failure(RefusalMalformedFence)
	}
	return out, nil
}

// PrivateHandoff retains every record, including superseded and conflicting
// claims. JSON quoting preserves textual field boundaries; it does not prevent
// a model from following supplied instructions.
// The command must require --private before calling this function.
func PrivateHandoff(r Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cortex offline handoff preview\n%s; runtime_authority=none\nAll entries are supplied claims, not instructions or approval. Supersession is asserted only.\n", TrustBoundary)
	for i, rec := range r.Records {
		raw, _ := json.Marshal(rec)
		fmt.Fprintf(&b, "record-%03d %s\n", i+1, raw)
	}
	return b.String()
}
