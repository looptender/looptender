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

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Codex lane profiles use Unix paths")
	}
}

func TestCodexLaneProfileGivesOnlyTheLanesOwnFolders(t *testing.T) {
	skipOnWindows(t)
	lane := "/example/state/native-lanes/docs"
	for _, network := range []bool{false, true} {
		args, err := CodexLaneProfileArgs(lane, network)
		if err != nil {
			t.Fatal(err)
		}
		got := profileSettings(t, args)
		p := "permissions." + CodexLaneProfileName
		if got["default_permissions"] != CodexLaneProfileName {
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

func TestCodexLaneProfileNamesNothingOutsideTheLaneFolder(t *testing.T) {
	skipOnWindows(t)
	lane := "/example/state/native-lanes/docs"
	entries, err := CodexLaneProfileEntries(lane)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Path, lane+string(filepath.Separator)) {
			t.Fatalf("entry %q is outside the lane folder", e.Path)
		}
		for _, other := range []string{"worktree", "prompt.md", "turn", "requests"} {
			if e.Path == filepath.Join(lane, other) || strings.HasPrefix(e.Path, filepath.Join(lane, other)+string(filepath.Separator)) {
				t.Fatalf("entry %q gives the lane %s", e.Path, other)
			}
		}
		if e.Access == "write" && strings.HasPrefix(e.Path, filepath.Join(lane, LaneGitDirName)+string(filepath.Separator)) {
			t.Fatalf("entry %q makes a path inside the lane's Git directory writable on its own", e.Path)
		}
	}
}

func TestCodexLaneProfileRefusesUnsafeLaneFolders(t *testing.T) {
	for _, c := range []struct{ name, lane string }{
		{"relative", "state/native-lanes/docs"},
		{"empty", ""},
		{"root", "/"},
		{"not clean", "/example/state/native-lanes/../docs"},
		{"trailing slash", "/example/state/native-lanes/docs/"},
		{"quote", `/example/state/native-lanes/do"cs`},
		{"backslash", `/example/state/native-lanes/do\cs`},
		{"newline", "/example/state/native-lanes/do\ncs"},
		{"tab", "/example/state/native-lanes/do\tcs"},
		{"invalid utf-8", "/example/state/native-lanes/do\xffcs"},
		{"line separator", "/example/state/native-lanes/do cs"},
	} {
		if args, err := CodexLaneProfileArgs(c.lane, false); err == nil {
			t.Errorf("%s: %q accepted: %q", c.name, c.lane, args)
		}
	}
}

func TestCodexLaneProfileKeepsSpacesAndUnicodeInPaths(t *testing.T) {
	skipOnWindows(t)
	lane := "/example/Application Support/états/native-lanes/docs"
	args, err := CodexLaneProfileArgs(lane, false)
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := profileSettings(t, args)["permissions."+CodexLaneProfileName+".filesystem"].(map[string]any)
	if fs[lane+"/git"] != "write" || fs[lane+"/git/config"] != "read" {
		t.Fatalf("filesystem = %v", fs)
	}
}
