package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/probe"
)

func stubDoctorACPSupervisorChecks(t *testing.T, checks probe.ACPSupervisorChecks, err error) *int {
	t.Helper()
	calls := 0
	previous := doctorACPSupervisorChecks
	doctorACPSupervisorChecks = func(context.Context, []string, map[string]string, string) (probe.ACPSupervisorChecks, error) {
		calls++
		return checks, err
	}
	t.Cleanup(func() { doctorACPSupervisorChecks = previous })
	return &calls
}

func TestDoctorACPChecksReportWhatEachAnswerMeans(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pass := probe.ACPCheck{Outcome: probe.ACPCheckPass}
	notAsked := probe.ACPCheck{Outcome: probe.ACPCheckNotAsked}
	for name, tc := range map[string]struct {
		checks probe.ACPSupervisorChecks
		want   map[string][2]string
	}{
		"conforming": {
			probe.ACPSupervisorChecks{LostSession: pass, UnknownExtension: pass, AuthStatus: pass, QuotaStatus: pass, Framing: pass, Requests: 5},
			map[string][2]string{"checks": {"ok", "5 requests"}, "check_lost_session": {"ok", "-32002"}, "check_unknown_extension": {"ok", "-32601"}, "check_auth_status": {"ok", "sign-in state"}, "check_quota_status": {"ok", "headroom"}, "check_framing": {"ok", "ACP message"}},
		},
		"an unknown session answered as an internal error": {
			probe.ACPSupervisorChecks{LostSession: probe.ACPCheck{Outcome: probe.ACPCheckDeviates, Code: -32603, HasCode: true}, UnknownExtension: pass, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: pass, Requests: 3},
			map[string][2]string{"check_lost_session": {"warning", "it answered -32603"}, "check_auth_status": {"unavailable", "does not advertise auth.status"}, "check_quota_status": {"unavailable", "does not advertise quota"}},
		},
		"an unknown session answered as found": {
			probe.ACPSupervisorChecks{LostSession: probe.ACPCheck{Outcome: probe.ACPCheckDeviates}, UnknownExtension: pass, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: pass, Requests: 3},
			map[string][2]string{"check_lost_session": {"warning", "it answered with a result"}},
		},
		"sign-in required, then stray output": {
			probe.ACPSupervisorChecks{LostSession: probe.ACPCheck{Outcome: probe.ACPCheckSignIn}, UnknownExtension: probe.ACPCheck{Outcome: probe.ACPCheckUnanswered}, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: probe.ACPCheck{Outcome: probe.ACPCheckDeviates, Method: "_looptender/check"}, Requests: 3},
			map[string][2]string{"check_lost_session": {"unavailable", "sign-in"}, "check_unknown_extension": {"unavailable", "no usable answer"}, "check_framing": {"warning", "_looptender/check"}},
		},
		"a session update instead of an answer": {
			probe.ACPSupervisorChecks{LostSession: probe.ACPCheck{Outcome: probe.ACPCheckUnanswered}, UnknownExtension: probe.ACPCheck{Outcome: probe.ACPCheckUnanswered}, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: probe.ACPCheck{Outcome: probe.ACPCheckUnexpected, Method: "session/load"}, Requests: 2},
			map[string][2]string{"check_framing": {"warning", "Before it answered session/load, the agent sent well-formed ACP output"}},
		},
		"the agent ends at the unknown session": {
			probe.ACPSupervisorChecks{LostSession: probe.ACPCheck{Outcome: probe.ACPCheckUnanswered}, UnknownExtension: probe.ACPCheck{Outcome: probe.ACPCheckUnanswered}, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: probe.ACPCheck{Outcome: probe.ACPCheckEnded, Method: "session/resume"}, Requests: 2},
			map[string][2]string{"check_lost_session": {"unavailable", "no usable answer"}, "check_framing": {"warning", "before it answered session/resume"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
			stubDoctorACPCapabilities(t, probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: true}, nil)
			calls := stubDoctorACPSupervisorChecks(t, tc.checks, nil)
			code, report, raw := f.run(t, successfulDoctorRun, "--acp-checks")
			if code != 0 || *calls != 1 {
				t.Fatalf("doctor exited %d after %d runs of the checks: %s", code, *calls, raw)
			}
			for id, want := range tc.want {
				c := doctorCheckByID(t, report, "agent.primary."+id)
				if c.Status != want[0] || !strings.Contains(c.Message, want[1]) {
					t.Fatalf("agent.primary.%s = %+v, want %v", id, c, want)
				}
			}
			for _, c := range report.Checks {
				if strings.HasPrefix(c.ID, "agent.primary.check") && c.Status == "error" {
					t.Fatalf("a check finding is an error: %+v", c)
				}
			}
		})
	}
}

func TestDoctorACPChecksRunOnlyWhenAPersonAsks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
	stubDoctorACPCapabilities(t, probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: true}, nil)
	calls := stubDoctorACPSupervisorChecks(t, probe.ACPSupervisorChecks{}, nil)

	if code, report, raw := f.run(t, successfulDoctorRun); code != 0 || *calls != 0 {
		t.Fatalf("plain doctor ran the checks: %d %d %s", code, *calls, raw)
	} else {
		for _, c := range report.Checks {
			if strings.HasPrefix(c.ID, "agent.primary.check") {
				t.Fatalf("plain doctor reported %s", c.ID)
			}
		}
	}
	for name, marker := range map[string]string{"a BB thread": "BB_THREAD_ID", "a supervised session": control.SupervisedLoopVar, "an earlier supervised session": "KEEPGOING_SUPERVISED_LOOP"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(marker, "example-marker")
			var out, errOut bytes.Buffer
			code := run(context.Background(), []string{"doctor", "--acp-checks", "-c", f.config}, &out, &errOut)
			if code != exitUsage || !strings.Contains(errOut.String(), "a person runs it from an ordinary terminal") || *calls != 0 {
				t.Fatalf("code=%d calls=%d err=%q", code, *calls, errOut.String())
			}
		})
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"doctor", "--acp-checks", "--offline", "-c", f.config}, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "--offline") || *calls != 0 {
		t.Fatalf("with --offline: code=%d calls=%d err=%q", code, *calls, errOut.String())
	}
}

func TestDoctorACPChecksAreNotRunAfterAFailedCapabilityCheck(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
	stubDoctorACPCapabilities(t, probe.ACPCapabilities{}, probe.ErrACPTimedOut)
	calls := stubDoctorACPSupervisorChecks(t, probe.ACPSupervisorChecks{}, nil)
	_, report, raw := f.run(t, successfulDoctorRun, "--acp-checks")
	if c := doctorCheckByID(t, report, "agent.primary.checks"); c.Status != "unavailable" || *calls != 0 {
		t.Fatalf("%+v calls=%d %s", c, *calls, raw)
	}

	stubDoctorACPCapabilities(t, probe.ACPCapabilities{ProtocolVersion: 1, Resume: true}, nil)
	stubDoctorACPSupervisorChecks(t, probe.ACPSupervisorChecks{}, probe.ErrACPTimedOut)
	_, report, raw = f.run(t, successfulDoctorRun, "--acp-checks")
	if c := doctorCheckByID(t, report, "agent.primary.checks"); c.Status != "unavailable" || !strings.Contains(c.Message, "time limit") {
		t.Fatalf("%+v %s", c, raw)
	}
}
