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
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/cortexskills"
)

var errStudioSkillsUnread = errors.New("skills were not read")

const (
	studioSkillsPath        = "api/v2/skills"
	studioSkillsMaxProjects = 4
	studioSkillsMaxGroups   = 200
	studioSkillsMaxRoutes   = 16
)

type studioSkillRoute struct {
	Rank         int    `json:"rank"`
	ID           string `json:"id,omitempty"`
	ProviderName string `json:"providerName"`
	Model        string `json:"model"`
	Effort       string `json:"effort,omitempty"`
}

type studioSkillRouteRead struct {
	AccountsDir    string
	AccountFolders []string
	Folders        []studioSkillRouteFolder
	Problem        string
}

type studioSkillRouteFolder struct {
	Path    string
	Layout  string
	Routes  []studioSkillRoute
	Omitted bool
}

type studioSkillRoot struct {
	Harness       string             `json:"harness"`
	Scope         string             `json:"scope"`
	Project       string             `json:"project,omitempty"`
	Folder        string             `json:"folder,omitempty"`
	Path          string             `json:"path,omitempty"`
	State         string             `json:"state"`
	Skills        int                `json:"skills"`
	Skipped       []string           `json:"skipped,omitempty"`
	Stopped       string             `json:"stoppedAt,omitempty"`
	Routes        []studioSkillRoute `json:"routes,omitempty"`
	DefaultFolder string             `json:"defaultFolder,omitempty"`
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
	Documents     bool               `json:"documents,omitempty"`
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

	RouteFoldersOmitted int    `json:"routeFoldersOmitted,omitempty"`
	RouteFoldersProblem string `json:"routeFoldersProblem,omitempty"`
}

type studioSkillSource struct {
	home     func() (string, error)
	projects func() []studioSkillProject
	routes   func() studioSkillRouteRead
	scan     func([]cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation)
	now      func() time.Time

	mu    sync.Mutex
	cache map[bool]studioSkillsCached
	past  studioSkillPast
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

func newStudioSkillSource(reader *dockReader) *studioSkillSource {
	s := &studioSkillSource{home: os.UserHomeDir, projects: studioCortexProjects, scan: scanCortexSkills, now: time.Now}
	if reader != nil {
		dir := reader.accountsDir
		s.routes = func() studioSkillRouteRead { return studioSkillRouteFolders(dir) }
	}
	return s
}

func studioSkillRouteFolders(accountsDir string) studioSkillRouteRead {
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return studioSkillRouteRead{Problem: "accounts_directory_unavailable"}
	}
	out := studioSkillRouteRead{AccountsDir: dir}
	catalog, err := accounts.Load(dir)
	if err != nil {
		out.Problem = "catalog_unreadable"
		return out
	}
	out.AccountFolders = studioSkillAccountFolders(dir, catalog)
	path, err := config.StandardRoutesPath()
	if err != nil {
		out.Problem = "routes_unreadable"
		return out
	}
	routes, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	if err != nil {
		out.Problem = "routes_unreadable"
		return out
	}
	out.Folders = studioSkillRouteFoldersFrom(dir, catalog, routes.Routes)
	return out
}

var studioSkillRouteLayouts = map[string]string{"claude-code": "claude", "codex": "codex"}

