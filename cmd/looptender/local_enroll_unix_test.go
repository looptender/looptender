//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

// unenrolledCoordinator is the fictional Antigravity coordinator of
// assignment_local_test.go before any claim exists: a disabled loop with an
// ownerless control record that already carries a person's pause and note.
func unenrolledCoordinator(t *testing.T) localCoordinator {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	c := localCoordinatorFixture(t)
	c.inc = ""
	write(t, filepath.Join(c.runtime, control.FileName), `{"enabled":false,"paused":true,"stop":false,"awaitingUser":false,"note":"fictional person hold","updatedAt":"2026-01-02T03:04:05Z"}`+"\n", 0600)
	return c
}

func (c localCoordinator) control(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.runtime, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var requestID = regexp.MustCompile(`request ([0-9a-f]{32})`)
var printedInc = regexp.MustCompile(`Incarnation .*: ([0-9a-f]{32})`)

// file files a request as the coordinator agent would (from a BB thread) and
// returns its id.
func (c localCoordinator) file(t *testing.T, args ...string) string {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	defer t.Setenv("BB_THREAD_ID", "")
	code, out, e := c.run(t, append([]string{"local", "enroll", "--request"}, args...)...)
	m := requestID.FindStringSubmatch(out)
	if code != exitOK || m == nil {
		t.Fatalf("file %v: code=%d out=%s err=%s", args, code, out, e)
	}
	return m[1]
}

// approve approves as a person at an ordinary terminal.
func (c localCoordinator) approve(t *testing.T, id string, want int) string {
	t.Helper()
	code, out, e := c.run(t, "local", "enroll", "--approve", id)
	if code != want {
		t.Fatalf("approve: code=%d want=%d out=%s err=%s", code, want, out, e)
	}
	return out
}

func (c localCoordinator) owner(t *testing.T) control.LocalOwner {
	t.Helper()
	r, err := control.DecodeLocalControl(c.control(t))
	if err != nil {
		t.Fatal("no local claim", err)
	}
	return r.Owner
}

func (c localCoordinator) stopWorks(t *testing.T, inc string) {
	t.Helper()
	var out, errs strings.Builder
	if code := localRuntimeCommand(env{ctx: t.Context(), stdout: &out, stderr: &errs}, []string{"stop", "--local-runtime", c.runtime, "--incarnation", inc}); code != exitOK {
		t.Fatalf("person stop on the claim: %d %s", code, errs.String())
	}
}

func TestLocalEnrollAgentCannotApprove(t *testing.T) {
	c := unenrolledCoordinator(t)
	id := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	before := c.control(t)
	for name, v := range map[string]string{"BB_THREAD_ID": "thr_example_coordinator", control.SupervisedLoopVar: "example-coordinator"} {
		t.Setenv(name, v)
		code, _, e := c.run(t, "local", "enroll", "--approve", id)
		t.Setenv(name, "")
		if code != exitUsage || !strings.Contains(e, "a person's") {
			t.Fatalf("%s set: approval accepted or wrong refusal: %d %s", name, code, e)
		}
		if string(c.control(t)) != string(before) {
			t.Fatalf("%s set: refused approval changed control", name)
		}
	}
	// The request is still there for the person.
	out := c.approve(t, id, exitOK)
	m := printedInc.FindStringSubmatch(out)
	o := c.owner(t)
	if m == nil || o.Incarnation != m[1] || o.Generation != 1 || o.Principal != "example-coordinator" || o.EnrollmentRef != "example:decision" {
		t.Fatalf("enrolled claim: %+v out=%s", o, out)
	}
	if !strings.Contains(string(c.control(t)), `"note":"fictional person hold"`) || !strings.Contains(string(c.control(t)), `"paused":true`) {
		t.Fatalf("holds not copied: %s", c.control(t))
	}
	if _, err := os.Stat(filepath.Join(c.runtime, control.LocalEnrollName)); !os.IsNotExist(err) {
		t.Fatal("approved request not consumed")
	}
	// Replay of a consumed request is refused.
	c.approve(t, id, exitFailed)
	c.stopWorks(t, o.Incarnation)
}

func TestLocalEnrollStaleRequest(t *testing.T) {
	c := unenrolledCoordinator(t)

	// A configuration edit after filing.
	id := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	raw, _ := os.ReadFile(c.cfg)
	write(t, c.cfg, string(raw)+"# fictional edit\n", 0600)
	before := c.control(t)
	c.approve(t, id, exitFailed)
	if string(c.control(t)) != string(before) {
		t.Fatal("stale request changed control")
	}

	// A control write after filing.
	id = c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	write(t, filepath.Join(c.runtime, control.FileName), strings.Replace(string(before), `"stop":false`, `"stop":true`, 1), 0600)
	c.approve(t, id, exitFailed)

	// A request replaced by another filing: the old id no longer approves.
	old := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	current := c.file(t, "--principal", "example-other", "--enrollment-ref", "example:decision")
	c.approve(t, old, exitFailed)
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("stale approval enrolled")
	}
	c.approve(t, current, exitOK)
	if !strings.Contains(string(c.control(t)), `"stop":true`) || c.owner(t).Principal != "example-other" {
		t.Fatal("approval lost the stop or bound another principal")
	}
}

