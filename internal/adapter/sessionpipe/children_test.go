package sessionpipe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

const (
	subagent  = "ses-01JK4ABCD0001"
	delegate  = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5b"
	parentRef = harness + ":" + session
)

type childEvent struct {
	harness   string
	id        string
	parent    any
	delegated any
	typ       string
	seq       any
	at        time.Time
	data      map[string]any
}

func (c childEvent) line() string {
	h := c.harness
	if h == "" {
		h = harness
	}
	data := c.data
	if data == nil {
		data = map[string]any{}
	}
	sess := map[string]any{"id": c.id, "seq": c.seq, "cwd": "~/" + secret, "title": secret}
	if c.parent != nil {
		sess["parent_id"] = c.parent
	}
	if c.delegated != nil {
		sess["delegated_by"] = c.delegated
	}
	b, err := json.Marshal(map[string]any{
		"protocol": 1, "id": "01JD0000000000000000000000", "type": c.typ, "time": c.at.Format("2006-01-02T15:04:05.000Z"), "tier": 0,
		"harness": map[string]any{"name": h, "event": "session.created"}, "session": sess,
		"privacy": map[string]any{"rulesets": []string{}, "pii": false}, "data": data,
	})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func sub(typ string, seq int, at time.Time, data map[string]any) string {
	return childEvent{id: subagent, parent: session, typ: typ, seq: seq, at: at, data: data}.line()
}

func asked(typ string, seq int, at time.Time, data map[string]any) string {
	return childEvent{harness: "codex", id: delegate, delegated: parentRef, typ: typ, seq: seq, at: at, data: data}.line()
}

func newChildFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.a = New(config.Sessionpipe{Session: parentRef, EventsFile: f.file, Children: config.SessionpipeChildrenObserved}, f.a.dir)
	f.a.CheckAt(t0)
	f.append(line("session.started", 1, t0, nil))
	return f
}

