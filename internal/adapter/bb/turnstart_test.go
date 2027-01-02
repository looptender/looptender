package bb

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestLatestTurnStartReadsPagesAndOnlyTheNewestRequest(t *testing.T) {
	var events []string
	add := func(kind, data string) {
		seq := len(events) + 1
		events = append(events, fmt.Sprintf(`{"seq":%d,"type":%q,"createdAt":%d,"data":%s}`, seq, kind, now.Add(time.Duration(seq)*time.Second).UnixMilli(), data))
	}
	add("client/turn/requested", `{"initiator":"agent","source":"tell"}`)
	for range 700 {
		add("item/completed", `{}`)
	}
	add("client/turn/requested", `{"initiator":"user","source":"tell","input":[{"text":"initiator: system"}]}`)
	add("turn/started", `{}`)
	calls := 0
	a := NewWithRunner(config.BB{Thread: "thr_example123"}, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		after, _ := strconv.Atoi(args[5])
		page := events[min(after, len(events)):min(after+pageSize, len(events))]
		out := make([]json.RawMessage, len(page))
		for i, e := range page {
			out[i] = json.RawMessage(e)
		}
		return json.Marshal(out)
	})
	got, ok := a.LatestTurnStart(context.Background())
	if want := (TurnStart{Initiator: "user", Source: "tell", At: now.Add(702 * time.Second)}); !ok || got != want || calls != 2 {
		t.Fatalf("%+v %v after %d calls, want %+v", got, ok, calls, want)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if got, ok := a.LatestTurnStart(stopped); ok {
		t.Fatalf("a stopped read says %+v", got)
	}
}
