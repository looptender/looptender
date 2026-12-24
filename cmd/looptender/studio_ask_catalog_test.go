package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/testpath"
)

func TestStudioAskSettingsReadTheDefaultAccountsCatalog(t *testing.T) {
	root := t.TempDir()
	accountsDir, _ := isolateAccountUseTestUserDir(t, root)
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	add := []accounts.Entry{
		{Label: "Example A", Provider: "claude-code", Mode: "inherited", CLI: testpath.Abs("/example/bin/claude"), Workdir: testpath.Abs("/example/work")},
		{Label: "Example B", Provider: "claude-code", Mode: "inherited", CLI: testpath.Abs("/example/bin/claude"), Workdir: testpath.Abs("/example/work")},
		{Label: "Example C", Provider: "codex", Mode: "inherited", CLI: testpath.Abs("/example/bin/codex"), Workdir: testpath.Abs("/example/work")},
	}
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		for _, e := range add {
			f.Entries = append(f.Entries, accounts.NewEntry(*f, e, "test", now, nil))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w, _ := newStudioWorld(t, "")
	w.session, _ = w.h.state.newSessionFor(true)
	a := &studioAsk{accountsDir: ""}
	a.resolve = a.account
	a.svc = ask.NewService(filepath.Join(root, "ask"), ask.Engines{"claude-code": studioAskStub{}}, studioAskReader{api: w.h.studio}, a.resolve, "/example/looptender", func() time.Time { return now })
	w.h.studio.ask = a

	rec := w.request(http.MethodGet, studioAskPrefix+"settings", "", nil)
	var got studioAskSettings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	supported := 0
	for _, c := range got.Choices {
		if c.Supported {
			supported++
		}
	}
	if len(got.Choices) != 3 || supported != 2 || got.Suggested == nil {
		t.Fatalf("choices = %+v suggested = %+v", got.Choices, got.Suggested)
	}
	if acct, err := a.resolve(got.Suggested.Account); err != nil || acct.Provider != "claude-code" {
		t.Fatalf("resolve suggested = %+v, %v", acct, err)
	}
}

func TestStudioAskSettingsSayWhenTheCatalogCannotBeRead(t *testing.T) {
	root := t.TempDir()
	accountsDir, _ := isolateAccountUseTestUserDir(t, root)
	if err := os.WriteFile(filepath.Join(accountsDir, accounts.FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, _ := newStudioWorld(t, "")
	w.session, _ = w.h.state.newSessionFor(true)
	a := &studioAsk{}
	a.resolve = a.account
	a.svc = ask.NewService(filepath.Join(root, "ask"), ask.Engines{"claude-code": studioAskStub{}}, studioAskReader{api: w.h.studio}, a.resolve, "/example/looptender", time.Now)
	w.h.studio.ask = a

	rec := w.request(http.MethodGet, studioAskPrefix+"settings", "", nil)
	var got struct {
		Error string `json:"error"`
	}
	if rec.Code != http.StatusInternalServerError || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Error == "" {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
}
