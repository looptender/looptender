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

var (
	setupFirstWords  = []string{"first", "top", "front"}
	setupLastWords   = []string{"last", "end", "bottom"}
	setupMoreWords   = []string{"last", "end", "bottom", "also", "another", "extra", "plus"}
	setupEarlyWords  = []string{"before", "above", "ahead", "front", "over"}
	setupLateWords   = []string{"after", "behind"}
	setupGroupWords  = []string{"active", "running", "working", "coordinators", "loops", "ours", "mine", "everyone", "everybody", "everything", "coordinator", "cordinators", "cordinator", "collaborators"}
	setupRunsOut     = []string{"run", "runs", "ran", "running", "is", "are", "maxed", "maxes"}
	setupNotWords    = []string{"not", "never", "dont", "doesnt", "shouldnt", "wont", "cant", "mustnt"}
	setupNotStems    = []string{"don", "doesn", "shouldn", "won", "can", "mustn"}
	setupNoWords     = []string{"no", "none", "nobody", "noone", "nothing", "neither", "nor", "avoid", "avoids", "avoiding", "cancel", "stop", "stops", "without", "skip", "clear", "refuse", "prevent", "isn", "aren", "wouldn", "couldn", "isnt", "arent"}
	setupNotThen     = []string{"but", "instead", "rather", "only", "just", "lane", "lanes"}
	setupNotSkips    = []string{"want", "wants", "to", "ever", "let", "please", "even"}
	setupMoveVerbs   = []string{"use", "using", "go", "goes", "going", "move", "switch", "fall", "put"}
	setupNotVerbs    = slices.Concat(setupMoveVerbs, []string{"add", "pick", "choose", "set", "give", "have", "try", "send", "take", "any", "the", "on", "at", "with", "or", "version", "make"})
	setupAskingWords = []string{"happens", "happen", "happened", "does", "do", "did", "is", "are", "was", "will", "would"}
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
	t.nobody(f)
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
	f.Leaves = t.leavesOut()
	f.LeftOut = len(who.Except) == 0 && (who.Which == SetupActive || who.Which == SetupAll) && f.Op != SetupRemove && f.Leaves
	f.NoGroup = !setupMeansGroup(words)
}

func setupMeansGroup(words []string) bool {
	return setupAny(words, setupGroupWords) || setupMeansEverything(words) || setupMeansNew(words)
}

func setupMeansEveryone(words []string) bool {
	return setupAny(words, []string{"everyone", "everybody"}) || slices.ContainsFunc([]string{"all coordinators", "every coordinator", "all active", "all our coordinators", "all the coordinators"}, func(text string) bool {
		return SetupHasWords(words, strings.Fields(text))
	})
}

func (t setupTalk) nobody(f *SetupForm) {
	if t.last == nil || t.asked != nil && t.asked.About == SetupAboutCoordinator {
		return
	}
	words, who, was := t.latest(), &f.Coordinators, t.last.Coordinators
	typed := func(name string) bool { return SetupHasWords(words, SetupWords(name)) }
	if setupMeansEveryone(words) {
		who.Except = slices.DeleteFunc(slices.Clone(who.Except), func(name string) bool { return !typed(name) })
		if who.Which == SetupNamed && !slices.ContainsFunc(who.Names, typed) {
			who.Which, who.Names = SetupActive, nil
		}
		return
	}
	if setupMeansGroup(words) || slices.ContainsFunc(who.Names, typed) || was.Which == who.Which && setupSameNames(was.Names, who.Names) {
		return
	}
	for _, name := range was.Except {
		if !slices.ContainsFunc(who.Except, func(o string) bool { return setupSameNames([]string{o}, []string{name}) }) {
			who.Except = append(who.Except, name)
		}
	}
	who.Which, who.Names = was.Which, slices.Clone(was.Names)
	f.undoubt(SetupAboutCoordinator)
}

