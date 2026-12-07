package cortexrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

const (
	RevisionNoSupersededRecord  = "no_superseded_record"
	RevisionSuccessorSuperseded = "successor_superseded"
	RevisionDeclaredConflict    = "declared_conflict"
	RevisionMultipleSuccessors  = "multiple_successors"
	RevisionAlreadyPlanned      = "already_planned"
)

const MinRevisionTermRunes = 6

type Revision struct {
	Note          string         `json:"note"`
	Line          int            `json:"line"`
	Via           string         `json:"via"`
	Match         string         `json:"match"`
	SupersededID  string         `json:"supersededId"`
	SuccessorID   string         `json:"successorId"`
	ProposalID    string         `json:"proposalId"`
	DispositionID string         `json:"dispositionId"`
	ReviewReasons []ReviewReason `json:"reviewReasons,omitempty"`
}

type RevisionSkip struct {
	ProposalID   string `json:"proposalId"`
	SupersededID string `json:"supersededId,omitempty"`
	Reason       string `json:"reason"`
}

type RevisedNote struct {
	Note   string `json:"note"`
	Before []byte `json:"-"`
	After  []byte `json:"-"`
}

type RevisionCounts struct {
	AcceptedProposals int `json:"acceptedProposals"`
	SupersededRecords int `json:"supersededRecords"`
	Revisions         int `json:"revisions"`
	Notes             int `json:"notes"`
	AlreadyNoted      int `json:"alreadyNoted"`
	Unmatched         int `json:"unmatched"`
	Skipped           int `json:"skipped"`
}

type RevisionPlan struct {
	Counts    RevisionCounts `json:"counts"`
	Revisions []Revision     `json:"revisions"`
	Unmatched []string       `json:"unmatched"`
	Skipped   []RevisionSkip `json:"skipped"`
	Notes     []RevisedNote  `json:"-"`
	Diff      string         `json:"-"`
	Digest    string         `json:"digest,omitempty"`
}

