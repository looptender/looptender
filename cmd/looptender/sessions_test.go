//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

func secondLoop(t *testing.T, f *fixture, name string, edit func(string) string) string {
	t.Helper()
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(b), "name: example-loop", "name: "+name, 1)
	body = strings.Replace(body, "state_dir: state", "state_dir: "+filepath.Join(dir, "state"), 1)
	body = strings.Replace(body, "fallbacks: fallbacks.yaml", "fallbacks: "+filepath.Join(f.dir, "fallbacks.yaml"), 1)
	if edit != nil {
		body = edit(body)
	}
	path := filepath.Join(dir, "keepgoing.yaml")
	write(t, path, body, 0o600)
	return path
}

func runWith(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestEnableRefusesASecondLoopOnOneSession(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatalf("first enable: %d %s", code, errs)
	}
	other := secondLoop(t, f, "example-loop-b", nil)
	code, _, errs := runWith("enable", "-c", other)
	if code != exitFailed || !strings.Contains(errs, "loop example-loop (") || !strings.Contains(errs, "BB thread thr_primary") || !strings.Contains(errs, "--allow-second-loop") {
		t.Fatalf("second enable: %d %s", code, errs)
	}
	otherCfg, _ := config.Load(other)
	if ctl, _ := control.Load(otherCfg.Loop.StateDir); ctl.Enabled {
		t.Fatal("the refused loop was enabled")
	}
	code, _, errs = runWith("enable", "-c", other, "--allow-second-loop")
	if code != exitOK || !strings.Contains(errs, "warning: loop example-loop (") || !strings.Contains(errs, "also supervises BB thread thr_primary") {
		t.Fatalf("allowed enable: %d %s", code, errs)
	}
	for _, c := range []struct{ cfg, other string }{{f.cfg, "example-loop-b"}, {other, "example-loop"}} {
		code, out, _ := runWith("status", "-c", c.cfg)
		if code != exitOK || !strings.Contains(out, "shared:    loop "+c.other+" (") {
			t.Fatalf("status of %s: %d %s", c.cfg, code, out)
		}
		code, _, errs := runWith("validate", "-c", c.cfg)
		if code != exitOK || !strings.Contains(errs, "warning: loop "+c.other+" (") {
			t.Fatalf("validate of %s: %d %s", c.cfg, code, errs)
		}
	}
	code, out, _ := runWith("status", "--json", "-c", f.cfg)
	var st struct {
		SharedWith []string `json:"sharedWith"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &st) != nil || len(st.SharedWith) != 3 || !strings.Contains(st.SharedWith[0], "also supervises BB thread thr_primary") ||
		!strings.Contains(strings.Join(st.SharedWith, "\n"), "fallback claude-other-account and this loop's fallback claude-other-account are the same BB thread thr_alt") {
		t.Fatalf("status json: %s", out)
	}
	if !strings.Contains(st.SharedWith[1], ") is enabled and supervising, and ") {
		t.Fatalf("an unheld loop: %q", st.SharedWith)
	}
	if code, _, errs := f.run("pause"); code != exitOK {
		t.Fatalf("pause: %s", errs)
	}
	code, out, _ = runWith("status", "-c", other)
	if code != exitOK || !strings.Contains(out, "also supervises BB thread thr_primary but held (paused): it sends nothing until a person resumes it; once it resumes, the two can both prompt it") ||
		!strings.Contains(out, "is enabled but held (paused): it sends nothing until a person resumes it, and its fallback") || strings.Contains(out, "is enabled and supervising") {
		t.Fatalf("status with the other paused: %s", out)
	}
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatalf("resume: %s", errs)
	}
	if code, _, errs := runWith("pause", "-c", other, "--allow-second-loop"); code != exitUsage || !strings.Contains(errs, "only supported by enable, start and init") {
		t.Fatalf("pause --allow-second-loop: %d %s", code, errs)
	}
}

func TestAnUnregisteredLoopIsFoundThroughTheSessionRecord(t *testing.T) {
	f := newFixture(t)
	if code, _, _ := f.run("enable"); code != exitOK {
		t.Fatal("enable")
	}
	if err := os.RemoveAll(os.Getenv(registryDirEnv)); err != nil {
		t.Fatal(err)
	}
	other := secondLoop(t, f, "example-loop-b", nil)
	if code, _, errs := runWith("enable", "-c", other); code != exitFailed || !strings.Contains(errs, "loop example-loop (") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, _ := f.run("disable"); code != exitOK {
		t.Fatal("disable")
	}
	if code, _, errs := runWith("enable", "-c", other); code != exitOK || strings.Contains(errs, "example-loop (") {
		t.Fatalf("after the first was disabled: %d %s", code, errs)
	}
	third := secondLoop(t, f, "example-loop-c", nil)
	b, _ := os.ReadFile(other)
	write(t, other, strings.Replace(string(b), "thread: thr_primary", "thread: thr_elsewhere", 1), 0o600)
	if code, _, errs := runWith("enable", "-c", third); code != exitOK || strings.Contains(errs, "already supervises") || strings.Contains(errs, "example-loop-b ("+other+") also supervises") {
		t.Fatalf("after the second moved to another thread: %d %s", code, errs)
	}
}

func TestRegisteredLoopsAreFoundAndStartAndInitRefuse(t *testing.T) {
	f := newFixture(t)
	if code, _, _ := f.run("enable"); code != exitOK {
		t.Fatal("enable")
	}
	if err := os.RemoveAll(os.Getenv(session.DirEnv)); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runWith("registry", "add", "-c", f.cfg); code != exitOK {
		t.Fatalf("registry add: %d %s", code, errs)
	}
	other := secondLoop(t, f, "example-loop-b", nil)
	code, _, errs := runWith("start", "-c", other)
	if code != exitFailed || !strings.Contains(errs, "start: loop example-loop (") || !strings.Contains(errs, "This registration blocks a second loop") || !strings.Contains(errs, "--allow-second-loop explicitly permits dual registrations") {
		t.Fatalf("start: %d %s", code, errs)
	}
	otherCfg, _ := config.Load(other)
	if ctl, _ := control.Load(otherCfg.Loop.StateDir); ctl.Enabled {
		t.Fatal("the refused loop was started")
	}
	var out, ierr bytes.Buffer
	sf := newSetupFixture(t)
	project := sf.project
	code = setupLoop(env{context.Background(), &out, &ierr}, []string{"--non-interactive", "--dry-run", "--name", "example-loop-c", "--agent", "bb", "--thread", "thr_primary", "--provider", "claude-code", "--project", project, "--task", "Fictional task", "--directory", filepath.Join(f.dir, "setup-c")}, strings.NewReader(""), sf.lookPath)
	if code != exitFailed || !strings.Contains(ierr.String(), "init: loop example-loop (") {
		t.Fatalf("init: %d %s %s", code, out.String(), ierr.String())
	}
	out.Reset()
	ierr.Reset()
	code = setupLoop(env{context.Background(), &out, &ierr}, []string{"--non-interactive", "--dry-run", "--allow-second-loop", "--name", "example-loop-c", "--agent", "bb", "--thread", "thr_primary", "--provider", "claude-code", "--project", project, "--task", "Fictional task", "--directory", filepath.Join(f.dir, "setup-c")}, strings.NewReader(""), sf.lookPath)
	if code != exitOK || !strings.Contains(ierr.String(), "warning: loop example-loop (") {
		t.Fatalf("init allowed: %d %s %s", code, out.String(), ierr.String())
	}
}

func TestHeadlessLoopsInOneDirectoryAreWarnedNotRefused(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	headless := func(adapter string) func(string) string {
		return func(body string) string {
			body = strings.Replace(body, "  adapter: bb\n", "  adapter: "+adapter+"\n", 1)
			body = strings.Replace(body, "  provider: claude-code\n", "", 1)
			body = strings.Replace(body, "  group: claude-account-a\n", "", 1)
			lines := strings.Split(body, "\n")
			for i, l := range lines {
				if strings.HasPrefix(l, "  bb: {thread: thr_primary") {
					lines[i] = "  " + adapter + ": {workdir: " + work + ", cli: " + filepath.Join(f.dir, "bin", adapter) + "}"
				}
				if strings.HasPrefix(l, "  fallbacks:") {
					lines[i] = ""
				}
			}
			return strings.Join(lines, "\n") + "  progress: {repositories: [" + work + "]}\n"
		}
	}
	claude := secondLoop(t, f, "example-claude", headless("claude"))
	codex := secondLoop(t, f, "example-codex", headless("codex"))
	if code, _, errs := runWith("enable", "-c", claude); code != exitOK {
		t.Fatalf("claude: %d %s", code, errs)
	}
	code, _, errs := runWith("enable", "-c", codex)
	if code != exitOK || !strings.Contains(errs, "warning: loop example-claude (") || !strings.Contains(errs, "its current agent works in the same directory") || !strings.Contains(errs, "it tracks the same repository") {
		t.Fatalf("codex: %d %s", code, errs)
	}
	claudeTwo := secondLoop(t, f, "example-claude-two", headless("claude"))
	if code, _, errs := runWith("enable", "-c", claudeTwo); code != exitFailed || !strings.Contains(errs, "claude session in ") {
		t.Fatalf("second claude: %d %s", code, errs)
	}
}

func TestDoctorNamesTheRegistryAndClaimDirectoriesWhenMoved(t *testing.T) {
	f := newFixture(t)
	var out, errs bytes.Buffer
	doctor(env{context.Background(), &out, &errs}, []string{"--json", "-c", f.cfg}, doctorExec)
	var r struct {
		Checks []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("%v %s", err, out.String())
	}
	found := map[string]string{}
	for _, c := range r.Checks {
		found[c.ID] = c.Message
	}
	if !strings.Contains(found["registry.directory"], os.Getenv(registryDirEnv)) || !strings.Contains(found["session.directory"], os.Getenv(session.DirEnv)) {
		t.Fatalf("%v", found)
	}
	check := func(want, fix string) {
		t.Helper()
		out.Reset()
		doctor(env{context.Background(), &out, &errs}, []string{"--json", "-c", f.cfg}, doctorExec)
		var r struct {
			Checks []doctorCheck `json:"checks"`
		}
		found := false
		if json.Unmarshal(out.Bytes(), &r) == nil {
			for _, c := range r.Checks {
				found = found || (c.ID == "session.directory" && c.Status == "error" && strings.Contains(c.Message, want) && strings.Contains(c.Fix, fix))
			}
		}
		if !found {
			t.Fatalf("doctor did not say %q / %q: %s", want, fix, out.String())
		}
		code, text, _ := f.run("status")
		if code != exitOK || !strings.Contains(text, want) || !strings.Contains(text, fix) {
			t.Fatalf("status did not say %q / %q: %d %s", want, fix, code, text)
		}
	}
	t.Setenv(session.DirEnv, "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	check("HOME and XDG_STATE_HOME are not set", "set HOME, or "+session.DirEnv)
	planted := filepath.Join(f.dir, "planted")
	write(t, planted, "", 0o600)
	t.Setenv(session.DirEnv, planted)
	check(planted+" is not a directory", "remove "+planted)
	t.Setenv(registryDirEnv, "")
	t.Setenv(session.DirEnv, "")
	t.Setenv("HOME", f.dir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(f.dir, "state-home"))
	out.Reset()
	doctor(env{context.Background(), &out, &errs}, []string{"--json", "-c", f.cfg}, doctorExec)
	if strings.Contains(out.String(), "registry.directory") || strings.Contains(out.String(), "session.directory") {
		t.Fatal("named a directory that was not moved")
	}
}

func TestJSONRefusalsNameTheOtherLoopOnly(t *testing.T) {
	f := newFixture(t)
	if code, _, _ := f.run("enable"); code != exitOK {
		t.Fatal("enable")
	}
	want := `{"schemaVersion":1,"outcome":"refused","refusal":{"code":"second_loop_on_session","otherLoop":"example-loop"}}` + "\n"
	sf := newSetupFixture(t)
	project := sf.project
	var out, errs bytes.Buffer
	code := setupLoop(env{context.Background(), &out, &errs}, []string{"--non-interactive", "--json", "--name", "example-loop-c", "--agent", "bb", "--thread", "thr_primary", "--provider", "claude-code", "--project", project, "--task", "Fictional task", "--directory", filepath.Join(f.dir, "setup-c")}, strings.NewReader(""), sf.lookPath)
	if code == exitOK || out.String() != want || !strings.Contains(errs.String(), "init: loop example-loop (") {
		t.Fatalf("init --json: %d %q %s", code, out.String(), errs.String())
	}
	if _, err := os.Lstat(filepath.Join(f.dir, "setup-c")); !os.IsNotExist(err) {
		t.Fatal("a refused init wrote files")
	}
	other := secondLoop(t, f, "example-loop-b", nil)
	out.Reset()
	errs.Reset()
	code = startCommand(env{context.Background(), &out, &errs}, []string{"--background", "--json", "-c", other}, nil)
	if code == exitOK || out.String() != want || !strings.Contains(errs.String(), "start: loop example-loop (") {
		t.Fatalf("start --json: %d %q %s", code, out.String(), errs.String())
	}
	if strings.Contains(out.String(), f.dir) {
		t.Fatal("a path is in the JSON")
	}
	if code := startCommand(env{context.Background(), &out, &errs}, []string{"--json", "-c", other}, nil); code != exitUsage {
		t.Fatalf("start --json in the foreground: %d", code)
	}
	out.Reset()
	if code := startCommand(env{context.Background(), &out, &errs}, []string{"--background", "--json", "-c", filepath.Join(f.dir, "missing.yaml")}, nil); code != exitUsage || strings.TrimSpace(out.String()) != `{"schemaVersion":1,"outcome":"failed","exitCode":2}` {
		t.Fatalf("start --json, no configuration: %d %q", code, out.String())
	}
}

func TestInitJSONAdvertisesStartJSON(t *testing.T) {
	f := newFixture(t)
	for _, dryRun := range []bool{true, false} {
		sf := newSetupFixture(t)
		project := sf.project
		args := []string{"--non-interactive", "--json", "--name", "example-loop-d", "--agent", "bb", "--thread", "thr_example_d", "--provider", "claude-code", "--project", project, "--task", "Fictional task", "--directory", filepath.Join(f.dir, "setup-d", map[bool]string{true: "preview", false: "created"}[dryRun])}
		if dryRun {
			args = append(args, "--dry-run")
		}
		var out, errs bytes.Buffer
		if code := setupLoop(env{context.Background(), &out, &errs}, args, strings.NewReader(""), sf.lookPath); code != exitOK {
			t.Fatalf("init: %d %s", code, errs.String())
		}
		var r map[string]any
		if err := json.Unmarshal(out.Bytes(), &r); err != nil || r["startJson"] != true || r["schemaVersion"] != float64(1) {
			t.Fatalf("dry run %v: %v %s", dryRun, err, out.String())
		}
	}
}

func TestDaemonRetriesASkippedStopAtTheControlPoll(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"active"}}`, 0o600)
	dir, _, err := session.Dir(true)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := session.Take(dir, session.Identity{Kind: "bb", ID: "thr_primary"}, session.Holder{Loop: "example-loop-b", PID: os.Getpid(), Since: time.Now(), Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Release()
	f.run("stop")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	var out, errb safeBuffer
	go func() { done <- run(ctx, []string{"daemon", "-c", f.cfg}, &out, &errb) }()
	waitFor(t, func() bool { return strings.Contains(errb.String(), "being checked by loop example-loop-b") }, "the skipped stop")
	if strings.Contains(f.read("calls"), "thread stop thr_primary") {
		t.Fatal("stopped while another loop's check held the session")
	}
	released := time.Now()
	claim.Release()
	waitFor(t, func() bool { return strings.Contains(f.read("calls"), "thread stop thr_primary") }, "stop")
	if d := time.Since(released); d > 5*time.Second {
		t.Fatalf("the stop took %v after the claim ended", d)
	}
	cancel()
	<-done
}

func TestHeldRegistrationRefusalExplainsReuseWithoutChangingHolds(t *testing.T) {
	for _, archived := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "archived-completed"}[archived], func(t *testing.T) {
			f := newFixture(t)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			dir := archiveFixtureDir(t, f)
			ctl, err := control.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			ctl.Completed = true
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			if archived {
				if code, out, errs := f.run("archive"); code != exitOK {
					t.Fatalf("archive: %s %s", out, errs)
				}
			}
			before, err := os.ReadFile(filepath.Join(dir, control.FileName))
			if err != nil {
				t.Fatal(err)
			}
			other := secondLoop(t, f, "example-loop-b", nil)
			code, out, errs := runWith("start", "--background", "--json", "-c", other)
			var got struct {
				Refusal sessionRefusal `json:"refusal"`
			}
			if code != exitFailed || json.Unmarshal([]byte(out), &got) != nil || got.Refusal.Code != "second_loop_on_session" || got.Refusal.Held != "completed" || got.Refusal.Archived != archived {
				t.Fatalf("refusal: %d %s %s", code, out, errs)
			}
			for _, want := range []string{"registered and enabled, held: completed", "does not prove current activity", "resume clears other holds too", "disable that loop first", "Pause or archive alone does not release"} {
				if !strings.Contains(errs, want) {
					t.Fatalf("missing %q: %s", want, errs)
				}
			}
			if archived && !strings.Contains(errs, "unarchive resumes nothing") {
				t.Fatal(errs)
			}
			if strings.Contains(out, f.dir) {
				t.Fatal("private path crossed structured refusal boundary")
			}
			after, _ := os.ReadFile(filepath.Join(dir, control.FileName))
			if !bytes.Equal(before, after) {
				t.Fatal("refusal changed existing holds or ownership")
			}
			cfg, err := config.Load(other)
			if err != nil {
				t.Fatal(err)
			}
			if ctl, _ := control.Load(cfg.Loop.StateDir); ctl.Enabled {
				t.Fatal("refused loop was enabled")
			}
			ctl.Enabled = false
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			if conflict := secondLoopConflict(cfg, findOtherLoops(cfg)); conflict != nil {
				t.Fatalf("disabled registration still conflicts: %+v", conflict)
			}
		})
	}
}

