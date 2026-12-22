//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func (s studioAwayWorld) servedSummary(t *testing.T, identifiers bool) (away.Summary, map[string]any, string) {
	t.Helper()
	path := studioAwayPath
	if identifiers {
		path += "?identifiers=1"
	}
	rec := s.w.request(http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET away = %d %s", rec.Code, rec.Body.String())
	}
	var doc studioAwayDoc
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	fields, ok := raw["summary"].(map[string]any)
	if !ok {
		t.Fatalf("no summary: %s", rec.Body.String())
	}
	known := maps.Clone(fields)
	delete(known, "permissionNotices")
	delete(known, "permissionNoticesOmitted")
	raw["summary"] = known
	rest, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "awayDoc", rest)
	return *doc.Summary, fields, rec.Body.String()
}

func (s studioAwayWorld) askExample(t *testing.T, prompt string, at time.Time) away.PermissionEntry {
	t.Helper()
	asked, _, err := away.AskPermission(s.awayDir, away.PermissionEntry{Absence: s.record(t).ID, Loop: "example-loop", Thread: "thr_example", Harness: away.HarnessBB, Prompt: prompt, Kind: "command", Class: 3, Details: "sha256:0"}, []byte("git status --short"), at)
	if err != nil {
		t.Fatal(err)
	}
	return asked
}

func (s studioAwayWorld) settleExample(t *testing.T, prompt, event string, at time.Time) away.PermissionEntry {
	t.Helper()
	asked := s.askExample(t, prompt, at)
	if err := away.SettleNotice(s.awayDir, asked, event, time.Time{}, at); err != nil {
		t.Fatal(err)
	}
	return asked
}

func TestStudioAwayServesPermissionNoticesForACurrentAndAnEndedAbsence(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t, "--level", "routine", "--for", "4h")
	if _, fields, _ := s.servedSummary(t, true); fields["permissionNotices"] != nil || fields["permissionNoticesOmitted"] != nil {
		t.Fatalf("an absence with nothing undelivered = %v", fields)
	}
	at := awayT0.Add(time.Minute)
	s.settleExample(t, "int_sent", away.NoticeSent, at)
	s.settleExample(t, "int_failed", away.NoticeFailed, at)
	unknown := s.settleExample(t, "int_unknown", away.NoticeUnknown, at)
	if err := away.SettleNotice(s.awayDir, unknown, away.NoticeUnknown, time.Time{}, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.settleExample(t, "int_changed", away.NoticeChanged, at)
	if err := away.SetPermissionGap(s.awayDir, s.record(t).ID, away.PermissionGap{Loop: "example-loop", Thread: "thr_example", Waiting: 2, Capped: 1, Unlisted: true, Since: at, At: at}); err != nil {
		t.Fatal(err)
	}
	awayNow = func() time.Time { return awayT0.Add(3 * time.Minute) }

	stamp := func(at time.Time) string { return at.Format(time.RFC3339) }
	row := func(state string, more map[string]any) map[string]any {
		out := map[string]any{"loop": "example-loop", "state": state, "lastAt": stamp(at)}
		maps.Copy(out, more)
		return out
	}
	failed := row("notice_failed", map[string]any{"tries": 1.0, "prompts": 1.0, "retryAt": stamp(at.Add(time.Minute))})
	want := []any{
		failed,
		row("notice_unknown", map[string]any{"tries": 1.0, "prompts": 1.0, "lastAt": stamp(at.Add(time.Minute))}),
		row("notice_changed", map[string]any{"tries": 1.0, "prompts": 1.0}),
		row("prompts_unread", nil),
		row("not_sent_yet", map[string]any{"prompts": 2.0}),
		row("over_the_cap", map[string]any{"prompts": 1.0}),
	}
	sum, fields, _ := s.servedSummary(t, true)
	if !sum.Ongoing || !reflect.DeepEqual(fields["permissionNotices"], want) || sum.ForwardsFailed != 2 || !sum.ForwardFailedAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("while away: failed %d, notices %v", sum.ForwardsFailed, fields["permissionNotices"])
	}

	if code, _, errs := s.cmd("back"); code != exitOK {
		t.Fatalf("back = %d %s", code, errs)
	}
	delete(failed, "retryAt")
	sum, fields, _ = s.servedSummary(t, true)
	if sum.Ongoing || !reflect.DeepEqual(fields["permissionNotices"], want) || sum.ForwardsFailed != 3 {
		t.Fatalf("after the return: failed %d, notices %v", sum.ForwardsFailed, fields["permissionNotices"])
	}
}

