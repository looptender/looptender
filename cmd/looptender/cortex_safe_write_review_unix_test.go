//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexgaps"
	"github.com/looptender/looptender/internal/cortexjournal"
)

func directAppend(t *testing.T, p, text string) {
	t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(text)
	f.Close()
}

func TestCortexSafeWriteRefusesADirectEditMadeDuringTheWrite(t *testing.T) {
	for _, c := range []struct {
		name    string
		recheck bool
		edit    func(t *testing.T, p string)
	}{
		{"in-place append", true, func(t *testing.T, p string) { directAppend(t, p, "Editor line.\n") }},
		{"editor write and rename", true, func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p+".editor", append(b, "Editor line.\n"...), 0600)
			os.Rename(p+".editor", p)
		}},
		{"same size, other bytes", true, func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p, bytes.Replace(b, []byte("Work"), []byte("Edit"), 1), 0600)
		}},
		{"control: no re-check loses the edit", false, func(t *testing.T, p string) { directAppend(t, p, "Editor line.\n") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := cortexSafeMemory(t)
			p := filepath.Join(dir, "coordinator", "WORK.md")
			cortexSafeRecheck = c.recheck
			cortexSafeAfterRead = func() { c.edit(t, p) }
			t.Cleanup(func() { cortexSafeRecheck, cortexSafeAfterRead = true, nil })
			code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "Tool line.")
			got, _ := os.ReadFile(p)
			kept := bytes.Contains(got, []byte("Editor line.")) || bytes.Contains(got, []byte("# Edit"))
			if !c.recheck {
				if code != 0 || kept {
					t.Fatalf("control did not lose the edit: code %d %q", code, got)
				}
				return
			}
			if code == 0 || !strings.Contains(e, "file_changed") || !kept || bytes.Contains(got, []byte("Tool line.")) {
				t.Fatalf("code %d %s %q", code, e, got)
			}
			if _, err := os.Stat(filepath.Join(dir, ".journal", "writes.jsonl")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a refused write was journaled")
			}
		})
	}
}

func TestCortexSafeWriteRefusesAFileReplacedBetweenOpenAndLock(t *testing.T) {
	dir := cortexSafeMemory(t)
	p := filepath.Join(dir, "coordinator", "WORK.md")
	cortexSafeBeforeLock = func(int) {
		os.WriteFile(p+".x", []byte("# Replaced\n"), 0600)
		os.Rename(p+".x", p)
	}
	cortexSafeRecheck = false
	t.Cleanup(func() { cortexSafeBeforeLock, cortexSafeRecheck = nil, true })
	code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "x")
	if code == 0 || !strings.Contains(e, "file_changed") {
		t.Fatal(code, e)
	}
	if got, _ := os.ReadFile(p); string(got) != "# Replaced\n" {
		t.Fatalf("%q", got)
	}
}

func TestCortexSafeWriteRefusesLinksAndNonRegularTargets(t *testing.T) {
	dir := cortexSafeMemory(t)
	outside := filepath.Join(filepath.Dir(dir), "outside")
	os.MkdirAll(outside, 0700)
	os.WriteFile(filepath.Join(outside, "t.md"), []byte("outside\n"), 0600)
	os.Symlink(outside, filepath.Join(dir, "sub"))
	os.Mkdir(filepath.Join(dir, "folder.md"), 0700)
	syscall.Mkfifo(filepath.Join(dir, "pipe.md"), 0600)
	for _, args := range [][]string{
		{"note", "append", "--memory", dir, "--file", "sub/t.md", "--text", "x"},
		{"decision", "add", "--memory", dir, "--note", "sub/new", "--description", "d", "--text", "x"},
		{"note", "append", "--memory", dir, "--file", "folder.md", "--text", "x"},
		{"note", "append", "--memory", dir, "--file", "pipe.md", "--text", "x"},
	} {
		if code, _, e := cortexSafeRun(t, args...); code == 0 || !strings.Contains(e, "file_write_refused") {
			t.Fatalf("%v: %d %s", args, code, e)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "t.md")); string(got) != "outside\n" {
		t.Fatal("wrote through a linked subfolder")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.md")); err == nil {
		t.Fatal("created a note through a linked subfolder")
	}
}

func caseInsensitive(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "memory.md"))
	return err == nil
}

