//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// asPerson removes every caller identity, as an ordinary terminal has none.
// Setting a variable to "" is not removing it: present-but-empty counts.
func asPerson(t *testing.T) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "unset-by-test")
		os.Unsetenv(name)
	}
}

// fakePresence stands in for the OS user-presence check: a person who
// confirms (ok) or cancels, answering the challenge it is given.
type fakePresence struct {
	available, ok bool
	asked         *int
}

func (f fakePresence) Available() error {
	if f.available {
		return nil
	}
	return errNoPresence
}

func (f fakePresence) Ask(_ context.Context, req presenceRequest) (presenceReply, error) {
	if f.asked != nil {
		*f.asked++
	}
	outcome := "cancelled"
	if f.ok {
		outcome = presenceConfirmed
	}
	return signedPresenceReply(req, req.Digest, outcome), nil
}

func withPresence(t *testing.T, p presenceChecker) {
	t.Helper()
	old := localPresence
	localPresence = p
	t.Cleanup(func() { localPresence = old })
}

// unenrolledCoordinator is the fictional Antigravity coordinator of
// assignment_local_test.go before any claim exists: a disabled loop with an
// ownerless control record that already carries a person's pause and note.
func unenrolledCoordinator(t *testing.T) localCoordinator {
	t.Helper()
	asPerson(t)
	// A grant (through the dock, see approve) needs the OS presence check;
	// these tests model a machine that has one and a person who confirms.
	withPresence(t, fakePresence{available: true, ok: true})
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

var requestDigest = regexp.MustCompile(`digest:  ([0-9a-f]{64})`)
var printedInc = regexp.MustCompile(`Incarnation .*: ([0-9a-f]{32})`)

// file files a request as the coordinator agent would (from a BB thread) and
// returns the digest a person approves.
func (c localCoordinator) file(t *testing.T, args ...string) string {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	defer os.Unsetenv("BB_THREAD_ID")
	code, out, e := c.run(t, append([]string{"local", "enroll", "--request"}, args...)...)
	m := requestDigest.FindStringSubmatch(out)
	if code != exitOK || m == nil {
		t.Fatalf("file %v: code=%d out=%s err=%s", args, code, out, e)
	}
	return m[1]
}

// approve approves as a person: a withdrawal at an ordinary terminal, and
// a grant the way the dock applies it after a person's click on this
// digest (panelGrant), since a terminal never grants.
func (c localCoordinator) approve(t *testing.T, digest string, want int) string {
	t.Helper()
	var code int
	var out, e string
	if q, ok := findEnrollRequest(c.runtime, digest); ok && grantsAuthority(q.LocalEnrollRequest) {
		code, out, e = c.dockGrant(t, digest)
	} else {
		code, out, e = c.run(t, "local", "enroll", "--approve", digest)
	}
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

func (c localCoordinator) pending() int { return len(pendingEnrollRequests(c.runtime)) }

func (c localCoordinator) enroll(t *testing.T) control.LocalOwner {
	t.Helper()
	c.approve(t, c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision"), exitOK)
	return c.owner(t)
}

func runtimeEnroll(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(context.Background(), append([]string{"local", "enroll"}, args...), &out, &errs)
	return code, out.String(), errs.String()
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
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	before := c.control(t)
	// Present counts, even empty, and the legacy marker counts too.
	for _, kv := range [][2]string{
		{"BB_THREAD_ID", "thr_example_coordinator"}, {"BB_THREAD_ID", ""},
		{control.SupervisedLoopVar, "example-coordinator"}, {control.SupervisedLoopVar, ""},
		{"KEEPGOING_SUPERVISED_LOOP", "/example/runtime"},
	} {
		t.Setenv(kv[0], kv[1])
		for _, op := range []string{"--approve", "--reject"} {
			code, _, e := c.run(t, "local", "enroll", op, digest)
			if code != exitUsage || !strings.Contains(e, "a person's") {
				t.Fatalf("%s=%q: %s accepted or wrong refusal: %d %s", kv[0], kv[1], op, code, e)
			}
		}
		os.Unsetenv(kv[0])
		if string(c.control(t)) != string(before) || c.pending() != 1 {
			t.Fatalf("%s=%q: refused approval changed state", kv[0], kv[1])
		}
	}
	// The request is still there for the person.
	out := c.approve(t, digest, exitOK)
	m := printedInc.FindStringSubmatch(out)
	o := c.owner(t)
	if m == nil || o.Incarnation != m[1] || o.Generation != 1 || o.Principal != "example-coordinator" || o.EnrollmentRef != "example:decision" {
		t.Fatalf("enrolled claim: %+v out=%s", o, out)
	}
	if !strings.Contains(string(c.control(t)), `"note":"fictional person hold"`) || !strings.Contains(string(c.control(t)), `"paused":true`) {
		t.Fatalf("holds not copied: %s", c.control(t))
	}
	if c.pending() != 0 {
		t.Fatal("approved request not consumed")
	}
	// Replay of a consumed request is refused.
	c.approve(t, digest, exitFailed)
	c.stopWorks(t, o.Incarnation)
}

// The reviewer's rewrite probe: the person is shown an advance; the agent
// rewrites the file under the same id; the shown digest no longer approves.
func TestLocalEnrollApprovalBindsShownContent(t *testing.T) {
	c := unenrolledCoordinator(t)
	first := c.enroll(t)
	digest := c.file(t, "--advance")
	_, shown, _ := c.run(t, "local", "enroll", "--show")
	if !strings.Contains(shown, digest) || !strings.Contains(shown, first.Incarnation) || !strings.Contains(shown, "generation 1") || !strings.Contains(shown, "advance") {
		t.Fatalf("--show omits what is approved: %s", shown)
	}
	p := pendingEnrollRequests(c.runtime)[0].path
	raw, _ := os.ReadFile(p)
	var q map[string]any
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	q["action"], q["principal"], q["enrollmentRef"] = "reenroll", "example-intruder", "example:forged"
	b, _ := json.Marshal(q)
	write(t, p, string(b), 0600)
	before := c.control(t)
	c.approve(t, digest, exitFailed)
	if string(c.control(t)) != string(before) {
		t.Fatal("swapped request was applied")
	}
	// The swapped content has its own digest, which the person never saw.
	_, shown, _ = c.run(t, "local", "enroll", "--show")
	if strings.Contains(shown, digest) || !strings.Contains(shown, "example-intruder") {
		t.Fatalf("show after swap: %s", shown)
	}
}

func TestLocalEnrollStaleRequest(t *testing.T) {
	c := unenrolledCoordinator(t)

	// A configuration edit after filing.
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	raw, _ := os.ReadFile(c.cfg)
	write(t, c.cfg, string(raw)+"# fictional edit\n", 0600)
	before := c.control(t)
	c.approve(t, digest, exitFailed)
	if string(c.control(t)) != string(before) {
		t.Fatal("stale request changed control")
	}

	// A control write after filing.
	digest = c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	write(t, filepath.Join(c.runtime, control.FileName), strings.Replace(string(before), `"stop":false`, `"stop":true`, 1), 0600)
	c.approve(t, digest, exitFailed)
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("stale approval enrolled")
	}

	// Approving one request makes every other pending one stale.
	a := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	b := c.file(t, "--principal", "example-other", "--enrollment-ref", "example:decision")
	c.approve(t, b, exitOK)
	if !strings.Contains(string(c.control(t)), `"stop":true`) || c.owner(t).Principal != "example-other" || c.pending() != 0 {
		t.Fatal("approval lost the stop, bound another principal or left stale requests")
	}
	c.approve(t, a, exitFailed)
}

// A later filing never replaces a pending request a person is looking at.
func TestLocalEnrollRequestsAreImmutable(t *testing.T) {
	c := unenrolledCoordinator(t)
	c.enroll(t)
	mine := c.file(t, "--withdraw")
	c.file(t, "--advance")
	if c.pending() != 2 {
		t.Fatal("a filing displaced another request", c.pending())
	}
	c.approve(t, mine, exitOK)
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("withdrawal not applied")
	}
	// Bounded: at the limit, grant filing is refused and nothing is
	// replaced, but a withdrawal is never blocked by an agent's filings.
	c.enroll(t)
	for i := 0; i < control.LocalEnrollPendingLimit; i++ {
		c.file(t, "--advance")
	}
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	if code, _, _ := c.run(t, "local", "enroll", "--request", "--advance"); code == exitOK {
		t.Fatal("filed past the pending limit")
	}
	os.Unsetenv("BB_THREAD_ID")
	wd := c.file(t, "--withdraw")
	if again := c.file(t, "--withdraw"); again != wd || c.pending() != control.LocalEnrollPendingLimit+1 {
		t.Fatal("an identical withdrawal was filed twice", c.pending())
	}
	// A person frees a grant slot by rejecting one.
	var first pendingEnroll
	for _, p := range pendingEnrollRequests(c.runtime) {
		if p.Action == control.LocalAdvance {
			first = p
			break
		}
	}
	if code, _, e := c.run(t, "local", "enroll", "--reject", first.Digest()); code != exitOK {
		t.Fatal("person reject", e)
	}
	if c.pending() != control.LocalEnrollPendingLimit {
		t.Fatal("reject did not remove exactly one request")
	}
	withPresence(t, noPresence{})
	c.approve(t, wd, exitOK)
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil || c.pending() != 0 {
		t.Fatal("withdrawal at the limit not applied")
	}
}

func TestLocalEnrollWithdrawThenWriteRefused(t *testing.T) {
	c := unenrolledCoordinator(t)
	inc := c.enroll(t).Incarnation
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

// Withdrawal only removes authority, so a person can always do it: after
// the adapter changed, and with no loadable configuration at all.
func TestLocalEnrollWithdrawNeedsNoBinding(t *testing.T) {
	c := unenrolledCoordinator(t)
	c.enroll(t)
	raw, _ := os.ReadFile(c.cfg)
	s := strings.Replace(string(raw), "adapter: antigravity\n  antigravity:\n    workdir:", "adapter: process\n  process:\n    status_command: [\"/bin/true\"]\n    resume_command: [\"/bin/true\"]\n  x_workdir:", 1)
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if !strings.Contains(l, "x_workdir") && !strings.Contains(l, "assignment_lifecycle") {
			keep = append(keep, l)
		}
	}
	write(t, c.cfg, strings.Join(keep, "\n"), 0600)
	// An advance needs the binding and is refused; a withdrawal is not.
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	if code, _, _ := c.run(t, "local", "enroll", "--request", "--advance"); code == exitOK {
		t.Fatal("advance filed for a non-antigravity loop")
	}
	os.Unsetenv("BB_THREAD_ID")
	c.approve(t, c.file(t, "--withdraw"), exitOK)
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("withdrawal after an adapter change not applied")
	}

	// No configuration at all: the runtime alone.
	d := unenrolledCoordinator(t)
	d.enroll(t)
	if err := os.Remove(d.cfg); err != nil {
		t.Fatal(err)
	}
	code, out, e := runtimeEnroll(t, "--local-runtime", d.runtime, "--request", "--withdraw")
	m := requestDigest.FindStringSubmatch(out)
	if code != exitOK || m == nil {
		t.Fatalf("runtime-only withdraw request: %d %s %s", code, out, e)
	}
	if code, _, _ := runtimeEnroll(t, "--local-runtime", d.runtime, "--request", "--advance"); code != exitUsage {
		t.Fatal("runtime-only advance accepted")
	}
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	if code, _, _ := runtimeEnroll(t, "--local-runtime", d.runtime, "--approve", m[1]); code != exitUsage {
		t.Fatal("agent approved a runtime-only withdrawal")
	}
	os.Unsetenv("BB_THREAD_ID")
	if code, out, e := runtimeEnroll(t, "--local-runtime", d.runtime, "--approve", m[1]); code != exitOK {
		t.Fatalf("person runtime-only withdraw: %d %s %s", code, out, e)
	}
	ctl, err := control.Load(d.runtime)
	if err != nil || ctl.Ownership != nil || !ctl.Paused {
		t.Fatalf("runtime-only withdrawn control: %+v %v", ctl, err)
	}
}

