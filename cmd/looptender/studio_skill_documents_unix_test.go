//go:build darwin || linux

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexskills"
)

const exampleFolder = "~/.agents/skills"
const exampleDocument = "---\nname: review\ndescription: Review a fictional change.\n---\nPrivate example instructions.\n"

type skillWorld struct {
	studioWorld
	home, path, form string
}

func newSkillWorld(t *testing.T) skillWorld {
	t.Helper()
	w, _ := newStudioWorld(t, "")
	home := skillsTemp(t)
	w.h.studio.skills = &studioSkillSource{home: func() (string, error) { return home, nil }, projects: func() []studioSkillProject { return nil }, routes: func() studioSkillRouteRead { return studioSkillRouteRead{AccountsDir: filepath.Join(home, "accounts")} }, scan: scanCortexSkills, now: time.Now}
	w.h.changes.controlsOnly = false
	var err error
	w.session, err = w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	return skillWorld{w, home, filepath.Join(home, ".agents/skills/review/SKILL.md"), w.h.changes.prepareValue(w.session)}
}

func (w skillWorld) post(t *testing.T, step, token string, q map[string]string) panelChangeReply {
	t.Helper()
	b, _ := json.Marshal(q)
	rec := w.request("POST", studioSkillsPath+"/"+step, string(b), func(r *http.Request) { r.Header.Set(panelFormHeader, token) })
	studioValidateServed(t, "changeReply", rec.Body.Bytes())
	var reply panelChangeReply
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "Private example") || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.SchemaVersion != 2 || (reply.Result == nil) == (reply.Preview == nil) {
		t.Fatalf("%s unexpected reply %d %s", step, rec.Code, rec.Body)
	}
	return reply
}

func (w skillWorld) read(t *testing.T, location, content string) skillDocument {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"name": "review", "location": location, "digest": studioSkillDigest([]byte(content))})
	rec := w.request("POST", studioSkillsPath+"/read", string(b), func(r *http.Request) { r.Header.Set(panelFormHeader, w.form) })
	studioValidateServed(t, "skillDocumentRead", b)
	studioValidateServed(t, "skillDocument", rec.Body.Bytes())
	var doc skillDocument
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &doc) != nil || doc.SchemaVersion != 1 || doc.Content != content || len(doc.Revision) != 71 {
		t.Fatalf("read %d %s", rec.Code, rec.Body)
	}
	return doc
}

func exampleCreate() map[string]string {
	return map[string]string{"action": "create", "folder": exampleFolder, "name": "review", "content": exampleDocument}
}

func exampleEdit(doc skillDocument, location string) map[string]string {
	return map[string]string{"action": "edit", "location": location, "digest": studioSkillDigest([]byte(doc.Content)), "revision": doc.Revision, "name": "review", "content": exampleDocument + "More instructions."}
}

func (w skillWorld) prepare(t *testing.T, q map[string]string) string {
	t.Helper()
	p := w.post(t, "prepare", w.form, q)
	if p.Preview == nil || p.Preview.Form == "" {
		t.Fatalf("no preview: %+v", p.Result)
	}
	if want := map[string]string{"create": "Create skill", "edit": "Save changes"}[q["action"]]; p.Preview.Confirm != want {
		t.Fatalf("confirmation says %q, want %q", p.Preview.Confirm, want)
	}
	return p.Preview.Form
}