func TestStudioAwayPermissionNoticesNameOnlyTheLoop(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	_, _, cfg := s.permissionSetup(t, onePrompt())
	s.afk(t, "--level", "routine", "--for", "2h")
	restore := refuseTelegram(t)
	s.checkAt(cfg, time.Minute)
	restore()
	notices, err := away.PermissionNotices(s.awayDir, s.record(t).ID, awayNow())
	if err != nil || len(notices) != 1 {
		t.Fatalf("notices = %+v %v", notices, err)
	}
	asked := notices[0].Asked
	for _, identifiers := range []bool{false, true} {
		sum, _, raw := s.servedSummary(t, identifiers)
		if len(sum.PermissionNotices) != 1 || len(sum.Sends) != 1 || sum.PermissionNotices[0].Loop != sum.Sends[0].Loop {
			t.Fatalf("identifiers %v: %s", identifiers, raw)
		}
		for _, secret := range []string{"git status", "int_one", asked.Thread, asked.Ref, asked.Details} {
			if secret == "" || strings.Contains(raw, secret) {
				t.Fatalf("identifiers %v: served %q: %s", identifiers, secret, raw)
			}
		}
	}
}

func TestStudioAwaySaysThePermissionRecordsCouldNotBeRead(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t)
	if err := os.Mkdir(filepath.Join(s.awayDir, "permissions.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum, fields, _ := s.servedSummary(t, true)
	if want := []any{map[string]any{"state": "records_unread"}}; !reflect.DeepEqual(fields["permissionNotices"], want) || sum.ForwardsFailed != 0 {
		t.Fatalf("notices = %v", fields["permissionNotices"])
	}
}

func TestStudioAwayCutsPermissionNoticesAndCountsTheRest(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t, "--level", "routine", "--for", "2h")
	s.settleExample(t, "int_changed", away.NoticeChanged, awayT0)
	id := s.record(t).ID
	gap := func(i int) {
		at := awayT0.Add(time.Duration(i) * time.Second)
		if err := away.SetPermissionGap(s.awayDir, id, away.PermissionGap{Loop: fmt.Sprintf("example-%d", i), Thread: fmt.Sprintf("thr_%d", i), Waiting: 1, Since: at, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 49 {
		gap(i)
	}
	if sum, fields, _ := s.servedSummary(t, true); len(sum.PermissionNotices) != 50 || fields["permissionNoticesOmitted"] != nil {
		t.Fatalf("50 entries: %d listed, omitted %v", len(sum.PermissionNotices), fields["permissionNoticesOmitted"])
	}
	gap(49)
	gap(50)
	sum, _, _ := s.servedSummary(t, true)
	if len(sum.PermissionNotices) != 50 || sum.PermissionNoticesOmitted != 2 || sum.Truncated {
		t.Fatalf("52 entries: %d listed, %d omitted, truncated %v", len(sum.PermissionNotices), sum.PermissionNoticesOmitted, sum.Truncated)
	}
	if sum.PermissionNotices[0].State != away.NoticeChanged || sum.PermissionNotices[1].Loop != "example-50" || slices.ContainsFunc(sum.PermissionNotices, func(r away.PermissionRow) bool { return r.Loop == "example-0" }) {
		t.Fatalf("kept = %+v", sum.PermissionNotices)
	}
	if _, out, _ := s.cmd("away", "summary"); !strings.Contains(out, "2 more permission prompt lines are not listed") {
		t.Fatalf("summary:\n%s", out)
	}
}
