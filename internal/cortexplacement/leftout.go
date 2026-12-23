package cortexplacement

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

var recordFence = regexp.MustCompile("(?ms)^```cortex-record[^\n]*\n.*?^```[ \t]*$")

var everydayWords = map[string]bool{
	"person": true, "only": true, "until": true, "should": true, "cannot": true,
	"decide": true, "decides": true, "required": true, "requires": true,
	"refuse": true, "allowed": true, "disallowed": true,
	"preference": true, "preferences": true, "prefers": true, "wants": true,
}

func LeftOut(files []cortexindex.File, records []cortexrecords.EvaluatedRecord, recordsUnread bool, supersession []cortexindex.Supersession) []cortexindex.LeftOut {
	superseded := cortexindex.Superseded(files, supersession)
	byPath := map[string][]cortexrecords.EvaluatedRecord{}
	for _, r := range records {
		byPath[r.RelativePath] = append(byPath[r.RelativePath], r)
	}
	var out []cortexindex.LeftOut
	for _, f := range files {
		if f.Path == cortexindex.IndexName {
			continue
		}
		mark, ok := cortexindex.ParseLeftOut(f.Content)
		if !ok {
			continue
		}
		m := cortexindex.LeftOut{Path: f.Path, Reason: mark.Reason, Problem: mark.Problem}
		if m.Problem == "" && !superseded[f.Path] {
			m.Rule = mustStayIndexed(f, byPath[f.Path], recordsUnread)
		}
		out = append(out, m)
	}
	return out
}

func mustStayIndexed(f cortexindex.File, records []cortexrecords.EvaluatedRecord, recordsUnread bool) string {
	content := bytes.ReplaceAll(f.Content, []byte("\r\n"), []byte("\n"))
	if recordsUnread && hasRecordBlock(cortexrecall.File{Content: content}) {
		return "its records could not be read, so a rule or decision in them cannot be ruled out"
	}
	var claims []string
	for _, r := range records {
		if r.Status == cortexrecords.StatusSuperseded || len(r.AssertedSupersededBy) > 0 {
			continue
		}
		claims = append(claims, r.Claim)
		if !plainRecord(r) {
			return "it holds a " + string(r.Kind) + " record that is not a plain fact or work artifact"
		}
	}
	fm, body := cortexrecall.ParseFrontMatter(content)
	switch strings.ToLower(fm.Type) {
	case "reference", "project":
	case "":
		return "it has no type; only a reference or project note can be left out"
	default:
		return "its type is " + fm.Type + "; only a reference or project note can be left out"
	}
	if readsAsRule(f.Path + "\n" + fm.Name + "\n" + fm.Description) {
		return "its path, name or description has a word for a rule, hold, decision or obligation"
	}
	if hasRuleWords(recordFence.ReplaceAllString(body, "\n")+"\n"+strings.Join(claims, "\n"), everydayWords) {
		return "its text has a word for a rule, hold, decision or obligation"
	}
	return ""
}
