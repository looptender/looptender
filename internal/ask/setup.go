package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const (
	SetupFallbacks = "fallbacks"

	SetupActive = "active"
	SetupAll    = "all"
	SetupNamed  = "named"
	SetupNew    = "new"

	SetupLanesSame = "same"
	SetupLanesKeep = "keep"
	SetupLanesOwn  = "own"

	SetupReplace   = "replace"
	SetupAddFirst  = "add_first"
	SetupAddLast   = "add_last"
	SetupAddBefore = "add_before"
	SetupRemove    = "remove"

	SetupBackAutomatic = "automatic"
	SetupBackPerson    = "person"

	SetupAboutCoordinator = "coordinator"
	SetupAboutModel       = "model"
	SetupAboutEffort      = "effort"
	SetupAboutOp          = "op"
	SetupAboutLanes       = "lanes"

	setupMostSteps = 16
	setupMostNames = 32
	setupMostText  = 200

	setupNotHere     = "Fallbacks cannot be set from an answer here. Use looptender limits set in a terminal."
	setupUnavailable = "Nothing was set up, because the coordinators or their fallbacks could not be read now. Try again in a moment."
	setupUnderstood  = "This is what I understood. Nothing changes until you review and save it."
)

type SetupForm struct {
	Setup        string      `json:"setup"`
	Op           string      `json:"op"`
	Coordinators SetupWho    `json:"coordinators"`
	Now          string      `json:"now,omitempty"`
	Steps        []SetupStep `json:"steps"`
	Before       *SetupStep  `json:"before,omitempty"`
	Lanes        *SetupLanes `json:"lanes,omitempty"`
	GoBack       string      `json:"goBack,omitempty"`
	Also         []string    `json:"also,omitempty"`

	Ticked  []string `json:"-"`
	Untick  []string `json:"-"`
	Tick    []string `json:"-"`
	Added   bool     `json:"-"`
	LeftOut bool     `json:"-"`
	Unclear bool     `json:"-"`
	AskOp   bool     `json:"-"`
	Asks    bool     `json:"-"`
	Leaves  bool     `json:"-"`
	NoGroup bool     `json:"-"`
	Guessed []string `json:"-"`
	Words   []string `json:"-"`

	Doubts []SetupDoubt `json:"-"`
	Notes  []string     `json:"-"`
}

type SetupDoubt struct{ About, Text string }

type SetupWho struct {
	Which  string   `json:"which"`
	Names  []string `json:"names,omitempty"`
	Except []string `json:"except,omitempty"`
}

type SetupStep struct {
	Model    string `json:"model"`
	Provider string `json:"provider,omitempty"`
	Effort   string `json:"effort,omitempty"`

	Beside  []string `json:"-"`
	Unsaid  bool     `json:"-"`
	Negated bool     `json:"-"`
}

type SetupLanes struct {
	Which  string `json:"which"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`

	Beside  []string `json:"-"`
	Unsaid  bool     `json:"-"`
	Negated bool     `json:"-"`
}

type Setup struct {
	Kind    string           `json:"kind"`
	Op      string           `json:"op"`
	Pick    []SetupPick      `json:"pick"`
	Steps   []SetupShownStep `json:"steps"`
	Default bool             `json:"default,omitempty"`
	GoBack  string           `json:"goBack,omitempty"`

	ChangeText string          `json:"changeText,omitempty"`
	Change     json.RawMessage `json:"change,omitempty"`

	Note     string         `json:"note,omitempty"`
	Guessed  []string       `json:"guessed,omitempty"`
	Question *SetupQuestion `json:"question,omitempty"`
	Form     SetupForm      `json:"form"`
}

type SetupPick struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	After  string `json:"after,omitempty"`
	Other  bool   `json:"other,omitempty"`
	Ticked bool   `json:"ticked"`
	Can    bool   `json:"can"`
}

