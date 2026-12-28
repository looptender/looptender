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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexgaps"
	"github.com/looptender/looptender/internal/cortexjournal"
)

const (
	envCortexSafeHelper = "LOOPTENDER_TEST_CORTEX_SAFE_HELPER"
	envCortexSafeArgs   = "LOOPTENDER_TEST_CORTEX_SAFE_ARGS"
	envCortexSafeMode   = "LOOPTENDER_TEST_CORTEX_SAFE_MODE"
)

var cortexSafeClock = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC) }

func cortexSafeWriteHelper() {
	mode := os.Getenv(envCortexSafeHelper)
	if mode == "" {
		return
	}
	var args []string
	if json.Unmarshal([]byte(os.Getenv(envCortexSafeArgs)), &args) != nil {
		os.Exit(90)
	}
	for _, n := range cortexAgentMarker {
		os.Unsetenv(n)
	}
	nolock := os.Getenv(envCortexSafeMode) == "nolock"
	if nolock {
		cortexSafeLock, cortexSafeRecheck = false, false
	}
	switch mode {
	case "race":
		writer := args[0]
		n, _ := strconv.Atoi(args[1])
		round := 0
		cortexSafeAfterRead = func() { time.Sleep(3 * time.Millisecond) }
		if nolock {
			writers, _ := strconv.Atoi(args[3])
			meet := cortexSafeMeetingDir(args[2])
			cortexSafeAfterRead = func() {
				if err := os.WriteFile(filepath.Join(meet, fmt.Sprintf("%d-%s", round, writer)), nil, 0600); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(93)
				}
				deadline := time.Now().Add(time.Minute)
				for w := 0; w < writers; w++ {
					for {
						if _, err := os.Stat(filepath.Join(meet, fmt.Sprintf("%d-%d", round, w))); err == nil {
							break
						}
						if time.Now().After(deadline) {
							fmt.Fprintf(os.Stderr, "writer %s: writer %d never read in round %d\n", writer, w, round)
							os.Exit(93)
						}
						time.Sleep(time.Millisecond)
					}
				}
			}
		}
		for i := 0; i < n; i++ {
			round = i
			for attempt := 0; ; attempt++ {
				var errOut bytes.Buffer
				code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &errOut},
					[]string{"note", "append", "--memory", args[2], "--file", "coordinator/WORK.md", "--loop", "example-" + writer, "--text", fmt.Sprintf("entry %s-%d", writer, i)}, time.Now)
				if code == 0 {
					break
				}
				msg := errOut.String()
				if attempt > 2000 || !(strings.Contains(msg, "file_locked") || strings.Contains(msg, "file_changed") || (nolock && strings.Contains(msg, "file_write_refused"))) {
					fmt.Fprint(os.Stderr, msg)
					os.Exit(91)
				}
				time.Sleep(time.Millisecond)
			}
		}
		os.Exit(0)
	case "kill-after-read":
		cortexSafeAfterRead = func() { os.Exit(78) }
		os.Exit(cortexCommandWithClock(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, args, cortexSafeClock))
	case "crash":
		cortexSafeAfterWrite = func(i int) error {
			if strconv.Itoa(i) == os.Getenv(envCortexSafeMode) {
				os.Exit(77)
			}
			return nil
		}
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, args, cortexSafeClock)
		os.Exit(code)
	}
	os.Exit(92)
}

func cortexSafeMeetingDir(memory string) string {
	return filepath.Join(filepath.Dir(memory), "meeting")
}

func cortexSafeSub(t *testing.T, mode, extra string, args ...string) *exec.Cmd {
	t.Helper()
	b, _ := json.Marshal(args)
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), envCortexSafeHelper+"="+mode, envCortexSafeArgs+"="+string(b), envCortexSafeMode+"="+extra)
	return cmd
}

func cortexSafeMemory(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "memory")
	files := map[string]string{
		"MEMORY.md":                "- [Example release](example-release.md) — fictional release plan\n",
		"example-release.md":       "---\nname: example-release\ndescription: fictional release plan\n---\nShip it.\n",
		"coordinator/WORK.md":      "# Work\n",
		"coordinator/DECISIONS.md": "# Decisions\n\n- 2030-01-01 chose a plan Memory: [example-release](../example-release.md)\n",
	}
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func cortexSafeRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	for _, n := range cortexAgentMarker {
		t.Setenv(n, "")
		os.Unsetenv(n)
	}
	var out, errOut bytes.Buffer
	code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, args, cortexSafeClock)
	return code, out.String(), errOut.String()
}

