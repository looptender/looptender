package config

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
)

const claudeHeadlessLoop = "  adapter: claude\n  provider: claude-code\n  group: claude-main\n  claude: {workdir: ./project, model: example-medium}\n  routes: standard\n"

var profiledList = nativePaths(standardList + `  - id: claude-third
    provider: claude-code
    model: example-large
    group: claude-third
    enter: headless
    account_dir: /fictional/accounts/third
profiles:
  codex-only: [codex-headless]
  claude-then-codex: [claude-third, codex-headless, claude-headless]
  with-gone: [gone-route, off, claude-headless]
  conversation-only: [large-same, codex-new]
`)

func nativePaths(list string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(list, " /fictional/", " C:/fictional/")
	}
	return list
}

func TestRouteProfilesNarrowAndOrderTheStandardList(t *testing.T) {
	for _, tc := range []struct {
		name, profile, want string
		skipped             map[string]string
	}{
		{"no profile follows the default order", "", "claude-headless,codex-headless,claude-third", nil},
		{"one provider only", "codex-only", "codex-headless", nil},
		{"the profile's own order", "claude-then-codex", "claude-third,codex-headless,claude-headless", nil},
		{"removed and switched-off routes are skipped with the reason", "with-gone", "claude-headless",
			map[string]string{"gone-route": "not in the standard list", "off": "switched off"}},
		{"no route in the profile fits the loop", "conversation-only", "",
			map[string]string{"large-same": "conversation route", "codex-new": "conversation route"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeRoutes(t, profiledList)
			loop := claudeHeadlessLoop
			if tc.profile != "" {
				loop += "  route_profile: " + tc.profile + "\n"
			}
			cfg, err := Load(loopFile(t, loop))
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(cfg.FallbackSet); got != tc.want {
				t.Fatalf("resolved %q, want %q (skipped %+v)", got, tc.want, cfg.RouteList.Skipped)
			}
			if cfg.RouteList.Unreadable || cfg.RouteList.Profile != tc.profile {
				t.Fatalf("%+v", cfg.RouteList)
			}
			got := skips(cfg.RouteList.Skipped)
			for id, word := range tc.skipped {
				if !strings.Contains(got[id], word) {
					t.Fatalf("skip reason for %s = %q, want it to mention %q", id, got[id], word)
				}
			}
		})
	}
}

func TestRouteProfileMissingNeverFallsBackToTheDefaultOrder(t *testing.T) {
	writeRoutes(t, profiledList)
	cfg, err := Load(loopFile(t, claudeHeadlessLoop+"  route_profile: example-missing\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FallbackSet != nil {
		t.Fatalf("a missing profile resolved routes %q; it must not use the default order", ids(cfg.FallbackSet))
	}
	if !cfg.RouteList.Unreadable || cfg.RouteList.Problem != RoutesProfileMissing {
		t.Fatalf("%+v", cfg.RouteList)
	}
}

func TestRouteProfileInAnUnreadableListGivesNoRoutes(t *testing.T) {
	p := writeRoutes(t, profiledList)
	if err := os.WriteFile(p, []byte("version: 1\nroutes: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(loopFile(t, claudeHeadlessLoop+"  route_profile: codex-only\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FallbackSet != nil || !cfg.RouteList.Unreadable {
		t.Fatalf("%+v %q", cfg.RouteList, ids(cfg.FallbackSet))
	}
}

func TestRouteProfileKeysAreValidated(t *testing.T) {
	writeRoutes(t, profiledList)
	for name, loop := range map[string]string{
		"own list": "  adapter: claude\n  provider: claude-code\n  group: claude-main\n  claude: {workdir: ./project}\n  fallbacks: ./fallbacks.yaml\n  route_profile: codex-only\n",
		"no list":  "  adapter: claude\n  provider: claude-code\n  group: claude-main\n  claude: {workdir: ./project}\n  route_profile: codex-only\n",
		"bad name": claudeHeadlessLoop + "  route_profile: Codex_Only\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(loopFile(t, loop))
			if err == nil || !strings.Contains(err.Error(), "loop.route_profile") {
				t.Fatalf("err = %v, want a loop.route_profile refusal", err)
			}
		})
	}
}

func TestRouteProfilesInTheListAreValidated(t *testing.T) {
	base := nativePaths(standardList)
	for name, tc := range map[string]struct{ profiles, want string }{
		"bad name":  {"  Bad_Name: [off]\n", "profiles: name"},
		"empty":     {"  example: []\n", "name at least one route"},
		"repeated":  {"  example: [off, off]\n", "is repeated"},
		"not an id": {"  example: [Not An Id]\n", "is not a route id"},
		"reserved":  {"  example: [primary]\n", "is not a route id"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseRoutes([]byte(base + "profiles:\n" + tc.profiles))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	long := func(n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("route-%d", i)
		}
		return base + "profiles:\n  example: [" + strings.Join(ids, ", ") + "]\n"
	}
	if _, err := ParseRoutes([]byte(long(MaxStandardRoutes))); err != nil {
		t.Fatalf("a profile of %d ids must load: %v", MaxStandardRoutes, err)
	}
	if _, err := ParseRoutes([]byte(long(MaxStandardRoutes + 1))); err == nil || !strings.Contains(err.Error(), "profiles.example: at most 64 routes") {
		t.Fatalf("err = %v, want the limit on ids", err)
	}
	var many strings.Builder
	many.WriteString(base + "profiles:\n")
	for i := 0; i <= MaxRouteProfiles; i++ {
		many.WriteString("  p" + strings.Repeat("x", i) + ": [off]\n")
	}
	if _, err := ParseRoutes([]byte(many.String())); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("err = %v, want a limit refusal", err)
	}
	if _, err := ParseRoutes([]byte(base + "profiles:\n  example: [gone-route]\n")); err != nil {
		t.Fatalf("a profile naming a removed route must still load: %v", err)
	}
}

func TestRouteProfileKeyPresentButEmptyIsRefused(t *testing.T) {
	writeRoutes(t, profiledList)
	for name, line := range map[string]string{
		"no value":      "  route_profile:\n",
		"null":          "  route_profile: null\n",
		"tilde":         "  route_profile: ~\n",
		"empty string":  "  route_profile: \"\"\n",
		"blank string":  "  route_profile: \" \"\n",
		"quoted key":    "  \"route_profile\": ~\n",
		"escaped key":   "  \"route\\u005fprofile\": ~\n",
		"only comments": "  route_profile: # codex-only\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(loopFile(t, claudeHeadlessLoop+line))
			if err == nil {
				t.Fatalf("loaded with routes %q; an empty route_profile must be refused", ids(cfg.FallbackSet))
			}
			if !strings.Contains(err.Error(), "loop.route_profile") {
				t.Fatalf("err = %v, want it to name loop.route_profile", err)
			}
		})
	}
}

func TestRouteProfileDoesNotAllowAMeteredRoute(t *testing.T) {
	writeRoutes(t, nativePaths(standardList+`  - id: claude-metered
    provider: claude-code
    model: example-large
    group: claude-metered
    enter: headless
    billing: metered
    account_dir: /fictional/accounts/metered
profiles:
  example-profile: [claude-metered, codex-headless]
`))
	cfg, err := Load(loopFile(t, claudeHeadlessLoop+"  route_profile: example-profile\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(cfg.FallbackSet); got != "codex-headless" || skips(cfg.RouteList.Skipped)["claude-metered"] != MeteredNotAllowed {
		t.Fatalf("resolved %q, skipped %+v", got, cfg.RouteList.Skipped)
	}
}