func TestStudioSkillDocumentsPersonal(t *testing.T) {
	w := newSkillWorld(t)
	checkList := func(count int) {
		t.Helper()
		for _, suffix := range []string{"", "?identifiers=1"} {
			rec := w.request("GET", studioSkillsPath+suffix, "", nil)
			studioValidateServed(t, "skills", rec.Body.Bytes())
			var out studioSkills
			if json.Unmarshal(rec.Body.Bytes(), &out) != nil || !out.Documents || len(out.Skills) != count || strings.Contains(rec.Body.String(), "Private example") {
				t.Fatalf("inventory %s", rec.Body)
			}
		}
	}
	checkList(0)
	q := exampleCreate()
	q["content"] += strings.Repeat("x", cortexskills.MaxFileBytes-len(q["content"]))
	createBody, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "skillDocumentCreate", createBody)
	token := w.prepare(t, q)
	if _, err := os.Lstat(filepath.Join(w.home, ".agents")); !os.IsNotExist(err) {
		t.Fatal("prepare created folders")
	}
	if r := w.post(t, "confirm", token, q); r.Result.Outcome != "done" {
		t.Fatal(r.Result)
	}
	page := w.request("GET", "studio/skills?skill=review", "", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "data-skill-open") || strings.Contains(page.Body.String(), "Private example instructions.") {
		t.Fatalf("embedded Skills inventory did not offer a private on-demand read (status %d)", page.Code)
	}
	checkList(1)
	if w.post(t, "confirm", token, q).Result.Outcome != "review_again" || w.post(t, "prepare", w.form, q).Preview != nil {
		t.Fatal("reused form or clobber")
	}
	doc := w.read(t, exampleFolder, q["content"])
	if !doc.Editable {
		t.Fatal("personal skill not editable")
	}
	edit := exampleEdit(doc, exampleFolder)
	editBody, err := json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "skillDocumentEdit", editBody)
	if r := w.post(t, "confirm", w.prepare(t, edit), edit); r.Result.Outcome != "done" {
		t.Fatal(r.Result)
	}
	if len(w.h.studio.skills.cache) != 0 {
		t.Fatal("stale cache")
	}
	if next := w.read(t, exampleFolder, edit["content"]); !next.Editable || next.Revision == doc.Revision {
		t.Fatal("revision unchanged")
	}
	if w.post(t, "prepare", w.form, edit).Preview != nil {
		t.Fatal("accepted stale edit")
	}
}

func TestStudioSkillDocumentsReview(t *testing.T) {
	for _, kind := range []string{"content", "revision", "session", "expiry", "replaced", "changed", "link", "parent"} {
		t.Run(kind, func(t *testing.T) {
			w := newSkillWorld(t)
			skillsWrite(t, w.path, exampleDocument)
			q := exampleEdit(w.read(t, exampleFolder, exampleDocument), exampleFolder)
			token := w.prepare(t, q)
			want := exampleDocument
			switch kind {
			case "content":
				q["content"] += "tampered"
			case "revision":
				q["revision"] += "0"
			case "session":
				w.session, _ = w.h.state.newSessionFor(true)
			case "expiry":
				w.h.changes.now = func() time.Time { return dockNow.Add(panelHoldFormTTL) }
			case "changed":
				want += "external"
				skillsWrite(t, w.path, want)
			case "replaced":
				skillsWrite(t, w.path+".new", want)
				if err := os.Rename(w.path+".new", w.path); err != nil {
					t.Fatal(err)
				}
			case "link", "parent":
				p := w.path
				if kind == "parent" {
					p = filepath.Dir(p)
				}
				if err := os.Rename(p, p+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(p+".old", p); err != nil {
					t.Fatal(err)
				}
			}
			if r := w.post(t, "confirm", token, q); r.Result.Outcome != "review_again" {
				t.Fatal(r.Result)
			}
			if b, err := os.ReadFile(w.path); err != nil || string(b) != want {
				t.Fatal("changed target")
			}
		})
	}
}

func TestStudioSkillDocumentsCopies(t *testing.T) {
	w := newSkillWorld(t)
	p := filepath.Join(w.home, ".agents/skills/synced/012345678901234567890/review/SKILL.md")
	skillsWrite(t, p, exampleDocument)
	location := exampleFolder + "/synced/01234567…"
	doc := w.read(t, location, exampleDocument)
	if doc.Editable || doc.Reason == "" || w.post(t, "prepare", w.form, exampleEdit(doc, location)).Preview != nil {
		t.Fatal("editable synced copy")
	}
	q := map[string]string{"name": "review", "location": exampleFolder, "digest": studioSkillDigest([]byte(exampleDocument))}
	if err := os.Link(p, filepath.Join(filepath.Dir(p), "other")); err != nil {
		t.Fatal(err)
	}
	q["location"] = location
	w.post(t, "read", w.form, q)
	if err := os.Remove(filepath.Join(filepath.Dir(p), "other")); err != nil {
		t.Fatal(err)
	}
	q["location"] = exampleFolder
	if err := os.Symlink(filepath.Dir(p), filepath.Dir(w.path)); err != nil {
		t.Fatal(err)
	}
	w.post(t, "read", w.form, q)
	project := filepath.Join(w.home, "project")
	skillsWrite(t, filepath.Join(project, ".agents/skills/review/SKILL.md"), exampleDocument)
	w.h.studio.skills.projects = func() []studioSkillProject { return []studioSkillProject{{Slug: "example", Path: project}} }
	q["location"] = "example/.agents/skills"
	w.post(t, "read", w.form, q)
	w.h.studio.skills.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: project, Folders: []studioSkillRouteFolder{{Path: filepath.Join(project, ".agents/skills"), Layout: "agents", Routes: []studioSkillRoute{{Rank: 1}}}}}
	}
	q["location"] = "Route 1 · skills"
	w.post(t, "read", w.form, q)
}

