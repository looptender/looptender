package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/cortexskills"
	"github.com/looptender/looptender/internal/testpath"
)

func TestStudioSkillRouteFoldersOnlyCatalogFoldersInsideTheAccountsDirectory(t *testing.T) {
	dir := testpath.Abs("/home/example/.config/looptender/accounts")
	catalog := accounts.File{Entries: []accounts.Entry{
		{Provider: "claude-code", Mode: "explicit_directory", Directory: dir + "/acct-a", Label: "Example Ship A"},
		{Provider: "codex", Mode: "explicit_directory", Directory: dir + "/acct-b/", Label: "Example Ship B"},
		{Provider: "claude-code", Mode: "explicit_directory", Directory: testpath.Abs("/home/example/elsewhere"), Label: "Example Ship C"},
		{Provider: "cursor", Mode: "explicit_directory", Directory: dir + "/acct-d", Label: "Example Ship D"},
		{Provider: "claude-code", Mode: "inherited", Label: "Example Ship E"},
		{Provider: "claude-code", Mode: "explicit_directory", Directory: dir, Label: "Example Ship F"},
	}}
	routes := []config.Route{
		{ID: "claude-a", Provider: "claude-code", Model: "example-large", Effort: "medium", AccountDir: dir + "/acct-a"},
		{ID: "claude-plain", Provider: "claude-code", Model: "example-large"},
		{ID: "codex-b", Provider: "codex", Model: "example-codex", AccountDir: dir + "/acct-b"},
		{ID: "claude-a-small", Provider: "claude-code", Model: "example-small", AccountDir: dir + "/acct-a/"},
		{ID: "claude-elsewhere", Provider: "claude-code", Model: "example-large", AccountDir: testpath.Abs("/home/example/elsewhere")},
		{ID: "codex-on-a", Provider: "codex", Model: "example-codex", AccountDir: dir + "/acct-a"},
		{ID: "claude-not-listed", Provider: "claude-code", Model: "example-large", AccountDir: dir + "/acct-z"},
		{ID: "claude-root", Provider: "claude-code", Model: "example-large", AccountDir: dir},
		{ID: "codex-b-off", Provider: "codex", Model: "example-codex", AccountDir: dir + "/acct-b", Disabled: true},
	}
	got := studioSkillRouteFoldersFrom(dir, catalog, routes)
	if len(got) != 2 {
		t.Fatalf("folders: %+v", got)
	}
	a, b := got[0], got[1]
	if a.Path != filepath.Join(dir, "acct-a", "skills") || a.Layout != "claude" || len(a.Routes) != 2 || a.Routes[0].Rank != 1 || a.Routes[1].Rank != 4 || a.Routes[1].ID != "claude-a-small" || a.Routes[0].ProviderName != "Claude Code" {
		t.Errorf("claude folder: %+v", a)
	}
	if b.Path != filepath.Join(dir, "acct-b", "skills") || b.Layout != "codex" || len(b.Routes) != 1 || b.Routes[0].Rank != 3 {
		t.Errorf("codex folder: %+v", b)
	}
	if studioSkillRouteLabel(a.Routes) != "Routes 1, 4 · skills" || studioSkillRouteLabel(b.Routes) != "Route 3 · skills" {
		t.Errorf("labels: %q %q", studioSkillRouteLabel(a.Routes), studioSkillRouteLabel(b.Routes))
	}
	body, _ := json.Marshal(got)
	if strings.Contains(string(body), "Example Ship") {
		t.Errorf("an account name reached the route folders: %s", body)
	}
}

func TestStudioSkillRouteFoldersCountWhatTheCapLeavesOut(t *testing.T) {
	dir := testpath.Abs("/home/example/accounts")
	catalog := accounts.File{}
	routes := []config.Route{}
	for i := range studioSkillsMaxRoutes + 2 {
		d := filepath.Join(dir, "acct-"+string(rune('a'+i)))
		catalog.Entries = append(catalog.Entries, accounts.Entry{Provider: "claude-code", Mode: "explicit_directory", Directory: d})
		routes = append(routes, config.Route{ID: "r", Provider: "claude-code", Model: "example", AccountDir: d})
	}
	src := studioSkillFixture()
	src.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: dir, Folders: studioSkillRouteFoldersFrom(dir, catalog, routes)}
	}
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	if out.RouteFoldersOmitted != 2 || len(out.Roots) != 21+studioSkillsMaxRoutes {
		t.Fatalf("omitted %d roots %d", out.RouteFoldersOmitted, len(out.Roots))
	}
}

func studioSkillRouteFixture() *studioSkillSource {
	src := studioSkillFixture()
	deploy := studioSkillDoc("deploy", "Ship the example app to staging.", "Run the deploy steps.")
	extra := studioSkillDoc("route-only", "Only this route has it.", "Route steps.")
	src.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: testpath.Abs("/home/example/.config/looptender/accounts"), Folders: []studioSkillRouteFolder{{Path: testpath.Abs("/home/example/.config/looptender/accounts/acct-example/skills"), Layout: "claude",
			Routes: []studioSkillRoute{{Rank: 2, ID: "claude-second", ProviderName: "Claude Code", Model: "example-large", Effort: "medium"}}}}}
	}
	src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		for i := range roots {
			roots[i].Code = "observed"
		}
		r := len(roots) - 1
		path := func(root int, dir string) string { return filepath.Join(roots[root].Path, dir, "SKILL.md") }
		return roots, []cortexskills.Observation{
			{Root: 0, Path: path(0, "deploy"), DirectoryID: "deploy", Code: "observed", FileKey: "f1", Data: deploy},
			{Root: r, Path: path(r, "deploy"), DirectoryID: "deploy", Code: "observed", FileKey: "f2", Data: deploy, ModTime: dockNow},
			{Root: r, Path: path(r, "synced/route-only"), DirectoryID: "route-only", Code: "observed", FileKey: "f3", Data: extra},
			{Root: r, Path: path(r, "linked"), DirectoryID: "linked", LinkTarget: "/home/example/.config/looptender/accounts/acct-example/.credentials.json", Code: "external_link_unknown"},
		}
	}
	return src
}

