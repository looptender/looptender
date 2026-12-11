package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/cortexskills"
)

var errStudioSkillsUnread = errors.New("skills were not read")

const (
	studioSkillsPath        = "api/v2/skills"
	studioSkillsMaxProjects = 4
	studioSkillsMaxGroups   = 200
)

type studioSkillRoot struct {
	Harness string   `json:"harness"`
	Scope   string   `json:"scope"`
	Project string   `json:"project,omitempty"`
	Folder  string   `json:"folder,omitempty"`
	Path    string   `json:"path,omitempty"`
	State   string   `json:"state"`
	Skills  int      `json:"skills"`
	Skipped []string `json:"skipped,omitempty"`
	Stopped string   `json:"stoppedAt,omitempty"`
}

type studioSkillInstall struct {
	Harness     string     `json:"harness"`
	Scope       string     `json:"scope"`
	Project     string     `json:"project,omitempty"`
	Folder      string     `json:"folder,omitempty"`
	Location    string     `json:"location,omitempty"`
	Path        string     `json:"path,omitempty"`
	State       string     `json:"state"`
	Description string     `json:"description,omitempty"`
	Digest      string     `json:"digest,omitempty"`
	ModifiedAt  *time.Time `json:"modifiedAt,omitempty"`
	LinkTarget  string     `json:"linkTarget,omitempty"`
}

type studioSkillGroup struct {
	Name          string               `json:"name"`
	NameDeclared  bool                 `json:"nameDeclared"`
	Installations []studioSkillInstall `json:"installations"`
	Duplicate     bool                 `json:"duplicate"`
	Conflict      bool                 `json:"conflict"`
	Broken        int                  `json:"broken"`
}

type studioSkills struct {
	SchemaVersion int                `json:"schemaVersion"`
	ReadAt        time.Time          `json:"readAt"`
	Coverage      string             `json:"coverage"`
	Discovery     string             `json:"discovery"`
	Ownership     string             `json:"ownership"`
	Comparison    string             `json:"comparison"`
	Identifiers   bool               `json:"identifiers"`
	Roots         []studioSkillRoot  `json:"roots"`
	Skills        []studioSkillGroup `json:"skills"`
	Omitted       int                `json:"omitted"`
}

type studioSkillSource struct {
	home     func() (string, error)
	projects func() []studioSkillProject
	scan     func([]cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation)
	now      func() time.Time

	mu    sync.Mutex
	cache map[bool]studioSkillsCached
}

type studioSkillsCached struct {
	at   time.Time
	body []byte
}

type studioSkillProject struct {
	Slug, Path string
}

var studioSkillHarness = map[string]string{
	"claude":                 "Claude Code",
	"codex":                  "Codex",
	"gemini":                 "Gemini",
	"antigravity_cli":        "Antigravity",
	"agents":                 "Agents",
	"cursor":                 "Grok Build",
	"grok":                   "Grok Build",
	"antigravity":            "Antigravity",
	"antigravity_ide_legacy": "Antigravity",
	"copilot":                "Copilot",
	"opencode":               "opencode",
	"github":                 "Copilot",
	"opencode_project":       "opencode",
	"agent_legacy":           "Antigravity",
}

func newStudioSkillSource() *studioSkillSource {
	return &studioSkillSource{home: os.UserHomeDir, projects: studioCortexProjects, scan: scanCortexSkills, now: time.Now}
}

