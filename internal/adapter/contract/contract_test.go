package contract

import "testing"

func TestDeclaredFollowsTheContract(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Contract
		want Declared
	}{
		{"exact session, owned stop", Contract{Resume: ResumeExactSession, Stop: StopOwnedProcess, Errors: Source{Structured: true}}, Declared{ExactResume: true, Stoppable: true, StructuredErrors: true}},
		{"host thread is not exact resume", Contract{Resume: ResumeHostThread, Stop: StopHostCommand, Waiting: Source{Structured: true}}, Declared{Stoppable: true, StructuredWaiting: true}},
		// A definition's own declarations decide; the contract claims nothing.
		{"declared by a definition", Contract{Resume: ResumeDeclared, Stop: StopDeclared}, Declared{}},
		{"observed only", Contract{Resume: ResumeNone, Stop: StopNone}, Declared{}},
	} {
		if got := tc.c.Declared(); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestForKnowsOnlyRegisteredAdapters(t *testing.T) {
	if _, ok := For("example-unregistered"); ok {
		t.Error("an unknown adapter has a contract")
	}
	for _, id := range Adapters() {
		if c, ok := For(id); !ok || c.Adapter != id {
			t.Errorf("%s: %+v %v", id, c, ok)
		}
	}
}
