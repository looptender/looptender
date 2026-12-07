package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// fakeSuccessors stands in for bb when replacing blocked child lanes. It
// shares the children of a fakeThreads, so moved children are seen.
type fakeSuccessors struct {
	*fakeThreads
	provider   map[string]string
	permission map[string]string
	facts      map[string]decide.LaneFacts
	// spawnErr fails spawns; createdAnyway still creates the thread.
	spawnErr      error
	createdAnyway bool
	successors    []bb.SpawnRequest
	// spawnHook runs after each spawn.
	spawnHook func()
}

func (s *fakeSuccessors) InfoOf(_ context.Context, id string) (bb.ThreadInfo, error) {
	p, ok := s.provider[id]
	if !ok {
		return bb.ThreadInfo{}, fmt.Errorf("bb thread show: failed")
	}
	return bb.ThreadInfo{Place: bb.Place{Project: "proj_example", Environment: "env_example"}, Provider: p, Permission: s.permission[id]}, nil
}

func (s *fakeSuccessors) InspectLane(_ context.Context, id string) decide.LaneFacts {
	return s.facts[id]
}

func (s *fakeSuccessors) Spawn(_ context.Context, r bb.SpawnRequest) (string, error) {
	s.successors = append(s.successors, r)
	id := fmt.Sprintf("thr_successor_%d", len(s.successors))
	if s.spawnErr == nil || s.createdAnyway {
		s.titles[r.Title] = append(s.titles[r.Title], id)
		s.children[r.Parent] = append(s.children[r.Parent], bb.ListedChild{ID: id})
		s.provider[id] = r.Provider
	}
	if s.spawnHook != nil {
		s.spawnHook()
	}
	if s.spawnErr != nil {
		return "", s.spawnErr
	}
	return id, nil
}

var limitedLane = decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrRateLimit}

// successorWorld: the primary (claude-code) hits its limit and hands off to
// a thread created on codex that opts in to replacing blocked lanes. The
// primary has lanes, some blocked on claude-code's limit.
func successorWorld(t *testing.T, lanes int, blocked int) (*world, *fakeThreads, *fakeSuccessors) {
	t.Helper()
	w, _, f := newThreadWorld(t)
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.Provider = "codex"
			c.BB.ChildModel, c.BB.ChildReasoning = "example-small-model", "low"
		}
	}
	s := &fakeSuccessors{fakeThreads: f, provider: map[string]string{}, facts: map[string]decide.LaneFacts{}}
	childrenOf(f, "thr_primary", lanes, 0)
	for i := 0; i < lanes; i++ {
		id := fmt.Sprintf("thr_child_%02d", i)
		s.provider[id] = "claude-code"
		s.facts[id] = decide.LaneFacts{Verified: true, InputKnown: true}
		if i < blocked {
			s.facts[id] = limitedLane
		}
	}
	return w, f, s
}