func TestLocalEnrollWithdrawThenWriteRefused(t *testing.T) {
	c := unenrolledCoordinator(t)
	c.approve(t, c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision"), exitOK)
	inc := c.owner(t).Incarnation
	goal := filepath.Join(t.TempDir(), "goal.json")
	write(t, goal, `{"title":"Fictional objective","objectiveRefs":["example:objective"],"acceptanceRefs":["example:acceptance"]}`, 0600)

	c.approve(t, c.file(t, "--withdraw"), exitOK)
	ctl, err := control.Load(c.runtime)
	if err != nil || ctl.Ownership != nil || !ctl.Paused || ctl.Note != "fictional person hold" {
		t.Fatalf("withdrawn control: %+v %v", ctl, err)
	}
	if code, _, _ := c.run(t, "goal", "create", "--file", goal, "--owner-incarnation", inc); code == exitOK {
		t.Fatal("goal write bound to a withdrawn claim")
	}
	if g, _ := control.LoadGoal(c.runtime); g != nil {
		t.Fatal("refused goal write saved a goal")
	}
	// Withdrawn, there is no claim to advance; a new enrollment is needed.
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	if code, _, _ := c.run(t, "local", "enroll", "--request", "--advance"); code == exitOK {
		t.Fatal("advance filed without a claim")
	}
}

func TestLocalEnrollAdvanceAndReenrollRaiseGeneration(t *testing.T) {
	c := unenrolledCoordinator(t)
	c.approve(t, c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision"), exitOK)
	first := c.owner(t)

	out := c.approve(t, c.file(t, "--advance"), exitOK)
	adv := c.owner(t)
	if adv.Incarnation != first.Incarnation || adv.Generation != 2 || printedInc.MatchString(out) {
		t.Fatalf("advance: %+v out=%s", adv, out)
	}
	c.stopWorks(t, adv.Incarnation)

	out = c.approve(t, c.file(t, "--reenroll", "--enrollment-ref", "example:decision-2"), exitOK)
	re := c.owner(t)
	m := printedInc.FindStringSubmatch(out)
	if m == nil || re.Incarnation != m[1] || re.Incarnation == first.Incarnation || re.Generation != 3 || re.Principal != "example-coordinator" {
		t.Fatalf("re-enroll: %+v out=%s", re, out)
	}
	// The old incarnation no longer saves a hold or binds a write; the new one does.
	var sink strings.Builder
	if code := localRuntimeCommand(env{ctx: t.Context(), stdout: &sink, stderr: &sink}, []string{"stop", "--local-runtime", c.runtime, "--incarnation", first.Incarnation}); code == exitOK {
		t.Fatal("old incarnation still holds the claim")
	}
	goal := filepath.Join(t.TempDir(), "goal.json")
	write(t, goal, `{"title":"Fictional objective","objectiveRefs":["example:objective"],"acceptanceRefs":["example:acceptance"]}`, 0600)
	if code, _, _ := c.run(t, "goal", "create", "--file", goal, "--owner-incarnation", first.Incarnation); code == exitOK {
		t.Fatal("old incarnation wrote a goal")
	}
	if code, _, e := c.run(t, "goal", "create", "--file", goal, "--owner-incarnation", re.Incarnation); code != exitOK {
		t.Fatal("new incarnation refused", e)
	}
	c.stopWorks(t, re.Incarnation)
}

func TestLocalEnrollPreconditions(t *testing.T) {
	cases := map[string]string{
		"enabled":   `{"enabled":true,"paused":false,"stop":false,"awaitingUser":false,"updatedAt":"2026-01-02T03:04:05Z"}`,
		"bb owner":  `{"enabled":false,"paused":false,"stop":false,"awaitingUser":false,"ownership":{"owner":"thr_example_owner","generation":1},"updatedAt":"2026-01-02T03:04:05Z"}`,
		"bb target": `{"enabled":false,"paused":false,"stop":false,"awaitingUser":false,"bbTarget":"thr_example_target","updatedAt":"2026-01-02T03:04:05Z"}`,
		"successor": `{"enabled":false,"paused":false,"stop":false,"awaitingUser":false,"supersededBy":"thr_example_next","updatedAt":"2026-01-02T03:04:05Z"}`,
	}
	for name, ctl := range cases {
		t.Run(name, func(t *testing.T) {
			c := unenrolledCoordinator(t)
			write(t, filepath.Join(c.runtime, control.FileName), ctl, 0600)
			t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
			if code, _, _ := c.run(t, "local", "enroll", "--request", "--principal", "example-coordinator", "--enrollment-ref", "example:decision"); code == exitOK {
				t.Fatal("request filed")
			}
			if _, err := os.Stat(filepath.Join(c.runtime, control.LocalEnrollName)); !os.IsNotExist(err) {
				t.Fatal("refused request saved")
			}
		})
	}
	// A loop that becomes enabled between filing and approval is refused under the lock.
	c := unenrolledCoordinator(t)
	id := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	raw := strings.Replace(string(c.control(t)), `"enabled":false`, `"enabled":true`, 1)
	write(t, filepath.Join(c.runtime, control.FileName), raw, 0600)
	c.approve(t, id, exitFailed)
	if string(c.control(t)) != raw {
		t.Fatal("refused approval changed control")
	}
}

func TestEnrollLocalCopiesGatesVerbatim(t *testing.T) {
	c := unenrolledCoordinator(t)
	before, err := control.Load(c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	c.approve(t, c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision"), exitOK)
	c.approve(t, c.file(t, "--withdraw"), exitOK)
	after, err := control.Load(c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatal("updatedAt did not advance")
	}
	after.UpdatedAt = before.UpdatedAt
	if after.Paused != before.Paused || after.Note != before.Note || after.Enabled || after.Stop != before.Stop || after.AwaitingUser != before.AwaitingUser {
		t.Fatalf("gates changed: %+v -> %+v", before, after)
	}
}
