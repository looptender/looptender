package bb

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestPendingProviderRetriesCountsOnlyThisThreads(t *testing.T) {
	for name, c := range map[string]struct {
		answer string
		err    error
		want   int
		at     time.Time
		failed bool
	}{
		"one":               {`{"retries":[{"threadId":"thr_example123","queuedMessageId":"qm_example1"}]}`, nil, 1, time.Time{}, false},
		"the earliest time": {`{"retries":[{"threadId":"thr_example123","sendAt":1795003600000},{"threadId":"thr_example123","sendAt":1795000000000}]}`, nil, 2, time.UnixMilli(1795000000000), false},
		"a time as text":    {`{"retries":[{"threadId":"thr_example123","sendAt":"2026-11-18T10:00:00Z"}]}`, nil, 1, time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC), false},
		"one time unknown":  {`{"retries":[{"threadId":"thr_example123","sendAt":1795000000000},{"threadId":"thr_example123","sendAt":null}]}`, nil, 2, time.Time{}, false},
		"none":              {`{"retries":[]}`, nil, 0, time.Time{}, false},
		"another thread":    {`{"retries":[{"threadId":"thr_example_other"}]}`, nil, 0, time.Time{}, true},
		"no list":           {`{"ok":true}`, nil, 0, time.Time{}, true},
		"not JSON":          {`fictional`, nil, 0, time.Time{}, true},
		"no plugin":         {`{"ok":false,"error":{"code":"unknown_command"}}`, errors.New("exit 1"), 0, time.Time{}, true},
		"bb failed":         {``, errors.New("exit 1"), 0, time.Time{}, true},
	} {
		a := New(config.BB{Thread: "thr_example123"})
		got := ""
		a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			got = strings.Join(args, " ")
			return []byte(c.answer), c.err
		}
		n, err := a.PendingProviderRetries(context.Background())
		if got != "provider-retry status thr_example123 --json" || n.Count != c.want || !n.NextAt.Equal(c.at) || (err != nil) != c.failed {
			t.Errorf("%s: %q %+v %v", name, got, n, err)
		}
	}
}
