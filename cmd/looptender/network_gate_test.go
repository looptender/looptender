//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func networkConfig(t *testing.T, f *fixture, network string) {
	t.Helper()
	networkLaneConfig(t, f, network, false)
}

func networkLaneConfig(t *testing.T, f *fixture, network string, retry bool) {
	t.Helper()
	children := ""
	if retry {
		children = ", children: {retry_errored: true}"
	}
	write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: network-example
  state_dir: state
  prompt: Continue the fictional loop.
  adapter: bb
  bb: {thread: thr_primary, cli: %q%s}
  errors: {max_reprompts: 2, backoff: 1s}
%s`, filepath.Join(f.dir, "bin", "bb"), children, network), 0600)
}

func networkTick(t *testing.T, f *fixture) (int, map[string]any) {
	t.Helper()
	code, out, _ := f.run("tick")
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("tick output: %v\n%s", err, out)
	}
	return code, v
}

func TestNetworkDownGatesRepromptsEndToEnd(t *testing.T) {
	f := newFixture(t)
	networkConfig(t, f, "")
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"error"}}`, 0600)
	f.run("enable")
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 1")
	for i := 0; i < 4; i++ {
		code, r := networkTick(t, f)
		if code != exitOK || r["action"] != "none" || r["reason"] != "network down; waiting for connectivity" || r["network"] != "down" || r["outcome"] != "succeeded" || r["reprompts"] != nil {
			t.Fatalf("check %d: exit %d %v", i, code, r)
		}
	}
	if f.read("thr_primary.told") != "" {
		t.Fatal("a re-prompt was sent into the dead network")
	}
	_, status, _ := f.run("status")
	if !strings.Contains(status, "network:   down at the last connectivity check, failing since ") || !strings.Contains(status, "not reported yet") || !strings.Contains(status, "decision reason: network down;") {
		t.Fatalf("status does not show the outage:\n%s", status)
	}
	code, timeline, _ := timelineCLI(t, filepath.Join(f.dir, "state"))
	if code != 0 || !strings.Contains(timeline, "cause network_down") {
		t.Fatalf("timeline does not name the wait:\n%s", timeline)
	}

	t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
	if code, r := networkTick(t, f); code != exitOK || r["action"] != "reprompt" || r["network"] != "restored" || r["networkDownFor"] == nil || r["reprompts"] != float64(1) {
		t.Fatalf("first check after connectivity returned: exit %d %v", code, r)
	}
	if _, status, _ = f.run("status"); strings.Contains(status, "network:   down") {
		t.Fatalf("outage still shown:\n%s", status)
	}
}

