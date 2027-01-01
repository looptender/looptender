package bb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func showOptions(status, provider, model, reasoning string) string {
	return fmt.Sprintf(`{"thread":{"id":"thr_example123","status":%q,"providerId":%q,"queuedMessageCount":0,"activeBackgroundAgentCount":0,"archivedAt":null},"executionOptions":{"model":%q,"reasoningLevel":%q,"permissionMode":"accept-edits"}}`, status, provider, model, reasoning)
}

type inPlaceBB struct {
	shows   []string
	update  string
	updErr  error
	calls   []string
	showsAt int
}

func (f *inPlaceBB) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[1] {
	case "show":
		if f.showsAt >= len(f.shows) {
			return []byte(`{"ok":false,"error":{"code":"internal"}}`), errors.New("exit 1")
		}
		s := f.shows[f.showsAt]
		f.showsAt++
		if s == "fail" {
			return nil, errors.New("exit 1")
		}
		return []byte(s), nil
	case "update":
		return []byte(f.update), f.updErr
	}
	return nil, errors.New("unexpected command")
}

func TestSetModelSendsTheEffortOnlyWhenThereIsOne(t *testing.T) {
	for effort, want := range map[string]string{
		"":     "thread update thr_example123 --json --model example-small-model",
		"high": "thread update thr_example123 --json --model example-small-model --reasoning-level high",
	} {
		f := inPlaceBB{update: `{"ok":true}`}
		if err := NewWithRunner(config.BB{Thread: "thr_example123"}, f.run).SetModel(context.Background(), "example-small-model", effort); err != nil || len(f.calls) != 1 || f.calls[0] != want {
			t.Errorf("%q: %v %q", effort, err, f.calls)
		}
	}
}

func TestSwitchInPlace(t *testing.T) {
	want := decide.InPlaceWant{Provider: "claude-code", Model: "example-small-model", Reasoning: "low"}
	large := showOptions("error", "claude-code", "example-large-model", "high")
	small := showOptions("error", "claude-code", "example-small-model", "low")
	update := "thread update thr_example123 --json --model example-small-model --reasoning-level low"
	for name, tc := range map[string]struct {
		bb    inPlaceBB
		v     decide.InPlaceVerdict
		calls int
	}{
		"confirmed":                  {inPlaceBB{shows: []string{large, small}, update: `{"ok":true}`}, decide.InPlaceConfirmed, 3},
		"update timed out but took":  {inPlaceBB{shows: []string{large, small}, updErr: errors.New("signal: killed")}, decide.InPlaceConfirmed, 3},
		"update reported, no change": {inPlaceBB{shows: []string{large, large}, update: `{"ok":true}`}, decide.InPlaceUnknown, 3},
		"refused, nothing changed":   {inPlaceBB{shows: []string{large, large}, update: `{"ok":false,"error":{"code":"invalid_model"}}`, updErr: errors.New("exit 1")}, decide.InPlaceRefused, 3},
		"refused, read fails":        {inPlaceBB{shows: []string{large, "fail"}, update: `{"ok":false,"error":{"code":"invalid_model"}}`}, decide.InPlaceUnknown, 3},
		"cannot read afterwards":     {inPlaceBB{shows: []string{large, "fail"}, update: `{"ok":true}`}, decide.InPlaceUnknown, 3},
		"already on the model":       {inPlaceBB{shows: []string{small}}, decide.InPlaceAlreadySet, 1},
		"mid-turn":                   {inPlaceBB{shows: []string{showOptions("active", "claude-code", "example-large-model", "high")}}, decide.InPlaceNotIdle, 1},
		"other provider":             {inPlaceBB{shows: []string{showOptions("error", "codex", "example-large-model", "high")}}, decide.InPlaceOtherProvider, 1},
		"no execution options":       {inPlaceBB{shows: []string{`{"thread":{"status":"error","providerId":"claude-code"},"executionOptions":null}`}}, decide.InPlaceUnreadable, 1},
		"archived":                   {inPlaceBB{shows: []string{`{"thread":{"status":"idle","providerId":"claude-code","archivedAt":1},"executionOptions":{"model":"example-large-model"}}`}}, decide.InPlaceUnreadable, 1},
		"show fails":                 {inPlaceBB{shows: []string{"fail"}}, decide.InPlaceUnreadable, 1},
	} {
		f := tc.bb
		a := NewWithRunner(config.BB{Thread: "thr_example123"}, f.run)
		if got := a.SwitchInPlace(context.Background(), want); got != tc.v {
			t.Errorf("%s: %s, want %s", name, got, tc.v)
		}
		if len(f.calls) != tc.calls {
			t.Errorf("%s: calls %q", name, f.calls)
			continue
		}
		if tc.calls == 3 && f.calls[1] != update {
			t.Errorf("%s: update %q", name, f.calls[1])
		}
		for _, c := range f.calls {
			if strings.Contains(c, "spawn") || strings.Contains(c, "tell") || strings.Contains(c, "permission") || strings.Contains(c, "provider") {
				t.Errorf("%s: %q", name, c)
			}
		}
	}
	f := inPlaceBB{shows: []string{showOptions("idle", "claude-code", "example-large-model", "high"), showOptions("idle", "claude-code", "example-large-model", "low")}, update: `{"ok":true}`}
	a := NewWithRunner(config.BB{Thread: "thr_example123"}, f.run)
	if got := a.SwitchInPlace(context.Background(), decide.InPlaceWant{Reasoning: "low"}); got != decide.InPlaceConfirmed || f.calls[1] != "thread update thr_example123 --json --reasoning-level low" {
		t.Errorf("reasoning only: %s %q", got, f.calls)
	}
}