func successorTick(t *testing.T, w *world, f *fakeThreads, s *fakeSuccessors, at time.Time) Result {
	t.Helper()
	opts := w.opts(at)
	opts.Threads = func(string) ThreadCreator { return f }
	opts.Successors = func(_, coordinator string) ChildSuccessorMaker {
		if coordinator != "thr_created_1" {
			t.Fatalf("successors built for %s", coordinator)
		}
		return s
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The successor prompt puts Cortex before the earlier thread only when the
// loop names a memory directory, and is otherwise unchanged.
func TestSuccessorPromptCortexFirst(t *testing.T) {
	plain := successorPrompt("example-loop", "thr_child_00", "")
	if strings.Contains(plain, "Cortex") || !strings.HasSuffix(plain, "Continue from @thread:thr_child_00.\n") {
		t.Fatalf("%q", plain)
	}
	p := successorPrompt("example-loop", "thr_child_00", "/private/example/memory")
	cortex, earlier := strings.Index(p, "Cortex first: before reading the earlier thread"), strings.Index(p, "Read the earlier thread")
	if cortex < 0 || earlier < cortex || !strings.Contains(p, "index in /private/example/memory, then searching it with cortex recall") || strings.Count(p, "Cortex first:") != 1 ||
		!strings.HasSuffix(p, "Continue from @thread:thr_child_00.\n") || len(p)-len(plain) > 300 {
		t.Fatalf("%q", p)
	}
}

// The check that replaces lanes after a handoff passes the loop's memory
// directory to the successors' prompts.
func TestHandoffSuccessorsPointAtCortexFirst(t *testing.T) {
	w, f, s := successorWorld(t, 2, 2)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "project-memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(w.dir, control.MemoryDir{Path: memDir, By: "person", NamedAt: t0, Baseline: control.MemoryDirStamp{ModTime: t0}}); err != nil {
		t.Fatal(err)
	}
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 2 {
		t.Fatalf("%d successors", len(s.successors))
	}
	for _, r := range s.successors {
		if !strings.Contains(r.Prompt, "Cortex first: before reading the earlier thread") || !strings.Contains(r.Prompt, "index in "+memDir+", then searching it with cortex recall") {
			t.Fatalf("%q", r.Prompt)
		}
	}
}

// After the handoff and the child move, the next check replaces the lanes
// blocked on the old provider's limit, and only those: one spawn each on the
// new provider, parented to the created thread, with the fixed prompt.
func TestBlockedLanesAreReplacedAfterAHandoff(t *testing.T) {
	w, f, s := successorWorld(t, 4, 2)
	successorTick(t, w, f, s, t0) // handoff and child move
	if len(s.successors) != 0 {
		t.Fatal("replaced in the handoff check")
	}
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	summaries := filepath.Join(w.dir, bb.SuccessorLanesName)
	if err := os.WriteFile(summaries, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := successorTick(t, w, f, s, t0.Add(time.Minute))
	if _, err := os.Stat(summaries); !os.IsNotExist(err) {
		t.Fatalf("the lane summaries outlived the finished pass: %v", err)
	}
	if res.Successors == nil || res.Successors.Created != 2 || res.Successors.Eligible != 2 || len(s.successors) != 2 {
		t.Fatalf("%+v %d", res.Successors, len(s.successors))
	}
	for i, r := range s.successors {
		child := fmt.Sprintf("thr_child_%02d", i)
		if r.Provider != "codex" || r.Model != "example-small-model" || r.Reasoning != "low" || r.Permission != "accept-edits" || r.Parent != "thr_created_1" ||
			r.Project != "proj_example" || !strings.HasPrefix(r.Title, "keepgoing: example-loop lane (continued, ") || !strings.HasSuffix(r.Prompt, "Continue from @thread:"+child+".\n") {
			t.Fatalf("%+v", r)
		}
	}
	st, _ := state.Load(w.dir)
	if st.ChildSuccessorsCreated != 2 || !st.Replaced("thr_child_00") || !st.Replaced("thr_child_01") || st.Replaced("thr_child_02") || st.ChildSuccessors.Intent != nil {
		t.Fatalf("%+v %d", st.ChildSuccessors, st.ChildSuccessorsCreated)
	}
	// Nothing more on later checks, and the report says counts only.
	successorTick(t, w, f, s, t0.Add(2*time.Minute))
	if len(s.successors) != 2 {
		t.Fatal("replaced twice")
	}
	for _, e := range w.reports {
		if strings.Contains(e.Text, "thr_child") || strings.Contains(e.Text, "thr_successor") {
			t.Fatalf("report names a thread: %+v", e)
		}
	}
}

// Opted out, nothing is replaced; a dry run counts and creates none.
func TestBlockedLanesAreNotReplacedWhenOptedOutOrInADryRun(t *testing.T) {
	w, f, s := successorWorld(t, 3, 3)
	no := false
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.ReplaceBlockedChildren = &no
		}
	}
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	summaries := filepath.Join(w.dir, bb.SuccessorLanesName)
	if err := os.WriteFile(summaries, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := successorTick(t, w, f, s, t0.Add(time.Minute)); res.Successors != nil || len(s.successors) != 0 {
		t.Fatalf("%+v", res.Successors)
	}
	if _, err := os.Stat(summaries); !os.IsNotExist(err) {
		t.Fatalf("the lane summaries outlived switching the option off: %v", err)
	}
	d, g, z := successorWorld(t, 3, 3)
	successorTick(t, d, g, z, t0)
	d.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	opts := d.opts(t0.Add(time.Minute))
	opts.DryRun = true
	opts.Threads = func(string) ThreadCreator { return g }
	opts.Successors = func(string, string) ChildSuccessorMaker { return z }
	res, _ := Tick(context.Background(), d.cfg, opts)
	if res.Successors == nil || res.Successors.WouldCreate != 3 || len(z.successors) != 0 {
		t.Fatalf("dry run: %+v", res.Successors)
	}
}

// At most config.ChildSuccessorsPerRun per coordinator, and the loop's
// lifetime limit; both are counted.
func TestSuccessorCaps(t *testing.T) {
	w, f, s := successorWorld(t, 8, 8)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	res := successorTick(t, w, f, s, t0.Add(time.Minute))
	if res.Successors.Created != config.ChildSuccessorsPerRun || res.Successors.CappedRun != 3 {
		t.Fatalf("%+v", res.Successors)
	}
	successorTick(t, w, f, s, t0.Add(2*time.Minute))
	if len(s.successors) != config.ChildSuccessorsPerRun {
		t.Fatalf("over the per-handoff cap: %d", len(s.successors))
	}
	l, g, z := successorWorld(t, 4, 4)
	l.cfg.Loop.Limits.MaxChildSuccessors = 2
	successorTick(t, l, g, z, t0)
	l.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	if res := successorTick(t, l, g, z, t0.Add(time.Minute)); res.Successors.Created != 2 || res.Successors.CappedLife != 2 {
		t.Fatalf("lifetime: %+v", res.Successors)
	}
}

// A creation whose outcome cannot be proven holds the loop for a person
// and nothing else is created; resume looks again. A refusal proven by the
// listing is not counted.
func TestUnprovenSuccessorHoldsAndIsSettledByTitle(t *testing.T) {
	w, f, s := successorWorld(t, 3, 3)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	s.spawnErr, s.createdAnyway = bb.ErrSpawnUncertain, false
	f.unlisted = true
	res := successorTick(t, w, f, s, t0.Add(time.Minute))
	c, _ := control.Load(w.dir)
	st, _ := state.Load(w.dir)
	if res.Action != "await_user" || !c.AwaitingUser || len(s.successors) != 1 || st.ChildSuccessors.Intent == nil || st.ChildSuccessorsCreated != 1 || !strings.Contains(res.Reason, "lane (continued, ") {
		t.Fatalf("%+v %+v", res, st.ChildSuccessors)
	}
	// Held: nothing more is asked.
	successorTick(t, w, f, s, t0.Add(2*time.Minute))
	if len(s.successors) != 1 {
		t.Fatal("created while held")
	}
	// The thread turns up under its title; resume settles it and carries on.
	f.titles[st.ChildSuccessors.Intent.Title] = []string{"thr_found"}
	s.spawnErr = nil
	control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
	successorTick(t, w, f, s, t0.Add(3*time.Minute))
	st, _ = state.Load(w.dir)
	if st.ChildSuccessors.Replaced["thr_child_00"].Thread != "thr_found" || len(s.successors) != 3 || st.ChildSuccessorsCreated != 3 {
		t.Fatalf("%+v %d", st.ChildSuccessors, len(s.successors))
	}
	// A proven refusal is uncounted.
	r, g, z := successorWorld(t, 1, 1)
	successorTick(t, r, g, z, t0)
	r.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	z.spawnErr = bb.ErrSpawnRefused
	res = successorTick(t, r, g, z, t0.Add(time.Minute))
	st, _ = state.Load(r.dir)
	if res.Action == "await_user" || st.ChildSuccessorsCreated != 0 || st.ChildSuccessors.Intent != nil {
		t.Fatalf("%+v %+v", res, st.ChildSuccessors)
	}
}

// Only lanes on another provider that are blocked on a usage limit; never
// one waiting for a person, queued or retrying, or on the new provider.
func TestOnlyBlockedLanesOnTheOldProviderAreReplaced(t *testing.T) {
	w, f, s := successorWorld(t, 5, 5)
	waiting, queued, retrying := limitedLane, limitedLane, limitedLane
	waiting.WaitingOnPerson, queued.Queued, retrying.Retrying = true, 1, true
	s.facts["thr_child_01"], s.facts["thr_child_02"], s.facts["thr_child_03"] = waiting, queued, retrying
	s.provider["thr_child_04"] = "codex"
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	if res := successorTick(t, w, f, s, t0.Add(time.Minute)); res.Successors.Created != 1 || s.successors[0].Prompt == "" || !strings.HasSuffix(s.successors[0].Prompt, "thr_child_00.\n") {
		t.Fatalf("%+v", res.Successors)
	}
}

// A hold saved before the check: nothing is listed or created.
func TestHeldLoopCreatesNoSuccessor(t *testing.T) {
	w, f, s := successorWorld(t, 2, 2)
	successorTick(t, w, f, s, t0)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 0 {
		t.Fatal("created while paused")
	}
}

// Lane recovery leaves a replaced lane alone: retrying it would put two
// threads on the same work.
func TestLaneRecoveryLeavesAReplacedLaneAlone(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(2)
	w.working(t, t0, ids...)
	st, _ := state.Load(w.dir)
	st.ChildSuccessors = &state.ChildSuccessors{Coordinator: "thr_primary", Provider: "claude-code", Replaced: map[string]state.ChildSuccessor{ids[0]: {Thread: "thr_successor_x", Title: "keepgoing: example-loop lane (continued, 00000000)", At: t0}}}
	state.Save(w.dir, st)
	w.failed(ids...)
	res := w.tick(t, t0.Add(time.Minute))
	if res.Lanes == nil || res.Lanes.NotRetried[laneReplaced] != 1 || len(w.a.retried) != 1 || w.a.retried[0] != ids[1] {
		t.Fatalf("%+v retried=%v", res.Lanes, w.a.retried)
	}
}

// noSuccessors is bb with no child lanes, for worlds that do not test
// successors: the real bb is never run from a test.
type noSuccessors struct{}

func (noSuccessors) ListChildren(context.Context, string) ([]bb.ListedChild, error) {
	return []bb.ListedChild{}, nil
}
func (noSuccessors) InfoOf(context.Context, string) (bb.ThreadInfo, error) {
	return bb.ThreadInfo{}, fmt.Errorf("no thread")
}
func (noSuccessors) InspectLane(context.Context, string) decide.LaneFacts { return decide.LaneFacts{} }
func (noSuccessors) FindByTitle(context.Context, bb.Place, string) ([]string, error) {
	return nil, nil
}
func (noSuccessors) Spawn(context.Context, bb.SpawnRequest) (string, error) {
	return "", fmt.Errorf("no spawn in this world")
}

// On by default with the candidate's own model when no child model is set;
// a successor never gets more permission than the lane it replaces had, and
// accept-edits when that is not reported. The created thread's first prompt
// says what will happen to blocked and idle lanes.
func TestSuccessorDefaultsAndPermission(t *testing.T) {
	w, f, s := successorWorld(t, 3, 3)
	obs := limited
	obs.HealthyChildren = []string{"thr_child_09"}
	obs.ErroredChildren = []string{"thr_child_00", "thr_child_01", "thr_child_02"}
	w.adapters[state.Primary].obs = obs
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.ChildModel, c.BB.ChildReasoning, c.BB.ChildPermissionMode, c.BB.PermissionMode = "", "", "full", "full"
		}
	}
	s.permission = map[string]string{"thr_child_00": "auto", "thr_child_01": "full"}
	successorTick(t, w, f, s, t0)
	prompt := f.spawned[0].Prompt
	if !strings.Contains(prompt, "3 child thread(s) were in error, so up to 3 successor lane(s) will be started and 0 blocked child thread(s) skipped at the cap of 5 per handoff") || !strings.Contains(prompt, "The 1 idle child thread(s)") || !strings.Contains(prompt, "BB may run a replaced child again") {
		t.Fatalf("first prompt: %q", prompt)
	}
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 3 {
		t.Fatalf("%d", len(s.successors))
	}
	want := []string{"auto", "full", "accept-edits"}
	for i, r := range s.successors {
		if r.Model != "example-model" || r.Reasoning != "high" || r.Permission != want[i] {
			t.Fatalf("%d: %+v", i, r)
		}
	}
}

