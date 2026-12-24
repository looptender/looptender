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
	ReasonSourceMismatch    = "source_ref_mismatch"
	ReasonMissingVerbatim   = "missing_verbatim_statement"
	ReasonVerbatimTooLong   = "verbatim_statement_over_300_bytes"
	ReasonMissingDate       = "missing_date"
	ReasonNoTrigger         = "obligation_without_trigger"
	ReasonUnknownReference  = "unknown_reference"
	ReasonRejectedBefore    = "rejected_before"
	ReasonOutsideRecord     = "content_outside_record"
	ReasonRefusedStatus     = "refused_status"
	ReasonNoSuccessor       = "superseded_without_successor"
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
	Records   []cortexrecords.MarkdownFile
	MemoryIDs map[string]bool
	Read      MemoryRead
	Rejected  map[string]bool
	SourceRef string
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
	Content  string    `json:"content,omitempty"`
	Status   string    `json:"status"`
	Reasons  []string  `json:"reasons,omitempty"`
	Record   *Summary  `json:"record,omitempty"`
	Overlaps []Overlap `json:"overlaps,omitempty"`
	Group    []string  `json:"group,omitempty"`
	Rendered []byte    `json:"-"`
}

type CheckResult struct {
	Version  int            `json:"version"`
	OK       int            `json:"ok"`
	Rejected int            `json:"rejected"`
	Bytes    int            `json:"bytes"`
	Findings []Finding      `json:"findings"`
	Unread   []MemoryUnread `json:"unread,omitempty"`
}

func Digest(kind, claim string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + strings.TrimSpace(claim)))
	return hex.EncodeToString(sum[:])[:16]
}

func ContentDigest(rendered []byte) string {
	sum := sha256.Sum256(rendered)
	return hex.EncodeToString(sum[:])[:16]
}

func Render(rec cortexrecords.Record) ([]byte, error) {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	return []byte("```cortex-record\n" + string(b) + "\n```\n"), nil
}

func Check(in CheckInput) CheckResult {
	props := append([]Proposal(nil), in.Proposals...)
	sort.Slice(props, func(i, j int) bool { return props[i].Name < props[j].Name })
	res := CheckResult{Version: Version, Unread: in.Read.Describe()}
	recs := make([]*cortexrecords.Record, len(props))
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
			rec, decoded, reasons := validateOne(p, in.SourceRef)
			f.Reasons = append(f.Reasons, ScanText(decoded)...)
			f.Reasons = append(f.Reasons, reasons...)
			if rec != nil {
				recs[i] = rec
				f.Digest = Digest(string(rec.Kind), rec.Claim)
				if in.Rejected[f.Digest] {
					reject(ReasonRejectedBefore)
				}
			}
		}
		findings[i] = f
	}
	checkRun(in, recs, findings)
	for i := range findings {
		f := &findings[i]
		f.Reasons = dedupe(f.Reasons)
		if len(f.Reasons) == 0 && recs[i] != nil {
			rendered, err := Render(*recs[i])
			if err != nil {
				f.Reasons = []string{ReasonRecordPrefix + string(cortexrecords.RefusalMalformedJSON)}
			} else {
				f.Rendered, f.Content = rendered, ContentDigest(rendered)
			}
		}
		if len(f.Reasons) == 0 {
			f.Status = StatusOK
			res.OK++
			f.Record = summarize(recs[i])
			f.Overlaps = overlaps(in.Memory, recs[i].Claim)
			continue
		}
		f.Status = StatusRejected
		f.Group = nil
		res.Rejected++
	}
	res.Bytes = total
	res.Findings = findings
	return res
}

func checkRun(in CheckInput, recs []*cortexrecords.Record, findings []Finding) {
	ok := func(i int) bool { return recs[i] != nil && len(findings[i].Reasons) == 0 }
	for changed := true; changed; {
		changed = false
		byID := map[string]int{}
		superseded := map[string]bool{}
		for i := range recs {
			if ok(i) {
				byID[recs[i].ID] = i
				for _, id := range recs[i].Supersedes {
					superseded[id] = true
				}
			}
		}
		for i := range recs {
			if !ok(i) {
				continue
			}
			for _, ref := range append(append([]string(nil), recs[i].Supersedes...), recs[i].ConflictsWith...) {
				if _, inRun := byID[ref]; !inRun && !in.MemoryIDs[ref] {
					findings[i].Reasons = append(findings[i].Reasons, ReasonUnknownReference)
					changed = true
					break
				}
			}
			if ok(i) && recs[i].Status == cortexrecords.StatusSuperseded && !superseded[recs[i].ID] {
				findings[i].Reasons = append(findings[i].Reasons, ReasonNoSuccessor)
				changed = true
			}
		}
		if changed {
			continue
		}
		if code, id := evaluateTogether(in.Records, recs, findings); code != "" {
			i, found := byID[id]
			if !found {
				for j := range recs {
					if ok(j) {
						findings[j].Reasons = append(findings[j].Reasons, ReasonRecordPrefix+code)
					}
				}
				return
			}
			findings[i].Reasons = append(findings[i].Reasons, ReasonRecordPrefix+code)
			changed = true
		}
	}
	groupFindings(recs, findings)
}

