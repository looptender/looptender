package cut

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeMachine struct {
	virtual, root, owned bool
	id                   string
	now                  time.Time
	mainRules            string
	rules                string
	references           int
	jobs                 []string
	calls                []string
	fail                 map[string]int
	jobSilent            bool
	flushIgnored         int
	cutter               Cutter
}

func newMachine(t *testing.T) *fakeMachine {
	t.Helper()
	dir := t.TempDir()
	m := &fakeMachine{virtual: true, root: true, owned: true, id: "00000000-0000-4000-8000-00000000000a",
		now: time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC), mainRules: `anchor "com.apple/*" all`, fail: map[string]int{}}
	m.cutter = Cutter{System: m, Paths: Paths{Dir: filepath.Join(dir, "run"), Allow: filepath.Join(dir, "allow"), Log: filepath.Join(dir, "log.jsonl")}}
	return m
}

func (m *fakeMachine) Virtual() (bool, error)     { return m.virtual, nil }
func (m *fakeMachine) MachineID() (string, error) { return m.id, nil }
func (m *fakeMachine) Superuser() bool            { return m.root }
func (m *fakeMachine) CopySelf(to string) error   { return os.WriteFile(to, []byte("example"), 0o700) }
func (m *fakeMachine) Now() time.Time             { return m.now }

func (m *fakeMachine) RootOwned(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	if !m.owned {
		return errors.New("not owned by root")
	}
	return nil
}

func (m *fakeMachine) Sleep(d time.Duration) {
	m.now = m.now.Add(d)
}

func (m *fakeMachine) Run(name string, args ...string) (string, string, error) {
	call := strings.Join(append([]string{filepath.Base(name)}, args...), " ")
	m.calls = append(m.calls, call)
	for prefix, left := range m.fail {
		if strings.HasPrefix(call, prefix) && left != 0 {
			m.fail[prefix]--
			return "", "refused", errors.New("exit status 1")
		}
	}
	switch {
	case call == "pfctl -s rules":
		return m.mainRules, "", nil
	case call == "pfctl -s info":
		if m.references > 0 {
			return "Status: Enabled for 0 days", "", nil
		}
		return "Status: Disabled", "", nil
	case call == "pfctl -E":
		m.references++
		return "", "pf enabled\nToken : 1234567890\n", nil
	case call == "pfctl -X 1234567890":
		m.references--
	case strings.HasPrefix(call, "pfctl -a "+Anchor+" -f "):
		b, err := os.ReadFile(args[3])
		if err != nil {
			return "", "", err
		}
		m.rules = string(b)
	case call == "pfctl -a "+Anchor+" -F rules":
		if m.flushIgnored > 0 {
			m.flushIgnored--
			return "", "", nil
		}
		m.rules = ""
	case call == "pfctl -a "+Anchor+" -s rules":
		return m.rules, "", nil
	case strings.HasPrefix(call, "launchctl bootstrap system "):
		st, err := m.cutter.load()
		if err != nil {
			return "", "", err
		}
		m.jobs = append(m.jobs, st.Label)
		if !m.jobSilent {
			return "", "", os.WriteFile(m.cutter.watching(), []byte(st.Label), 0o600)
		}
	case strings.HasPrefix(call, "launchctl bootout system/"):
		m.jobs = slices.DeleteFunc(m.jobs, func(j string) bool { return "launchctl bootout system/"+j == call })
	}
	return "", "", nil
}

func (m *fakeMachine) restored(t *testing.T) {
	t.Helper()
	if m.rules != "" || m.references != 0 || len(m.jobs) != 0 || m.cutter.active() {
		t.Fatalf("not restored: rules %q, references %d, jobs %v, active %t", m.rules, m.references, m.jobs, m.cutter.active())
	}
}

func (m *fakeMachine) cut(t *testing.T, limit time.Duration) State {
	t.Helper()
	if err := m.cutter.Allow(); err != nil {
		t.Fatal(err)
	}
	st, err := m.cutter.Cut(limit)
	if err != nil {
		t.Fatal(err)
	}
	if m.rules != Rules || m.references != 1 || len(m.jobs) != 1 {
		t.Fatalf("not cut: %+v", m)
	}
	return st
}

