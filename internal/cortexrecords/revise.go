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

// Reasons an accepted proposal or one of its superseded records yields no
// revision. They are fixed codes, safe in counts; the rows that carry them
// are private.
const (
	RevisionNoSupersededRecord  = "no_superseded_record"
	RevisionSuccessorSuperseded = "successor_superseded"
	RevisionDeclaredConflict    = "declared_conflict"
	RevisionMultipleSuccessors  = "multiple_successors"
	RevisionAlreadyPlanned      = "already_planned"
)

// MinRevisionTermRunes is the shortest normalized wording a revision matches,
// so a stray short quote such as "ok" does not match every note.
const MinRevisionTermRunes = 6

// Revision is PRIVATE: one note paragraph that still states a superseded
// record's wording, and the supersession note proposed after it.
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

// RevisionSkip is PRIVATE: an accepted proposal, or one record it supersedes,
// for which no revision is proposed, with the fixed reason.
type RevisionSkip struct {
	ProposalID   string `json:"proposalId"`
	SupersededID string `json:"supersededId,omitempty"`
	Reason       string `json:"reason"`
}

// RevisedNote is PRIVATE: the note's content before and after the proposed
// insertions. Apply writes After only while the note still holds Before.
type RevisedNote struct {
	Note   string `json:"note"`
	Before []byte `json:"-"`
	After  []byte `json:"-"`
}

// RevisionCounts is safe for default output: fixed keys and counts only.
type RevisionCounts struct {
	AcceptedProposals int `json:"acceptedProposals"`
	SupersededRecords int `json:"supersededRecords"`
	Revisions         int `json:"revisions"`
	Notes             int `json:"notes"`
	AlreadyNoted      int `json:"alreadyNoted"`
	Unmatched         int `json:"unmatched"`
	Skipped           int `json:"skipped"`
}

// RevisionPlan is the read-only result of PlanRevisions. Everything but
// Counts is private.
type RevisionPlan struct {
	Counts    RevisionCounts `json:"counts"`
	Revisions []Revision     `json:"revisions"`
	Unmatched []string       `json:"unmatched"`
	Skipped   []RevisionSkip `json:"skipped"`
	Notes     []RevisedNote  `json:"-"`
	Diff      string         `json:"-"`
	Digest    string         `json:"digest,omitempty"`
}

// RevisionSourceRefs returns the note paths, relative to memoryRoot, that the
// sourceRef of a record superseded through an accepted proposal names: an
// absolute path inside memoryRoot or a relative .md path, with any #anchor
// dropped. The caller reads those notes in addition to the top-level ones.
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

// revisionTargets follows each accepted proposal to the records its source
// records supersede (CXT1: B.supersedes [A] means B replaces A's claim, and
// A stays as history). A proposal with no such edge, a successor that is
// itself superseded, a target with more than one successor, or a declared
// conflict on either side yields a skip instead of a target.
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
	// The first accepted disposition, in input order, names the review.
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
					// An earlier accepted proposal already covers this record.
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

// revisionTerms returns the normalized wording to look for: each quoted span
// of the superseded claim ("…", “…” or `…`) long enough to be specific, or
// the whole claim when it quotes nothing.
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

// normalizeNoteText case-folds, unifies dashes and apostrophes, drops
// emphasis and code marks and collapses whitespace. It is simple matching,
// not paraphrase detection.
func normalizeNoteText(s string) string {
	return strings.Join(strings.Fields(noteTextReplacer.Replace(strings.ToLower(s))), " ")
}

// noteRefs extracts the note paths a sourceRef names.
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

// hiddenComponent reports a path with any component starting with ".", which
// revise never reads, as it skips hidden entries at the top level.
func hiddenComponent(rel string) bool {
	for _, c := range strings.Split(rel, "/") {
		if strings.HasPrefix(c, ".") {
			return true
		}
	}
	return false
}

type noteBlock struct {
	first, last int // zero-based line indexes
	list        bool
	indent      string
	text        string
}

// noteBlocks splits a note into paragraphs, headings and list items, skipping
// front matter and fenced code (including cortex-record blocks, so a record
// never matches its own claim).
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

// revisionLine reports a line of a supersession note this planner writes.
// Such lines are never matched themselves, so a successor claim that quotes
// the old wording does not attract a note of its own.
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

// PlanRevisions proposes, without writing anything, a supersession note
// after every paragraph of the supplied notes that still states the wording
// of a record superseded through an accepted proposal. notes are the
// top-level notes of the memory directory plus any RevisionSourceRefs named;
// memoryRoot only resolves absolute sourceRefs. A paragraph already followed
// by the note's marker counts as already noted. The plan reads only the
// supplied records and notes; it does not decide that a fact is stale, and it
// proposes an addition, never a deletion: the old wording stays as history.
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
		// The digest binds each revised note's whole current content as well
		// as the diff, so a note changed anywhere after the reviewed dry run
		// gives a different digest and --apply refuses it.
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
