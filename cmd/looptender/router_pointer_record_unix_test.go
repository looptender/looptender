//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/pointer"
)

func TestTheRoutersFolderKeepsNoCopyOfTheSettings(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	dir, settings := shortRouterTestDir(t, "rrec-"), filepath.Join(t.TempDir(), "settings.json")
	const original = "{\n  \"env\": {\n    \"ANTHROPIC_API_KEY\": \"made-up-api-key\"\n  }\n}\n"
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	makeFrontCertificate(t, dir)
	router := func(args ...string) {
		t.Helper()
		if code, _, errs := runRouterCLI(t, append(args, "--dir", dir)...); code != exitOK {
			t.Fatalf("router %v: %d %s", args, code, errs)
		}
	}
	on := []string{"on", "--allow-unstarted", "--front-url", "https://127.0.0.1:43123", "--settings", settings}
	state := filepath.Join(dir, pointerStateFileName)
	asEarlier := func() {
		t.Helper()
		ps, err := readPointerState(dir)
		if err != nil || len(ps.Entries) != 1 {
			t.Fatalf("%v %+v", err, ps)
		}
		for path, e := range ps.Entries {
			e.Record.Original, e.Record.Written = []byte(original), e.Record.Pointed
			e.Record.Pointed, e.Record.OriginalDigest, e.Record.Inserted = "", "", nil
			ps.Entries[path] = e
		}
		if err := writePrivateJSON(state, ps); err != nil {
			t.Fatal(err)
		}
	}
	noCopy := func(what string) {
		t.Helper()
		b, err := os.ReadFile(state)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Entries map[string]struct{ Record pointer.Record }
		}
		if err := json.Unmarshal(b, &got); err != nil || strings.Contains(string(b), "made-up-api-key") || strings.Contains(string(b), `"original"`) {
			t.Fatalf("%s: %v %s", what, err, b)
		}
	}
	restored := func(what string) {
		t.Helper()
		if b, _ := os.ReadFile(settings); string(b) != original {
			t.Fatalf("%s: %s", what, b)
		}
	}

	router(on...)
	noCopy("after on")
	router("off")
	restored("after off")

	router(on...)
	asEarlier()
	router("off")
	restored("an earlier record, after off")
	noCopy("after off")

	router(on...)
	asEarlier()
	router(on...)
	noCopy("an earlier record, after on again")
	router("off")
	restored("an earlier record, after on again and off")
}
