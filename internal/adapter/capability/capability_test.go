package capability

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/process"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

const root = "../../.."

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func parse(t *testing.T, rel string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, rel), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestEveryObservationFieldIsListed(t *testing.T) {
	fields := map[string]bool{}
	typ := reflect.TypeOf(decide.Observation{})
	for i := 0; i < typ.NumField(); i++ {
		fields[typ.Field(i).Name] = true
	}
	want := append([]string{}, ObservationFields...)
	sort.Strings(want)
	if got := sorted(fields); !reflect.DeepEqual(got, want) {
		t.Fatalf("decide.Observation has fields %v; capability.ObservationFields lists %v. Add the field, then add it to the Inputs of each adapter that sets it and update docs/adapters.md.", got, want)
	}
}

func TestAdapterInputsMatchTheirCode(t *testing.T) {
	known := map[string]bool{}
	for _, f := range ObservationFields {
		known[f] = true
	}
	for _, a := range Adapters {
		if !a.Registered {
			if len(a.Inputs) != 0 {
				t.Errorf("%s is not registered and cannot report inputs", a.ID)
			}
			continue
		}
		if spec, ok := runner.SpecFor(a.ID); ok {
			want := append([]string{}, a.Inputs...)
			sort.Strings(want)
			if got := spec.ObservationInputs(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: its specification can produce Observation fields %v; the capability table lists %v. Update Inputs, the matrix rows the new input serves, and docs/adapters.md.", a.ID, got, want)
			}
			continue
		}
		used := map[string]bool{}
		for _, file := range a.Files {
			ast.Inspect(parse(t, file), func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					if known[x.Sel.Name] {
						used[x.Sel.Name] = true
					}
				case *ast.KeyValueExpr:
					if id, ok := x.Key.(*ast.Ident); ok && known[id.Name] {
						used[id.Name] = true
					}
				}
				return true
			})
		}
		want := append([]string{}, a.Inputs...)
		sort.Strings(want)
		if got := sorted(used); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: code refers to Observation fields %v; the capability table lists %v. Update Inputs, the matrix rows the new input serves, and docs/adapters.md.", a.ID, got, want)
		}
	}
}

func caseStrings(t *testing.T, rel, function string) []string {
	t.Helper()
	found := map[string]bool{}
	for _, decl := range parse(t, rel).Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != function {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if c, ok := n.(*ast.CaseClause); ok {
				for _, e := range c.List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						found[s] = true
					}
				}
			}
			return true
		})
	}
	if len(found) == 0 {
		t.Fatalf("%s: no case strings found in %s; the check needs updating", rel, function)
	}
	return sorted(found)
}

func TestRegisteredAdaptersMatchTheFactory(t *testing.T) {
	want := map[string]bool{}
	for _, a := range Adapters {
		if a.Registered {
			want[a.ID] = true
		}
	}
	built := map[string]bool{}
	for _, name := range caseStrings(t, "internal/adapter/factory/factory.go", "New") {
		built[name] = true
	}
	for _, spec := range runner.Specs() {
		built[spec.Name] = true
	}
	if a, err := factory.New(definedAgent(t, ""), t.TempDir(), "primary"); err == nil && a.Name() == config.CustomAdapter {
		built[config.CustomAdapter] = true
	}
	if got := sorted(built); !reflect.DeepEqual(got, sorted(want)) {
		t.Fatalf("the factory builds %v; the capability table registers %v. A new adapter needs a column in every row.", got, sorted(want))
	}
}

func TestSessionEvidenceMatchesTheCheck(t *testing.T) {
	want := map[string]bool{}
	for _, a := range Adapters {
		if a.SessionEvidence {
			want[a.ID] = true
		}
	}
	recorded := map[string]bool{}
	for _, name := range caseStrings(t, "internal/supervise/graph.go", "graphSessionOf") {
		recorded[name] = true
	}
	for _, a := range Adapters {
		if runner.KeepsSessionFile(a.ID) {
			recorded[a.ID] = true
		}
	}
	if got := sorted(recorded); !reflect.DeepEqual(got, sorted(want)) {
		t.Fatalf("a check records a session for %v; the capability table says %v", got, sorted(want))
	}
	for _, a := range Adapters {
		c := byID("run_graph").Cells[a.ID]
		if a.SessionEvidence != (c.Status == Yes) {
			t.Errorf("%s: run_graph is %s but SessionEvidence is %v", a.ID, c.Status, a.SessionEvidence)
		}
	}
}

