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
	setupBeforeWords = []string{"before", "above", "ahead", "front", "over", "prefer", "preferred", "rather", "swap", "switch", "flip", "reverse", "after", "behind", "earlier", "sooner"}
	setupRemoveWords = []string{"remove", "removing", "drop", "dropping", "delete", "without", "out", "off", "rid", "stop", "anymore", "longer", "ditch", "exclude", "quit"}
	setupTakeWords   = []string{"remove", "removing", "drop", "dropping", "delete"}
	setupWholeWords  = []string{"whole", "replace"}
	setupLaneWords   = []string{"lane", "lanes"}
	setupAllWords    = []string{"both", "all", "each", "every", "everything", "everywhere"}
	setupActiveWords = []string{"active", "running", "working", "coordinators", "loops", "ones", "our", "ours", "my", "mine", "all", "every", "each", "everything", "them", "they", "those", "everyone", "everybody", "coordinator", "cordinators", "cordinator", "collaborators"}
	setupNewWords    = []string{"new", "future", "later", "default", "defaults", "upcoming", "next", "create", "creating"}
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
	said, all := t.where(words)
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
	if number := setupVersionNear(all, words); number != "" && !slices.Contains(used, number) {
		return text + " " + number, nil
	}
	return text, beside
}

func setupVersionNear(all, name []string) string {
	if slices.ContainsFunc(name, setupIsNumber) {
		return ""
	}
	filler := []string{"version", "ver", "v", "the", "in"}
	for _, at := range setupPlaces(all, name) {
		to, version := at+len(name), false
		for to < len(all) && slices.Contains(filler, all[to]) {
			version = version || all[to] != "the" && all[to] != "in"
			to++
		}
		if to < len(all) && setupIsNumber(all[to]) && (version || strings.Contains(all[to], ".")) {
			return all[to]
		}
		if at > 1 && slices.Contains([]string{"of", "from"}, all[at-1]) && strings.Contains(all[at-2], ".") {
			return all[at-2]
		}
	}
	return ""
}

func setupOneSlip(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(y)-len(x) > 1 {
		return false
	}
	i := 0
	for i < len(x) && x[i] == y[i] {
		i++
	}
	if len(x) < len(y) {
		return slices.Equal(x[i:], y[i+1:])
	}
	return i == len(x) || slices.Equal(x[i+1:], y[i+1:]) || i+1 < len(x) && x[i] == y[i+1] && x[i+1] == y[i] && slices.Equal(x[i+2:], y[i+2:])
}

func setupCloseEffort(word string) string {
	if len([]rune(word)) < 5 {
		return ""
	}
	for _, name := range []string{"medium", "minimal", "maximum", "persistent", "xhigh", "ultra"} {
		if word != name && setupOneSlip(word, name) {
			return setupEfforts[name]
		}
	}
	return ""
}

func setupEffortsIn(words []string) []string {
	out := []string{}
	for i := 0; i < len(words); i++ {
		level, next := "", i+1
		if next < len(words) {
			level = setupEfforts[words[i]+" "+words[next]]
		}
		if level != "" {
			next++
		} else if level = setupEfforts[words[i]]; level == "" {
			level = setupCloseEffort(words[i])
		}
		if level == "" || next < len(words) && slices.Contains([]string{"priority", "stakes", "risk", "volume", "traffic"}, words[next]) {
			continue
		}
		out = append(out, level)
		i = next - 1
	}
	return out
}

func (t setupTalk) namesAModel(f SetupForm) bool {
	texts := setupModelsOf(f)[1:]
	if slices.ContainsFunc(texts, func(text string) bool { return text != "" && (t.model(text) || t.provider(text)) }) {
		return true
	}
	for _, text := range texts {
		for _, word := range SetupWords(text) {
			if slices.ContainsFunc(t.latest(), func(typed string) bool {
				return typed == word && SetupProvider(word) == "" || len(typed) > 3 && len(word) > 3 && !setupIsNumber(word) && setupOneSlip(typed, word)
			}) {
				return true
			}
		}
	}
	return false
}

