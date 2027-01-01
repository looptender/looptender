package runner

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
)

func TestFinishedFirstTurnNamesItsSessionBeforeTheNextCheck(t *testing.T) {
	a := newGrokRunner(t, "", true)
	if id, err := a.dir.InspectAntigravitySession(); err != nil || id != "" {
		t.Fatalf("before any turn: %q %v", id, err)
	}
	if err := a.Send(context.Background(), "fictional task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	var id string
	for deadline := time.Now().Add(20 * time.Second); id == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var err error
		if id, err = a.dir.InspectAntigravitySession(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(a.dir.path(antigravitySessionName)); !os.IsNotExist(err) {
		t.Fatalf("reading the session saved it: %v", err)
	}
	settle(t, a)
	saved, err := a.dir.antigravitySession()
	if err != nil || id == "" || saved != id {
		t.Fatalf("read %q before the check, saved %q after it, %v", id, saved, err)
	}
}
