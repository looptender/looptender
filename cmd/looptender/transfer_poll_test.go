package main

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestTransferRecordReadsDoNotBlockControlOrStateSaves(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(dir, state.File{Reprompts: 1}); err != nil {
		t.Fatal(err)
	}
	const wantRead = 8
	var saving atomic.Bool
	saving.Store(true)
	var stop atomic.Bool
	var polls, ctlRead, stRead, busy atomic.Int64
	var wg sync.WaitGroup
	read := func(name string, dst any) bool {
		err := readTransferRecord(dir, name, dst)
		switch {
		case err == nil:
			return true
		case runtime.GOOS == "windows" && errors.Is(err, errRecordBusy):
			busy.Add(1)
		default:
			t.Errorf("%s read during save: %v", name, err)
		}
		return false
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() && !t.Failed() {
				var ctl control.File
				var st state.File
				if read(control.FileName, &ctl) {
					if !ctl.Enabled {
						t.Errorf("control read during save: %+v", ctl)
						return
					}
					if saving.Load() {
						ctlRead.Add(1)
					}
				}
				if read(state.FileName, &st) {
					if st.Reprompts < 1 {
						t.Errorf("state read during save: %+v", st)
						return
					}
					if saving.Load() {
						stRead.Add(1)
					}
				}
				polls.Add(1)
			}
		}()
	}
	last := 1
	for i := 2; (i <= 300 || ctlRead.Load() < wantRead || stRead.Load() < wantRead) && !t.Failed(); i++ {
		if i > 10000 {
			t.Fatalf("after %d saves of each, control was read %d times and state %d times while saving", i-1, ctlRead.Load(), stRead.Load())
		}
		if err := control.Save(dir, control.File{Enabled: true, Paused: i%2 == 0}); err != nil {
			t.Errorf("control save %d blocked by a reader: %v", i, err)
		}
		if err := state.Save(dir, state.File{Reprompts: i}); err != nil {
			t.Errorf("state save %d blocked by a reader: %v", i, err)
		}
		last = i
	}
	saving.Store(false)
	stop.Store(true)
	wg.Wait()
	var ctl control.File
	var st state.File
	if err := readTransferRecord(dir, control.FileName, &ctl); err != nil || !ctl.Enabled || ctl.Paused != (last%2 == 0) {
		t.Errorf("control after the saves: %+v %v", ctl, err)
	}
	if err := readTransferRecord(dir, state.FileName, &st); err != nil || st.Reprompts != last {
		t.Errorf("state after the saves: reprompts %d, want %d: %v", st.Reprompts, last, err)
	}
	t.Logf("%d saves of each, %d polls; read while saving: control %d, state %d; %d reads busy while a record was being replaced", last-1, polls.Load(), ctlRead.Load(), stRead.Load(), busy.Load())
}
