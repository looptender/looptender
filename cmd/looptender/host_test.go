package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

func TestDoctorAndNoticesSayTheSessionIsGoneNotSignedOut(t *testing.T) {
	gone := hostStatus{Session: hostcheck.Session{Available: false, Keychain: hostcheck.Unavailable, DNS: hostcheck.Unavailable, Console: hostcheck.Unavailable},
		Load: hostcheck.Load{Level: hostcheck.LoadOverloaded, Load1: 120, Cores: 12, PerCore: 10, MemoryFreePercent: 4}}
	var r doctorReport
	doctorHost(&r, gone)
	byID := map[string]doctorCheck{}
	for _, c := range r.Checks {
		byID[c.ID] = c
	}
	s, l := byID["host.session"], byID["host.load"]
	if s.Status != "error" || !strings.Contains(s.Message, "signed nothing out") || strings.Contains(strings.ToLower(s.Fix), "sign in to") || !strings.Contains(s.Fix, "does not help") {
		t.Fatalf("session: %+v", s)
	}
	if l.Status != "warning" || !strings.Contains(l.Message, "overloaded") || !strings.Contains(l.Message, "120.0 on 12 cores") {
		t.Fatalf("load: %+v", l)
	}
	n := hostNotices(&gone, time.Unix(0, 0))
	if len(n) != 3 || n[0].Kind != noticeHost || n[0].Loop != "" || !strings.Contains(n[0].Text, "signed nothing out") || n[1].ID == n[0].ID || n[2].ID == n[1].ID {
		t.Fatalf("notices: %+v", n)
	}
	if n[1].Group != noticeHost+".admission" || !strings.HasPrefix(n[1].Text, "New work is deferred on this computer: this computer is overloaded (load 120.0 on 12 cores") || !strings.HasSuffix(n[1].Text, "Running work is not touched.") {
		t.Fatalf("admission notice: %+v", n[1])
	}
	fine := hostStatus{Session: hostcheck.Session{Available: true, Keychain: hostcheck.OK, DNS: hostcheck.OK, Console: hostcheck.OK}, Load: hostcheck.Load{Level: hostcheck.LoadOK, Load1: 1, Cores: 8}}
	if n := hostNotices(&fine, time.Unix(0, 0)); len(n) != 0 {
		t.Fatalf("no notices when fine: %+v", n)
	}
	var out strings.Builder
	printHost(&out, &fine)
	if out.Len() != 0 {
		t.Fatalf("status says nothing when fine: %q", out.String())
	}
	printHost(&out, &gone)
	if !strings.Contains(out.String(), "host:      "+hostcheck.Message) || !strings.Contains(out.String(), "load:      overloaded") {
		t.Fatalf("status: %q", out.String())
	}
}

// The test-only variable that fixes the readings, set outside a test, is
// said wherever the readings are: doctor warns on both checks, status
// prints it on its host line and in JSON, and the daemon records it.
func TestFixedHostReadingsAreSaid(t *testing.T) {
	saved := hostFixedByEnv
	hostFixedByEnv = func() bool { return true }
	hostCache.Lock()
	hostCache.at = time.Time{}
	hostCache.Unlock()
	t.Cleanup(func() {
		hostFixedByEnv = saved
		hostCache.Lock()
		hostCache.at = time.Time{}
		hostCache.Unlock()
	})
	h := readHost(context.Background())
	if h.Fixed != hostcheck.FixedMessage {
		t.Fatalf("%+v", h)
	}
	var r doctorReport
	doctorHost(&r, h)
	if len(r.Checks) != 2 || r.Checks[0].ID != "host.session" || r.Checks[1].ID != "host.load" || r.Checks[0].Status != "warning" || r.Checks[1].Status != "warning" ||
		!strings.Contains(r.Checks[0].Message, "detection is off for this process") {
		t.Fatalf("%+v", r.Checks)
	}
	var out strings.Builder
	printHost(&out, &h)
	if out.String() != "host:      "+hostcheck.FixedMessage+"\n" {
		t.Fatalf("%q", out.String())
	}
	b, _ := json.Marshal(h)
	if !strings.Contains(string(b), `"fixed":"host readings are fixed by LOOPTENDER_TEST_FIXED_HOST`) {
		t.Fatalf("%s", b)
	}
}

