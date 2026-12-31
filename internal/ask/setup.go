package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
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

	SetupAboutCoordinator = "coordinator"
	SetupAboutModel       = "model"
	SetupAboutEffort      = "effort"

	setupMostSteps = 16
	setupMostNames = 32
	setupMostText  = 200

	setupDropped     = "Nothing was set up, because I could not match all of it to what you typed. Say which coordinators and which models, in order, such as “active coordinators: Opus medium, then Codex medium”."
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
	Also         []string    `json:"also,omitempty"`

	Ticked []string `json:"-"`
	Added  bool     `json:"-"`
}

type SetupWho struct {
	Which  string   `json:"which"`
	Names  []string `json:"names,omitempty"`
	Except []string `json:"except,omitempty"`
}

type SetupStep struct {
	Model    string `json:"model"`
	Provider string `json:"provider,omitempty"`
	Effort   string `json:"effort,omitempty"`

	Beside []string `json:"-"`
}

type SetupLanes struct {
	Which  string `json:"which"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`

	Beside []string `json:"-"`
}

type Setup struct {
	Kind    string           `json:"kind"`
	Op      string           `json:"op"`
	Pick    []SetupPick      `json:"pick"`
	Steps   []SetupShownStep `json:"steps"`
	Default bool             `json:"default,omitempty"`

	ChangeText string          `json:"changeText,omitempty"`
	Change     json.RawMessage `json:"change,omitempty"`

	Note     string         `json:"note,omitempty"`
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

func SetupEffort(text string) string { return setupEfforts[strings.Join(SetupWords(text), " ")] }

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

func (t setupTalk) everything() bool {
	if t.last != nil && t.last.Coordinators.Which == SetupAll {
		return true
	}
	return slices.ContainsFunc(t.typed, setupMeansEverything)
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

func readSetupForm(raw json.RawMessage, talk setupTalk) (SetupForm, bool) {
	var f SetupForm
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || !setupShape(f) {
		return SetupForm{}, false
	}
	if f.Op == "" {
		f.Op = SetupReplace
	}
	if !talk.who(&f.Coordinators) || !talk.op(f) || f.Op != SetupRemove && talk.leavesOut(f.Coordinators) {
		return SetupForm{}, false
	}
	for _, name := range setupNamesOf(f) {
		if !talk.name(name) {
			return SetupForm{}, false
		}
	}
	if f.Now != "" && !talk.model(f.Now) {
		return SetupForm{}, false
	}
	used := []string{}
	for _, text := range setupModelsOf(f) {
		used = append(used, SetupWords(text)...)
	}
	steps := []*SetupStep{}
	for i := range f.Steps {
		steps = append(steps, &f.Steps[i])
	}
	if f.Before != nil {
		steps = append(steps, f.Before)
	}
	for _, s := range steps {
		if s.Model != "" && !talk.model(s.Model) || s.Effort != "" && !talk.effortFor(s.Effort, s.Model, false) {
			return SetupForm{}, false
		}
		if s.Provider != "" && !talk.provider(s.Provider) {
			s.Provider = ""
		}
		if s.Model+s.Provider == "" {
			return SetupForm{}, false
		}
		s.Model, s.Beside = talk.whole(s.Model, used)
	}
	if l := f.Lanes; l != nil {
		if l.Model != "" && !talk.model(l.Model) || l.Effort != "" && !talk.effortFor(l.Effort, l.Model, true) {
			return SetupForm{}, false
		}
		l.Model, l.Beside = talk.whole(l.Model, used)
	}
	f.Added = talk.latest(setupAddWords)
	if talk.last != nil && reflect.DeepEqual(talk.last.Coordinators, f.Coordinators) {
		f.Ticked = talk.ticked
	}
	return f, true
}

func setupShape(f SetupForm) bool {
	who := f.Coordinators
	if f.Setup != SetupFallbacks || !slices.Contains([]string{SetupActive, SetupAll, SetupNamed, SetupNew}, who.Which) {
		return false
	}
	if (who.Which == SetupNamed) != (len(who.Names) > 0) || who.Which == SetupNew && len(who.Except) > 0 || len(setupNamesOf(f)) > setupMostNames {
		return false
	}
	if !slices.Contains([]string{"", SetupReplace, SetupAddFirst, SetupAddLast, SetupAddBefore, SetupRemove}, f.Op) || (f.Op == SetupAddBefore) != (f.Before != nil) || f.Op == SetupRemove && f.Lanes != nil {
		return false
	}
	if f.Before != nil && f.Before.Effort != "" || slices.ContainsFunc(f.Steps, func(s SetupStep) bool { return len(SetupWords(s.Model)) == 0 || f.Op == SetupRemove && s.Effort != "" }) {
		return false
	}
	if len(f.Steps) == 0 || len(f.Steps) > setupMostSteps || len(f.Also) > len(setupAlso) {
		return false
	}
	for _, code := range f.Also {
		if setupAlso[code] == "" {
			return false
		}
	}
	texts := slices.Concat(setupNamesOf(f), setupModelsOf(f))
	for _, s := range f.Steps {
		texts = append(texts, s.Provider, s.Effort)
	}
	if f.Before != nil {
		texts = append(texts, f.Before.Provider)
	}
	if l := f.Lanes; l != nil {
		texts = append(texts, l.Effort)
		own := l.Model != "" || l.Effort != ""
		if !slices.Contains([]string{SetupLanesSame, SetupLanesKeep, SetupLanesOwn}, l.Which) || own != (l.Which == SetupLanesOwn) {
			return false
		}
	}
	return !slices.ContainsFunc(texts, func(v string) bool { return len(v) > setupMostText })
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
	a.Prepare = nil
	if s.readOnly || s.planSetup == nil {
		say(setupNotHere)
		return
	}
	form, ok := readSetupForm(raw, talk)
	if !ok {
		say(setupDropped)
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
