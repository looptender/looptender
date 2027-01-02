package ask

import "testing"

func TestAConversationBegunWithoutHistoryStaysOffDisk(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{answer: func([]string) string { return "x" }, result: answered("")})
	cfg, err := LoadConfig(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Retention.DontKeep = true
	if err := f.svc.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	first := f.ask(t, "first question", "", "")
	conv := f.svc.order[0]
	cfg.Retention.DontKeep = false
	if err := f.svc.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	id, second, err := f.svc.Ask("second question", conv, "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait(id)
	got, err := f.svc.Conversation(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{first.ID, second} {
		if e, ok := findExchange(got, want); !ok || e.Outcome != Answered {
			t.Fatalf("exchange %s missing or unanswered in %+v", want, got.Exchanges)
		}
	}
	if n := f.svc.store.Count(); n != 0 {
		t.Fatalf("%d conversations on disk, want none", n)
	}
	if _, err := f.svc.store.Load(id); err == nil {
		t.Fatal("the conversation begun without history was written to disk")
	}
	kept := f.ask(t, "a new question", "", "")
	if n := f.svc.store.Count(); n != 1 {
		t.Fatalf("%d conversations on disk after a new one, want 1 (%s)", n, kept.ID)
	}
}
