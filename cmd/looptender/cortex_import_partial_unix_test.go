//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const importUnreadWords = "some project memory could not be read"

func importMemoryFile(t *testing.T, memDir, rel, body string) string {
	t.Helper()
	p := filepath.Join(memDir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func importMakeUnreadable(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("file modes do not stop root")
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, info.Mode().Perm()) })
}

func importMemoryRecord(id string) string {
	return fmt.Sprintf(importNote(id, "fact", "An earlier note with this id", "agent_claim", "", ""), "note:example")
}

type importUnreadDoc struct {
	Unread []struct {
		Code          string `json:"code"`
		Files         int    `json:"files"`
		AcceptRefused bool   `json:"acceptRefused"`
		Text          string `json:"text"`
	} `json:"unread"`
}

func TestAcceptIsRefusedWhenSomeMemoryCouldNotBeRead(t *testing.T) {
	cases := []struct {
		name  string
		block func(t *testing.T, memDir string)
	}{
		{"a file", func(t *testing.T, memDir string) {
			importMakeUnreadable(t, importMemoryFile(t, memDir, "earlier.md", importMemoryRecord("rule-a")), 0)
		}},
		{"a folder", func(t *testing.T, memDir string) {
			importMakeUnreadable(t, filepath.Dir(importMemoryFile(t, memDir, "rules/earlier.md", importMemoryRecord("rule-a"))), 0)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newImportWorld(t)
			w.write(t, "rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
			w.write(t, "rule-b.md", importNote("rule-b", "fact", "Release notes stay short", "agent_claim", "", ""))
			w.write(t, "rule-c.md", importNote("rule-c", "fact", "Examples use invented names", "agent_claim", "", ""))
			if code, out, _ := w.f.run("cortex", "import", "done"); code != exitOK {
				t.Fatalf("done: %d %s", code, out)
			}
			if code, _, errs := w.f.run("cortex", "import", "review", "--reject", "rule-c.md"); code != exitOK {
				t.Fatalf("reject: %s", errs)
			}
			shown := importDigests(t, w.f)
			c.block(t, w.memDir)

			for _, args := range [][]string{
				{"--accept", "rule-a.md", "--digest", shown.AcceptDigests["rule-a.md"]},
				{"--accept-remaining", "--digest", shown.AcceptRemainingDigest},
			} {
				code, out, errs := w.f.run(append([]string{"cortex", "import", "review"}, args...)...)
				if code != exitFailed || !strings.Contains(errs, "nothing written") || !strings.Contains(errs, importUnreadWords) {
					t.Errorf("%s: %d %q %q", args[0], code, out, errs)
				}
			}
			opened := false
			prev := cortexImportEditor
			cortexImportEditor = func(string) error { opened = true; return nil }
			t.Cleanup(func() { cortexImportEditor = prev })
			if code, _, errs := w.f.run("cortex", "import", "review", "--edit", "rule-a.md"); code != exitFailed || !strings.Contains(errs, importUnreadWords) || opened {
				t.Errorf("edit: %d %q, editor opened %t", code, errs, opened)
			}
			for _, name := range []string{"rule-a.md", "rule-b.md"} {
				if _, err := os.Lstat(filepath.Join(w.memDir, name)); err == nil {
					t.Errorf("%s was written", name)
				}
			}
			if doc := importDigests(t, w.f); len(doc.AcceptDigests) != 0 || doc.AcceptRemainingDigest != "" {
				t.Errorf("accepting was offered: %+v", doc)
			}

			if code, out, _ := w.f.run("cortex", "import", "check"); !strings.Contains(out, "Comparison incomplete (memory_scan_incomplete)") {
				t.Errorf("check: %d %q", code, out)
			}
			if _, out, _ := w.f.run("cortex", "import", "review"); !strings.Contains(out, "Comparison incomplete (memory_scan_incomplete)") || strings.Contains(out, "--accept") {
				t.Errorf("review: %q", out)
			}
			_, out, _ := w.f.run("cortex", "import", "check", "--json")
			var doc importUnreadDoc
			if json.Unmarshal([]byte(out), &doc) != nil || len(doc.Unread) == 0 || doc.Unread[0].Code != "memory_scan_incomplete" || !doc.Unread[0].AcceptRefused || doc.Unread[0].Text == "" {
				t.Errorf("check --json: %s", out)
			}

			if code, out, errs := w.f.run("cortex", "import", "review", "--reject", "rule-b.md"); code != exitOK || !strings.Contains(out, "rejected rule-b.md") {
				t.Errorf("reject: %d %q %q", code, out, errs)
			}
		})
	}
}

func TestLimitsTheReaderAlwaysHadDoNotStopAnAccept(t *testing.T) {
	cases := []struct {
		name, code string
		grow       func(t *testing.T, memDir string)
	}{
		{"a note over the search size", "byte_limit", func(t *testing.T, memDir string) {}},
		{"a file over the record size", "byte_limit", func(t *testing.T, memDir string) {
			importMemoryFile(t, memDir, "huge.md", strings.Repeat("x", cortexrecords.MaxFileBytes+1))
		}},
		{"more files than search reads", "file_limit", func(t *testing.T, memDir string) {
			for i := 0; i <= cortexrecall.MaxFiles; i++ {
				importMemoryFile(t, memDir, fmt.Sprintf("notes/n%04d.md", i), "A plain note.\n")
			}
		}},
		{"more bytes than search reads", "byte_limit", func(t *testing.T, memDir string) {
			for i := 0; i < 34; i++ {
				importMemoryFile(t, memDir, fmt.Sprintf("notes/n%04d.md", i), strings.Repeat("x", cortexrecall.MaxFileBytes))
			}
		}},
		{"many notes with a record that was already refused", "byte_limit", func(t *testing.T, memDir string) {
			for i := 0; i <= cortexrecords.MaxFiles; i++ {
				importMemoryFile(t, memDir, fmt.Sprintf("notes/n%04d.md", i), "A plain note.\n")
			}
			importMemoryFile(t, memDir, "broken.md", "```cortex-record\n{\n```\n")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newImportWorld(t)
			c.grow(t, w.memDir)
			w.write(t, "rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
			if code, out, _ := w.f.run("cortex", "import", "done"); code != exitOK || !strings.Contains(out, "Comparison incomplete ("+c.code+")") {
				t.Errorf("done: %d %q", code, out)
			}
			_, out, _ := w.f.run("cortex", "import", "check", "--json")
			var doc importUnreadDoc
			found := false
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatal(err)
			}
			for _, u := range doc.Unread {
				found = found || u.Code == c.code
				if u.AcceptRefused || u.Files == 0 {
					t.Errorf("%+v", u)
				}
			}
			if !found {
				t.Errorf("check --json: %s", out)
			}
			digest := importDigests(t, w.f).AcceptDigests["rule-a.md"]
			if code, _, errs := w.f.run("cortex", "import", "review", "--accept", "rule-a.md", "--digest", digest); code != exitOK {
				t.Fatalf("accept: %d %s", code, errs)
			}
		})
	}
}

func TestAcceptIsJudgedAgainstEveryRecordFile(t *testing.T) {
	cases := []struct {
		name string
		grow func(t *testing.T, memDir string)
	}{
		{"a record file over the search size", func(t *testing.T, memDir string) {
			importMemoryFile(t, memDir, "earlier.md", importMemoryRecord("rule-a")+strings.Repeat("x", cortexrecall.MaxFileBytes))
		}},
		{"a record file among many notes", func(t *testing.T, memDir string) {
			for i := 0; i <= cortexrecords.MaxFiles; i++ {
				importMemoryFile(t, memDir, fmt.Sprintf("notes/n%04d.md", i), "A plain note.\n")
			}
			importMemoryFile(t, memDir, "earlier.md", importMemoryRecord("rule-a"))
		}},
		{"a record file past the file limit", func(t *testing.T, memDir string) {
			for i := 0; i <= cortexrecall.MaxFiles; i++ {
				importMemoryFile(t, memDir, fmt.Sprintf("notes/n%04d.md", i), "A plain note.\n")
			}
			importMemoryFile(t, memDir, "zz-earlier.md", importMemoryRecord("rule-a"))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newImportWorld(t)
			w.write(t, "rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
			if code, out, _ := w.f.run("cortex", "import", "done"); code != exitOK {
				t.Fatalf("done: %d %s", code, out)
			}
			digest := importDigests(t, w.f).AcceptDigests["rule-a.md"]
			c.grow(t, w.memDir)
			if code, out, _ := w.f.run("cortex", "import", "check"); code != exitFailed || !strings.Contains(out, "record_duplicate_record_id") {
				t.Errorf("check: %d %q", code, out)
			}
			if code, _, errs := w.f.run("cortex", "import", "review", "--accept", "rule-a.md", "--digest", digest); code != exitFailed || !strings.Contains(errs, "nothing written") {
				t.Errorf("accepted a second record with the same id: %d %q", code, errs)
			}
			if _, err := os.Lstat(filepath.Join(w.memDir, "rule-a.md")); err == nil {
				t.Error("rule-a.md was written")
			}
		})
	}
}

func TestStudioSaysWhenAnImportCouldNotReadAllMemory(t *testing.T) {
	f := newStudioImportFixture(t)
	project := f.imports(t).Project
	f.act(t, fmt.Sprintf(`{"action":"request","project":%q,"loop":%q}`, project, f.loop))
	r := studioImportDelivered(t, f.stateDir, "thr_example")
	staging := importRunDir(f.memDir, r.RunID)
	src := contextimport.SourceRef("bb", control.ContextImportDigest("thr_example"), r.RequestedAt)
	for _, name := range []string{"rule-a", "rule-b"} {
		importMemoryFile(t, staging, name+".md", fmt.Sprintf(importNote(name, "fact", "Changelog says what changed, "+name, "agent_claim", "", ""), src))
	}
	if err := writeImportJSON(staging, contextimport.ManifestName, contextimport.Manifest{Version: contextimport.Version, RunID: r.RunID, Proposals: 2}); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		rec := f.w.request(http.MethodGet, studioMemoryPrefix+"imports", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("imports: %d", rec.Code)
		}
		return rec.Body.String()
	}
	if doc := read(); strings.Contains(doc, `"unread"`) {
		t.Fatalf("control: %s", doc)
	}
	body := func(action, name string) string {
		return fmt.Sprintf(`{"action":%q,"project":%q,"run":%q,"name":%q}`, action, project, r.RunID, name)
	}
	importMemoryFile(t, f.memDir, "long.md", strings.Repeat("x", cortexrecall.MaxFileBytes+1))
	_, prep := f.post(t, "prepare", body("accept", "rule-a.md"), f.form)
	if prep.Preview == nil || !strings.Contains(fmt.Sprint(prep.Preview.Lines), "Comparison incomplete (byte_limit)") {
		t.Fatalf("prepare with a long note: %+v", prep)
	}
	importMakeUnreadable(t, importMemoryFile(t, f.memDir, "earlier.md", importMemoryRecord("rule-a")), 0)

	if _, done := f.post(t, "confirm", body("accept", "rule-a.md"), prep.Preview.Form); done.Result == nil || done.Result.Outcome != "refused" || !strings.Contains(done.Result.Text, importUnreadWords) {
		t.Errorf("confirm: %+v", done.Result)
	}
	if _, prep := f.post(t, "prepare", body("accept", "rule-a.md"), f.form); prep.Result == nil || prep.Result.Outcome != "refused" || !strings.Contains(prep.Result.Text, importUnreadWords) {
		t.Errorf("prepare: %+v", prep)
	}
	if _, err := os.Lstat(filepath.Join(f.memDir, "rule-a.md")); err == nil {
		t.Error("rule-a.md was written")
	}
	if doc := read(); !strings.Contains(doc, `"unread":[{"code":"memory_scan_incomplete"`) {
		t.Errorf("imports: %s", doc)
	}
	if done := f.act(t, body("reject", "rule-b.md")); done.Result.Outcome != "done" {
		t.Errorf("reject: %+v", done.Result)
	}
}

func TestInteractiveReviewOffersOnlyRejectWhenMemoryIsUnread(t *testing.T) {
	w := newImportWorld(t)
	w.write(t, "rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
	if code, out, _ := w.f.run("cortex", "import", "done"); code != exitOK {
		t.Fatalf("done: %d %s", code, out)
	}
	importMakeUnreadable(t, importMemoryFile(t, w.memDir, "earlier.md", importMemoryRecord("rule-a")), 0)
	prev := cortexImportTTY
	cortexImportTTY = func() bool { return true }
	t.Cleanup(func() { cortexImportTTY = prev })
	importStdin(t, "r\n")
	code, out, errs := w.f.run("cortex", "import", "review")
	if code != exitOK || strings.Count(out, "Comparison incomplete (memory_scan_incomplete)") != 1 || strings.Contains(out, "[a]ccept") || !strings.Contains(out, "[r]eject, [q]uit") || !strings.Contains(out, "rejected rule-a.md") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

func TestAnUnreadableMemoryFolderRefusesAnAccept(t *testing.T) {
	memDir := t.TempDir()
	importMakeUnreadable(t, memDir, 0o300)
	if err := importMemoryRefusal(memDir, nil); err != contextimport.ErrMemoryUnread {
		t.Errorf("accept: %v", err)
	}
	var check contextimport.CheckResult
	if importExisting(memDir, &check); !check.AcceptRefused() {
		t.Error("a folder that could not be listed was taken as empty")
	}
	if check := contextimport.Check(contextimport.CheckInput{Read: readImportMemory(memDir).read}); !check.AcceptRefused() || !strings.Contains(check.UnreadText(), "memory folder could not be read") {
		t.Errorf("check: %+v", check)
	}
}
