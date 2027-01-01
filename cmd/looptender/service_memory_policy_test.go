//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const earlierUnitEnd = "KillMode=process\nStandardOutput=null\nStandardError=null\n\n[Install]\nWantedBy=default.target\n"

func earlierUnit(t *testing.T, p servicePlan) string {
	t.Helper()
	before, _, found := strings.Cut(string(systemdDefinition(p)), "KillMode=process\n")
	if !found {
		t.Fatal("no KillMode line")
	}
	return before + earlierUnitEnd
}

func installedEarlier(t *testing.T) (*serviceFixture, *fakeSystemd, string) {
	t.Helper()
	f, m := newSystemdFixture(t)
	f.installed(t)
	unit := earlierUnit(t, f.plan(t))
	write(t, m.p.Definition, unit, 0600)
	m.read, m.calls = []byte(unit), nil
	return f, m, unit
}

func statusFindings(t *testing.T, f *serviceFixture) []serviceFinding {
	t.Helper()
	code, out, errs := f.call(t, "status", "--json")
	var r serviceReport
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Health == nil {
		t.Fatalf("status %d %s %s", code, out, errs)
	}
	return r.Health.Findings
}

func memoryPolicyFinding(findings []serviceFinding) *serviceFinding {
	for i := range findings {
		if findings[i].Code == "unit_memory_policy" {
			return &findings[i]
		}
	}
	return nil
}

func TestAnEarlierUnitIsNamedByStatusAndUpdatedInPlace(t *testing.T) {
	f, m, unit := installedEarlier(t)
	plan := f.plan(t)
	found := memoryPolicyFinding(statusFindings(t, f))
	if found == nil || found.Status != "warning" || found.Fix != "looptender service install -c "+shellQuote(plan.Config) {
		t.Fatalf("%+v", found)
	}
	m.calls = nil
	if c, o, e := f.call(t, "install", "--dry-run"); c != 0 || len(m.calls) != 0 || !strings.Contains(o, "OOMPolicy=continue") {
		t.Fatalf("preview %d %s %s %v", c, o, e, m.calls)
	}
	if b, _ := os.ReadFile(m.p.Definition); string(b) != unit {
		t.Fatal("the preview changed the unit")
	}
	if c, o, e := f.call(t, "install"); c != 0 || !strings.Contains(o, "systemd reports OOMPolicy=continue") {
		t.Fatalf("update %d %s %s", c, o, e)
	}
	for _, args := range m.calls {
		if args[0] != "show" && args[0] != "daemon-reload" {
			t.Errorf("the update ran %v", args)
		}
	}
	info, err := os.Stat(m.p.Definition)
	b, _ := os.ReadFile(m.p.Definition)
	if err != nil || info.Mode().Perm() != 0600 || !bytes.Equal(b, systemdDefinition(plan)) || f.plan(t) != plan || !m.active || !m.enabled {
		t.Fatalf("after the update: %v %s", err, b)
	}
	if found := memoryPolicyFinding(statusFindings(t, f)); found != nil {
		t.Fatalf("still named: %+v", found)
	}
	if c, _, _ := f.call(t, "install"); c != 1 {
		t.Fatal("a current unit was installed again")
	}
	if c, o, e := f.call(t, "remove"); c != 0 {
		t.Fatalf("remove %d %s %s", c, o, e)
	}
}

func TestAnEarlierUnitCanBeRemovedWithoutAnUpdate(t *testing.T) {
	f, m, _ := installedEarlier(t)
	if c, o, e := f.call(t, "remove"); c != 0 || m.active || m.loaded {
		t.Fatalf("remove %d %s %s", c, o, e)
	}
}