func RevisionSourceRefs(r Result, memoryRoot string) []string {
	targets, _ := revisionTargets(r)
	seen := map[string]bool{}
	var out []string
	for _, t := range targets {
		for _, p := range noteRefs(t.superseded.Provenance.SourceRef, memoryRoot) {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

type revisionTarget struct {
	proposal    string
	disposition EvaluatedRecord
	superseded  EvaluatedRecord
	successor   EvaluatedRecord
}

func revisionTargets(r Result) ([]revisionTarget, []RevisionSkip) {
	byID := map[string]EvaluatedRecord{}
	for _, rec := range r.Records {
		byID[rec.ID] = rec
	}
	accepted := map[string]bool{}
	for _, item := range r.Feedback {
		if item.Stage == "proposal" && item.Status == "accepted" {
			accepted[item.ID] = true
		}
	}
	disposition := map[string]EvaluatedRecord{}
	for _, rec := range r.Records {
		f := rec.Feedback
		if f == nil || f.Stage != "disposition" || f.Outcome != "accepted" {
			continue
		}
		ev, ok := byID[f.EvaluationID]
		if !ok || ev.Feedback == nil {
			continue
		}
		if _, done := disposition[ev.Feedback.ProposalID]; !done {
			disposition[ev.Feedback.ProposalID] = rec
		}
	}
	conflicted := func(rec EvaluatedRecord) bool {
		return rec.Status == StatusConflict || len(rec.ConflictPeers) > 0
	}
	var targets []revisionTarget
	var skips []RevisionSkip
	done := map[string]bool{}
	for _, rec := range r.Records {
		f := rec.Feedback
		if f == nil || f.Stage != "proposal" || !accepted[rec.ID] {
			continue
		}
		edges := 0
		for _, sid := range f.SourceIDs {
			src := byID[sid]
			for _, tid := range src.Supersedes {
				edges++
				old, ok := byID[tid]
				if !ok {
					continue
				}
				if done[tid] {
					skips = append(skips, RevisionSkip{ProposalID: rec.ID, SupersededID: tid, Reason: RevisionAlreadyPlanned})
					continue
				}
				done[tid] = true
				reason := ""
				switch {
				case len(src.AssertedSupersededBy) > 0:
					reason = RevisionSuccessorSuperseded
				case len(old.AssertedSupersededBy) > 1:
					reason = RevisionMultipleSuccessors
				case conflicted(src) || conflicted(old):
					reason = RevisionDeclaredConflict
				}
				if reason != "" {
					skips = append(skips, RevisionSkip{ProposalID: rec.ID, SupersededID: tid, Reason: reason})
					continue
				}
				targets = append(targets, revisionTarget{proposal: rec.ID, disposition: disposition[rec.ID], superseded: old, successor: src})
			}
		}
		if edges == 0 {
			skips = append(skips, RevisionSkip{ProposalID: rec.ID, Reason: RevisionNoSupersededRecord})
		}
	}
	return targets, skips
}

var quotedSpan = regexp.MustCompile("\"([^\"]+)\"|“([^”]+)”|`([^`]+)`")

func revisionTerms(claim string) []string {
	var out []string
	for _, m := range quotedSpan.FindAllStringSubmatch(claim, -1) {
		for _, g := range m[1:] {
			if t := normalizeNoteText(g); len([]rune(t)) >= MinRevisionTermRunes {
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 && !quotedSpan.MatchString(claim) {
		if t := normalizeNoteText(claim); len([]rune(t)) >= MinRevisionTermRunes {
			out = append(out, t)
		}
	}
	return out
}

var noteTextReplacer = strings.NewReplacer("‐", "-", "‑", "-", "–", "-", "—", "-", "’", "'", "*", "", "`", "")

func normalizeNoteText(s string) string {
	return strings.Join(strings.Fields(noteTextReplacer.Replace(strings.ToLower(s))), " ")
}

func noteRefs(ref, memoryRoot string) []string {
	root := strings.TrimSuffix(memoryRoot, "/")
	var out []string
	for _, tok := range strings.FieldsFunc(ref, func(c rune) bool { return c == ';' || c == ',' || c == ' ' || c == '\t' || c == '\n' }) {
		if i := strings.IndexByte(tok, '#'); i >= 0 {
			tok = tok[:i]
		}
		if strings.ToLower(path.Ext(tok)) != ".md" {
			continue
		}
		rel := tok
		if path.IsAbs(tok) {
			if root == "" || !strings.HasPrefix(tok, root+"/") {
				continue
			}
			rel = strings.TrimPrefix(tok, root+"/")
		}
		rel = path.Clean(rel)
		if rel == "." || path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") || hiddenComponent(rel) {
			continue
		}
		out = append(out, rel)
	}
	return out
}

func hiddenComponent(rel string) bool {
	for _, c := range strings.Split(rel, "/") {
		if strings.HasPrefix(c, ".") {
			return true
		}
	}
	return false
}

type noteBlock struct {
	first, last int
	list        bool
	indent      string
	text        string
}

func noteBlocks(lines []string) []noteBlock {
	var out []noteBlock
	var cur *noteBlock
	var parts []string
	flush := func() {
		if cur != nil {
			cur.text = normalizeNoteText(strings.Join(parts, " "))
			out = append(out, *cur)
			cur, parts = nil, nil
		}
	}
	start := 0
	if len(lines) > 0 && strings.TrimRight(lines[0], " \t") == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimRight(lines[i], " \t") == "---" {
				start = i + 1
				break
			}
		}
	}
	var fence byte
	fenceLen := 0
	for i := start; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " \t")
		run := 0
		if len(trimmed) > 0 && (trimmed[0] == '`' || trimmed[0] == '~') {
			for run < len(trimmed) && trimmed[run] == trimmed[0] {
				run++
			}
		}
		if fence != 0 {
			if run >= fenceLen && trimmed[0] == fence && strings.TrimSpace(trimmed[run:]) == "" {
				fence = 0
			}
			continue
		}
		if run >= 3 {
			flush()
			fence, fenceLen = trimmed[0], run
			continue
		}
		if strings.TrimSpace(line) == "" || revisionLine(trimmed) {
			flush()
			continue
		}
		heading := strings.HasPrefix(trimmed, "#")
		item := listItem(trimmed)
		if heading || item {
			flush()
		}
		if cur == nil {
			cur = &noteBlock{first: i, list: item, indent: line[:len(line)-len(trimmed)]}
		}
		cur.last = i
		parts = append(parts, line)
		if heading {
			flush()
		}
	}
	flush()
	return out
}

func revisionLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "> Superseded ") || strings.HasPrefix(trimmed, "> <!-- cortex-revision ")
}

func listItem(s string) bool {
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "+ ") {
		return true
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 0 && i < 10 && strings.HasPrefix(s[i:], ". ")
}

func revisionMarker(oldID, newID string) string {
	return fmt.Sprintf("cortex-revision old=%s new=%s", oldID, newID)
}

