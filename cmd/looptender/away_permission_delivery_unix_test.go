//go:build unix

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/telegram"
)

func (c *telegramCapture) prompts() []sentTelegram {
	var out []sentTelegram
	for _, s := range c.all() {
		if strings.Contains(s.Text, "an agent asks permission") {
			out = append(out, s)
		}
	}
	return out
}

func (c *telegramCapture) setFault(f func(http.ResponseWriter)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fault = f
}

func dropConnection(w http.ResponseWriter) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

func refuseTelegram(t *testing.T) (restore func()) {
	t.Helper()
	live := os.Getenv(telegram.APIURLEnv)
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	t.Setenv(telegram.APIURLEnv, srv.URL)
	return func() { t.Setenv(telegram.APIURLEnv, live) }
}

func scalePermissionTimes(t *testing.T, budget, reserve time.Duration) {
	t.Helper()
	oldBudget, oldReserve := awayPermissionBudget, awayPermissionSendReserve
	awayPermissionBudget, awayPermissionSendReserve = budget, reserve
	t.Cleanup(func() { awayPermissionBudget, awayPermissionSendReserve = oldBudget, oldReserve })
}

func (f *awayFixture) checkAt(cfg *config.Config, at time.Duration) string {
	awayNow = func() time.Time { return awayT0.Add(at) }
	e := quietEnv()
	awayPermissionTick(e, cfg)
	return e.stderr.(*bytes.Buffer).String()
}

func (f *awayFixture) statusText(t *testing.T) string {
	t.Helper()
	code, out, errs := f.cmd("away", "status")
	if code != exitOK {
		t.Fatalf("away status = %d %s", code, errs)
	}
	return out
}

func onePrompt() map[string]string {
	return map[string]string{"int_one": bbPrompt("int_one", "git status --short")}
}

func TestSlowReadsStillSendANoticeInEachCheck(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	prompts := map[string]string{}
	for i := range 5 {
		id := fmt.Sprintf("int_%d", i)
		prompts[id] = bbPrompt(id, "git status --short")
	}
	bb, tg, cfg := f.permissionSetup(t, prompts)
	f.afk(t, "--level", "routine", "--for", "2h")
	scalePermissionTimes(t, 10700*time.Millisecond, 10*time.Second)
	bb.mu.Lock()
	bb.delay = 200 * time.Millisecond
	bb.mu.Unlock()
	f.checkAt(cfg, time.Minute)
	if n := len(tg.prompts()); n == 5 {
		t.Fatalf("the first slow check sent %d of 5 notices", n)
	}
	if out := f.statusText(t); !strings.Contains(out, "example-loop: ") || !strings.Contains(out, "not sent to your phone as of the check at") {
		t.Fatalf("status hides the prompts still to send:\n%s", out)
	}
	for i := 2; i < 30 && len(tg.prompts()) < 5; i++ {
		f.checkAt(cfg, time.Duration(i)*time.Minute)
	}
	if n := len(tg.prompts()); n != 5 {
		t.Fatalf("slow checks sent %d of 5 notices", n)
	}
	bb.mu.Lock()
	bb.delay = 0
	bb.mu.Unlock()
	awayPermissionBudget = 30 * time.Second
	f.checkAt(cfg, 40*time.Minute)
	if out := f.statusText(t); strings.Contains(out, "your phone") {
		t.Fatalf("status still reports a gap:\n%s", out)
	}
}

func TestAPromptCutOffByASlowListIsReadFirstInTheNextCheck(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "2h")
	scalePermissionTimes(t, 11*time.Second, 10*time.Second)
	bb.mu.Lock()
	bb.delay = 600 * time.Millisecond
	bb.mu.Unlock()
	f.checkAt(cfg, time.Minute)
	if n := len(tg.prompts()); n != 0 {
		t.Fatalf("the list and the read fitted in one check: %d", n)
	}
	for i := 2; i < 12 && len(tg.prompts()) == 0; i++ {
		f.checkAt(cfg, time.Duration(i)*time.Minute)
	}
	if n := len(tg.prompts()); n != 1 {
		t.Fatalf("the next checks sent %d notices", n)
	}
}

