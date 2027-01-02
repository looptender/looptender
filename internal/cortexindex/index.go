package cortexindex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/cortexdedupe"
)

const (
	Version          = 1
	IndexName        = "MEMORY.md"
	ProposalDir      = ".proposals"
	ProposalPrefix   = "index-"
	RuntimeAuthority = "none"
	MaxFiles         = 4096
	MaxProposals     = 500
	maxLineBytes     = 300
	maxProposedDesc  = 150

	FindingMissingTarget      = "missing_target"
	FindingDuplicateIndexLine = "duplicate_index_line"
	FindingUnindexedNote      = "unindexed_note"
	FindingSupersededIndexed  = "superseded_still_indexed"
	FindingSameName           = "same_name"
	FindingSameText           = "same_text"
	FindingIndexOverLimit     = "index_over_limit"
	FindingLeftOutIndexed     = "left_out_but_indexed"
	FindingLeftOutRule        = "left_out_rule"
	FindingLeftOutUnreadable  = "left_out_unreadable"
	FindingIndexNoteNotLinked = "index_note_not_linked"

	OriginMainIndex = "main_index"
	OriginIndexNote = "index_note"

	ActionFixOrRemoveLine   = "fix_link_or_remove_index_line"
	ActionFixLink           = "fix_link"
	ActionRemoveLine        = "remove_index_line"
	ActionRepointLine       = "repoint_index_line"
	ActionAddLine           = "add_index_line"
	ActionMergeSupersede    = "merge_by_supersession"
	ActionShortenIndex      = "shorten_index"
	ActionRemoveLineOrMark  = "remove_index_line_or_mark"
	ActionRemoveMark        = "remove_mark"
	ActionAddLineRemoveMark = "add_index_line_and_remove_mark"
	ActionFixMark           = "fix_mark"
	TargetPresent           = "present"
	TargetMissing           = "missing"
	TargetNotChecked        = "not_checked"
)

var FindingKinds = []string{FindingMissingTarget, FindingDuplicateIndexLine, FindingSupersededIndexed, FindingUnindexedNote, FindingSameName, FindingSameText, FindingIndexOverLimit, FindingLeftOutIndexed, FindingLeftOutRule, FindingLeftOutUnreadable, FindingIndexNoteNotLinked}

