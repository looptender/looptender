package ask

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAnUnreadableUsageRecordRefusesTheQuestion(t *testing.T) {
	for name, damaged := range map[string]string{"garbage": "{not json", "newer version": `{"version":99,"days":{}}`} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, []Route{haiku}, stubTurn{answer: func([]string) string { return "x" }, result: answered("")})
			cfg, _ := LoadConfig(f.dir)
			cfg.Caps.PerDay = 1
			if err := SaveConfig(f.dir, cfg, f.now); err != nil {
				t.Fatal(err)
			}
			f.ask(t, "one", "", "")
			path := filepath.Join(f.dir, usageName)
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.svc.Ask("two", "", ""); !errors.Is(err, ErrUsageUnreadable) {
				t.Fatalf("err = %v, want ErrUsageUnreadable", err)
			}
			if b, _ := os.ReadFile(path); string(b) != damaged {
				t.Fatalf("the record was rewritten: %q", b)
			}
		})
	}
}

func TestAnUnreadableUsageRecordRefusesEveryStudioAndHoldsNothing(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(`{"parts":[{"t":"example"}]}`)})
	other := beside(f, f.engine)
	f.ask(t, "a fictional question", "", "")
	path := filepath.Join(f.dir, usageName)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, studio := range []*Service{f.svc, other} {
			if _, _, err := studio.Ask("another fictional question", "", ""); !errors.Is(err, ErrUsageUnreadable) {
				t.Fatalf("err = %v, want ErrUsageUnreadable", err)
			}
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if ex := f.ask(t, "a third fictional question", "", ""); ex.Outcome != Answered {
		t.Fatalf("exchange = %+v", ex)
	}
}
