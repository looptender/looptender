package main

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestTheReportListsAccountsInTheSavedDisplayOrder(t *testing.T) {
	dir, ids := orderCatalog(t, 3)
	if _, err := accounts.SetOrder(dir, []string{ids[2], ids[1]}); err != nil {
		t.Fatal(err)
	}
	reader := &dockReader{accountsDir: dir, directory: t.TempDir(), refresh: 15 * time.Second, now: time.Now}
	rep := reader.read(context.Background(), false)
	if rep.Accounts == nil || len(rep.Accounts.Cards) != 3 || rep.Accounts.Cards[0].ID != ids[2] || rep.Accounts.Cards[1].ID != ids[1] || rep.Accounts.Cards[2].ID != ids[0] {
		t.Fatalf("cards not in display order: %+v", rep.Accounts)
	}
}