var (
	markdownLink = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)
	wikiLink     = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	datePattern  = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:[tT][0-9:.]+[zZ]?)?\b`)
)

type File struct {
	Path    string
	Content []byte
}

type Supersession struct {
	Path     string
	By       []string
	Evidence string
}

type Input struct {
	Index        []byte
	Files        []File
	Supersession []Supersession
	LeftOut      []LeftOut
	Stat         func(rel string) string
}

type Line struct {
	Number int    `json:"line"`
	Text   string `json:"text"`
}

type Finding struct {
	File         string   `json:"file"`
	Kind         string   `json:"finding"`
	Action       string   `json:"action"`
	Target       string   `json:"target,omitempty"`
	Paths        []string `json:"paths,omitempty"`
	Lines        []Line   `json:"indexLines,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
	Survivor     string   `json:"suggestedSurvivor,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	ProposedLine string   `json:"proposedLine,omitempty"`
	Pinned       bool     `json:"pinned,omitempty"`
	Origin       string   `json:"origin,omitempty"`
}

type Report struct {
	Version           int            `json:"version"`
	RuntimeAuthority  string         `json:"runtimeAuthority"`
	IndexLines        int            `json:"indexLines"`
	Size              Size           `json:"indexSize"`
	Links             int            `json:"links"`
	LinksNotChecked   int            `json:"linksNotChecked"`
	Notes             int            `json:"notes"`
	SkippedPinned     int            `json:"skippedPinned"`
	SkippedSuperseded int            `json:"skippedSuperseded"`
	LeftOut           int            `json:"leftOut"`
	LeftOutNotes      []LeftOutNote  `json:"leftOutNotes,omitempty"`
	Indexes           []IndexSource  `json:"indexes"`
	Counts            map[string]int `json:"counts"`
	Findings          []Finding      `json:"findings"`
}

type note struct {
	path, name, description, status string
	supersedes, supersededBy        []string
	modified                        time.Time
	topLevel                        bool
}

type listing struct {
	index string
	line  int
	text  string
}

type link struct {
	line   int
	text   string
	target string
	wiki   bool
	first  bool
}

func Check(in Input) Report {
	r := Report{Version: Version, RuntimeAuthority: RuntimeAuthority, Counts: map[string]int{}, Findings: []Finding{}}
	for _, k := range FindingKinds {
		r.Counts[k] = 0
	}
	notes := parseNotes(in.Files)
	r.Notes = len(notes)
	byPath := map[string]*note{}
	for i := range notes {
		byPath[notes[i].path] = &notes[i]
	}
	resolve := noteReferences(notes)

	links, lineCount := parseIndex(in.Index)
	r.IndexLines = lineCount
	indexed := map[string][]Line{}
	firstTargets := map[string][]Line{}
	var firstOrder, missingOrder []string
	missing := map[string]*Finding{}
	locate := func(l link) (string, string, string) {
		target := l.target
		firstKey := ""
		state := TargetNotChecked
		if l.wiki {
			if p := resolve(target); p != "" {
				target, firstKey = p, p
				if _, known := byPath[p]; known {
					state = TargetPresent
				} else if _, _, local := localTarget(p); local && in.Stat != nil {
					state = in.Stat(p)
				}
			} else {
				state = TargetMissing
			}
		} else if rel, anchor, ok := localTarget(target); ok {
			target, firstKey = rel, rel+anchor
			if _, known := byPath[rel]; known {
				state = TargetPresent
			} else if in.Stat != nil {
				state = in.Stat(rel)
			}
		}
		return target, firstKey, state
	}
	for _, l := range links {
		r.Links++
		target, firstKey, state := locate(l)
		line := Line{Number: l.line, Text: l.text}
		switch state {
		case TargetMissing:
			m := missing[target]
			if m == nil {
				m = &Finding{Kind: FindingMissingTarget, Action: ActionFixOrRemoveLine, Target: target, Origin: OriginMainIndex}
				missing[target] = m
				missingOrder = append(missingOrder, target)
			}
			if !containsLine(m.Lines, l.line) {
				m.Lines = append(m.Lines, line)
			}
			m.Evidence = appendUnique(m.Evidence, "index line "+strconv.Itoa(l.line)+" links "+l.target+", which is not in the memory directory")
			if cortexdedupe.Pinned(l.text) {
				m.Pinned, m.Action = true, ActionFixLink
			}
			continue
		case TargetNotChecked:
			r.LinksNotChecked++
			continue
		}
		if !containsLine(indexed[target], l.line) {
			indexed[target] = append(indexed[target], line)
		}
		if l.first {
			if _, seen := firstTargets[firstKey]; !seen {
				firstOrder = append(firstOrder, firstKey)
			}
			firstTargets[firstKey] = append(firstTargets[firstKey], line)
		}
	}
	listed := map[string]listing{}
	var noteDuplicates []Finding
	followed := indexNotes(in.Index, in.Files)
	fromMain := len(indexed)
	isFollowed := map[string]bool{}
	for _, n := range followed {
		isFollowed[n.path] = true
		if _, counted := indexed[n.path]; counted {
			fromMain--
		}
	}
	r.Indexes = []IndexSource{{Path: IndexName, Targets: fromMain}}
	for _, n := range followed {
		source := IndexSource{Path: n.path}
		firstInNote := map[string][]link{}
		var firstInNoteOrder []string
		for _, l := range n.links {
			target, firstKey, state := locate(l)
			if target == IndexName || target == n.path {
				continue
			}
			switch state {
			case TargetMissing:
				m := missing[target]
				if m == nil {
					m = &Finding{Kind: FindingMissingTarget, Action: ActionFixOrRemoveLine, Target: target, Origin: OriginIndexNote}
					missing[target] = m
					missingOrder = append(missingOrder, target)
				}
				m.Evidence = appendUnique(m.Evidence, missingInIndexNote(n, l))
			case TargetPresent:
				if l.first {
					if _, seen := firstInNote[firstKey]; !seen {
						firstInNoteOrder = append(firstInNoteOrder, firstKey)
					}
					firstInNote[firstKey] = append(firstInNote[firstKey], l)
				}
				if _, inMain := indexed[target]; inMain {
					continue
				}
				if _, have := listed[target]; have {
					continue
				}
				listed[target] = listing{index: n.path, line: l.line, text: l.text}
				source.Targets++
			}
		}
		for _, key := range firstInNoteOrder {
			lines := firstInNote[key]
			if len(lines) < 2 {
				continue
			}
			ev := make([]string, 0, len(lines))
			for _, l := range lines {
				ev = append(ev, n.path+" line "+strconv.Itoa(l.line)+" opens with a link to "+key)
			}
			noteDuplicates = append(noteDuplicates, Finding{Kind: FindingDuplicateIndexLine, Action: ActionRemoveLine, Target: key, Paths: []string{strings.SplitN(key, "#", 2)[0], n.path}, Evidence: ev,
				Origin: OriginIndexNote, Reason: "keep " + n.path + " line " + strconv.Itoa(lines[0].line) + ", remove the later lines"})
		}
		r.Indexes = append(r.Indexes, source)
	}
	unlinkedIndexNotes := map[string]bool{}
	for _, f := range in.Files {
		if f.Path == IndexName || strings.Contains(f.Path, "/") || isFollowed[f.Path] || !IsIndexNote(f.Content) {
			continue
		}
		unlinkedIndexNotes[f.Path] = true
	}
	size, past := measure(in.Index)
	r.Size = size
	if size.State == SizeOver {
		r.Findings = append(r.Findings, sizeFinding(size, past))
	}
	for _, t := range missingOrder {
		r.Findings = append(r.Findings, *missing[t])
	}
	for _, t := range firstOrder {
		lines := firstTargets[t]
		if len(lines) < 2 {
			continue
		}
		ev := make([]string, 0, len(lines))
		for _, l := range lines {
			ev = append(ev, "index line "+strconv.Itoa(l.Number)+" opens with a link to "+t)
		}
		p := strings.SplitN(t, "#", 2)[0]
		r.Findings = append(r.Findings, Finding{Kind: FindingDuplicateIndexLine, Action: ActionRemoveLine, Target: t, Paths: []string{p}, Lines: lines, Evidence: ev,
			Origin: OriginMainIndex, Reason: "keep index line " + strconv.Itoa(lines[0].Number) + ", remove the later lines"})
	}
	r.Findings = append(r.Findings, noteDuplicates...)

	superseded := supersessions(notes, in.Supersession, resolve)
	supPaths := make([]string, 0, len(superseded))
	for p := range superseded {
		supPaths = append(supPaths, p)
	}
	sort.Strings(supPaths)
	for _, p := range supPaths {
		s := superseded[p]
		lines, isIndexed := indexed[p]
		at, isListed := listed[p]
		if !isIndexed && !isListed {
			continue
		}
		text := ""
		if n := byPath[p]; n != nil {
			text = n.name + " " + n.description
		}
		if cortexdedupe.Pinned(text) || anyPinned(lines) || (!isIndexed && cortexdedupe.Pinned(at.text)) {
			r.SkippedPinned++
			continue
		}
		f := Finding{Kind: FindingSupersededIndexed, Action: ActionRemoveLine, Target: p, Paths: []string{p}, Lines: lines, Evidence: s.evidence, Origin: OriginMainIndex}
		if !isIndexed {
			f.Origin = OriginIndexNote
			f.Evidence = append(append([]string(nil), s.evidence...), at.index+" line "+strconv.Itoa(at.line)+" lists "+p)
		}
		var unindexedBy []string
		for _, b := range s.by {
			_, byListed := listed[b]
			if _, ok := indexed[b]; !ok && !byListed {
				unindexedBy = append(unindexedBy, b)
			}
			f.Paths = appendUnique(f.Paths, b)
		}
		if len(s.by) > 0 && len(unindexedBy) == len(s.by) {
			f.Action = ActionRepointLine
			f.Survivor = s.by[0]
			f.Reason = "the superseding note is not indexed; point this line at it"
		} else if len(s.by) > 0 {
			f.Reason = "the superseding note is already indexed"
		} else {
			f.Reason = "marked superseded"
		}
		r.Findings = append(r.Findings, f)
	}

	leftOut := r.checkLeftOut(in.LeftOut, byPath, indexed)
	unlinkedPaths := make([]string, 0, len(unlinkedIndexNotes))
	for p := range unlinkedIndexNotes {
		unlinkedPaths = append(unlinkedPaths, p)
	}
	sort.Strings(unlinkedPaths)
	for _, p := range unlinkedPaths {
		f := Finding{Kind: FindingIndexNoteNotLinked, Action: ActionAddLine, Target: p, Paths: []string{p},
			Evidence: []string{p + " front matter " + IndexNoteKey + ": true, and no index line links it, so the notes it lists do not count as indexed"}}
		if n := byPath[p]; n != nil && n.description != "" {
			f.ProposedLine = proposedLine(*n)
			f.Pinned = cortexdedupe.Pinned(n.name + " " + n.description)
		}
		r.Findings = append(r.Findings, f)
	}
	for _, n := range notes {
		if !n.topLevel || n.description == "" || unlinkedIndexNotes[n.path] {
			continue
		}
		_, isListed := listed[n.path]
		if _, ok := indexed[n.path]; ok || isListed {
			continue
		}
		if _, ok := superseded[n.path]; ok {
			r.SkippedSuperseded++
			continue
		}
		if leftOut[n.path] {
			continue
		}
		r.Findings = append(r.Findings, Finding{Kind: FindingUnindexedNote, Action: ActionAddLine, Target: n.path, Paths: []string{n.path},
			Evidence: []string{n.path + " has a description and no index line links it"}, ProposedLine: proposedLine(n), Pinned: cortexdedupe.Pinned(n.name + " " + n.description)})
	}

	r.Findings = append(r.Findings, groups(&r, notes, superseded, indexed, FindingSameName, func(n *note) (string, string) {
		if n.name == "" {
			return "", ""
		}
		return slug(n.name), n.path + " name: " + n.name
	})...)
	nameGrouped := map[string]bool{}
	for _, f := range r.Findings {
		if f.Kind == FindingSameName {
			nameGrouped[strings.Join(f.Paths, "\x00")] = true
		}
	}
	for _, f := range groups(&r, notes, superseded, indexed, FindingSameText, func(n *note) (string, string) {
		t := normaliseText(n.description)
		if len(strings.Fields(t)) < 3 {
			return "", ""
		}
		return t, n.path + " description: " + n.description
	}) {
		if !nameGrouped[strings.Join(f.Paths, "\x00")] {
			r.Findings = append(r.Findings, f)
		}
	}

	for i := range r.Findings {
		f := &r.Findings[i]
		f.Lines = clipLines(f.Lines)
		f.File = proposalFile(*f)
		r.Counts[f.Kind]++
	}
	return r
}

func noteReferences(notes []note) func(string) string {
	byName := map[string][]*note{}
	for i := range notes {
		n := &notes[i]
		for _, k := range nameKeys(n) {
			byName[k] = append(byName[k], n)
		}
	}
	return func(ref string) string {
		ref = strings.TrimSpace(strings.Trim(strings.TrimSpace(ref), `"'[]`))
		if i := strings.IndexByte(ref, '#'); i >= 0 {
			ref = ref[:i]
		}
		if ref == "" {
			return ""
		}
		if strings.HasSuffix(strings.ToLower(ref), ".md") {
			return path.Clean(ref)
		}
		if c := byName[slug(ref)]; len(c) == 1 {
			return c[0].path
		}
		return ""
	}
}

