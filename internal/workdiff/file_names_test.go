package workdiff

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadListsFilesUnderTheirRealNames(t *testing.T) {
	_, laneRoot, wtDir := setupTestRepoAndWorktree(t)
	untracked := map[string]string{"my notes.txt": "my notes.txt"}
	added := map[string]string{"added notes.txt": "added notes.txt"}
	if runtime.GOOS != "windows" {
		untracked[`say "hi".txt`] = `say "hi".txt`
		untracked["line\nbreak.txt"] = `"line\nbreak.txt"`
		added[`added "now".txt`] = `added "now".txt`
		added["added\ttab.txt"] = `"added\ttab.txt"`
		untracked["right\u202eleft.txt"] = `"right\u202eleft.txt"`
		untracked["line\u2028separator.txt"] = `"line\u2028separator.txt"`
		untracked["separator at the end\u2028"] = `"separator at the end\u2028"`
		untracked["plain\u2028"] = `"plain\u2028"`
		untracked["r\u00e9sum\u00e9.txt"] = "r\u00e9sum\u00e9.txt"
		added["zero\u200bwidth.txt"] = `"zero\u200bwidth.txt"`
		added["paragraph\u2029separator.txt"] = `"paragraph\u2029separator.txt"`
		added["say \"\u2066hi\".txt"] = `"say \"\u2066hi\".txt"`
	}
	want := map[string]string{}
	for status, names := range map[string]map[string]string{"untracked": untracked, "added": added} {
		for name, shown := range names {
			if err := os.WriteFile(filepath.Join(wtDir, name), []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if status == "added" {
				testGit(t, wtDir, "add", "--", name)
			}
			want[shown] = status
		}
	}
	res, err := Read(context.Background(), wtDir, Options{AllowedRoot: laneRoot, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]FileStat{}
	for _, f := range res.Files {
		got[f.Path] = f
	}
	for shown, status := range want {
		f, ok := got[shown]
		if !ok || f.Status != status || status == "added" && f.Additions != 1 {
			t.Errorf("%s: want %s, got %+v (listed %v); files are %+v", shown, status, f, ok, res.Files)
		}
	}
	if len(res.Files) != len(want)+3 {
		t.Errorf("%d files listed, want %d: %+v", len(res.Files), len(want)+3, res.Files)
	}
}