func (t setupTalk) effortFor(text, model string, lanes bool) (string, bool) {
	if text == "" {
		return "", false
	}
	level := SetupEffort(text)
	latest := t.latest()
	means := func(words []string) bool {
		if level == "" {
			return SetupHasWords(words, SetupWords(text))
		}
		return slices.Contains(setupEffortsIn(words), level)
	}
	near := func(some []string) bool {
		for _, at := range setupPlaces(latest, some) {
			if means(latest[at+len(some) : min(len(latest), at+len(some)+4)]) {
				return true
			}
		}
		return false
	}
	keep := firstText(level, text)
	names := [][]string{SetupWords(model)}
	if t.last != nil {
		for _, old := range setupModelsOf(*t.last) {
			names = append(names, SetupWords(old))
		}
		if slices.ContainsFunc(t.last.Steps, func(s SetupStep) bool { return level != "" && SetupEffort(s.Effort) == level }) || t.last.Lanes != nil && level != "" && SetupEffort(t.last.Lanes.Effort) == level || len(latest) <= 8 && means(latest) {
			return keep, false
		}
	}
	if t.asked != nil && slices.ContainsFunc(t.asked.Choices, func(c SetupChoice) bool { return means(SetupWords(c.Say)) }) {
		return keep, false
	}
	if slices.ContainsFunc(names, near) || lanes && (near([]string{"lanes"}) || near([]string{"lane"})) {
		return keep, false
	}
	if len(t.texts) > 0 {
		for _, clause := range setupClauses(t.texts[len(t.texts)-1]) {
			alone := !slices.ContainsFunc(clause, func(w string) bool {
				return len(setupEffortsIn([]string{w})) == 0 && !slices.Contains([]string{"effort", "thinking", "reasoning", "level", "with", "on", "at"}, w)
			})
			if means(clause) && (alone || setupAny(clause, setupAllWords) && len(clause) <= 8 || lanes && setupAny(clause, setupLaneWords)) {
				return keep, false
			}
			for _, name := range names {
				for _, at := range setupPlaces(clause, name) {
					if means(clause[max(0, at-2):at]) {
						return keep, false
					}
				}
			}
		}
	}
	if means(latest) {
		return keep, true
	}
	return "", false
}