func (m *fakeMachine) logged(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(m.cutter.Paths.Log)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCutRefusesEverywhereButAMarkedVirtualMachine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(*fakeMachine)
		limit time.Duration
		want  error
	}{
		{"a person's own computer", func(m *fakeMachine) { m.virtual = false }, time.Minute, ErrNotVirtual},
		{"without sudo", func(m *fakeMachine) { m.root = false }, time.Minute, ErrNotRoot},
		{"unmarked", func(m *fakeMachine) { os.Remove(m.cutter.Paths.Allow) }, time.Minute, ErrNotAllowed},
		{"a mark copied from another machine", func(m *fakeMachine) { m.id = "00000000-0000-4000-8000-00000000000b" }, time.Minute, ErrNotAllowed},
		{"a mark others can write", func(m *fakeMachine) { m.owned = false }, time.Minute, ErrNotAllowed},
		{"no time limit", func(*fakeMachine) {}, 0, nil},
		{"too long", func(*fakeMachine) {}, MaxLimit + time.Minute, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMachine(t)
			if err := m.cutter.Allow(); err != nil {
				t.Fatal(err)
			}
			tc.set(m)
			_, err := m.cutter.Cut(tc.limit)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if len(m.calls) != 0 || m.cutter.active() {
				t.Fatalf("a refused cut ran %v", m.calls)
			}
		})
	}
}

func TestMarkIsRefusedOutsideAVirtualMachine(t *testing.T) {
	m := newMachine(t)
	m.virtual = false
	if err := m.cutter.Allow(); !errors.Is(err, ErrNotVirtual) {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.cutter.Paths.Allow); err == nil {
		t.Fatal("the mark was written")
	}
}

func TestRestoreIsRunningBeforeTheNetworkIsCut(t *testing.T) {
	m := newMachine(t)
	m.cut(t, 25*time.Minute)
	at := func(prefix string) int {
		return slices.IndexFunc(m.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
	}
	if job, rule := at("launchctl bootstrap"), at("pfctl -a "+Anchor+" -f"); job < 0 || rule < job {
		t.Fatalf("order: %v", m.calls)
	}
}

func TestNothingIsCutWhenTheRestoreDoesNotStart(t *testing.T) {
	for name, set := range map[string]func(*fakeMachine){
		"the job is refused":  func(m *fakeMachine) { m.fail["launchctl bootstrap"] = -1 },
		"the job never runs":  func(m *fakeMachine) { m.jobSilent = true },
		"no com.apple anchor": func(m *fakeMachine) { m.mainRules = "" },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.cutter.Allow()
			set(m)
			if _, err := m.cutter.Cut(time.Minute); err == nil {
				t.Fatal("the cut went ahead")
			}
			for _, c := range m.calls {
				if strings.Contains(c, " -f ") || c == "pfctl -E" {
					t.Fatalf("the network was touched: %v", m.calls)
				}
			}
			m.restored(t)
		})
	}
}

func TestFailedCutIsUndone(t *testing.T) {
	for _, step := range []string{"pfctl -E", "pfctl -a " + Anchor + " -f", "pfctl -F states", "pfctl -s info"} {
		t.Run(step, func(t *testing.T) {
			m := newMachine(t)
			m.cutter.Allow()
			m.fail[step] = -1
			if _, err := m.cutter.Cut(time.Minute); err == nil {
				t.Fatal("the failure was not reported")
			}
			m.restored(t)
		})
	}
}

func TestStopRestoresAtOnce(t *testing.T) {
	m := newMachine(t)
	m.cut(t, time.Hour)
	if _, err := m.cutter.Cut(time.Hour); !errors.Is(err, ErrActive) {
		t.Fatalf("a second cut: %v", err)
	}
	os.Remove(m.cutter.Paths.Allow)
	if err := m.cutter.Stop(); err != nil {
		t.Fatal(err)
	}
	m.restored(t)
	if log := m.logged(t); strings.Count(log, "\n") != 2 || !strings.Contains(log, `"by":"stop"`) {
		t.Fatalf("log:\n%s", log)
	}
	if err := m.cutter.Stop(); err != nil {
		t.Fatalf("a second stop: %v", err)
	}
}