func PlanRevisions(r Result, notes []MarkdownFile, memoryRoot string) RevisionPlan {
	plan := RevisionPlan{Revisions: []Revision{}, Unmatched: []string{}, Skipped: []RevisionSkip{}}
	targets, skips := revisionTargets(r)
	plan.Skipped = append(plan.Skipped, skips...)
	for _, item := range r.Feedback {
		if item.Stage == "proposal" && item.Status == "accepted" {
			plan.Counts.AcceptedProposals++
		}
	}
	sorted := append([]MarkdownFile(nil), notes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelativePath < sorted[j].RelativePath })
	type insertion struct {
		after int
		lines []string
	}
	inserts := map[string][]insertion{}
	for _, t := range targets {
		plan.Counts.SupersededRecords++
		terms := revisionTerms(t.superseded.Claim)
		refs := map[string]bool{}
		for _, p := range noteRefs(t.superseded.Provenance.SourceRef, memoryRoot) {
			refs[p] = true
		}
		marker := revisionMarker(t.superseded.ID, t.successor.ID)
		var reasons []ReviewReason
		if t.superseded.Kind == KindPersonDecision {
			reasons = []ReviewReason{ReviewAssertedSupersessionOfPersonChoice}
		}
		date := t.disposition.ObservedAt.UTC().Format("2006-01-02")
		claim := strings.Join(strings.Fields(t.successor.Claim), " ")
		found := false
		for _, n := range sorted {
			lines := strings.Split(strings.TrimSuffix(string(n.Content), "\n"), "\n")
			for _, b := range noteBlocks(lines) {
				term := ""
				for _, candidate := range terms {
					if strings.Contains(b.text, candidate) {
						term = candidate
						break
					}
				}
				if term == "" {
					continue
				}
				found = true
				noted := false
				for k := b.last + 1; k < len(lines); k++ {
					trimmed := strings.TrimLeft(lines[k], " \t")
					if trimmed != "" && !revisionLine(trimmed) {
						break
					}
					if strings.Contains(lines[k], marker) {
						noted = true
					}
				}
				if noted {
					plan.Counts.AlreadyNoted++
					continue
				}
				prefix := "> "
				var add []string
				if b.list {
					prefix = b.indent + "  > "
				} else {
					add = append(add, "")
				}
				add = append(add,
					fmt.Sprintf("%sSuperseded %s by Cortex record %s (disposition %s): %s", prefix, date, t.successor.ID, t.disposition.ID, claim),
					fmt.Sprintf("%s<!-- %s -->", prefix, marker))
				inserts[n.RelativePath] = append(inserts[n.RelativePath], insertion{after: b.last, lines: add})
				via := "scan"
				if refs[n.RelativePath] {
					via = "source_ref"
				}
				plan.Revisions = append(plan.Revisions, Revision{Note: n.RelativePath, Line: b.first + 1, Via: via, Match: term, SupersededID: t.superseded.ID, SuccessorID: t.successor.ID, ProposalID: t.proposal, DispositionID: t.disposition.ID, ReviewReasons: reasons})
			}
		}
		if !found {
			plan.Unmatched = append(plan.Unmatched, t.superseded.ID)
		}
	}
	sort.SliceStable(plan.Revisions, func(i, j int) bool {
		if plan.Revisions[i].Note != plan.Revisions[j].Note {
			return plan.Revisions[i].Note < plan.Revisions[j].Note
		}
		return plan.Revisions[i].Line < plan.Revisions[j].Line
	})
	var diff strings.Builder
	for _, n := range sorted {
		ins := inserts[n.RelativePath]
		if len(ins) == 0 {
			continue
		}
		sort.SliceStable(ins, func(i, j int) bool { return ins[i].after < ins[j].after })
		content := string(n.Content)
		trailing := strings.HasSuffix(content, "\n")
		lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
		fmt.Fprintf(&diff, "--- a/%s\n+++ b/%s\n", n.RelativePath, n.RelativePath)
		var after []string
		next, offset := 0, 0
		for g := 0; g < len(ins); {
			at := ins[g].after
			var add []string
			for ; g < len(ins) && ins[g].after == at; g++ {
				add = append(add, ins[g].lines...)
			}
			after = append(after, lines[next:at+1]...)
			after = append(after, add...)
			next = at + 1
			fmt.Fprintf(&diff, "@@ -%d,1 +%d,%d @@\n", at+1, at+1+offset, 1+len(add))
			if at == len(lines)-1 && !trailing {
				fmt.Fprintf(&diff, "-%s\n\\ No newline at end of file\n+%s\n", lines[at], lines[at])
			} else {
				fmt.Fprintf(&diff, " %s\n", lines[at])
			}
			for _, l := range add {
				fmt.Fprintf(&diff, "+%s\n", l)
			}
			offset += len(add)
		}
		after = append(after, lines[next:]...)
		plan.Notes = append(plan.Notes, RevisedNote{Note: n.RelativePath, Before: n.Content, After: []byte(strings.Join(after, "\n") + "\n")})
	}
	plan.Diff = diff.String()
	plan.Counts.Revisions = len(plan.Revisions)
	plan.Counts.Notes = len(plan.Notes)
	plan.Counts.Unmatched = len(plan.Unmatched)
	plan.Counts.Skipped = len(plan.Skipped)
	if plan.Diff != "" {
		h := sha256.New()
		fmt.Fprintf(h, "cortex-revise-plan-v1\n")
		for _, n := range plan.Notes {
			before := sha256.Sum256(n.Before)
			fmt.Fprintf(h, "note %s sha256:%s\n", n.Note, hex.EncodeToString(before[:]))
		}
		h.Write([]byte(plan.Diff))
		plan.Digest = "sha256:" + hex.EncodeToString(h.Sum(nil))
	}
	return plan
}