// status-facing counts: lanes skipped at a cap are recorded.
func TestSuccessorSkipsAtTheCapAreRecorded(t *testing.T) {
	w, f, s := successorWorld(t, 7, 7)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	st, _ := state.Load(w.dir)
	if st.ChildSuccessors.SkippedRun != 2 || st.ChildSuccessors.SkippedLife != 0 || len(st.ChildSuccessors.Replaced) != 5 {
		t.Fatalf("%+v", st.ChildSuccessors)
	}
}

// Unless configured, successors run with accept-edits, whatever the
// candidate's own permission mode.
func TestSuccessorPermissionDefaultsToAcceptEdits(t *testing.T) {
	w, f, s := successorWorld(t, 1, 1)
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.PermissionMode = "full"
		}
	}
	s.permission = map[string]string{"thr_child_00": "full"}
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 1 || s.successors[0].Permission != "accept-edits" {
		t.Fatalf("%+v", s.successors)
	}
}

// Each successor is a send against loop.limits.max_sends; at the limit the
// rest are left, uncounted, and said so.
func TestSuccessorsCountAgainstMaxSends(t *testing.T) {
	w, f, s := successorWorld(t, 3, 3)
	w.cfg.Loop.Limits.MaxSends = 2 // the handoff's own thread takes one
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	res := successorTick(t, w, f, s, t0.Add(time.Minute))
	st, _ := state.Load(w.dir)
	if len(s.successors) != 1 || res.Successors == nil || res.Successors.Created != 1 || res.Successors.SendLimit != 2 || st.ChildSuccessorsCreated != 1 || st.ChildSuccessors.Intent != nil {
		t.Fatalf("%+v %+v", res.Successors, st.ChildSuccessors)
	}
	sendsUsed(t, w, 2)
}