func TestOnlyTheExactEarlierUnitIsUpdated(t *testing.T) {
	for name, edit := range map[string]func(string) string{
		"another policy": func(s string) string {
			return strings.Replace(s, "KillMode=process\n", "KillMode=process\nOOMPolicy=stop\n", 1)
		},
		"another line":     func(s string) string { return strings.Replace(s, "RestartSec=30s", "RestartSec=31s", 1) },
		"a line added":     func(s string) string { return s + "\n" },
		"the policy twice": func(s string) string { return strings.Replace(s, "KillMode", "OOMPolicy=continue\nKillMode", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			f, m, unit := installedEarlier(t)
			changed := edit(unit)
			write(t, m.p.Definition, changed, 0600)
			for _, op := range []string{"install", "status", "remove"} {
				if c, _, e := f.call(t, op); c != 1 || !strings.Contains(e, "unrecorded or modified") {
					t.Fatalf("%s %d %s", op, c, e)
				}
			}
			if b, _ := os.ReadFile(m.p.Definition); string(b) != changed || len(m.calls) != 0 {
				t.Fatalf("a changed unit was touched: %v", m.calls)
			}
		})
	}
}

func TestAnEarlierUnitWithADropInIsNotUpdated(t *testing.T) {
	f, m, unit := installedEarlier(t)
	m.properties = map[string]string{"DropInPaths": "/fictional/override.conf"}
	if c, _, e := f.call(t, "install"); c != 1 || !strings.Contains(e, "nothing changed") {
		t.Fatalf("%d %s", c, e)
	}
	if b, _ := os.ReadFile(m.p.Definition); string(b) != unit {
		t.Fatal("the unit was changed")
	}
}

func TestAnUpdateSaysWhenSystemdDoesNotKnowTheSetting(t *testing.T) {
	f, m, _ := installedEarlier(t)
	m.ignoresMemoryPolicy = true
	if c, _, e := f.call(t, "install"); c != 1 || !strings.Contains(e, "systemd 243") {
		t.Fatalf("%d %s", c, e)
	}
}

func TestAFailedReloadSaysWhatIsLeft(t *testing.T) {
	f, m, _ := installedEarlier(t)
	m.fail = "daemon-reload"
	if c, _, e := f.call(t, "install"); c != 1 || !strings.Contains(e, "systemctl --user daemon-reload") {
		t.Fatalf("%d %s", c, e)
	}
}

func TestDoctorNamesAnEarlierUnit(t *testing.T) {
	origHost, origUser, origProbe := doctorServiceHostFn, currentLinuxUsername, probeLinuxLinger
	t.Cleanup(func() { doctorServiceHostFn, currentLinuxUsername, probeLinuxLinger = origHost, origUser, origProbe })
	currentLinuxUsername = func() string { return "alice" }
	probeLinuxLinger = func(context.Context, string) string { return "yes" }
	for _, earlier := range []bool{true, false} {
		cfgPath, _, h, plan, _ := makeFakeLinuxServiceEnv(t, "enabled")
		doctorServiceHostFn = func() serviceHost { return h }
		if earlier {
			write(t, plan.Definition, earlierUnit(t, plan), 0600)
		}
		var out, errs bytes.Buffer
		if code := doctor(env{context.Background(), &out, &errs}, []string{"-c", cfgPath, "--json"}, doctorExec); code != exitOK {
			t.Fatalf("doctor %d %s", code, errs.String())
		}
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(r.Checks, func(c doctorCheck) bool { return c.ID == "service.memory_policy" })
		if (i >= 0) != earlier {
			t.Fatalf("earlier %t: %+v", earlier, r.Checks)
		}
		if earlier && (r.Checks[i].Status != "warning" || r.Checks[i].Fix != "Run: "+serviceUpdateCommand(plan)) {
			t.Fatalf("%+v", r.Checks[i])
		}
	}
}

func TestAnEarlierUnitStillStartsUnderARestartBudget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the restart budget reads the host's own service manager files")
	}
	b := newBudgetFixture(t)
	write(t, b.p.Definition, earlierUnit(t, b.p), 0600)
	var out bytes.Buffer
	if code := armedServiceEntry(env{context.Background(), &out, &b.err}, b.f.host, b.p.Config, b.p.StateDir, servicePlanBinding(b.p), b.ops); code != exitOK {
		t.Fatalf("%d %s", code, b.err.String())
	}
}