type SetupShownStep struct {
	Provider     string          `json:"provider"`
	ProviderName string          `json:"providerName"`
	Model        string          `json:"model"`
	ModelName    string          `json:"modelName"`
	Effort       string          `json:"effort,omitempty"`
	Kind         string          `json:"kind,omitempty"`
	Lanes        SetupShownLanes `json:"lanes"`
}

type SetupShownLanes struct {
	Keep   bool   `json:"keep,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Text   string `json:"text"`
}

type SetupQuestion struct {
	About   string        `json:"about"`
	Lead    string        `json:"lead"`
	Text    string        `json:"text"`
	Choices []SetupChoice `json:"choices"`
}

type SetupChoice struct {
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
	Say   string `json:"say"`
}

type SetupPlanner func(context.Context, SetupForm) (Setup, error)

type SetupRefusal string

func (r SetupRefusal) Error() string { return string(r) }

var setupAlso = map[string]string{
	"permission":   "A step's permission is chosen in Studio's fallbacks editor.",
	"account":      "A step's account is chosen in Studio's fallbacks editor.",
	"switch_early": "Moving before the limit is set in Studio's fallbacks editor.",
	"caps":         "Caps are changed in the coordinator's own settings.",
	"resume":       "Resuming, pausing or stopping a coordinator is a separate request.",
}

func (f SetupForm) Elsewhere() []string {
	out := []string{}
	for _, code := range f.Also {
		out = append(out, setupAlso[code])
	}
	return out
}

func SetupWords(text string) []string {
	out, word := []string{}, []rune{}
	flush := func() {
		if len(word) > 0 {
			out = append(out, string(word))
			word = word[:0]
		}
	}
	runes := []rune(strings.ToLower(text))
	for i, r := range runes {
		digit := unicode.IsDigit(r)
		inside := r == '.' && i > 0 && i+1 < len(runes) && unicode.IsDigit(runes[i-1]) && unicode.IsDigit(runes[i+1])
		switch {
		case digit || unicode.IsLetter(r):
			if len(word) > 0 && unicode.IsDigit(word[len(word)-1]) != digit {
				if word[len(word)-1] != '.' {
					flush()
				}
			}
			word = append(word, r)
		case inside:
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func SetupHasWords(all, some []string) bool { return len(setupPlaces(all, some)) > 0 }

var setupEfforts = map[string]string{
	"minimal": "minimal", "min": "minimal", "low": "low", "med": "medium", "medium": "medium", "mid": "medium",
	"high": "high", "xhigh": "xhigh", "x high": "xhigh", "extra high": "xhigh", "very high": "xhigh", "max": "max", "maximum": "max",
	"ultra": "ultra", "persistent": "persistent",
}

func SetupEffort(text string) string {
	words := SetupWords(text)
	if level := setupEfforts[strings.Join(words, " ")]; level != "" || len(words) != 1 {
		return level
	}
	return setupCloseEffort(words[0])
}

var setupProviders = map[string]string{
	"claude": "claude-code", "claude code": "claude-code", "anthropic": "claude-code",
	"codex": "codex", "openai": "codex", "chatgpt": "codex",
}

func SetupProvider(text string) string { return setupProviders[strings.Join(SetupWords(text), " ")] }

func setupMeans(words []string, table map[string]string, want string) bool {
	for i := range words {
		if table[words[i]] == want || i+1 < len(words) && table[words[i]+" "+words[i+1]] == want {
			return true
		}
	}
	return false
}

type setupTalk struct {
	texts  []string
	ticked []string
	typed  [][]string
	named  [][]string
	last   *SetupForm
	shown  *SetupForm
	asked  *SetupQuestion
	models [][]string
}

func setupTalkOf(c Conversation, question string) setupTalk {
	var t setupTalk
	offered := []string{}
	say := func(text string) {
		words := SetupWords(text)
		t.named = append(t.named, words)
		if !slices.Contains(offered, text) {
			t.typed, t.texts = append(t.typed, words), append(t.texts, text)
		}
	}
	for _, e := range c.Exchanges {
		say(e.Question)
		if e.Outcome != Answered || e.Answer == nil {
			continue
		}
		if e.Answer.Setup == nil {
			continue
		}
		t.asked = nil
		form := e.Answer.Setup.Form
		t.last = &form
		q := e.Answer.Setup.Question
		if q == nil {
			t.shown = &form
			continue
		}
		t.asked = q
		for _, choice := range q.Choices {
			if q.About == SetupAboutCoordinator {
				offered = append(offered, choice.Say)
				t.named = append(t.named, SetupWords(choice.Say))
			} else {
				t.models = append(t.models, SetupWords(choice.Say))
			}
		}
	}
	say(question)
	return t
}

func (t setupTalk) said(text string, in ...[][]string) bool {
	words := SetupWords(text)
	for _, group := range in {
		for _, all := range group {
			if SetupHasWords(all, words) {
				return true
			}
		}
	}
	return false
}

func (t setupTalk) before(text string, pick func(SetupForm) []string) bool {
	if t.last == nil {
		return false
	}
	words := SetupWords(text)
	return len(words) > 0 && slices.ContainsFunc(pick(*t.last), func(old string) bool { return slices.Equal(SetupWords(old), words) })
}

func setupModelsOf(f SetupForm) []string {
	out := []string{f.Now}
	for _, s := range f.Steps {
		out = append(out, s.Model)
	}
	if f.Before != nil {
		out = append(out, f.Before.Model)
	}
	if f.Lanes != nil {
		out = append(out, f.Lanes.Model)
	}
	return out
}

func setupNamesOf(f SetupForm) []string {
	return slices.Concat(f.Coordinators.Names, f.Coordinators.Except)
}

func (t setupTalk) model(text string) bool {
	return t.said(text, t.typed, t.models) || t.before(text, setupModelsOf)
}

func (t setupTalk) name(text string) bool {
	return t.said(text, t.named) || t.before(text, setupNamesOf)
}

func (t setupTalk) provider(text string) bool {
	id := SetupProvider(text)
	if id == "" {
		return t.said(text, t.typed)
	}
	for _, words := range t.typed {
		if setupMeans(words, setupProviders, id) {
			return true
		}
	}
	return false
}

func (t setupTalk) latest() []string {
	if len(t.typed) == 0 {
		return nil
	}
	return t.typed[len(t.typed)-1]
}

func (t setupTalk) everything() bool {
	return t.last != nil && t.last.Coordinators.Which == SetupAll || setupMeansEverything(t.latest())
}

func setupMeansEverything(words []string) bool {
	between := []string{"of", "the", "our", "my", "these", "those", "active", "running", "working", "supervised"}
	after := []string{"loop", "loops", "them", "go", "goes", "going", "should", "move", "moves", "switch", "use", "get", "to", "on", "if", "when", "hit", "hits"}
	for i, w := range words {
		if w == "everything" {
			return true
		}
		if w != "all" && w != "every" && w != "each" {
			continue
		}
		next := i + 1
		for next < len(words) && slices.Contains(between, words[next]) {
			next++
		}
		if next == len(words) && w == "all" || next < len(words) && slices.Contains(after, words[next]) {
			return true
		}
	}
	return false
}

func readSetupForm(raw json.RawMessage, talk setupTalk) (SetupForm, string) {
	var f SetupForm
	if json.Unmarshal(raw, &f) != nil || f.Setup != SetupFallbacks {
		return SetupForm{}, setupUnread("what to change")
	}
	f.Words = talk.latest()
	talk.goBack(&f)
	if problem := f.fit(); problem != "" {
		return SetupForm{}, problem
	}
	if len(f.Steps) > 0 && !talk.namesAModel(f) {
		return SetupForm{}, setupUnread("which model to go to")
	}
	talk.who(&f)
	talk.op(&f)
	if f.Now != "" && !talk.model(f.Now) {
		f.Now = ""
	}
	used := []string{}
	for _, text := range setupModelsOf(f) {
		used = append(used, SetupWords(text)...)
	}
	for i := range f.Steps {
		step := &f.Steps[i]
		talk.step(step, used)
		step.Negated = f.Op != SetupRemove && !step.Unsaid && talk.negates(step.Model)
		level, guessed := talk.effortFor(step.Effort, step.Model, false)
		f.leftEffort(step.Effort, level)
		if step.Effort = level; guessed {
			f.guess(SetupAboutEffort)
		}
	}
	talk.order(&f)
	if f.Before != nil {
		talk.step(f.Before, used)
	}
	talk.lanes(&f)
	if l := f.Lanes; l != nil {
		if l.Unsaid = l.Model != "" && !talk.model(l.Model); !l.Unsaid {
			l.Model, l.Beside = talk.whole(l.Model, used)
			l.Negated = l.Model != "" && talk.negates(l.Model)
		}
		level, guessed := talk.effortFor(l.Effort, l.Model, true)
		f.leftEffort(l.Effort, level)
		if l.Effort = level; guessed {
			f.guess(SetupAboutLanes)
		}
		if l.Which == SetupLanesOwn && l.Model+l.Effort == "" {
			l.Which = SetupLanesSame
		}
	}
	talk.missedEfforts(&f)
	f.Added = setupAny(talk.latest(), setupAddWords)
	if slices.Contains(talk.latest(), "permission") && !slices.Contains(f.Also, "permission") {
		f.Also = append(f.Also, "permission")
	}
	talk.keepTicks(&f)
	return f, ""
}

func setupUnread(part string) string {
	return "Nothing was set up, because I could not read " + part + " from your words. This works: “active coordinators: Opus medium, then Codex medium”."
}

func (f *SetupForm) guess(about string) { f.doubt(about, "") }

func (f *SetupForm) doubt(about, text string) {
	if !slices.Contains(f.Guessed, about) {
		f.Guessed = append(f.Guessed, about)
	}
	if d := (SetupDoubt{about, text}); !slices.Contains(f.Doubts, d) {
		f.Doubts = append(f.Doubts, d)
	}
}

func (f *SetupForm) leftEffort(typed, kept string) {
	text := []rune(strings.Join(strings.Fields(typed), " "))
	if len(text) == 0 || kept != "" {
		return
	}
	if note := "I left out the effort “" + string(text[:min(len(text), 20)]) + "”, because you did not say it."; !slices.Contains(f.Notes, note) {
		f.Notes = append(f.Notes, note)
	}
}

func (f *SetupForm) fit() string {
	who := &f.Coordinators
	switch {
	case len(who.Names) > 0 && who.Which != SetupNamed:
		who.Which = SetupNamed
		f.guess(SetupAboutCoordinator)
	case who.Which == SetupNamed && len(who.Names) == 0, !slices.Contains([]string{SetupActive, SetupAll, SetupNamed, SetupNew}, who.Which):
		who.Which = SetupActive
		f.guess(SetupAboutCoordinator)
	}
	if who.Which == SetupNew {
		who.Except = nil
	}
	if !slices.Contains([]string{SetupReplace, SetupAddFirst, SetupAddLast, SetupAddBefore, SetupRemove}, f.Op) {
		if f.Op != "" {
			f.guess(SetupAboutOp)
		}
		f.Op = SetupReplace
	}
	if len(f.Steps) == 0 {
		f.Op, f.Before, f.Lanes = SetupReplace, nil, nil
	}
	if f.Before != nil {
		f.Before.Effort = ""
	}
	for i := range f.Steps {
		if s := &f.Steps[i]; len(SetupWords(s.Model)) == 0 {
			s.Model = s.Provider
		}
	}
	if slices.ContainsFunc(f.Steps, func(s SetupStep) bool { return len(SetupWords(s.Model)) == 0 }) || len(f.Steps) == 0 && f.GoBack == "" {
		return setupUnread("which model to go to")
	}
	if len(f.Steps) > setupMostSteps {
		return fmt.Sprintf("Nothing was set up, because a list can have at most %d steps. This works: “active coordinators: Opus medium, then Codex medium”.", setupMostSteps)
	}
	if len(setupNamesOf(*f)) > setupMostNames {
		return fmt.Sprintf("Nothing was set up, because at most %d coordinators can be named at once. “Active coordinators” means all that are working.", setupMostNames)
	}
	f.Also = slices.DeleteFunc(slices.Clone(f.Also), func(code string) bool { return setupAlso[code] == "" })
	slices.Sort(f.Also)
	f.Also = slices.Compact(f.Also)
	if l := f.Lanes; l != nil {
		switch own := l.Model != "" || l.Effort != ""; {
		case own && l.Which != SetupLanesOwn:
			l.Which = SetupLanesOwn
			f.guess(SetupAboutLanes)
		case !own && l.Which != SetupLanesSame && l.Which != SetupLanesKeep:
			l.Which = SetupLanesSame
			f.guess(SetupAboutLanes)
		}
	}
	texts := slices.Concat(setupNamesOf(*f), setupModelsOf(*f))
	for _, s := range f.Steps {
		texts = append(texts, s.Provider, s.Effort)
	}
	if f.Before != nil {
		texts = append(texts, f.Before.Provider)
	}
	if f.Lanes != nil {
		texts = append(texts, f.Lanes.Effort)
	}
	if slices.ContainsFunc(texts, func(v string) bool { return len(v) > setupMostText }) {
		return setupUnread("a name that long")
	}
	return ""
}

func (t setupTalk) step(s *SetupStep, used []string) {
	if s.Provider != "" && !t.provider(s.Provider) {
		s.Provider = ""
	}
	s.Unsaid = s.Model != "" && !t.model(s.Model) && !(SetupProvider(s.Model) != "" && t.provider(s.Model))
	if !s.Unsaid {
		s.Model, s.Beside = t.whole(s.Model, used)
	}
}

func rawSetup(text string) json.RawMessage {
	var raw struct {
		Setup json.RawMessage `json:"setup"`
	}
	body := jsonObject(text)
	if body == "" || json.Unmarshal([]byte(body), &raw) != nil || isNullJSON(raw.Setup) {
		return nil
	}
	return raw.Setup
}

func (s *Service) answerSetup(ctx context.Context, a *Answer, text string, talk setupTalk) {
	raw := rawSetup(text)
	if raw == nil {
		return
	}
	say := func(text string) { a.Parts = []Part{{T: text}} }
	a.Prepare, a.Open = nil, nil
	if s.readOnly || s.planSetup == nil {
		say(setupNotHere)
		return
	}
	form, problem := readSetupForm(raw, talk)
	form.Asks = talk.asks()
	if problem != "" && !form.Asks {
		say(problem)
		return
	}
	planned, err := s.planSetup(ctx, form)
	var refusal SetupRefusal
	switch {
	case errors.As(err, &refusal):
		say(string(refusal))
		return
	case err != nil:
		say(setupUnavailable)
		return
	}
	planned.Kind, planned.Op, planned.Form = SetupFallbacks, form.Op, form
	a.Setup = &planned
	if planned.Question != nil {
		planned.Pick, planned.Steps, planned.Change, planned.ChangeText = []SetupPick{}, []SetupShownStep{}, nil, ""
		say(planned.Question.Lead)
		return
	}
	say(setupUnderstood)
}

func (t setupTalk) prompt() string {
	if t.last == nil {
		return ""
	}
	form, err := json.Marshal(t.last)
	if err != nil {
		return ""
	}
	out := "The last valid \"setup\" form in this conversation:\n" + string(form) + "\n"
	if t.asked != nil {
		choices := []string{}
		for _, c := range t.asked.Choices {
			choices = append(choices, fmt.Sprintf("%q", c.Say))
		}
		out += "You then asked: " + t.asked.Lead + " " + t.asked.Text + " Choices: " + strings.Join(choices, ", ") + "\n"
	}
	return out + "\n"
}