// Review P3: never above the coordinator's own permission mode either.
func TestSuccessorPermissionIsCappedByTheCoordinator(t *testing.T) {
	w, f, s := successorWorld(t, 1, 1)
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.ChildPermissionMode, c.BB.PermissionMode = "full", "auto"
		}
	}
	s.permission = map[string]string{"thr_child_00": "full"}
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 1 || s.successors[0].Permission != "auto" {
		t.Fatalf("%+v", s.successors)
	}
}

// Review P2-1: only the children the handoff moved, in one pass. A lane
// started later under the new coordinator on the old provider that hits a
// limit hours later gets no successor, and later checks do not look again.
func TestSuccessorsOnlyForMovedChildrenAndOnce(t *testing.T) {
	w, f, s := successorWorld(t, 2, 1)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	st, _ := state.Load(w.dir)
	if len(s.successors) != 1 || !st.ChildSuccessors.Done {
		t.Fatalf("%d %+v", len(s.successors), st.ChildSuccessors)
	}
	// A later lane under the new coordinator, on the old provider, blocked.
	f.children["thr_created_1"] = append(f.children["thr_created_1"], bb.ListedChild{ID: "thr_later_lane"})
	s.provider["thr_later_lane"], s.facts["thr_later_lane"] = "claude-code", limitedLane
	// And the moved lane that was idle is now blocked too.
	s.facts["thr_child_01"] = limitedLane
	lists := f.childLists
	res := successorTick(t, w, f, s, t0.Add(5*time.Hour))
	if len(s.successors) != 1 || res.Successors != nil || f.childLists != lists {
		t.Fatalf("ran again: %d %+v lists %d->%d", len(s.successors), res.Successors, lists, f.childLists)
	}
}

