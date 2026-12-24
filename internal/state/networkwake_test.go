package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNetworkCheckSetAsideForWakesIsKeptUntilTheCheckPasses(t *testing.T) {
	dir := t.TempDir()
	if NetworkCheckSetAsideForWakes(dir) {
		t.Fatal("set aside with no record")
	}
	if err := SetNetworkCheckAsideForWakes(dir, time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)); err != nil || !NetworkCheckSetAsideForWakes(dir) {
		t.Fatalf("not kept: %v", err)
	}
	for range 2 {
		if err := BelieveNetworkCheckForWakes(dir); err != nil || NetworkCheckSetAsideForWakes(dir) {
			t.Fatalf("not cleared: %v", err)
		}
	}
	for _, body := range []string{"", "{", `{"version":2,"setAsideAt":"2030-01-02T03:04:05Z"}`, `{"version":1}`} {
		if err := os.WriteFile(filepath.Join(dir, NetworkWakeName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if NetworkCheckSetAsideForWakes(dir) {
			t.Fatalf("%q counted as set aside", body)
		}
	}
}
