package schedule

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testnpm"
)

func TestAnOccurrenceReachesAnNpmProgram(t *testing.T) {
	root := t.TempDir()
	program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "agent", "done", true)
	started := func(int) error { return nil }
	res, _ := runProcess(context.Background(), 20*time.Second, []string{program.Path, "one & two"}, root, nil, []byte("go\nnow"), started)
	if calls := program.Calls(t); !res.Started || len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, []string{"one & two"}) || calls[0].Stdin != "go\nnow" {
		t.Errorf("%+v, calls %q", res, calls)
	}
	if runtime.GOOS != "windows" {
		return
	}
	res, _ = runProcess(context.Background(), 20*time.Second, []string{program.Path, "one\ntwo"}, root, nil, nil, started)
	var o Occurrence
	settle(&o, res, time.Now())
	if res.Started || o.State != StateFailed || o.Reason != "unsafe_start_refused" || len(program.Calls(t)) != 1 {
		t.Errorf("%+v, %+v, want a refused start", res, o)
	}
}
