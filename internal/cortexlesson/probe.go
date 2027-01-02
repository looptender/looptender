package cortexlesson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const (
	Version          = 1
	ProbesVersion    = 1
	DefaultTopK      = 3
	MaxTopK          = 10
	MinProbes        = 2
	MaxProbes        = 8
	MaxClaimBytes    = 200
	MaxDescBytes     = 160
	MaxBodyBytes     = 1500
	MaxProbesBytes   = 16 << 10
	MaxCandidateSize = 64 << 10
	leadingTerms     = 8
	minTriggerRunes  = 4
	trustBoundary    = "read-only findability check of a proposed lesson against recall's ranking; says nothing about whether an agent searches, reads or follows it; grants no permission, approval or release"
)

const (
	CodePositiveMissed    = "positive_probe_missed"
	CodeNegativeMatched   = "negative_probe_matched"
	CodeNegativeRate      = "negative_probe_rate"
	CodeScanIncomplete    = "scan_incomplete"
	CodeTriggerNotLeading = "trigger_not_leading"
	CodeAppliesTooBroad   = "applies_to_too_broad"
	CodeBoundExceeded     = "bound_exceeded"
)

var (
	ErrProbesInvalid    = errors.New("probes_invalid")
	ErrCandidateInvalid = errors.New("candidate_invalid")
	ErrKindNotAllowed   = errors.New("kind_not_allowed")
	ErrNameInUse        = errors.New("name_in_use")
)

type Probes struct {
	V        int      `json:"v"`
	Positive []string `json:"positive"`
	Negative []string `json:"negative"`
	TopK     int      `json:"topK,omitempty"`
}

type ProbeResult struct {
	Query string   `json:"query"`
	Rank  int      `json:"rank"`
	Above []string `json:"rankedAbove,omitempty"`
	Pass  bool     `json:"pass"`
}

type Result struct {
	Version       int           `json:"probeVersion"`
	TrustBoundary string        `json:"trustBoundary"`
	Candidate     string        `json:"candidate"`
	RecordID      string        `json:"recordId"`
	TopK          int           `json:"topK"`
	Pass          bool          `json:"pass"`
	Code          string        `json:"code,omitempty"`
	Failed        []string      `json:"failed,omitempty"`
	Positive      []ProbeResult `json:"positive"`
	Negative      []ProbeResult `json:"negative"`
	ScannedFiles  int           `json:"scannedFiles"`
	Incomplete    string        `json:"incomplete,omitempty"`
}

type Candidate struct {
	Name    string
	Content []byte
}