func TestStudioSkillDocumentsCreateRefusals(t *testing.T) {
	w := newSkillWorld(t)
	q := exampleCreate()
	token := w.prepare(t, q)
	q["folder"] = "~/.codex/skills"
	if w.post(t, "confirm", token, q).Result.Outcome != "review_again" {
		t.Fatal("retargeted")
	}
	q = exampleCreate()
	token = w.prepare(t, q)
	skillsWrite(t, w.path, "existing")
	if w.post(t, "confirm", token, q).Result.Outcome != "review_again" {
		t.Fatal("clobber")
	}
	if b, err := os.ReadFile(w.path); err != nil || string(b) != "existing" {
		t.Fatal("overwritten")
	}
	if err := os.Symlink(filepath.Join(w.home, ".agents"), filepath.Join(w.home, ".claude")); err != nil {
		t.Fatal(err)
	}
	q["folder"] = "~/.claude/skills"
	if w.post(t, "prepare", w.form, q).Preview != nil {
		t.Fatal("symlink root")
	}
	q["folder"] = "~/.codex/skills"
	for _, body := range []string{"no frontmatter", strings.Replace(exampleDocument, "review", "other", 1), "---\nname: review\n---\nBody", exampleDocument + strings.Repeat("x", 65536), "---\nname: review\ndescription: Example\n---\n "} {
		q["content"] = body
		if w.post(t, "prepare", w.form, q).Preview != nil {
			t.Fatal("invalid content")
		}
	}
}

func TestStudioSkillDocumentsBoundary(t *testing.T) {
	w := newSkillWorld(t)
	b, _ := json.Marshal(exampleCreate())
	for _, raw := range []string{string(b) + "{}", strings.Replace(string(b), "review", "\xff", 1), `{"path":"/example",` + string(b[1:]), `{"name":"review",` + string(b[1:]), strings.Replace(string(b), exampleFolder, "~/../skills", 1)} {
		rec := w.request("POST", studioSkillsPath+"/prepare", raw, func(r *http.Request) { r.Header.Set(panelFormHeader, w.form) })
		if rec.Code != 400 {
			t.Fatalf("invalid request %d", rec.Code)
		}
	}
	for _, kind := range []string{"origin", "cookie", "form", "agent", "supervised", "nonperson", "controls", "off"} {
		t.Run(kind, func(t *testing.T) {
			w := newSkillWorld(t)
			switch kind {
			case "agent":
				w.h.changes.caller = "example-thread"
			case "supervised":
				w.h.changes.supervised = true
			case "nonperson":
				w.session, _ = w.h.state.newSession()
				w.form = w.h.changes.prepareValue(w.session)
			case "controls":
				w.h.changes.controlsOnly = true
			case "off":
				w.h.changes = nil
			}
			for _, step := range []string{"read", "prepare", "confirm"} {
				rec := w.request("POST", studioSkillsPath+"/"+step, string(b), func(r *http.Request) {
					r.Header.Set(panelFormHeader, w.form)
					switch kind {
					case "origin":
						r.Header.Set("Origin", "https://example.com")
					case "cookie":
						r.Header.Del("Cookie")
					case "form":
						r.Header.Del(panelFormHeader)
					}
				})
				if rec.Code != 403 || rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s %d", step, rec.Code)
				}
			}
			if kind != "origin" && kind != "cookie" && kind != "form" && strings.Contains(w.request("GET", studioSkillsPath, "", nil).Body.String(), "documents") {
				t.Fatal("advertised documents")
			}
		})
	}
}

