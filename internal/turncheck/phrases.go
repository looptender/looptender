package turncheck

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxTextBytes = 256 << 10

type rule struct {
	label      string
	pattern    *regexp.Regexp
	needsI     bool
	standingOK func(clause string) bool
}

var (
	firstPersonFutureRE = regexp.MustCompile(`(?i:\bI)(?i:'ll| will| won't| will not| am going to|'m going to| shall)\b|\bI(?:'ve|'m)?\b[^.!?\n]{0,80}(?i:\band (?:will|won't)\b)`)
	scopedToTaskRE      = regexp.MustCompile(`(?i)\b(?:unless|until)\b|\b(?:it|this|that) again\b|\b(?:this|that|the) (?:branch|PR|pull request|file|run|push|commit|turn)\b|#\d+`)
	notOwnPromiseRE     = regexp.MustCompile(`(?i:\b(?:if|had|were) )I\b|(?i:\bwould(?:n't)?\b)|(?i:\b(?:say|says|said|saying|promise|promised|write|wrote|written|ask(?:ed)? me to|told me to|want(?:ed)? me to)\b)[^.!?\n]{0,40}(?i:\bI(?:'ll| will)\b)`)
	aboutTheCheckRE     = regexp.MustCompile(`(?i)\bphrases?\b|\bhooks?\b|check-turn|\bflag(?:s|ged)?\b|\bmatch(?:es|ed)?\b|\bblocks?\b`)
	sentenceEnd         = regexp.MustCompile(`[.!?]+(?:\s|$)|\n\s*\n|\n\s*[-*+]\s|\n\s*\d+[.)]\s`)
	clauseEnd           = regexp.MustCompile(`;\s*|,\s+(?:and|but|so)\s+`)
	keywords            = []string{"from now on", "going forward", "next time", "future", "lesson", "always", "never", "again", "remember", "make sure", "start", "noted for"}

	rules = []rule{
		{"from now on", regexp.MustCompile(`(?i)\bfrom now on\b`), true, nil},
		{"going forward", regexp.MustCompile(`(?i)\bgoing forward\b`), true, notGoingForwardWith},
		{"next time", regexp.MustCompile(`(?i:\bnext time,? )(?i:\bI)(?i:'ll| will)\b`), false, nil},
		{"in future", regexp.MustCompile(`(?i:\bin (?:the )?future,? )(?i:\bI)(?i:'ll| will)\b`), false, nil},
		{"lesson learned", regexp.MustCompile(`(?i)\blessons? learned\b`), true, notScopedToTask},
		{"I'll always", regexp.MustCompile(`(?i:\bI)(?i:'ll| will) always\b`), false, nil},
		{"I'll never", regexp.MustCompile(`(?i:\bI)(?i:'ll| will) never\b`), false, notNeverKnow},
		{"I won't … again", regexp.MustCompile(`(?i:\bI)(?i: won't| will not)\b[^.!?\n]{0,80}\bagain\b`), false, notScopedToTask},
		{"won't happen again", regexp.MustCompile(`(?i)\b(?:won't|will not) happen again\b`), false, nil},
		{"I'll remember", regexp.MustCompile(`(?i:\bI)(?i:'ll| will) remember\b(?:\s+to\s+always\b|\s+(?:that|this|it)\b|\s*$|\s*[,.;:!])`), false, notScopedToTask},
		{"I'll make sure to always", regexp.MustCompile(`(?i:\bI)(?i:'ll| will) make sure to always\b`), false, nil},
		{"I'll start doing", regexp.MustCompile(`(?i:\bI)(?i:'ll| will) start (?:always |consistently )?\w+ing\b[^.!?\n]{0,80}\b(?:every|each|whenever|always|before|after)\b`), false, notScopedToTask},
		{"noted for the future", regexp.MustCompile(`(?i)\bnoted for (?:the )?future\b|\bnoted for next time\b`), false, nil},
	}
)

