//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestRouterServiceInstallRefusesARelativeOrEmptyPathEntry(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	project := filepath.Join(t.TempDir(), "example-project", "bin")
	for _, platform := range []string{"darwin", "linux"} {
		for _, c := range []struct{ searchPath, says, kept string }{
			{"/usr/bin::/bin", "PATH has an empty entry", "/usr/bin:/bin"},
			{"bin:/usr/bin:/bin", `PATH entry "bin" is not an absolute path`, "/usr/bin:/bin"},
			{"/usr/bin:./tools:/bin:", `PATH entry "./tools" is not an absolute path`, "/usr/bin:/bin"},
			{"/usr/bin:/bin:" + project, "", ""},
		} {
			h, dir, _, calls, _ := makeFakeRouterServiceHost(t, platform)
			h.searchPath = c.searchPath
			for _, extra := range [][]string{{"--dry-run", "--json"}, {"--json"}} {
				code, out, errs := runRouterServiceWithHost(h, append([]string{"install", "--dir", dir, "--port", "43123"}, extra...)...)
				if c.says == "" {
					if code != exitOK {
						t.Errorf("%s %q: %d %s", platform, c.searchPath, code, errs)
					}
					continue
				}
				again := "PATH=" + c.kept + " " + h.executable + " router service install --dir " + dir + " --port 43123"
				if code != exitFailed || out != "" || !strings.Contains(errs, "nothing changed: ") || !strings.Contains(errs, c.says) || !strings.Contains(strings.ReplaceAll(errs, "'", ""), again) {
					t.Errorf("%s %q %v: %d %s%s", platform, c.searchPath, extra, code, out, errs)
				}
			}
			_, err := os.Lstat(filepath.Join(dir, routerServiceRecordName))
			if c.says != "" && (len(*calls) != 0 || !os.IsNotExist(err)) {
				t.Errorf("%s %q: something changed: %v %v", platform, c.searchPath, *calls, err)
			}
			if c.says == "" && err != nil {
				t.Errorf("%s %q: not installed: %v", platform, c.searchPath, err)
			}
		}
	}
}

func TestStudioSetsUpNoRouterServiceWithARelativeOrEmptyPathEntry(t *testing.T) {
	r := newStudioSwitchingRig(t)
	good := r.fake.host.searchPath
	refused := func(when, says string) {
		t.Helper()
		calls := r.fake.count("boot")
		p := r.prepare(true)
		if p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, says) || !strings.Contains(p.Result.Text, "Stop Studio with `looptender studio stop`") || !strings.Contains(p.Result.Text, " studio`. Nothing was changed.") {
			t.Errorf("%s: %+v", when, p)
		}
		if r.fake.count("boot") != calls {
			t.Errorf("%s: a service was changed: %v", when, r.fake.calls)
		}
	}
	r.fake.host.searchPath = "tools:" + good
	refused("before an install", `PATH entry "tools" is not an absolute path`)
	r.nothingLeft(t)
	if sw := routerSwitchingSummary(t.Context(), r.h.routerDir, r.h.accountsDir); sw == nil || !strings.Contains(sw.Text, "Off. To turn it on: the router service would record the PATH") {
		t.Errorf("Studio's summary before an install: %+v", sw)
	}

	r.fake.host.searchPath = good
	p := r.prepare(true)
	if p.Preview == nil {
		t.Fatalf("prepare: %+v", p)
	}
	r.fake.host.searchPath = good + ":"
	if res := r.confirm(p.Preview.Form).Result; res.Outcome != "review_again" {
		t.Errorf("a PATH that changed after the review: %+v", res)
	}
	r.nothingLeft(t)

	r.fake.host.searchPath = good
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	r.fake.host.searchPath = good + ":"
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Errorf("a working service needs no install: %+v", res)
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	r.fake.crash(r.fake.front)
	refused("before a repair", "PATH has an empty entry")
}
