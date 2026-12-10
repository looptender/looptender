package cortexrecords

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	RefusalInvalidCue          RefusalCode = "invalid_cue"
	RefusalUnknownObligation   RefusalCode = "unknown_obligation"
	RefusalObligationNotOpen   RefusalCode = "obligation_not_open"
	RefusalPersonStatement     RefusalCode = "person_statement_required"
	RefusalSuccessorID         RefusalCode = "successor_id_unavailable"
	RefusalInvalidResolution   RefusalCode = "invalid_resolution"
	MaxCuePathBytes                        = 1024
	MaxCueCommandBytes                     = 64 << 10
	MaxDueScopes                           = 16
	successorResolvedSuffix                = "-resolved"
	successorNeedsReviewSuffix             = "-escalated"
)

func openObligation(rec EvaluatedRecord) bool { return openOmission(rec) }

type DueRequest struct {
	Wake     bool
	Path     string
	Command  string
	Scopes   []string
	Deferred map[string]bool
	Now      time.Time
}

type DueItem struct {
	ID         string       `json:"id"`
	Kind       RecordKind   `json:"kind"`
	Scope      string       `json:"scope"`
	Status     RecordStatus `json:"status"`
	ObservedAt time.Time    `json:"observedAt"`
	Claim      string       `json:"claim"`
	Matched    string       `json:"matched"`
}

type DueResult struct {
	Items          []DueItem `json:"items"`
	DeferredHidden int       `json:"deferredHidden"`
	NotYetDue      int       `json:"notYetDue"`
}

func Due(files []MarkdownFile, req DueRequest) (DueResult, error) {
	cues := 0
	for _, set := range []bool{req.Wake, req.Path != "", req.Command != ""} {
		if set {
			cues++
		}
	}
	if cues != 1 || len(req.Scopes) > MaxDueScopes {
		return DueResult{}, failure(RefusalInvalidCue)
	}
	selected := map[string]bool{}
	for _, s := range req.Scopes {
		if !identifier(s, MaxScopeBytes) || selected[s] {
			return DueResult{}, failure(RefusalInvalidCue)
		}
		selected[s] = true
	}
	var tokens []string
	cleanPath := ""
	switch {
	case req.Path != "":
		p := strings.TrimPrefix(req.Path, "./")
		if len(req.Path) > MaxCuePathBytes || !validText(p, MaxCuePathBytes, false) || strings.Contains(p, "\\") || path.IsAbs(p) {
			return DueResult{}, failure(RefusalInvalidCue)
		}
		cleanPath = path.Clean(p)
		if cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, "../") {
			return DueResult{}, failure(RefusalInvalidCue)
		}
	case req.Command != "":
		if len(req.Command) > MaxCueCommandBytes {
			return DueResult{}, failure(RefusalInvalidCue)
		}
		tokens = strings.Fields(req.Command)
		if len(tokens) == 0 {
			return DueResult{}, failure(RefusalInvalidCue)
		}
	}
	result, err := Evaluate(files)
	if err != nil {
		return DueResult{}, err
	}
	out := DueResult{Items: []DueItem{}}
	for _, rec := range result.Records {
		if rec.FireOn == nil || !openObligation(rec) || !inScopes(rec, selected) {
			continue
		}
		matched := ""
		switch {
		case req.Wake:
			if rec.FireOn.Wake {
				matched = "wake"
			}
		case cleanPath != "":
			for _, p := range rec.FireOn.Paths {
				if matchPath(p, cleanPath) {
					matched = "path " + p
					break
				}
			}
		default:
			for _, c := range rec.FireOn.Commands {
				if matchCommand(c, tokens) {
					matched = "command " + c
					break
				}
			}
		}
		if matched == "" {
			continue
		}
		if rec.FireOn.heldUntilLater(req.Now) {
			out.NotYetDue++
			continue
		}
		if req.Deferred[rec.ID] {
			out.DeferredHidden++
			continue
		}
		out.Items = append(out.Items, DueItem{rec.ID, rec.Kind, rec.Scope, rec.Status, rec.ObservedAt, rec.Claim, matched})
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return out.Items[i].ObservedAt.Before(out.Items[j].ObservedAt) })
	return out, nil
}

func inScopes(rec EvaluatedRecord, selected map[string]bool) bool {
	if len(selected) == 0 || selected[rec.Scope] {
		return true
	}
	for s := range selected {
		for _, entry := range rec.AppliesTo {
			if appliesMatch(entry, s) {
				return true
			}
		}
	}
	return false
}