func cortexSafeJournal(t *testing.T, dir string) []cortexjournal.Entry {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".journal", "writes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	entries, bad := cortexjournal.Parse(b)
	if bad != 0 {
		t.Fatalf("%d unreadable journal lines", bad)
	}
	return entries
}

func raceAppends(t *testing.T, mode string) (missing int, dupSeq bool) {
	dir := cortexSafeMemory(t)
	const writers, each = 2, 15
	if mode == "nolock" {
		if err := os.Mkdir(cortexSafeMeetingDir(dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := 0; w < writers; w++ {
		cmd := cortexSafeSub(t, "race", mode, strconv.Itoa(w), strconv.Itoa(each), dir, strconv.Itoa(writers))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("%v: %s", err, out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	work, _ := os.ReadFile(filepath.Join(dir, "coordinator", "WORK.md"))
	for w := 0; w < writers; w++ {
		for i := 0; i < each; i++ {
			if !bytes.Contains(work, []byte(fmt.Sprintf("entry %d-%d\n", w, i))) {
				missing++
			}
		}
	}
	seqs := map[int64]bool{}
	for _, e := range cortexSafeJournal(t, dir) {
		dupSeq = dupSeq || seqs[e.Seq]
		seqs[e.Seq] = true
	}
	if mode == "" && len(seqs) != writers*each {
		t.Fatalf("journal has %d entries", len(seqs))
	}
	return missing, dupSeq
}

func TestCortexNoteAppendTwoProcessesLoseNothing(t *testing.T) {
	if missing, dup := raceAppends(t, ""); missing != 0 || dup {
		t.Fatalf("locked writers lost %d appends (duplicate journal seq %t)", missing, dup)
	}
}

func TestCortexNoteAppendWithoutTheLockLosesAppends(t *testing.T) {
	if missing, _ := raceAppends(t, "nolock"); missing == 0 {
		t.Fatal("control: unlocked writers lost nothing, so the race test cannot see a lost update")
	}
}

func TestCortexNoteAppendStampsJournalsAndKeepsModes(t *testing.T) {
	dir := cortexSafeMemory(t)
	os.Chmod(filepath.Join(dir, "coordinator", "WORK.md"), 0644)
	link := filepath.Join(filepath.Dir(dir), "provider-memory")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	code, _, errText := cortexSafeRun(t, "note", "append", "--memory", link, "--file", "coordinator/WORK.md", "--loop", "example-coordinator", "--text", "Next: release notes.")
	if code != 0 {
		t.Fatal(errText)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "coordinator", "WORK.md"))
	if string(got) != "# Work\n\n2030-01-02 03:04 UTC · person · loop example-coordinator\nNext: release notes.\n" {
		t.Fatalf("%q", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "coordinator", "WORK.md")); info.Mode().Perm() != 0644 {
		t.Fatalf("mode %v", info.Mode())
	}
	if info, _ := os.Stat(filepath.Join(dir, ".journal")); info.Mode().Perm() != 0700 {
		t.Fatalf("journal dir mode %v", info.Mode())
	}
	if info, _ := os.Stat(filepath.Join(dir, ".journal", "writes.jsonl")); info.Mode().Perm() != 0600 {
		t.Fatalf("journal mode %v", info.Mode())
	}
	j := cortexSafeJournal(t, dir)
	if len(j) != 1 || j[0].File != "coordinator/WORK.md" || j[0].Before != cortexjournal.Digest([]byte("# Work\n")) || j[0].After != cortexjournal.Digest(got) || j[0].By.Kind != cortexjournal.ByPerson {
		t.Fatalf("%+v", j)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, ".journal", "writes.jsonl"))
	if bytes.Contains(raw, []byte("release notes")) {
		t.Fatal("journal holds text")
	}
	if code, _, _ := cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "example-release.md", "--text", "Unstamped."); code != 0 {
		t.Fatal("note append failed")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "example-release.md")); !strings.HasSuffix(string(got), "Ship it.\n\nUnstamped.\n") {
		t.Fatalf("%q", got)
	}
}

func TestCortexSafeWriteRefusesWhatItMustNot(t *testing.T) {
	dir := cortexSafeMemory(t)
	outside := filepath.Join(filepath.Dir(dir), "outside.md")
	os.WriteFile(outside, []byte("outside\n"), 0600)
	os.Symlink(outside, filepath.Join(dir, "linked.md"))
	for _, c := range []struct {
		name string
		env  string
		args []string
		want string
	}{
		{"link inside memory", "", []string{"note", "append", "--memory", dir, "--file", "linked.md", "--text", "x"}, "file_write_refused"},
		{"parent escape", "", []string{"note", "append", "--memory", dir, "--file", "../outside.md", "--text", "x"}, "invalid_arguments"},
		{"hidden journal", "", []string{"note", "append", "--memory", dir, "--file", ".journal/writes.jsonl", "--text", "x"}, "invalid_arguments"},
		{"missing file", "", []string{"note", "append", "--memory", dir, "--file", "example-absent.md", "--text", "x"}, "file_missing"},
		{"agent without loop", "BB_THREAD_ID", []string{"note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "x"}, "by_loop_required"},
		{"empty text", "", []string{"note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "  "}, "text_empty"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, _ := os.ReadFile(outside)
			for _, n := range cortexAgentMarker {
				t.Setenv(n, "")
				os.Unsetenv(n)
			}
			if c.env != "" {
				t.Setenv(c.env, "thr_example")
			}
			var out, errOut bytes.Buffer
			code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, c.args, cortexSafeClock)
			if code == 0 || !strings.Contains(errOut.String(), c.want) {
				t.Fatalf("code %d: %s", code, errOut.String())
			}
			if after, _ := os.ReadFile(outside); !bytes.Equal(before, after) {
				t.Fatal("wrote outside the memory")
			}
		})
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	var out bytes.Buffer
	if code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &bytes.Buffer{}}, []string{"note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--loop", "example-coordinator", "--text", "x", "--json"}, cortexSafeClock); code != 0 {
		t.Fatal(out.String())
	}
	if j := cortexSafeJournal(t, dir); j[len(j)-1].By != (cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-coordinator"}) {
		t.Fatalf("an agent session wrote as %+v", j[len(j)-1].By)
	}
}

func TestCortexIndexLineReplaceRefusesAStaleRead(t *testing.T) {
	dir := cortexSafeMemory(t)
	os.WriteFile(filepath.Join(dir, "example-route.md"), []byte("---\nname: example-route\ndescription: fictional route\n---\n"), 0600)
	os.WriteFile(filepath.Join(dir, "example-route-v2.md"), []byte("---\nname: example-route-v2\ndescription: fictional route v2\n---\n"), 0600)
	_, digest, _ := cortexSafeRun(t, "index", "line", "digest", "--memory", dir)
	digest = strings.TrimSpace(digest)
	if code, _, e := cortexSafeRun(t, "index", "line", "add", "--memory", dir, "--line", "- [Example route](example-route.md) — fictional route"); code != 0 {
		t.Fatal(e)
	}
	if code, _, e := cortexSafeRun(t, "index", "line", "add", "--memory", dir, "--line", "- [Again](example-route.md) — duplicate"); code == 0 || !strings.Contains(e, "duplicate_target") {
		t.Fatal("duplicate target accepted", e)
	}
	if code, _, e := cortexSafeRun(t, "index", "line", "add", "--memory", dir, "--line", "- [Gone](example-gone.md) — fictional"); code == 0 || !strings.Contains(e, "target_missing") {
		t.Fatal("missing target accepted", e)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	stale := []string{"index", "line", "replace", "--memory", dir, "--expect", digest, "--old", "- [Example release](example-release.md) — fictional release plan", "--new", "- [Example release](example-release.md) — fictional release plan, revised"}
	if code, _, e := cortexSafeRun(t, stale...); code == 0 || !strings.Contains(e, "index_changed") {
		t.Fatal("stale replace accepted", e)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md")); !bytes.Equal(before, after) || !bytes.Contains(after, []byte("example-route.md")) {
		t.Fatal("stale replace changed the index or lost the other writer's line")
	}
	fresh := cortexjournal.Digest(before)
	stale[6] = fresh
	if code, out, e := cortexSafeRun(t, stale...); code != 0 || !strings.Contains(out, "index digest sha256:") {
		t.Fatal("control: fresh replace refused", e)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	if !bytes.Contains(after, []byte("plan, revised")) || !bytes.Contains(after, []byte("example-route.md")) {
		t.Fatalf("%s", after)
	}
	if code, _, e := cortexSafeRun(t, "index", "line", "replace", "--memory", dir, "--expect", cortexjournal.Digest(after), "--old", "- [Example route](example-route.md) — fictional route", "--new", "- [Example release](example-release.md) — dup"); code == 0 || !strings.Contains(e, "duplicate_target") {
		t.Fatal("replace into a duplicate accepted", e)
	}
	if code, _, e := cortexSafeRun(t, "index", "line", "replace", "--memory", dir, "--expect", cortexjournal.Digest(after), "--old", "- [Example route](example-route.md) — fictional route", "--new", "- [Example route](example-route-v2.md) — fictional route v2"); code != 0 {
		t.Fatal("repoint refused", e)
	}
}

func TestCortexDecisionWritesTheNoteWithTheRow(t *testing.T) {
	dir := cortexSafeMemory(t)
	code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--loop", "example-coordinator", "--note", "example-routing", "--description", "fictional routing choice", "--text", "Route lanes to the fictional provider.")
	if code != 0 {
		t.Fatal(e)
	}
	note, _ := os.ReadFile(filepath.Join(dir, "example-routing.md"))
	if string(note) != "---\nname: example-routing\ndescription: fictional routing choice\nmetadata:\n  type: project\n---\n\n2030-01-02 03:04 UTC · person · loop example-coordinator\nRoute lanes to the fictional provider.\n" {
		t.Fatalf("%q", note)
	}
	if info, _ := os.Stat(filepath.Join(dir, "example-routing.md")); info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	rec, _ := os.ReadFile(filepath.Join(dir, "coordinator", "DECISIONS.md"))
	if !strings.HasSuffix(string(rec), "Memory: [example-release](../example-release.md)\n- 2030-01-02 03:04 UTC · person · loop example-coordinator · Route lanes to the fictional provider. Memory: [example-routing](../example-routing.md)\n") {
		t.Fatalf("%q", rec)
	}
	idx, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	if !strings.HasSuffix(string(idx), "- [example-routing](example-routing.md) — fictional routing choice\n") {
		t.Fatalf("%q", idx)
	}
	ops := []string{}
	for _, j := range cortexSafeJournal(t, dir) {
		ops = append(ops, j.Op+":"+j.File)
	}
	if strings.Join(ops, ",") != "create:example-routing.md,index_line_add:MEMORY.md,decision:coordinator/DECISIONS.md" {
		t.Fatal(ops)
	}
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-release", "--text", "Ship on the fictional date."); code != 0 {
		t.Fatal(e)
	}
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--one-off", "--text", "Rerun the fictional check once."); code != 0 {
		t.Fatal(e)
	}
	rec, _ = os.ReadFile(filepath.Join(dir, "coordinator", "DECISIONS.md"))
	if !strings.HasSuffix(string(rec), "Rerun the fictional check once. Memory: one-off\n") {
		t.Fatalf("%q", rec)
	}
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-unwritten", "--text", "No description."); code == 0 || !strings.Contains(e, "description_required") {
		t.Fatal("new note without description accepted", e)
	}
	if _, err := os.Stat(filepath.Join(dir, "example-unwritten.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused decision left a note file")
	}
	os.WriteFile(filepath.Join(dir, "example-unindexed.md"), []byte("---\nname: example-unindexed\ndescription: fictional\n---\n"), 0600)
	if code, _, e := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-unindexed", "--text", "x"); code == 0 || !strings.Contains(e, "description_required") {
		t.Fatal("unindexed note accepted without an index line", e)
	}
	if code, _, _ := cortexSafeRun(t, "check", "--memory", dir, "--record", "coordinator/DECISIONS.md"); code != exitCortexGaps {
		t.Fatal("check did not see the unindexed note")
	}
	os.Remove(filepath.Join(dir, "example-unindexed.md"))
	if code, out, _ := cortexSafeRun(t, "check", "--memory", dir); code != 0 {
		t.Fatal("decision add left a gap:", out)
	}
	for _, args := range [][]string{
		{"decision", "add", "--memory", dir, "--one-off", "--note", "x", "--text", "x"},
		{"decision", "add", "--memory", dir, "--text", "x"},
		{"decision", "add", "--memory", dir, "--note", "MEMORY", "--description", "d", "--text", "x"},
		{"decision", "add", "--memory", dir, "--note", "coordinator/DECISIONS", "--description", "d", "--text", "x"},
	} {
		if code, _, _ := cortexSafeRun(t, args...); code != exitUsage {
			t.Fatal("accepted", args)
		}
	}
}

