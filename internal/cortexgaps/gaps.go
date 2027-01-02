package cortexgaps

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/cortexindex"
)

const (
	Version          = 1
	RuntimeAuthority = "none"

	DecisionNoteMissing = "decision_note_missing"
	NoteNotIndexed      = "note_not_indexed"
	IndexTargetMissing  = "index_target_missing"
	NoteEmpty           = "note_empty"

	SourceColumn = "memory_column"
	SourceLabel  = "memory_label"
	SourceLink   = "link"
	SourceWiki   = "wiki_link"
)

var Kinds = []string{DecisionNoteMissing, NoteNotIndexed, IndexTargetMissing, NoteEmpty}

var DefaultRecords = []string{"coordinator/DECISIONS.md", "coordinator/LEDGER.md", "DECISIONS.md"}

var NoNote = []string{"one-off", "oneoff", "none", "n/a", "na", "-", "—", "–"}

var (
	markdownLink = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	wikiLink     = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	memoryLabel  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])Memory:\s*(.*)$`)
	urlScheme    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	parenthetic  = regexp.MustCompile(`\([^()]*\)`)
	tokenShape   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	splitter     = regexp.MustCompile(`\s*[,;+]\s*|\s+and\s+|\s+/\s+`)
)

type Ref struct {
	Line   int    `json:"line"`
	Source string `json:"source"`
	Ref    string `json:"ref"`
}

type Gap struct {
	Kind   string `json:"gap"`
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
	Target string `json:"target,omitempty"`
	Source string `json:"source,omitempty"`
}

type Input struct {
	Index   []byte
	Files   []cortexindex.File
	LeftOut []cortexindex.LeftOut
	Records []string
	Stat    func(rel string) string
}

type Report struct {
	Version          int            `json:"version"`
	RuntimeAuthority string         `json:"runtimeAuthority"`
	Records          []string       `json:"records"`
	DecisionRefs     int            `json:"decisionRefs"`
	Counts           map[string]int `json:"counts"`
	Gaps             []Gap          `json:"gaps"`
}

func (r Report) Total() int { return len(r.Gaps) }

func IsNoNote(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, v := range NoNote {
		if s == v {
			return true
		}
	}
	return false
}

func DecisionRefs(content []byte) []Ref {
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	var out []Ref
	column, width := -1, 0
	fence := ""
	for i, raw := range lines {
		n := i + 1
		trimmed := strings.TrimSpace(raw)
		if f := fenceMarker(trimmed); f != "" && (fence == "" || f == trimmed && strings.HasPrefix(f, fence)) {
			if fence == "" {
				fence = f
			} else {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		raw = withoutCodeSpans(raw)
		trimmed = strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "|") {
			cells := tableCells(trimmed)
			if separatorRow(cells) {
				continue
			}
			if header := memoryColumn(cells); header >= 0 {
				column, width = header, len(cells)
				continue
			}
			if column >= 0 && len(cells) == width {
				out = append(out, tailRefs(n, SourceColumn, cells[column])...)
				continue
			}
			if i+1 < len(lines) && separatorRow(tableCells(strings.TrimSpace(lines[i+1]))) {
				column, width = -1, 0
			}
		}
		if m := memoryLabel.FindStringSubmatch(raw); m != nil {
			out = append(out, tailRefs(n, SourceLabel, m[1])...)
			continue
		}
		for _, m := range markdownLink.FindAllStringSubmatch(raw, -1) {
			out = append(out, Ref{Line: n, Source: SourceLink, Ref: m[1]})
		}
		for _, m := range wikiLink.FindAllStringSubmatch(raw, -1) {
			out = append(out, Ref{Line: n, Source: SourceWiki, Ref: m[1]})
		}
	}
	return out
}

func tailRefs(line int, source, tail string) []Ref {
	var out []Ref
	for _, m := range markdownLink.FindAllStringSubmatch(tail, -1) {
		out = append(out, Ref{Line: line, Source: source, Ref: m[1]})
	}
	for _, m := range wikiLink.FindAllStringSubmatch(tail, -1) {
		out = append(out, Ref{Line: line, Source: source, Ref: m[1]})
	}
	if len(out) > 0 {
		return out
	}
	tail = parenthetic.ReplaceAllString(tail, " ")
	if i := strings.Index(tail, ". "); i >= 0 {
		tail = tail[:i]
	}
	for _, part := range splitter.Split(tail, -1) {
		tok := strings.Trim(strings.TrimSpace(part), "`'\"*_[].:")
		if tok == "" || IsNoNote(tok) || !tokenShape.MatchString(tok) {
			continue
		}
		out = append(out, Ref{Line: line, Source: source, Ref: tok})
	}
	return out
}

func tableCells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	row = strings.TrimSuffix(row, "|")
	var cells []string
	var b strings.Builder
	tick := false
	for i := 0; i < len(row); i++ {
		c := row[i]
		switch {
		case c == '\\' && i+1 < len(row) && row[i+1] == '|':
			b.WriteByte('|')
			i++
		case c == '`':
			tick = !tick
			b.WriteByte(c)
		case c == '|' && !tick:
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(cells, strings.TrimSpace(b.String()))
}

func fenceMarker(line string) string {
	for _, m := range []string{"```", "~~~"} {
		run := len(line) - len(strings.TrimLeft(line, m[:1]))
		if run >= len(m) && !strings.Contains(line[run:], m) {
			return line[:run]
		}
	}
	return ""
}

func withoutCodeSpans(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		run := 0
		for i+run < len(line) && line[i+run] == '`' {
			run++
		}
		ticks := strings.Repeat("`", run)
		end := strings.Index(line[i+run:], ticks)
		if end < 0 {
			b.WriteString(line[i:])
			break
		}
		body := line[i+run : i+run+end]
		if inner := strings.TrimSpace(body); tokenShape.MatchString(inner) {
			b.WriteString(ticks + body + ticks)
		} else {
			b.WriteString(strings.Repeat(" ", run*2+len(body)))
		}
		i += run*2 + end
	}
	return b.String()
}

