package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunsCooperativeDaemonSampleOptIn(t *testing.T) {
	dir := runsFixture(t)
	l, err := lock.AcquireNamed(dir, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if l.DiagnosticLease() == nil {
		t.Skip("native local diagnostic identity unsupported")
	}
	server, err := daemoninfo.StartWithLease(dir, "example-private-build", false, l.DiagnosticLease())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	before := snapshotTree(t, dir)
	code, ordinary, raw := runsExec(t, "--state-dir", dir)
	if code != exitOK || ordinary.Loops[0].DaemonAcquisition != nil || strings.Contains(raw, "daemonAcquisition") {
		t.Fatal("ordinary inspection opted in", code, raw)
	}
	if snapshotTree(t, dir) != before {
		t.Fatal("default inspection changed files")
	}
	// Optional reads may affect atime, but cannot alter bytes/modes/graph/control.
	filesBefore := map[string]string{}
	for _, n := range []string{"graph.json", "control.json", "state.json", "tick.lock", "daemon.lock", daemoninfo.FileName} {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err == nil {
			filesBefore[n] = string(b)
		}
	}
	code, report, raw := runsExec(t, "--state-dir", dir, "--cooperative-daemon-sample")
	if code != exitOK {
		t.Fatal(code, raw)
	}
	sample := report.Loops[0].DaemonAcquisition
	if sample == nil || sample.Availability != "sampled" || sample.SampledAt == nil || sample.RunReference != "unavailable" {
		t.Fatal(raw)
	}
	for n, want := range filesBefore {
		b, _ := os.ReadFile(filepath.Join(dir, n))
		if string(b) != want {
			t.Fatal("changed", n)
		}
	}
	lease, _ := l.DiagnosticLease().Sample()
	ep, _ := os.ReadFile(filepath.Join(dir, daemoninfo.FileName))
	var endpoint map[string]string
	json.Unmarshal(ep, &endpoint)
	for _, private := range []string{dir, "example-private-build", endpoint["key"], endpoint["address"], lease.Acquisition, lease.LockIdentity, lease.DirectoryIdentity} {
		if private != "" && strings.Contains(raw, private) {
			t.Fatal("private proof leaked", private)
		}
	}
	if len(report.Loops[0].Blocker.Locks) != 2 {
		t.Fatal("OS inspection replaced")
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"runs", "--state-dir", dir, "--cooperative-daemon-sample"}, &out, &errs); code != exitOK || !strings.Contains(out.String(), "sampled at") || !strings.Contains(out.String(), "not a kernel holder") {
		t.Fatal(code, out.String(), errs.String())
	}
	l.RevokeDiagnostic()
	code, report, raw = runsExec(t, "--state-dir", dir, "--cooperative-daemon-sample")
	if code != exitOK || report.Loops[0].DaemonAcquisition.Availability != "unavailable" {
		t.Fatal(code, raw)
	}
}
func TestRunsCooperativeSampleUnavailableAndSelectors(t *testing.T) {
	dir := runsFixture(t)
	code, r, raw := runsExec(t, "--state-dir", dir, "--cooperative-daemon-sample")
	if code != exitOK || r.Loops[0].DaemonAcquisition.Availability != "unavailable" {
		t.Fatal(code, raw)
	}
	for _, args := range [][]string{{"runs", "--all", "--cooperative-daemon-sample"}, {"runs", "--state-dir", dir, "--id", "example", "--cooperative-daemon-sample"}} {
		var out, err bytes.Buffer
		if run(context.Background(), args, &out, &err) != exitUsage {
			t.Fatal("unbounded/node selector accepted")
		}
	}
}