func studioCortexProjects() []studioSkillProject {
	base, err := cortexProjectsRoot()
	if err != nil {
		return nil
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		return nil
	}
	out := []studioSkillProject{}
	for slug, p := range reg.Projects {
		if validSkillPath(p.RepoPath) {
			out = append(out, studioSkillProject{Slug: slug, Path: p.RepoPath})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	if len(out) > studioSkillsMaxProjects {
		out = out[:studioSkillsMaxProjects]
	}
	return out
}

func (s *studioSkillSource) read(identifiers bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.cache[identifiers]; ok && time.Since(c.at) < studioCacheFor {
		return c.body, nil
	}
	report, err := s.build(identifiers)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	if s.cache == nil {
		s.cache = map[bool]studioSkillsCached{}
	}
	s.cache[identifiers] = studioSkillsCached{at: time.Now(), body: body}
	return body, nil
}

func (s *studioSkillSource) build(identifiers bool) (studioSkills, error) {
	home, _ := s.home()
	shown := func(p string) string {
		if !identifiers {
			return ""
		}
		return studioHomePath(p, home)
	}
	type rootInfo struct {
		harness, scope, project, folder string
	}
	roots := []cortexskills.Root{}
	info := []rootInfo{}
	add := func(base, scope, project, shownBase string) {
		for _, l := range skillLayoutsFor(scope) {
			p := filepath.Join(base, filepath.FromSlash(l.path))
			if !validSkillPath(p) {
				return
			}
			roots = append(roots, cortexskills.Root{Path: p, Scope: scope, Layout: l.code})
			info = append(info, rootInfo{studioSkillHarness[l.code], scope, project, shownBase + "/" + l.path})
		}
	}
	if validSkillPath(home) {
		add(home, "user", "", "~")
	}
	for _, p := range s.projects() {
		add(p.Path, "project", p.Slug, p.Slug)
	}
	scanned, obs := s.scan(roots)
	report := cortexskills.Build(scanned, obs, true)
	out := studioSkills{SchemaVersion: studioSchemaVersion, ReadAt: s.now().UTC(), Coverage: report.Coverage, Discovery: report.Discovery,
		Ownership: report.Ownership, Comparison: report.ComparisonScope, Identifiers: identifiers, Roots: []studioSkillRoot{}, Skills: []studioSkillGroup{}}
	if len(roots) == 0 {
		out.Coverage = "incomplete"
	}
	for i, r := range report.Roots {
		out.Roots = append(out.Roots, studioSkillRoot{Harness: info[i].harness, Scope: info[i].scope, Project: info[i].project, Folder: info[i].folder, Path: shown(r.Path), State: r.State,
			Stopped: studioSkillShortPath(r.StoppedAt)})
		for _, k := range r.Skipped {
			out.Roots[i].Skipped = append(out.Roots[i].Skipped, studioSkillShortPath(k))
		}
	}
	for _, o := range obs {
		out.Roots[o.Root].Skills++
	}
	locations := map[string]map[string]bool{}
	byName := map[string]*studioSkillGroup{}
	order := []string{}
	contentOf := map[string][]string{}
	for i, sk := range report.Skills {
		root := obs[i].Root
		name, declared := sk.DeclaredName, sk.DeclaredName != ""
		if !declared {
			name = firstNonEmptyText(sk.DirectoryID, filepath.Base(sk.Path))
		}
		key := name
		if !declared {
			key = "\x00" + name
		}
		g := byName[key]
		if g == nil {
			g = &studioSkillGroup{Name: name, NameDeclared: declared, Installations: []studioSkillInstall{}}
			byName[key] = g
			order = append(order, key)
		}
		in := studioSkillInstall{Harness: info[root].harness, Scope: info[root].scope, Project: info[root].project, Folder: info[root].folder,
			Path: shown(sk.Path), State: sk.State, LinkTarget: shown(sk.LinkTarget)}
		if locations[key] == nil {
			locations[key] = map[string]bool{}
		}
		in.Location = studioSkillLocation(info[root].folder, scanned[root].Path, sk.Path, locations[key])
		if sk.State == "observed" {
			in.Description = cortexskills.Description(obs[i].Data)
			in.Digest = studioSkillDigest(obs[i].Data)
			if m := obs[i].ModTime; !m.IsZero() {
				m = m.UTC()
				in.ModifiedAt = &m
			}
			contentOf[key] = append(contentOf[key], sk.Content)
		}
		if sk.State == "broken_link" {
			g.Broken++
		}
		g.Installations = append(g.Installations, in)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return strings.ToLower(byName[order[i]].Name) < strings.ToLower(byName[order[j]].Name)
	})
	for _, key := range order {
		g := byName[key]
		g.Duplicate = len(g.Installations) > 1
		g.Conflict = studioDistinct(contentOf[key]) > 1
		if len(out.Skills) >= studioSkillsMaxGroups {
			out.Omitted++
			continue
		}
		out.Skills = append(out.Skills, *g)
	}
	return out, nil
}

func studioSkillLocation(folder, root, path string, seen map[string]bool) string {
	label := folder
	if rel, err := filepath.Rel(root, filepath.Dir(filepath.Dir(path))); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		label = folder + "/" + studioSkillShortPath(filepath.ToSlash(rel))
	}
	unique := label
	for n := 2; seen[unique]; n++ {
		unique = fmt.Sprintf("%s (%d)", label, n)
	}
	seen[unique] = true
	return unique
}

func studioSkillShortPath(rel string) string {
	if rel == "" || rel == "." {
		return ""
	}
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if r := []rune(p); len(r) > 20 {
			parts[i] = string(r[:8]) + "…"
		}
	}
	return strings.Join(parts, "/")
}

func studioSkillDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])[:12]
}

func studioDistinct(values []string) int {
	seen := map[string]bool{}
	for _, v := range values {
		seen[v] = true
	}
	return len(seen)
}

func studioHomePath(p, home string) string {
	if p == "" || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return p
}

func firstNonEmptyText(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *studioAPI) serveSkills(w http.ResponseWriter, r *http.Request, rest string) bool {
	if rest != studioSkillsPath {
		return false
	}
	body, err := s.skillsBody(r.Context(), r.URL.Query().Get("identifiers") == "1")
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
	return true
}

func (s *studioAPI) skillsBody(ctx context.Context, identifiers bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.skills == nil {
		return nil, errStudioSkillsUnread
	}
	return s.skills.read(identifiers)
}