func TestAnUnreadablePromptOrListIsShownAndHoldsBackNoOther(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	prompts := map[string]string{}
	broken := map[string]bool{}
	for i := range 5 {
		id := fmt.Sprintf("int_broken_%d", i)
		prompts[id], broken[id] = bbPrompt(id, "git status --short"), true
	}
	bb, tg, cfg := f.permissionSetup(t, prompts)
	bb.broken = broken
	f.afk(t, "--level", "routine", "--for", "2h")
	f.checkAt(cfg, time.Minute)
	if out := f.statusText(t); !strings.Contains(out, "example-loop: 5 permission prompts not sent to your phone") {
		t.Fatalf("status:\n%s", out)
	}
	bb.mu.Lock()
	bb.prompts["int_one"], bb.pending["int_one"] = bbPrompt("int_one", "git status --short"), true
	bb.mu.Unlock()
	f.checkAt(cfg, 2*time.Minute)
	if n := len(tg.prompts()); n != 1 {
		t.Fatalf("five unreadable prompts held back a readable one: %d notices", n)
	}
	bb.mu.Lock()
	bb.broken = map[string]bool{"list": true}
	bb.mu.Unlock()
	f.checkAt(cfg, 3*time.Minute)
	if out := f.statusText(t); !strings.Contains(out, "example-loop: BB did not list this loop's prompts") {
		t.Fatalf("status:\n%s", out)
	}
	bb.mu.Lock()
	bb.broken = nil
	bb.mu.Unlock()
	f.checkAt(cfg, 4*time.Minute)
	f.checkAt(cfg, 5*time.Minute)
	if out := f.statusText(t); strings.Contains(out, "your phone") || len(tg.prompts()) != 6 {
		t.Fatalf("after BB recovered: %d notices\n%s", len(tg.prompts()), out)
	}
}

func TestANoticeThatCertainlyFailedIsSentAgainLater(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "2h")
	restore := refuseTelegram(t)
	if warned := f.checkAt(cfg, time.Minute); !strings.Contains(warned, "did not reach Telegram") || strings.Contains(warned, "example-token") {
		t.Fatalf("warning = %q", warned)
	}
	restore()
	if out := f.statusText(t); !strings.Contains(out, "example-loop: a permission prompt did not reach your phone (1 try") || !strings.Contains(out, "it is sent again after") {
		t.Fatalf("status:\n%s", out)
	}
	f.checkAt(cfg, time.Minute+30*time.Second)
	if n := len(tg.prompts()); n != 0 {
		t.Fatalf("sent again without waiting: %d", n)
	}
	f.checkAt(cfg, 2*time.Minute)
	f.checkAt(cfg, time.Hour)
	sent := tg.prompts()
	if len(sent) != 1 || strings.Contains(sent[0].Text, "Sent again") {
		t.Fatalf("notices = %+v", sent)
	}
	if out := f.statusText(t); strings.Contains(out, "your phone") {
		t.Fatalf("status after delivery:\n%s", out)
	}
	if toast, _ := f.tap(sent[0].Data[0][0]); toast != "Allowed." || len(bb.answered()) != 1 {
		t.Fatalf("tap = %q %v", toast, bb.answered())
	}
}

func TestANoticeThatKeepsFailingStopsAndIsShown(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	_, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "12h")
	tg.setFault(func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"example"}`))
	})
	for m := 1; m <= 6*60; m++ {
		f.checkAt(cfg, time.Duration(m)*time.Minute)
	}
	if n := len(tg.prompts()); n != away.MaxNoticeTries {
		t.Fatalf("tried %d times", n)
	}
	if out := f.statusText(t); !strings.Contains(out, "did not reach your phone (6 tries") || !strings.Contains(out, "it is not sent again, so answer it in BB") {
		t.Fatalf("status:\n%s", out)
	}
	code, out, errs := f.cmd("away", "summary", "--json")
	if code != exitOK || !strings.Contains(out, `"forwardsFailed": 1`) {
		t.Fatalf("summary = %d %s %s", code, out, errs)
	}
	if _, out, _ := f.cmd("away", "summary"); !strings.Contains(out, "did not reach your phone (6 tries") {
		t.Fatalf("summary:\n%s", out)
	}
}

func TestTelegramsOwnWaitIsKept(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	prompts := onePrompt()
	prompts["int_two"] = bbPrompt("int_two", "npm test")
	_, tg, cfg := f.permissionSetup(t, prompts)
	f.afk(t, "--level", "routine", "--for", "2h")
	tg.setFault(func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"parameters":{"retry_after":600}}`))
	})
	f.checkAt(cfg, time.Minute)
	if n := len(tg.prompts()); n != 1 {
		t.Fatalf("%d sends after Telegram asked to wait", n)
	}
	tg.setFault(nil)
	f.checkAt(cfg, 10*time.Minute)
	if n := len(tg.prompts()); n != 2 {
		t.Fatalf("after nine minutes: %d sends, want the second prompt only", n)
	}
	f.checkAt(cfg, 11*time.Minute)
	if n := len(tg.prompts()); n != 3 {
		t.Fatalf("after ten minutes: %d sends", n)
	}
}

