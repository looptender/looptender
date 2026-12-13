//go:build darwin

package supervise

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

const (
	traceMemVar     = "LOOPTENDER_IMPORT_TRACE_MEM"
	traceDecoyVar   = "LOOPTENDER_IMPORT_TRACE_DECOY"
	traceControlVar = "LOOPTENDER_IMPORT_TRACE_CONTROL"
	traceRun        = "20300104T090000Z"
)

func TestTheSupervisorOpensNoProposalOrTranscriptFile(t *testing.T) {
	if os.Getenv(traceMemVar) != "" {
		t.Skip("child")
	}
	sandbox, err := exec.LookPath("sandbox-exec")
	if err != nil {
		t.Skip("sandbox-exec is not available")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mem := filepath.Join(root, "memory")
	staging := filepath.Join(mem, ".proposals", "import", traceRun)
	sessions := filepath.Join(root, "sessions")
	for _, d := range []string{staging, sessions} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(mem, "MEMORY.md"):                       "# Example memory\n",
		filepath.Join(staging, "manifest.json"):               `{"version":1,"runId":"` + traceRun + `","proposals":1}`,
		filepath.Join(staging, "rule-example.md"):             "```cortex-record\n{}\n```\n",
		filepath.Join(sessions, "conversation-example.jsonl"): `{"type":"user","text":"fictional"}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(root, "trace.sb")
	rules := fmt.Sprintf("(version 1)\n(allow default)\n(deny file-read* (subpath %q) (with send-signal SIGKILL))\n(deny file-read* (subpath %q) (with send-signal SIGKILL))\n", filepath.Join(mem, ".proposals"), sessions)
	if err := os.WriteFile(profile, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(control bool) (string, error) {
		cmd := exec.Command(sandbox, "-f", profile, os.Args[0], "-test.run", "^TestSupervisorTraceChild$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), traceMemVar+"="+mem, traceDecoyVar+"="+filepath.Join(sessions, "conversation-example.jsonl"))
		if control {
			cmd.Env = append(cmd.Env, traceControlVar+"=1")
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run(true)
	var exit *exec.ExitError
	killed := false
	if errorsAs(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL {
			killed = true
		}
	}
	if !killed {
		t.Skipf("the sandbox did not stop a read of the staging folder here, so it cannot trace the supervisor (control: %v)\n%s", err, out)
	}
	out, err = run(false)
	if err != nil || !strings.Contains(out, "--- PASS: TestSupervisorTraceChild") {
		t.Fatalf("the supervisor read a proposal or transcript file, or the child failed: %v\n%s", err, out)
	}
}

func TestSupervisorTraceChild(t *testing.T) {
	mem := os.Getenv(traceMemVar)
	if mem == "" {
		t.Skip("run by TestTheSupervisorOpensNoProposalOrTranscriptFile")
	}
	if os.Getenv(traceControlVar) != "" {
		_, _ = os.ReadFile(filepath.Join(mem, ".proposals", "import", traceRun, "manifest.json"))
		_, _ = os.ReadFile(os.Getenv(traceDecoyVar))
		t.Fatal("control: the reads above were not stopped")
	}
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveMemoryDir(w.dir, control.MemoryDir{Path: mem, By: "person", NamedAt: t0, Baseline: control.MemoryDirStamp{ModTime: t0}}); err != nil {
		t.Fatal(err)
	}
	r := importRequest()
	r.RunID = traceRun
	if err := control.SaveContextImport(w.dir, r); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		p.obs = decide.Observation{State: decide.Idle}
		runTick(t, w, t0.Add(time.Duration(i)*2*time.Hour))
	}
	got, _ := control.LoadContextImport(w.dir)
	if carried(p.sent) != 1 || got == nil || got.State != control.ContextImportDelivered || got.WokenAt == nil {
		t.Fatalf("control: the import was not delivered and followed by a wake: %+v %q", got, p.sent)
	}
}

func errorsAs(err error, target **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	if ok {
		*target = e
	}
	return ok
}
