package decide

import "testing"

func TestRehearsalFailsOnlyInARacePartition(t *testing.T) {
	t.Fatal("deliberate failure for a CI rehearsal")
}