func (f *SetupForm) undoubt(about string) {
	f.Guessed = slices.DeleteFunc(f.Guessed, func(code string) bool { return code == about })
	f.Doubts = slices.DeleteFunc(f.Doubts, func(d SetupDoubt) bool { return d.About == about })
}

func (t setupTalk) asks() bool {
	if len(t.texts) == 0 {
		return false
	}
	text := strings.TrimSpace(t.texts[len(t.texts)-1])
	if at := strings.Index(text, "?"); at >= 0 && len(SetupWords(text[at:])) > 0 {
		return false
	}
	words := SetupWords(text)
	for len(words) > 0 && slices.Contains([]string{"and", "so", "ok", "but", "tell", "show", "me", "explain", "hey", "hi"}, words[0]) {
		words = words[1:]
	}
	if len(words) > 2 && strings.HasSuffix(text, "?") && slices.Contains([]string{"does", "do", "did", "is", "are", "will", "would"}, words[0]) {
		return !slices.Contains([]string{"you", "not"}, words[1]) && (words[0] != "do" || slices.Contains([]string{"we", "they", "our", "the", "my", "any", "all"}, words[1]))
	}
	if !strings.HasSuffix(text, "?") && slices.ContainsFunc([]string{"should be", "should go", "set to", "set it", "set them"}, func(s string) bool { return SetupHasWords(words, strings.Fields(s)) }) {
		return false
	}
	if len(words) < 3 || !setupAny(words, []string{"happen", "happens", "happened", "limit", "limits", "out"}) || !slices.Contains([]string{"what", "where", "which", "how", "who", "why", "when"}, words[0]) {
		return false
	}
	for i, w := range words[1:min(len(words), 5)] {
		if slices.Contains(setupAskingWords, w) {
			next := words[min(i+2, len(words)-1)]
			if words[0] == "when" && !strings.Contains(text, "?") {
				return false
			}
			return strings.HasPrefix(w, "happen") || !slices.Contains([]string{"i", "we", "you"}, next)
		}
	}
	return false
}

func (t setupTalk) negates(model string) bool {
	if len(t.texts) == 0 {
		return false
	}
	name, places, negated := SetupWords(model), 0, 0
	for _, clause := range setupClauses(t.texts[len(t.texts)-1]) {
		for _, at := range setupPlaces(clause, name) {
			places++
			if setupNegatedAt(clause, at) {
				negated++
			}
		}
	}
	return places > 0 && places == negated
}

func setupNegatedAt(clause []string, at int) bool {
	for i := at - 1; i >= 0; i-- {
		if !slices.Contains(setupNotWords, clause[i]) && !(clause[i] == "t" && i > 0 && slices.Contains(setupNotStems, clause[i-1])) {
			continue
		}
		between := clause[i+1 : at]
		if setupAny(between, setupNotThen) {
			return false
		}
		for len(between) > 0 && slices.Contains(setupNotSkips, between[0]) {
			between = between[1:]
		}
		if len(between) == 0 {
			return true
		}
		head := between[0]
		return (slices.Contains(setupNotVerbs, head) || setupProviders[head] != "" || setupEfforts[head] != "") && !setupAny(between[1:], setupMoveVerbs)
	}
	return false
}

func (t setupTalk) order(f *SetupForm) {
	if len(f.Steps) < 2 || f.Op == SetupRemove {
		return
	}
	words, from, all := t.latest(), 0, true
	for _, s := range f.Steps {
		places := setupPlaces(words, SetupWords(s.Model))
		if len(places) == 0 {
			continue
		}
		next := slices.IndexFunc(places, func(at int) bool { return at >= from })
		if all = all && next >= 0; next >= 0 {
			from = places[next] + 1
		}
	}
	if !all {
		f.doubt(SetupAboutOp, "Your words name these steps in another order, so check the order.")
	}
}

func setupSaysNo(words []string) bool {
	return setupAny(words, setupNotWords) || setupAny(words, setupNotStems) || setupAny(words, setupNoWords)
}

