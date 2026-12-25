package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
)

func TestPanelAccountQuotaReviewIsSingleUse(t *testing.T) {
	dir, e := accountFixture(t, "codex")
	reader := &dockReader{accountsDir: dir}
	c, err := newPanelChanges(context.Background(), "", reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.personSession = func(string) bool { return true }
	calls := 0
	c.quotaRun = func(context.Context, string, string, []string, string) ([]byte, error) {
		calls++
		return []byte(quotaResponse), nil
	}
	p := c.prepareAccountQuota("page", e.ID)
	if p.Preview == nil || calls != 0 {
		t.Fatal(p, calls)
	}
	if _, err := accounts.LoadQuota(dir); err != nil {
		t.Fatal(err)
	}
	result := c.confirmAccountQuota("page", e.ID, p.Preview.Form)
	if result.Result == nil || result.Result.Outcome != "done" || calls != 1 {
		t.Fatal(result, calls)
	}
	result = c.confirmAccountQuota("page", e.ID, p.Preview.Form)
	if result.Result == nil || result.Result.Outcome != "review_again" || calls != 1 {
		t.Fatal("replay read", result, calls)
	}
	p = c.prepareAccountQuota("page", e.ID)
	result = c.confirmAccountQuota("other-page", e.ID, p.Preview.Form)
	if result.Result.Outcome != "review_again" || calls != 1 {
		t.Fatal("session crossover")
	}
	result = c.confirmAccountQuota("page", e.ID, p.Preview.Form)
	if result.Result.Outcome != "review_again" || calls != 1 {
		t.Fatal("foreign use did not spend review")
	}
	p = c.prepareAccountQuota("page", e.ID)
	if err := accounts.Update(dir, func(f *accounts.File) error { f.Entries[0].Revision = strings.Repeat("b", 32); return nil }); err != nil {
		t.Fatal(err)
	}
	result = c.confirmAccountQuota("page", e.ID, p.Preview.Form)
	if result.Result == nil || result.Result.Outcome != "refused" || calls != 1 {
		t.Fatal("changed selection queried provider", result, calls)
	}
}

func TestPanelAccountQuotaExpiredAndChangedExecutable(t *testing.T) {
	for _, kind := range []string{"expired", "cli", "context"} {
		t.Run(kind, func(t *testing.T) {
			dir, e := accountFixture(t, "codex")
			now := time.Now().UTC()
			c, _ := newPanelChanges(context.Background(), "", &dockReader{accountsDir: dir}, now, func() time.Time { return now })
			calls := 0
			c.quotaRun = func(context.Context, string, string, []string, string) ([]byte, error) {
				calls++
				return []byte(quotaResponse), nil
			}
			p := c.prepareAccountQuota("session", e.ID)
			if p.Preview == nil {
				t.Fatal(p)
			}
			switch kind {
			case "expired":
				now = now.Add(panelHoldFormTTL)
			case "cli":
				_ = os.WriteFile(e.CLI, []byte("different executable"), 0700)
			case "context":
				c.quotaEnv = append(c.quotaEnv, "OPENAI_API_KEY=fictional-new-context")
			}
			r := c.confirmAccountQuota("session", e.ID, p.Preview.Form)
			if r.Result == nil || r.Result.Outcome == "done" || calls != 0 {
				t.Fatal(r, calls)
			}
		})
	}
}

func TestPanelAccountQuotaExposureFitsNativeConfirmation(t *testing.T) {
	if len(panelExposure) > 1024 {
		t.Fatal("native controls confirmation would refuse the authority statement")
	}
}

func TestPanelAccountByIDOrHandle(t *testing.T) {
	dir, e := accountFixture(t, "codex")
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	handle := f.Handle(e.ID)
	if handle == "" || handle == e.ID {
		t.Fatalf("handle %q", handle)
	}
	unknown := strings.Repeat("c", 32)
	for value, want := range map[string]string{handle: e.ID, e.ID: e.ID, unknown: unknown} {
		if got := panelAccountByIDOrHandle(dir, value); got != want {
			t.Errorf("%q resolved to %q, want %q", value, got, want)
		}
	}
	for value, want := range map[string]string{handle: handle, e.ID: handle, unknown: unknown} {
		if got := panelAccountHandle(dir, value); got != want {
			t.Errorf("%q opens Studio on %q, want %q", value, got, want)
		}
	}
	other, _ := accountFixture(t, "codex")
	if got := panelAccountByIDOrHandle(other, handle); got != handle {
		t.Errorf("another catalog resolved the handle to %q", got)
	}
	if got := panelAccountHandle(other, e.ID); got != e.ID {
		t.Errorf("another catalog gave the ID the handle %q", got)
	}
	r := dockReport{Accounts: func() *accounts.View { v := accounts.ReadView(dir, time.Now()); return &v }()}
	if l := buildPanelList(r).AccountQuotas; l == nil || len(l.Accounts) != 1 || l.Accounts[0].ID != handle {
		t.Errorf("panel list: %+v", l)
	}
}

func sharedLoginCatalog(t *testing.T) (dir string, first, second, alone accounts.Entry) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(root, "catalog")
	cli := filepath.Join(root, "fixture-cli")
	if err := os.WriteFile(cli, []byte("fictional stand-in"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Update(dir, func(f *accounts.File) error {
		now := time.Now().UTC()
		first = accounts.NewEntry(*f, accounts.Entry{Label: "example-codex-1", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: root}, "", now, os.Environ())
		f.Entries = append(f.Entries, first)
		second = accounts.NewEntry(*f, accounts.Entry{Label: "example-codex-2", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: root}, "", now, os.Environ())
		f.Entries = append(f.Entries, second)
		alone = accounts.NewEntry(*f, accounts.Entry{Label: "example-codex-3", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: root}, "", now, os.Environ())
		f.Entries = append(f.Entries, alone)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	shared := accounts.LoginFingerprint(f, "codex", "example-login@example.com")
	for _, id := range []string{first.ID, second.ID} {
		if err := accounts.RecordLogin(dir, id, shared, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	return dir, first, second, alone
}

func TestPanelAccountHandleIsTheRowStudioShows(t *testing.T) {
	dir, first, second, alone := sharedLoginCatalog(t)
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	logins, err := accounts.LoadLogins(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, a := range accountuse.SummarizeAll(f, accountuse.QuotaCache{Logins: logins}, nil, time.Now()).Accounts {
		rows[a.Handle] = true
	}
	if len(rows) != 2 {
		t.Fatalf("Studio rows %v, want one for the shared login and one for example-codex-3", rows)
	}
	row := f.Handle(first.ID)
	for value, want := range map[string]string{first.ID: row, second.ID: row, f.Handle(second.ID): row, alone.ID: f.Handle(alone.ID)} {
		got := panelAccountHandle(dir, value)
		if got != want || !rows[got] {
			t.Errorf("%q opens Studio on %q, want the row %q", value, got, want)
		}
		if got := panelOpeningTarget("/s/x/", "a"+value, dir); got != "/s/x/studio/accounts?account="+want {
			t.Errorf("an older command's key for %q opens %q, want the row %q", value, got, want)
		}
	}
}

func TestSavedStudioAccountAddress(t *testing.T) {
	dir, first, second, alone := sharedLoginCatalog(t)
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	w, d := newStudioWorld(t, "")
	d.accountsDir = dir
	selected := regexp.MustCompile(`<tr [^>]*data-account-id="([^"]*)"[^>]*data-account-selected`)
	const missing = "No such account. Showing all accounts."
	open := func(query string) (string, []string) {
		t.Helper()
		rec := w.request(http.MethodGet, "studio/"+query, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", query, rec.Code)
		}
		ids := []string{}
		for _, m := range selected.FindAllStringSubmatch(rec.Body.String(), -1) {
			ids = append(ids, m[1])
		}
		return rec.Body.String(), ids
	}
	pages := []string{"accounts?account=", "board?view=accounts&account="}
	for _, page := range pages {
		for handle, row := range map[string]string{
			f.Handle(first.ID):  f.Handle(first.ID),
			f.Handle(second.ID): f.Handle(first.ID),
			f.Handle(alone.ID):  f.Handle(alone.ID),
		} {
			body, ids := open(page + handle)
			if !slices.Equal(ids, []string{row}) || strings.Contains(body, missing) {
				t.Errorf("%s%s marks %q, want the row %q and no missing notice", page, handle, ids, row)
			}
		}
		if body, ids := open(page); len(ids) != 0 || strings.Contains(body, missing) {
			t.Errorf("%s without an account marks %q", page, ids)
		}
	}

	if err := accounts.Update(dir, func(f *accounts.File) error {
		f.Entries = slices.DeleteFunc(f.Entries, func(e accounts.Entry) bool { return e.ID == alone.ID })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.h.studio.forget()
	for _, page := range pages {
		for _, handle := range []string{f.Handle(alone.ID), strings.Repeat("c", 32), "%3Cb%3E"} {
			body, ids := open(page + handle)
			if len(ids) != 0 || !strings.Contains(body, missing) || !strings.Contains(body, `data-account-id="`+f.Handle(first.ID)+`"`) {
				t.Errorf("%s%s marks %q, want the missing notice above the other accounts", page, handle, ids)
			}
		}
	}
}