// A pass cut short by a hold continues on a later check, then ends.
func TestSuccessorPassCutShortContinues(t *testing.T) {
	w, f, s := successorWorld(t, 2, 2)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	orig := s.spawnHook
	s.spawnHook = func() { control.Update(w.dir, func(c *control.File) { c.Paused = true }) }
	successorTick(t, w, f, s, t0.Add(time.Minute))
	st, _ := state.Load(w.dir)
	if len(s.successors) != 1 || st.ChildSuccessors.Done {
		t.Fatalf("%d %+v", len(s.successors), st.ChildSuccessors)
	}
	s.spawnHook = orig
	control.Update(w.dir, func(c *control.File) { c.Paused = false })
	successorTick(t, w, f, s, t0.Add(2*time.Minute))
	st, _ = state.Load(w.dir)
	if len(s.successors) != 2 || !st.ChildSuccessors.Done {
		t.Fatalf("%d %+v", len(s.successors), st.ChildSuccessors)
	}
}

// Review P2-2: a creation that provably never happened does not hold the
// loop for good. An intent saved but never asked (the process ended before
// bb was run), and one whose bb CLI could not start, with no thread under
// the title, are cleared and not counted.
func TestNeverMadeSuccessorIsCleared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeSuccessors, *state.ChildSuccessorIntent)
	}{
		{"never asked", func(_ *fakeSuccessors, in *state.ChildSuccessorIntent) { in.Asked = false }},
		{"bb CLI did not start", func(_ *fakeSuccessors, in *state.ChildSuccessorIntent) { in.Asked, in.NotStarted = true, true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, f, s := successorWorld(t, 1, 1)
			successorTick(t, w, f, s, t0)
			in := &state.ChildSuccessorIntent{Child: "thr_child_00", Title: "keepgoing: example-loop lane (continued, 00000000)", Project: "proj_example", Environment: "env_example", RequestedAt: t0}
			tc.setup(s, in)
			st, _ := state.Load(w.dir)
			st.ChildSuccessors = &state.ChildSuccessors{Coordinator: "thr_created_1", Provider: "codex", Created: 1, Intent: in}
			st.ChildSuccessorsCreated = 1
			state.Save(w.dir, st)
			w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
			res := successorTick(t, w, f, s, t0.Add(time.Minute))
			st, _ = state.Load(w.dir)
			if res.Action == "await_user" || len(s.successors) != 1 || st.ChildSuccessorsCreated != 1 || st.ChildSuccessors.Intent != nil {
				t.Fatalf("%+v %+v %d", res.Action, st.ChildSuccessors, st.ChildSuccessorsCreated)
			}
		})
	}
	// Asked, and not found: still held for a person, as before.
	w, f, s := successorWorld(t, 1, 1)
	successorTick(t, w, f, s, t0)
	st, _ := state.Load(w.dir)
	st.ChildSuccessors = &state.ChildSuccessors{Coordinator: "thr_created_1", Provider: "codex", Created: 1, Intent: &state.ChildSuccessorIntent{Child: "thr_child_00", Title: "keepgoing: example-loop lane (continued, 11111111)", Project: "proj_example", Environment: "env_example", Asked: true}}
	state.Save(w.dir, st)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	if res := successorTick(t, w, f, s, t0.Add(time.Minute)); res.Action != "await_user" {
		t.Fatalf("%+v", res)
	}
}