func TestCortexSafeWriteGuardsTheIndexWhateverTheCase(t *testing.T) {
	dir := cortexSafeMemory(t)
	before, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	for _, args := range [][]string{
		{"note", "append", "--memory", dir, "--file", "memory.md", "--text", "INJECTED"},
		{"note", "append", "--memory", dir, "--file", "Memory.MD", "--text", "INJECTED"},
		{"decision", "add", "--memory", dir, "--note", "memory", "--description", "d", "--text", "INJECTED"},
		{"decision", "add", "--memory", dir, "--note", "coordinator/decisions", "--description", "d", "--text", "INJECTED"},
	} {
		if code, _, e := cortexSafeRun(t, args...); code != exitUsage {
			t.Fatalf("%v: %d %s", args, code, e)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md")); !bytes.Equal(before, after) {
		t.Fatal("the index was written")
	}
	if !caseInsensitive(dir) {
		t.Skip("the on-disk name check needs a case-insensitive file system")
	}
	code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "Coordinator/Work.md", "--text", "x")
	if code == 0 || !strings.Contains(e, "file_name_case") {
		t.Fatal(code, e)
	}
	if code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "Example-Release.md", "--text", "x"); code == 0 || !strings.Contains(e, "file_name_case") {
		t.Fatal(code, e)
	}
}

func TestCortexDecisionKilledBeforeTheNoteLeavesNoEmptyNote(t *testing.T) {
	dir := cortexSafeMemory(t)
	args := []string{"decision", "add", "--memory", dir, "--loop", "example-coordinator", "--note", "example-new", "--description", "fictional new note", "--text", "Decided before a kill."}
	cmd := cortexSafeSub(t, "kill-after-read", "", args...)
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 78 {
		t.Fatalf("helper did not stop after the read: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "example-new.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a killed decision left a note file behind")
	}
	if code, _, e := cortexSafeRun(t, args...); code != 0 {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "example-new.md")); !strings.HasPrefix(string(got), "---\nname: example-new\n") {
		t.Fatalf("%q", got)
	}
}

func TestCortexDecisionRepairsAnEmptyNoteAndCheckFlagsOne(t *testing.T) {
	dir := cortexSafeMemory(t)
	os.WriteFile(filepath.Join(dir, "example-empty.md"), nil, 0600)
	code, out, _ := cortexSafeRun(t, "check", "--memory", dir, "--json")
	var r cortexCheckOutput
	json.Unmarshal([]byte(out), &r)
	if code != exitCortexGaps || r.Counts[cortexgaps.NoteEmpty] != 1 {
		t.Fatalf("an empty note was not flagged: %s", out)
	}
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-empty", "--description", "fictional repaired note", "--text", "Retry."); code != 0 {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "example-empty.md"))
	if !strings.HasPrefix(string(got), "---\nname: example-empty\ndescription: fictional repaired note\n") {
		t.Fatalf("%q", got)
	}
	if code, out, _ := cortexSafeRun(t, "check", "--memory", dir); code != 0 {
		t.Fatal(out)
	}
}

func TestCortexAttributionRules(t *testing.T) {
	str := func(s string) *string { return &s }
	boolean := func(b bool) *bool { return &b }
	for _, c := range []struct {
		name, cfgLoop, loop, lane string
		automation, agent         bool
		want                      cortexjournal.By
		code                      string
	}{
		{"person", "", "", "", false, false, cortexjournal.By{Kind: cortexjournal.ByPerson}, ""},
		{"agent needs a loop", "", "", "", false, true, cortexjournal.By{}, "by_loop_required"},
		{"agent lane needs a loop", "", "", "example-lane", false, true, cortexjournal.By{}, "by_loop_required"},
		{"agent automation needs a loop", "", "", "", true, true, cortexjournal.By{}, "by_loop_required"},
		{"person lane needs a loop too", "", "", "example-lane", false, false, cortexjournal.By{}, "by_loop_required"},
		{"--loop cannot override -c", "example-coordinator", "example-other", "", false, true, cortexjournal.By{}, "loop_mismatch"},
		{"--loop may repeat -c", "example-coordinator", "example-coordinator", "", false, true, cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-coordinator"}, ""},
		{"lane", "example-coordinator", "", "example-lane", false, true, cortexjournal.By{Kind: cortexjournal.ByLane, Lane: "example-lane", Loop: "example-coordinator"}, ""},
		{"automation", "", "example-sweep", "", true, true, cortexjournal.By{Kind: cortexjournal.ByAutomation, Loop: "example-sweep"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, n := range cortexAgentMarker {
				t.Setenv(n, "")
				os.Unsetenv(n)
			}
			if c.agent {
				t.Setenv("BB_THREAD_ID", "thr_example")
			}
			f := cortexSafeFlags{loop: str(c.loop), lane: str(c.lane), automation: boolean(c.automation)}
			got, code := f.by(c.cfgLoop)
			if code != c.code || (code == "" && got != c.want) {
				t.Fatalf("%+v %q", got, code)
			}
		})
	}
}

func TestCortexDecisionRefusesTextThatNamesANote(t *testing.T) {
	dir := cortexSafeMemory(t)
	rec := filepath.Join(dir, "coordinator", "DECISIONS.md")
	before, _ := os.ReadFile(rec)
	for _, text := range []string{"x\nMemory: [fake](nowhere.md)", "see [[example-fake]]", "see [x](example-fake.md)"} {
		if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--one-off", "--text", text); code == 0 || !strings.Contains(e, "text_names_a_note") {
			t.Fatal(text, code, e)
		}
	}
	if after, _ := os.ReadFile(rec); !bytes.Equal(before, after) {
		t.Fatal("record changed")
	}
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--one-off", "--text", "plain words about memory"); code != 0 {
		t.Fatal("control: plain text refused", e)
	}
	if code, _, _ := cortexSafeRun(t, "check", "--memory", dir); code != 0 {
		t.Fatal("a refused or plain decision left a gap")
	}
}

