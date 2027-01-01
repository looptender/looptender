package decide

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

type promptKind struct {
	source  string
	d       Decision
	state   State
	class   ErrorClass
	carries bool
}

var promptKinds = []promptKind{
	{"Wake IdleWakeReason", Decision{Action: Wake, Reason: IdleWakeReason}, Idle, "", true},
	{"Wake ReplyWakeReason", Decision{Action: Wake, Reason: ReplyWakeReason}, Idle, "", true},
	{"Wake LaneSettledWakeReason", Decision{Action: Wake, Reason: LaneSettledWakeReason}, Idle, "", true},
	{"Wake AssignmentWakeReason", Decision{Action: Wake, Reason: AssignmentWakeReason}, Idle, "", true},
	{"Wake HostOverloadWakeReason", Decision{Action: Wake, Reason: HostOverloadWakeReason}, Idle, "", false},
	{"Wake ChildErrorWakeReason", Decision{Action: Wake, Reason: ChildErrorWakeReason}, Idle, "", false},
	{"Wake LaneSlotsWakeReason", Decision{Action: Wake, Reason: LaneSlotsWakeReason}, Idle, "", false},
	{"Wake UsageWarningWakeReason", Decision{Action: Wake, Reason: UsageWarningWakeReason}, Idle, "", false},
	{`Nudge "no progress for " + in.UnchangedFor.Truncate(time.Minute).String()`, Decision{Action: Nudge, Reason: "no progress for 30m0s"}, Active, "", true},
	{"Reprompt RefusedContinueReason", Decision{Action: Reprompt, Reason: RefusedContinueReason}, Error, ErrRefused, false},
	{"Reprompt DeclineAcknowledgedReason", Decision{Action: Reprompt, Reason: DeclineAcknowledgedReason}, Error, ErrRestricted, false},
	{"Reprompt SignInAcknowledgedReason", Decision{Action: Reprompt, Reason: SignInAcknowledgedReason}, Error, ErrAuth, false},
	{"Reprompt SpendAcknowledgedReason", Decision{Action: Reprompt, Reason: SpendAcknowledgedReason}, Error, ErrSpend, true},
	{`Reprompt "error: " + string(classOrUnknown(o.ErrorClass))`, Decision{Action: Reprompt, Reason: "error: overloaded"}, Error, ErrOverloaded, true},
	{`Reprompt fmt.Sprintf("%s reached; stepped down to %s on the same account, %s", limit, step.To, until)`, Decision{Action: Reprompt, Reason: "a usage limit reached; stepped down to claude-sample-medium on the same account, until it resets"}, Error, ErrRateLimit, false},
	{`Reprompt fmt.Sprintf("this conversation already runs on %s, and nothing was sent on it yet", rec.To)`, Decision{Action: Reprompt, Reason: "this conversation already runs on claude-sample-medium, and nothing was sent on it yet"}, Error, ErrRateLimit, false},
	{"Reprompt StepTryReason", Decision{Action: Reprompt, Reason: StepTryReason}, Error, ErrRateLimit, true},
	{"Reprompt LimitPassedReason", Decision{Action: Reprompt, Reason: LimitPassedReason}, Error, ErrRateLimit, true},
	{"Reprompt TurnCapReason", Decision{Action: Reprompt, Reason: TurnCapReason}, Error, ErrUnknown, true},
	{"Handoff handoffReason(o)", Decision{Action: Handoff, Reason: "error: rate_limit"}, Error, ErrRateLimit, true},
	{"Handoff reason", Decision{Action: Handoff, Reason: "quota"}, Idle, "", true},
	{"Handoff v.Reason(c.ID)", Decision{Action: Handoff, Reason: "a person moved the loop"}, Idle, "", true},
	{`SwitchBack "a more preferred route may be available"`, Decision{Action: SwitchBack, Reason: "a more preferred route may be available"}, Idle, "", true},
}

