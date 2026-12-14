package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const routeProfileInitList = `version: 1
routes:
  - {id: claude-first, provider: claude-code, model: example-large, group: claude-large, enter: headless}
  - {id: codex-second, provider: codex, model: example-codex, group: codex-second, enter: headless}
`

const routeProfileInitProfile = "profiles:\n  codex-only: [codex-second]\n"

func newRouteProfilePredecessor(t *testing.T) (f setupFixture, list, predecessor string) {
	t.Helper()
	f = newSetupFixture(t)
	list = filepath.Join(f.root, "user", config.RoutesFileName)
	t.Setenv(config.RoutesFileEnv, list)
	if err := os.Mkdir(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte(routeProfileInitList+routeProfileInitProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.run(t, append(f.args(), "--routes", "standard"), ""); code != 0 {
		t.Fatalf("predecessor: %d %s", code, errOut)
	}
	predecessor = filepath.Join(f.destination, config.FileName)
	raw, err := os.ReadFile(predecessor)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "routes: standard\n", "routes: standard\n    route_profile: codex-only\n", 1)
	if err := os.WriteFile(predecessor, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg := loadRouteProfileConfig(t, predecessor); strings.Join(candidateIDs(cfg.FallbackSet), ",") != "codex-second" {
		t.Fatalf("predecessor routes: %v", candidateIDs(cfg.FallbackSet))
	}
	return f, list, predecessor
}

func loadRouteProfileConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func successorArgs(f setupFixture, name, predecessor string, extra ...string) []string {
	args := append(f.args(), "--name", name, "--directory", filepath.Join(f.root, name), "--succeeds", predecessor)
	return append(args, extra...)
}

func TestRouteProfileIsCarriedToTheSuccessor(t *testing.T) {
	f, list, predecessor := newRouteProfilePredecessor(t)
	code, out, errOut := f.run(t, successorArgs(f, "example-next", predecessor, "--routes", "standard"), "")
	if code != 0 || !strings.Contains(out, "Route profile: codex-only, carried over from loop example-loop") {
		t.Fatalf("successor: %d %s %s", code, out, errOut)
	}
	cfg := loadRouteProfileConfig(t, filepath.Join(f.root, "example-next", config.FileName))
	if cfg.Loop.RouteProfile != "codex-only" || strings.Join(candidateIDs(cfg.FallbackSet), ",") != "codex-second" {
		t.Fatalf("successor keeps %q and resolves %v", cfg.Loop.RouteProfile, candidateIDs(cfg.FallbackSet))
	}

	code, out, errOut = f.run(t, successorArgs(f, "example-json", predecessor, "--routes", "standard", "--json"), "")
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); code != 0 || err != nil || rep.RouteProfile == nil || rep.RouteProfile.Name != "codex-only" || rep.RouteProfile.From != "example-loop" {
		t.Fatalf("report: %d %v %s %s", code, err, out, errOut)
	}

	code, out, errOut = f.run(t, successorArgs(f, "example-own", predecessor), "")
	if code != 0 || !strings.Contains(out, "no profile is carried over") {
		t.Fatalf("successor with no list: %d %s %s", code, out, errOut)
	}

	if err := os.WriteFile(list, []byte(routeProfileInitList), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = f.run(t, successorArgs(f, "example-missing", predecessor, "--routes", "standard"), "")
	if code == 0 || !strings.Contains(errOut, "codex-only") || !strings.Contains(errOut, "profile_missing") {
		t.Fatalf("missing profile: %d %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.root, "example-missing")); !os.IsNotExist(err) {
		t.Fatalf("a refused successor was written: %v", err)
	}
}

func TestRouteProfileIsCarriedByAnApprovedHandoff(t *testing.T) {
	f, _, predecessor := newRouteProfilePredecessor(t)
	o := initOptionsFromHandoffContinue(handoffRequest{
		Predecessor: handoffPredecessor{ConfigPath: predecessor},
		Continue: &handoffContinueSpec{Name: "example-next", Project: f.project, Directory: filepath.Join(f.root, "example-next"),
			ThreadID: "thr_example_next", Provider: "codex", Task: "Continue the fictional example task.", FollowStandard: true},
	})
	_, cfg, err := planInit(context.Background(), &o, f.lookPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.RouteProfile != "codex-only" || slices.Contains(candidateIDs(cfg.FallbackSet), "claude-first") {
		t.Fatalf("approved successor keeps %q and resolves %v", cfg.Loop.RouteProfile, candidateIDs(cfg.FallbackSet))
	}
	if line := handoffRoutesLine(cfg); !strings.Contains(line, "route profile codex-only") || !strings.Contains(line, "can change later") {
		t.Fatalf("the approval does not name the profile: %q", line)
	}
}

func TestRouteProfileOfAnUnreadableEarlierLoopRefusesSetup(t *testing.T) {
	f, _, predecessor := newRouteProfilePredecessor(t)
	if err := os.WriteFile(predecessor, []byte("version: 1\nloop: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := initOptionsFromHandoffContinue(handoffRequest{
		Predecessor: handoffPredecessor{ConfigPath: predecessor},
		Continue: &handoffContinueSpec{Name: "example-next", Project: f.project, Directory: filepath.Join(f.root, "example-next"),
			ThreadID: "thr_example_next", Provider: "codex", Task: "Continue the fictional example task.", FollowStandard: true},
	})
	if _, _, err := planInit(context.Background(), &o, f.lookPath); err == nil || !strings.Contains(err.Error(), "whether it keeps to a route profile is unknown") {
		t.Fatalf("an unreadable earlier configuration was not refused: %v", err)
	}
}

func TestRouteProfileNarrowsTheSetupOffer(t *testing.T) {
	f, _, predecessor := newRouteProfilePredecessor(t)
	o := initOptions{name: "example-next", agent: "codex", project: f.project}
	if _, total := initStandardOffer(&o, f.lookPath); total != 2 {
		t.Fatalf("a new loop is offered %d switched-on routes, want 2", total)
	}
	o.succeeds = predecessor
	if applies, total := initStandardOffer(&o, f.lookPath); applies != 1 || total != 1 {
		t.Fatalf("a successor is offered %d of %d routes, want the profile's 1 of 1", applies, total)
	}
}