func Superseded(files []File, extra []Supersession) map[string]bool {
	notes := parseNotes(files)
	out := map[string]bool{}
	for p := range supersessions(notes, extra, noteReferences(notes)) {
		out[p] = true
	}
	return out
}

func ProposedLine(f File) (string, bool) {
	n, ok := parseFrontMatter(string(f.Content))
	if !ok || n.description == "" {
		return "", false
	}
	n.path = f.Path
	return proposedLine(n), true
}

func NoteDate(content []byte) time.Time {
	n, _ := parseFrontMatter(string(content))
	return n.modified
}

type LineShape struct {
	Links      int
	SingleItem bool
	Words      string
}

func LineShapes(index []byte) map[int]LineShape {
	links, _ := parseIndex(index)
	lines := strings.Split(strings.ReplaceAll(string(index), "\r\n", "\n"), "\n")
	out := map[int]LineShape{}
	for _, l := range links {
		s, seen := out[l.line]
		if !seen {
			raw := lines[l.line-1]
			s.SingleItem = strings.HasPrefix(raw, "- ") || strings.HasPrefix(raw, "* ")
			if l.line < len(lines) {
				next := lines[l.line]
				if strings.TrimSpace(next) != "" && strings.TrimLeft(next, " \t") != next {
					s.SingleItem = false
				}
			}
			s.Words = wikiLink.ReplaceAllString(markdownLink.ReplaceAllString(l.text, "$1"), "$1")
		}
		s.Links++
		out[l.line] = s
	}
	return out
}