func setupRemoves(words []string) bool {
	for i, w := range words {
		if slices.Contains(setupRemoveWords, w) && !(w == "out" && i > 0 && slices.Contains(setupRunsOut, words[i-1])) {
			return true
		}
	}
	return SetupHasWords(words, []string{"no", "more"}) || SetupHasWords(words, []string{"any", "more"})
}

func setupMore(words []string) bool {
	for i, w := range words {
		if slices.Contains(setupMoreWords, w) && !(w == "extra" && i+1 < len(words) && words[i+1] == "high") {
			return true
		}
	}
	return false
}

func setupGoesTo(words []string, f SetupForm) bool {
	return slices.ContainsFunc(f.Steps, func(s SetupStep) bool {
		return slices.ContainsFunc(setupPlaces(words, SetupWords(s.Model)), func(at int) bool { return at > 0 && words[at-1] == "to" })
	})
}

func (f SetupForm) placed(words []string) (string, bool) {
	if f.Before == nil || len(f.Steps) == 0 {
		return "", true
	}
	places := func(s SetupStep) []int { return setupPlaces(words, SetupWords(firstText(s.Model, s.Provider))) }
	step, before := places(f.Steps[0]), places(*f.Before)
	first := func(at int) (string, bool) {
		next := func(all []int) int {
			if i := slices.IndexFunc(all, func(p int) bool { return p > at }); i >= 0 {
				return all[i]
			}
			return len(words)
		}
		a, b := next(step), next(before)
		return map[bool]string{true: "step", false: "before"}[a < b], a != b
	}
	said := ""
	for at, w := range words {
		want := map[bool]string{true: "before", false: "step"}[slices.Contains(setupEarlyWords, w)]
		if !slices.Contains(setupEarlyWords, w) && !slices.Contains(setupLateWords, w) {
			continue
		}
		if got, known := first(at); known && got == want {
			return "", true
		} else if known || slices.Contains(setupLateWords, w) {
			said = w
		}
	}
	return said, said == ""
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
	stays, kept := false, false
	for i, w := range words {
		if !slices.Contains(setupLaneWords, w) {
			continue
		}
		from := max(0, i-3)
		stays = stays || setupAny(words[from:i], []string{"not", "except", "without", "leave", "keep"}) || i+1 < len(words) && setupAny(words[i+1:min(len(words), i+3)], []string{"stay", "alone", "keep"})
		kept = kept || stays || setupAny(words[from:i], setupNotWords) || setupAny(words[from:i], setupNotStems) || setupAny(words[i+1:min(len(words), i+4)], []string{"not", "stays", "remain", "where"})
	}
	if !kept && f.Lanes != nil && f.Lanes.Which == SetupLanesKeep {
		f.doubt(SetupAboutLanes, "You named lanes, and this leaves them where they are, so check what happens to them.")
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
		early := setupAny(words, setupFirstWords) || SetupHasWords(words, []string{"the", "start"})
		if late := setupAny(words, setupLastWords); f.Op == SetupAddFirst && late && !early {
			f.doubt(SetupAboutOp, "Your words say last, and this puts it first, so check the order.")
		} else if f.Op == SetupAddLast && early && !late {
			f.doubt(SetupAboutOp, "Your words say first, and this puts it last, so check the order.")
		}
	case SetupAddBefore:
		if !again && !setupAny(words, setupBeforeWords) {
			f.guess(SetupAboutOp)
		}
		if said, ok := f.placed(words); !ok {
			f.doubt(SetupAboutOp, "You said “"+said+"”, and this may be the other way round, so check the order.")
		}
	case SetupRemove:
		if f.AskOp = !again && !setupRemoves(words); f.AskOp && setupGoesTo(words, *f) && !setupSaysNo(words) {
			f.Op, f.AskOp = SetupReplace, false
			f.doubt(SetupAboutOp, "I took this as a new list, not as taking a step out.")
		}
	default:
		switch {
		case setupAny(words, setupAddWords) && !setupAny(words, setupWholeWords):
			if one || setupAny(words, []string{"last", "end", "bottom"}) && !t.holdsLast(*f) {
				t.addInstead(f)
			} else {
				f.guess(SetupAboutOp)
			}
		case one && setupMore(words) && !setupAny(words, setupWholeWords) && !t.holdsLast(*f):
			t.addInstead(f)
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
	if setupMeansEveryone(t.latest()) {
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

var (
	setupBackVerbs = []string{"go", "goes", "going", "come", "comes", "coming", "switch", "switches", "switching", "move", "moves", "moving", "get", "gets", "be", "fall", "falls", "return", "returns", "returning"}
	setupBackWhen  = []string{"reset", "resets", "automatically", "automatic", "itself", "themselves", "available", "lifts", "once", "when", "after", "again"}
	setupStayVerbs = []string{"stay", "stays", "remain", "remains"}
	setupByHand    = []string{"i move it back", "i move them back", "move it back myself", "move them back myself", "go back myself", "switch back myself"}
)

func setupSaidBack(text string) (said string, sure bool) {
	words := SetupWords(text)
	if slices.ContainsFunc(setupByHand, func(s string) bool { return SetupHasWords(words, strings.Fields(s)) }) {
		return SetupBackPerson, true
	}
	for _, clause := range setupClauses(text) {
		for i, w := range clause {
			rest := clause[i+1:]
			if slices.Contains(setupStayVerbs, w) && len(rest) > 0 && (rest[0] == "there" || rest[0] == "put") && !setupAny(clause[:i], setupLaneWords) {
				if setupNegatedAt(clause, i) || setupAny(clause[max(0, i-3):i], setupNotWords) || setupAny(clause[max(0, i-3):i], setupNotStems) {
					continue
				}
				return SetupBackPerson, true
			}
			returns := strings.HasPrefix(w, "return")
			if !slices.Contains(setupBackVerbs, w) || !returns && !setupAny(rest[:min(len(rest), 3)], []string{"back"}) || setupAny(clause[:i], setupLaneWords) {
				continue
			}
			if before := clause[max(0, i-3):i]; setupAny(before, setupNotWords) || setupAny(before, setupNotStems) {
				return SetupBackPerson, true
			}
			said, sure = SetupBackAutomatic, sure || setupAny(clause, setupBackWhen)
		}
	}
	return said, sure
}

func (t setupTalk) goBack(f *SetupForm) {
	if len(t.texts) == 0 {
		f.GoBack = ""
		return
	}
	said, sure := setupSaidBack(t.texts[len(t.texts)-1])
	switch {
	case sure:
		f.GoBack = said
	case said != "" && f.GoBack == said:
	case t.last != nil:
		f.GoBack = t.last.GoBack
	default:
		f.GoBack = ""
	}
}

func (t setupTalk) missedEfforts(f *SetupForm) {
	if f.Op == SetupRemove || len(t.texts) == 0 {
		return
	}
	for _, clause := range setupClauses(t.texts[len(t.texts)-1]) {
		for _, s := range f.Steps {
			if s.Effort != "" || s.Unsaid {
				continue
			}
			for _, at := range setupPlaces(clause, SetupWords(s.Model)) {
				after := clause[at+len(SetupWords(s.Model)):]
				if len(after) > 0 && slices.Contains([]string{"on", "at", "with"}, after[0]) {
					after = after[1:]
				}
				found := setupEffortsIn(after[:min(len(after), 2)])
				if len(after) > 0 && len(setupEffortsIn(after[:1])) == 0 && setupEfforts[strings.Join(after[:min(len(after), 2)], " ")] == "" {
					found = nil
				}
				if at > 0 && len(found) == 0 {
					found = setupEffortsIn(clause[at-1 : at])
				}
				if len(found) > 0 {
					f.doubt(SetupAboutEffort, "You said an effort for "+s.Model+", and this leaves it out, so check it.")
				}
			}
		}
	}
}
