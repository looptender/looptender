package coordname

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNameChars = 80
	MaxIDChars   = 64
	MaxProvider  = 24
	Role         = "Coordinator"
	Separator    = " · "
)

type Facts struct {
	BBProject        string `json:"bbProject,omitempty"`
	Remembered       string `json:"remembered,omitempty"`
	Folder           string `json:"folder,omitempty"`
	Lane             bool   `json:"lane"`
	SameNameProjects int    `json:"sameNameProjects,omitempty"`
}

type Source string

const (
	SourceRemembered Source = "remembered"
	SourceBB         Source = "bb"
	SourceFolder     Source = "folder"
	SourceNone       Source = "none"
)

type ProjectChoice struct {
	Project   string
	Source    Source
	BBProject string
}

type KnownLoop struct {
	Loop        string `json:"loop"`
	DisplayName string `json:"displayName,omitempty"`
	SameProject bool   `json:"sameProject"`
	Live        bool   `json:"live"`
}

type Proposal struct {
	Name     string
	ID       string
	Project  ProjectChoice
	Number   int
	Provider string
}

var providerNames = map[string]string{
	"claude-code":     "Claude Code",
	"claude":          "Claude Code",
	"codex":           "Codex",
	"acp-antigravity": "Antigravity",
	"antigravity":     "Antigravity",
	"cursor":          "Grok Build",
	"acp-cursor":      "Grok Build",
}

func isRemoved(r rune) bool {
	switch {
	case r <= 0x08, r >= 0x0e && r <= 0x1f, r >= 0x7f && r <= 0x84, r >= 0x86 && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

func Clean(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	var b strings.Builder
	space := false
	for _, r := range raw {
		if isRemoved(r) {
			continue
		}
		if unicode.IsSpace(r) || r == 0xfeff {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	s := b.String()
	if utf8.RuneCountInString(s) > MaxNameChars {
		s = string([]rune(s)[:MaxNameChars])
	}
	return strings.TrimSpace(s)
}

func ProviderName(provider, label string) string {
	if name, ok := providerNames[strings.ToLower(strings.TrimSpace(provider))]; ok {
		return name
	}
	if l := Clean(label); l != "" {
		return l
	}
	return Clean(provider)
}

func FolderName(path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func ProjectFromName(raw string) string {
	name := Clean(raw)
	if name == "" {
		return ""
	}
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.IndexFunc(name, unicode.IsUpper) >= 0 {
		return name
	}
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })
	if len(words) == 0 {
		return name
	}
	for i, w := range words {
		r, size := utf8.DecodeRuneInString(w)
		words[i] = string(unicode.ToUpper(r)) + w[size:]
	}
	return strings.Join(words, " ")
}

func LooseKey(raw string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '_' || r == '-' {
			return -1
		}
		return r
	}, strings.ToLower(Clean(raw)))
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func SlugOf(raw string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(raw), "-"), "-")
}

func ProposedProject(f Facts) ProjectChoice {
	bb := Clean(f.BBProject)
	if remembered := Clean(f.Remembered); remembered != "" {
		return ProjectChoice{Project: remembered, Source: SourceRemembered, BBProject: bb}
	}
	if bb != "" {
		return ProjectChoice{Project: ProjectFromName(bb), Source: SourceBB, BBProject: bb}
	}
	if folder := ProjectFromName(FolderName(f.Folder)); folder != "" {
		return ProjectChoice{Project: folder, Source: SourceFolder}
	}
	return ProjectChoice{Project: "Project", Source: SourceNone}
}

func fit(project, rest string, max int) string {
	room := max - utf8.RuneCountInString(rest)
	chars := []rune(project)
	if len(chars) <= room {
		return project + rest
	}
	keep := room - 1
	if keep < 1 {
		keep = 1
	}
	return strings.TrimRightFunc(string(chars[:keep]), unicode.IsSpace) + "…" + rest
}

func ClipProvider(provider string) string {
	chars := []rune(provider)
	if len(chars) <= MaxProvider {
		return provider
	}
	return strings.TrimRightFunc(string(chars[:MaxProvider-1]), unicode.IsSpace) + "…"
}

func Name(project, provider string, number int) string {
	rest := Separator + Role
	if number > 1 {
		rest += " " + strconv.Itoa(number)
	}
	if shown := ClipProvider(provider); shown != "" {
		rest += " (" + shown + ")"
	}
	return fit(project, rest, MaxNameChars)
}

