package supervise

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testexec"
)

func TestBusyCommandRunsFromAnyFolderWithAnyArgument(t *testing.T) {
	for _, folder := range []string{"a b", "a,b"} {
		dir := filepath.Join(t.TempDir(), folder)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(dir, "busy.sh")
		if runtime.GOOS == "windows" {
			script = filepath.Join(dir, "busy.cmd")
			if err := os.WriteFile(script, []byte("@exit /b 0\r\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		} else {
			testexec.Script(t, script, "#!/bin/sh\nexit 0\n")
		}
		busy, err := runBusy(context.Background(), config.Yield{BusyCommand: []string{script, "example thread"}, Timeout: config.Duration{Duration: 30 * time.Second}})
		if err != nil || !busy {
			t.Errorf("%q: busy %v, %v", folder, busy, err)
		}
	}
}