func skillPathWithin(parent, dir string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func studioSkillAccountFolders(accountsDir string, catalog accounts.File) []string {
	out := []string{}
	for _, e := range catalog.Entries {
		if dir := filepath.Clean(e.Directory); e.Mode == "explicit_directory" && skillPathWithin(accountsDir, dir) && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	sort.Strings(out)
	return out
}

func studioSkillRouteFoldersFrom(accountsDir string, catalog accounts.File, routes []config.Route) []studioSkillRouteFolder {
	folders := map[string]bool{}
	for _, e := range catalog.Entries {
		if e.Mode != "explicit_directory" || studioSkillRouteLayouts[e.Provider] == "" {
			continue
		}
		if dir := filepath.Clean(e.Directory); skillPathWithin(accountsDir, dir) {
			folders[e.Provider+"\x00"+dir] = true
		}
	}
	out := []studioSkillRouteFolder{}
	at := map[string]int{}
	for i, rt := range routes {
		dir := filepath.Clean(rt.AccountDir)
		if rt.Disabled || rt.AccountDir == "" || !folders[rt.Provider+"\x00"+dir] {
			continue
		}
		ref := studioSkillRoute{Rank: i + 1, ID: rt.ID, ProviderName: studioProviderName(rt.Provider), Model: rt.Model, Effort: rt.Effort}
		if n, ok := at[dir]; ok {
			out[n].Routes = append(out[n].Routes, ref)
			continue
		}
		skills := filepath.Join(dir, "skills")
		if !validSkillPath(skills) {
			continue
		}
		if len(out) >= studioSkillsMaxRoutes {
			at[dir] = len(out)
			out = append(out, studioSkillRouteFolder{Omitted: true})
			continue
		}
		at[dir] = len(out)
		out = append(out, studioSkillRouteFolder{Path: skills, Layout: studioSkillRouteLayouts[rt.Provider], Routes: []studioSkillRoute{ref}})
	}
	return out
}

func studioSkillRouteLabel(routes []studioSkillRoute) string {
	ranks := []string{}
	for _, r := range routes {
		ranks = append(ranks, fmt.Sprint(r.Rank))
	}
	if len(ranks) == 1 {
		return "Route " + ranks[0] + " · skills"
	}
	return "Routes " + strings.Join(ranks, ", ") + " · skills"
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
	return s.inventory(identifiers, nil)
}

func (s *studioSkillSource) inventory(identifiers bool, match *skillDocumentMatch) (studioSkills, error) {
	home, _ := s.home()
	shown := func(p string) string {
		if !identifiers {
			return ""
		}
		return studioHomePath(p, home)
	}
	type rootInfo struct {
		harness, scope, project, folder, defaultFolder string
		routes                                         []studioSkillRoute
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
			info = append(info, rootInfo{harness: studioSkillHarness[l.code], scope: scope, project: project, folder: shownBase + "/" + l.path})
		}
	}
	if validSkillPath(home) {
		add(home, "user", "", "~")
	}
	for _, p := range s.projects() {
		add(p.Path, "project", p.Slug, p.Slug)
	}
	routesOmitted := 0
	read := studioSkillRouteRead{}
	if s.routes != nil {
		read = s.routes()
		if s.past == nil {
			s.past = studioSkillPast{}
		}
		s.past.remember(read.AccountsDir, read.AccountFolders)
		for _, f := range read.Folders {
			if f.Omitted {
				routesOmitted++
				continue
			}
			refs := []studioSkillRoute{}
			for _, r := range f.Routes {
				if !identifiers {
					r.ID = ""
				}
				refs = append(refs, r)
			}
			def := ""
			for _, l := range skillLayoutsFor("user") {
				if l.code == f.Layout {
					def = "~/" + l.path
				}
			}
			roots = append(roots, cortexskills.Root{Path: f.Path, Scope: "user", Layout: f.Layout})
			info = append(info, rootInfo{harness: studioSkillHarness[f.Layout], scope: "route", folder: studioSkillRouteLabel(f.Routes), defaultFolder: def, routes: refs})
		}
	}
	var guard *studioSkillGuard
	if identifiers && s.routes != nil {
		dir := read.AccountsDir
		if read.Problem == "catalog_unreadable" {
			dir = ""
		}
		guard = newStudioSkillGuard(dir, home, read.AccountFolders, s.past)
	}
	shownFor := func(root int, p string) string {
		if info[root].scope == "route" {
			return ""
		}
		if guard != nil {
			return guard.shown(p)
		}
		return shown(p)
	}
	if match != nil {
		match.home, match.routes, match.roots, match.past = home, read, roots, s.past
	}
	scanned, obs := s.scan(roots)
	report := cortexskills.Build(scanned, obs, true)
	out := studioSkills{SchemaVersion: studioSchemaVersion, ReadAt: s.now().UTC(), Coverage: report.Coverage, Discovery: report.Discovery,
		Ownership: report.Ownership, Comparison: report.ComparisonScope, Identifiers: identifiers, Roots: []studioSkillRoot{}, Skills: []studioSkillGroup{}}
	if len(roots) == 0 {
		out.Coverage = "incomplete"
	}
	out.RouteFoldersOmitted = routesOmitted
	out.RouteFoldersProblem = read.Problem
	if read.Problem != "" {
		out.Coverage = "incomplete"
	}
	for i, r := range report.Roots {
		out.Roots = append(out.Roots, studioSkillRoot{Harness: info[i].harness, Scope: info[i].scope, Project: info[i].project, Folder: info[i].folder, Path: shownFor(i, r.Path), State: r.State,
			Stopped: studioSkillShortPath(r.StoppedAt), Routes: info[i].routes, DefaultFolder: info[i].defaultFolder})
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
			Path: shownFor(root, sk.Path), State: sk.State, LinkTarget: shown(sk.LinkTarget)}
		switch {
		case info[root].scope == "route" || sk.LinkTarget == "" || sk.State == "unsafe_path":
			in.LinkTarget = ""
			if sk.State == "unsafe_path" {
				in.Path = ""
			}
		case guard != nil:
			in.LinkTarget = firstNonEmptyText(guard.shown(sk.Path), guard.shown(filepath.Dir(sk.Path)))
		}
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
		if match != nil && name == match.name && in.Location == match.location && in.Digest == match.digest {
			match.count++
			match.group = g
			match.install, match.observation = in, obs[i]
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
		if match != nil && match.group == g {
			match.visible = true
		}
		out.Skills = append(out.Skills, *g)
	}
	if guard != nil && !guard.unchanged() {
		studioSkillsWithholdPaths(&out)
	}
	return out, nil
}

func studioSkillsWithholdPaths(out *studioSkills) {
	for i := range out.Roots {
		out.Roots[i].Path = ""
	}
	for i := range out.Skills {
		for j := range out.Skills[i].Installations {
			out.Skills[i].Installations[j].Path, out.Skills[i].Installations[j].LinkTarget = "", ""
		}
	}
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

func (s *studioAPI) serveSkills(w http.ResponseWriter, r *http.Request, rest string, h *panelHandler, session string) bool {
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
	if h.skillDocumentsAllowed(session) {
		var report studioSkills
		if json.Unmarshal(body, &report) != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return true
		}
		report.Documents = true
		_ = json.NewEncoder(w).Encode(report)
	} else {
		_, _ = w.Write(body)
	}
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
