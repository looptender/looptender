package incident

import "testing"

func TestClearUnconfirmedKeepsItsOperationName(t *testing.T) {
	for _, operation := range []string{"session_clear_unconfirmed_by_thread", "session_clear_unconfirmed_by_terminal"} {
		dir := t.TempDir()
		r := sample()
		r.Kind = "control"
		r.ControlChange = &ControlChange{Operation: operation, SaveObservedAt: r.CheckStartedAt}
		r.ControlBefore, r.ControlAfter = &Controls{AwaitingUser: true}, &Controls{AwaitingUser: true}
		if err := Append(dir, r); err != nil {
			t.Fatal(err)
		}
		journal, err := Load(dir)
		if err != nil || len(journal.Records) != 1 || journal.Records[0].ControlChange == nil {
			t.Fatalf("%+v %v", journal, err)
		}
		if got := journal.Records[0].ControlChange.Operation; got != operation {
			t.Fatalf("saved as %q, want %q", got, operation)
		}
	}
}