func byID(id string) Behaviour {
	for _, row := range Matrix {
		if row.ID == id {
			return row
		}
	}
	return Behaviour{}
}

func TestOptionalInterfacesMatchTheAdapters(t *testing.T) {
	dir := t.TempDir()
	built := map[string]adapter.Adapter{
		"acp":         runner.NewGenericACP(runner.AntigravityConfig{Command: []string{"absent"}}, dir),
		"antigravity": runner.NewAntigravity(runner.AntigravityConfig{Command: []string{"absent"}}, dir),
		"bb":          bb.New(config.BB{Thread: "thr_example"}),
		"claude":      runner.NewClaude(config.Claude{CLI: "absent"}, dir),
		"codex":       runner.NewCodex(config.Codex{CLI: "absent"}, dir),
		"cursor":      runner.NewCursor(config.Cursor{CLI: "absent"}, dir),
		"custom":      definedRunner(t, "", dir),
		"process":     process.New(config.Process{}),
		"sessionpipe": sessionpipe.New(config.Sessionpipe{Session: "claude-code:example", EventsFile: "absent"}, dir),
	}
	for _, a := range Adapters {
		impl, ok := built[a.ID]
		if !ok {
			if a.Registered {
				t.Errorf("%s is registered but not built by this test", a.ID)
			}
			continue
		}
		if impl.Name() != a.ID {
			t.Errorf("%s reports its name as %q", a.ID, impl.Name())
		}
		_, activates := impl.(adapter.Activator)
		_, polls := impl.(adapter.WakePoller)
		if activates != a.Activator || polls != a.WakePoller {
			t.Errorf("%s: Activator=%v WakePoller=%v; the capability table says %v and %v", a.ID, activates, polls, a.Activator, a.WakePoller)
		}
		_, retries := impl.(adapter.TurnRetrier)
		if listed := byID("turn_retry").Cells[a.ID].Status == Yes; retries != a.TurnRetrier || retries != listed {
			t.Errorf("%s: TurnRetrier=%v; the capability table says %v and the turn_retry row says %v", a.ID, retries, a.TurnRetrier, listed)
		}
		_, lanes := impl.(adapter.LaneRecoverer)
		if listed := byID("child_recovery").Cells[a.ID].Status == Yes; lanes != a.LaneRecoverer || lanes != listed {
			t.Errorf("%s: LaneRecoverer=%v; the capability table says %v and the child_recovery row says %v", a.ID, lanes, a.LaneRecoverer, listed)
		}
		_, reads := impl.(adapter.ContextReader)
		if listed := byID("context").Cells[a.ID].Status == Yes; reads != a.ContextReader || reads != listed {
			t.Errorf("%s: ContextReader=%v; the capability table says %v and the context row says %v", a.ID, reads, a.ContextReader, listed)
		}
		_, records := impl.(adapter.TurnRecorder)
		counts := false
		for _, in := range a.Inputs {
			counts = counts || in == "Turns"
		}
		if listed := byID("idle_spacing").Cells[a.ID].Status == Yes; records != a.TurnRecorder || listed != (records || counts) {
			t.Errorf("%s: TurnRecorder=%v and turn counts %v; the capability table says %v and the idle_spacing row says %v", a.ID, records, counts, a.TurnRecorder, listed)
		}
		teller, _ := impl.(adapter.TurnEndTeller)
		tells := teller != nil && teller.TellsTurnEnd()
		if listed := byID("turn_end").Cells[a.ID].Status == Yes; tells != listed {
			t.Errorf("%s: TellsTurnEnd=%v by default; the turn_end row says %v", a.ID, tells, listed)
		}
		_, stops := impl.(adapter.LaneStopper)
		if listed := byID("stop_lanes").Cells[a.ID].Status == Yes; stops != a.LaneStopper || stops != listed {
			t.Errorf("%s: LaneStopper=%v; the capability table says %v and the stop_lanes row says %v", a.ID, stops, a.LaneStopper, listed)
		}
	}
	if _, unsupported := process.New(config.Process{}).Stop(t.Context()).(adapter.ErrUnsupported); !unsupported || byID("stop").Cells["process"].Status != Partial {
		t.Error("process stop without a stop command should be unsupported and listed as partial")
	}
}

