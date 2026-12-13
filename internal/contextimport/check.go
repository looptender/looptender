package contextimport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/turnaudit"
)

const (
	StatusOK       = "ok"
	StatusRejected = "rejected"

	CoverageTopK      = 3
	CoverageThreshold = 0.3

	ReasonName              = "invalid_name"
	ReasonOverCount         = "over_proposal_cap"
	ReasonTooLarge          = "over_proposal_bytes"
	ReasonOverTotal         = "over_total_bytes"
	ReasonNotOneRecord      = "not_one_record"
	ReasonRefusedKind       = "refused_kind"
	ReasonRefusedProvenance = "refused_provenance"
	ReasonSourceRef         = "source_ref_not_import"
	ReasonMissingVerbatim   = "missing_verbatim_statement"
	ReasonVerbatimTooLong   = "verbatim_statement_over_300_bytes"
	ReasonMissingDate       = "missing_date"
	ReasonNoTrigger         = "obligation_without_trigger"
	ReasonUnknownReference  = "unknown_reference"
	ReasonRejectedBefore    = "rejected_before"
	ReasonRecordPrefix      = "record_"
)

var ProposalName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}\.md$`)

type Proposal struct {
	Name    string
	Content []byte
}

type CheckInput struct {
	Proposals []Proposal
	Memory    []cortexrecall.File
	MemoryIDs map[string]bool
	Rejected  map[string]bool
}

type Summary struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Claim      string   `json:"claim"`
	Words      string   `json:"words,omitempty"`
	Date       string   `json:"date,omitempty"`
	Status     string   `json:"status"`
	Supersedes []string `json:"supersedes,omitempty"`
	Conflicts  []string `json:"conflictsWith,omitempty"`
	FireOn     bool     `json:"fireOn,omitempty"`
}

type Overlap struct {
	Path  string  `json:"path"`
	Share float64 `json:"share"`
}

type Finding struct {
	Name     string    `json:"name"`
	Digest   string    `json:"digest"`
	Status   string    `json:"status"`
	Reasons  []string  `json:"reasons,omitempty"`
	Record   *Summary  `json:"record,omitempty"`
	Overlaps []Overlap `json:"overlaps,omitempty"`
}

type CheckResult struct {
	Version  int       `json:"version"`
	OK       int       `json:"ok"`
	Rejected int       `json:"rejected"`
	Bytes    int       `json:"bytes"`
	Findings []Finding `json:"findings"`
}

func Digest(kind, claim string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + strings.TrimSpace(claim)))
	return hex.EncodeToString(sum[:])[:16]
}

func Check(in CheckInput) CheckResult {
	props := append([]Proposal(nil), in.Proposals...)
	sort.Slice(props, func(i, j int) bool { return props[i].Name < props[j].Name })
	res := CheckResult{Version: Version}
	type parsed struct {
		rec  *cortexrecords.Record
		refs []string
	}
	recs := make([]parsed, len(props))
	findings := make([]Finding, len(props))
	total := 0
	for i, p := range props {
		f := Finding{Name: p.Name}
		reject := func(r string) { f.Reasons = append(f.Reasons, r) }
		switch {
		case !ProposalName.MatchString(p.Name):
			reject(ReasonName)
		case i >= MaxProposals:
			reject(ReasonOverCount)
		case len(p.Content) > MaxProposalBytes:
			reject(ReasonTooLarge)
		case total+len(p.Content) > MaxTotalBytes:
			reject(ReasonOverTotal)
		}
		if len(f.Reasons) == 0 {
			total += len(p.Content)
			f.Reasons = append(f.Reasons, Scan(p.Content)...)
			rec, refs, reasons := validateOne(p)
			f.Reasons = append(f.Reasons, reasons...)
			if rec != nil {
				recs[i] = parsed{rec: rec, refs: refs}
				f.Digest = Digest(string(rec.Kind), rec.Claim)
				f.Record = summarize(rec)
				if in.Rejected[f.Digest] {
					reject(ReasonRejectedBefore)
				}
			}
		}
		findings[i] = f
	}
	ids := map[string]bool{}
	for i, r := range recs {
		if r.rec != nil && len(findings[i].Reasons) == 0 {
			ids[r.rec.ID] = true
		}
	}
	for i, r := range recs {
		if r.rec == nil || len(findings[i].Reasons) != 0 {
			continue
		}
		for _, ref := range r.refs {
			if !ids[ref] && !in.MemoryIDs[ref] {
				findings[i].Reasons = append(findings[i].Reasons, ReasonUnknownReference)
				break
			}
		}
	}
	for i := range findings {
		f := &findings[i]
		f.Reasons = dedupe(f.Reasons)
		if len(f.Reasons) == 0 {
			f.Status = StatusOK
			res.OK++
			if f.Record != nil {
				f.Overlaps = overlaps(in.Memory, f.Record.Claim)
			}
			continue
		}
		f.Status = StatusRejected
		res.Rejected++
	}
	res.Bytes = total
	res.Findings = findings
	return res
}

func overlaps(memory []cortexrecall.File, claim string) []Overlap {
	q := turnaudit.ClaimQuery(claim)
	if q == "" || len(memory) == 0 {
		return nil
	}
	var out []Overlap
	for _, c := range cortexrecall.Coverage(memory, q, CoverageTopK) {
		if c.Share >= CoverageThreshold {
			out = append(out, Overlap{Path: c.Path, Share: c.Share})
		}
	}
	return out
}

func summarize(r *cortexrecords.Record) *Summary {
	s := &Summary{ID: r.ID, Kind: string(r.Kind), Claim: r.Claim, Words: r.Provenance.VerbatimStatement, Status: string(r.Status),
		Supersedes: r.Supersedes, Conflicts: r.ConflictsWith, FireOn: r.FireOn != nil}
	if !r.ObservedAt.IsZero() {
		s.Date = r.ObservedAt.UTC().Format("2006-01-02")
	}
	return s
}

func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var allowedKinds = map[cortexrecords.RecordKind]bool{
	cortexrecords.KindPersonDecision: true, cortexrecords.KindFact: true, cortexrecords.KindWorkArtifact: true, cortexrecords.KindLaneObligation: true,
}

var allowedProvenance = map[cortexrecords.ProvenanceKind]bool{
	cortexrecords.ProvenanceAgentClaim: true, cortexrecords.ProvenanceRecordedPersonStatement: true,
}

func validateOne(p Proposal) (*cortexrecords.Record, []string, []string) {
	blocks := recordBlocks(p.Content)
	if len(blocks) != 1 {
		return nil, nil, []string{ReasonNotOneRecord}
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(blocks[0], &raw) != nil {
		return nil, nil, []string{ReasonRecordPrefix + string(cortexrecords.RefusalMalformedJSON)}
	}
	var refs struct {
		Supersedes    []string `json:"supersedes"`
		ConflictsWith []string `json:"conflictsWith"`
	}
	_ = json.Unmarshal(blocks[0], &refs)
	content := p.Content
	_, hasSupersedes := raw["supersedes"]
	_, hasConflicts := raw["conflictsWith"]
	if hasSupersedes || hasConflicts {
		delete(raw, "supersedes")
		delete(raw, "conflictsWith")
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, nil, []string{ReasonRecordPrefix + string(cortexrecords.RefusalMalformedJSON)}
		}
		if code := strictRefusal(p.Name, p.Content); code != "" {
			return nil, nil, []string{ReasonRecordPrefix + code}
		}
		content = []byte("```cortex-record\n" + string(b) + "\n```\n")
	}
	result, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: p.Name, Content: content}})
	if err != nil {
		return nil, nil, []string{refusalReason(err)}
	}
	if len(result.Records) != 1 {
		return nil, nil, []string{ReasonNotOneRecord}
	}
	rec := result.Records[0].Record
	rec.Supersedes, rec.ConflictsWith = refs.Supersedes, refs.ConflictsWith
	var reasons []string
	if !allowedKinds[rec.Kind] {
		reasons = append(reasons, ReasonRefusedKind)
	}
	if !allowedProvenance[rec.Provenance.Kind] {
		reasons = append(reasons, ReasonRefusedProvenance)
	}
	if !strings.HasPrefix(rec.Provenance.SourceRef, SourcePrefix) {
		reasons = append(reasons, ReasonSourceRef)
	}
	needsWords := rec.Kind == cortexrecords.KindPersonDecision || rec.Provenance.Kind == cortexrecords.ProvenanceRecordedPersonStatement
	if needsWords && strings.TrimSpace(rec.Provenance.VerbatimStatement) == "" {
		reasons = append(reasons, ReasonMissingVerbatim)
	}
	if len(rec.Provenance.VerbatimStatement) > MaxVerbatimBytes {
		reasons = append(reasons, ReasonVerbatimTooLong)
	}
	if rec.ObservedAt.IsZero() {
		reasons = append(reasons, ReasonMissingDate)
	}
	if rec.Kind == cortexrecords.KindLaneObligation && !hasTrigger(rec.FireOn) {
		reasons = append(reasons, ReasonNoTrigger)
	}
	return &rec, append(append([]string(nil), refs.Supersedes...), refs.ConflictsWith...), reasons
}

func strictRefusal(name string, content []byte) string {
	_, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: name, Content: content}})
	var r *cortexrecords.RefusalError
	if err == nil || !errors.As(err, &r) {
		return ""
	}
	switch r.Code {
	case cortexrecords.RefusalDanglingReference, cortexrecords.RefusalInvalidScope:
		return ""
	}
	return string(r.Code)
}

func hasTrigger(f *cortexrecords.FireOn) bool {
	return f != nil && (f.Wake || len(f.Paths) > 0 || len(f.Commands) > 0)
}

func refusalReason(err error) string {
	var r *cortexrecords.RefusalError
	if errors.As(err, &r) {
		return ReasonRecordPrefix + string(r.Code)
	}
	return ReasonRecordPrefix + "invalid"
}

func recordBlocks(content []byte) [][]byte {
	var out [][]byte
	lines := bytes.Split(content, []byte("\n"))
	in := false
	var cur [][]byte
	for _, l := range lines {
		t := bytes.TrimRight(l, "\r")
		switch {
		case !in && bytes.Equal(bytes.TrimSpace(t), []byte("```cortex-record")):
			in, cur = true, nil
		case in && bytes.Equal(bytes.TrimSpace(t), []byte("```")):
			in = false
			out = append(out, bytes.Join(cur, []byte("\n")))
		case in:
			cur = append(cur, t)
		}
	}
	if in {
		return nil
	}
	return out
}