func TestLocalEnrollAdvanceAndReenrollRaiseGeneration(t *testing.T) {
	c := unenrolledCoordinator(t)
	first := c.enroll(t)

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
			if c.pending() != 0 {
				t.Fatal("refused request saved")
			}
		})
	}
	// Only an antigravity loop can be enrolled.
	t.Run("process adapter", func(t *testing.T) {
		c := unenrolledCoordinator(t)
		raw, _ := os.ReadFile(c.cfg)
		s := strings.Replace(string(raw), "adapter: antigravity\n  antigravity:\n    workdir:", "adapter: process\n  process:\n    status_command: [\"/bin/true\"]\n    resume_command: [\"/bin/true\"]\n  x_workdir:", 1)
		var keep []string
		for _, l := range strings.Split(s, "\n") {
			if !strings.Contains(l, "x_workdir") && !strings.Contains(l, "assignment_lifecycle") {
				keep = append(keep, l)
			}
		}
		write(t, c.cfg, strings.Join(keep, "\n"), 0600)
		code, _, e := c.run(t, "local", "enroll", "--request", "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
		if code != exitFailed || !strings.Contains(e, "antigravity") || c.pending() != 0 {
			t.Fatalf("process-adapter enrollment: %d %s", code, e)
		}
	})
	// A loop that becomes enabled between filing and approval is refused under the lock.
	c := unenrolledCoordinator(t)
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	raw := strings.Replace(string(c.control(t)), `"enabled":false`, `"enabled":true`, 1)
	write(t, filepath.Join(c.runtime, control.FileName), raw, 0600)
	c.approve(t, digest, exitFailed)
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
	c.enroll(t)
	c.approve(t, c.file(t, "--withdraw"), exitOK)
	after, err := control.Load(c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatal("updatedAt did not advance")
	}
	if after.Paused != before.Paused || after.Note != before.Note || after.Enabled || after.Stop != before.Stop || after.AwaitingUser != before.AwaitingUser {
		t.Fatalf("gates changed: %+v -> %+v", before, after)
	}
}