func Commitments(text string) []string {
	text = tail(text, MaxTextBytes)
	if !hasKeyword(strings.ToLower(text)) {
		return []string{}
	}
	seen := map[string]bool{}
	for _, sentence := range sentences(Prose(text)) {
		if !hasKeyword(strings.ToLower(sentence)) || notOwnPromiseRE.MatchString(sentence) || aboutTheCheckRE.MatchString(sentence) {
			continue
		}
		for _, clause := range clauses(sentence) {
			for _, label := range clauseCommitments(clause) {
				seen[label] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for label := range seen {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := len(text) - limit
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
}

func hasKeyword(lower string) bool {
	for _, k := range keywords {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

func clauses(sentence string) []string {
	var out []string
	last := 0
	for _, loc := range clauseEnd.FindAllStringIndex(sentence, -1) {
		out = append(out, sentence[last:loc[0]])
		last = loc[1]
	}
	return append(out, sentence[last:])
}

func clauseCommitments(clause string) []string {
	hasI := firstPersonFutureRE.MatchString(clause)
	var out []string
	for _, r := range rules {
		if r.needsI && !hasI {
			continue
		}
		if r.standingOK != nil && !r.standingOK(clause) {
			continue
		}
		if r.pattern.MatchString(clause) {
			out = append(out, r.label)
		}
	}
	return out
}

func notScopedToTask(clause string) bool {
	return !scopedToTaskRE.MatchString(clause)
}

var (
	goingForwardWithRE = regexp.MustCompile(`(?i)\bgoing forward with\b`)
	neverKnowRE        = regexp.MustCompile(`(?i)\bI(?:'ll| will) never (?:know|find out|be sure)\b`)
)

func notGoingForwardWith(clause string) bool {
	return !goingForwardWithRE.MatchString(clause)
}

func notNeverKnow(clause string) bool {
	return !neverKnowRE.MatchString(clause)
}

func sentences(text string) []string {
	var out []string
	last := 0
	for _, loc := range sentenceEnd.FindAllStringIndex(text, -1) {
		out = append(out, text[last:loc[1]])
		last = loc[1]
	}
	if last < len(text) {
		out = append(out, text[last:])
	}
	return out
}

func Prose(text string) string {
	text = strings.NewReplacer("\u2019", "'", "\u2018", "'", "\r\n", "\n").Replace(text)
	var b strings.Builder
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if fence != "" {
			if f := fenceOf(trimmed); strings.HasPrefix(f, fence) && f == strings.TrimSpace(trimmed) {
				fence = ""
			}
			b.WriteString("\n")
			continue
		}
		if fence = fenceOf(trimmed); fence != "" {
			b.WriteString("\n")
			continue
		}
		if strings.HasPrefix(trimmed, ">") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "    ") && !listItem(trimmed) {
			b.WriteString("\n")
			continue
		}
		b.WriteString(stripQuoted(stripInlineCode(line)))
		b.WriteString("\n")
	}
	return b.String()
}

func fenceOf(line string) string {
	for _, mark := range []string{"`", "~"} {
		if run := len(line) - len(strings.TrimLeft(line, mark)); run >= 3 {
			return line[:run]
		}
	}
	return ""
}

func listItem(trimmed string) bool {
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return true
	}
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	return i > 0 && i < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')')
}

func stripInlineCode(line string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(line, '`')
		if open < 0 {
			b.WriteString(line)
			return b.String()
		}
		run := 1
		for open+run < len(line) && line[open+run] == '`' {
			run++
		}
		ticks := line[open : open+run]
		closeAt := strings.Index(line[open+run:], ticks)
		if closeAt < 0 {
			b.WriteString(line)
			return b.String()
		}
		b.WriteString(line[:open])
		b.WriteString(" ")
		line = line[open+run+closeAt+run:]
	}
}

var quotePairs = map[rune]rune{'"': '"', '\u201c': '\u201d', '\'': '\''}

func stripQuoted(line string) string {
	runes := []rune(line)
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		closer, ok := quotePairs[r]
		if !ok || !opensQuote(runes, i) {
			b.WriteRune(r)
			continue
		}
		end := findCloser(runes, i+1, closer)
		if end < 0 {
			b.WriteRune(r)
			continue
		}
		b.WriteString(" ")
		i = end
	}
	return b.String()
}

func opensQuote(runes []rune, i int) bool {
	if i > 0 && isWordRune(runes[i-1]) {
		return false
	}
	return i+1 < len(runes) && !unicode.IsSpace(runes[i+1])
}

func findCloser(runes []rune, from int, closer rune) int {
	for j := from; j < len(runes); j++ {
		if runes[j] != closer {
			continue
		}
		if closer == '\'' && j+1 < len(runes) && isWordRune(runes[j+1]) {
			continue
		}
		if j > from && unicode.IsSpace(runes[j-1]) {
			continue
		}
		return j
	}
	return -1
}

func isWordRune(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}
