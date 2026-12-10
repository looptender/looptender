package cortexdedupe

import (
	"strings"
	"time"

	"github.com/looptender/looptender/internal/cortexrecords"
)

type frontMatter struct {
	name, description, typ, modified string
}

func parseFrontMatter(text string) (frontMatter, bool) {
	var f frontMatter
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return f, false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return f, false
	}
	for _, line := range strings.Split(text[4:4+end], "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "name":
			f.name = v
		case "description":
			f.description = v
		case "type":
			f.typ = v
		case "modified":
			f.modified = v
		}
	}
	return f, f.description != ""
}

func NoteItem(rel string, content []byte) (Item, bool) {
	f, ok := parseFrontMatter(string(content))
	if !ok {
		return Item{}, false
	}
	typ := f.typ
	if typ == "" {
		typ = "untyped"
	}
	return Item{
		ID:         rel,
		Source:     SourceNote,
		Path:       rel,
		Kind:       "note:" + typ,
		Text:       strings.ReplaceAll(f.name, "-", " ") + " " + f.description,
		ObservedAt: noteTime(f),
	}, true
}

func noteTime(f frontMatter) time.Time {
	if t, err := time.Parse(time.RFC3339, f.modified); err == nil {
		return t.UTC()
	}
	for _, s := range []string{f.modified, datePattern.FindString(f.description)} {
		if len(s) >= 10 {
			if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

func RecordItems(records []cortexrecords.EvaluatedRecord) []Item {
	chains := supersessionChains(records)
	out := make([]Item, 0, len(records))
	for _, r := range records {
		out = append(out, Item{
			ID:         r.ID,
			Source:     SourceRecord,
			Path:       r.RelativePath,
			Kind:       recordKind(r.Record),
			Scope:      r.Scope,
			AppliesTo:  r.AppliesTo,
			Text:       r.Claim,
			ObservedAt: r.ObservedAt,
			Provenance: provenanceWeight(r.Record),
			Pinned:     r.Kind == cortexrecords.KindControlNote,
			Superseded: r.Status == cortexrecords.StatusSuperseded || len(r.AssertedSupersededBy) > 0,
			Chain:      chains[r.ID],
		})
	}
	return out
}

func recordKind(r cortexrecords.Record) string {
	if r.Feedback != nil {
		return "record:feedback:" + r.Feedback.Stage
	}
	return "record:" + string(r.Kind)
}

func links(r cortexrecords.Record) []string {
	out := append([]string(nil), r.Supersedes...)
	if fb := r.Feedback; fb != nil {
		out = append(out, fb.SourceIDs...)
		for _, id := range []string{fb.ObservationID, fb.ProposalID, fb.EvaluationID} {
			if id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

func provenanceWeight(r cortexrecords.Record) int {
	w := 0
	if r.Provenance.VerbatimStatement != "" {
		w += 2
	}
	if r.Provenance.Kind == cortexrecords.ProvenanceRecordedPersonStatement {
		w++
	}
	if r.Verification != nil && r.Verification.Kind != cortexrecords.EvidenceNone {
		w++
	}
	return w
}

func supersessionChains(records []cortexrecords.EvaluatedRecord) map[string]string {
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if p, ok := parent[x]; ok && p != x {
			root := find(p)
			parent[x] = root
			return root
		}
		parent[x] = x
		return x
	}
	linked := map[string]bool{}
	for _, r := range records {
		for _, s := range links(r.Record) {
			a, b := find(r.ID), find(s)
			if a != b {
				parent[a] = b
			}
			linked[r.ID], linked[s] = true, true
		}
	}
	out := map[string]string{}
	for id := range linked {
		out[id] = find(id)
	}
	return out
}
