package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexskills"
)

const studioSkillHome = "/home/example"

func studioSkillDoc(name, description, body string) []byte {
	return []byte("---\nname: " + name + "\ndescription: " + description + "\n---\n" + body + "\n")
}

func studioSkillFixture() *studioSkillSource {
	deploy := studioSkillDoc("deploy", "Ship the example app to staging.", "Run the deploy steps.")
	deployOther := studioSkillDoc("deploy", "Ship the example app to staging.", "Run other deploy steps.")
	review := studioSkillDoc("review", "Review a pull request\n  in   two passes.", "Read the diff twice.")
	return &studioSkillSource{
		home: func() (string, error) { return studioSkillHome, nil },
		projects: func() []studioSkillProject {
			return []studioSkillProject{{Slug: "example-app", Path: "/work/example-app"}}
		},
		now: func() time.Time { return dockNow },
		scan: func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
			for i := range roots {
				roots[i].Code = "observed"
			}
			path := func(root int, dir string) string { return filepath.Join(roots[root].Path, dir, "SKILL.md") }
			return roots, []cortexskills.Observation{
				{Root: 0, Path: path(0, "deploy"), DirectoryID: "deploy", Code: "observed", FileKey: "f1", Data: deploy, ModTime: dockNow.Add(-2 * time.Hour)},
				{Root: 4, Path: path(4, "deploy"), DirectoryID: "deploy", Code: "observed", FileKey: "f2", Data: deployOther},
				{Root: 1, Path: path(1, "review"), DirectoryID: "review", Code: "observed", FileKey: "f3", Data: review},
				{Root: 5, Path: path(5, "review"), DirectoryID: "review", Code: "observed", FileKey: "f4", Data: review},
				{Root: 3, Path: path(3, "gone"), DirectoryID: "gone", LinkTarget: "/elsewhere/gone", Code: "broken_link"},
			}
		},
	}
}

func TestStudioSkillsGroupsByNameWithoutBodies(t *testing.T) {
	src := studioSkillFixture()
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Roots) != 10 || out.Roots[0].Harness != "Claude Code" || out.Roots[5].Project != "example-app" || out.Discovery != "not_verified" {
		t.Fatalf("roots: %+v", out.Roots)
	}
	names := []string{}
	for _, g := range out.Skills {
		names = append(names, g.Name)
	}
	if strings.Join(names, ",") != "deploy,gone,review" {
		t.Fatalf("groups: %v", names)
	}
	deploy, gone, review := out.Skills[0], out.Skills[1], out.Skills[2]
	if !deploy.Duplicate || !deploy.Conflict || deploy.Installations[0].Digest == deploy.Installations[1].Digest || !strings.HasPrefix(deploy.Installations[0].Digest, "sha256:") {
		t.Errorf("deploy: %+v", deploy)
	}
	if deploy.Installations[0].Harness != "Claude Code" || deploy.Installations[1].Harness != "Agents" || deploy.Installations[0].Description != "Ship the example app to staging." {
		t.Errorf("deploy installs: %+v", deploy.Installations)
	}
	if !review.Duplicate || review.Conflict || review.Installations[1].Scope != "project" || review.Installations[0].Description != "Review a pull request in two passes." {
		t.Errorf("review: %+v", review)
	}
	if out.Roots[0].Folder != "~/.claude/skills" || out.Roots[5].Folder != "example-app/.claude/skills" || out.Roots[0].Path != "" {
		t.Errorf("root folders: %+v %+v", out.Roots[0], out.Roots[5])
	}
	if d := deploy.Installations[0]; d.Folder != "~/.claude/skills" || d.Path != "" || d.ModifiedAt == nil || !d.ModifiedAt.Equal(dockNow.Add(-2*time.Hour)) {
		t.Errorf("deploy copy folder and time: %+v", d)
	}
	if d := deploy.Installations[1]; d.Folder != "~/.agents/skills" || d.ModifiedAt != nil {
		t.Errorf("a copy read without a time got one: %+v", d)
	}
	if r := review.Installations[1]; r.Folder != "example-app/.claude/skills" {
		t.Errorf("project copy folder: %+v", r)
	}
	if gone.Installations[0].ModifiedAt != nil {
		t.Error("a broken link got a modified time")
	}
	if gone.NameDeclared || gone.Broken != 1 || gone.Installations[0].Digest != "" || gone.Installations[0].Harness != "Antigravity" {
		t.Errorf("gone: %+v", gone)
	}
	body, _ := json.Marshal(out)
	for _, bad := range []string{"Run the deploy steps", "Read the diff", "/home/example", "/work/example-app", "/elsewhere", `"path"`, "linkTarget"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("skills without identifiers carry %q: %s", bad, body)
		}
	}
}

func TestStudioSkillsShowPathsOnlyWithIdentifiers(t *testing.T) {
	out, err := studioSkillFixture().build(true)
	if err != nil {
		t.Fatal(err)
	}
	in := out.Skills[0].Installations[0]
	if !out.Identifiers || in.Path != "~/.claude/skills/deploy/SKILL.md" || out.Roots[5].Path != "/work/example-app/.claude/skills" {
		t.Errorf("paths: %+v %+v", in, out.Roots[5])
	}
	if g := out.Skills[1].Installations[0]; g.LinkTarget != "/elsewhere/gone" {
		t.Errorf("link target: %+v", g)
	}
	body, _ := json.Marshal(out)
	if strings.Contains(string(body), "Run the deploy steps") {
		t.Errorf("a skill body was served: %s", body)
	}
}

func TestStudioSkillsEndpointIsReadOnly(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	w.h.studio.skills = studioSkillFixture()
	rec := w.request(http.MethodGet, studioSkillsPath, "", nil)
	var out studioSkills
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Identifiers || len(out.Skills) != 3 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodGet, studioSkillsPath+"?identifiers=1", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "~/.claude/skills/deploy/SKILL.md") {
		t.Fatalf("get with identifiers: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodPost, studioSkillsPath, "{}", nil)
	if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusForbidden {
		t.Fatalf("post: %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodGet, studioSkillsPath, "", func(r *http.Request) { r.Header.Del("Cookie") }); rec.Code == 200 {
		t.Fatalf("no session: %d", rec.Code)
	}
}

func TestStudioSkillsCountOnlyDeadLinksAsBroken(t *testing.T) {
	src := studioSkillFixture()
	src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		for i := range roots {
			roots[i].Code = "observed"
		}
		path := func(root int, dir string) string { return filepath.Join(roots[root].Path, dir) }
		return roots, []cortexskills.Observation{
			{Root: 0, Path: path(0, "deploy"), DirectoryID: "deploy", LinkTarget: "/src/skills/deploy", Code: "external_link_unknown"},
			{Root: 1, Path: path(1, "chain"), DirectoryID: "chain", LinkTarget: "/src/skills/chain", Code: "link_chain_unknown"},
		}
	}
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Skills) != 2 {
		t.Fatalf("groups: %+v", out.Skills)
	}
	for _, g := range out.Skills {
		if g.Broken != 0 {
			t.Errorf("%s counted as broken: %+v", g.Name, g)
		}
	}
}