func TestCortexDecisionInterruptedNeverLeavesARowWithoutItsNote(t *testing.T) {
	for _, point := range []string{"0", "1"} {
		t.Run("after write "+point, func(t *testing.T) {
			dir := cortexSafeMemory(t)
			rec := filepath.Join(dir, "coordinator", "DECISIONS.md")
			before, _ := os.ReadFile(rec)
			cmd := cortexSafeSub(t, "crash", point, "decision", "add", "--memory", dir, "--loop", "example-coordinator", "--note", "example-crash", "--description", "fictional crash", "--text", "Decided during a crash.")
			err := cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 77 {
				t.Fatalf("helper did not stop at the crash point: %v", err)
			}
			if after, _ := os.ReadFile(rec); !bytes.Equal(before, after) {
				t.Fatal("the decision row was written before its note and index line")
			}
			if _, err := os.Stat(filepath.Join(dir, "example-crash.md")); err != nil {
				t.Fatal("the note was not written first")
			}
			code, out, _ := cortexSafeRun(t, "check", "--memory", dir, "--json")
			var r cortexCheckOutput
			json.Unmarshal([]byte(out), &r)
			if r.Counts[cortexgaps.DecisionNoteMissing] != 0 {
				t.Fatalf("code %d: %s", code, out)
			}
			if point == "0" && r.Counts[cortexgaps.NoteNotIndexed] != 1 {
				t.Fatalf("a crash before the index line should show the note as unindexed: %s", out)
			}
		})
	}
}