func ProjectSlug(project string, f Facts, random4 string) string {
	own := SlugOf(project)
	if own == "" {
		own = SlugOf(FolderName(f.Folder))
	}
	if own == "" {
		own = "project-" + random4
	}
	if f.SameNameProjects > 0 {
		return own + "-" + random4
	}
	return own
}

func joinID(stem, suffix string) string {
	room := MaxIDChars - len(suffix)
	if room < 0 {
		room = 0
	}
	if len(stem) > room {
		stem = stem[:room]
	}
	cut := strings.TrimRight(stem, "-")
	if cut == "" {
		cut = "loop"
	}
	return cut + suffix
}

func ID(stem string, number int, taken map[string]bool) string {
	role := "-coordinator"
	if number > 1 {
		role += "-" + strconv.Itoa(number)
	}
	first := joinID(stem, role)
	if !taken[first] {
		return first
	}
	for run := 2; run < 1000; run++ {
		candidate := joinID(stem, fmt.Sprintf("%s-r%d", role, run))
		if !taken[candidate] {
			return candidate
		}
	}
	return ""
}

type Parsed struct {
	Project  string
	Number   int
	Provider string
}

var rule = regexp.MustCompile(`^(.+?) · Coordinator(?: (\d{1,3}))? \(([^()]+)\)$`)

func Parse(raw string) (Parsed, bool) {
	m := rule.FindStringSubmatch(Clean(raw))
	if m == nil {
		return Parsed{}, false
	}
	n := 1
	if m[2] != "" {
		n, _ = strconv.Atoi(m[2])
	}
	if n < 1 {
		return Parsed{}, false
	}
	return Parsed{Project: strings.TrimSpace(m[1]), Number: n, Provider: strings.TrimSpace(m[3])}, true
}

func TakenNumbers(project string, loops []KnownLoop) map[int]bool {
	out := map[int]bool{}
	for _, l := range loops {
		if !l.Live || !l.SameProject {
			continue
		}
		if p, ok := Parse(l.DisplayName); ok && sameProject(p.Project, project, Clean(l.DisplayName)) {
			out[p.Number] = true
		}
	}
	return out
}

func LowestFree(taken map[int]bool) int {
	n := 1
	for taken[n] {
		n++
	}
	return n
}

func Propose(f Facts, provider string, loops []KnownLoop, random4, project string) Proposal {
	choice := ProposedProject(f)
	if project != "" {
		choice.Project = project
	}
	number := LowestFree(TakenNumbers(choice.Project, loops))
	ids := map[string]bool{}
	for _, l := range loops {
		ids[l.Loop] = true
	}
	return Proposal{
		Name:     Name(choice.Project, provider, number),
		ID:       ID(ProjectSlug(choice.Project, f, random4), number, ids),
		Project:  choice,
		Number:   number,
		Provider: provider,
	}
}

var runSuffix = regexp.MustCompile(`-r\d+$`)

func Successor(predecessorLoop, predecessorName, provider string, loops []string) (name, id string, ok bool) {
	p, parsed := Parse(predecessorName)
	if !parsed {
		return "", "", false
	}
	taken := map[string]bool{predecessorLoop: true}
	for _, l := range loops {
		taken[l] = true
	}
	if provider == "" {
		provider = p.Provider
	}
	stem := runSuffix.ReplaceAllString(predecessorLoop, "")
	base, kept := stem, ""
	if m := roleSuffix.FindStringSubmatch(stem); m != nil {
		base, kept = m[1], m[2]
	} else if project := SlugOf(p.Project); project != "" {
		candidate := ID(project, p.Number, taken)
		return Name(p.Project, provider, p.Number), candidate, candidate != ""
	}
	for run := 2; run < 1000; run++ {
		candidate := joinID(base, fmt.Sprintf("%s-r%d", kept, run))
		if !taken[candidate] {
			return Name(p.Project, provider, p.Number), candidate, true
		}
	}
	return "", "", false
}

type IssueKind string

const (
	IssueSeparator IssueKind = "separator"
	IssueProject   IssueKind = "project"
	IssueRole      IssueKind = "role"
	IssueProvider  IssueKind = "provider"
	IssueNumber    IssueKind = "number"
)

type Issue struct {
	Kind     IssueKind
	Found    string
	Expected string
	Number   int
}

func distance(a, b []rune) int {
	row := make([]int, len(b)+1)
	for i := range row {
		row[i] = i
	}
	for i := 1; i <= len(a); i++ {
		prev := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cur := row[j]
			sub := prev
			if a[i-1] != b[j-1] {
				sub++
			}
			row[j] = min(row[j]+1, row[j-1]+1, sub)
			prev = cur
		}
	}
	return row[len(b)]
}

