package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/registry"
)

type removalAPI struct {
	world                                 studioWorld
	private                               []string
	prefix, prepare, confirm, action, key string
}

type removalEvidence struct {
	title   string
	lines   []dockText
	expires time.Time
	catalog []byte
}

func TestMatchedCatalogRemoval(t *testing.T) {
	for _, mode := range []string{"referenced", "empty", "incomplete", "busy", "expired", "drift"} {
		t.Run(mode, func(t *testing.T) {
			compareCatalogRemoval(t, mode)
		})
	}
}

func (api removalAPI) sessionForm(t *testing.T) string {
	t.Helper()
	if api.action == panelAccountRemoveAction {
		var served dockServed
		rec := api.world.request(http.MethodGet, dockServerPath, "", nil)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &served) != nil || served.Changes != "on" || !served.AccountRemove || served.Form == "" {
			t.Fatal("classic removal unavailable")
		}
		return served.Form
	}
	var info studioInfo
	rec := api.world.request(http.MethodGet, studioAPIPrefix, "", nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Changes != "all" || !info.Person || info.Form == "" {
		t.Fatal("Studio removal unavailable")
	}
	return info.Form
}

func (api removalAPI) post(t *testing.T, step, body, form string, code int) panelChangeReply {
	t.Helper()
	rec := api.world.request(http.MethodPost, api.prefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	if rec.Code != code {
		t.Fatalf("%s status %d, want %d", step, rec.Code, code)
	}
	for _, private := range api.private {
		quoted, err := json.Marshal(private)
		if err != nil || bytes.Contains(rec.Body.Bytes(), quoted[1:len(quoted)-1]) || strings.Contains(rec.Body.String(), private) {
			t.Fatalf("private fixture detail in %s reply", step)
		}
	}
	var reply panelChangeReply
	if code != http.StatusOK {
		return reply
	}
	if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.SchemaVersion != 1 ||
		(reply.Preview != nil) != (step == "prepare") || (reply.Result != nil) != (step == "confirm") {
		t.Fatalf("invalid %s reply", step)
	}
	return reply
}

func (api removalAPI) preview(t *testing.T, form, warning string, now time.Time) *panelPreview {
	t.Helper()
	got := api.post(t, "prepare", api.prepare, form, http.StatusOK)
	p := got.Preview
	if p.Form == "" || p.Lost == "" || p.Refused == "" || p.Action != api.action || p.Key != api.key || p.Confirm != "Remove from catalog" || !strings.Contains(p.Title, "codex-b") || !p.ExpiresAt.After(now) {
		t.Fatal("unexpected removal review")
	}
	lines := strings.Join(reviewTexts(p.Lines), "\n")
	for _, want := range []string{warning, "accounts.json", "untouched", "Codex", "codex-b"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("review missing %q", want)
		}
	}
	if strings.Contains(lines, "not every registered loop") && strings.Contains(lines, "No registered loop") {
		t.Fatal("incomplete scan claimed no references")
	}
	return p
}

func (api removalAPI) confirmReview(t *testing.T, p *panelPreview, outcome string) *panelResult {
	t.Helper()
	r := api.post(t, "confirm", api.confirm, p.Form, http.StatusOK).Result
	if strings.TrimSpace(r.Text) == "" || r.Outcome != outcome || r.Retry != (outcome != "done") {
		t.Fatalf("want %s, got %+v", outcome, r)
	}
	return r
}

