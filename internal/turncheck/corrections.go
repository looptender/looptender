package turncheck

import (
	"regexp"
	"sort"
	"strings"
)

const maxCorrectionMessageBytes = 2000

type correctionRule struct {
	label   string
	pattern *regexp.Regexp
	unless  *regexp.Regexp
}

var (
	taggedBlockRE   = regexp.MustCompile(`(?s)<([A-Za-z][\w-]*)(?:\s[^>]*)?>.*?</([A-Za-z][\w-]*)>`)
	selfTagRE       = regexp.MustCompile(`<[A-Za-z][\w-]*(?:\s[^>]*)?/?>`)
	notFromPersonRE = regexp.MustCompile(`^\s*(?:\[bb |\[Request interrupted|Please continue\. Automatic |You are (?:a|an|the) |#{1,6} |(?:Task|Context|Rules|Brief|Goal|Role):|Work in /|<task-notification|<command-name>|<local-command|Caveat: The messages below|This session is being continued from a previous conversation)`)

	you = `(?:you|u|oyu|yuo|ya)`

	correctionRules = []correctionRule{
		{"why did you", regexp.MustCompile(`(?i)\bwhy (?:did|didn'?t|did not|are|aren'?t|were|weren'?t|do|don'?t|have|haven'?t|is|isn'?t|has|hasn'?t) ` + you + `\b`), regexp.MustCompile(`(?i)^why (?:do|are|would|did) ` + you + ` (?:think|recommend|suggest|prefer|want|need|say|expect|guess|like|pick|choose|mean)\b|^why (?:do|are) ` + you + ` (?:asking|here)\b`)},
		{"I told you", regexp.MustCompile(`(?i)\bI(?: (?:already|just|literally|clearly))? (?:told|asked) ` + you + `\b|\bI'?ve (?:already )?told ` + you + `\b|\bhow many times\b`), regexp.MustCompile(`(?i)^I (?:told|asked) ` + you + ` (?:about|earlier about|that I|I|for|if|whether|a question)\b|^how many times (?:does|do|did|is|are|has|have|will|would|can|should) (?:it|the|this|that|we|they|a|an|each|every)\b`)},
		{"I said", regexp.MustCompile(`(?i)(?:^|[,;:]\s*|\b(?:but|no|and)\s+)I (?:already |literally |clearly |specifically )?said (?:not|no|to|don'?t|do not|we|you|before|earlier|already|that)\b|\bas I said\b|\blike I said\b`), nil},
		{"you forgot", regexp.MustCompile(`(?i)\b` + you + ` (?:forgot|missed|ignored|skipped|didn'?t (?:read|check|follow|listen|record|save|use|test|ask)|did not (?:read|check|follow|listen|record|save|use|test|ask)|keep (?:on )?\w+ing|still (?:haven'?t|didn'?t|aren'?t|are not|did not|have not)|were supposed to|(?:should(?:n'?t| not)? have|should'?ve) (?:asked|checked|read|saved|recorded|tested|waited|told|run|ran|used|followed|stopped|kept|written|added|left|noticed|caught|looked|verified|done|said|mentioned|known))\b`), regexp.MustCompile(`(?i)` + you + ` keep (?:going|working|it|the|them|this|that|me|us|track|in mind|an eye)\b`)},
		{"stop doing", regexp.MustCompile(`(?i)(?:^|[,;:.!]\s*|\b(?:please|pls)\s+)stop \w+ing\b|\bstop doing (?:that|this)\b`), regexp.MustCompile(`(?i)\bstop (?:the|it|this|that|all|any|running the|working on)\b`)},
		{"that's wrong", regexp.MustCompile(`(?i)\b(?:that|this|it)(?:'?s| is| was) (?:wrong|incorrect|not (?:right|correct|what I (?:asked|said|meant|wanted)))\b|\bnot what I (?:asked|said|meant|wanted)\b|\b` + you + `(?:'?re| are) (?:wrong|not listening)\b`), regexp.MustCompile(`(?i)\bwhat(?:'?s| is) wrong\b|\b(?:if|whether|unless) (?:that|this|it)(?:'?s| is) wrong\b|(?:that|this|it)(?:'?s| is| was) wrong\?`)},
		{"don't … again", regexp.MustCompile(`(?i)\b(?:dont|don't|do not|never)\b[^.!?\n]{0,80}(?:\b(?:again|anymore|in future|in the future|from now on|going forward|every time)\b|\bany more\s*(?:[.!?,;]|$))`), regexp.MustCompile(`(?i)\b(?:dont|don't|do not) (?:worry|know|think|mind|care|need|have|understand|get|see)\b|\bnever (?:mind|heard|been)\b|\bdo(?:nt|n't| not) (?:want|need) to\b`)},
		{"don't ever", regexp.MustCompile(`(?i)\b(?:dont|don't|do not) ever\b|\bnever (?:ever )?(?:do|push|merge|commit|delete|use|add|write|run|ask|say|touch|close|make) (?:that|this|it|anything|those|these)\b`), nil},
		{"add a rule", regexp.MustCompile(`(?i)\b(?:add|make|write|save|record|create) (?:it |that |this )?(?:as )?(?:a|an|the) (?:rule|memory|standing rule|lesson)\b|\bremember (?:this|that)\s*(?:[.!]|$)|\bremember\b[^.!?\n]{0,80}\b(?:next time|from now on|going forward|always|never|in future|in the future|for the future|every time)\b`), regexp.MustCompile(`(?i)\bdo ` + you + ` remember\b|\bremember when\b`)},
	}
)

func Corrections(message string) []string {
	text := PersonProse(message)
	if text == "" {
		return []string{}
	}
	seen := map[string]bool{}
	for _, sentence := range sentences(text) {
		for _, r := range correctionRules {
			loc := r.pattern.FindStringIndex(sentence)
			if loc == nil {
				continue
			}
			if r.unless != nil && r.unless.MatchString(sentence[loc[0]:]) {
				continue
			}
			seen[r.label] = true
		}
	}
	out := make([]string, 0, len(seen))
	for label := range seen {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

func PersonProse(message string) string {
	if notFromPersonRE.MatchString(message) {
		return ""
	}
	if len(message) > maxCorrectionMessageBytes {
		return ""
	}
	message = taggedBlockRE.ReplaceAllStringFunc(message, func(block string) string {
		m := taggedBlockRE.FindStringSubmatch(block)
		if m[1] != m[2] {
			return block
		}
		return "\n"
	})
	message = selfTagRE.ReplaceAllString(message, " ")
	return strings.TrimSpace(Prose(message))
}

func ProseSentences(text string) []string {
	var out []string
	for _, s := range sentences(Prose(text)) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func FirstPersonFuture(sentence string) bool {
	return firstPersonFutureRE.MatchString(sentence)
}
