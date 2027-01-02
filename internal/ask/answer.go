package ask

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxParts    = 200
	maxPartText = 4000
	maxAnswer   = 16000
	maxCites    = 16
)

type Part struct {
	T       string `json:"t,omitempty"`
	Loop    string `json:"loop,omitempty"`
	Record  string `json:"record,omitempty"`
	Account string `json:"account,omitempty"`
}

type Source struct {
	Call   string    `json:"call"`
	Label  string    `json:"label"`
	ReadAt time.Time `json:"readAt"`
}

type Answer struct {
	Parts      []Part    `json:"parts"`
	Sources    []Source  `json:"sources"`
	Prepare    *Proposal `json:"prepare,omitempty"`
	Open       *Pointer  `json:"open,omitempty"`
	Setup      *Setup    `json:"setup,omitempty"`
	Structured bool      `json:"structured"`
}

func HasRawProposal(text string) bool {
	var raw struct {
		Prepare json.RawMessage `json:"prepare"`
	}
	body := jsonObject(text)
	if body == "" || json.Unmarshal([]byte(body), &raw) != nil {
		return false
	}
	return !isNullJSON(raw.Prepare)
}

func CheckAnswer(text string, calls []Call) Answer {
	return CheckAnswerWithCatalog(text, calls, Catalog{})
}

func CheckAnswerWithCatalog(text string, calls []Call, catalog Catalog) Answer {
	var raw struct {
		Parts []map[string]string `json:"parts"`
		Cites []struct {
			Call string `json:"call"`
		} `json:"cites"`
		Prepare json.RawMessage `json:"prepare"`
		Open    json.RawMessage `json:"open"`
	}
	body := jsonObject(text)
	if body == "" || json.Unmarshal([]byte(body), &raw) != nil || len(raw.Parts) == 0 {
		return Answer{Parts: []Part{{T: clip(strings.TrimSpace(text), maxAnswer)}}, Sources: []Source{}}
	}
	a := Answer{Structured: true, Sources: []Source{}}
	total := 0
	for _, p := range raw.Parts {
		if len(a.Parts) >= maxParts || total >= maxAnswer {
			break
		}
		part, n := checkPart(p)
		if n == 0 {
			continue
		}
		total += n
		a.Parts = append(a.Parts, part)
	}
	byID := map[string]Call{}
	for _, c := range calls {
		byID[c.ID] = c
	}
	seen := map[string]bool{}
	for _, c := range raw.Cites {
		call, ok := byID[c.Call]
		if !ok || call.Failed || seen[c.Call] || len(a.Sources) >= maxCites {
			continue
		}
		seen[c.Call] = true
		a.Sources = append(a.Sources, Source{Call: call.ID, Label: call.Source, ReadAt: call.ReadAt})
	}
	a.Prepare = ValidateProposal(raw.Prepare, catalog)
	if a.Prepare == nil && !isNullJSON(raw.Prepare) && len(catalog.Typed) > 0 && unnamedOnly(raw.Prepare, catalog) {
		a.Parts = append(a.Parts, Part{T: UnnamedTarget})
	}
	if isNullJSON(raw.Prepare) {
		a.Open = ValidatePointer(raw.Open, catalog)
	}
	if len(a.Parts) == 0 {
		a.Parts = []Part{{T: ""}}
	}
	return a
}

func checkPart(p map[string]string) (Part, int) {
	if t, ok := p["t"]; ok {
		t = clip(t, maxPartText)
		return Part{T: t}, len(t)
	}
	for _, k := range []string{"loop", "record", "account"} {
		v, ok := p[k]
		if !ok || !argToken.MatchString(v) {
			continue
		}
		switch k {
		case "loop":
			return Part{Loop: v}, len(v)
		case "record":
			return Part{Record: v}, len(v)
		default:
			return Part{Account: v}, len(v)
		}
	}
	return Part{}, 0
}

func jsonObject(text string) string {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return ""
	}
	return s[i : j+1]
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s + "…"
}