type superseding struct {
	by       []string
	evidence []string
}

func supersessions(notes []note, extra []Supersession, resolve func(string) string) map[string]*superseding {
	out := map[string]*superseding{}
	add := func(p, by, ev string) {
		s := out[p]
		if s == nil {
			s = &superseding{}
			out[p] = s
		}
		if by != "" && by != p {
			s.by = appendUnique(s.by, by)
		}
		s.evidence = appendUnique(s.evidence, ev)
	}
	for _, n := range notes {
		for _, ref := range n.supersedes {
			if p := resolve(ref); p != "" && p != n.path {
				add(p, n.path, n.path+" front matter supersedes: "+ref)
			}
		}
		for _, ref := range n.supersededBy {
			add(n.path, resolve(ref), n.path+" front matter superseded_by: "+ref)
		}
		if strings.EqualFold(n.status, "superseded") {
			add(n.path, "", n.path+" front matter status: superseded")
		}
	}
	for _, s := range extra {
		if len(s.By) == 0 {
			add(s.Path, "", s.Evidence)
		}
		for _, b := range s.By {
			add(s.Path, b, s.Evidence)
		}
	}
	return out
}

func groups(r *Report, notes []note, superseded map[string]*superseding, indexed map[string][]Line, kind string, key func(*note) (string, string)) []Finding {
	byKey := map[string][]*note{}
	evidence := map[string]string{}
	var order []string
	for i := range notes {
		n := &notes[i]
		k, ev := key(n)
		if k == "" {
			continue
		}
		if _, ok := superseded[n.path]; ok {
			continue
		}
		if _, ok := byKey[k]; !ok {
			order = append(order, k)
		}
		byKey[k] = append(byKey[k], n)
		evidence[n.path] = ev
	}
	var out []Finding
	for _, k := range order {
		g := byKey[k]
		if len(g) < 2 {
			continue
		}
		pinned := false
		for _, n := range g {
			if cortexdedupe.Pinned(n.name + " " + n.description) {
				pinned = true
			}
		}
		if pinned {
			r.SkippedPinned++
			continue
		}
		f := Finding{Kind: kind, Action: ActionMergeSupersede}
		for _, n := range g {
			f.Paths = append(f.Paths, n.path)
			f.Evidence = append(f.Evidence, evidence[n.path])
			f.Lines = append(f.Lines, indexed[n.path]...)
		}
		sort.SliceStable(f.Lines, func(i, j int) bool { return f.Lines[i].Number < f.Lines[j].Number })
		f.Survivor, f.Reason = survivor(g, indexed)
		out = append(out, f)
	}
	return out
}

