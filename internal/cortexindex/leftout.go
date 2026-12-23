package cortexindex

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	LeftOutKey            = "left_out_of_index"
	MaxLeftOutReasonBytes = 200
)

type LeftOutMark struct {
	Reason  string
	Problem string
}

type LeftOut struct {
	Path    string
	Reason  string
	Problem string
	Rule    string
}

type LeftOutNote struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

var notAReason = map[string]bool{
	"true": true, "false": true, "yes": true, "no": true, "on": true, "off": true,
	"y": true, "n": true, "null": true, "none": true,
}

func ParseLeftOut(content []byte) (LeftOutMark, bool) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return LeftOutMark{}, false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return LeftOutMark{}, false
	}
	lines := strings.Split(text[4:4+end], "\n")
	var mark LeftOutMark
	found := false
	parent := ""
	for i, raw := range lines {
		k, v, ok := strings.Cut(raw, ":")
		if !ok {
			continue
		}
		indent := indentation(raw)
		k = strings.TrimSpace(k)
		if indent == 0 {
			parent = k
		}
		if k != LeftOutKey {
			continue
		}
		switch {
		case found:
			return LeftOutMark{Problem: "the key appears more than once"}, true
		case indent > 0 && parent != "metadata":
			mark = LeftOutMark{Problem: "the key belongs at the top level or under metadata"}
		case continues(lines[i+1:], indent):
			mark = LeftOutMark{Problem: "the reason must fit on one line"}
		default:
			mark = leftOutReason(strings.TrimSpace(v))
		}
		found = true
	}
	return mark, found
}

func leftOutReason(v string) LeftOutMark {
	problem := func(s string) LeftOutMark { return LeftOutMark{Problem: s} }
	if v != "" && strings.ContainsRune(`"'`, rune(v[0])) {
		if len(v) < 2 || v[len(v)-1] != v[0] {
			return problem("the reason has an unclosed quote")
		}
		v = strings.TrimSpace(v[1 : len(v)-1])
	} else if v != "" && strings.ContainsRune("[{|>&*!%@`", rune(v[0])) {
		return problem("the value must be plain text")
	}
	switch {
	case v == "":
		return problem("no reason is given")
	case notAReason[strings.ToLower(v)] || !strings.ContainsFunc(v, unicode.IsLetter):
		return problem("the value must be a short reason in words")
	case len(v) > MaxLeftOutReasonBytes:
		return problem(fmt.Sprintf("the reason is over %d bytes", MaxLeftOutReasonBytes))
	case !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }):
		return problem("the reason has characters that cannot be shown")
	}
	return LeftOutMark{Reason: v}
}

func indentation(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func continues(rest []string, indent int) bool {
	for _, line := range rest {
		if strings.TrimSpace(line) != "" {
			return indentation(line) > indent
		}
	}
	return false
}

func (r *Report) checkLeftOut(marks []LeftOut, byPath map[string]*note, indexed map[string][]Line, superseded map[string]*superseding) map[string]bool {
	settled := map[string]bool{}
	for _, m := range marks {
		said := m.Path + " front matter " + LeftOutKey + ": " + m.Reason
		f := Finding{Target: m.Path, Paths: []string{m.Path}, Lines: indexed[m.Path]}
		_, old := superseded[m.Path]
		switch {
		case m.Problem != "":
			f.Kind, f.Action, f.Reason = FindingLeftOutUnreadable, ActionFixMark, "counted as not marked"
			f.Evidence = []string{m.Path + " front matter " + LeftOutKey + ": " + m.Problem}
		case len(f.Lines) > 0:
			settled[m.Path] = true
			f.Kind, f.Action, f.Reason = FindingLeftOutIndexed, ActionRemoveLineOrMark, "the note says it is left out, but the index links it"
			f.Evidence = []string{said}
			if m.Rule != "" || anyPinned(f.Lines) {
				f.Action = ActionRemoveMark
			}
			if m.Rule != "" {
				f.Evidence = append(f.Evidence, m.Rule)
			}
		case m.Rule != "" && !old:
			settled[m.Path] = true
			f.Kind, f.Action, f.Reason = FindingLeftOutRule, ActionAddLineRemoveMark, "leaving it out hides it from a session"
			f.Evidence = []string{said, m.Rule}
			if n := byPath[m.Path]; n != nil && n.description != "" {
				f.ProposedLine = proposedLine(*n)
			}
		default:
			settled[m.Path] = true
			r.LeftOut++
			r.LeftOutNotes = append(r.LeftOutNotes, LeftOutNote{Path: m.Path, Reason: m.Reason})
			continue
		}
		r.Findings = append(r.Findings, f)
	}
	return settled
}