// A terminal never grants (the coordinator's decision of 2026-12-06, from the
// owner's words "dock plus touch id"): enroll,
// advance and re-enroll are refused with a pointer to the dock, without
// asking the presence check even where one would confirm, and change
// nothing. Withdraw and reject still work there and ask nothing.
func TestLocalEnrollTerminalNeverGrants(t *testing.T) {
	c := unenrolledCoordinator(t)
	asked := 0
	refused := func(digest string) {
		t.Helper()
		before := c.control(t)
		pending := c.pending()
		code, _, e := c.run(t, "local", "enroll", "--approve", digest)
		if code != exitUsage || !strings.Contains(e, "done in the dock") || !strings.Contains(e, "A terminal never grants") ||
			asked != 0 || string(c.control(t)) != string(before) || c.pending() != pending {
			t.Fatalf("terminal grant: code=%d asked=%d err=%s", code, asked, e)
		}
	}
	for _, p := range []presenceChecker{fakePresence{available: true, ok: true, asked: &asked}, noPresence{}} {
		withPresence(t, p)
		refused(c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision"))
	}
	// An existing claim: advance and re-enroll are refused at the terminal too.
	withPresence(t, fakePresence{available: true, ok: true})
	c.enroll(t)
	withPresence(t, fakePresence{available: true, ok: true, asked: &asked})
	refused(c.file(t, "--advance"))
	refused(c.file(t, "--reenroll", "--enrollment-ref", "example:decision-2"))
	// Even a grant that got past the early refusal is refused.
	if err := refuseTerminalGrant(exampleDigest, examplePresenceRequest()); err == nil || asked != 0 {
		t.Fatal("terminal grant function granted", err)
	}

	// Withdraw and reject: at the terminal, no prompt, even when the check denies.
	for _, p := range []presenceChecker{noPresence{}, fakePresence{available: true, ok: false, asked: &asked}} {
		withPresence(t, p)
		if code, _, e := c.run(t, "local", "enroll", "--reject", c.file(t, "--advance")); code != exitOK {
			t.Fatal("reject needed a prompt", e)
		}
	}
	c.approve(t, c.file(t, "--withdraw"), exitOK)
	if asked != 0 {
		t.Fatal("withdraw or reject asked the presence check", asked)
	}
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("withdrawal not applied")
	}
}