func TestCortexCheckFindsEachPlantedGap(t *testing.T) {
	if code, out, _ := cortexSafeRun(t, "check", "--memory", cortexSafeMemory(t)); code != 0 || !strings.Contains(out, "gaps=0") {
		t.Fatalf("clean fixture: %d %s", code, out)
	}
	for _, c := range []struct {
		name  string
		plant func(dir string)
		kind  string
	}{
		{"orphan row (the control for the crash test)", func(dir string) {
			f, _ := os.OpenFile(filepath.Join(dir, "coordinator", "DECISIONS.md"), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("- 2030-01-03 chose a fictional thing Memory: [example-never](../example-never.md)\n")
			f.Close()
		}, cortexgaps.DecisionNoteMissing},
		{"unindexed note", func(dir string) {
			os.WriteFile(filepath.Join(dir, "example-orphan.md"), []byte("---\nname: example-orphan\ndescription: fictional orphan\n---\n"), 0600)
		}, cortexgaps.NoteNotIndexed},
		{"index line to a missing file", func(dir string) {
			f, _ := os.OpenFile(filepath.Join(dir, "MEMORY.md"), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("- [Gone](example-gone.md) — fictional\n")
			f.Close()
		}, cortexgaps.IndexTargetMissing},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := cortexSafeMemory(t)
			c.plant(dir)
			code, out, _ := cortexSafeRun(t, "check", "--memory", dir, "--json")
			var r cortexCheckOutput
			if json.Unmarshal([]byte(out), &r) != nil || code != exitCortexGaps || r.Total() != 1 || r.Gaps[0].Kind != c.kind || r.Gaps[0].Target != "" {
				t.Fatalf("code %d: %s", code, out)
			}
			_, priv, _ := cortexSafeRun(t, "check", "--memory", dir, "--private")
			if !strings.Contains(priv, "example-") {
				t.Fatalf("private output does not name the target: %s", priv)
			}
		})
	}
}

