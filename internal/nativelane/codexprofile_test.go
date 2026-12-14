package nativelane

import (
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func decodeSetting(t *testing.T, setting string) (string, any) {
	t.Helper()
	key, value, ok := strings.Cut(setting, "=")
	if !ok {
		t.Fatalf("setting %q has no value", setting)
	}
	var doc map[string]any
	if _, err := toml.Decode("v = "+value, &doc); err != nil {
		t.Fatalf("setting %q is not a TOML value: %v", setting, err)
	}
	return key, doc["v"]
}

func profileSettings(t *testing.T, args []string) map[string]any {
	t.Helper()
	if len(args)%2 != 0 {
		t.Fatalf("args are not -c pairs: %q", args)
	}
	out := map[string]any{}
	for i := 0; i < len(args); i += 2 {
		if args[i] != "-c" {
			t.Fatalf("arg %d is %q, want -c", i, args[i])
		}
		k, v := decodeSetting(t, args[i+1])
		if _, dup := out[k]; dup {
			t.Fatalf("key %q set twice", k)
		}
		out[k] = v
	}
	return out
}

const exampleNonce = "0123456789abcdef0123456789abcdef"

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Codex lane profiles use Unix paths")
	}
}

func TestCodexLaneProfileGivesOnlyTheLanesOwnFolders(t *testing.T) {
	skipOnWindows(t)
	state := "/example/state"
	lane := state + "/native-lanes/docs"
	for _, network := range []bool{false, true} {
		args, err := CodexLaneProfileArgs(state, "docs", exampleNonce, network)
		if err != nil {
			t.Fatal(err)
		}
		got := profileSettings(t, args)
		name := CodexLaneProfilePrefix + exampleNonce
		p := "permissions." + name
		if got["default_permissions"] != name {
			t.Fatalf("default_permissions = %v", got["default_permissions"])
		}
		if got[p+".extends"] != ":workspace" {
			t.Fatalf("extends = %v", got[p+".extends"])
		}
		if got[p+".network.enabled"] != network {
			t.Fatalf("network = %v, want %v", got[p+".network.enabled"], network)
		}
		want := map[string]any{
			lane + "/out":                 "write",
			lane + "/git":                 "write",
			lane + "/worktree/.git":       "read",
			lane + "/git/config":          "read",
			lane + "/git/hooks":           "read",
			lane + "/git/info":            "read",
			lane + "/git/objects/info":    "read",
			lane + "/git/commondir":       "read",
			lane + "/git/config.worktree": "read",
			lane + "/git/worktrees":       "read",
			lane + "/git/modules":         "read",
		}
		if fs := got[p+".filesystem"]; !reflect.DeepEqual(fs, want) {
			t.Fatalf("filesystem = %v\nwant %v", fs, want)
		}
		if len(got) != 4 {
			t.Fatalf("profile sets %d keys, want 4: %v", len(got), got)
		}
	}
}

func TestCodexLaneProfileGrantsOnlyInsideOneLanesFolder(t *testing.T) {
	skipOnWindows(t)
	for _, state := range []string{"/example/state", "/example/repo", "/example/repo/.git", "/a"} {
		entries, err := CodexLaneProfileEntries(state, "docs")
		if err != nil {
			t.Fatal(err)
		}
		lane := filepath.Join(state, "native-lanes", "docs")
		for _, e := range entries {
			if !strings.HasPrefix(e.Path, lane+string(filepath.Separator)) {
				t.Fatalf("entry %q is outside the lane folder %s", e.Path, lane)
			}
			for _, other := range []string{"prompt.md", "turn"} {
				if e.Path == filepath.Join(lane, other) || strings.HasPrefix(e.Path, filepath.Join(lane, other)+string(filepath.Separator)) {
					t.Fatalf("entry %q gives the lane its %s", e.Path, other)
				}
			}
			if e.Access == "write" && (e.Path == filepath.Join(lane, worktreeName) || strings.HasPrefix(e.Path, filepath.Join(lane, worktreeName)+string(filepath.Separator))) {
				t.Fatalf("entry %q makes part of the worktree writable", e.Path)
			}
			if e.Access == "write" && strings.HasPrefix(e.Path, filepath.Join(lane, LaneGitDirName)+string(filepath.Separator)) {
				t.Fatalf("entry %q makes a path inside the lane's Git directory writable on its own", e.Path)
			}
		}
	}
}