// dockGrant applies a grant as the panel does after a person's click.
func (c localCoordinator) dockGrant(t *testing.T, digest string) (int, string, string) {
	t.Helper()
	var o, errs bytes.Buffer
	ctx := context.Background()
	cfg, err := config.Load(c.cfg)
	if err != nil {
		t.Fatal(err)
	}
	done, err := applyLocalEnroll(ctx, cfg, c.runtime, digest, (&panelChanges{now: time.Now}).panelGrant(ctx, digest))
	code := reportLocalEnroll(env{ctx: ctx, stdout: &o, stderr: &errs}, done, err)
	return code, o.String(), errs.String()
}

// A grant goes through only on a verified confirmation of the digest being
// approved: a genuine confirmation of another request, a reply replayed
// from an earlier challenge, a cancellation or a missing helper each leave
// the control record and the pending request as they were.
func TestLocalEnrollGrantNeedsAConfirmationOfThatDigest(t *testing.T) {
	c := unenrolledCoordinator(t)
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	before := c.control(t)
	var earlier presenceReply
	setup := &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
		earlier = signedPresenceReply(r, r.Digest, presenceConfirmed)
		return earlier, nil
	}}
	if err := confirmPresence(context.Background(), setup, digest, examplePresenceRequest(), time.Now); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]*scriptedPresence{
		"other digest": {reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, otherExampleDigest, presenceConfirmed), nil
		}},
		"replay": {reply: func(presenceRequest) (presenceReply, error) { return earlier, nil }},
		"cancel": {reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, r.Digest, "cancelled"), nil
		}},
		"missing helper": {unavailable: &presenceUnavailable{"the presence helper is not installed: example"}},
	} {
		withPresence(t, p)
		code, _, e := c.dockGrant(t, digest)
		if code != exitUsage || string(c.control(t)) != string(before) || c.pending() != 1 {
			t.Fatalf("%s: granted or changed: %d %s", name, code, e)
		}
		if name == "missing helper" && (p.asked != 0 || !strings.Contains(e, "not installed")) {
			t.Fatalf("missing helper: asked=%d %s", p.asked, e)
		}
		if name != "missing helper" && (p.asked != 1 || p.seen[0].Digest != digest) {
			t.Fatalf("%s: asked %d about %+v", name, p.asked, p.seen)
		}
	}
	withPresence(t, fakePresence{available: true, ok: true})
	c.approve(t, digest, exitOK)
}

// The panel grants only the digest the person clicked, whatever the
// presence check would say about another.
func TestPanelGrantRefusesADigestOtherThanTheClickedOne(t *testing.T) {
	asked := 0
	withPresence(t, fakePresence{available: true, ok: true, asked: &asked})
	c := &panelChanges{now: time.Now}
	grant := c.panelGrant(context.Background(), exampleDigest)
	if err := grant(otherExampleDigest, examplePresenceRequest()); err == nil || asked != 0 {
		t.Fatalf("granted another digest: %v asked=%d", err, asked)
	}
	if err := grant(exampleDigest, examplePresenceRequest()); err != nil || asked != 1 {
		t.Fatalf("clicked digest: %v asked=%d", err, asked)
	}
}
