package cortexdedupe

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var datePattern = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:[tT][0-9:.]+[zZ]?)?\b`)

var dottedNumber = regexp.MustCompile(`\b\d+(?:\.\d+)+\b`)

var stopwords = setOf(
	"a", "an", "and", "are", "as", "at", "be", "been", "but", "by", "for", "from", "has", "have",
	"in", "into", "is", "it", "its", "of", "on", "or", "so", "that", "the", "their", "them", "then",
	"there", "these", "they", "this", "to", "was", "were", "what", "when", "which", "while", "who",
	"will", "with", "we", "our", "you", "your", "he", "she", "his", "her", "i", "me", "my", "do",
	"does", "did", "can", "could", "should", "would", "may", "might", "must", "also", "only", "just",
	"than", "too", "very", "via", "per", "each", "any", "all", "one",
)

var negations = setOf(
	"not", "no", "never", "without", "none", "nothing", "nor", "cannot", "neither",
	"refuse", "refused", "refuses", "refusal", "reject", "rejected", "rejects", "decline", "declined",
	"deny", "denied", "forbid", "forbidden", "prohibit", "prohibited", "stop", "stopped",
)

var antonyms = map[string]string{
	"enable": "enable+", "enabled": "enable+", "disable": "enable-", "disabled": "enable-",
	"allow": "allow+", "allowed": "allow+", "allows": "allow+", "block": "allow-", "blocked": "allow-", "blocks": "allow-",
	"accept": "accept+", "accepted": "accept+",
	"approve": "approve+", "approved": "approve+",
	"yes": "yes+",
	"add": "add+", "added": "add+", "remove": "add-", "removed": "add-", "drop": "add-", "dropped": "add-",
	"include": "include+", "included": "include+", "exclude": "include-", "excluded": "include-",
	"more": "more+", "less": "more-", "fewer": "more-",
	"increase": "increase+", "decrease": "increase-",
	"open": "open+", "close": "open-", "closed": "open-",
	"first": "first+", "last": "first-",
	"min": "min+", "minimum": "min+", "max": "min-", "maximum": "min-",
	"keep": "keep+", "kept": "keep+", "discard": "keep-", "delete": "keep-", "deleted": "keep-",
	"local": "local+", "remote": "local-",
	"public": "public+", "private": "public-",
	"always": "always+", "sometimes": "always-",
	"before": "before+", "after": "before-",
	"required": "required+", "require": "required+", "mandatory": "required+", "optional": "required-",
	"dark": "dark+", "light": "dark-",
	"weekday": "weekday+", "weekdays": "weekday+", "weekend": "weekday-", "weekends": "weekday-",
}

var pinnedPrefixes = []string{"hold", "held", "approv", "authori", "permi", "grant", "signoff"}

var signWords = setOf("sign", "signs", "signed", "signing")

func pinnedWord(w string) bool {
	for _, p := range pinnedPrefixes {
		if strings.HasPrefix(w, p) {
			return true
		}
	}
	return false
}

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

type features struct {
	tokens  []string
	numbers string
	negated bool
	signs   map[string]string
	pinned  bool
}

func analyse(text string) features {
	lowered := strings.ToLower(text)
	lowered = strings.ReplaceAll(lowered, "n't", " not")
	lowered = strings.ReplaceAll(lowered, "n’t", " not")
	lowered = datePattern.ReplaceAllString(lowered, " ")
	words := strings.FieldsFunc(lowered, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	seen := map[string]bool{}
	numbers := map[string]bool{}
	signs := map[string]map[byte]bool{}
	var f features
	for i, w := range words {
		if pinnedWord(w) || (w == "off" && i > 0 && signWords[words[i-1]]) {
			f.pinned = true
		}
		if negations[w] {
			f.negated = true
		}
		if a, ok := antonyms[w]; ok {
			group, sign := a[:len(a)-1], a[len(a)-1]
			if signs[group] == nil {
				signs[group] = map[byte]bool{}
			}
			signs[group][sign] = true
		}
		if isNumber(w) {
			numbers[w] = true
		}
		if stopwords[w] || len(w) < 2 {
			continue
		}
		t := stem(w)
		if !seen[t] {
			seen[t] = true
			f.tokens = append(f.tokens, t)
		}
	}
	for _, n := range dottedNumber.FindAllString(lowered, -1) {
		numbers[n] = true
	}
	sort.Strings(f.tokens)
	f.numbers = joinKeys(numbers)
	f.signs = map[string]string{}
	for group, set := range signs {
		f.signs[group] = string(signString(set))
	}
	return f
}

func signString(set map[byte]bool) []byte {
	var out []byte
	for _, s := range []byte{'+', '-'} {
		if set[s] {
			out = append(out, s)
		}
	}
	return out
}

func opposed(a, b features) bool {
	if a.negated != b.negated || a.numbers != b.numbers {
		return true
	}
	for group, sa := range a.signs {
		if sb, ok := b.signs[group]; ok && sa != sb {
			return true
		}
	}
	return false
}

func isNumber(w string) bool {
	for _, r := range w {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return w != ""
}

func stem(w string) string {
	if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		return w[:len(w)-1]
	}
	return w
}

func joinKeys(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, " ")
}

func Pinned(text string) bool {
	return analyse(text).pinned
}
