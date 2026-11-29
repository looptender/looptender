//go:build !unix && !windows

package textfile

import (
	"errors"
	"testing"
)

func TestUnsupportedPlatformRefuses(t *testing.T) {
	b, e := ReadRegular("not-opened", 16)
	if b != nil || !errors.Is(e, ErrUnsupported) {
		t.Fatal("unsupported platform did not refuse")
	}
}