func FindOpenObligation(files []MarkdownFile, id string) (EvaluatedRecord, int, error) {
	result, err := Evaluate(files)
	if err != nil {
		return EvaluatedRecord{}, -1, err
	}
	for _, rec := range result.Records {
		if rec.ID != id {
			continue
		}
		if !openObligation(rec) {
			return EvaluatedRecord{}, -1, recordFailure(RefusalObligationNotOpen, id)
		}
		for i, f := range files {
			if f.RelativePath == rec.RelativePath {
				return rec, i, nil
			}
		}
	}
	return EvaluatedRecord{}, -1, recordFailure(RefusalUnknownObligation, id)
}

type ResolveRequest struct {
	ID              string
	NewID           string
	Status          RecordStatus
	Evidence        EvidenceKind
	Ref             string
	Note            string
	PersonStatement string
	RecordedBy      string
	Now             time.Time
}

type ResolveResult struct {
	Target    int
	Content   []byte
	Successor Record
}

func ResolveObligation(files []MarkdownFile, req ResolveRequest) (ResolveResult, error) {
	if req.Status != StatusResolved && req.Status != StatusNeedsReview {
		return ResolveResult{}, failure(RefusalInvalidResolution)
	}
	ob, target, err := FindOpenObligation(files, req.ID)
	if err != nil {
		return ResolveResult{}, err
	}
	succ := Record{
		SchemaVersion: SchemaVersion,
		ID:            req.NewID,
		Kind:          ob.Kind,
		Scope:         ob.Scope,
		Claim:         req.Note,
		Status:        req.Status,
		ObservedAt:    req.Now.UTC().Truncate(time.Second),
		Provenance:    Provenance{Kind: ProvenanceAgentClaim, SourceRef: req.Ref},
		Supersedes:    []string{ob.ID},
	}
	if ob.Kind == KindPersonDecision {
		if req.PersonStatement == "" || req.RecordedBy == "" {
			return ResolveResult{}, recordFailure(RefusalPersonStatement, ob.ID)
		}
		succ.Provenance = Provenance{Kind: ProvenanceRecordedPersonStatement, SourceRef: req.Ref, RecordedBy: req.RecordedBy, VerbatimStatement: req.PersonStatement}
	} else if req.PersonStatement != "" || req.RecordedBy != "" {
		return ResolveResult{}, failure(RefusalInvalidResolution)
	}
	if req.Evidence != "" && req.Evidence != EvidenceNone {
		succ.Verification = &Verification{Kind: req.Evidence, Ref: req.Ref}
	}
	if succ.ID == "" {
		suffix := successorResolvedSuffix
		if req.Status == StatusNeedsReview {
			suffix = successorNeedsReviewSuffix
		}
		succ.ID = ob.ID + suffix
	}
	if !identifier(succ.ID, MaxIDBytes) {
		return ResolveResult{}, recordFailure(RefusalSuccessorID, ob.ID)
	}
	if err := validate(succ); err != nil {
		return ResolveResult{}, failure(RefusalInvalidResolution)
	}
	content, err := appendRecordBlock(files[target].Content, succ)
	if err != nil {
		return ResolveResult{}, err
	}
	next := append([]MarkdownFile{}, files...)
	next[target] = MarkdownFile{RelativePath: files[target].RelativePath, Content: content}
	after, err := Evaluate(next)
	if err != nil {
		var refusal *RefusalError
		if errors.As(err, &refusal) && refusal.Code == RefusalDuplicateID {
			return ResolveResult{}, recordFailure(RefusalSuccessorID, ob.ID)
		}
		return ResolveResult{}, err
	}
	for _, rec := range after.Records {
		if rec.ID == ob.ID && len(rec.AssertedSupersededBy) == 1 && rec.AssertedSupersededBy[0] == succ.ID {
			return ResolveResult{Target: target, Content: content, Successor: succ}, nil
		}
	}
	return ResolveResult{}, recordFailure(RefusalAppendNotRecognized, succ.ID)
}

func appendRecordBlock(old []byte, rec Record) ([]byte, error) {
	var encoded bytes.Buffer
	enc := json.NewEncoder(&encoded)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		return nil, failure(RefusalInvalidField)
	}
	var content bytes.Buffer
	content.Write(old)
	if len(old) > 0 && old[len(old)-1] != '\n' {
		content.WriteByte('\n')
	}
	if len(old) > 0 {
		content.WriteByte('\n')
	}
	content.WriteString("```cortex-record\n")
	content.Write(bytes.TrimSuffix(encoded.Bytes(), []byte("\n")))
	content.WriteString("\n```\n")
	return content.Bytes(), nil
}

func IsOpenObligation(rec EvaluatedRecord) bool { return openObligation(rec) }
