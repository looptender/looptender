package cortexlesson

import (
	"errors"
	"testing"
)

func TestProbesWithTrailingDataAreInvalid(t *testing.T) {
	valid := `{"v":1,"positive":["round invoice totals","settlement rounding"],"negative":["rename template header","update release notes"]}`
	if _, err := ParseProbes([]byte(valid + "\n")); err != nil {
		t.Fatalf("valid probes: %v", err)
	}
	for _, tail := range []string{" {}", "}", "]", "}garbage", `],"topK":9}`} {
		if _, err := ParseProbes([]byte(valid + tail)); !errors.Is(err, ErrProbesInvalid) {
			t.Errorf("trailing %q: %v", tail, err)
		}
	}
}
