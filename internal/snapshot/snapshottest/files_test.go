package snapshottest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFilesLeavesOutOnlyARecordsOwnEmptyMarker(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"a.json":         "{}",
		"a.json.present": "",
		"b.json":         "{}",
		"b.json.present": "text",
		"c.json.present": "",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for goos, want := range map[string][]string{
		"darwin":  {"a.json", "a.json.present", "b.json", "b.json.present", "c.json.present"},
		"linux":   {"a.json", "a.json.present", "b.json", "b.json.present", "c.json.present"},
		"windows": {"a.json", "b.json", "b.json.present", "c.json.present"},
	} {
		if got, err := files(goos, dir); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q %v, want %q", goos, got, err, want)
		}
	}
}