func TestCortexStatusShowsUnattributedEdits(t *testing.T) {
	dir := cortexSafeMemory(t)
	now := cortexSafeClock()
	if v := observeCortexWrites(dir, now); v.Journal != "absent" || len(v.Unattributed) != 0 {
		t.Fatalf("%+v", v)
	}
	cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "Tracked.")
	cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/DECISIONS.md", "--text", "Tracked too.")
	if v := observeCortexWrites(dir, now); v.Journal != "present" || v.Entries != 2 || len(v.Unattributed) != 0 {
		t.Fatalf("control: tracked writes shown as unattributed: %+v", v)
	}
	f, _ := os.OpenFile(filepath.Join(dir, "coordinator", "WORK.md"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("Direct edit.\n")
	f.Close()
	v := observeCortexWrites(dir, now)
	if len(v.Unattributed) != 1 || v.Unattributed[0].File != "coordinator/WORK.md" || v.Unattributed[0].State != cortexjournal.DriftChanged || v.Unattributed[0].LastSeq != 1 {
		t.Fatalf("%+v", v)
	}
	var b bytes.Buffer
	writeCortexWritesText(&b, v)
	if !strings.Contains(b.String(), "unattributed writes (1)") || !strings.Contains(b.String(), "coordinator/WORK.md changed since #1") {
		t.Fatal(b.String())
	}
	cortexSafeRun(t, "note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "Tracked again.")
	if v := observeCortexWrites(dir, now); len(v.Unattributed) != 0 {
		t.Fatalf("a later tracked write should clear the drift: %+v", v)
	}
}