func TestCellsAreCompleteAndTheirReferencesExist(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range Matrix {
		if seen[row.ID] || row.Title == "" || row.What == "" {
			t.Errorf("row %q is duplicated or incomplete", row.ID)
		}
		seen[row.ID] = true
		if len(row.Cells) != len(Adapters) {
			t.Errorf("%s has %d cells for %d adapters", row.ID, len(row.Cells), len(Adapters))
		}
		for _, a := range Adapters {
			c, ok := row.Cells[a.ID]
			where := row.ID + "/" + a.ID
			if !ok || c.Note == "" {
				t.Errorf("%s: missing cell or note", where)
				continue
			}
			switch c.Status {
			case Yes, Partial:
				if c.Evidence == None || len(c.Refs) == 0 {
					t.Errorf("%s: an implemented behaviour needs evidence and a reference", where)
				}
				if !a.Registered {
					t.Errorf("%s: an unregistered adapter cannot implement a behaviour", where)
				}
			case NA:
				if c.Evidence != None {
					t.Errorf("%s: a behaviour that does not apply has no evidence level", where)
				}
			case Missing:
			default:
				t.Errorf("%s: unknown status %q", where, c.Status)
			}
			if c.Evidence != Live && c.Evidence != Fixture && c.Evidence != None {
				t.Errorf("%s: unknown evidence %q", where, c.Evidence)
			}
			for _, r := range c.Refs {
				path, _, _ := strings.Cut(r.Path, "#")
				body, err := os.ReadFile(filepath.Join(root, path))
				if err != nil {
					t.Errorf("%s: reference %s does not exist", where, r.Path)
					continue
				}
				if r.Test != "" && !regexp.MustCompile(`(?m)^func `+regexp.QuoteMeta(r.Test)+`\(`).Match(body) {
					t.Errorf("%s: %s has no test named %s", where, path, r.Test)
				}
			}
		}
	}
}

func TestNoCellIsSilentlyReplaced(t *testing.T) {
	if len(Overwritten) != 0 {
		t.Fatalf("cells set in Matrix but replaced from customCells or sessionpipeCells: %v; move them into those tables", Overwritten)
	}
	for row, want := range map[string]Status{"idle_spacing": Partial, "reprompt": NA} {
		if got := byID(row).Cells["sessionpipe"].Status; got != want {
			t.Errorf("%s/sessionpipe is %s, want %s", row, got, want)
		}
	}
}

func TestBBEvidenceIsSplitByProvider(t *testing.T) {
	for id, p := range BBByProvider {
		row := byID(id)
		if row.ID == "" {
			t.Errorf("%s: no such row", id)
			continue
		}
		if c := row.Cells["bb"]; c.Evidence != Live {
			t.Errorf("%s: BB evidence is %s, the same on every provider; only live evidence is split", id, c.Evidence)
		}
		if p.Note == "" {
			t.Errorf("%s: say where the live evidence by provider comes from", id)
		}
		for _, e := range []Evidence{p.ClaudeCode, p.Codex} {
			if e != Live && e != Fixture {
				t.Errorf("%s: per-provider evidence %q; a BB cell with live evidence has stand-in tests for every provider", id, e)
			}
		}
	}
	for _, row := range Matrix {
		if row.Cells["bb"].Evidence == Live {
			if _, ok := BBByProvider[row.ID]; !ok {
				t.Errorf("%s: BB evidence is live but the table does not say on which provider", row.ID)
			}
		}
	}
	if len(BBProviders) != 2 || BBProviders[0].ID != "claude-code" || BBProviders[1].ID != "codex" {
		t.Fatalf("BB provider columns %v", BBProviders)
	}
}

