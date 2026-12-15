//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/supervise"
)

func studioStopWorld(t *testing.T, change ...func(*fixture)) (*fixture, *panelChanges, string) {
	t.Helper()
	f := laneFixture(t)
	for _, c := range change {
		c(f)
	}
	reg, key := laneRegistry(t, f)
	reader := &dockReader{ctx: context.Background(), directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	c, err := newPanelChanges(context.Background(), reg, reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.caller = ""
	return f, c, key
}

func reviewThenStop(t *testing.T, c *panelChanges, key string, studioReview bool) (string, panelResult) {
	t.Helper()
	prep := c.prepareAs("example-session", key, "stop", studioReview)
	if prep.Preview == nil {
		t.Fatalf("no review: %+v", prep.Result)
	}
	done := c.confirm("example-session", key, "stop", prep.Preview.Form, holdOptions{})
	if done.Result == nil {
		t.Fatal("no result")
	}
	return strings.Join(reviewTexts(prep.Preview.Lines), "\n"), *done.Result
}

func TestAStudioStopCutsOffTheRunningTurnOnConfirm(t *testing.T) {
	f, c, key := studioStopWorld(t)
	review, res := reviewThenStop(t, c, key, true)
	if !strings.HasPrefix(review, "Confirming cuts off a running turn; an edit in progress may be left half done.") {
		t.Errorf("review %q", review)
	}
	if res.Outcome != "done" || res.Text != "Stopped now: the running turn was cut off." {
		t.Errorf("result %+v", res)
	}
	if got := strings.Join(stopCalls(f), ","); got != "thr_primary" {
		t.Errorf("stopped %q; its lanes keep running", got)
	}
}

func TestAStudioStopWithNoRunningTurnSaysSo(t *testing.T) {
	f, c, key := studioStopWorld(t)
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"idle"}}`, 0o600)
	if _, res := reviewThenStop(t, c, key, true); res.Outcome != "done" || res.Text != "Stopped now: no running turn was seen, so none was cut off." || len(stopCalls(f)) != 0 {
		t.Fatalf("%+v %v", res, stopCalls(f))
	}
}

func TestAStudioStopDuringACheckSaysACheckCarriesItOut(t *testing.T) {
	f, c, key := studioStopWorld(t)
	dir := filepath.Join(f.dir, "state")
	prep := c.prepareAs("example-session", key, "stop", true)
	if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Details), "\n"), "No supervisor is answering for this loop, so a next check may not come.") {
		t.Fatalf("review %+v", prep)
	}
	held, err := lock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	done := c.confirm("example-session", key, "stop", prep.Preview.Form, holdOptions{})
	if done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "a check of this loop was running, so that check or the next one carries it out") {
		t.Fatalf("result %+v", done.Result)
	}
	if ctl, err := control.Load(dir); err != nil || !ctl.Stop || len(stopCalls(f)) != 0 {
		t.Fatalf("%+v %v %v", ctl, err, stopCalls(f))
	}
}

func TestAStudioStopThatCannotReachBBIsLeftToTheNextCheckAndSaysSo(t *testing.T) {
	f, c, key := studioStopWorld(t, func(f *fixture) {
		b, err := os.ReadFile(f.cfg)
		named := regexp.MustCompile(`cli: [^,}]*/bb`).ReplaceAllString(string(b), "cli: bb")
		if err != nil || named == string(b) {
			t.Fatalf("the fixture names no bb path: %v", err)
		}
		write(t, f.cfg, named, 0o600)
	})
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	review, res := reviewThenStop(t, c, key, true)
	if !strings.HasPrefix(review, "No supervisor is answering for this loop, so its next check may not come. If it does, it cuts off a running turn;") || res.Outcome != "done" || res.Text != "Stop requested: the next check carries it out." || len(stopCalls(f)) != 0 {
		t.Fatalf("review %q, result %+v, %v", review, res, stopCalls(f))
	}
}

func TestOnlyAStudioReviewStopsOnConfirmUnasked(t *testing.T) {
	f, c, key := studioStopWorld(t)
	if _, res := reviewThenStop(t, c, key, false); res.Text != "Stop requested: the next check carries it out." || len(stopCalls(f)) != 0 {
		t.Fatalf("%+v %v", res, stopCalls(f))
	}
}

func TestStudioStopOutcomesNeverClaimAnUnconfirmedStop(t *testing.T) {
	for name, tc := range map[string]struct {
		r       clientHoldReport
		outcome string
		want    string
	}{
		"failed stop":  {clientHoldReport{ControlSave: "confirmed", CarriedOut: "now", stop: stopNowResult{Action: "stop"}, stopErr: errors.New("example")}, "uncertain", "could not confirm that a running turn was cut off; the next check tries again"},
		"unread state": {clientHoldReport{ControlSave: "confirmed", CarriedOut: "now", stop: stopNowResult{Action: "none"}, stopErr: errors.New("example")}, "uncertain", "could not confirm"},
		"lifted":       {clientHoldReport{ControlSave: "confirmed", CarriedOut: "now", stop: stopNowResult{Action: "none", Reason: "stop no longer requested; nothing done"}}, "done", "Nothing was stopped."},
		"claimed":      {clientHoldReport{ControlSave: "confirmed", CarriedOut: "left_to_check", LeftBecause: "session_claimed"}, "done", "the next check carries it out"},
		"not saved":    {clientHoldReport{ControlSave: "not_attempted", Issues: []string{"observation_changed"}}, "review_again", "Nothing was changed"},
	} {
		got := studioHoldOutcome("stop", tc.r, true)
		if got.Outcome != tc.outcome || !strings.Contains(got.Text, tc.want) || strings.Contains(got.Text, "Stopped now") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestARemoteStudioStopIsCarriedOutOnlyAsItsReviewSaid(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	var asked []bool
	h.rs.review = func(_ context.Context, _, _ string, now time.Time) (panelReviewed, *panelResult) {
		p := panelPreview{ExpiresAt: now.Add(time.Minute)}
		return panelReviewed{preview: p, studio: p, stopNow: true, loop: "example-loop", digest: strings.Repeat("d", 64)}, nil
	}
	h.rs.apply = func(_ context.Context, _, _, _ string, stopNow bool) clientHoldReport {
		asked = append(asked, stopNow)
		return clientHoldReport{ControlSave: "confirmed"}
	}
	for _, prefix := range []string{"/api/v2/loops/", "/api/loops/"} {
		rec := h.do(http.MethodPost, prefix+"example-loop/prepare", map[string]string{"action": "stop"}, nil)
		var reply remotePrepareReply
		if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
			t.Fatalf("%s: %d %s", prefix, rec.Code, rec.Body)
		}
		h.do(http.MethodPost, prefix+"example-loop/confirm", map[string]string{"action": "stop", "form": reply.Preview.Form}, nil)
	}
	if len(asked) != 2 || !asked[0] || asked[1] {
		t.Fatalf("asked to stop now: %v", asked)
	}
}

func TestAnImmediateStudioStopReviewWarnsAboutTheCut(t *testing.T) {
	if got := studioStopEffect(supervise.StopCutsTurn, dockLoop{Supervisor: "none_recorded"}, true, time.Now()); got != "Confirming cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped." {
		t.Fatal(got)
	}
	for _, reach := range []supervise.StopReach{supervise.StopOnlyNextSend, supervise.StopOnlyChecks, supervise.StopReachUnknown} {
		if strings.Contains(studioStopEffect(reach, dockLoop{Supervisor: "answering"}, false, time.Now()), "Confirming") {
			t.Errorf("%s promises a cut on confirm", reach)
		}
	}
}

func TestStudioStopsAtOnceOnlyWhereATurnCanBeCut(t *testing.T) {
	for _, reach := range []supervise.StopReach{supervise.StopCutsTurn, supervise.StopOnlyNextSend, supervise.StopOnlyChecks, supervise.StopReachUnknown} {
		cfg := &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: t.TempDir(), Agent: config.Agent{Adapter: "claude"}}}
		if got := studioStopsNow(cfg, reach); got != (reach == supervise.StopCutsTurn) {
			t.Errorf("%s: at once %v", reach, got)
		}
	}
}

func TestARemoteStopIsCarriedOutWhenAsked(t *testing.T) {
	for _, now := range []bool{false, true} {
		f, c, key := studioStopWorld(t)
		h := newRemoteHarness(t)
		rs, err := newRemoteServer(context.Background(), h.svc, h.tr, c.registry, c.reader, dockDefaultRefresh, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		rv, refused := rs.review(context.Background(), key, "stop", time.Now())
		if refused != nil || !rv.stopNow {
			t.Fatalf("review %+v", refused)
		}
		rep := rs.apply(context.Background(), rv.entry.ID, "stop", rv.digest, now)
		if rep.ControlSave != "confirmed" || (rep.CarriedOut == "now") != now || (len(stopCalls(f)) == 1) != now {
			t.Errorf("asked %v: %+v, %v", now, rep, stopCalls(f))
		}
	}
}

func TestStopAllFromStudioStopsHeadlessLoopsOnConfirm(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example-headless\n  state_dir: state\n  prompt: Continue the example task.\n  adapter: claude\n  claude:\n    workdir: " + dir + "\n"
	write(t, cfg, body, 0o600)
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"enable", "-c", cfg}, &out, &errs); code != exitOK {
		t.Fatalf("%s%s", out.String(), errs.String())
	}
	reg := filepath.Join(t.TempDir(), "registry")
	if code, out, errs := registryRun(t, reg, "add", "-c", cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	reader := &dockReader{ctx: context.Background(), directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	for _, fromStudio := range []bool{false, true} {
		c, err := newPanelChanges(context.Background(), reg, reader, time.Now(), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		prep := c.prepareAs("example-session", panelGroupKey, "stop", fromStudio)
		if prep.Preview == nil {
			t.Fatalf("%+v", prep.Result)
		}
		group := c.forms[prep.Preview.Form].group
		if len(group) != 1 || group[0].Now != fromStudio {
			t.Fatalf("from Studio %v: %+v", fromStudio, group)
		}
		if !fromStudio {
			continue
		}
		if first := reviewTexts(prep.Preview.Lines)[0]; !strings.HasPrefix(first, "Running turns are cut off when you confirm") {
			t.Errorf("review %q", first)
		}
		if done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{}); done.Result == nil || !strings.HasPrefix(done.Result.Text, "Stopped 1 loop now.") {
			t.Errorf("result %+v", done.Result)
		}
	}
}

func failingStopBB(t *testing.T, f *fixture, thread string) {
	t.Helper()
	script := strings.Replace(fakeBB, `"thread show")`, `"thread stop") if [ "$3" = "`+thread+`" ]; then echo 'fictional stop failure' >&2; exit 1; fi; echo '{"ok":true}' ;;