func TestAnUnconfirmedNoticeIsSentOnceMoreAndAnswersOnce(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "12h")
	tg.setFault(dropConnection)
	if warned := f.checkAt(cfg, time.Minute); !strings.Contains(warned, "may not have arrived") {
		t.Fatalf("warning = %q", warned)
	}
	if out := f.statusText(t); !strings.Contains(out, "example-loop: a permission prompt may not have reached your phone (1 try") {
		t.Fatalf("status:\n%s", out)
	}
	for m := 2; m <= 4*60; m++ {
		f.checkAt(cfg, time.Duration(m)*time.Minute)
	}
	sent := tg.prompts()
	if len(sent) != 2 || strings.Contains(sent[0].Text, "Sent again") || !strings.Contains(sent[1].Text, "Sent again: an earlier copy may have arrived") {
		t.Fatalf("notices = %+v", sent)
	}
	if fmt.Sprint(sent[0].Data) != fmt.Sprint(sent[1].Data) {
		t.Fatalf("the copies answer different prompts: %v %v", sent[0].Data, sent[1].Data)
	}
	if out := f.statusText(t); !strings.Contains(out, "may not have reached your phone (2 tries") || !strings.Contains(out, "answer it in BB") {
		t.Fatalf("status:\n%s", out)
	}
	tg.setFault(nil)
	first, _ := f.tap(sent[0].Data[0][0])
	second, _ := f.tap(sent[1].Data[0][0])
	deny, _ := f.tap(sent[1].Data[1][0])
	if first != "Allowed." || second != "Already answered." || deny != "Already answered." || len(bb.answered()) != 1 {
		t.Fatalf("taps = %q %q %q %v", first, second, deny, bb.answered())
	}
	if out := f.statusText(t); strings.Contains(out, "your phone") {
		t.Fatalf("status after the answer:\n%s", out)
	}
}

func TestAnAnsweredOrChangedPromptIsNotSentAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fakeBBPrompts)
		want   string
	}{
		"answered in BB": {func(b *fakeBBPrompts) { b.pending["int_one"] = false }, ""},
		"changed":        {func(b *fakeBBPrompts) { b.prompts["int_one"] = bbPrompt("int_one", "npm test") }, "a permission prompt changed before its notice was confirmed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			bb, tg, cfg := f.permissionSetup(t, onePrompt())
			f.afk(t, "--level", "routine", "--for", "2h")
			restore := refuseTelegram(t)
			f.checkAt(cfg, time.Minute)
			restore()
			bb.mu.Lock()
			tc.change(bb)
			bb.mu.Unlock()
			for m := 2; m < 90; m++ {
				f.checkAt(cfg, time.Duration(m)*time.Minute)
			}
			if n := len(tg.prompts()); n != 0 {
				t.Fatalf("sent %d", n)
			}
			out := f.statusText(t)
			if tc.want == "" && strings.Contains(out, "permission prompt") || !strings.Contains(out, tc.want) {
				t.Fatalf("status:\n%s", out)
			}
		})
	}
}

func TestPromptsOverTheCapAreShownWithoutBeingRead(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "2h")
	id := f.record(t).ID
	for i := range away.MaxPermissionAsks {
		if _, _, err := away.AskPermission(f.awayDir, away.PermissionEntry{Absence: id, Loop: "example-other", Thread: "thr_other", Harness: away.HarnessBB, Prompt: fmt.Sprintf("int_%d", i), Kind: "command", Class: 3, Details: "sha256:0"}, []byte("x"), awayT0); err != nil {
			t.Fatal(err)
		}
	}
	f.checkAt(cfg, time.Minute)
	if out := f.statusText(t); !strings.Contains(out, "example-loop: 1 permission prompt not sent to your phone, over the 24 an absence") {
		t.Fatalf("status:\n%s", out)
	}
	bb.mu.Lock()
	defer bb.mu.Unlock()
	if len(tg.prompts()) != 0 || len(bb.argv) != 1 {
		t.Fatalf("%d notices, bb calls %v", len(tg.prompts()), bb.argv)
	}
}

func TestAThreadWithALongHistoryStillSendsItsPrompt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	for i := range 150 {
		bb.pending[fmt.Sprintf("int_done_%d", i)] = false
	}
	f.afk(t, "--level", "routine", "--for", "2h")
	f.checkAt(cfg, time.Minute)
	if n := len(tg.prompts()); n != 1 {
		t.Fatalf("sent %d", n)
	}
}
