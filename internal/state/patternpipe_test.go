package state

import (
	"context"
	"fmt"
	"testing"
)

func TestASearchThatDoesNotReturnIsNotStartedAgain(t *testing.T) {
	over, cancel := context.WithCancel(context.Background())
	live := context.Background()
	var ends []func()
	start := func(ctx context.Context, tree string) bool {
		t.Helper()
		end, ok := startPatternSearch(ctx, tree)
		if ok {
			ends = append(ends, end)
		}
		return ok
	}
	t.Cleanup(func() {
		for _, end := range ends {
			end()
		}
	})
	if !start(over, "/example/lane-0") || !start(live, "/example/lane-0") {
		t.Fatal("a search beside one that is still wanted was refused")
	}
	cancel()
	if start(live, "/example/lane-0") {
		t.Fatal("a second search began where one has not returned")
	}
	for i := 1; i < maxStuckPatternSearches; i++ {
		if !start(over, fmt.Sprintf("/example/lane-%d", i)) {
			t.Fatalf("search %d was refused", i)
		}
	}
	if start(live, "/example/other") {
		t.Fatal("a search began past the cap")
	}
	ends[0]()
	if !start(live, "/example/lane-0") {
		t.Fatal("a search that returned still counts")
	}
}
