package gitexec

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestViewPathsReadsWhatGitPrints(t *testing.T) {
	commit := strings.Repeat("a", 40)
	dir := t.TempDir()
	v, got, err := viewPaths(dir, ".git/objects\n.git/index\n.git/info/exclude\n.git/info/attributes\n"+dir+"\n"+commit+"\n")
	if err != nil || got != commit || v.tree != dir {
		t.Fatalf("view %+v commit %q err %v", v, got, err)
	}
	if !strings.HasPrefix(v.objects, dir) || !strings.HasPrefix(v.index, dir) {
		t.Fatalf("relative paths were not placed under the working tree: %+v", v)
	}
	for _, out := range []string{"", "\n", ".git/objects\n.git/index\n.git/info/exclude\n.git/info/attributes\n" + commit, ".git/objects\n.git/index\n.git/info/exclude\n.git/info/attributes\n" + dir + "\nHEAD", ".git/objects\n.git/index\n" + dir + "\n" + commit, dir + "\n" + commit} {
		if v, _, err := viewPaths(dir, out); err == nil {
			t.Errorf("accepted %q as %+v", out, v)
		}
	}
}

func TestViewConfigKeepsOnlyPlainSettings(t *testing.T) {
	config, err := viewConfig(strings.Join([]string{
		"core.filemode\nfalse", "core.autocrlf\ninput", "core.ignorecase", "core.eol\nlf\n[filter \"example\"]", "core.attributesfile\n~/attributes", "core.excludesfile\n~/a \"b\"\\c\nd",
		"filter.example.clean\nexample", "core.fsmonitor\nexample", "core.hookspath\nexample", "include.path\nexample", "core.autocrlf\ntrue", "",
	}, "\x00"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\tfileMode = false\n", "\tautocrlf = true\n", "\tignoreCase = true\n", "\tattributesFile = \"~/attributes\"\n", `	excludesFile = "~/a \"b\"\\c\nd"` + "\n"} {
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

func TestNameGroupsKeepEveryNameWithinTheLimit(t *testing.T) {
	var names []string
	for i := range 9000 {
		names = append(names, fmt.Sprintf("example/%060d", i))
	}
	var joined []string
	groups := nameGroups(names)
	for _, group := range groups {
		if size := len(strings.Join(group, "   ")); size > maxNamesBytes {
			t.Fatalf("a group has %d bytes", size)
		}
		joined = append(joined, group...)
	}
	if len(groups) < 2 || !slices.Equal(joined, names) {
		t.Fatalf("%d groups with %d of %d names", len(groups), len(joined), len(names))
	}
}

func TestFilterNamesAreThoseWithACommandForReading(t *testing.T) {
	got := filterNames("filter.example.clean\nexample\x00filter.a.b.process\nexample\x00filter.off.clean\n\x00filter.out.smudge\nexample\x00core.eol\nlf\x00")
	if len(got) != 2 || !got["example"] || !got["a.b"] {
		t.Fatalf("got %v", got)
	}
}
