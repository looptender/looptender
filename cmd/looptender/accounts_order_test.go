package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func orderCatalog(t *testing.T, n int) (string, []string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "catalog")
	var ids []string
	err = accounts.Update(dir, func(f *accounts.File) error {
		for i := 0; i < n; i++ {
			e := accounts.NewEntry(*f, accounts.Entry{Label: "Example " + string(rune('A'+i)), Provider: "codex", Mode: "inherited", CLI: filepath.Join(root, "cli"), Workdir: root}, "thr_example_owner", time.Now().UTC(), os.Environ())
			f.Entries = append(f.Entries, e)
			ids = append(ids, e.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir, ids
}

func TestAccountsOrderCommand(t *testing.T) {
	dir, ids := orderCatalog(t, 3)
	run := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := accountsCommand(env{context.Background(), &out, &errs}, append([]string{"order", "--directory", dir}, args...), accountExec)
		return code, out.String(), errs.String()
	}
	before, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if code, out, _ := run(); code != exitOK || !strings.Contains(out, "No order is saved") || !strings.Contains(out, accountOrderNote) {
		t.Fatalf("show: %d %q", code, out)
	}
	if code, _, errs := run("--set", ids[2]+","+ids[0]); code != exitOK {
		t.Fatalf("set: %d %s", code, errs)
	}
	if code, _, errs := run("--id", ids[1], "--move", "first"); code != exitOK {
		t.Fatalf("move: %d %s", code, errs)
	}
	code, out, _ := run("--json")
	var got struct {
		Saved    bool `json:"saved"`
		Accounts []struct {
			ID string `json:"id"`
		} `json:"accounts"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &got) != nil || !got.Saved {
		t.Fatalf("json: %d %q", code, out)
	}
	var shown []string
	for _, a := range got.Accounts {
		shown = append(shown, a.ID)
	}
	if want := []string{ids[1], ids[2], ids[0]}; !slices.Equal(shown, want) {
		t.Fatalf("order = %v, want %v", shown, want)
	}
	after, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if !bytes.Equal(before, after) {
		t.Fatal("the order command rewrote the catalog")
	}
	for _, bad := range [][]string{{"--set", ids[0] + "," + ids[0]}, {"--set", "nonsense"}, {"--move", "up"}, {"--id", ids[0], "--move", "sideways"}, {"--reset", "--set", ids[0]}, {"--label", "x"}} {
		if code, _, _ := run(bad...); code == exitOK {
			t.Errorf("%v was accepted", bad)
		}
	}
	if code, _, _ := run("--reset"); code != exitOK {
		t.Fatal("reset failed")
	}
	if saved, err := accounts.LoadOrder(dir); err != nil || saved != nil {
		t.Fatalf("after reset: %v %v", saved, err)
	}
}

func TestPanelAccountOrderSavesDisplayOrderOnly(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	dir, ids := orderCatalog(t, 3)
	reader := &dockReader{accountsDir: dir, directory: t.TempDir(), refresh: 15 * time.Second, now: time.Now}
	c, err := newPanelChanges(context.Background(), "", reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.personSession = func(string) bool { return true } // a session a person opened
	s, err := newPanelState(54321, 5*time.Minute, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.newSession()
	if err != nil {
		t.Fatal(err)
	}
	h := &panelHandler{state: s, guard: newDockGuard(54321), page: newDockServer(54321, s, reader), changes: c}
	w := httptest.NewRecorder()
	h.served(w)(session)
	var served dockServed
	if err := json.Unmarshal(w.Body.Bytes(), &served); err != nil || !served.AccountOrder {
		t.Fatalf("accountOrder not advertised: %s", w.Body.String())
	}
	before, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
	post := func(kind, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, s.base()+s.pagePath()+panelAccountOrderPrefix, strings.NewReader(body))
		req.Header.Set("Origin", s.base())
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		req.Header.Set(panelFormHeader, c.prepareValue(session))
		req.AddCookie(&http.Cookie{Name: panelCookieName, Value: session})
		if kind == "csrf" {
			req.Header.Set(panelFormHeader, "wrong")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	good := `{"action":"account_order","ids":["` + ids[2] + `","` + ids[1] + `"]}`
	for kind, body := range map[string]string{
		"csrf":    good,
		"action":  `{"action":"account_check","ids":["` + ids[0] + `"]}`,
		"extra":   `{"action":"account_order","ids":["` + ids[0] + `"],"lanes":true}`,
		"empty":   `{"action":"account_order","ids":[]}`,
		"pattern": `{"action":"account_order","ids":["../x"]}`,
	} {
		if w := post(kind, body); w.Code == http.StatusOK {
			t.Errorf("%s accepted: %s", kind, w.Body.String())
		}
	}
	w = post("valid", good)
	var reply panelChangeReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" || !strings.Contains(reply.Result.Text, "route order") {
		t.Fatalf("valid: %d %s", w.Code, w.Body.String())
	}
	if saved, _ := accounts.LoadOrder(dir); !slices.Equal(saved, []string{ids[2], ids[1], ids[0]}) {
		t.Fatalf("saved = %v", saved)
	}
	after, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if !bytes.Equal(before, after) {
		t.Fatal("saving the display order rewrote the catalog")
	}
	rep := reader.read(context.Background(), false)
	if rep.Accounts == nil || len(rep.Accounts.Cards) != 3 || rep.Accounts.Cards[0].ID != ids[2] || rep.Accounts.Cards[1].ID != ids[1] {
		t.Fatalf("panel cards not in display order: %+v", rep.Accounts)
	}
	// Removed after the page read it: the reply asks for a new read.
	if _, err := accounts.Remove(dir, ids[0], ""); err != nil {
		t.Fatal(err)
	}
	w = post("valid", `{"action":"account_order","ids":["`+ids[0]+`"]}`)
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "review_again" {
		t.Fatalf("stale: %s", w.Body.String())
	}
	c.controlsOnly = true
	if w := post("valid", good); w.Code != http.StatusForbidden {
		t.Fatalf("controls-only panel saved an order: %d", w.Code)
	}
}
