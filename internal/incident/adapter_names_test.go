package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestRecordKeepsEveryConfigurableAdapterName(t *testing.T) {
	for _, name := range config.Adapters {
		if got := clean(Record{Kind: "tick", Adapter: name}).Adapter; got != name {
			t.Errorf("%q recorded as %q", name, got)
		}
	}
	if got := clean(Record{Kind: "tick", Adapter: "not-an-adapter"}).Adapter; got != "unavailable" {
		t.Errorf("unknown adapter recorded as %q", got)
	}
}