var (
	otherSeparator = regexp.MustCompile(`\s+([-—–|:])\s+`)
	trailingParen  = regexp.MustCompile(`\s*\(([^()]*)\)\s*$`)
	roleSuffix     = regexp.MustCompile(`^(.*?)(-coordinator(?:-\d+)?)$`)
	ruleFromEnd    = regexp.MustCompile(`^(.+) · Coordinator(?: (\d{1,3}))? \(([^()]+)\)$`)
	roleNumber     = regexp.MustCompile(`^(\S+)(?:\s+(\d{1,3}))?$`)
)

func sameProject(found, expected, whole string) bool {
	if LooseKey(found) == LooseKey(expected) {
		return true
	}
	if !strings.HasSuffix(found, "…") || !strings.HasPrefix(whole, found) {
		return false
	}
	return fit(expected, whole[len(found):], MaxNameChars) == whole
}

func sameProvider(found, expected string) bool {
	return LooseKey(found) == LooseKey(expected) || strings.TrimSpace(found) == ClipProvider(expected)
}

func numberIssue(raw string, taken map[int]bool) (Issue, bool) {
	n := 1
	if raw != "" {
		n, _ = strconv.Atoi(raw)
	}
	if n < 1 || taken[n] {
		return Issue{Kind: IssueNumber, Number: n}, true
	}
	return Issue{}, false
}

func ProjectPart(typed string) string {
	name := Clean(typed)
	if m := ruleFromEnd.FindStringSubmatch(name); m != nil {
		return strings.TrimSpace(m[1])
	}
	at := strings.Index(name, Separator)
	if other := otherSeparator.FindStringIndex(name); other != nil && (at < 0 || other[0] < at) {
		at = other[0]
	}
	if at >= 0 {
		name = name[:at]
	}
	return strings.TrimSpace(name)
}

func Issues(typed string, expected ProjectChoice, provider string, taken map[int]bool) []Issue {
	name := Clean(typed)
	var issues []Issue
	if m := ruleFromEnd.FindStringSubmatch(name); m != nil && sameProject(strings.TrimSpace(m[1]), expected.Project, name) {
		if issue, ok := numberIssue(m[2], taken); ok {
			issues = append(issues, issue)
		}
		if !sameProvider(m[3], provider) {
			issues = append(issues, Issue{Kind: IssueProvider, Found: strings.TrimSpace(m[3]), Expected: provider})
		}
		return issues
	}
	dot := strings.Index(name, Separator)
	other := otherSeparator.FindStringSubmatchIndex(name)
	head, rest := name, ""
	if dot >= 0 && (other == nil || other[0] > dot) {
		head, rest = name[:dot], name[dot+len(Separator):]
	} else if other != nil {
		issues = append(issues, Issue{Kind: IssueSeparator, Found: name[other[2]:other[3]]})
		head, rest = name[:other[0]], name[other[1]:]
	}
	if !sameProject(strings.TrimSpace(head), expected.Project, name) {
		issues = append(issues, Issue{Kind: IssueProject, Found: strings.TrimSpace(head), Expected: expected.Project})
	}
	paren := trailingParen.FindStringSubmatchIndex(rest)
	middle := rest
	if paren != nil {
		middle = rest[:paren[0]]
	}
	middle = strings.TrimSpace(middle)
	role := roleNumber.FindStringSubmatch(middle)
	switch {
	case role == nil:
		issues = append(issues, Issue{Kind: IssueRole, Found: middle})
	case role[1] != Role:
		found := ""
		if distance([]rune(strings.ToLower(role[1])), []rune(strings.ToLower(Role))) <= 3 {
			found = role[1]
		}
		issues = append(issues, Issue{Kind: IssueRole, Found: found})
	default:
		if issue, ok := numberIssue(role[2], taken); ok {
			issues = append(issues, issue)
		}
	}
	switch {
	case paren == nil || strings.TrimSpace(rest[paren[2]:paren[3]]) == "":
		issues = append(issues, Issue{Kind: IssueProvider, Expected: provider})
	case !sameProvider(rest[paren[2]:paren[3]], provider):
		issues = append(issues, Issue{Kind: IssueProvider, Found: strings.TrimSpace(rest[paren[2]:paren[3]]), Expected: provider})
	}
	return issues
}

func Random4() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "0000"
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