func TestStudioSkillDocumentsFreshMatch(t *testing.T) {
	w := newSkillWorld(t)
	skillsWrite(t, w.path, exampleDocument)
	doc := w.read(t, exampleFolder, exampleDocument)
	q := exampleEdit(doc, exampleFolder)
	q["revision"] = doc.Revision[:19]
	if w.post(t, "prepare", w.form, q).Preview != nil {
		t.Fatal("accepted short revision")
	}
	read := map[string]string{"name": "review", "location": exampleFolder, "digest": studioSkillDigest([]byte(exampleDocument))}
	for _, field := range []string{"name", "location", "digest"} {
		value := read[field]
		read[field] = value + "x"
		w.post(t, "read", w.form, read)
		read[field] = value
	}
	w.h.studio.skills.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: filepath.Join(w.home, ".agents")}
	}
	w.post(t, "read", w.form, read)
	if w.post(t, "prepare", w.form, exampleEdit(doc, exampleFolder)).Preview != nil {
		t.Fatal("account overlap")
	}
	w.h.studio.skills.routes = nil
	w.h.studio.skills.projects = func() []studioSkillProject { return []studioSkillProject{{Slug: "example", Path: w.home}} }
	w.post(t, "read", w.form, read)
	w.h.studio.skills.projects = func() []studioSkillProject { return nil }
	skillsWrite(t, w.path, exampleDocument+"\xff")
	read["digest"] = studioSkillDigest([]byte(exampleDocument + "\xff"))
	w.post(t, "read", w.form, read)
}

