package cortexrecall

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !isWordRune(r) })
}

func wordForms(w string) []string {
	forms := []string{w}
	add := func(base string, minRunes int) {
		if utf8.RuneCountInString(base) >= minRunes {
			forms = append(forms, base)
		}
	}
	if base, ok := strings.CutSuffix(w, "ies"); ok {
		add(base+"y", 2)
	}
	if base, ok := strings.CutSuffix(w, "es"); ok && endsSibilant(base) {
		add(base, 2)
	}
	if base, ok := strings.CutSuffix(w, "s"); ok && !strings.HasSuffix(base, "s") {
		add(base, 2)
	}
	if base, ok := strings.CutSuffix(w, "ied"); ok {
		add(base+"y", 2)
	}
	for _, suffix := range []string{"ed", "ing"} {
		if base, ok := strings.CutSuffix(w, suffix); ok {
			add(base, 3)
			add(base+"e", 3)
			if undoubled, ok := withoutDoubledEnd(base); ok {
				add(undoubled, 3)
			}
		}
	}
	return forms
}

func withoutDoubledEnd(s string) (string, bool) {
	last, n := utf8.DecodeLastRuneInString(s)
	prev, _ := utf8.DecodeLastRuneInString(s[:len(s)-n])
	if n == 0 || last != prev {
		return "", false
	}
	return s[:len(s)-n], true
}

func endsSibilant(s string) bool {
	for _, end := range []string{"s", "x", "z", "ch", "sh"} {
		if strings.HasSuffix(s, end) {
			return true
		}
	}
	return false
}

type termMatcher struct {
	term  string
	forms map[string]bool
}

func newTermMatcher(term string) termMatcher {
	m := termMatcher{term: term, forms: map[string]bool{}}
	for _, f := range wordForms(term) {
		m.forms[f] = true
	}
	return m
}

func (m termMatcher) matches(word string) bool {
	for _, f := range wordForms(word) {
		if m.forms[f] {
			return true
		}
	}
	return false
}

func matchers(ts []string) []termMatcher {
	out := make([]termMatcher, len(ts))
	for i, t := range ts {
		out[i] = newTermMatcher(t)
	}
	return out
}

func countMatches(m termMatcher, wordCounts map[string]int) int {
	n := 0
	for w, c := range wordCounts {
		if m.matches(w) {
			n += c
		}
	}
	return n
}

func wordCounts(s string) map[string]int {
	counts := map[string]int{}
	for _, w := range words(s) {
		counts[w]++
	}
	return counts
}

func lineMatchesAny(line string, ms []termMatcher) bool {
	for _, w := range words(line) {
		for _, m := range ms {
			if m.matches(w) {
				return true
			}
		}
	}
	return false
}
