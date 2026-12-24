package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexskills"
	"github.com/looptender/looptender/internal/testpath"
)

var studioSkillHome = testpath.Abs("/home/example")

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
			return []studioSkillProject{{Slug: "example-app", Path: testpath.Abs("/work/example-app")}}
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
				{Root: 11, Path: path(11, "review"), DirectoryID: "review", Code: "observed", FileKey: "f4", Data: review},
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
	if len(out.Roots) != 21 || out.Roots[0].Harness != "Claude Code" || out.Roots[11].Project != "example-app" || out.Discovery != "not_verified" {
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
	if out.Roots[0].Folder != "~/.claude/skills" || out.Roots[11].Folder != "example-app/.claude/skills" || out.Roots[0].Path != "" {
		t.Errorf("root folders: %+v %+v", out.Roots[0], out.Roots[11])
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
	if !out.Identifiers || in.Path != "~/.claude/skills/deploy/SKILL.md" || out.Roots[11].Path != testpath.Abs("/work/example-app/.claude/skills") {
		t.Errorf("paths: %+v %+v", in, out.Roots[11])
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

func TestStudioSkillsLabelEveryCopyApartAndCountEachFolder(t *testing.T) {
	src := studioSkillFixture()
	doc := studioSkillDoc("docx", "Edit example documents.", "Steps.")
	other := studioSkillDoc("docx", "Edit example documents.", "Other steps.")
	idA := "aaaaaaaa-1111-2222-3333-444444444444_example"
	idB := "bbbbbbbb-1111-2222-3333-444444444444_example"
	idA2 := "aaaaaaaa-9999-8888-7777-666666666666_example"
	src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		for i := range roots {
			roots[i].Code = "observed"
		}
		roots[2].Code = "missing"
		roots[0].Skipped = []string{".trash", "synced/" + idA + "/.staging"}
		roots[1].Code = "depth_limit"
		roots[1].StoppedAt = "deep/" + idB + "/more"
		path := func(dir string) string { return filepath.Join(roots[0].Path, dir, "SKILL.md") }
		return roots, []cortexskills.Observation{
			{Root: 0, Path: path("docx"), DirectoryID: "docx", Code: "observed", FileKey: "f1", Data: doc},
			{Root: 0, Path: path("synced/" + idA + "/docx"), DirectoryID: "docx", Code: "observed", FileKey: "f2", Data: doc},
			{Root: 0, Path: path("synced/" + idB + "/docx"), DirectoryID: "docx", Code: "observed", FileKey: "f3", Data: other},
			{Root: 0, Path: path("synced/" + idA2 + "/docx"), DirectoryID: "docx", Code: "observed", FileKey: "f4", Data: other},
		}
	}
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, in := range out.Skills[0].Installations {
		got = append(got, in.Location)
	}
	want := "~/.claude/skills,~/.claude/skills/synced/aaaaaaaa…,~/.claude/skills/synced/bbbbbbbb…,~/.claude/skills/synced/aaaaaaaa… (2)"
	if strings.Join(got, ",") != want {
		t.Fatalf("locations: %q", got)
	}
	if r := out.Roots[0]; r.Skills != 4 || strings.Join(r.Skipped, ",") != ".trash,synced/aaaaaaaa…/.staging" {
		t.Errorf("claude root: %+v", r)
	}
	if r := out.Roots[1]; r.Skills != 0 || r.State != "depth_limit" || r.Stopped != "deep/bbbbbbbb…/more" {
		t.Errorf("codex root: %+v", r)
	}
	if r := out.Roots[2]; r.Skills != 0 || r.State != "missing" {
		t.Errorf("gemini root: %+v", r)
	}
	body, _ := json.Marshal(out)
	if strings.Contains(string(body), "1111-2222") {
		t.Errorf("a long folder id was sent whole: %s", body)
	}
}