func TestUnreadableTransferredRegistration(t *testing.T) {
	for _, damage := range []string{"missing", "invalid", "archived", "archive pipe"} {
		t.Run(damage, func(t *testing.T) {
			if damage == "archive pipe" && os.Getenv("TEST_ARCHIVE_PIPE_CHILD") != "1" {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUnreadableTransferredRegistration$/^archive_pipe$")
				cmd.Env = append(os.Environ(), "TEST_ARCHIVE_PIPE_CHILD=1")
				out, err := cmd.CombinedOutput()
				if err != nil || ctx.Err() != nil {
					t.Fatalf("archive pipe: %v %v %s", err, ctx.Err(), out)
				}
				return
			}
			f := newFixture(t)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			other := secondLoop(t, f, "example-loop-b", nil)
			dir := archiveFixtureDir(t, f)
			ctl := control.File{Enabled: true, Completed: true, Note: "private-note"}
			if err := control.BindBBTarget(&ctl, "thr_primary"); err != nil {
				t.Fatal(err)
			}
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			if damage == "archived" {
				if code, _, errs := f.run("archive"); code != exitOK {
					t.Fatal(errs)
				}
			}
			if damage == "archive pipe" {
				if err := syscall.Mkfifo(filepath.Join(dir, control.ArchiveFileName), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.RemoveAll(os.Getenv(session.DirEnv)); err != nil {
				t.Fatal(err)
			}
			if damage == "invalid" {
				write(t, f.cfg, "version: [broken\n", 0600)
			} else if err := os.Rename(f.cfg, f.cfg+".moved"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, control.FileName)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			code, _, errs := runWith("enable", "-c", other)
			if code != exitFailed || !strings.Contains(errs, "configuration cannot be read") || !strings.Contains(errs, "transferred") {
				t.Fatalf("enable: %d %s", code, errs)
			}
			code, out, errs := runWith("start", "--background", "--json", "-c", other)
			var got refusedResult
			if code != exitFailed || json.Unmarshal([]byte(out), &got) != nil || got.Refusal.Code != refusalSecondLoop || got.Refusal.OtherLoop != "example-loop" || got.Refusal.Held != "completed" || got.Refusal.Archived != (damage == "archived" || damage == "archive pipe") {
				t.Fatalf("start: %d %s %s", code, out, errs)
			}
			if strings.Contains(out, f.dir) || strings.Contains(out, "thr_primary") || strings.Contains(out+errs, "private-note") {
				t.Fatal("private detail in refusal")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("original control changed")
			}
			candidate, err := config.Load(other)
			if err != nil {
				t.Fatal(err)
			}
			if c, err := control.Load(candidate.Loop.StateDir); err != nil || c.Enabled {
				t.Fatal("second loop enabled")
			}
			code, _, errs = runWith("enable", "-c", other, "--allow-second-loop")
			if code != exitOK || !strings.Contains(errs, "configuration cannot be read") || strings.Contains(errs, "also supervises") {
				t.Fatalf("explicit sharing: %d %s", code, errs)
			}
		})
	}
}

func TestUnreadableRegistrationRequiresSettledBinding(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	dir := archiveFixtureDir(t, f)
	other, err := config.Load(secondLoop(t, f, "example-loop-b", nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.cfg); err != nil {
		t.Fatal(err)
	}
	bound := control.File{Enabled: true}
	if err := control.BindBBTarget(&bound, "thr_primary"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*control.File)
	}{
		{"owner and session history only", func(c *control.File) { c.BBTarget = "" }},
		{"changed target", func(c *control.File) {
			if err := control.BindBBTarget(c, "thr_other"); err != nil {
				t.Fatal(err)
			}
		}},
		{"disabled", func(c *control.File) { c.Enabled = false }},
		{"superseded", func(c *control.File) { c.SupersededBy = "example-loop-c" }},
		{"pending", func(c *control.File) {
			c.PendingTransfer = &control.PendingBBTransfer{From: "thr_primary", To: "thr_other"}
		}},
		{"invalid ownership", func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_primary"} }},
		{"missing owner", func(c *control.File) { c.Ownership = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctl := bound
			tc.edit(&ctl)
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			if conflict := secondLoopConflict(other, findOtherLoops(other)); conflict != nil {
				t.Fatalf("unexpected conflict: %+v", conflict)
			}
		})
	}
	if err := control.Save(dir, bound); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(os.Getenv(registryDirEnv)); err != nil {
		t.Fatal(err)
	}
	if conflict := secondLoopConflict(other, findOtherLoops(other)); conflict != nil {
		t.Fatalf("session history only: %+v", conflict)
	}
}

func TestInitChecksTransferredThreadWithoutConfiguration(t *testing.T) {
	sf := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(sf.root, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(sf.root, "sessions"))
	path, dir := transferApplyFixture(t)
	if code, _, errs := runWith("registry", "add", "-c", path); code != exitOK {
		t.Fatal(errs)
	}
	if code, out := callTransferApply(t, path, func(string) error { return nil }, "apply", "--from", "thr_source", "--thread", "thr_destination"); code != exitOK {
		t.Fatalf("transfer: %d %s", code, out)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	try := func(thread string, refused bool) {
		t.Helper()
		var out, errs bytes.Buffer
		code := setupLoop(env{context.Background(), &out, &errs}, []string{"--non-interactive", "--dry-run", "--json", "--name", "example-loop-b", "--agent", "bb", "--thread", thread, "--provider", "codex", "--project", sf.project, "--task", "Fictional task", "--directory", sf.destination}, strings.NewReader(""), sf.lookPath)
		if !refused {
			if code != exitOK {
				t.Fatalf("unexpected refusal: %d %s", code, errs.String())
			}
			return
		}
		var got refusedResult
		if code != exitFailed || json.Unmarshal(out.Bytes(), &got) != nil || got.Refusal.Code != refusalSecondLoop || got.Refusal.OtherLoop != "fixture" || strings.Contains(out.String(), thread) || strings.Contains(out.String(), path) {
			t.Fatalf("init: %d %s %s", code, out.String(), errs.String())
		}
	}
	try("thr_source", false)
	try("thr_destination", true)
	if _, err := control.UpdateChecked(dir, func(c *control.File) error { return control.ClaimOwner(c, "thr_next", true) }); err != nil {
		t.Fatal(err)
	}
	try("thr_next", false)
	try("thr_destination", true)
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
	try("thr_destination", false)
	if err := os.Symlink(dir+".moved", dir); err != nil {
		t.Fatal(err)
	}
	try("thr_destination", false)
}

func TestTransferredRegistrationSurvivesStaleAlias(t *testing.T) {
	for _, first := range []string{"alias", "original"} {
		t.Run(first, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			root, err := filepath.EvalSymlinks(f.dir)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "original")
			alias := filepath.Join(root, "alias")
			names := []string{"alias", "original"}
			if first == "original" {
				names[0], names[1] = names[1], names[0]
			}
			for _, name := range names {
				if _, err := registry.Add(os.Getenv(registryDirEnv), name, filepath.Join(root, name+".yaml"), filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			}
			ctl := control.File{Enabled: true}
			if err := control.BindBBTarget(&ctl, "thr_primary"); err != nil {
				t.Fatal(err)
			}
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir, alias); err != nil {
				t.Fatal(err)
			}
			if got := findOtherLoops(cfg); len(got) != 1 || got[0].Loop != "original" || !got[0].Primary {
				t.Fatalf("conflicts: %+v", got)
			}
		})
	}
}

func TestDanglingArchiveDoesNotRequireUnarchive(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	dir := archiveFixtureDir(t, f)
	other := secondLoop(t, f, "example-loop-b", nil)
	ctl := control.File{Enabled: true, Paused: true}
	if err := control.BindBBTarget(&ctl, "thr_primary"); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(dir, ctl); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-archive", filepath.Join(dir, control.ArchiveFileName)); err != nil {
		t.Fatal(err)
	}
	if a, _ := loopArchive(dir, ctl); a != nil {
		t.Fatal("fixture is archived")
	}
	for _, state := range []string{"readable", "missing"} {
		if state == "missing" {
			if err := os.Remove(f.cfg); err != nil {
				t.Fatal(err)
			}
		}
		code, out, errs := runWith("start", "--background", "--json", "-c", other)
		var got refusedResult
		if code != exitFailed || json.Unmarshal([]byte(out), &got) != nil || got.Refusal.Code != refusalSecondLoop || got.Refusal.Held != "paused" || got.Refusal.Archived || strings.Contains(errs, "must unarchive") {
			t.Errorf("%s: %d %s %s", state, code, out, errs)
		}
	}
}

func unreadableOrdinaryLoop(t *testing.T, damage string) (f *fixture, dir, other string) {
	t.Helper()
	f = newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	f.tick()
	other = secondLoop(t, f, "example-loop-b", nil)
	dir = archiveFixtureDir(t, f)
	if damage == "invalid" {
		write(t, f.cfg, "version: [broken\n", 0o600)
	} else if err := os.Rename(f.cfg, f.cfg+".moved"); err != nil {
		t.Fatal(err)
	}
	return f, dir, other
}

func TestUnreadableConfigurationStillBlocksASecondLoop(t *testing.T) {
	for _, damage := range []string{"missing", "invalid"} {
		t.Run(damage, func(t *testing.T) {
			f, dir, other := unreadableOrdinaryLoop(t, damage)
			before, err := os.ReadFile(filepath.Join(dir, control.FileName))
			if err != nil {
				t.Fatal(err)
			}
			code, _, errs := runWith("enable", "-c", other)
			if code != exitFailed || !strings.Contains(errs, "loop example-loop (") || !strings.Contains(errs, "last checked BB thread thr_primary at ") || !strings.Contains(errs, "configuration cannot be read") || strings.Contains(errs, "transfer") {
				t.Fatalf("enable: %d %s", code, errs)
			}
			code, out, errs := runWith("start", "--background", "--json", "-c", other)
			want := `{"schemaVersion":1,"outcome":"refused","refusal":{"code":"second_loop_on_session","otherLoop":"example-loop"}}` + "\n"
			if code != exitFailed || out != want {
				t.Fatalf("start: %d %s %s", code, out, errs)
			}
			candidate, err := config.Load(other)
			if err != nil {
				t.Fatal(err)
			}
			if c, err := control.Load(candidate.Loop.StateDir); err != nil || c.Enabled {
				t.Fatal("second loop enabled")
			}
			sf := newSetupFixture(t)
			var iout, ierr bytes.Buffer
			code = setupLoop(env{context.Background(), &iout, &ierr}, []string{"--non-interactive", "--dry-run", "--json", "--name", "example-loop-c", "--agent", "bb", "--thread", "thr_primary", "--provider", "claude-code", "--project", sf.project, "--task", "Fictional task", "--directory", filepath.Join(f.dir, "setup-c")}, strings.NewReader(""), sf.lookPath)
			if code != exitFailed || iout.String() != want {
				t.Fatalf("init: %d %s %s", code, iout.String(), ierr.String())
			}
			after, err := os.ReadFile(filepath.Join(dir, control.FileName))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("original control changed")
			}
			code, _, errs = runWith("enable", "-c", other, "--allow-second-loop")
			if code != exitOK || !strings.Contains(errs, "warning: loop example-loop (") || !strings.Contains(errs, "configuration cannot be read") {
				t.Fatalf("explicit sharing: %d %s", code, errs)
			}
		})
	}
}