func survivor(g []*note, indexed map[string][]Line) (string, string) {
	c := append([]*note(nil), g...)
	sort.SliceStable(c, func(i, j int) bool {
		if !c[i].modified.Equal(c[j].modified) {
			return c[i].modified.After(c[j].modified)
		}
		return len(indexed[c[i].path]) > 0 && len(indexed[c[j].path]) == 0
	})
	switch {
	case c[0].modified.After(c[1].modified):
		return c[0].path, "newer"
	case len(indexed[c[0].path]) > 0 && len(indexed[c[1].path]) == 0:
		return c[0].path, "indexed"
	}
	return c[0].path, "first by path"
}

func parseNotes(files []File) []note {
	out := make([]note, 0, len(files))
	for _, f := range files {
		if f.Path == IndexName {
			continue
		}
		n, ok := parseFrontMatter(string(f.Content))
		if !ok {
			continue
		}
		n.path = f.Path
		n.topLevel = !strings.Contains(f.Path, "/")
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func parseFrontMatter(text string) (note, bool) {
	var n note
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return n, false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return n, false
	}
	var modified string
	var list *[]string
	for _, raw := range strings.Split(text[4:4+end], "\n") {
		line := strings.TrimSpace(raw)
		if list != nil && strings.HasPrefix(line, "- ") {
			*list = append(*list, unquote(strings.TrimPrefix(line, "- ")))
			continue
		}
		list = nil
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "name":
			n.name = unquote(v)
		case "description":
			n.description = unquote(v)
		case "status":
			n.status = unquote(v)
		case "modified":
			modified = unquote(v)
		case "supersedes":
			n.supersedes, list = parseList(v, &n.supersedes)
		case "superseded_by", "supersededBy":
			n.supersededBy, list = parseList(v, &n.supersededBy)
		}
	}
	n.modified = noteTime(modified, n.description)
	return n, n.name != "" || n.description != ""
}

