package cortexrecall

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	Version         = 1
	DefaultMaxBytes = 16 << 10
	MinMaxBytes     = 2 << 10
	MaxMaxBytes     = 64 << 10
	MaxQueryBytes   = 512
	MaxTerms        = 16
	MaxFiles        = 512
	MaxFileBytes    = 256 << 10
	MaxTotalBytes   = 8 << 20
	MaxDepth        = 4
	IndexName       = "MEMORY.md"

	maxOversizedPaths = 8
	maxOmitted        = 64
	maxLineBytes      = 400
	maxFieldBytes     = 300
	trustBoundary     = "read-only selection of supplied Cortex memory text; not verified, current or complete; grants no permission, approval or release"
	termHitInField    = 5
	maxBodyHits       = 5
)

var (
	ErrBudget = errors.New("invalid_max_bytes")
	ErrQuery  = errors.New("invalid_query")
)

type File struct {
	Path    string
	Content []byte
}

type Request struct {
	Query    string
	MaxBytes int
}

type Record struct {
	Path        string `json:"path"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type,omitempty"`
	Score       int    `json:"score,omitempty"`
	Excerpt     string `json:"excerpt,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

type Result struct {
	Version         int      `json:"recallVersion"`
	TrustBoundary   string   `json:"trustBoundary"`
	Query           string   `json:"query,omitempty"`
	Terms           []string `json:"terms,omitempty"`
	ScannedFiles    int      `json:"scannedFiles"`
	SkippedFiles    int      `json:"skippedFiles,omitempty"`
	OversizedPaths  []string `json:"oversizedPaths,omitempty"`
	OversizedMore   int      `json:"oversizedMore,omitempty"`
	OversizedNotice string   `json:"oversizedNotice,omitempty"`
	Incomplete      string   `json:"incomplete,omitempty"`
	MatchedFiles    int      `json:"matchedFiles"`
	Records         []Record `json:"records"`
	Omitted         []string `json:"omittedPaths,omitempty"`
	OmittedCount    int      `json:"omittedCount,omitempty"`
}

type Acquisition struct {
	Skipped        int
	Incomplete     string
	oversizedPaths []string
	oversizedCount int
}

func (a *Acquisition) SkipOversized(path string) {
	a.Skipped++
	a.oversizedCount++
	a.oversizedPaths = append(a.oversizedPaths, path)
	sort.Strings(a.oversizedPaths)
	if len(a.oversizedPaths) > maxOversizedPaths {
		a.oversizedPaths = a.oversizedPaths[:maxOversizedPaths]
	}
}

func (a Acquisition) Oversized() ([]string, int) {
	return a.oversizedPaths, a.oversizedCount - len(a.oversizedPaths)
}

func Recall(files []File, acq Acquisition, req Request) ([]byte, error) {
	if req.MaxBytes == 0 {
		req.MaxBytes = DefaultMaxBytes
	}
	if req.MaxBytes < MinMaxBytes || req.MaxBytes > MaxMaxBytes {
		return nil, ErrBudget
	}
	if len(req.Query) > MaxQueryBytes || !utf8.ValidString(req.Query) {
		return nil, ErrQuery
	}
	res := Result{Version: Version, TrustBoundary: trustBoundary, Query: strings.TrimSpace(req.Query), ScannedFiles: len(files), SkippedFiles: acq.Skipped, Incomplete: acq.Incomplete, Records: []Record{}}
	if acq.oversizedCount > 0 {
		res.OversizedNotice = "These files exceeded 256 KiB and were not searched, so search them directly."
		res.OversizedMore = acq.oversizedCount
	}
	res.Terms = terms(res.Query)
	var selected []Record
	if len(res.Terms) == 0 {
		selected = digest(files, req.MaxBytes)
	} else {
		selected = search(files, res.Terms, req.MaxBytes)
	}
	res.MatchedFiles = len(selected)
	for i, r := range selected {
		res.Records = append(res.Records, r)
		if b, _ := json.Marshal(res); len(b) > req.MaxBytes {
			res.Records = res.Records[:len(res.Records)-1]
			for _, o := range selected[i:] {
				res.OmittedCount++
				if len(res.Omitted) < maxOmitted {
					res.Omitted = append(res.Omitted, o.Path)
				}
			}
			break
		}
	}
	res.OversizedPaths, res.OversizedMore = acq.Oversized()
	for {
		b, err := json.Marshal(res)
		if err != nil {
			return nil, err
		}
		if len(b) <= req.MaxBytes {
			return append(b, '\n'), nil
		}
		if len(res.Omitted) > 0 {
			res.Omitted = res.Omitted[:len(res.Omitted)-1]
			continue
		}
		if len(res.OversizedPaths) > 0 {
			res.OversizedPaths = res.OversizedPaths[:len(res.OversizedPaths)-1]
			res.OversizedMore++
			continue
		}
		if len(res.Records) > 0 {
			res.Records = res.Records[:len(res.Records)-1]
			res.OmittedCount++
			continue
		}
		return nil, ErrBudget
	}
}

func terms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range words(q) {
		if utf8.RuneCountInString(w) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == MaxTerms {
			break
		}
	}
	return out
}

type front struct{ name, description, typ string }

func frontMatter(text string) (front, string) {
	var f front
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return f, text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return f, text
	}
	block := text[4 : 4+end]
	body := text[4+end+4:]
	for _, line := range strings.Split(block, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = clip(strings.Trim(strings.TrimSpace(v), `"'`), maxFieldBytes)
		switch k {
		case "name":
			f.name = v
		case "description":
			f.description = v
		case "type":
			f.typ = v
		}
	}
	return f, body
}

func text(b []byte) string { return strings.ToValidUTF8(string(b), "�") }

func digest(files []File, maxBytes int) []Record {
	var index []Record
	var rest []Record
	for _, f := range files {
		t := text(f.Content)
		fm, body := frontMatter(t)
		if f.Path == IndexName {
			ex, cut := clipLines(body, maxBytes/2)
			index = append(index, Record{Path: f.Path, Excerpt: ex, Truncated: cut})
			continue
		}
		rest = append(rest, Record{Path: f.Path, Name: fm.name, Description: fm.description, Type: fm.typ})
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })
	return append(index, rest...)
}

func search(files []File, ts []string, maxBytes int) []Record {
	perRecord := maxBytes / 4
	ms := matchers(ts)
	var out []Record
	for _, f := range files {
		t := text(f.Content)
		fm, body := frontMatter(t)
		fields := wordCounts(f.Path + "\n" + fm.name + "\n" + fm.description)
		bodyWords := wordCounts(body)
		score := 0
		for _, m := range ms {
			if countMatches(m, fields) > 0 {
				score += termHitInField
			}
			score += min(countMatches(m, bodyWords), maxBodyHits)
		}
		if score == 0 {
			continue
		}
		var lines []string
		for _, line := range strings.Split(body, "\n") {
			if lineMatchesAny(line, ms) {
				lines = append(lines, clip(strings.TrimSpace(line), maxLineBytes))
			}
		}
		ex, cut := clipLines(strings.Join(lines, "\n"), perRecord)
		out = append(out, Record{Path: f.Path, Name: fm.name, Description: fm.description, Type: fm.typ, Score: score, Excerpt: ex, Truncated: cut})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func clipLines(s string, n int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s, false
	}
	cut := clip(s, n)
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	}
	return cut, true
}