// Review P3: a lane in error with another class is not replaced, nor one
// whose limit has already reset.
func TestOnlyCurrentRateLimitsAreReplaced(t *testing.T) {
	w, f, s := successorWorld(t, 3, 0)
	auth, reset, current := limitedLane, limitedLane, limitedLane
	auth.Class = decide.ErrAuth
	// Judged by the check's time, not the wall clock.
	reset.ResetsAt = t0.Add(-time.Hour)
	current.ResetsAt = t0.Add(time.Hour)
	s.facts["thr_child_00"], s.facts["thr_child_01"], s.facts["thr_child_02"] = auth, reset, current
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 1 || !strings.HasSuffix(s.successors[0].Prompt, "thr_child_02.\n") {
		t.Fatalf("%+v", s.successors)
	}
}

// Item 1: bb is never asked unless the save marking the intent asked
// succeeded. A failed save ends the pass for that child; the next pass
// clears the unasked intent (uncounted) and creates the successor once.
func TestNoSpawnUnlessTheAskedMarkIsSaved(t *testing.T) {
	_, f, s := successorWorld(t, 1, 1)
	f.children["thr_coord"] = []bb.ListedChild{{ID: "thr_child_00"}}
	var rec *state.ChildSuccessors
	lifetime := 0
	fail := true
	env := ChildMoveEnv{Left: func() time.Duration { return time.Hour }, Held: func() bool { return false }, Save: func() {}, Warn: func(string) {},
		SaveChecked: func() error {
			if fail && rec != nil && rec.Intent != nil && rec.Intent.Asked {
				return fmt.Errorf("disk full")
			}
			return nil
		}}
	p := ReplacePlan{Loop: "example-loop", Coordinator: "thr_coord", Provider: "codex", Model: "m", Permission: "accept-edits", Only: []string{"thr_child_00"}}
	res, err := ReplaceChildren(context.Background(), s, &rec, &lifetime, p, env)
	if err != nil || len(s.successors) != 0 || res.Complete || rec.Intent == nil || rec.Intent.Asked {
		t.Fatalf("%+v %v spawns=%d intent=%+v", res, err, len(s.successors), rec.Intent)
	}
	fail = false
	res, err = ReplaceChildren(context.Background(), s, &rec, &lifetime, p, env)
	if err != nil || len(s.successors) != 1 || !res.Complete || lifetime != 1 || rec.Created != 1 || rec.Intent != nil {
		t.Fatalf("%+v %v spawns=%d lifetime=%d %+v", res, err, len(s.successors), lifetime, rec)
	}
}

