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
	if n[1].Group != noticeHost+".admission" || !strings.HasPrefix(n[1].Text, "New work is deferred: the computer running Looptender is overloaded (load 120.0 on 12 cores") || !strings.HasSuffix(n[1].Text, "Running work is not touched.") {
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

func TestOnlyAnOnlineDoctorLooksUpAName(t *testing.T) {
	fresh := func() {
		hostCache.Lock()
		hostCache.at = time.Time{}
		hostCache.Unlock()
	}
	lookups := 0
	r := hostcheck.Fixed()
	r.Resolve = func(context.Context) error {
		lookups++
		return errors.New("fictional: no such host")
	}
	hostcheck.PinForTests(r)
	t.Cleanup(func() {
		hostcheck.PinForTests(hostcheck.Fixed())
		fresh()
	})
	f := newDoctorFixture(t)
	f.loop["network"] = map[string]any{"check": "off"}
	f.save(t)
	path := f.config
	for _, args := range [][]string{{"status", "-c", path}, {"status", "-c", path, "--json"}, {"validate", "-c", path}, {"doctor", "-c", path, "--offline", "--json"}} {
		fresh()
		var out, errs bytes.Buffer
		run(context.Background(), args, &out, &errs)
		if lookups != 0 || out.Len() == 0 {
			t.Fatalf("%v looked up %d names: %s%s", args, lookups, out.String(), errs.String())
		}
		if args[0] == "status" && len(args) == 4 && !strings.Contains(out.String(), `"dns": "not_checked"`) {
			t.Fatalf("status --json: %s", out.String())
		}
	}
	noCLI := func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		return nil, errors.New("fictional")
	}
	fresh()
	if _, report, _ := f.run(t, noCLI); lookups != 0 || doctorCheckByID(t, report, "host.session").Status != "ok" {
		t.Fatalf("with the connectivity check off, doctor looked up %d names", lookups)
	}
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
	delete(f.loop, "network")
	f.save(t)
	fresh()
	_, report, _ := f.run(t, noCLI)
	if c := doctorCheckByID(t, report, "host.session"); lookups != 1 || c.Status != "warning" || !strings.Contains(c.Message, "Names do not resolve") {
		t.Fatalf("%d lookups, %+v", lookups, c)
	}
	readHost(context.Background())
	if lookups != 1 {
		t.Fatal("the doctor's lookup was repeated by a later reading")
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

func TestStatusReadsCachedBBConcurrencyWithoutSpawningBB(t *testing.T) {
	isolateHostTestEnv(t)

	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := state.Save(stateDir, state.File{CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	trapCLI := filepath.Join(root, "bb-trap")
	if runtime.GOOS != "windows" {
		called := filepath.Join(root, "called")
		if err := os.WriteFile(trapCLI, []byte("#!/bin/sh\necho called > '"+called+"'\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := os.Stat(called); !os.IsNotExist(err) {
				t.Fatal("status unexpectedly executed BB CLI")
			}
		})
	}
	cfg := &config.Config{
		Loop: config.Loop{
			Name:     "example-bb",
			StateDir: stateDir,
			Agent:    config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example1", CLI: trapCLI}},
		},
	}

	t.Run("missing cache omits bbConcurrency without running BB", func(t *testing.T) {
		var jsOut bytes.Buffer
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, now, true, defaultStaleAfter); code != exitOK {
			t.Fatalf("status exit=%d out=%s", code, jsOut.String())
		}
		if strings.Contains(jsOut.String(), `"bbConcurrency"`) {
			t.Fatalf("absent cache should omit bbConcurrency:\n%s", jsOut.String())
		}
	})

	t.Run("fresh cache renders text with age and JSON without running BB", func(t *testing.T) {
		recordedAt := now.Add(-5 * time.Minute)
		if err := state.SaveBBConcurrency(stateDir, &state.BBConcurrency{
			CheckedAt:            recordedAt,
			HostID:               "host_example123",
			HostStatus:           "connected",
			EffectiveLimit:       16,
			AutomaticLimit:       16,
			AvailableParallelism: 16,
		}); err != nil {
			t.Fatal(err)
		}
		var txtOut, jsOut bytes.Buffer
		if code := status(env{context.Background(), &txtOut, &txtOut}, cfg, now, false, defaultStaleAfter); code != exitOK {
			t.Fatalf("text status exit=%d out=%s", code, txtOut.String())
		}
		for _, want := range []string{
			"BB host concurrency limit 16 (auto 16), host host_example123, recorded 2026-12-01T11:55:00Z",
			"bb concurrency-limit host host_example123 <n>",
		} {
			if !strings.Contains(txtOut.String(), want) {
				t.Fatalf("missing %q in status text:\n%s", want, txtOut.String())
			}
		}
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, now, true, defaultStaleAfter); code != exitOK {
			t.Fatalf("json status exit=%d out=%s", code, jsOut.String())
		}
		var parsed statusOut
		if err := json.Unmarshal(jsOut.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal json: %v\n%s", err, jsOut.String())
		}
		if parsed.Host == nil || parsed.Host.BBConcurrency == nil || parsed.Host.BBConcurrency.EffectiveLimit != 16 || parsed.Host.BBConcurrency.HostID != "host_example123" || parsed.Host.BBConcurrency.CheckedAt == nil {
			t.Fatalf("bad host.bbConcurrency in json: %+v", parsed.Host)
		}
	})

	t.Run("corrupt or stale cache fails open cleanly", func(t *testing.T) {
		if err := state.SaveBBConcurrency(stateDir, &state.BBConcurrency{
			CheckedAt:      now.Add(-bbConcurrencyMaxAge - time.Minute),
			HostID:         "host_example123",
			EffectiveLimit: 16,
		}); err != nil {
			t.Fatal(err)
		}
		var jsOut bytes.Buffer
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, now, true, defaultStaleAfter); code != exitOK {
			t.Fatalf("stale cache status failed: exit=%d out=%s", code, jsOut.String())
		}
		if strings.Contains(jsOut.String(), `"bbConcurrency"`) {
			t.Fatalf("stale cache should be omitted in json:\n%s", jsOut.String())
		}

		if err := os.WriteFile(filepath.Join(stateDir, state.BBConcurrencyFileName), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		jsOut.Reset()
		if code := status(env{context.Background(), &jsOut, &jsOut}, cfg, now, true, defaultStaleAfter); code != exitOK {
			t.Fatalf("corrupt cache status failed: exit=%d out=%s", code, jsOut.String())
		}
		if strings.Contains(jsOut.String(), `"bbConcurrency"`) {
			t.Fatalf("corrupt cache should be omitted in json:\n%s", jsOut.String())
		}
	})

	_ = errors.New
}
