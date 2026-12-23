package prompt

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const exampleAgreementItems = "  Preset: Standard\n  Goal: decide later\n  Merging: person (preset)\n  Lanes: follow_coordinator (preset)\n"

func observeAgreement(t *testing.T, a *WorkingAgreement) {
	t.Helper()
	previous := WorkingAgreementObserver
	WorkingAgreementObserver = func(string) WorkingAgreement { return *a }
	t.Cleanup(func() { WorkingAgreementObserver = previous })
}

func TestWakeCarriesTheWorkingAgreementOnce(t *testing.T) {
	goal, _, _ := sharedRulesFixture(t)
	inline := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
	for name, loop := range map[string]config.Loop{"goal": goal, "inline": inline} {
		t.Run(name, func(t *testing.T) {
			a := WorkingAgreement{}
			observeAgreement(t, &a)
			plain, err := ComposeGoal(loop, "Continue work.")
			if err != nil || plain.Agreement != "" || strings.Contains(strings.ToLower(plain.Text), "agreement") {
				t.Fatalf("no agreement: %+v %v", plain, err)
			}
			a = WorkingAgreement{Project: "example-app", Items: exampleAgreementItems}
			m, err := ComposeGoal(loop, "Continue work.")
			if err != nil || m.Agreement != a.Revision() || strings.Count(m.Text, exampleAgreementItems) != 1 {
				t.Fatalf("agreement: %+v %v", m, err)
			}
			for _, want := range []string{"Working agreement for example-app", "every lane brief", "the stricter applies", "grants nothing"} {
				if !strings.Contains(m.Text, want) {
					t.Errorf("wake lacks %q:\n%s", want, m.Text)
				}
			}
			added := strings.TrimSuffix(a.WakeText(""), exampleAgreementItems)
			if n := len(strings.Fields(added)); n > 50 {
				t.Errorf("the fixed text is %d words: %s", n, added)
			}
			carrier := "Continue work.\n\nWorking agreement:\n" + strings.TrimRight(exampleAgreementItems, "\n")
			m, err = ComposeGoal(loop, carrier)
			if err != nil || strings.Count(m.Text, "Preset: Standard") != 1 || m.Agreement != a.Revision() {
				t.Fatalf("a wake that already carries it: %+v %v", m, err)
			}
			a.Unusable = "changed outside a person's review"
			m, err = ComposeGoal(loop, "Continue work.")
			if err != nil || !strings.Contains(m.Text, "workingAgreementUnusable: changed outside a person's review") || strings.Contains(m.Text, "Preset:") || m.AgreementUsable {
				t.Fatalf("unusable: %+v %v", m, err)
			}
		})
	}
}

func TestAgreementChangeNotice(t *testing.T) {
	now := WorkingAgreement{Project: "example-app", Items: exampleAgreementItems}.Revision()
	full := Message{Text: "wake\n", Agreement: now, AgreementUsable: true, GoalForm: GoalFull}
	short, notice, unusable := full, full, full
	short.GoalForm, notice.NoticeOnly, unusable.AgreementUsable = GoalShort, true, false
	for _, c := range []struct {
		name string
		m    Message
		last string
		want bool
	}{
		{"never sent", full, "", false},
		{"unchanged", full, now, false},
		{"changed", full, "0123456789abcdef", true},
		{"short", short, "0123456789abcdef", false},
		{"notice only", notice, "0123456789abcdef", false},
		{"unusable", unusable, "0123456789abcdef", false},
	} {
		if got := strings.Contains(WithAgreementChange(c.m, c.last).Text, AgreementChangedLine); got != c.want {
			t.Errorf("%s: notice %v, want %v", c.name, got, c.want)
		}
	}
}