func TestStudioSkillsLabelRouteFoldersByRouteWithoutIdentifiers(t *testing.T) {
	out, err := studioSkillRouteFixture().build(false)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Roots[len(out.Roots)-1]
	if r.Scope != "route" || r.Harness != "Claude Code" || r.Folder != "Route 2 · skills" || r.DefaultFolder != "~/.claude/skills" || r.Skills != 3 || r.Path != "" {
		t.Fatalf("route root: %+v", r)
	}
	if len(r.Routes) != 1 || r.Routes[0].Rank != 2 || r.Routes[0].ID != "" || r.Routes[0].Model != "example-large" {
		t.Errorf("route refs: %+v", r.Routes)
	}
	var only studioSkillGroup
	for _, g := range out.Skills {
		if g.Name == "route-only" {
			only = g
		}
	}
	if len(only.Installations) != 1 || only.Installations[0].Scope != "route" || only.Installations[0].Location != "Route 2 · skills/synced" {
		t.Errorf("route-only: %+v", only)
	}
	body, _ := json.Marshal(out)
	studioValidateServed(t, "skills", body)
	for _, bad := range []string{"acct-example", "accounts", ".config/looptender", "/home/example", "claude-second", "credentials", `"path"`, "linkTarget"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("skills without identifiers carry %q: %s", bad, body)
		}
	}
}

func TestStudioSkillsRouteFoldersShowRouteIDsButNoPathsWithIdentifiers(t *testing.T) {
	out, err := studioSkillRouteFixture().build(true)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Roots[len(out.Roots)-1]
	if r.Routes[0].ID != "claude-second" || r.Path != "" {
		t.Fatalf("route root with identifiers: %+v", r)
	}
	if out.Roots[0].Path != "" {
		t.Errorf("a folder that does not exist was sent with a path: %+v", out.Roots[0])
	}
	body, _ := json.Marshal(out)
	studioValidateServed(t, "skills", body)
	for _, bad := range []string{"acct-example", "accounts/", "credentials"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("skills with identifiers carry %q: %s", bad, body)
		}
	}
}

func TestStudioSkillsWithoutAReaderReadNoRouteFolders(t *testing.T) {
	if newStudioSkillSource(nil).routes != nil {
		t.Fatal("a source with no reader would read the default accounts directory")
	}
}

func TestStudioSkillsLinkTargetsThatCannotBeResolvedAreWithheld(t *testing.T) {
	src := studioSkillRouteFixture()
	scan := src.scan
	src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		roots, obs := scan(roots)
		home := filepath.Join(roots[0].Path, "linked-%s", "SKILL.md")
		obs = append(obs,
			cortexskills.Observation{Root: 0, Path: strings.Replace(home, "%s", "abs", 1), DirectoryID: "linked-abs", LinkTarget: "/home/example/.config/looptender/accounts/acct-example/skills/abs", Code: "external_link_unknown"},
			cortexskills.Observation{Root: 0, Path: strings.Replace(home, "%s", "rel", 1), DirectoryID: "linked-rel", LinkTarget: "../../.config/looptender/accounts/acct-example/skills/rel", Code: "external_link_unknown"},
			cortexskills.Observation{Root: 0, Path: strings.Replace(home, "%s", "out", 1), DirectoryID: "linked-out", LinkTarget: "/srv/example/skills/out", Code: "external_link_unknown"},
		)
		return roots, obs
	}
	out, err := src.build(true)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	if strings.Contains(string(body), "acct-example") || strings.Contains(string(body), "/srv/example") || strings.Contains(string(body), "linkTarget") {
		t.Fatalf("link targets: %s", body)
	}
}

func TestStudioSkillsSayWhenRouteFoldersCouldNotBeRead(t *testing.T) {
	root := t.TempDir()
	isolateAccountUseTestUserDir(t, root)
	routesFile := filepath.Join(root, "routes.yaml")
	if err := os.WriteFile(routesFile, []byte("version: 1\nroutes:\n  - {id: Claude-Upper, provider: claude-code, model: example, group: g, enter: headless}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesFile)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	read := studioSkillRouteFolders("")
	if read.Problem != "routes_unreadable" || len(read.Folders) != 0 {
		t.Fatalf("read: %+v", read)
	}
	if err := os.Remove(routesFile); err != nil {
		t.Fatal(err)
	}
	if read := studioSkillRouteFolders(""); read.Problem != "" {
		t.Fatalf("a missing routes.yaml is not a problem: %+v", read)
	}
	src := studioSkillFixture()
	src.routes = func() studioSkillRouteRead { return studioSkillRouteRead{Problem: "catalog_unreadable"} }
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	studioValidateServed(t, "skills", body)
	if out.RouteFoldersProblem != "catalog_unreadable" || out.Coverage != "incomplete" {
		t.Fatalf("problem not reported: %+v", out)
	}
}
