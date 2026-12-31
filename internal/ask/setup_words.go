package ask

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	setupListed   = regexp.MustCompile(`(^|\s)1[.)]\s`)
	setupListMark = regexp.MustCompile(`(^|\s)\d{1,2}[.)]\s`)
	setupClause   = regexp.MustCompile(`[,;:!?()\n]|\.(?:\s|$)`)

	setupAddWords    = []string{"add", "adds", "adding", "append", "insert"}
	setupPlaceWords  = slices.Concat(setupAddWords, []string{"put", "also", "another", "extra", "plus", "first", "last", "end", "start", "top", "bottom", "front"})
	setupBeforeWords = []string{"before", "above", "ahead", "front"}
	setupRemoveWords = []string{"remove", "removing", "drop", "dropping", "delete", "without", "out", "off", "rid"}
	setupAllWords    = []string{"both", "all", "each", "every", "everything", "everywhere"}
	setupActiveWords = []string{"active", "running", "working", "coordinators", "loops", "ones", "our", "ours", "my", "mine", "all", "every", "each", "everything", "them", "they", "those"}
	setupNewWords    = []string{"new", "future", "later", "default", "defaults", "upcoming"}
	setupExceptWords = []string{"except", "excluding", "excepting", "besides", "apart"}
)

func setupPlaces(all, some []string) []int {
	out := []int{}
	for i := 0; len(some) > 0 && i+len(some) <= len(all); i++ {
		if slices.Equal(all[i:i+len(some)], some) {
			out = append(out, i)
		}
	}
	return out
}

func setupClauses(text string) [][]string {
	out := [][]string{}
	if setupListed.MatchString(text) {
		text = setupListMark.ReplaceAllString(text, ", ")
	}
	for _, part := range setupClause.Split(text, -1) {
		clause := []string{}
		for _, word := range SetupWords(part) {
			if word == "then" || word == "and" {
				out, clause = append(out, clause), []string{}
				continue
			}
			clause = append(clause, word)
		}
		out = append(out, clause)
	}
	return out
}

func setupIsNumber(word string) bool { return unicode.IsDigit(rune(word[0])) }

func setupAny(words, some []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(some, w) })
}

func (t setupTalk) latest(some []string) bool {
	return len(t.typed) > 0 && setupAny(t.typed[len(t.typed)-1], some)
}

func (t setupTalk) ever(some []string) bool {
	return slices.ContainsFunc(t.typed, func(words []string) bool { return setupAny(words, some) })
}

func (t setupTalk) where(words []string) (string, []string) {
	for i := len(t.typed) - 1; i >= 0; i-- {
		if SetupHasWords(t.typed[i], words) {
			return t.texts[i], t.typed[i]
		}
	}
	return "", nil
}

func (t setupTalk) whole(text string, used []string) (string, []string) {
	words := SetupWords(text)
	said, _ := t.where(words)
	if said == "" {
		return text, nil
	}
	beside := []string{}
	for _, clause := range setupClauses(said) {
		for _, at := range setupPlaces(clause, words) {
			from, to := at, at+len(words)
			for to < len(clause) && setupIsNumber(clause[to]) {
				to++
			}
			if !slices.ContainsFunc(clause[from:to], setupIsNumber) && from > 0 && setupIsNumber(clause[from-1]) && !(from > 1 && slices.Contains([]string{"step", "steps", "number"}, clause[from-2])) {
				from--
			}
			if to-from > len(words) {
				return strings.Join(clause[from:to], " "), nil
			}
			for _, i := range []int{from - 1, to} {
				if i >= 0 && i < len(clause) && !slices.Contains(used, clause[i]) {
					beside = append(beside, clause[i])
				}
			}
		}
	}
	return text, beside
}

func (t setupTalk) effortFor(text, model string, lanes bool) bool {
	level := SetupEffort(text)
	means := func(words []string) bool {
		if level == "" {
			return SetupHasWords(words, SetupWords(text))
		}
		return setupMeans(words, setupEfforts, level)
	}
	near := func(all []string, some []string) bool {
		for _, at := range setupPlaces(all, some) {
			if means(all[at+len(some) : min(len(all), at+len(some)+4)]) {
				return true
			}
		}
		return false
	}
	for _, words := range t.models {
		if means(words) {
			return true
		}
	}
	names := [][]string{SetupWords(model)}
	if t.last != nil {
		for _, old := range setupModelsOf(*t.last) {
			names = append(names, SetupWords(old))
		}
	}
	for i, all := range t.typed {
		if slices.ContainsFunc(names, func(name []string) bool { return near(all, name) }) || lanes && (near(all, []string{"lanes"}) || near(all, []string{"lane"})) {
			return true
		}
		for _, clause := range setupClauses(t.texts[i]) {
			if means(clause) && (setupAny(clause, setupAllWords) && len(clause) <= 8 || lanes && setupAny(clause, []string{"lane", "lanes"})) {
				return true
			}
			for _, name := range names {
				for _, at := range setupPlaces(clause, name) {
					if means(clause[max(0, at-2):at]) {
						return true
					}
				}
			}
		}
	}
	if t.last == nil {
		return false
	}
	if latest := t.typed[len(t.typed)-1]; len(latest) <= 8 && means(latest) {
		return true
	}
	return slices.ContainsFunc(t.last.Steps, func(s SetupStep) bool { return level != "" && SetupEffort(s.Effort) == level }) || t.last.Lanes != nil && level != "" && SetupEffort(t.last.Lanes.Effort) == level
}

func (t setupTalk) who(who *SetupWho) bool {
	before := func(which string) bool { return t.last != nil && t.last.Coordinators.Which == which }
	if who.Which == SetupAll && !t.everything() {
		who.Which = SetupActive
	}
	switch who.Which {
	case SetupActive:
		return before(SetupActive) || before(SetupAll) || t.ever(setupActiveWords) || t.said("every coordinator", t.typed)
	case SetupNew:
		return before(SetupNew) || t.ever(setupNewWords) || t.said("from now on", t.typed)
	}
	return true
}

func (t setupTalk) leavesOut(who SetupWho) bool {
	if len(who.Except) > 0 || who.Which != SetupActive && who.Which != SetupAll {
		return false
	}
	words := t.typed[len(t.typed)-1]
	at := slices.Index(words, "leave")
	return setupAny(words, setupExceptWords) || SetupHasWords(words, []string{"but", "not"}) || SetupHasWords(words, []string{"other", "than"}) || at >= 0 && slices.Contains(words[at:], "out")
}

func (t setupTalk) op(f SetupForm) bool {
	if t.last != nil && (t.last.Op == f.Op || t.last.Op == "" && f.Op == SetupReplace) {
		return true
	}
	switch f.Op {
	case SetupAddFirst, SetupAddLast:
		return t.ever(setupPlaceWords)
	case SetupAddBefore:
		return t.ever(setupBeforeWords)
	case SetupRemove:
		return t.ever(setupRemoveWords)
	}
	words := t.typed[len(t.typed)-1]
	if setupAny(words, slices.Concat(setupAddWords, []string{"remove", "delete"})) {
		return false
	}
	for i, w := range words {
		if w == "before" && len(f.Steps) == 1 && i+1 < len(words) && !setupAny(words[i+1:min(len(words), i+2)], []string{"the", "it", "they", "that", "a", "my", "our", "any"}) {
			return false
		}
	}
	return true
}