func firstText(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

func (t setupTalk) who(f *SetupForm) {
	who, words := &f.Coordinators, t.latest()
	before := func(which string) bool { return t.last != nil && t.last.Coordinators.Which == which }
	active := func() bool {
		return before(SetupActive) || before(SetupAll) || setupAny(words, setupActiveWords) || SetupHasWords(words, []string{"every", "coordinator"})
	}
	fallBack := func() {
		who.Which = SetupActive
		if !active() {
			f.guess(SetupAboutCoordinator)
			f.Unclear = true
		}
	}
	switch who.Which {
	case SetupAll:
		if !t.everything() {
			fallBack()
		}
	case SetupActive:
		fallBack()
	case SetupNew:
		if !before(SetupNew) && !setupMeansNew(words) {
			who.Except = nil
			fallBack()
		}
	}
	if slices.ContainsFunc(setupNamesOf(*f), func(name string) bool { return !t.name(name) }) {
		f.guess(SetupAboutCoordinator)
	}
	f.LeftOut = len(who.Except) == 0 && (who.Which == SetupActive || who.Which == SetupAll) && f.Op != SetupRemove && t.leavesOut()
}

func setupMeansNew(words []string) bool {
	return setupAny(words, setupNewWords) || slices.ContainsFunc([]string{"from now on", "from here on", "going forward", "start next", "start from", "i start"}, func(text string) bool {
		return SetupHasWords(words, strings.Fields(text))
	})
}

func (t setupTalk) leavesOut() bool {
	if len(t.texts) == 0 {
		return false
	}
	other := func(rest []string) bool {
		for _, w := range rest[:min(len(rest), 4)] {
			if slices.Contains([]string{"the", "my", "our", "their", "any", "for", "on", "with"}, w) {
				continue
			}
			return !slices.Contains(setupLaneWords, w) && setupProviders[w] == ""
		}
		return false
	}
	for _, clause := range setupClauses(t.texts[len(t.texts)-1]) {
		for i, w := range clause {
			rest := clause[i+1:]
			switch {
			case slices.Contains(setupExceptWords, w), w == "other" && len(rest) > 0 && rest[0] == "than", w == "but" && len(rest) > 0 && rest[0] == "not":
				if w == "other" || w == "but" {
					rest = rest[1:]
				}
				if w == "apart" && len(rest) > 0 && rest[0] == "from" {
					rest = rest[1:]
				}
				if other(rest) {
					return true
				}
			case w == "leave" && slices.Contains(rest, "out"):
				if other(rest) {
					return true
				}
			}
		}
	}
	return false
}

func (t setupTalk) lanes(f *SetupForm) {
	if f.Op == SetupRemove {
		f.Lanes = nil
		return
	}
	words := t.latest()
	mentioned := setupAny(words, setupLaneWords)
	if t.last != nil && !mentioned {
		return
	}
	if !mentioned {
		if f.Lanes != nil {
			f.guess(SetupAboutLanes)
		}
		return
	}
	stays := false
	for i, w := range words {
		if !slices.Contains(setupLaneWords, w) {
			continue
		}
		from := max(0, i-3)
		stays = stays || setupAny(words[from:i], []string{"not", "except", "without", "leave", "keep"}) || i+1 < len(words) && setupAny(words[i+1:min(len(words), i+3)], []string{"stay", "alone", "keep"})
	}
	if stays && (f.Lanes == nil || f.Lanes.Which == SetupLanesSame) {
		f.Lanes = &SetupLanes{Which: SetupLanesKeep}
		f.guess(SetupAboutLanes)
	}
}

func (t setupTalk) op(f *SetupForm) {
	words := t.latest()
	again := t.last != nil && t.last.Op == f.Op && !setupAny(words, slices.Concat(setupAddWords, setupTakeWords))
	one := len(f.Steps) == 1
	defer func() {
		if f.Op != SetupAddBefore {
			f.Before = nil
		}
		if f.Op == SetupRemove {
			for i := range f.Steps {
				f.Steps[i].Effort = ""
			}
		}
	}()
	switch f.Op {
	case SetupAddFirst, SetupAddLast:
		if !again && !setupAny(words, setupPlaceWords) {
			f.guess(SetupAboutOp)
		}
	case SetupAddBefore:
		if !again && !setupAny(words, setupBeforeWords) {
			f.guess(SetupAboutOp)
		}
	case SetupRemove:
		f.AskOp = !again && !setupAny(words, setupRemoveWords) && !SetupHasWords(words, []string{"no", "more"}) && !SetupHasWords(words, []string{"any", "more"})
	default:
		switch {
		case setupAny(words, setupAddWords) && !setupAny(words, setupWholeWords):
			if one || setupAny(words, []string{"last", "end", "bottom"}) && !t.holdsLast(*f) {
				t.addInstead(f)
			} else {
				f.guess(SetupAboutOp)
			}
		case again || !one || setupAny(words, setupWholeWords):
		case t.takesOut(f.Steps[0].Model):
			f.Op = SetupRemove
			f.guess(SetupAboutOp)
		default:
			if place := setupPlaceAfter(words, "before"); place != nil {
				f.Op, f.Before = SetupAddBefore, place
				f.guess(SetupAboutOp)
			}
		}
	}
}

func (t setupTalk) addInstead(f *SetupForm) {
	f.guess(SetupAboutOp)
	first := setupAny(t.latest(), []string{"first", "top", "start", "front"})
	if t.last != nil && (t.last.Op == "" || t.last.Op == SetupReplace) && t.asked == nil && setupSameWho(t.last.Coordinators, f.Coordinators) {
		others := slices.DeleteFunc(slices.Clone(t.last.Steps), func(old SetupStep) bool {
			return slices.ContainsFunc(f.Steps, func(s SetupStep) bool { return slices.Equal(SetupWords(s.Model), SetupWords(old.Model)) })
		})
		if first {
			f.Steps = slices.Concat(f.Steps, others)
		} else {
			f.Steps = slices.Concat(others, f.Steps)
		}
		return
	}
	if f.Op = SetupAddLast; first {
		f.Op = SetupAddFirst
	}
}

func (t setupTalk) holdsLast(f SetupForm) bool {
	if t.last == nil {
		return false
	}
	return !slices.ContainsFunc(t.last.Steps, func(old SetupStep) bool {
		return !slices.ContainsFunc(f.Steps, func(s SetupStep) bool { return slices.Equal(SetupWords(s.Model), SetupWords(old.Model)) })
	})
}

func (t setupTalk) takesOut(model string) bool {
	if len(t.texts) == 0 {
		return false
	}
	for _, clause := range setupClauses(t.texts[len(t.texts)-1]) {
		for i, w := range clause {
			if slices.Contains(setupTakeWords, w) && SetupHasWords(clause[i:], SetupWords(model)) && !SetupHasWords(clause[i:], []string{"go", "to"}) {
				return true
			}
		}
	}
	return false
}

func setupPlaceAfter(words []string, mark string) *SetupStep {
	at := slices.Index(words, mark)
	if at < 0 || at+1 >= len(words) || setupAny(words[at+1:at+2], []string{"the", "it", "they", "that", "a", "my", "our", "any"}) {
		return nil
	}
	name := words[at+1]
	if at+2 < len(words) && setupAny(words[at+2:min(len(words), at+4)], []string{"runs", "run", "hits", "hit", "stops", "stop", "is", "gets", "reaches", "usage", "limit", "limits"}) {
		return nil
	}
	if SetupProvider(name) != "" {
		return &SetupStep{Provider: name}
	}
	if at+2 < len(words) && setupIsNumber(words[at+2]) {
		name += " " + words[at+2]
	}
	return &SetupStep{Model: name}
}

func setupSameNames(a, b []string) bool {
	return slices.EqualFunc(a, b, func(x, y string) bool { return slices.Equal(SetupWords(x), SetupWords(y)) })
}

func setupSameWho(a, b SetupWho) bool {
	return a.Which == b.Which && setupSameNames(a.Names, b.Names) && setupSameNames(a.Except, b.Except)
}

func (t setupTalk) keepTicks(f *SetupForm) {
	if t.shown == nil || t.ticked == nil || f.Unclear {
		return
	}
	was, now := t.shown.Coordinators, f.Coordinators
	if was.Which != now.Which || !setupSameNames(was.Names, now.Names) {
		return
	}
	f.Ticked = t.ticked
	less := func(from, by []string) []string {
		return slices.DeleteFunc(slices.Clone(from), func(name string) bool {
			return slices.ContainsFunc(by, func(o string) bool { return slices.Equal(SetupWords(o), SetupWords(name)) })
		})
	}
	f.Untick, f.Tick = less(now.Except, was.Except), less(was.Except, now.Except)
}