func TestEveryPromptKindSaysWhetherItCarriesTheAwayLine(t *testing.T) {
	for _, k := range promptKinds {
		in := Input{Obs: Observation{State: k.state, ErrorClass: k.class}}
		if k.d.Reason == TurnCapReason {
			in.Obs.Evidence = evidence.Detail{Source: "claude_result", Category: "error_max_budget_usd", Code: "budget_exhausted"}
		}
		if got := CarriesAwayLine(k.d, in); got != k.carries {
			t.Errorf("%s: carries the line = %v, want %v", k.source, got, k.carries)
		}
		for name, mut := range map[string]func(*Input){
			"after a refusal or restriction": func(i *Input) { i.AfterDecline = true },
			"during a refusal streak":        func(i *Input) { i.RefusalStreak = 1 },
			"a resumed restriction":          func(i *Input) { i.DeclineAcknowledged = true },
			"a refused turn":                 func(i *Input) { i.Obs.ErrorClass = ErrRefused },
			"a restricted turn":              func(i *Input) { i.Obs.ErrorClass = ErrRestricted },
		} {
			after := in
			mut(&after)
			if CarriesAwayLine(k.d, after) {
				t.Errorf("%s carries the line for %s", k.source, name)
			}
		}
	}
	for _, d := range []Decision{
		{Action: Wake, Reason: "a new kind"}, {Action: Reprompt, Reason: "a new kind"}, {Action: "a new action"}, {Action: None}, {Action: AwaitUser}, {Action: Stop},
	} {
		for _, class := range []ErrorClass{"", ErrNone, ErrNetwork, "a new class"} {
			if CarriesAwayLine(d, Input{Obs: Observation{State: Idle, ErrorClass: class}}) {
				t.Errorf("%+v with class %q carries the line by default", d, class)
			}
		}
	}
	if d := (Decision{Action: Reprompt, Reason: "error: a new class"}); CarriesAwayLine(d, Input{Obs: Observation{State: Error, ErrorClass: "a new class"}}) {
		t.Error("a re-prompt for an unlisted error class carries the line")
	}
}

func TestThePromptKindTableNamesEveryPromptInTheSource(t *testing.T) {
	want := map[string]bool{}
	for _, k := range promptKinds {
		want[k.source] = false
	}
	var files []string
	for _, dir := range []string{".", filepath.Join("..", "supervise")} {
		found, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(found) == 0 {
			t.Fatalf("%s: %v", dir, err)
		}
		files = append(files, found...)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		text := func(n ast.Node) string {
			var b bytes.Buffer
			if err := printer.Fprint(&b, set, n); err != nil {
				t.Fatal(err)
			}
			return b.String()
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || lit.Type == nil || !slices.Contains([]string{"Decision", "decide.Decision"}, text(lit.Type)) {
				return true
			}
			action, reason := "", ""
			for _, e := range lit.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					t.Errorf("%s: a decision without field names", set.Position(lit.Pos()))
					return true
				}
				switch text(kv.Key) {
				case "Action":
					action = strings.TrimPrefix(text(kv.Value), "decide.")
				case "Reason":
					reason = text(kv.Value)
				}
			}
			if reason == "" || slices.Contains([]string{"", "None", "AwaitUser", "Stop"}, action) {
				return true
			}
			if _, ok := want[action+" "+reason]; !ok {
				t.Errorf("%s: the prompt kind %q is not in the table, so nobody decided whether it carries the away line", set.Position(lit.Pos()), action+" "+reason)
			}
			want[action+" "+reason] = true
			return true
		})
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("the table names %q, which the source no longer has", k)
		}
	}
}

func TestWhatSettlesADecline(t *testing.T) {
	declined := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	before, after := declined.Add(-time.Minute), declined.Add(time.Minute)
	for name, tc := range map[string]struct {
		obs    Observation
		tells  bool
		person time.Time
		want   bool
	}{
		"tells: a later turn ended normally":      {Observation{State: Idle, TurnCompletedAt: after}, true, time.Time{}, true},
		"tells: an interrupted turn":              {Observation{State: Idle}, true, after, false},
		"tells: a turn that ended before":         {Observation{State: Idle, TurnCompletedAt: before}, true, after, false},
		"tells: a session that is gone":           {Observation{State: Idle, Gone: true, TurnCompletedAt: after}, true, after, false},
		"tells: a turn still running":             {Observation{State: Active, TurnCompletedAt: after}, true, after, false},
		"cannot tell: nobody stepped in":          {Observation{State: Idle, TurnCompletedAt: after}, false, time.Time{}, false},
		"cannot tell: a person stepped in before": {Observation{State: Idle}, false, before, false},
		"cannot tell: a person stepped in after":  {Observation{State: Idle}, false, after, true},
		"cannot tell: still in error":             {Observation{State: Error}, false, after, false},
		"cannot tell: gone, a person stepped in":  {Observation{State: Idle, Gone: true}, false, after, false},
	} {
		if got := DeclineSettled(declined, tc.obs, tc.tells, tc.person); got != tc.want {
			t.Errorf("%s: settled = %v, want %v", name, got, tc.want)
		}
	}
	for name, tc := range map[string]struct {
		declined, person, sent time.Time
		want                   bool
	}{
		"resumed, nothing sent since": {declined, after, before, true},
		"resumed, then a prompt":      {declined, after, after.Add(time.Minute), false},
		"not resumed":                 {declined, before, before, false},
		"no decline recorded":         {time.Time{}, after, before, false},
	} {
		if got := SameDecline(tc.declined, tc.person, tc.sent); got != tc.want {
			t.Errorf("%s: same decline = %v, want %v", name, got, tc.want)
		}
	}
}