func ParseProbes(raw []byte) (Probes, error) {
	var p Probes
	if len(raw) > MaxProbesBytes || !utf8.Valid(raw) {
		return p, ErrProbesInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil {
		return p, ErrProbesInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return p, ErrProbesInvalid
	}
	if p.TopK == 0 {
		p.TopK = DefaultTopK
	}
	if p.V != ProbesVersion || p.TopK < 1 || p.TopK > MaxTopK || !probeSetValid(p.Positive) || !probeSetValid(p.Negative) {
		return p, ErrProbesInvalid
	}
	return p, nil
}

func probeSetValid(qs []string) bool {
	if len(qs) < MinProbes || len(qs) > MaxProbes {
		return false
	}
	for _, q := range qs {
		if len(q) > cortexrecall.MaxQueryBytes || len(cortexrecall.Terms(q)) == 0 {
			return false
		}
	}
	return true
}

func Probe(memory []cortexrecall.File, acq cortexrecall.Acquisition, c Candidate, p Probes) (Result, error) {
	rec, err := candidateRecord(c)
	if err != nil {
		return Result{}, err
	}
	path := c.Name + ".md"
	for _, f := range memory {
		if f.Path == path {
			return Result{}, ErrNameInUse
		}
	}
	files := append(slices.Clone(memory), cortexrecall.File{Path: path, Content: c.Content})
	res := Result{Version: Version, TrustBoundary: trustBoundary, Candidate: path, RecordID: rec.ID, TopK: p.TopK, ScannedFiles: len(memory), Incomplete: acq.Incomplete}
	var failed []string
	fail := func(code string) {
		if !slices.Contains(failed, code) {
			failed = append(failed, code)
		}
	}
	if acq.Incomplete != "" {
		fail(CodeScanIncomplete)
	}
	if boundExceeded(rec, c.Content) {
		fail(CodeBoundExceeded)
	}
	if ProjectWide(rec.AppliesTo) {
		fail(CodeAppliesTooBroad)
	}
	for _, q := range p.Positive {
		r := rankOf(files, path, q, p.TopK)
		r.Pass = r.Rank > 0 && r.Rank <= p.TopK
		if !r.Pass {
			fail(CodePositiveMissed)
		}
		res.Positive = append(res.Positive, r)
	}
	inTopK := 0
	for _, q := range p.Negative {
		r := rankOf(files, path, q, p.TopK)
		r.Pass = r.Rank != 1
		if !r.Pass {
			fail(CodeNegativeMatched)
		}
		if r.Rank > 0 && r.Rank <= p.TopK {
			inTopK++
		}
		res.Negative = append(res.Negative, r)
	}
	if inTopK*2 > len(p.Negative) {
		fail(CodeNegativeRate)
	}
	if !triggerLeads(rec.Claim, p.Positive) {
		fail(CodeTriggerNotLeading)
	}
	res.Failed = failed
	res.Pass = len(failed) == 0
	if !res.Pass {
		res.Code = failed[0]
	}
	return res, nil
}

func candidateRecord(c Candidate) (cortexrecords.Record, error) {
	if len(c.Content) > MaxCandidateSize {
		return cortexrecords.Record{}, ErrCandidateInvalid
	}
	ev, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: c.Name + ".md", Content: c.Content}})
	if err != nil || len(ev.Records) != 1 {
		return cortexrecords.Record{}, ErrCandidateInvalid
	}
	rec := ev.Records[0].Record
	if rec.Kind != cortexrecords.KindPersonDecision && rec.Kind != cortexrecords.KindFact {
		return rec, ErrKindNotAllowed
	}
	if rec.Provenance.Kind == cortexrecords.ProvenanceControlReference {
		return rec, ErrKindNotAllowed
	}
	return rec, nil
}

func boundExceeded(rec cortexrecords.Record, content []byte) bool {
	desc, body := cortexrecall.SplitFrontMatter(content)
	return len(rec.Claim) > MaxClaimBytes || len(desc) > MaxDescBytes || len(withoutRecordBlocks(body)) > MaxBodyBytes
}

func withoutRecordBlocks(body string) string {
	var keep []string
	inBlock := false
	for _, line := range strings.Split(body, "\n") {
		switch {
		case !inBlock && line == "```cortex-record":
			inBlock = true
		case inBlock && line == "```":
			inBlock = false
		case !inBlock:
			keep = append(keep, line)
		}
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

func ProjectWide(applies []string) bool {
	for _, a := range applies {
		if prefix, ok := strings.CutSuffix(a, "/*"); ok && !strings.Contains(prefix, "/") {
			return true
		}
	}
	return false
}

func rankOf(files []cortexrecall.File, path, query string, topK int) ProbeResult {
	r := ProbeResult{Query: query}
	ranked := cortexrecall.Rank(files, query)
	i := slices.Index(ranked, path)
	if i < 0 {
		return r
	}
	r.Rank = i + 1
	if i > 0 {
		r.Above = ranked[:min(i, topK)]
	}
	return r
}

func triggerLeads(claim string, positives []string) bool {
	want := map[string]bool{}
	for _, q := range positives {
		for _, t := range cortexrecall.Terms(q) {
			if utf8.RuneCountInString(t) >= minTriggerRunes {
				want[t] = true
			}
		}
	}
	lead := cortexrecall.Terms(claim)
	if len(lead) > leadingTerms {
		lead = lead[:leadingTerms]
	}
	for _, t := range lead {
		if want[t] {
			return true
		}
	}
	return false
}
