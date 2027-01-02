package cortexplacement

import (
	"bytes"
	"path"
	"strings"
	"unicode"

	"github.com/looptender/looptender/internal/cortexdedupe"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

var ruleWords = map[string]bool{
	"owner": true, "owners": true, "person": true,
	"decide": true, "decides": true, "decided": true, "decision": true, "decisions": true,
	"rule": true, "rules": true, "ruling": true, "policy": true, "policies": true, "standing": true,
	"must": true, "never": true, "always": true, "cannot": true, "shall": true,
	"should": true, "only": true, "until": true,
	"mandatory": true, "required": true, "requires": true, "forbid": true, "forbids": true, "forbidden": true,
	"prohibited": true, "refuse": true, "allowed": true, "disallowed": true,
	"agreed": true, "agreement": true, "commitment": true, "commitments": true, "promise": true, "promised": true,
	"obligation": true, "obligations": true, "instruction": true, "instructions": true, "consent": true,
	"preference": true, "preferences": true, "prefers": true, "wants": true,
}

func hasRecordBlock(f cortexrecall.File) bool {
	return bytes.Contains(f.Content, []byte("```cortex-record"))
}

func (p *planner) protected(f cortexrecall.File, line string) string {
	fm, _ := cortexrecall.ParseFrontMatter(f.Content)
	records := p.records[f.Path]
	for _, r := range records {
		if !plainRecord(r) {
			return ReasonProtectedRecord
		}
	}
	noteType := strings.ToLower(fm.Type)
	if noteType != "reference" && (noteType != "project" || len(records) == 0) {
		return ReasonUnmarked
	}
	if readsAsRule(f.Path) || readsAsRule(line) || readsAsRule(string(f.Content)) {
		return ReasonRuleWords
	}
	if p.namedInObservation(f.Path, fm.Name) {
		return ReasonNamedMiss
	}
	return ""
}

func plainRecord(r cortexrecords.EvaluatedRecord) bool {
	if r.Kind != cortexrecords.KindFact && r.Kind != cortexrecords.KindWorkArtifact {
		return false
	}
	if r.Provenance.Kind != cortexrecords.ProvenanceAgentClaim && r.Provenance.Kind != cortexrecords.ProvenanceArtifactReceipt {
		return false
	}
	return r.FireOn == nil && r.Feedback == nil
}

func readsAsRule(text string) bool {
	return hasRuleWords(text, nil)
}

func hasRuleWords(text string, except map[string]bool) bool {
	if cortexdedupe.Pinned(text) {
		return true
	}
	lowered := strings.NewReplacer("can't", "cannot", "can’t", "cannot", "shan't", "shall not", "shan’t", "shall not", "n't", " not", "n’t", " not").Replace(strings.ToLower(text))
	words := strings.FieldsFunc(lowered, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, w := range words {
		if (ruleWords[w] && !except[w]) || (w == "not" && i > 0 && (words[i-1] == "do" || words[i-1] == "should")) {
			return true
		}
	}
	return false
}

func (p *planner) namedInObservation(notePath, name string) bool {
	names := []string{strings.TrimSuffix(path.Base(notePath), path.Ext(notePath))}
	if name != "" {
		names = append(names, name)
	}
	for _, r := range p.records[notePath] {
		names = append(names, r.ID)
	}
	for _, r := range p.in.Records {
		if r.Feedback == nil || r.Feedback.Stage != "observation" {
			continue
		}
		text := r.Claim + "\n" + r.Provenance.SourceRef + "\n" + r.Provenance.VerbatimStatement
		if r.Verification != nil {
			text += "\n" + r.Verification.Ref
		}
		for _, n := range names {
			if strings.Contains(strings.ToLower(text), strings.ToLower(n)) {
				return true
			}
		}
	}
	return false
}