func compareCatalogRemoval(t *testing.T, mode string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	w, dir, routes, survivor, handle, cfg := setupStudioAccountsFixture(t, true, true)
	put := func(name string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(name, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg := filepath.Join(w.h.changes.registry, registry.FileName)
	warning := "loop example-follower, route codex-headless"
	switch mode {
	case "empty":
		put(reg, []byte(`{"schemaVersion":1,"entries":[]}`))
		warning = "No registered loop on this device references"
	case "incomplete":
		put(reg, []byte("{"))
		warning = "not every registered loop could be read"
	}

	catalog := filepath.Join(dir, accounts.FileName)
	seed := mustRead(t, catalog)
	original, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := original.ByHandle(handle)
	entry := accounts.Find(&original, id)
	if !ok || entry == nil || entry.Label != "codex-b" || len(original.Entries) != 2 || original.Handle(original.Entries[0].ID) != survivor || survivor == handle {
		t.Fatal("invalid catalog seed")
	}
	sentinel := filepath.Join(entry.Directory, "example.txt")
	put(sentinel, []byte("fictional-preserved-file"))
	unchanged := map[string][]byte{}
	for _, path := range []string{reg, routes, cfg, sentinel} {
		unchanged[path] = mustRead(t, path)
	}
	checkCompanions := func() {
		t.Helper()
		for path, data := range unchanged {
			if !bytes.Equal(mustRead(t, path), data) {
				t.Fatalf("%s changed", filepath.Base(path))
			}
		}
	}
	check := func(expected []byte) {
		t.Helper()
		if !bytes.Equal(mustRead(t, catalog), expected) {
			t.Fatal("unexpected catalog change")
		}
		checkCompanions()
	}
	run := func(api removalAPI) removalEvidence {
		t.Helper()
		t.Logf("testing %s", api.action)
		now := dockNow
		w.h.changes.now = func() time.Time { return now }
		api.world = w
		api.private = []string{dir, entry.Directory, entry.Workdir, entry.CLI, "fictional-preserved-file"}
		form := api.sessionForm(t)
		api.post(t, "prepare", api.prepare, "wrong", http.StatusForbidden)
		check(seed)
		p := api.preview(t, form, warning, now)
		check(seed)
		evidence := removalEvidence{title: p.Title, lines: p.Lines, expires: p.ExpiresAt}
		prior := seed
		switch mode {
		case "busy":
			func() {
				guard, err := accounts.CheckGuard(dir, id)
				if err != nil {
					t.Fatal(err)
				}
				defer guard.Release()
				if !strings.Contains(api.confirmReview(t, p, "refused").Text, "running") {
					t.Fatal("missing busy explanation")
				}
			}()
		case "expired":
			now = p.ExpiresAt
			api.confirmReview(t, p, "review_again")
		case "drift":
			if err := accounts.Update(dir, func(f *accounts.File) error {
				e := accounts.Find(f, id)
				*e = accounts.Revise(*f, *e, *e, "person", now, []string{"HOME=/example"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			prior = mustRead(t, catalog)
			if bytes.Equal(seed, prior) || !strings.Contains(api.confirmReview(t, p, "refused").Text, "changed since this review") {
				t.Fatal("revision change was not reported")
			}
		}
		if mode == "busy" || mode == "expired" || mode == "drift" {
			check(prior)
			p = api.preview(t, form, warning, now)
			check(prior)
		}
		done := api.confirmReview(t, p, "done")
		if !strings.Contains(done.Text, "codex-b") || strings.Contains(done.Text, "Existing loop routes") != (mode != "empty" && mode != "incomplete") {
			t.Fatalf("unexpected confirmation: %q", done.Text)
		}
		after, err := accounts.Load(dir)
		if err != nil || len(after.Entries) != 1 || !reflect.DeepEqual(after.Entries[0], original.Entries[0]) || after.Handle(after.Entries[0].ID) != survivor || accounts.Find(&after, id) != nil {
			t.Fatal("wrong survivor")
		}
		evidence.catalog = mustRead(t, catalog)
		checkCompanions()
		api.confirmReview(t, p, "review_again")
		check(evidence.catalog)
		return evidence
	}

	classic := run(removalAPI{
		prefix: panelAccountRemovePrefix + id + "/", action: panelAccountRemoveAction, key: id,
		prepare: `{"action":"remove_account"}`, confirm: `{"action":"remove_account"}`,
	})
	put(catalog, seed)
	w.h.changes.reader.forget()
	check(seed)
	studio := run(removalAPI{
		prefix: studioAccountsPrefix, action: studioActionAccountRemove, key: handle,
		prepare: fmt.Sprintf(`{"action":"remove","account":%q}`, handle), confirm: `{"action":"remove"}`,
	})
	if classic.title != studio.title || !classic.expires.Equal(studio.expires) || !reflect.DeepEqual(classic.lines, studio.lines) {
		t.Fatal("classic and Studio reviews differ")
	}
	if !bytes.Equal(classic.catalog, studio.catalog) {
		t.Fatal("classic and Studio saved different catalogs")
	}
}