func TestCortexCheckRecordSelection(t *testing.T) {
	dir := cortexSafeMemory(t)
	os.MkdirAll(filepath.Join(dir, "archive"), 0700)
	os.WriteFile(filepath.Join(dir, "archive", "DECISIONS.md"), []byte("# Old\n"), 0600)
	three := []string{"check", "--memory", dir, "--record", "coordinator/DECISIONS.md", "--record", "archive/DECISIONS.md", "--record", "typo.md"}
	if code, _, e := cortexSafeRun(t, three...); code != exitFailed || !strings.Contains(e, "record_unavailable") {
		t.Fatal("a missing third record was ignored", code, e)
	}
	three[len(three)-1] = "coordinator/WORK.md"
	if code, _, e := cortexSafeRun(t, three...); code != 0 {
		t.Fatal("control: three present records refused", e)
	}
	big := bytes.Repeat([]byte("- 2030-01-01 a decision Memory: one-off\n"), (cortexSafeMaxReadBytes/40)+10)
	os.WriteFile(filepath.Join(dir, "coordinator", "DECISIONS.md"), big, 0600)
	if code, _, e := cortexSafeRun(t, "check", "--memory", dir); code != exitFailed || !strings.Contains(e, "record_unreadable") {
		t.Fatal("an unreadable default record was skipped", code, e)
	}
}

func TestCortexJournalRotatesAndKeepsTheLatestWrites(t *testing.T) {
	dir := cortexSafeMemory(t)
	cortexJournalRotateBytes = 3000
	t.Cleanup(func() { cortexJournalRotateBytes = 4 << 20 })
	cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "example-release.md", "--text", "Early.")
	for i := 0; i < 20; i++ {
		if code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", fmt.Sprintf("Entry %d.", i)); code != 0 {
			t.Fatal(i, e)
		}
	}
	jdir := filepath.Join(dir, ".journal")
	archives, _ := filepath.Glob(filepath.Join(jdir, "writes-*.jsonl"))
	if len(archives) == 0 {
		t.Fatal("the journal never rotated")
	}
	if info, _ := os.Stat(filepath.Join(jdir, "writes.jsonl")); info.Size() > 3000 {
		t.Fatalf("journal is %d bytes", info.Size())
	}
	entries := cortexSafeJournal(t, dir)
	if cortexjournal.LastSeq(entries) != 21 || cortexjournal.Latest(entries)["example-release.md"].Seq != 1 {
		t.Fatalf("%+v", entries)
	}
	directAppend(t, filepath.Join(dir, "example-release.md"), "Direct.\n")
	if v := observeCortexWrites(dir, cortexSafeClock()); len(v.Unattributed) != 1 || v.Unattributed[0].File != "example-release.md" {
		t.Fatalf("a file journaled before the rotation lost its drift check: %+v", v)
	}
}

func TestCortexSafeWriteKeepsLineEndingsAndIndentation(t *testing.T) {
	dir := cortexSafeMemory(t)
	idx := filepath.Join(dir, "MEMORY.md")
	os.WriteFile(filepath.Join(dir, "example-route.md"), []byte("x\r\n"), 0600)
	os.WriteFile(idx, []byte("# Index\r\n  - [Example release](example-release.md) — plan\r\n"), 0600)
	b, _ := os.ReadFile(idx)
	if code, _, e := cortexSafeRun(t, "index", "line", "replace", "--memory", dir, "--expect", cortexjournal.Digest(b), "--old", "- [Example release](example-release.md) — plan", "--new", "- [Example release](example-release.md) — plan, revised"); code != 0 {
		t.Fatal(e)
	}
	if code, _, e := cortexSafeRun(t, "index", "line", "add", "--memory", dir, "--line", "- [Route](example-route.md) — route"); code != 0 {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(idx)
	if string(got) != "# Index\r\n  - [Example release](example-release.md) — plan, revised\r\n- [Route](example-route.md) — route\r\n" {
		t.Fatalf("%q", got)
	}
	if code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "example-route.md", "--text", "one\ntwo"); code != 0 {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "example-route.md")); string(got) != "x\r\n\r\none\r\ntwo\r\n" {
		t.Fatalf("%q", got)
	}
}