func TestStudioSkillDocumentsCreateParentChanged(t *testing.T) {
	w := newSkillWorld(t)
	folder := filepath.Dir(filepath.Dir(w.path))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	q := exampleCreate()
	token := w.prepare(t, q)
	if err := os.Rename(folder, folder+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if w.post(t, "confirm", token, q).Result.Outcome != "review_again" {
		t.Fatal("changed parent")
	}
	if _, err := os.Lstat(w.path); !os.IsNotExist(err) {
		t.Fatal("created file")
	}
}

func (w skillWorld) seeAccounts(t *testing.T) {
	t.Helper()
	if rec := w.request("GET", studioSkillsPath, "", nil); rec.Code != http.StatusOK || len(w.h.studio.skills.past) != 2 {
		t.Fatalf("inventory %d remembered %d identities", rec.Code, len(w.h.studio.skills.past))
	}
}

func skillRename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestStudioSkillDocumentsRefuseAMovedAccountFolder(t *testing.T) {
	for layout, place := range map[string]struct {
		skills string
		linked bool
		move   func(t *testing.T, w skillWorld, accts, acct string)
	}{
		"account folder in place": {skills: "accounts/acct-example/skills", move: func(t *testing.T, w skillWorld, accts, acct string) {
			skillRename(t, acct, filepath.Join(w.home, ".agents"))
		}},
		"accounts directory in place": {skills: "accounts/skills", move: func(t *testing.T, w skillWorld, accts, acct string) {
			skillRename(t, accts, filepath.Join(w.home, ".agents"))
		}},
		"linked parent": {skills: "accounts/acct-example/skills", linked: true, move: func(t *testing.T, w skillWorld, accts, acct string) {
			skillRename(t, accts, filepath.Join(w.home, "moved"))
			skillLink(t, filepath.Join(w.home, "moved/acct-example"), filepath.Join(w.home, ".agents"))
		}},
		"linked skills folder": {skills: "accounts/acct-example/skills", linked: true, move: func(t *testing.T, w skillWorld, accts, acct string) {
			skillRename(t, accts, filepath.Join(w.home, "moved"))
			if err := os.Mkdir(filepath.Join(w.home, ".agents"), 0700); err != nil {
				t.Fatal(err)
			}
			skillLink(t, filepath.Join(w.home, "moved/acct-example/skills"), filepath.Join(w.home, ".agents/skills"))
		}},
	} {
		for _, seen := range []bool{true, false} {
			for _, step := range []string{"read", "create", "edit"} {
				name := layout + "/not seen/" + step
				if seen {
					name = layout + "/seen/" + step
				}
				t.Run(name, func(t *testing.T) {
					w := newSkillWorld(t)
					accts := filepath.Join(w.home, "accounts")
					acct := filepath.Join(accts, "acct-example")
					skills := filepath.Join(w.home, place.skills)
					for _, dir := range []string{acct, skills} {
						if err := os.MkdirAll(dir, 0700); err != nil {
							t.Fatal(err)
						}
					}
					if step != "create" {
						skillsWrite(t, filepath.Join(skills, "review/SKILL.md"), exampleDocument)
					}
					w.h.studio.skills.routes = func() studioSkillRouteRead {
						return studioSkillRouteRead{AccountsDir: accts, AccountFolders: []string{acct}}
					}
					if seen {
						w.seeAccounts(t)
					}
					place.move(t, w, accts, acct)
					before, _ := os.ReadFile(w.path)
					q := exampleCreate()
					if step == "read" {
						q = map[string]string{"name": "review", "location": exampleFolder, "digest": studioSkillDigest([]byte(exampleDocument))}
					}
					if step == "edit" {
						target := skillDocumentTarget{path: w.path, doc: skillDocument{Content: exampleDocument}}
						if place.linked {
							canonical, err := filepath.EvalSymlinks(w.path)
							if err != nil {
								t.Fatal(err)
							}
							target.path = canonical
						}
						dir, revision, ok := target.inspect(false, "")
						if !ok {
							t.Fatal("the unguarded target could not be inspected")
						}
						dir.Close()
						q = exampleEdit(skillDocument{Content: exampleDocument, Revision: revision}, exampleFolder)
					}
					if !seen && !place.linked {
						if step == "read" {
							w.read(t, exampleFolder, exampleDocument)
							return
						}
						if r := w.post(t, "confirm", w.prepare(t, q), q); r.Result.Outcome != "done" {
							t.Fatal(r.Result)
						}
						return
					}
					request := "prepare"
					if step == "read" {
						request = "read"
					}
					if r := w.post(t, request, w.form, q); r.Result == nil || r.Result.Outcome != "refused" {
						t.Errorf("%s was not refused: %+v", step, r)
					}
					if after, _ := os.ReadFile(w.path); string(after) != string(before) {
						t.Error("the moved folder was changed")
					}
				})
			}
		}
	}
}

func TestStudioSkillDocumentInspectRefusesALinkedFolderWithoutAGuard(t *testing.T) {
	home := skillsTemp(t)
	real := filepath.Join(home, "moved/acct-example")
	skillsWrite(t, filepath.Join(real, "skills/review/SKILL.md"), exampleDocument)
	skillLink(t, real, filepath.Join(home, ".agents"))
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	skillLink(t, filepath.Join(real, "skills"), filepath.Join(home, ".claude/skills"))
	for folder, want := range map[string]bool{filepath.Join(real, "skills"): true, filepath.Join(home, ".agents/skills"): false, filepath.Join(home, ".claude/skills"): false} {
		for _, create := range []bool{true, false} {
			name := "review"
			if create {
				name = "another"
			}
			target := skillDocumentTarget{path: filepath.Join(folder, name, "SKILL.md"), doc: skillDocument{Content: exampleDocument}}
			dir, _, ok := target.inspect(create, "")
			if ok {
				dir.Close()
			}
			if ok != want {
				t.Errorf("create %v in %s: inspected %v, want %v", create, folder, ok, want)
			}
		}
	}
}

func TestStudioSkillDocumentsPersonalAfterAccountsMoved(t *testing.T) {
	w := newSkillWorld(t)
	accts := filepath.Join(w.home, "accounts")
	acct := filepath.Join(accts, "acct-example")
	if err := os.MkdirAll(acct, 0700); err != nil {
		t.Fatal(err)
	}
	w.h.studio.skills.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: accts, AccountFolders: []string{acct}}
	}
	w.seeAccounts(t)
	skillRename(t, accts, filepath.Join(w.home, "moved"))
	q := exampleCreate()
	if r := w.post(t, "confirm", w.prepare(t, q), q); r.Result.Outcome != "done" {
		t.Fatal(r.Result)
	}
	q = exampleEdit(w.read(t, exampleFolder, exampleDocument), exampleFolder)
	if r := w.post(t, "confirm", w.prepare(t, q), q); r.Result.Outcome != "done" {
		t.Fatal(r.Result)
	}
	w.h.studio.skills.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{Problem: "accounts_directory_unavailable"}
	}
	read := map[string]string{"name": "review", "location": exampleFolder, "digest": studioSkillDigest([]byte(q["content"]))}
	if r := w.post(t, "read", w.form, read); r.Result == nil || r.Result.Outcome != "refused" {
		t.Errorf("read with no accounts directory path: %+v", r)
	}
}