func TestDocumentMatchesTheTable(t *testing.T) {
	const begin, end = "<!-- capability-matrix:begin -->\n", "<!-- capability-matrix:end -->"
	body, err := os.ReadFile(filepath.Join(root, "docs/adapters.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	i, j := strings.Index(text, begin), strings.Index(text, end)
	if i < 0 || j < i {
		t.Fatal("docs/adapters.md has no capability-matrix markers")
	}
	if got, want := text[i+len(begin):j], Render(); got != want {
		if os.Getenv("KEEPGOING_UPDATE_ADAPTERS_DOC") == "1" {
			if err := os.WriteFile(filepath.Join(root, "docs/adapters.md"), []byte(text[:i+len(begin)]+want+text[j:]), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		t.Fatal("docs/adapters.md does not match internal/adapter/capability. Regenerate it with: KEEPGOING_UPDATE_ADAPTERS_DOC=1 go test ./internal/adapter/capability -run TestDocumentMatchesTheTable")
	}
}

func TestSharedRunnerInputsAreAllDeclarable(t *testing.T) {
	known := map[string]bool{}
	for _, f := range ObservationFields {
		known[f] = true
	}
	used := map[string]bool{}
	ast.Inspect(parse(t, "internal/adapter/runner/spec.go"), func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if known[x.Sel.Name] {
				used[x.Sel.Name] = true
			}
		case *ast.KeyValueExpr:
			if id, ok := x.Key.(*ast.Ident); ok && known[id.Name] {
				used[id.Name] = true
			}
		}
		return true
	})
	if got, want := sorted(used), []string{"DeferredInteraction", "ErrorClass", "Evidence", "ResetsAt", "SessionLost", "State", "TurnCompletedAt", "Unfamiliar"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the shared runner refers to Observation fields %v, want %v", got, want)
	}
}

var turns = map[string][]struct {
	out  string
	exit string
}{
	"claude": {
		{`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","session_id":"00000000-0000-4000-8000-0000000000aa"}`, "0"},
		{`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"terminal_reason":"rate_limit"}`, "1"},
		{`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day_sonnet"}}` + "\n" + `{"type":"result","session_id":"00000000-0000-4000-8000-0000000000aa","subtype":"success","is_error":true,"api_error_status":429,"api_error":"usage_limit_reached"}`, "1"},
		{`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"terminal_reason":"rate_limit"}`, "1"},
		{`{"type":"result","subtype":"error_during_execution","is_error":true}`, "1"},
		{`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error":"example_new_code"}`, "1"},
		{`fictional text`, "1"},
	},
	"codex": {
		{`{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000aa"}` + "\n" + `{"type":"turn.completed"}`, "0"},
		{`{"type":"turn.failed","error":{"message":"x","code":"usage_limit_reached","status":429}}`, "1"},
		{`{"type":"turn.failed","error":{"message":"x"}}`, "1"},
		{`{"type":"turn.failed","error":{"message":"x","code":"example_new_code"}}`, "1"},
		{`fictional text`, "1"},
	},
}

func TestPortedAgentsSetExactlyTheirInputs(t *testing.T) {
	lookup := runner.ReadCodexLimits
	defer func() { runner.ReadCodexLimits = lookup }()
	runner.ReadCodexLimits = func(context.Context, string, []string) (runner.CodexLimits, error) {
		return runner.CodexLimits{Blocked: true, Windows: []runner.LimitWindow{{Name: "seven_day", UsedPercent: 100}}, ResetsAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}, nil
	}
	settings := map[string]config.Agent{
		"claude": {Adapter: "claude", Claude: &config.Claude{CLI: "absent"}},
		"codex":  {Adapter: "codex", Codex: &config.Codex{CLI: "absent"}},
	}
	for _, spec := range runner.Specs() {
		var listed []string
		for _, a := range Adapters {
			if a.ID == spec.Name {
				listed = append(listed, a.Inputs...)
			}
		}
		sort.Strings(listed)
		samples, ok := turns[spec.Name]
		if !ok || len(listed) == 0 {
			t.Errorf("%s is on the runner contract: give it turns here and a column in the table", spec.Name)
			continue
		}
		set := map[string]bool{}
		observe := func(dir string) {
			t.Helper()
			h, ok := runner.New(settings[spec.Name], dir)
			if !ok {
				t.Fatalf("%s: no runner", spec.Name)
			}
			for _, read := range []func(context.Context) (decide.Observation, error){h.Observe, h.ObserveForLaneMoves} {
				obs, err := read(t.Context())
				if err != nil {
					t.Fatalf("%s: %v", spec.Name, err)
				}
				v := reflect.ValueOf(obs)
				for i := 0; i < v.NumField(); i++ {
					if !v.Field(i).IsZero() {
						set[v.Type().Field(i).Name] = true
					}
				}
			}
		}
		observe(t.TempDir())
		for _, turn := range samples {
			dir := t.TempDir()
			for name, content := range map[string]string{"run.json": `{"pid":1,"startedAt":"2026-01-01T00:00:00Z","argv0":"absent"}`, "exit": turn.exit + "\n", "stdout": turn.out} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			observe(dir)
			if err := os.WriteFile(filepath.Join(dir, "session"), []byte("00000000-0000-4000-8000-0000000000aa\n"), 0600); err != nil {
				t.Fatal(err)
			}
			observe(dir)
		}
		if got := sorted(set); !reflect.DeepEqual(got, listed) {
			t.Errorf("%s: its runner set Observation fields %v; the capability table lists %v", spec.Name, got, listed)
		}
		for _, row := range []string{"child_awareness", "child_notice"} {
			if has := byID(row).Cells[spec.Name].Status != NA; has != spec.Capabilities.ChildWork {
				t.Errorf("%s: ChildWork=%v but the %s row is %s", spec.Name, spec.Capabilities.ChildWork, row, byID(row).Cells[spec.Name].Status)
			}
		}
		if listed := byID("stop").Cells[spec.Name].Status == Yes; listed != spec.Capabilities.Stoppable {
			t.Errorf("%s: Stoppable=%v but the stop row is %s", spec.Name, spec.Capabilities.Stoppable, byID("stop").Cells[spec.Name].Status)
		}
		if listed := byID("session_resume").Cells[spec.Name].Status == Yes; listed != spec.Capabilities.ExactResume {
			t.Errorf("%s: ExactResume=%v but the session_resume row is %s", spec.Name, spec.Capabilities.ExactResume, byID("session_resume").Cells[spec.Name].Status)
		}
		if listed := byID("error_classes").Cells[spec.Name].Status == Yes; listed != spec.Capabilities.StructuredErrors {
			t.Errorf("%s: StructuredErrors=%v but the error_classes row is %s", spec.Name, spec.Capabilities.StructuredErrors, byID("error_classes").Cells[spec.Name].Status)
		}
		if listed := byID("turn_usage").Cells[spec.Name].Status == Yes; listed != spec.Capabilities.TurnUsage {
			t.Errorf("%s: TurnUsage=%v but the turn_usage row is %s", spec.Name, spec.Capabilities.TurnUsage, byID("turn_usage").Cells[spec.Name].Status)
		}
		if listed := byID("permissions").Cells[spec.Name].Status == Yes; listed != spec.Capabilities.StructuredWaiting {
			t.Errorf("%s: StructuredWaiting=%v but the permissions row is %s", spec.Name, spec.Capabilities.StructuredWaiting, byID("permissions").Cells[spec.Name].Status)
		}
	}
}

const definedYAML = `version: 1
loop:
  name: example-loop
  state_dir: state
  prompt: Continue the loop.
  adapter: custom
  custom:
    name: example-agent
    workdir: /example/project
    definition:
      start: [absent-example-agent, run, --json]
      output: {format: json}
%s`

const definedFull = `      resume: [absent-example-agent, run, --json, --session, "{session}"]
      session: {field: session}
      finished: {exit_codes: [0], field: status, equals: [ok]}
      waiting: {exit_codes: [2], field: status, equals: [needs_input]}
      errors: {field: error.code, classes: {quota_exceeded: rate_limit}}
      limits:
        argv: [absent-example-agent, limits]
        blocked: {field: blocked, equals: ["true"]}
      capabilities: {exact_resume: true, can_be_stopped: true, structured_errors: true, structured_waiting: true}
`

func definedAgent(t *testing.T, extra string) config.Agent {
	t.Helper()
	cfg, err := config.Parse([]byte(strings.Replace(definedYAML, "%s", extra, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Loop.Agent
}

func definedRunner(t *testing.T, extra, dir string) *runner.Headless {
	t.Helper()
	h, ok := runner.New(definedAgent(t, extra), dir)
	if !ok {
		t.Fatal("no runner for the defined agent")
	}
	return h
}

func TestDefinedAgentsSetOnlyWhatTheyDeclare(t *testing.T) {
	var listed []string
	for _, a := range Adapters {
		if a.ID == config.CustomAdapter {
			listed = append(listed, a.Inputs...)
		}
	}
	sort.Strings(listed)
	full, bare := definedRunner(t, definedFull, t.TempDir()).Spec(), definedRunner(t, "", t.TempDir()).Spec()
	if got := full.ObservationInputs(); !reflect.DeepEqual(got, listed) {
		t.Fatalf("a full definition can produce %v; the capability table lists %v", got, listed)
	}
	turns := []struct{ out, exit, session string }{
		{`{"status":"ok","session":"sess_example_1"}`, "0", ""},
		{`{"status":"needs_input","session":"sess_example_1"}`, "2", ""},
		{`{"status":"failed","error":{"code":"quota_exceeded"}}`, "1", ""},
		{`fictional text`, "1", ""},
		{`fictional text`, "1", "--not-a-session"},
	}
	observed := func(extra string) []string {
		set := map[string]bool{}
		for _, turn := range turns {
			dir := t.TempDir()
			files := map[string]string{"run.json": `{"pid":1,"stopKey":"k","startedAt":"2026-01-01T00:00:00Z","argv0":"absent"}`, "exit": turn.exit + "\n", "stdout": turn.out}
			if turn.session != "" {
				files["session"] = turn.session + "\n"
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			obs, err := definedRunner(t, extra, dir).Observe(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			v := reflect.ValueOf(obs)
			for i := 0; i < v.NumField(); i++ {
				if !v.Field(i).IsZero() {
					set[v.Type().Field(i).Name] = true
				}
			}
		}
		return sorted(set)
	}
	if got, want := observed(definedFull), []string{"DeferredInteraction", "ErrorClass", "Evidence", "SessionLost", "State", "TurnCompletedAt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a full definition's runner set %v, want %v", got, want)
	}
	if got, want := observed(""), []string{"ErrorClass", "Evidence", "State"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a bare definition's runner set %v, want %v", got, want)
	}
	if got := bare.ObservationInputs(); !reflect.DeepEqual(got, []string{"ErrorClass", "Evidence", "State"}) {
		t.Errorf("a bare definition declares %v", got)
	}
	for row, declared := range map[string]bool{
		"session_resume": full.Capabilities.ExactResume && !bare.Capabilities.ExactResume,
		"stop":           full.Capabilities.Stoppable && !bare.Capabilities.Stoppable,
		"error_classes":  full.Capabilities.StructuredErrors && !bare.Capabilities.StructuredErrors,
		"permissions":    full.Capabilities.StructuredWaiting && !bare.Capabilities.StructuredWaiting,
		"probes":         true,
	} {
		if c := byID(row).Cells[config.CustomAdapter]; !declared || c.Status != Partial {
			t.Errorf("%s: a definition decides it (%v) but the cell is %s", row, declared, c.Status)
		}
	}
}