"thread show")`, 1)
	write(t, filepath.Join(f.dir, "bin", "bb"), script, 0o700)
}

func TestAStudioStopWithLanesReportsWhatHappenedToEachOfThem(t *testing.T) {
	for _, tc := range []struct {
		name, fail, outcome, lanes string
	}{
		{"all stopped", "", "done", "Lanes: 2 stopped, 1 already idle, 0 left to another loop, 0 failed, 0 not checked."},
		{"one failed", "thr_child_a", "partial", "Lanes: 1 stopped, 1 already idle, 0 left to another loop, 1 failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c, key := studioStopWorld(t)
			if tc.fail != "" {
				failingStopBB(t, f, tc.fail)
			}
			prep := c.prepareAs("example-session", key, "stop", true)
			if prep.Preview == nil {
				t.Fatalf("%+v", prep.Result)
			}
			done := c.confirm("example-session", key, "stop", prep.Preview.Form, holdOptions{Lanes: true})
			if done.Result == nil || done.Result.Outcome != tc.outcome || !strings.HasPrefix(done.Result.Text, "Stopped now: the running turn was cut off. "+tc.lanes) {
				t.Fatalf("%+v", done.Result)
			}
		})
	}
}

func TestStopAllNeverSaysStoppedNowForABBLoopWhoseStopFailed(t *testing.T) {
	for _, fromStudio := range []bool{false, true} {
		f, c, _ := studioStopWorld(t)
		failingStopBB(t, f, "thr_primary")
		prep := c.prepareAs("example-session", panelGroupKey, "stop", fromStudio)
		if prep.Preview == nil {
			t.Fatalf("%+v", prep.Result)
		}
		done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{})
		lines := strings.Join(done.Result.Lines, "\n")
		if done.Result.Outcome == "done" || strings.Contains(done.Result.Text, "Stopped 1 loop now") || strings.Contains(lines, "stopped now") || !strings.Contains(lines, "example-loop: stop saved, so nothing more is sent, but looptender could not confirm that a running turn was cut off") {
			t.Errorf("from Studio %v: %+v", fromStudio, done.Result)
		}
	}
}

func TestStopAllNamesEveryHeadlessLoopItCouldNotStopAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		result  stopNowResult
		err     error
		outcome string
		line    string
	}{
		{"stop failed", stopNowResult{CarriedOut: "now"}, errors.New("fictional stop failure"), "uncertain", "example-headless: stop saved, so nothing more is sent, but looptender could not confirm that a running turn was cut off"},
		{"out of time", stopNowResult{Why: "cancelled"}, nil, "partial", "example-headless: not stopped yet; the time to stop it here ran out."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := panelGroupStopNow
			t.Cleanup(func() { panelGroupStopNow = previous })
			panelGroupStopNow = func(context.Context, *config.Config, time.Duration, string) (stopNowResult, error) {
				return tc.result, tc.err
			}
			c := headlessStopAllWorld(t)
			prep := c.prepareAs("example-session", panelGroupKey, "stop", true)
			if prep.Preview == nil {
				t.Fatalf("%+v", prep.Result)
			}
			done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{})
			if done.Result == nil || done.Result.Outcome != tc.outcome || !strings.HasPrefix(strings.Join(done.Result.Lines, "\n"), tc.line) || strings.Contains(done.Result.Text, "Stopped 1 loop now") {
				t.Fatalf("%+v", done.Result)
			}
		})
	}
}

func headlessStopAllWorld(t *testing.T) *panelChanges {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "looptender.yaml")
	write(t, cfg, "version: 1\nloop:\n  name: example-headless\n  state_dir: state\n  prompt: Continue the example task.\n  adapter: claude\n  claude:\n    workdir: "+dir+"\n", 0o600)
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"enable", "-c", cfg}, &out, &errs); code != exitOK {
		t.Fatalf("%s%s", out.String(), errs.String())
	}
	reg := filepath.Join(t.TempDir(), "registry")
	if code, out, errs := registryRun(t, reg, "add", "-c", cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	reader := &dockReader{ctx: context.Background(), directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	c, err := newPanelChanges(context.Background(), reg, reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
