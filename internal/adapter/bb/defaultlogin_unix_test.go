//go:build unix

package bb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBBSettingsProbeRunsWithTheGivenPath(t *testing.T) {
	script := filepath.Join(t.TempDir(), "bb")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' \"$PATH\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	searchPath := "/example/one" + string(os.PathListSeparator) + "/usr/bin" + string(os.PathListSeparator) + "/bin"
	out, err := NewDefaultLoginProbeOn(script, searchPath).Run(context.Background(), "machine", "list")
	if err != nil || string(out) != searchPath {
		t.Fatalf("ran with PATH %q (%v), want %q", out, err, searchPath)
	}
	out, err = NewDefaultLoginProbe(script).Run(context.Background(), "machine", "list")
	if err != nil || strings.Contains(string(out), "/example/one") || string(out) != os.Getenv("PATH") {
		t.Fatalf("without a search path it ran with PATH %q (%v)", out, err)
	}
}
