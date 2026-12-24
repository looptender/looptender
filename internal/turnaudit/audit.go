package turnaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/winbatch"
)

const (
	KindCommitment    = "commitment"
	KindCorrection    = "correction"
	maxBatchTurns     = 12
	firstBatchTurns   = 4
	maxBatchBytes     = 24 << 10
	estimateHeadroom  = 1.5
	maxClaimBytes     = 300
	maxCueBytes       = 120
	DefaultMaxCostUSD = 0.50
	HardMaxCostUSD    = 5.00
)

type Judge interface {
	Judge(ctx context.Context, system, prompt string, budgetUSD float64) (Reply, error)
}

type Reply struct {
	Text    string
	CostUSD float64
}

type Finding struct {
	TurnID            string `json:"turnId"`
	SessionID         string `json:"sessionId"`
	Start             string `json:"start"`
	Kind              string `json:"kind"`
	Claim             string `json:"claim"`
	Cue               string `json:"cue"`
	Standing          bool   `json:"standing"`
	Covered           bool   `json:"coveredByMemory"`
	CoveredBy         string `json:"coveredBy,omitempty"`
	CaughtByCheckTurn bool   `json:"caughtByCheckTurn"`
	Proposal          string `json:"proposal,omitempty"`
}

type Outcome struct {
	TurnsSent    int
	Calls        int
	FailedCalls  int
	StartRefused string
	CostUSD      float64
	StoppedAtCap bool
	Findings     []Finding
}

type verdict struct {
	ID         string `json:"id"`
	Commitment bool   `json:"commitment"`
	Correction bool   `json:"correction"`
	Standing   bool   `json:"standing"`
	Claim      string `json:"claim"`
	Cue        string `json:"cue"`
}

const SystemPrompt = `You review excerpts of conversations between a person and a coding agent. For each turn, decide two things.
commitment: the agent's own text makes a standing promise about how it will work from now on, beyond the current task (for example "from now on I'll run the linter before every push"). A step it will take in this task, a plan, or a promise about one file, branch or pull request is not a standing commitment.
correction: the person's message corrects how the agent works, in a way that should change its behaviour in future sessions (for example "why did you push without asking", "stop asking me to run things", "I told you to keep replies short"). A question, a new request, a bug report about software, or approval is not a correction.
For each turn you include, also check standing: true only when the rule should still apply in later sessions and other tasks. false when, on a second look, it is one-off after all: it is about the current task, one file, branch, pull request, run, lane, preview or message; it ends when that work ends; or it holds only until a condition is met, such as a decision, an install or a release.
Answer with only a JSON array. Include only turns where commitment or correction is true: [{"id":"…","commitment":true|false,"correction":true|false,"standing":true|false,"claim":"one sentence stating the rule to remember, in the imperative","cue":"the shortest exact words that signal it"}]. Answer [] when no turn qualifies.`

func Run(ctx context.Context, judge Judge, candidates []Candidate, maxCostUSD float64) Outcome {
	var out Outcome
	var bytesSent int
	for _, batch := range batches(candidates) {
		if ctx.Err() != nil {
			break
		}
		remaining := maxCostUSD - out.CostUSD
		prompt := Prompt(batch)
		if remaining <= 0 {
			out.StoppedAtCap = true
			break
		}
		if bytesSent > 0 && out.CostUSD/float64(bytesSent)*float64(len(prompt))*estimateHeadroom > remaining {
			out.StoppedAtCap = true
			break
		}
		reply, err := judge.Judge(ctx, SystemPrompt, prompt, remaining)
		out.Calls++
		out.CostUSD += reply.CostUSD
		bytesSent += len(prompt)
		if err != nil {
			out.FailedCalls++
			if errors.Is(err, winbatch.ErrUnsafe) {
				out.StartRefused = err.Error()
			}
			if reply.CostUSD == 0 {
				break
			}
			continue
		}
		out.TurnsSent += len(batch)
		verdicts, err := parseVerdicts(reply.Text)
		if err != nil {
			out.FailedCalls++
			continue
		}
		out.Findings = append(out.Findings, findings(batch, verdicts)...)
	}
	return out
}

func batches(candidates []Candidate) [][]Candidate {
	var out [][]Candidate
	var cur []Candidate
	size := 0
	limit := firstBatchTurns
	for _, c := range candidates {
		n := len(c.Person) + len(c.Assistant) + 64
		if len(cur) > 0 && (len(cur) >= limit || size+n > maxBatchBytes) {
			out = append(out, cur)
			cur, size, limit = nil, 0, maxBatchTurns
		}
		cur = append(cur, c)
		size += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func Prompt(batch []Candidate) string {
	var b strings.Builder
	for _, c := range batch {
		fmt.Fprintf(&b, "<turn id=%q>\n", c.ID)
		if c.Person != "" {
			fmt.Fprintf(&b, "<person>\n%s\n</person>\n", c.Person)
		}
		if c.Assistant != "" {
			fmt.Fprintf(&b, "<agent>\n%s\n</agent>\n", c.Assistant)
		}
		b.WriteString("</turn>\n")
	}
	return b.String()
}

func parseVerdicts(text string) ([]verdict, error) {
	open := strings.IndexByte(text, '[')
	end := strings.LastIndexByte(text, ']')
	if open < 0 || end < open {
		return nil, errors.New("no JSON array in the reply")
	}
	var vs []verdict
	if err := json.Unmarshal([]byte(text[open:end+1]), &vs); err != nil {
		return nil, err
	}
	return vs, nil
}

func findings(batch []Candidate, verdicts []verdict) []Finding {
	byID := map[string]Candidate{}
	for _, c := range batch {
		byID[c.ID] = c
	}
	var out []Finding
	done := map[string]bool{}
	for _, v := range verdicts {
		c, ok := byID[v.ID]
		if !ok {
			continue
		}
		for _, kind := range v.kinds(c) {
			key := c.ID + kind
			if done[key] {
				continue
			}
			done[key] = true
			caught := len(c.CaughtCommitments) > 0
			if kind == KindCorrection {
				caught = len(c.CaughtCorrections) > 0
			}
			out = append(out, Finding{
				TurnID:            c.ID,
				SessionID:         c.SessionID,
				Start:             c.Start.UTC().Format("2006-01-02T15:04:05Z"),
				Kind:              kind,
				Standing:          v.Standing,
				Claim:             clip(oneLine(v.Claim), maxClaimBytes),
				Cue:               clip(oneLine(v.Cue), maxCueBytes),
				CaughtByCheckTurn: caught,
			})
		}
	}
	return out
}

func (v verdict) kinds(c Candidate) []string {
	var out []string
	if v.Commitment && c.Assistant != "" {
		out = append(out, KindCommitment)
	}
	if v.Correction && c.Person != "" {
		out = append(out, KindCorrection)
	}
	return out
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