func isolateHostTestEnv(t *testing.T) {
	t.Helper()
	base := t.TempDir()
	for _, key := range []string{
		"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_STATE_HOME",
		"APPDATA", "LOCALAPPDATA",
	} {
		t.Setenv(key, filepath.Join(base, strings.ToLower(key)))
	}
	t.Setenv("LOOPTENDER_REGISTRY_DIR", filepath.Join(base, "registry"))
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")
	for _, check := range []struct {
		name string
		fn   func(...string) (string, error)
	}{
		{"config", userdir.Config},
		{"state", userdir.State},
	} {
		p, err := check.fn()
		if err != nil {
			t.Fatalf("userdir %s: %v", check.name, err)
		}
		rel, rerr := filepath.Rel(base, p)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("userdir %s (%q) escaped isolated base %q", check.name, p, base)
		}
	}
}

func TestPrintHostBBConcurrencyFormatting(t *testing.T) {
	ovr := 6
	glob := 10
	h := hostStatus{
		Session: hostcheck.Session{Available: true, Keychain: hostcheck.OK, DNS: hostcheck.OK, Console: hostcheck.OK},
		Load:    hostcheck.Load{Level: hostcheck.LoadOK, Load1: 1.5, Cores: 8, PerCore: 0.2},
		BBConcurrency: &bb.ConcurrencyLimit{
			HostID:         "host_example123",
			HostStatus:     "connected",
			EffectiveLimit: 6,
			AutomaticLimit: 18,
			Override:       &ovr,
			GlobalLimit:    &glob,
		},
	}
	var out strings.Builder
	printHost(&out, &h)
	text := out.String()
	for _, want := range []string{
		"load:      ok: load 1.5 on 8 cores",
		"BB host concurrency limit 6 (override 6, auto 18), global limit 10, host host_example123",
		"bb concurrency-limit host host_example123 <n>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}

	h.Load.Level = hostcheck.LoadUnknown
	out.Reset()
	printHost(&out, &h)
	if !strings.Contains(out.String(), "load:      unavailable; BB host concurrency limit 6") {
		t.Fatalf("unexpected unknown-load output: %q", out.String())
	}

	for _, bad := range []string{"host_a; rm -rf ~", "$(whoami)", "host space", "host\nline", "\x1b[31mred", "-dash"} {
		badLimit := &bb.ConcurrencyLimit{HostID: bad, HostStatus: bad, EffectiveLimit: 8}
		if hint := bbConcurrencyHint(badLimit); hint != "bb concurrency-limit host <id> <n>" {
			t.Fatalf("bbConcurrencyHint(%q) = %q, want safe fallback", bad, hint)
		}
		out.Reset()
		printHost(&out, &hostStatus{
			Session:       hostcheck.Session{Available: true},
			Load:          hostcheck.Load{Level: hostcheck.LoadOK, Load1: 1, Cores: 8, PerCore: 0.1},
			BBConcurrency: badLimit,
		})
		if strings.Contains(out.String(), bad) || !strings.Contains(out.String(), "bb concurrency-limit host <id> <n>") {
			t.Fatalf("printHost leaked unsafe HostID %q in %q", bad, out.String())
		}
	}
}

func TestExecBBConcurrencyLimitAndStatusFailOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	isolateHostTestEnv(t)

	writeBB := func(t *testing.T, script string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "bb")
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("single host status text and json", func(t *testing.T) {
		root := t.TempDir()
		logFile := filepath.Join(root, "calls.log")
		bbPath := writeBB(t, `echo "$@" >> "`+logFile+`"
if [ "$1" = "concurrency-limit" ] && [ "$2" = "status" ] && [ "$3" = "--json" ]; then
  printf '{"globalLimit":null,"hostOverrides":[],"hosts":[{"id":"host_example123","name":"Example Host","status":"connected","availableParallelism":16,"automaticLimit":16,"effectiveLimit":16,"override":null}]}'
  exit 0
fi
exit 1`)
		cfgPath := filepath.Join(root, "looptender.yaml")
		stateDir := filepath.Join(root, "state")
		cfg := &config.Config{
			Loop: config.Loop{
				Name:     "example-bb",
				StateDir: stateDir,
				Agent:    config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example1", CLI: bbPath}},
			},
		}
		_ = cfgPath
		if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := state.Save(stateDir, state.File{CheckedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}

		var txtOut, jsOut bytes.Buffer
		if code := status(env{context.Background(), &txtOut, &txtOut}, cfg, time.Now(), false, defaultStaleAfter); code != exitOK {
			t.Fatalf("text status exit=%d out=%s", code, txtOut.String())
		}
		if !strings.Contains(txtOut.String(), "BB host concurrency limit 16 (auto 16), host host_example123") || !strings.Contains(txtOut.String(), "bb concurrency-limit host host_example123 <n>") {
			t.Fatalf("missing BB limit in status text:\n%s", txtOut.String())
		}
		if strings.Contains(txtOut.String(), "Example Host") {
			t.Fatalf("human host name leaked into status text:\n%s", txtOut.String())
		}
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, time.Now(), true, defaultStaleAfter); code != exitOK {
			t.Fatalf("json status exit=%d out=%s", code, jsOut.String())
		}
		var parsed statusOut
		if err := json.Unmarshal(jsOut.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal json: %v\n%s", err, jsOut.String())
		}
		if parsed.Host == nil || parsed.Host.BBConcurrency == nil || parsed.Host.BBConcurrency.EffectiveLimit != 16 || parsed.Host.BBConcurrency.HostID != "host_example123" {
			t.Fatalf("bad host.bbConcurrency in json: %+v", parsed.Host)
		}
		calls, _ := os.ReadFile(logFile)
		if strings.Contains(string(calls), "host ") {
			t.Fatalf("must remain read-only; got calls:\n%s", calls)
		}
	})

	t.Run("multi host resolves target hostId from thread show", func(t *testing.T) {
		bbPath := writeBB(t, `if [ "$1" = "concurrency-limit" ]; then
  printf '{"globalLimit":null,"hosts":[{"id":"host_example_a","status":"connected","effectiveLimit":12},{"id":"host_example_b","status":"connected","effectiveLimit":4,"override":4}]}'
  exit 0
fi
if [ "$1" = "thread" ] && [ "$2" = "show" ] && [ "$3" = "thr_example2" ]; then
  printf '{"thread":{"id":"thr_example2"},"environment":{"id":"env_example","hostId":"host_example_b"}}'
  exit 0
fi
exit 1`)
		lim, err := execBBConcurrencyLimit(context.Background(), bbPath, "thr_example2")
		if err != nil || lim == nil || lim.HostID != "host_example_b" || lim.EffectiveLimit != 4 {
			t.Fatalf("got %+v (%v)", lim, err)
		}
	})

	t.Run("absent, error, malformed, and timeout fail open cleanly", func(t *testing.T) {
		root := t.TempDir()
		absentCLI := filepath.Join(root, "no-such-bb")
		errCLI := writeBB(t, `exit 1`)
		badJSONCLI := writeBB(t, `printf '{bad json'`)
		slowCLI := writeBB(t, `sleep 2`)

		if lim, err := execBBConcurrencyLimit(context.Background(), absentCLI, "thr_x"); err == nil || lim != nil {
			t.Fatalf("absent should return err, got %+v %v", lim, err)
		}
		if lim, err := execBBConcurrencyLimit(context.Background(), errCLI, "thr_x"); err == nil || lim != nil {
			t.Fatalf("error exit should fail open, got %+v %v", lim, err)
		}
		if lim, err := execBBConcurrencyLimit(context.Background(), badJSONCLI, "thr_x"); err == nil || lim != nil {
			t.Fatalf("bad json should fail open, got %+v %v", lim, err)
		}
		shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if lim, err := execBBConcurrencyLimit(shortCtx, slowCLI, "thr_x"); !errors.Is(err, context.DeadlineExceeded) || lim != nil {
			t.Fatalf("timeout should return deadline exceeded, got %+v %v", lim, err)
		}

		// status still exits OK and omits bbConcurrency when BB errors or is absent.
		stateDir := filepath.Join(root, "state")
		cfg := &config.Config{
			Loop: config.Loop{
				Name:     "example-bb-failopen",
				StateDir: stateDir,
				Agent:    config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example1", CLI: errCLI}},
			},
		}
		_ = control.Save(stateDir, control.File{Enabled: true})
		_ = state.Save(stateDir, state.File{CheckedAt: time.Now().UTC()})
		var jsOut bytes.Buffer
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, time.Now(), true, defaultStaleAfter); code != exitOK {
			t.Fatalf("status should succeed on BB concurrency error: exit=%d out=%s", code, jsOut.String())
		}
		if strings.Contains(jsOut.String(), `"bbConcurrency"`) {
			t.Fatalf("unavailable bbConcurrency should be omitted in json:\n%s", jsOut.String())
		}
	})
}