func TestUnreadableConfigurationNeedsCurrentEvidence(t *testing.T) {
	f, dir, path := unreadableOrdinaryLoop(t, "missing")
	other, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions := os.Getenv(session.DirEnv)
	record := func(t *testing.T, thread string, at time.Time) {
		t.Helper()
		if err := session.Note(sessions, session.Identity{Kind: "bb", ID: thread}, session.Supervisor{Loop: "example-loop", Config: f.cfg, StateDir: dir, SeenAt: at}, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	old := now.Add(-2 * unreadableCheckRecent)
	for _, tc := range []struct {
		name    string
		blocked bool
		edit    func(*testing.T, *state.File, *control.File)
	}{
		{"recent check", true, func(*testing.T, *state.File, *control.File) {}},
		{"old check", false, func(_ *testing.T, s *state.File, _ *control.File) { s.CheckedAt = old }},
		{"never checked", false, func(_ *testing.T, s *state.File, _ *control.File) { s.CheckedAt = time.Time{} }},
		{"old check with its supervisor running", true, func(t *testing.T, s *state.File, _ *control.File) {
			s.CheckedAt = old
			l, err := lock.AcquireNamed(dir, lock.Daemon)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Release() })
		}},
		{"paused", true, func(_ *testing.T, _ *state.File, c *control.File) { c.Paused = true }},
		{"disabled", false, func(_ *testing.T, _ *state.File, c *control.File) { c.Enabled = false }},
		{"superseded", false, func(_ *testing.T, _ *state.File, c *control.File) { c.SupersededBy = "example-loop-c" }},
		{"bound elsewhere", false, func(t *testing.T, _ *state.File, c *control.File) {
			if err := control.BindBBTarget(c, "thr_other"); err != nil {
				t.Fatal(err)
			}
		}},
		{"on a fallback", false, func(_ *testing.T, s *state.File, _ *control.File) { s.ActiveTarget = "claude-other-account" }},
		{"handed off since", false, func(_ *testing.T, s *state.File, _ *control.File) { s.LastHandoffAt = now.Add(time.Hour) }},
		{"moved since", false, func(_ *testing.T, s *state.File, _ *control.File) { at := now.Add(time.Hour); s.MovedAt = &at }},
		{"another thread at the same moment", false, func(t *testing.T, _ *state.File, _ *control.File) {
			record(t, "thr_primary", now.Add(time.Minute))
			record(t, "thr_other", now.Add(time.Minute))
		}},
		{"another thread more recently", false, func(t *testing.T, _ *state.File, _ *control.File) { record(t, "thr_other", now.Add(2*time.Minute)) }},
		{"this thread again", true, func(t *testing.T, _ *state.File, _ *control.File) { record(t, "thr_primary", now.Add(3*time.Minute)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := st, ctl
			tc.edit(t, &s, &c)
			if err := state.Save(dir, s); err != nil {
				t.Fatal(err)
			}
			if err := control.Save(dir, c); err != nil {
				t.Fatal(err)
			}
			if got := secondLoopConflict(other, findOtherLoops(other)) != nil; got != tc.blocked {
				t.Fatalf("blocked = %v, want %v", got, tc.blocked)
			}
		})
	}
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(dir, ctl); err != nil {
		t.Fatal(err)
	}
	if secondLoopConflict(other, findOtherLoops(other)) == nil {
		t.Fatal("the restored records no longer block")
	}
	if err := os.RemoveAll(os.Getenv(registryDirEnv)); err != nil {
		t.Fatal(err)
	}
	if conflict := secondLoopConflict(other, findOtherLoops(other)); conflict != nil {
		t.Fatalf("an unregistered loop: %+v", conflict)
	}
}
