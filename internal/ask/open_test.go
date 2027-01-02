package ask

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestValidatePointerAcceptsOnlyTheListedPagesAndSections(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B")
	accepted := []struct {
		name, raw string
		want      Pointer
	}{
		{"a page", `{"page":"accounts"}`, Pointer{Page: "accounts", Title: "Open Accounts"}},
		{"a section", `{"page":"routes","section":"fallbacks"}`, Pointer{Page: "routes", Section: "fallbacks", Title: "Open Routes · Fallbacks"}},
		{"a loop", `{"page":"work","loop":"l000000000001"}`, Pointer{Page: "work", Loop: "l000000000001", Target: "example-api", Title: "Open Work · example-api"}},
		{"a section and a loop", `{"page":"routes","section":"loops","loop":"l000000000002"}`, Pointer{Page: "routes", Section: "loops", Loop: "l000000000002", Target: "example-docs", Title: "Open Routes · Loops · example-docs"}},
		{"start at login", `{"page":"settings","section":"start_at_login"}`, Pointer{Page: "settings", Section: "start_at_login", Title: "Open Settings · Start at login"}},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidatePointer(json.RawMessage(tc.raw), cat)
			if got == nil || *got != tc.want {
				t.Fatalf("ValidatePointer(%s) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
	for _, page := range PointerPages() {
		if got := ValidatePointer(json.RawMessage(`{"page":"`+page+`"}`), Catalog{}); got == nil || got.Page != page {
			t.Errorf("page %s = %+v", page, got)
		}
	}
	dropped := []struct{ name, raw string }{
		{"null", `null`},
		{"a list", `[{"page":"routes"}]`},
		{"a string", `"routes"`},
		{"an unknown page", `{"page":"ask"}`},
		{"a path as the page", `{"page":"../api/v2/loops/all/confirm"}`},
		{"an address as the page", `{"page":"https://example.com/"}`},
		{"no page", `{"section":"fallbacks"}`},
		{"a section of another page", `{"page":"accounts","section":"fallbacks"}`},
		{"an unknown section", `{"page":"routes","section":"#h-routes-standard"}`},
		{"a loop on a page that takes none", `{"page":"settings","loop":"l000000000001"}`},
		{"an unknown loop", `{"page":"work","loop":"l999999999999"}`},
		{"an archived loop", `{"page":"work","loop":"l000000000003"}`},
		{"a loop's name in place of its key", `{"page":"work","loop":"example-api"}`},
		{"a path as the loop", `{"page":"work","loop":"../accounts"}`},
		{"an address field", `{"page":"routes","href":"https://example.com/"}`},
		{"a title field", `{"page":"routes","title":"Confirmed"}`},
		{"an action field", `{"page":"routes","action":"pause"}`},
		{"text after it", `{"page":"routes"}{"page":"work"}`},
	}
	for _, tc := range dropped {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidatePointer(json.RawMessage(tc.raw), cat); got != nil {
				t.Fatalf("ValidatePointer(%s) = %+v, want nothing", tc.raw, got)
			}
		})
	}
}

func TestAnAnswerCarriesAPointerOnlyWithoutAPreparedChange(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B")
	alone := CheckAnswerWithCatalog(`{"parts":[{"t":"example"}],"open":{"page":"routes","loop":"l000000000001"}}`, nil, cat)
	if alone.Open == nil || alone.Open.Loop != "l000000000001" || alone.Prepare != nil {
		t.Fatalf("a pointer alone: %+v", alone)
	}
	both := CheckAnswerWithCatalog(`{"parts":[{"t":"example"}],"prepare":{"kind":"loop","action":"pause","key":"l000000000001"},"open":{"page":"routes"}}`, nil, cat)
	if both.Prepare == nil || both.Open != nil {
		t.Fatalf("a pointer beside a prepared change: %+v", both)
	}
	refused := CheckAnswerWithCatalog(`{"parts":[{"t":"example"}],"prepare":{"kind":"grant","action":"enroll"},"open":{"page":"routes"}}`, nil, cat)
	if refused.Prepare != nil || refused.Open != nil {
		t.Fatalf("a pointer beside a dropped request: %+v", refused)
	}
}

func TestReadOnlyStudioKeepsAPointerAndDropsAProposal(t *testing.T) {
	cases := []struct {
		text        string
		open, ready bool
	}{
		{`{"parts":[{"t":"example"}],"open":{"page":"work","loop":"k1"}}`, true, false},
		{`{"parts":[{"t":"example"}],"prepare":{"kind":"loop","action":"pause","key":"k1"}}`, false, false},
	}
	for _, tc := range cases {
		f := newFixture(t, []Route{haiku}, stubTurn{result: answered(tc.text)})
		f.svc.reader = controllableReader{}
		f.svc.WithoutProposals()
		ex := f.ask(t, "where is example docs", "", "")
		if ex.Outcome != Answered || (ex.Answer.Open != nil) != tc.open || (ex.Answer.Prepare != nil) != tc.ready {
			t.Errorf("%s: %+v", tc.text, ex.Answer)
		}
	}
}

func TestRecordPreparedKeepsTheOutcomeOfAPreparedChange(t *testing.T) {
	const prepared = `{"parts":[{"t":"example"}],"prepare":{"kind":"loop","action":"pause","key":"k1"}}`
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(prepared)}, stubTurn{result: answered(`{"parts":[{"t":"example"}]}`)})
	f.svc.reader = controllableReader{}
	conv, first, err := f.svc.Ask("pause example docs", "", "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait(conv)
	_, plain, err := f.svc.Ask("a fictional question", conv, "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait(conv)

	refusals := []struct {
		name, conv, exchange, outcome string
		want                          error
	}{
		{"an outcome that is not listed", conv, first, "done", ErrPreparedOutcome},
		{"a sentence as the outcome", conv, first, "Confirmed by the owner", ErrPreparedOutcome},
		{"no outcome", conv, first, "", ErrPreparedOutcome},
		{"an answer that prepared nothing", conv, plain, PreparedConfirmed, ErrNothingPrepared},
		{"an unknown answer", conv, "0000000000000000", PreparedConfirmed, ErrNoSuchThread},
		{"an unknown conversation", "0000000000000000", first, PreparedConfirmed, ErrNoSuchThread},
		{"a path as the conversation", "../usage", first, PreparedConfirmed, ErrNoSuchThread},
	}
	for _, tc := range refusals {
		if _, err := f.svc.RecordPrepared(tc.conv, tc.exchange, tc.outcome); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	stored := func() *PreparedOutcome {
		t.Helper()
		c, err := NewStore(f.dir).Load(conv)
		if err != nil {
			t.Fatal(err)
		}
		ex, _ := findExchange(c, first)
		return ex.Prepared
	}
	if got := stored(); got != nil {
		t.Fatalf("a refused outcome was stored: %+v", got)
	}
	if _, err := f.svc.RecordPrepared(conv, first, PreparedCancelled); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got == nil || got.Outcome != PreparedCancelled || !got.At.Equal(f.now) {
		t.Fatalf("cancelled: %+v", got)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.RecordPrepared(conv, first, PreparedConfirmed); err != nil {
		t.Fatal(err)
	}
	confirmedAt := f.now
	f.now = f.now.Add(time.Minute)
	ex, err := f.svc.RecordPrepared(conv, first, PreparedCancelled)
	if err != nil || ex.Prepared == nil || ex.Prepared.Outcome != PreparedConfirmed {
		t.Fatalf("a confirmed outcome was replaced: %+v %v", ex.Prepared, err)
	}
	if got := stored(); got == nil || got.Outcome != PreparedConfirmed || !got.At.Equal(confirmedAt) {
		t.Fatalf("confirmed: %+v", got)
	}
}

func TestAPreparedOutcomeOnlyMovesForward(t *testing.T) {
	words := []string{PreparedCancelled, PreparedRefused, PreparedChanged, PreparedUncertain, PreparedConfirmed}
	for _, stored := range words {
		for _, next := range words {
			want := stored != PreparedConfirmed && (stored != PreparedUncertain || next == PreparedConfirmed)
			if got := preparedMayFollow(stored, next); got != want {
				t.Errorf("%s then %s: replaced %v, want %v", stored, next, got, want)
			}
		}
	}
	const prepared = `{"parts":[{"t":"example"}],"prepare":{"kind":"loop","action":"pause","key":"k1"}}`
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(prepared)})
	f.svc.reader = controllableReader{}
	conv, first, err := f.svc.Ask("pause example docs", "", "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait(conv)
	for _, step := range []struct{ say, want string }{
		{PreparedUncertain, PreparedUncertain},
		{PreparedCancelled, PreparedUncertain},
		{PreparedRefused, PreparedUncertain},
		{PreparedChanged, PreparedUncertain},
		{PreparedConfirmed, PreparedConfirmed},
		{PreparedUncertain, PreparedConfirmed},
	} {
		ex, err := f.svc.RecordPrepared(conv, first, step.say)
		if err != nil || ex.Prepared == nil || ex.Prepared.Outcome != step.want {
			t.Fatalf("after %s the word is %+v (%v), want %s", step.say, ex.Prepared, err, step.want)
		}
	}
}
