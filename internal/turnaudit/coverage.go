package turnaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/cortexrecall"
)

const (
	CoverageTopK      = 3
	CoverageThreshold = 0.3
	minCoverageTerms  = 2
)

const CoverageSystemPrompt = `You check whether rules are already recorded in a project's memory. Each finding has a proposed rule and up to three excerpts from memory records. For each finding, decide whether one excerpt already states the same rule: the same behaviour in the same situation, even in other words. A record that only mentions the same topic, states a narrower or different rule, or describes a single past event does not count.
Answer with only a JSON array, one entry per finding: [{"id":"…","covered":true|false,"path":"the record that states it, or empty"}].`

var claimStopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an the and or but if then than so to of in on at by for from with without into onto
		as is are be been being was were it its this that these those there here
		do does did done doing don not no nor never always every each any all some
		before after when whenever while until again first last next now time times
		i me my we our us you your he she they them their it's i'll i'm we'll you'll
		will would should shall can could may might must have has had
		please just only also even still very more most less than instead`) {
		claimStopWords[w] = true
	}
}

func claimQuery(claim string) string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(claim), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '\'' || r > 127)
	}) {
		w = strings.Trim(w, "'")
		if len(w) < 2 || claimStopWords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	if len(out) < minCoverageTerms {
		return ""
	}
	return strings.Join(out, " ")
}

type coverCheck struct {
	finding int
	covers  []cortexrecall.Cover
}

type coverVerdict struct {
	ID      string `json:"id"`
	Covered bool   `json:"covered"`
	Path    string `json:"path"`
}

func MarkCovered(ctx context.Context, judge Judge, out *Outcome, memory []cortexrecall.File, maxCostUSD float64) error {
	var checks []coverCheck
	for i := range out.Findings {
		f := &out.Findings[i]
		f.Covered, f.CoveredBy = false, ""
		q := claimQuery(f.Claim)
		if !f.Standing || q == "" {
			continue
		}
		var near []cortexrecall.Cover
		for _, c := range cortexrecall.Coverage(memory, q, CoverageTopK) {
			if c.Share >= CoverageThreshold {
				near = append(near, c)
			}
		}
		if len(near) > 0 {
			checks = append(checks, coverCheck{finding: i, covers: near})
		}
	}
	if len(checks) == 0 {
		return nil
	}
	remaining := maxCostUSD - out.CostUSD
	if remaining <= 0 {
		out.StoppedAtCap = true
		return errors.New("no budget is left to check the findings against memory")
	}
	reply, err := judge.Judge(ctx, CoverageSystemPrompt, coveragePrompt(out.Findings, checks), remaining)
	out.Calls++
	out.CostUSD += reply.CostUSD
	if err != nil {
		out.FailedCalls++
		return err
	}
	var vs []coverVerdict
	open, end := strings.IndexByte(reply.Text, '['), strings.LastIndexByte(reply.Text, ']')
	if open < 0 || end < open || json.Unmarshal([]byte(reply.Text[open:end+1]), &vs) != nil {
		out.FailedCalls++
		return errors.New("the memory check reply is not a JSON array")
	}
	for _, v := range vs {
		n, err := strconv.Atoi(v.ID)
		if err != nil || n < 1 || n > len(checks) || !v.Covered {
			continue
		}
		c := checks[n-1]
		path := c.covers[0].Path
		for _, cv := range c.covers {
			if cv.Path == v.Path {
				path = cv.Path
			}
		}
		out.Findings[c.finding].Covered, out.Findings[c.finding].CoveredBy = true, path
	}
	return nil
}

func coveragePrompt(findings []Finding, checks []coverCheck) string {
	var b strings.Builder
	for n, c := range checks {
		fmt.Fprintf(&b, "<finding id=\"%d\">\n<rule>%s</rule>\n", n+1, findings[c.finding].Claim)
		for _, cv := range c.covers {
			fmt.Fprintf(&b, "<record path=%q>\n%s\n</record>\n", cv.Path, cv.Excerpt)
		}
		b.WriteString("</finding>\n")
	}
	return b.String()
}