// Item 2: a lane present under the created thread during the first pass
// that the handoff did not move gets no successor.
func TestUnmovedLaneGetsNoSuccessorInTheFirstPass(t *testing.T) {
	w, f, s := successorWorld(t, 1, 1)
	successorTick(t, w, f, s, t0)
	f.children["thr_created_1"] = append(f.children["thr_created_1"], bb.ListedChild{ID: "thr_never_moved"})
	s.provider["thr_never_moved"], s.facts["thr_never_moved"] = "claude-code", limitedLane
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 1 || !strings.HasSuffix(s.successors[0].Prompt, "thr_child_00.\n") {
		t.Fatalf("%+v", s.successors)
	}
}

// Item 3: bb was asked and nothing is listed under the title: the intent
// stays unsettled and every resume holds again.
func TestAskedSuccessorNotFoundStaysUnsettled(t *testing.T) {
	w, f, s := successorWorld(t, 1, 1)
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	s.spawnErr = bb.ErrSpawnUncertain
	f.unlisted = true
	if res := successorTick(t, w, f, s, t0.Add(time.Minute)); res.Action != "await_user" {
		t.Fatalf("%+v", res)
	}
	for i := 2; i < 4; i++ {
		control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
		res := successorTick(t, w, f, s, t0.Add(time.Duration(i)*time.Minute))
		st, _ := state.Load(w.dir)
		if res.Action != "await_user" || st.ChildSuccessors.Intent == nil || !st.ChildSuccessors.Intent.Asked || len(s.successors) != 1 {
			t.Fatalf("resume %d: %+v %+v", i, res.Action, st.ChildSuccessors)
		}
	}
}

// Item 4: a moved lane that can never be inspected keeps the pass open for
// state.MaxSuccessorInspectFailures checks, then is skipped and counted, and
// the pass completes.
func TestUninspectableLaneIsSkippedAfterThreeChecks(t *testing.T) {
	w, f, s := successorWorld(t, 2, 2)
	delete(s.provider, "thr_child_01") // thread show always fails for it
	successorTick(t, w, f, s, t0)
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	for i := 1; i <= state.MaxSuccessorInspectFailures; i++ {
		successorTick(t, w, f, s, t0.Add(time.Duration(i)*time.Minute))
		st, _ := state.Load(w.dir)
		if done := st.ChildSuccessors.Done; done != (i == state.MaxSuccessorInspectFailures) {
			t.Fatalf("check %d: done=%t %+v", i, done, st.ChildSuccessors)
		}
	}
	st, _ := state.Load(w.dir)
	lists := f.childLists
	successorTick(t, w, f, s, t0.Add(time.Hour))
	if len(s.successors) != 1 || st.ChildSuccessors.Uninspectable() != 1 || f.childLists != lists {
		t.Fatalf("%d %+v", len(s.successors), st.ChildSuccessors)
	}
}

func TestLaneSuccessorCarriesSourceTitleOnce(t *testing.T) {
	w, f, s := successorWorld(t, 1, 1)
	successorTick(t, w, f, s, t0)
	f.taskTitle = "Check the example parser"
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	successorTick(t, w, f, s, t0.Add(time.Minute))
	if len(s.successors) != 1 || !strings.HasPrefix(s.successors[0].Title, "From “Check the example parser” · keepgoing: example-loop lane (continued, ") {
		t.Fatalf("successors %+v", s.successors)
	}
	if len(f.nameCalls) != 2 || f.nameCalls[1] != "thr_child_00" {
		t.Fatalf("naming sources %v", f.nameCalls)
	}
	st, _ := state.Load(w.dir)
	if st.ChildSuccessors.Replaced["thr_child_00"].Title != s.successors[0].Title {
		t.Fatal("saved title differs")
	}
	successorTick(t, w, f, s, t0.Add(2*time.Minute))
	if len(f.nameCalls) != 2 || len(s.successors) != 1 {
		t.Fatal("repeated naming or creation")
	}
}