func TestNetworkCheckConfiguration(t *testing.T) {
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 1")
	for _, tc := range []struct {
		name, network, action string
	}{
		{"off", "  network: {check: \"off\"}\n", "reprompt"},
		{"command up", "  network: {command: [\"true\"]}\n", "reprompt"},
		{"command down", "  network: {command: [\"false\"]}\n", "none"},
		{"default uses the environment probe", "", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			networkConfig(t, f, tc.network)
			write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"error"}}`, 0600)
			f.run("enable")
			if code, r := networkTick(t, f); code != exitOK || r["action"] != tc.action {
				t.Fatalf("exit %d %v", code, r)
			}
		})
	}
	for _, bad := range []string{
		"  network: {check: maybe}\n",
		"  network: {url: \"ftp://example.com\"}\n",
		"  network: {url: \"https://example.com\", command: [\"true\"]}\n",
		"  network: {timeout: 31s}\n",
		"  network: {timeout: 500ms}\n",
	} {
		f := newFixture(t)
		networkConfig(t, f, bad)
		if code, _, errs := f.run("validate"); code == exitOK || !strings.Contains(errs, "loop.network") {
			t.Fatalf("%q accepted: %s", bad, errs)
		}
	}
}

func TestDoctorTestsTheConnectivityCheck(t *testing.T) {
	check := func(t *testing.T, f *fixture, args ...string) string {
		t.Helper()
		_, out, _ := f.run(append([]string{"doctor", "--json"}, args...)...)
		i := strings.Index(out, `"network.check"`)
		if i < 0 {
			t.Fatalf("doctor has no network.check:\n%s", out)
		}
		return out[i:min(len(out), i+900)]
	}
	marker := filepath.Join(t.TempDir(), "probed")
	probe := "touch " + marker + "; exit "
	for _, tc := range []struct {
		name, network, env, want string
		args                     []string
		probed                   bool
	}{
		{"reachable", "", probe + "0", `"status": "ok"`, nil, true},
		{"unreachable", "", probe + "1", "could not reach the default target", nil, true},
		{"configured command", "  network: {command: [\"false\"]}\n", probe + "0", "could not reach the configured command", nil, false},
		{"off", "  network: {check: \"off\"}\n", probe + "1", "The connectivity check is off", nil, false},
		{"no room", "  tick_timeout: 2m40s\n", probe + "1", "leaves no room for the connectivity check", nil, false},
		{"offline flag", "", probe + "1", "not tested because --offline was given", []string{"--offline"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			os.Remove(marker)
			t.Setenv("LOOPTENDER_NET_PROBE", tc.env)
			f := newFixture(t)
			networkConfig(t, f, tc.network)
			if got := check(t, f, tc.args...); !strings.Contains(got, tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, got)
			}
			if _, err := os.Stat(marker); (err == nil) != tc.probed {
				t.Fatalf("default probe ran=%t, want %t", err == nil, tc.probed)
			}
		})
	}
}

func TestDoctorNamesARedirect(t *testing.T) {
	for want, status := range map[string]int{"got a redirect from the configured URL": http.StatusFound, "got 511 Network Authentication Required from the configured URL": http.StatusNetworkAuthenticationRequired} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://portal.example.com/sign-in")
			w.WriteHeader(status)
		}))
		t.Cleanup(srv.Close)
		f := newFixture(t)
		networkConfig(t, f, "  network: {url: \""+srv.URL+"\"}\n")
		_, out, _ := f.run("doctor", "--json")
		if !strings.Contains(out, want) || !strings.Contains(out, "redirects are never followed") {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
}

func TestDryRunAndSmallTickTimeoutMakeNoConnectivityRequest(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "probed")
	t.Setenv("LOOPTENDER_NET_PROBE", "touch "+marker+"; exit 1")
	f := newFixture(t)
	networkConfig(t, f, "")
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"error"}}`, 0600)
	f.run("enable")
	code, out, _ := f.run("tick", "--dry-run")
	if _, err := os.Stat(marker); err == nil || code != exitOK || !strings.Contains(out, `"action":"reprompt"`) {
		t.Fatalf("dry run made the request or changed its preview: exit %d %s", code, out)
	}

	networkConfig(t, f, "  tick_timeout: 2m40s\n")
	code, _, errs := f.run("validate")
	if code != exitOK || !strings.Contains(errs, "leaves no room for the connectivity check") {
		t.Fatalf("validate: exit %d %s", code, errs)
	}
	if code, r := networkTick(t, f); code != exitOK || r["action"] != "reprompt" || r["network"] != nil {
		t.Fatalf("exit %d %v", code, r)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the check was made although it has no room")
	}
	if _, status, _ := f.run("status"); !strings.Contains(status, "network:   warning: loop.tick_timeout (2m40s) leaves no room") {
		t.Fatalf("status:\n%s", status)
	}
}

func TestNetworkLaneRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, control string
		retry         bool
	}{
		{"enabled", "", true},
		{"default", "", false},
		{"paused", "pause", true},
		{"stop requested", "stop", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			networkLaneConfig(t, f, "  daemon: {interval: 5m}", tc.retry)
			journeyCommand(t, f, "enable")
			dir := filepath.Join(f.dir, "state")
			put := func(name, body string) { write(t, filepath.Join(f.bbDir, name), body, 0600) }
			put("thr_primary.children", `[{"id":"thr_child_a"}]`)
			show := func(parent, child string) {
				put("thr_primary.show", fmt.Sprintf(`{"thread":{"status":%q}}`, parent))
				put("thr_child_a.show", fmt.Sprintf(`{"thread":{"id":"thr_child_a","parentThreadId":"thr_primary","queuedMessageCount":0,"status":%q}}`, child))
			}
			at := func(minute int) time.Time { return time.Date(2030, 3, 4, 9, minute, 0, 0, time.UTC) }
			tick := func(minute int, action string) map[string]any {
				t.Helper()
				r := f.tickAt(at(minute).Format(time.RFC3339))
				if r["action"] != action || r["outcome"] != "succeeded" {
					t.Fatalf("+%dm: action %v, outcome %v, reason %v", minute, r["action"], r["outcome"], r["reason"])
				}
				return r
			}
			sends := func(parent, child, notices int) {
				t.Helper()
				calls := f.read("calls")
				for op, want := range map[string]int{
					"thread retry thr_primary ": parent,
					"thread retry thr_child_a ": child,
					"thread retry ":             parent + child,
					"thread tell ":              notices,
				} {
					if got := strings.Count(calls, op); got != want {
						t.Fatalf("%q called %d times, want %d", op, got, want)
					}
				}
				body := f.read("thr_primary.told")
				if strings.Count(body, "[keepgoing:child-errors ") != notices || strings.Contains(body, "Continue the fictional loop.") || f.read("thr_child_a.told") != "" {
					t.Fatal("unexpected prompt or missing lane notice")
				}
			}

			show("active", "active")
			tick(0, "none")
			show("error", "error")
			for _, id := range []string{"thr_primary", "thr_child_a"} {
				put(id+".log", `[{"seq":1,"type":"turn/started","data":{"providerThreadId":"example1"}},
{"seq":2,"type":"provider/error","data":{"willRetry":false,"errorInfo":{"category":"network","providerCode":"econnreset"}}},
{"seq":3,"type":"turn/completed","data":{"providerThreadId":"example1","status":"failed"}}]`)
			}
			t.Setenv("LOOPTENDER_NET_PROBE", "exit 1")
			for _, m := range []int{5, 20, 25} {
				if r := tick(m, "none"); r["network"] != "down" || r["erroredChildren"] != float64(1) {
					t.Fatalf("+%dm: network %v, failed lanes %v", m, r["network"], r["erroredChildren"])
				}
			}
			sends(0, 0, 0)
			st, err := state.Load(dir)
			if err != nil || !st.NetworkDownSince.Equal(at(5)) || st.Reprompts != 0 || st.SendsRecorded != 0 {
				t.Fatalf("outage since %v, reprompts %d, sends %d: %v", st.NetworkDownSince, st.Reprompts, st.SendsRecorded, err)
			}

			if tc.control != "" {
				journeyCommand(t, f, tc.control)
				for _, m := range []int{27, 30} {
					if m == 30 {
						t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
					}
					want := map[bool]any{true: "restored", false: nil}[m == 30]
					if r := tick(m, "none"); r["control"] != tc.name || r["network"] != want {
						t.Fatalf("+%dm: control %v, network %v", m, r["control"], r["network"])
					}
				}
				sends(0, 0, 0)
				if st, err := state.Load(dir); err != nil || !st.NetworkDownSince.IsZero() || st.Reprompts != 0 || st.SendsRecorded != 0 {
					t.Fatalf("held, network back: outage since %v, reprompts %d, sends %d: %v", st.NetworkDownSince, st.Reprompts, st.SendsRecorded, err)
				}
				return
			}
			t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
			r := tick(30, "reprompt")
			if r["network"] != "restored" || r["networkDownFor"] != "25m0s" || r["recovery"] != "turn_retry" {
				t.Fatalf("network %v for %v, recovery %v", r["network"], r["networkDownFor"], r["recovery"])
			}
			child, notices := 0, 1
			if tc.retry {
				child, notices = 1, 0
				show("active", "active")
			} else {
				show("active", "error")
			}
			sends(1, child, notices)
			for _, m := range []int{35, 40} {
				if r := tick(m, "none"); r["state"] != "active" || r["network"] != nil || r["recovery"] != nil {
					t.Fatalf("+%dm: state %v, network %v, recovery %v", m, r["state"], r["network"], r["recovery"])
				}
			}
			sends(1, child, notices)
			st, err = state.Load(dir)
			if err != nil || !st.NetworkDownSince.IsZero() || st.Reprompts != 1 || st.SendsRecorded != 2 {
				t.Fatalf("after recovery: outage since %v, reprompts %d, sends %d: %v", st.NetworkDownSince, st.Reprompts, st.SendsRecorded, err)
			}

			j, err := incident.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			var waits []incident.Record
			var recovered int
			for _, rec := range j.Records {
				if rec.Cause == "network_down" {
					waits = append(waits, rec)
				}
				if rec.TurnRetry == "retried" && rec.Lanes.Retried == child && rec.CheckStartedAt.Equal(at(30)) {
					recovered++
				}
			}
			if recovered != 1 {
				t.Fatalf("got %d matching recovery records, want one", recovered)
			}
			if len(waits) != 2 || !waits[0].CheckStartedAt.Equal(at(5)) || !waits[1].CheckStartedAt.Equal(at(25)) {
				t.Fatal("expected first and latest network waits")
			}
			if c := waits[1].Collapsed; c == nil || c.Count != 1 || !c.FirstAt.Equal(at(20)) {
				t.Fatal("latest wait did not summarize the intermediate check")
			}
		})
	}
}