func evaluateTogether(memory []cortexrecords.MarkdownFile, recs []*cortexrecords.Record, findings []Finding) (string, string) {
	files := append([]cortexrecords.MarkdownFile(nil), memory...)
	if _, err := cortexrecords.Evaluate(files); err != nil {
		return "", ""
	}
	any := false
	for i, r := range recs {
		if r == nil || len(findings[i].Reasons) != 0 {
			continue
		}
		rendered, err := Render(*r)
		if err != nil {
			return string(cortexrecords.RefusalMalformedJSON), r.ID
		}
		files = append(files, cortexrecords.MarkdownFile{RelativePath: "import-proposals/" + findings[i].Name, Content: rendered})
		any = true
	}
	if !any {
		return "", ""
	}
	_, err := cortexrecords.Evaluate(files)
	var refusal *cortexrecords.RefusalError
	if err == nil {
		return "", ""
	}
	if errors.As(err, &refusal) {
		if refusal.Code == cortexrecords.RefusalInputBound || refusal.Code == cortexrecords.RefusalRecordBound {
			return "", ""
		}
		return string(refusal.Code), refusal.RecordID
	}
	return "invalid", ""
}

func groupFindings(recs []*cortexrecords.Record, findings []Finding) {
	parent := make([]int, len(recs))
	for i := range parent {
		parent[i] = i
	}
	var root func(int) int
	root = func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}
	byID := map[string]int{}
	for i, r := range recs {
		if r != nil && len(findings[i].Reasons) == 0 {
			byID[r.ID] = i
		}
	}
	for i, r := range recs {
		if r == nil || len(findings[i].Reasons) != 0 {
			continue
		}
		for _, ref := range append(append([]string(nil), r.Supersedes...), r.ConflictsWith...) {
			if j, found := byID[ref]; found {
				parent[root(i)] = root(j)
			}
		}
	}
	members := map[int][]string{}
	for _, i := range byID {
		members[root(i)] = append(members[root(i)], findings[i].Name)
	}
	for _, i := range byID {
		if g := members[root(i)]; len(g) > 1 {
			sort.Strings(g)
			findings[i].Group = g
		}
	}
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

func validateOne(p Proposal, source string) (*cortexrecords.Record, string, []string) {
	block, ok := onlyRecordBlock(p.Content)
	if !ok {
		if len(recordBlocks(p.Content)) == 1 {
			return nil, "", []string{ReasonOutsideRecord}
		}
		return nil, "", []string{ReasonNotOneRecord}
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(block, &raw) != nil {
		return nil, "", []string{ReasonRecordPrefix + string(cortexrecords.RefusalMalformedJSON)}
	}
	var decodedValue any
	_ = json.Unmarshal(block, &decodedValue)
	decoded := strings.Join(stringValues(decodedValue, nil), "\n")
	var refs struct {
		Supersedes    []string                   `json:"supersedes"`
		ConflictsWith []string                   `json:"conflictsWith"`
		Status        cortexrecords.RecordStatus `json:"status"`
	}
	_ = json.Unmarshal(block, &refs)
	if refs.Status != cortexrecords.StatusActive && refs.Status != cortexrecords.StatusSuperseded {
		return nil, decoded, []string{ReasonRefusedStatus}
	}
	delete(raw, "supersedes")
	delete(raw, "conflictsWith")
	raw["status"] = json.RawMessage(`"active"`)
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, decoded, []string{ReasonRecordPrefix + string(cortexrecords.RefusalMalformedJSON)}
	}
	if code := strictRefusal(p.Name, p.Content); code != "" {
		return nil, decoded, []string{ReasonRecordPrefix + code}
	}
	content := []byte("```cortex-record\n" + string(b) + "\n```\n")
	result, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: p.Name, Content: content}})
	if err != nil {
		return nil, decoded, []string{refusalReason(err)}
	}
	if len(result.Records) != 1 {
		return nil, decoded, []string{ReasonNotOneRecord}
	}
	rec := result.Records[0].Record
	rec.Supersedes, rec.ConflictsWith, rec.Status = refs.Supersedes, refs.ConflictsWith, refs.Status
	var reasons []string
	if !allowedKinds[rec.Kind] {
		reasons = append(reasons, ReasonRefusedKind)
	}
	if !allowedProvenance[rec.Provenance.Kind] {
		reasons = append(reasons, ReasonRefusedProvenance)
	}
	if !strings.HasPrefix(rec.Provenance.SourceRef, SourcePrefix) {
		reasons = append(reasons, ReasonSourceRef)
	} else if source == "" || rec.Provenance.SourceRef != source {
		reasons = append(reasons, ReasonSourceMismatch)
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
	return &rec, decoded, reasons
}

func onlyRecordBlock(content []byte) ([]byte, bool) {
	t := strings.TrimSpace(strings.ReplaceAll(string(content), "\r\n", "\n"))
	const open, closing = "```cortex-record\n", "\n```"
	if !strings.HasPrefix(t, open) || !strings.HasSuffix(t, closing) {
		return nil, false
	}
	body := t[len(open) : len(t)-len(closing)]
	if strings.Contains(body, "```") {
		return nil, false
	}
	return []byte(body), true
}

func stringValues(v any, out []string) []string {
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, k)
			out = stringValues(x[k], out)
		}
	case []any:
		for _, e := range x {
			out = stringValues(e, out)
		}
	}
	return out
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