func TestCodexLaneProfileRefusesAnythingButALaneID(t *testing.T) {
	for _, id := range []string{"", "requests", "refused", "DOCS", "..", "../docs", "docs/x", "*", "do cs", strings.Repeat("a", 41)} {
		if args, err := CodexLaneProfileArgs("/example/state", id, exampleNonce, false); err == nil {
			t.Errorf("lane ID %q accepted: %q", id, args)
		}
	}
}

func TestCodexLaneProfileRefusesUnsafeStateFolders(t *testing.T) {
	for _, c := range []struct{ name, state string }{
		{"relative", "example/state"},
		{"empty", ""},
		{"root", "/"},
		{"not clean", "/example/other/../state"},
		{"trailing slash", "/example/state/"},
		{"quote", `/example/st"ate`},
		{"backslash", `/example/st\ate`},
		{"newline", "/example/st\nate"},
		{"tab", "/example/st\tate"},
		{"invalid utf-8", "/example/st\xffate"},
		{"line separator", "/example/st\u2028ate"},
		{"star", "/example/*"},
		{"question mark", "/example/st?te"},
		{"bracket", "/example/st[a]te"},
		{"brace", "/example/{state,repo}"},
	} {
		if args, err := CodexLaneProfileArgs(c.state, "docs", exampleNonce, false); err == nil {
			t.Errorf("%s: %q accepted: %q", c.name, c.state, args)
		}
	}
}

func TestCodexLaneProfileKeepsSpacesAndUnicodeInPaths(t *testing.T) {
	skipOnWindows(t)
	state := "/example/Application Support/états"
	lane := state + "/native-lanes/docs"
	args, err := CodexLaneProfileArgs(state, "docs", exampleNonce, false)
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := profileSettings(t, args)["permissions."+CodexLaneProfilePrefix+exampleNonce+".filesystem"].(map[string]any)
	if fs[lane+"/git"] != "write" || fs[lane+"/git/config"] != "read" {
		t.Fatalf("filesystem = %v", fs)
	}
}

func TestCodexLaneProfileNameNeedsAFreshNonce(t *testing.T) {
	for _, nonce := range []string{"", "lane", "0123456789abcdef", "0123456789ABCDEF0123456789ABCDEF", "0123456789abcdef0123456789abcdeg", exampleNonce + "0", "0123456789abcdef.123456789abcdef"} {
		if args, err := CodexLaneProfileArgs("/example/state", "docs", nonce, false); err == nil {
			t.Errorf("nonce %q accepted: %q", nonce, args)
		}
	}
	a, _ := CodexLaneProfileName(exampleNonce)
	b, _ := CodexLaneProfileName("fedcba9876543210fedcba9876543210")
	if a == b || !strings.HasPrefix(a, CodexLaneProfilePrefix) {
		t.Fatalf("names %q and %q", a, b)
	}
}

func TestCodexLaneProfileNeverCoversAnotherFolder(t *testing.T) {
	skipOnWindows(t)
	entries, err := CodexLaneProfileEntries("/example/state", "docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		"/example/repo", "/example/repo/.git", "/example/state", "/example/state/native-lanes",
		"/example/state/native-lanes/requests", "/example/state/native-lanes/refused", "/a",
		"/example/state/native-lanes/other", "/example/state/native-lanes/docs",
		"/example/state/native-lanes/docs/prompt.md", "/example/state/native-lanes/docs/turn",
	} {
		for _, e := range entries {
			if e.Access == "write" && (e.Path == target || strings.HasPrefix(target, e.Path+"/")) {
				t.Errorf("entry %q makes %s writable", e.Path, target)
			}
		}
	}
	for _, id := range []string{RequestsDirName, RefusedDirName} {
		if _, err := CodexLaneProfileEntries("/example/state", id); err == nil {
			t.Errorf("reserved folder %q accepted as a lane", id)
		}
	}
}