func TestObservedChildrenCountAsChildWork(t *testing.T) {
	min := time.Minute
	for _, tc := range []struct {
		name       string
		lines      []string
		at         time.Duration
		working    int
		unverified bool
	}{
		{"no child named", nil, min, 0, false},
		{"a subagent's session start is settled", []string{sub("session.started", 0, t0, map[string]any{"source": "fork"})}, min, 0, false},
		{"a subagent in a turn", []string{sub("session.started", 0, t0, nil), sub("turn.started", 1, t0, nil)}, min, 1, false},
		{"a heartbeat keeps it working", []string{sub("turn.started", 1, t0, nil), sub("session.heartbeat", 2, t0.Add(8*min), nil)}, 12 * min, 1, false},
		{"a finished turn settles it", []string{sub("turn.started", 1, t0, nil), sub("turn.ended", 2, t0, map[string]any{"reason": "stop"})}, min, 0, false},
		{"an interrupted turn settles it", []string{sub("turn.started", 1, t0, nil), sub("turn.ended", 2, t0, map[string]any{"reason": "interrupt"})}, min, 0, false},
		{"an errored turn settles it", []string{sub("turn.started", 1, t0, nil), sub("turn.ended", 2, t0, map[string]any{"reason": "error"})}, min, 0, false},
		{"a turn end of an unknown reason changes nothing", []string{sub("turn.started", 1, t0, nil), sub("turn.ended", 2, t0, map[string]any{"reason": secret})}, min, 1, false},
		{"background work after a turn", []string{sub("turn.ended", 1, t0, map[string]any{"reason": "stop", "background": 2})}, min, 1, false},
		{"waiting on a person", []string{sub("turn.ended", 1, t0, map[string]any{"reason": "stop"}),
			sub("attention.needed", 2, t0, map[string]any{"kind": "permission", "attention_id": "att-1"})}, min, 1, false},
		{"a cleared question settles it", []string{sub("turn.ended", 1, t0, map[string]any{"reason": "stop"}),
			sub("attention.needed", 2, t0, map[string]any{"kind": "question", "attention_id": "att-1"}),
			sub("attention.cleared", 3, t0, map[string]any{"attention_id": "att-1"})}, min, 0, false},
		{"a session start does not answer a question", []string{sub("attention.needed", 1, t0, map[string]any{"kind": "question", "attention_id": "att-1"}),
			sub("session.started", 2, t0, nil)}, min, 1, false},
		{"an ended session settles it", []string{sub("turn.started", 1, t0, nil), sub("session.ended", 2, t0, nil)}, min, 0, false},
		{"a forgotten session settles it", []string{sub("turn.started", 1, t0, nil), sub("session.forgotten", 2, t0, nil)}, min, 0, false},
		{"a working child gone silent is unverified", []string{sub("turn.started", 1, t0, nil)}, 12 * min, 0, true},
		{"a settled child gone silent stays settled", []string{sub("turn.ended", 1, t0, map[string]any{"reason": "stop"})}, 12 * min, 0, false},
		{"first seen by a cleared attention is not known settled", []string{sub("attention.cleared", 4, t0, map[string]any{"attention_id": "att-1"})}, min, 1, false},
		{"a lower sequence is not applied", []string{sub("turn.ended", 5, t0, map[string]any{"reason": "stop"}), sub("turn.started", 4, t0, nil)}, min, 0, false},
		{"an asked session of another harness", []string{asked("session.started", 0, t0, nil), asked("turn.started", 1, t0, nil)}, min, 1, false},
		{"an asked session that answered", []string{asked("turn.started", 1, t0, nil), asked("turn.ended", 2, t0, map[string]any{"reason": "stop"})}, min, 0, false},
		{"a subagent and an asked session", []string{sub("turn.started", 1, t0, nil), asked("turn.started", 1, t0, nil)}, min, 2, false},
		{"another session's subagent", []string{childEvent{id: subagent, parent: other, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"the same parent id in another harness", []string{childEvent{harness: "opencode", id: subagent, parent: session, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"asked by another session", []string{childEvent{id: delegate, delegated: harness + ":" + other, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"asked by the bare id", []string{childEvent{id: delegate, delegated: session, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"a null parent", []string{lineFor(other, 0, "turn.started", 1, t0, nil)}, min, 0, false},
		{"a parent id that is not a string", []string{childEvent{id: subagent, parent: 7, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"a child with no sequence", []string{childEvent{id: subagent, parent: session, typ: "turn.started", seq: nil, at: t0}.line()}, min, 0, false},
		{"a child id outside the id characters", []string{childEvent{id: "an id with " + secret, parent: session, typ: "turn.started", seq: 1, at: t0}.line()}, min, 0, false},
		{"an extension event", []string{sub("example.extension", 1, t0, nil)}, min, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChildFixture(t)
			f.append(tc.lines...)
			o := f.observe(t0.Add(tc.at))
			if tc.at < f.a.staleAfter && o.State != decide.Idle {
				t.Fatalf("the observed session reads %s, want idle", o.State)
			}
			if tc.at >= f.a.staleAfter {
				f.append(line("session.heartbeat", 2, t0.Add(tc.at), nil), line("turn.ended", 3, t0.Add(tc.at), map[string]any{"reason": "stop"}))
				o = f.observe(t0.Add(tc.at))
			}
			if o.ActiveChildren != tc.working || o.ChildrenUnverified != tc.unverified {
				t.Fatalf("working %d unverified %v, want %d %v", o.ActiveChildren, o.ChildrenUnverified, tc.working, tc.unverified)
			}
			wake := decide.Decide(decide.Input{ObservedOnly: true, ObservedWake: true, Obs: o, Control: decide.Control{Enabled: true}, InWindow: true,
				SinceWake: time.Hour, MaxNudges: 3, MaxReprompts: 3})
			if settled := tc.working == 0 && !tc.unverified; (wake.Action == decide.Wake) != settled {
				t.Fatalf("a loop that opted in to idle wakes gets %s (%q) with working %d unverified %v", wake.Action, wake.Reason, tc.working, tc.unverified)
			}
		})
	}
}

func TestChildrenAreNotReadWithoutTheKey(t *testing.T) {
	f := newFixture(t)
	f.append(line("session.started", 1, t0, nil), sub("turn.started", 1, t0, nil), asked("turn.started", 1, t0, nil))
	o := f.observe(t0.Add(time.Minute))
	if o.State != decide.Idle || o.ActiveChildren != 0 || o.ChildrenUnverified {
		t.Fatalf("without sessionpipe.children: %s working %d unverified %v, want idle 0 false", o.State, o.ActiveChildren, o.ChildrenUnverified)
	}
	s := f.a.load()
	if s.Version != readStateVersion || len(s.Children) != 0 {
		t.Fatalf("without the key the record is version %d with %d children, want %d and none", s.Version, len(s.Children), readStateVersion)
	}
	b, err := os.ReadFile(f.a.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "child") {
		t.Fatalf("without the key the record names children: %s", b)
	}
}

func TestChildRecordKeepsOnlyDigests(t *testing.T) {
	f := newChildFixture(t)
	f.append(sub("turn.started", 1, t0, map[string]any{"turn_id": "turn-" + secret}),
		sub("attention.needed", 2, t0, map[string]any{"kind": "question", "attention_id": "att-private-1"}),
		asked("turn.started", 1, t0, nil))
	if o := f.observe(t0.Add(time.Minute)); o.ActiveChildren != 2 {
		t.Fatalf("working %d, want 2", o.ActiveChildren)
	}
	b, err := os.ReadFile(f.a.statePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{subagent, delegate, session, "codex", "att-private-1", secret} {
		if strings.Contains(string(b), private) {
			t.Errorf("the reader's record keeps %q: %s", private, b)
		}
	}
	s := f.a.load()
	if s.Version != childStateVersion || len(s.Children) != 2 || s.Children[0].ID != idToken(harness+":"+subagent) || s.Children[1].ID != idToken("codex:"+delegate) {
		t.Fatalf("the record is %+v, want version %d and the two children as digests", s, childStateVersion)
	}
}

func TestChildSetIsBoundedAndOverflowIsUnverified(t *testing.T) {
	child := func(n int, typ string, seq int, data map[string]any) string {
		return childEvent{id: fmt.Sprintf("ses-child-%02d", n), parent: session, typ: typ, seq: seq, at: t0, data: data}.line()
	}
	stop := map[string]any{"reason": "stop"}
	t.Run("a settled child makes room", func(t *testing.T) {
		f := newChildFixture(t)
		for n := range maxChildren {
			f.append(child(n, "turn.started", 1, nil))
		}
		f.append(child(3, "turn.ended", 2, stop), child(maxChildren, "turn.started", 1, nil))
		o := f.observe(t0.Add(time.Minute))
		if o.ActiveChildren != maxChildren || o.ChildrenUnverified {
			t.Fatalf("working %d unverified %v, want %d false", o.ActiveChildren, o.ChildrenUnverified, maxChildren)
		}
		if s := f.a.load(); len(s.Children) != maxChildren || s.ChildOverflow {
			t.Fatalf("%d children kept, overflow %v", len(s.Children), s.ChildOverflow)
		}
	})
	t.Run("one working child too many is unverified for good", func(t *testing.T) {
		f := newChildFixture(t)
		for n := range maxChildren + 1 {
			f.append(child(n, "turn.started", 1, nil))
		}
		if o := f.observe(t0.Add(time.Minute)); !o.ChildrenUnverified || o.ActiveChildren != maxChildren {
			t.Fatalf("working %d unverified %v, want %d true", o.ActiveChildren, o.ChildrenUnverified, maxChildren)
		}
		for n := range maxChildren + 1 {
			f.append(child(n, "session.ended", 2, nil))
		}
		o := f.observe(t0.Add(2 * time.Minute))
		if !o.ChildrenUnverified || o.ActiveChildren != 0 {
			t.Fatalf("after every child ended: working %d unverified %v, want 0 true", o.ActiveChildren, o.ChildrenUnverified)
		}
		if s := f.a.load(); len(s.Children) != maxChildren {
			t.Fatalf("%d children kept, want %d", len(s.Children), maxChildren)
		}
	})
}

func TestChildRecordVersions(t *testing.T) {
	stateDir := func(f *fixture) string { return f.a.dir }
	with := func(f *fixture, children string) *Adapter {
		a := New(config.Sessionpipe{Session: parentRef, EventsFile: f.file, Children: children}, stateDir(f))
		a.CheckAt(t0.Add(time.Minute))
		return a
	}
	t.Run("turning the key on keeps what was read", func(t *testing.T) {
		f := newFixture(t)
		f.append(line("session.started", 1, t0, nil), line("attention.needed", 2, t0, map[string]any{"kind": "question", "attention_id": "att-1"}))
		if o := f.observe(t0); !o.AwaitingInput {
			t.Fatalf("before the key: %+v", o)
		}
		f.a = with(f, config.SessionpipeChildrenObserved)
		f.append(sub("turn.started", 1, t0, nil))
		o := f.observe(t0.Add(time.Minute))
		if o.State != decide.Active || !o.AwaitingInput || o.ActiveChildren != 1 {
			t.Fatalf("after the key: %s awaiting %v working %d, want the question kept and one child", o.State, o.AwaitingInput, o.ActiveChildren)
		}
	})
	t.Run("turning the key off forgets the children and writes the earlier version", func(t *testing.T) {
		f := newChildFixture(t)
		f.append(sub("turn.started", 1, t0, nil))
		if o := f.observe(t0.Add(time.Minute)); o.ActiveChildren != 1 {
			t.Fatalf("working %d, want 1", o.ActiveChildren)
		}
		f.a = with(f, "")
		if o := f.observe(t0.Add(time.Minute)); o.State != decide.Idle || o.ActiveChildren != 0 || o.ChildrenUnverified {
			t.Fatalf("with the key off: %+v", o)
		}
		var saved struct {
			Version  int
			Children []json.RawMessage
		}
		b, err := os.ReadFile(filepath.Join(stateDir(f), ReadStateFile))
		if err != nil || json.Unmarshal(b, &saved) != nil || saved.Version != readStateVersion || saved.Children != nil {
			t.Fatalf("the record is %s (%v), want version %d with no children", b, err, readStateVersion)
		}
		f.a = with(f, config.SessionpipeChildrenObserved)
		if o := f.observe(t0.Add(time.Minute)); o.ActiveChildren != 0 || o.ChildrenUnverified {
			t.Fatalf("with the key on again the forgotten child is back: %+v", o)
		}
	})
	t.Run("a record that cannot be a child record is not interpreted", func(t *testing.T) {
		for name, mut := range map[string]func(*readState){
			"a later version":                 func(s *readState) { s.Version = childStateVersion + 1 },
			"children in the earlier version": func(s *readState) { s.Version = readStateVersion },
			"a child id that is no digest":    func(s *readState) { s.Children[0].ID = subagent },
			"an unknown phase":                func(s *readState) { s.Children[0].Phase = secret },
			"a negative sequence":             func(s *readState) { s.Children[0].LastSeq = -1 },
			"too many children": func(s *readState) {
				for len(s.Children) <= maxChildren {
					s.Children = append(s.Children, s.Children[0])
				}
			},
		} {
			f := newChildFixture(t)
			f.append(sub("turn.started", 1, t0, nil))
			f.observe(t0.Add(time.Minute))
			s := f.a.load()
			mut(&s)
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.a.statePath(), b, 0o600); err != nil {
				t.Fatal(err)
			}
			o, err := f.a.Observe(t.Context())
			if err == nil || o.State != decide.Unknown {
				t.Errorf("%s: read as %s with error %v, want unknown and an error", name, o.State, err)
			}
			after, _ := os.ReadFile(f.a.statePath())
			if string(after) != string(b) {
				t.Errorf("%s: the record was rewritten", name)
			}
		}
	})
}

func TestReplacedFileLeavesChildWorkUnverified(t *testing.T) {
	f := newChildFixture(t)
	f.append(sub("turn.started", 1, t0, nil), sub("turn.ended", 2, t0, map[string]any{"reason": "stop"}))
	if o := f.observe(t0.Add(time.Minute)); o.State != decide.Idle || o.ChildrenUnverified {
		t.Fatalf("before the file was replaced: %+v", o)
	}
	if err := os.WriteFile(f.file, []byte(line("session.started", 9, t0.Add(time.Minute), nil)), 0o600); err != nil {
		t.Fatal(err)
	}
	f.observe(t0.Add(2 * time.Minute))
	if s := f.a.load(); !s.ChildOverflow {
		t.Fatalf("after the file was replaced the child set is not marked unverified: %+v", s)
	}
}

func TestUpstreamForkShapeNamesItsParent(t *testing.T) {
	const fork = `{"protocol":1,"id":"01ARZ3NDEKTSV4RRFFQ69G5FAV","time":"2026-11-23T09:00:00.000Z","tier":0,"type":"session.started",` +
		`"harness":{"name":"opencode","event":"session.created"},"session":{"id":"ses-01JK4ABCD0001","seq":0,"cwd":"/home/example/app","parent_id":"ses-parent-1"},` +
		`"data":{"source":"fork"},"privacy":{"rulesets":[],"pii":false}}` + "\n"
	const parent = `{"protocol":1,"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","time":"2026-11-23T09:00:00.000Z","tier":0,"type":"session.started",` +
		`"harness":{"name":"opencode","event":"session.created"},"session":{"id":"ses-parent-1","seq":0,"cwd":"/home/example/app","parent_id":null},` +
		`"data":{"source":"startup"},"privacy":{"rulesets":[],"pii":false}}` + "\n"
	for _, tc := range []struct {
		name, observed string
		children       int
	}{
		{"the parent it names", "opencode:ses-parent-1", 1},
		{"the same id under another harness", "claude-code:ses-parent-1", 0},
		{"another session", "opencode:ses-parent-2", 0},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, "events.jsonl")
		own := strings.Replace(strings.Replace(parent, `"name":"opencode"`, `"name":"`+strings.SplitN(tc.observed, ":", 2)[0]+`"`, 1), "ses-parent-1", strings.SplitN(tc.observed, ":", 2)[1], 1)
		if err := os.WriteFile(file, []byte(own+fork), 0o600); err != nil {
			t.Fatal(err)
		}
		a := New(config.Sessionpipe{Session: tc.observed, EventsFile: file, Children: config.SessionpipeChildrenObserved}, filepath.Join(dir, "state"))
		a.CheckAt(t0.Add(time.Minute))
		o, err := a.Observe(t.Context())
		if err != nil || o.State != decide.Idle || o.ActiveChildren != 0 || o.ChildrenUnverified {
			t.Fatalf("%s: %+v (%v), want idle with a settled child set", tc.name, o, err)
		}
		if s := a.load(); len(s.Children) != tc.children {
			t.Errorf("%s: %d children tracked, want %d", tc.name, len(s.Children), tc.children)
		}
	}
}
