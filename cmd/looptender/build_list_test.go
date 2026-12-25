package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func buildListFixture(t *testing.T) (studioClassicParityFixture, string) {
	t.Helper()
	isolateRoutePlanEnv(t)
	previous := version
	version = "v0.5.0"
	t.Cleanup(func() { version = previous })
	fx := setupStudioClassicParityFixture(t)
	cfg, err := config.Load(fx.headlessStdCfg)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	st.LastCheck.Version = "v0.4.0"
	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		t.Fatal(err)
	}
	panelDir := filepath.Join(fx.root, "panel")
	if err := os.MkdirAll(panelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	recordClient(panelDir, "bb-plugin", bundledPluginVersion, time.Now())
	reader := fx.w.h.studio.reader
	reader.versions, reader.panelDir = true, panelDir
	reader.now = time.Now
	return fx, panelDir
}

func runBuildList(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(context.Background(), append([]string{"build", "list"}, args...), &out, &errs)
	return code, out.String(), errs.String()
}

func TestBuildListMatchesTheClassicVersionsPage(t *testing.T) {
	fx, panelDir := buildListFixture(t)
	classic := fx.w.dockPage(http.MethodGet, dockAPIPath, "", nil)
	var page dockReport
	if classic.Code != http.StatusOK || json.Unmarshal(classic.Body.Bytes(), &page) != nil || page.Versions == nil {
		t.Fatalf("classic Versions unavailable: %d", classic.Code)
	}
	before := snapshotTree(t, fx.root)
	code, raw, errs := runBuildList(t, "--json", "--offline", "--directory", fx.regDir, "--panel-directory", panelDir)
	var got buildListOut
	if code != exitOK || errs != "" || json.Unmarshal([]byte(raw), &got) != nil {
		t.Fatalf("build list: %d %s %s", code, raw, errs)
	}
	if before != snapshotTree(t, fx.root) {
		t.Error("build list changed fixture files")
	}
	if got.Registry != "available" || !got.Complete || got.Builds.Newest != page.Versions.Newest || got.Builds.Behind != page.Versions.Behind || got.Builds.Clients != "available" {
		t.Fatalf("command %+v, classic %+v", got, page.Versions)
	}
	if !slices.Equal(got.Builds.Unrecorded, page.Versions.Unrecorded) || len(got.Builds.Unrecorded) != 3 {
		t.Errorf("unrecorded: command %+v, classic %+v", got.Builds.Unrecorded, page.Versions.Unrecorded)
	}
	if len(got.Builds.Rows) != len(page.Versions.Rows) {
		t.Fatalf("%d rows, classic has %d", len(got.Builds.Rows), len(page.Versions.Rows))
	}
	older := false
	for i, row := range got.Builds.Rows {
		want := page.Versions.Rows[i]
		if row.Availability != want.Availability || row.Label != want.Label || row.Key != want.Key {
			t.Errorf("row %d: command %+v, classic %+v", i, row, want)
		}
		if strings.Contains(strings.ToLower(row.Title+row.Text+row.Update), "this panel") {
			t.Errorf("row %d speaks of a panel: %+v", i, row)
		}
		older = older || row.Key == fx.headlessStdKey && row.Label == "v0.4.0" && row.Availability == "older"
	}
	if !older {
		t.Errorf("the loop checked by v0.4.0 is not listed as older: %+v", got.Builds.Rows)
	}
}

func TestBuildListTextAndRefusals(t *testing.T) {
	fx, panelDir := buildListFixture(t)
	t.Setenv("BB_THREAD_ID", "thr_example_reader")
	code, out, errs := runBuildList(t, "--offline", "--directory", fx.regDir, "--panel-directory", panelDir)
	for _, phrase := range []string{
		"This command: looptender v0.5.0",
		"last check: looptender v0.4.0, older than",
		"BB plugin: BB plugin " + bundledPluginVersion,
		"No build recorded for the last check of: ",
	} {
		if !strings.Contains(out, phrase) {
			t.Errorf("missing %q in %s", phrase, out)
		}
	}
	if code != exitOK || errs != "" || strings.Contains(out, fx.root) {
		t.Errorf("%d %q %q", code, out, errs)
	}
	for _, args := range [][]string{{"extra"}, {"--loop", "example-bb-own"}} {
		if code, _, _ := runBuildList(t, args...); code != exitUsage {
			t.Errorf("%v exited %d", args, code)
		}
	}
	if err := os.WriteFile(filepath.Join(panelDir, clientsName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runBuildList(t, "--offline", "--directory", fx.regDir, "--panel-directory", panelDir); code != exitOK || !strings.Contains(out, "reports of the BB plugin and the macOS menu could not be read") {
		t.Errorf("damaged reports: %d %s", code, out)
	}
	broken := filepath.Join(fx.root, "broken")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "registry.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runBuildList(t, "--offline", "--directory", broken, "--panel-directory", panelDir); code != exitFailed || !strings.Contains(out, "registry could not be read") || strings.Contains(out, "All on") {
		t.Errorf("damaged registry: %d %s", code, out)
	}
}
