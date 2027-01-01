package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestACPGateNamesUnknownUpdateKindsOnce(t *testing.T) {
	for name, g := range acpPromptingGates(t) {
		t.Run(name, func(t *testing.T) {
			for _, kind := range []string{"example_future_update", "example.other-kind", "example_future_update", "example future update", "exemple_mise_à_jour", strings.Repeat("k", 33), "example/path"} {
				acpTestReceive(t, g, acpUnknownUpdate(acpFixtureSession, kind))
			}
			out := g.Outcome()
			if want := []string{"example_future_update", "example.other-kind"}; !reflect.DeepEqual(out.UnknownKinds, want) {
				t.Fatalf("named kinds = %q, want %q", out.UnknownKinds, want)
			}
			if !out.UnnamedKinds {
				t.Fatal("kinds that cannot be named were not counted as unnamed")
			}
			if strings.Contains(fmt.Sprintf("%+v", out), "fictional later-version detail") {
				t.Fatal("the outcome keeps an unknown update's content")
			}
		})
	}
}

func TestACPGateBoundsNamedUnknownUpdateKinds(t *testing.T) {
	g := acpPromptingGates(t)["generic"]
	for i := 0; i < acpUnknownKindNameLimit; i++ {
		acpTestReceive(t, g, acpUnknownUpdate(acpFixtureSession, fmt.Sprintf("example_kind_%d", i)))
	}
	if out := g.Outcome(); len(out.UnknownKinds) != acpUnknownKindNameLimit || out.UnnamedKinds {
		t.Fatalf("after %d kinds: %d named, unnamed=%t", acpUnknownKindNameLimit, len(out.UnknownKinds), out.UnnamedKinds)
	}
	acpTestReceive(t, g, acpUnknownUpdate(acpFixtureSession, "example_kind_0"))
	if g.Outcome().UnnamedKinds {
		t.Fatal("a kind already named was counted as unnamed")
	}
	acpTestReceive(t, g, acpUnknownUpdate(acpFixtureSession, "example_one_too_many"))
	if out := g.Outcome(); len(out.UnknownKinds) != acpUnknownKindNameLimit || !out.UnnamedKinds {
		t.Fatalf("past the limit: %d named, unnamed=%t", len(out.UnknownKinds), out.UnnamedKinds)
	}
}

func TestGenericACPRunnerReportsUnknownUpdateKindsAsUnrecognizedShapes(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	run := func(push string) *Antigravity {
		env := map[string]string{}
		if push != "" {
			env["KEEPGOING_GENERIC_ACP_PUSH"] = push
			env["KEEPGOING_GENERIC_ACP_PUSH_AT"] = "during-prompt"
			env["KEEPGOING_GENERIC_ACP_PUSH_COUNT"] = "3"
		}
		a := newGenericACPTestRunner(t, target, root, env)
		if err := a.Send(context.Background(), "example task", adapter.ModeAuto); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if obs := waitGenericACPSettled(t, a); obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
			t.Fatalf("obs = %+v", obs)
		}
		return a
	}
	a := run(acpUnknownUpdate(genericACPSession, "example_future_update"))
	shapes := a.UnrecognizedShapes()
	want := []adapter.UnrecognizedShape{{Source: "acp", Kind: "enum_value", Key: "session_update:example_future_update"}}
	if !reflect.DeepEqual(shapes, want) {
		t.Fatalf("shapes = %+v, want %+v", shapes, want)
	}
	for _, s := range shapes {
		if !state.ValidUnrecognizedShapeSource(s.Source) || !state.ValidUnrecognizedShapeKind(s.Kind) || state.SanitizeShapeKey(s.Key) != s.Key {
			t.Fatalf("the unrecognized-shapes record would not keep %+v as it is", s)
		}
	}
	unnamed := run(acpUnknownUpdate(genericACPSession, "example future update"))
	if got, want := unnamed.UnrecognizedShapes(), []adapter.UnrecognizedShape{{Source: "acp", Kind: "enum_value", Key: "session_update_unnamed"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shapes for a kind that cannot be named = %+v, want %+v", got, want)
	}
	if got := run("").UnrecognizedShapes(); len(got) != 0 {
		t.Fatalf("a turn with no unknown kind still reports %+v", got)
	}
}

func TestACPUnknownKindsRecordIsReadStrictly(t *testing.T) {
	const turn = "example-turn"
	for name, body := range map[string]string{
		"another turn":    `{"version":1,"turn":"another-turn","kinds":["example_kind"],"unnamed":false}`,
		"content as kind": `{"version":1,"turn":"example-turn","kinds":["fictional later-version detail"],"unnamed":false}`,
		"repeated kind":   `{"version":1,"turn":"example-turn","kinds":["example_kind","example_kind"],"unnamed":false}`,
		"too many kinds":  `{"version":1,"turn":"example-turn","kinds":["k0","k1","k2","k3","k4","k5","k6","k7","k8","k9","k10","k11","k12","k13","k14","k15","k16"],"unnamed":false}`,
		"extra field":     `{"version":1,"turn":"example-turn","kinds":["example_kind"],"unnamed":false,"content":"fictional"}`,
		"another version": `{"version":2,"turn":"example-turn","kinds":["example_kind"],"unnamed":false}`,
		"kinds not list":  `{"version":1,"turn":"example-turn","kinds":"example_kind","unnamed":false}`,
		"unnamed missing": `{"version":1,"turn":"example-turn","kinds":["example_kind"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			if err := os.WriteFile(dir.path(acpUnknownKindsName), []byte(body+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if kinds, unnamed := dir.acpUnknownKinds(turn); len(kinds) != 0 || unnamed {
				t.Fatalf("read %q unnamed=%t from a record that must be ignored", kinds, unnamed)
			}
		})
	}
	dir := Dir(t.TempDir())
	if err := dir.saveACPUnknownKinds(turn, []string{"example_kind"}, true); err != nil {
		t.Fatal(err)
	}
	if kinds, unnamed := dir.acpUnknownKinds(turn); !reflect.DeepEqual(kinds, []string{"example_kind"}) || !unnamed {
		t.Fatalf("round trip = %q unnamed=%t", kinds, unnamed)
	}
	empty := Dir(t.TempDir())
	if err := empty.saveACPUnknownKinds(turn, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(empty.path(acpUnknownKindsName)); !os.IsNotExist(err) {
		t.Fatalf("a turn with no unknown kind wrote a record (err=%v)", err)
	}
}