func TestTimeLimitRestoresWithoutAnyone(t *testing.T) {
	m := newMachine(t)
	st := m.cut(t, 25*time.Minute)
	if err := m.cutter.Watch(); err != nil {
		t.Fatal(err)
	}
	m.restored(t)
	if late := m.now.Sub(st.Until); late < 0 || late > 2*time.Second {
		t.Fatalf("restored %s after the limit", late)
	}
	if log := m.logged(t); !strings.Contains(log, `"by":"time_limit"`) {
		t.Fatalf("log:\n%s", log)
	}
}

func TestWatchRestoresEarlyWhenItCannotTrustTheLimit(t *testing.T) {
	for name, set := range map[string]func(*testing.T, *fakeMachine){
		"the clock went back": func(_ *testing.T, m *fakeMachine) { m.now = m.now.Add(-time.Hour) },
		"a damaged record": func(t *testing.T, m *fakeMachine) {
			if err := os.WriteFile(m.cutter.state(), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.cut(t, time.Hour)
			set(t, m)
			from := m.now
			if err := m.cutter.Watch(); err != nil {
				t.Fatal(err)
			}
			if m.rules != "" || m.cutter.active() || m.now.Sub(from) > time.Second {
				t.Fatalf("rules %q after %s", m.rules, m.now.Sub(from))
			}
		})
	}
}

func TestWatchKeepsTryingUntilTheRuleIsGone(t *testing.T) {
	m := newMachine(t)
	m.cut(t, time.Minute)
	m.fail["pfctl -a "+Anchor+" -F rules"] = 5
	if err := m.cutter.Watch(); err != nil {
		t.Fatal(err)
	}
	m.restored(t)
}

func TestRestoreIsNotReportedWhileTheRuleIsInForce(t *testing.T) {
	m := newMachine(t)
	m.cut(t, time.Minute)
	m.flushIgnored = 2
	if err := m.cutter.Stop(); err == nil || !m.cutter.active() {
		t.Fatalf("a rule still in force was reported as removed: %v", err)
	}
	if err := m.cutter.Watch(); err != nil {
		t.Fatal(err)
	}
	m.restored(t)
}

func TestRestartedWatchFinishesACutThatDiedHalfway(t *testing.T) {
	m := newMachine(t)
	st := m.cut(t, time.Minute)
	st.Applied = false
	if err := m.cutter.save(st); err != nil {
		t.Fatal(err)
	}
	if err := m.cutter.Watch(); err != nil {
		t.Fatal(err)
	}
	m.restored(t)
}

func TestAllowedAppliesTheChecksOfCut(t *testing.T) {
	m := newMachine(t)
	if err := m.cutter.Allowed(); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("an unmarked machine: %v", err)
	}
	if err := m.cutter.Allow(); err != nil {
		t.Fatal(err)
	}
	if err := m.cutter.Allowed(); err != nil {
		t.Fatalf("a marked machine: %v", err)
	}
	m.id = "00000000-0000-4000-8000-00000000000b"
	if err := m.cutter.Allowed(); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a copy of a marked machine: %v", err)
	}
	m.id = "00000000-0000-4000-8000-00000000000a"
	m.owned = false
	if err := m.cutter.Allowed(); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a mark another user can write: %v", err)
	}
	m.owned, m.root = true, false
	if err := m.cutter.Allowed(); !errors.Is(err, ErrNotRoot) {
		t.Fatalf("without sudo: %v", err)
	}
	m.root, m.virtual = true, false
	if err := m.cutter.Allowed(); !errors.Is(err, ErrNotVirtual) {
		t.Fatalf("an ordinary machine: %v", err)
	}
	if len(m.calls) != 0 {
		t.Errorf("the check changed something: %q", m.calls)
	}
}
