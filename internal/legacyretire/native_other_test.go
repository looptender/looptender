//go:build linux || (darwin && !cgo)

package legacyretire

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestReleaseBuildBackendRefusesEveryNativeCall(t *testing.T) {
	if Supported() {
		t.Fatal("a build without the native backend reports support")
	}
	if p, err := Inspect(os.Getpid()); !errors.Is(err, ErrUnavailable) || p.Executable != "" || len(p.Arguments) != 0 || p.Token != [8]uint32{} {
		t.Fatal(p, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if o, err := ArmNative(ctx, Binding{PID: os.Getpid()}); !errors.Is(err, ErrUnavailable) || o != nil {
		t.Fatal(o, err)
	}
	if o, err := ArmExitObservation(ctx, os.Getpid(), [8]uint32{}); !errors.Is(err, ErrUnavailable) || o != nil {
		t.Fatal(o, err)
	}
}