// A lane in error whose log could not be read to its end, or whose pending
// input could not be checked, may be blocked on a limit: it is counted as
// not inspected, never silently left out, and every lane on another provider
// that is not counted is named with the reason.
func TestUncountedOldProviderLanesAreNamedWithTheReason(t *testing.T) {
	_, _, s := successorWorld(t, 7, 7)
	unread, noInput, idle, waiting, auth, reset := limitedLane, limitedLane, decide.LaneFacts{Verified: true, InputKnown: true}, limitedLane, limitedLane, limitedLane
	unread.ClassKnown, unread.Class = false, ""
	noInput.InputKnown, noInput.ClassKnown, noInput.Class = false, false, ""
	waiting.WaitingOnPerson = true
	auth.Class = decide.ErrAuth
	reset.ResetsAt = t0.Add(-time.Hour)
	s.facts["thr_child_01"], s.facts["thr_child_02"], s.facts["thr_child_03"] = unread, noInput, idle
	s.facts["thr_child_04"], s.facts["thr_child_05"], s.facts["thr_child_06"] = waiting, auth, reset
	var rec *state.ChildSuccessors
	lifetime := 0
	res, err := ReplaceChildren(context.Background(), s, &rec, &lifetime,
		ReplacePlan{Loop: "example", Coordinator: "thr_primary", Provider: "codex", DryRun: true, Now: t0},
		ChildMoveEnv{Left: func() time.Duration { return time.Hour }, Held: func() bool { return false }, Save: func() {}, Warn: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Eligible != 1 || res.Unknown != 2 {
		t.Fatalf("%+v", res)
	}
	want := []SkippedLane{
		{"thr_child_01", SkipLogUnread}, {"thr_child_02", SkipInputUnknown}, {"thr_child_03", SkipNotErrored},
		{"thr_child_04", SkipWaiting}, {"thr_child_05", SkipNotLimit(decide.ErrAuth)}, {"thr_child_06", SkipReset},
	}
	if fmt.Sprint(res.Skipped) != fmt.Sprint(want) {
		t.Fatalf("skipped %v, want %v", res.Skipped, want)
	}
}

// A check's default successor maker reads whole lane logs and keeps their
// summaries in the loop's state directory.
func TestDefaultSuccessorsReadWholeLogsAndKeepProgress(t *testing.T) {
	dir := t.TempDir()
	a, ok := defaultSuccessors(dir)("bb", "thr_coordinator").(*bb.Adapter)
	if !ok || a.InspectionPages() != bb.FullLanePages || a.LaneSummaryFile() != filepath.Join(dir, bb.SuccessorLanesName) {
		t.Fatalf("%T %+v", a, a)
	}
}

// keepingSuccessors records the lanes whose summaries a pass keeps.
type keepingSuccessors struct {
	*fakeSuccessors
	kept [][]string
}

func (k *keepingSuccessors) KeepLanes(ids []string) { k.kept = append(k.kept, ids) }

// A pass keeps lane summaries only for children it may still replace: not
// for one replaced in it, nor for one that is no longer a child.
func TestSuccessorPassKeepsOnlyLiveLaneSummaries(t *testing.T) {
	_, _, s := successorWorld(t, 3, 1)
	k := &keepingSuccessors{fakeSuccessors: s}
	var rec *state.ChildSuccessors
	lifetime := 0
	_, err := ReplaceChildren(context.Background(), k, &rec, &lifetime,
		ReplacePlan{Loop: "example", Coordinator: "thr_primary", Provider: "codex", Model: "example-small-model", Now: t0},
		ChildMoveEnv{Left: func() time.Duration { return time.Hour }, Held: func() bool { return false }, Save: func() {}, SaveChecked: func() error { return nil }, Warn: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	if len(k.kept) != 1 || fmt.Sprint(k.kept[0]) != "[thr_child_01 thr_child_02]" {
		t.Fatalf("%v", k.kept)
	}
}