func memoryColumn(cells []string) int {
	for c, cell := range cells {
		if strings.EqualFold(strings.Trim(cell, "* "), "memory") {
			return c
		}
	}
	return -1
}

func separatorRow(cells []string) bool {
	if len(cells) == 0 || (len(cells) == 1 && cells[0] == "") {
		return false
	}
	for _, c := range cells {
		if strings.Trim(c, ":- ") != "" {
			return false
		}
	}
	return true
}

func Check(in Input) Report {
	r := Report{Version: Version, RuntimeAuthority: RuntimeAuthority, Records: []string{}, Counts: map[string]int{}, Gaps: []Gap{}}
	for _, k := range Kinds {
		r.Counts[k] = 0
	}
	present := map[string]bool{}
	content := map[string][]byte{}
	for _, f := range in.Files {
		present[f.Path] = true
		content[f.Path] = f.Content
	}
	exists := func(rel string) bool {
		if present[rel] {
			return true
		}
		return in.Stat != nil && in.Stat(rel) == cortexindex.TargetPresent
	}
	resolve := cortexindex.NoteResolver(in.Files)
	for _, rec := range in.Records {
		data, ok := content[rec]
		if !ok {
			continue
		}
		r.Records = append(r.Records, rec)
		seen := map[string]bool{}
		for _, ref := range DecisionRefs(data) {
			target, checked := resolveRef(rec, ref, resolve, exists)
			if !checked {
				continue
			}
			r.DecisionRefs++
			if target.found {
				continue
			}
			key := ref.Ref + "\x00" + strconv.Itoa(ref.Line)
			if seen[key] {
				continue
			}
			seen[key] = true
			r.Gaps = append(r.Gaps, Gap{Kind: DecisionNoteMissing, File: rec, Line: ref.Line, Target: target.path, Source: ref.Source})
		}
	}
	for _, f := range in.Files {
		if f.Path != cortexindex.IndexName && len(strings.TrimSpace(string(f.Content))) == 0 {
			r.Gaps = append(r.Gaps, Gap{Kind: NoteEmpty, File: f.Path, Target: f.Path})
		}
	}
	idx := cortexindex.Check(cortexindex.Input{Index: in.Index, Files: in.Files, LeftOut: in.LeftOut, Stat: in.Stat})
	for _, f := range idx.Findings {
		switch f.Kind {
		case cortexindex.FindingMissingTarget:
			for _, l := range f.Lines {
				r.Gaps = append(r.Gaps, Gap{Kind: IndexTargetMissing, File: cortexindex.IndexName, Line: l.Number, Target: f.Target})
			}
		case cortexindex.FindingIndexNoteNotLinked:
			r.Gaps = append(r.Gaps, Gap{Kind: NoteNotIndexed, File: f.Target, Target: f.Target})
		case cortexindex.FindingUnindexedNote, cortexindex.FindingLeftOutRule:
			if f.ProposedLine == "" || strings.Contains(f.Target, "/") {
				continue
			}
			r.Gaps = append(r.Gaps, Gap{Kind: NoteNotIndexed, File: f.Target, Target: f.Target})
		}
	}
	sort.SliceStable(r.Gaps, func(i, j int) bool {
		a, b := r.Gaps[i], r.Gaps[j]
		if a.Kind != b.Kind {
			return kindOrder(a.Kind) < kindOrder(b.Kind)
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	for _, g := range r.Gaps {
		r.Counts[g.Kind]++
	}
	return r
}

func kindOrder(k string) int {
	for i, v := range Kinds {
		if v == k {
			return i
		}
	}
	return len(Kinds)
}

type resolved struct {
	path  string
	found bool
}

func resolveRef(record string, ref Ref, resolve func(string) string, exists func(string) bool) (resolved, bool) {
	raw := strings.TrimSpace(ref.Ref)
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	if raw == "" || urlScheme.MatchString(raw) || strings.HasPrefix(raw, "/") {
		return resolved{}, false
	}
	if ref.Source == SourceWiki {
		if p := resolve(raw); p != "" {
			return resolved{path: p, found: exists(p)}, true
		}
		return resolved{path: raw}, true
	}
	isPath := strings.HasSuffix(strings.ToLower(raw), ".md") || strings.Contains(raw, "/")
	if ref.Source == SourceLink {
		if !strings.HasSuffix(strings.ToLower(raw), ".md") {
			return resolved{}, false
		}
		rel, ok := cortexindex.LocalTarget(path.Join(path.Dir(record), raw))
		if !ok {
			return resolved{}, false
		}
		return resolved{path: rel, found: exists(rel)}, true
	}
	if !isPath {
		if p := resolve(raw); p != "" {
			return resolved{path: p, found: exists(p)}, true
		}
		return resolved{path: raw + ".md"}, true
	}
	if !strings.HasSuffix(strings.ToLower(raw), ".md") {
		raw += ".md"
	}
	var candidates []string
	if rel, ok := cortexindex.LocalTarget(raw); ok {
		candidates = append(candidates, rel)
	}
	if rel, ok := cortexindex.LocalTarget(path.Join(path.Dir(record), raw)); ok {
		candidates = append(candidates, rel)
	}
	if len(candidates) == 0 {
		return resolved{}, false
	}
	for _, c := range candidates {
		if exists(c) {
			return resolved{path: c, found: true}, true
		}
	}
	if p := resolve(path.Base(raw)); p != "" && exists(p) {
		return resolved{path: p, found: true}, true
	}
	return resolved{path: candidates[0]}, true
}
