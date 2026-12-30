package gitexec

import (
	"strings"
	"testing"
)

func TestViewPathsReadsWhatGitPrints(t *testing.T) {
	commit := strings.Repeat("a", 40)
	dir := t.TempDir()
	v, got, err := viewPaths(dir, ".git/objects\n.git/index\n"+dir+"\n"+commit+"\n")
	if err != nil || got != commit || v.tree != dir {
		t.Fatalf("view %+v commit %q err %v", v, got, err)
	}
	if !strings.HasPrefix(v.objects, dir) || !strings.HasPrefix(v.index, dir) {
		t.Fatalf("relative paths were not placed under the working tree: %+v", v)
	}
	for _, out := range []string{"", "\n", ".git/objects\n.git/index\n" + commit, ".git/objects\n.git/index\n" + dir + "\nHEAD", dir + "\n" + commit} {
		if v, _, err := viewPaths(dir, out); err == nil {
			t.Errorf("accepted %q as %+v", out, v)
		}
	}
}

func TestViewConfigKeepsOnlyPlainSettings(t *testing.T) {
	config, err := viewConfig(strings.Join([]string{
		"core.filemode\nfalse", "core.autocrlf\ninput", "core.ignorecase", "core.eol\nlf\n[filter \"example\"]", "core.excludesfile\n~/a \"b\"\\c\nd",
		"filter.example.clean\nexample", "core.fsmonitor\nexample", "core.hookspath\nexample", "include.path\nexample", "core.autocrlf\ntrue", "",
	}, "\x00"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\tfileMode = false\n", "\tautocrlf = true\n", "\tignoreCase = true\n", `	excludesFile = "~/a \"b\"\\c\nd"` + "\n"} {
		if !strings.Contains(config, want) {
			t.Errorf("config %q lacks %q", config, want)
		}
	}
	for _, unwanted := range []string{"filter", "fsmonitor", "hooks", "include", "eol", "extensions"} {
		if strings.Contains(strings.ToLower(config), unwanted) {
			t.Errorf("config %q carries %s", config, unwanted)
		}
	}
	if config, err := viewConfig("extensions.objectformat\nsha256\x00"); err != nil || !strings.Contains(config, "objectFormat = sha256") || !strings.Contains(config, "repositoryformatversion = 1") {
		t.Fatalf("config %q, %v", config, err)
	}
	if _, err := viewConfig("extensions.objectformat\nexample\x00"); err == nil {
		t.Fatal("accepted an unknown object format")
	}
}