func parseList(v string, dst *[]string) ([]string, *[]string) {
	if v == "" {
		return *dst, dst
	}
	v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	out := *dst
	for _, part := range strings.Split(v, ",") {
		if p := unquote(part); p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

func unquote(s string) string {
	return strings.Trim(strings.TrimSpace(s), `"'`)
}

func noteTime(modified, description string) time.Time {
	if t, err := time.Parse(time.RFC3339, modified); err == nil {
		return t.UTC()
	}
	for _, s := range []string{modified, datePattern.FindString(description)} {
		if len(s) >= 10 {
			if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

func parseIndex(index []byte) ([]link, int) {
	text := strings.ReplaceAll(string(index), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var out []link
	count := 0
	for i, raw := range lines {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		count++
		first := true
		for _, m := range markdownLink.FindAllStringSubmatch(raw, -1) {
			out = append(out, link{line: i + 1, text: strings.TrimSpace(raw), target: m[2], first: first})
			first = false
		}
		for _, m := range wikiLink.FindAllStringSubmatch(raw, -1) {
			out = append(out, link{line: i + 1, text: strings.TrimSpace(raw), target: m[1], wiki: true, first: first})
			first = false
		}
	}
	return out, count
}

func localTarget(target string) (string, string, bool) {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") {
		return "", "", false
	}
	anchor := ""
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target, anchor = target[:i], target[i:]
	}
	if u, err := url.PathUnescape(target); err == nil {
		target = u
	}
	if target == "" || strings.Contains(target, "\\") {
		return "", "", false
	}
	clean := path.Clean(target)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", "", false
	}
	return clean, anchor, true
}

func nameKeys(n *note) []string {
	keys := []string{slug(strings.TrimSuffix(path.Base(n.path), path.Ext(n.path)))}
	if n.name != "" && slug(n.name) != keys[0] {
		keys = append(keys, slug(n.name))
	}
	return keys
}

func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".md")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func normaliseText(s string) string {
	s = datePattern.ReplaceAllString(strings.ToLower(s), " ")
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

func proposedLine(n note) string {
	title := strings.ReplaceAll(n.name, "-", " ")
	if title == "" {
		title = strings.ReplaceAll(strings.TrimSuffix(path.Base(n.path), ".md"), "-", " ")
	}
	if r, size := utf8.DecodeRuneInString(title); r != utf8.RuneError {
		title = string(unicode.ToUpper(r)) + title[size:]
	}
	return "- [" + title + "](" + n.path + ") — " + clip(n.description, maxProposedDesc)
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimSpace(cut) + "…"
}

func clipLines(lines []Line) []Line {
	for i := range lines {
		lines[i].Text = clip(lines[i].Text, maxLineBytes)
	}
	return lines
}

func anyPinned(lines []Line) bool {
	for _, l := range lines {
		if cortexdedupe.Pinned(l.Text) {
			return true
		}
	}
	return false
}

func containsLine(lines []Line, n int) bool {
	for _, l := range lines {
		if l.Number == n {
			return true
		}
	}
	return false
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func proposalFile(f Finding) string {
	paths := append([]string(nil), f.Paths...)
	sort.Strings(paths)
	sum := sha256.Sum256([]byte(f.Kind + "\x00" + f.Target + "\x00" + strings.Join(paths, "\x00")))
	return ProposalPrefix + hex.EncodeToString(sum[:8]) + ".json"
}

func ProposalJSON(f Finding) []byte {
	b, _ := json.MarshalIndent(struct {
		V                int    `json:"v"`
		Type             string `json:"type"`
		RuntimeAuthority string `json:"runtimeAuthority"`
		Finding
	}{1, "index_proposal", RuntimeAuthority, f}, "", "  ")
	return append(b, '\n')
}

type Target struct {
	Line int
	Path string
	Text string
}

func NoteResolver(files []File) func(ref string) string {
	notes := parseNotes(files)
	byName := map[string][]string{}
	for i := range notes {
		for _, k := range nameKeys(&notes[i]) {
			byName[k] = append(byName[k], notes[i].path)
		}
	}
	for _, f := range files {
		if f.Path == IndexName {
			continue
		}
		k := slug(strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path)))
		if !containsString(byName[k], f.Path) {
			byName[k] = append(byName[k], f.Path)
		}
	}
	return func(ref string) string {
		if c := byName[slug(ref)]; len(c) == 1 {
			return c[0]
		}
		return ""
	}
}

func IndexTargets(index []byte, files []File) []Target {
	resolve := NoteResolver(files)
	links, _ := parseIndex(index)
	var out []Target
	for _, l := range links {
		if l.wiki {
			p := resolve(l.target)
			if p == "" {
				p = slug(l.target) + ".md"
			}
			out = append(out, Target{Line: l.line, Path: p, Text: l.text})
			continue
		}
		if rel, _, ok := localTarget(l.target); ok {
			out = append(out, Target{Line: l.line, Path: rel, Text: l.text})
		}
	}
	return out
}

func LocalTarget(target string) (string, bool) {
	rel, _, ok := localTarget(target)
	return rel, ok
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