func TestCortexSafeWriteCreatesANewFileOnlyIfTheNameIsStillFree(t *testing.T) {
	dir := cortexSafeMemory(t)
	p := filepath.Join(dir, "example-new.md")
	cortexSafeAfterRecheck = func() { os.WriteFile(p, []byte("Direct.\n"), 0600) }
	t.Cleanup(func() { cortexSafeAfterRecheck = nil })
	code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-new", "--description", "fictional", "--text", "Tool text.")
	if code == 0 || !strings.Contains(e, "file_changed") {
		t.Fatal(code, e)
	}
	if got, _ := os.ReadFile(p); string(got) != "Direct.\n" {
		t.Fatalf("a file created after the re-check was overwritten: %q", got)
	}
}

func TestCortexSafeWriteRemovesStaleTemporaryFiles(t *testing.T) {
	dir := cortexSafeMemory(t)
	odd := filepath.Join(dir, "coordinator", ".WORK.md.write-notes.tmp")
	os.WriteFile(odd, []byte("keep"), 0600)
	stale := filepath.Join(dir, "coordinator", ".WORK.md.write-0123456789abcdef.tmp")
	other := filepath.Join(dir, "coordinator", ".DECISIONS.md.write-0123456789abcdef.tmp")
	os.WriteFile(stale, []byte("half"), 0600)
	os.WriteFile(other, []byte("half"), 0600)
	if code, _, e := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "x"); code != 0 {
		t.Fatal(e)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale temporary file left")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("removed another file's temporary file without its lock")
	}
	if _, err := os.Stat(odd); err != nil {
		t.Fatal("removed a file that only shares the temporary prefix")
	}
}

func TestCortexDecisionRetryAfterAPartialWriteDoesNotRepeat(t *testing.T) {
	dir := cortexSafeMemory(t)
	args := []string{"decision", "add", "--memory", dir, "--loop", "example-coordinator", "--note", "example-release", "--text", "Ship on the fictional date."}
	cmd := cortexSafeSub(t, "crash", "0", args...)
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 77 {
		t.Fatal(err)
	}
	if code, _, e := cortexSafeRun(t, args...); code != 0 {
		t.Fatal(e)
	}
	note, _ := os.ReadFile(filepath.Join(dir, "example-release.md"))
	rec, _ := os.ReadFile(filepath.Join(dir, "coordinator", "DECISIONS.md"))
	if bytes.Count(note, []byte("Ship on the fictional date.")) != 1 || bytes.Count(rec, []byte("Ship on the fictional date.")) != 1 {
		t.Fatalf("note %q record %q", note, rec)
	}
	if code, _, e := cortexSafeRun(t, args...); code == 0 || !strings.Contains(e, "decision_exists") {
		t.Fatal("a repeated decision was accepted", e)
	}
	var out, errOut bytes.Buffer
	nextDay := func() time.Time { return cortexSafeClock().Add(24 * time.Hour) }
	for _, n := range cortexAgentMarker {
		os.Unsetenv(n)
	}
	if code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, args, nextDay); code != 0 {
		t.Fatal("the same decision on a later day was refused", errOut.String())
	}
	rec, _ = os.ReadFile(filepath.Join(dir, "coordinator", "DECISIONS.md"))
	if bytes.Count(rec, []byte("Ship on the fictional date.")) != 2 {
		t.Fatalf("%q", rec)
	}
}

func TestCortexDecisionCitesAPullRequestWithoutALink(t *testing.T) {
	dir := cortexSafeMemory(t)
	text := "Merge after review, see https://github.com/example/repo/pull/1234 and #1234."
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--one-off", "--text", text); code != 0 {
		t.Fatal(e)
	}
	if rec, _ := os.ReadFile(filepath.Join(dir, "coordinator", "DECISIONS.md")); !bytes.Contains(rec, []byte(text+" Memory: one-off")) {
		t.Fatalf("%q", rec)
	}
	if code, out, _ := cortexSafeRun(t, "check", "--memory", dir); code != 0 {
		t.Fatal(out)
	}
}
