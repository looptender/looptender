package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type fakeMaker struct {
	children []bb.ListedChild
	provider map[string]string
	facts    map[string]decide.LaneFacts
	titles   map[string][]string
	spawned  []bb.SpawnRequest
	spawnErr error
	unlisted bool
}

func (m *fakeMaker) ListChildren(context.Context, string) ([]bb.ListedChild, error) {
	return m.children, nil
}
func (m *fakeMaker) InfoOf(_ context.Context, id string) (bb.ThreadInfo, error) {
	return bb.ThreadInfo{Place: bb.Place{Project: "proj_fixture", Environment: "env_fixture"}, Provider: m.provider[id]}, nil
}
func (m *fakeMaker) InspectLane(_ context.Context, id string) decide.LaneFacts { return m.facts[id] }
func (m *fakeMaker) FindByTitle(_ context.Context, _ bb.Place, title string) ([]string, error) {
	return m.titles[title], nil
}
func (m *fakeMaker) Spawn(_ context.Context, r bb.SpawnRequest) (string, error) {
	m.spawned = append(m.spawned, r)
	id := fmt.Sprintf("thr_new_lane_%d", len(m.spawned))
	if !m.unlisted {
		m.titles[r.Title] = append(m.titles[r.Title], id)
	}
	if m.spawnErr != nil {
		return "", m.spawnErr
	}
	m.children = append(m.children, bb.ListedChild{ID: id})
	m.provider[id] = r.Provider
	return id, nil
}

func newFakeMaker(lanes, blocked int) *fakeMaker {
	m := &fakeMaker{provider: map[string]string{}, facts: map[string]decide.LaneFacts{}, titles: map[string][]string{}}
	for i := 0; i < lanes; i++ {
		id := fmt.Sprintf("thr_lane_%02d", i)
		m.children = append(m.children, bb.ListedChild{ID: id})
		m.provider[id] = "claude-code"
		m.facts[id] = decide.LaneFacts{Verified: true, InputKnown: true}
		if i < blocked {
			m.facts[id] = decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrRateLimit}
		}
	}
	return m
}

func replaceFixture(t *testing.T, m *fakeMaker) (string, string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	path, dir := transferFixture(t)
	control.Save(dir, control.File{Enabled: true, AwaitingUser: true})
	state.Save(dir, state.File{ActiveTarget: state.Primary})
	old := newSuccessorMaker
	newSuccessorMaker = func(cli, coordinator, _ string) supervise.ChildSuccessorMaker {
		if coordinator != "thr_source" {
			t.Fatalf("built for %s", coordinator)
		}
		return m
	}
	t.Cleanup(func() { newSuccessorMaker = old })
	return path, dir
}

func runReplace(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := transferCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{"replace-children", "-c", path}, args...), nil)
	if strings.Contains(out.String()+errs.String(), "thr_lane_") || strings.Contains(out.String()+errs.String(), "thr_new_lane_") {
		t.Fatalf("a thread ID was printed: %s %s", out.String(), errs.String())
	}
	return code, out.String(), errs.String()
}

func TestTransferReplaceChildrenPreviewAndApply(t *testing.T) {
	m := newFakeMaker(3, 2)
	path, dir := replaceFixture(t, m)
	code, out, _ := runReplace(t, path, "--dry-run")
	if code != exitOK || len(m.spawned) != 0 || !strings.Contains(out, "Would create 2 successor thread(s): 2 child lane(s) are blocked on a usage limit of another provider") {
		t.Fatal(code, out)
	}
	if code, _, errs := runReplace(t, path); code != exitUsage || !strings.Contains(errs, "--model is required") {
		t.Fatal(code, errs)
	}
	code, out, _ = runReplace(t, path, "--model", "example-small-model", "--json")
	var r struct {
		Outcome  string                  `json:"outcome"`
		Result   supervise.ReplaceResult `json:"result"`
		Lifetime int                     `json:"lifetimeCreated"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || r.Outcome != "applied" || r.Result.Created != 2 || r.Lifetime != 2 || len(m.spawned) != 2 {
		t.Fatal(code, out)
	}
	for i, s := range m.spawned {
		if s.Provider != "codex" || s.Model != "example-small-model" || s.Permission != "accept-edits" || s.Parent != "thr_source" || s.Project != "proj_fixture" ||
			!strings.HasSuffix(s.Prompt, fmt.Sprintf("Continue from @thread:thr_lane_%02d.\n", i)) {
			t.Fatalf("%+v", s)
		}
	}
	st, _ := state.Load(dir)
	c, _ := control.Load(dir)
	if st.ChildSuccessorsCreated != 2 || !st.Replaced("thr_lane_00") || !c.AwaitingUser || c.Paused {
		t.Fatalf("%+v %+v", st.ChildSuccessors, c)
	}
	if code, out, _ := runReplace(t, path, "--model", "example-small-model"); code != exitOK || len(m.spawned) != 2 || !strings.Contains(out, "Created 0") {
		t.Fatal(code, out)
	}
	if code, out, _ := runReplace(t, path, "--model", "example-small-model", "--all-old-provider"); code != exitOK || len(m.spawned) != 3 {
		t.Fatal(code, out)
	}
}

func TestTransferReplaceChildrenPointsSuccessorsAtCortexFirst(t *testing.T) {
	m := newFakeMaker(2, 2)
	path, dir := replaceFixture(t, m)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "project-memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(dir, control.MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runReplace(t, path, "--model", "example-small-model"); code != exitOK || len(m.spawned) != 2 {
		t.Fatal(code, out)
	}
	for _, s := range m.spawned {
		cortex, earlier := strings.Index(s.Prompt, "Cortex first: before reading the earlier thread"), strings.Index(s.Prompt, "Read the earlier thread")
		if cortex < 0 || earlier < cortex || !strings.Contains(s.Prompt, "index in "+memDir+", then searching it with cortex recall") {
			t.Fatalf("successor prompt does not put Cortex first:\n%s", s.Prompt)
		}
	}
}

func TestTransferReplaceChildrenUnsettled(t *testing.T) {
	m := newFakeMaker(2, 2)
	path, dir := replaceFixture(t, m)
	m.spawnErr, m.unlisted = bb.ErrSpawnUncertain, true
	code, _, errs := runReplace(t, path, "--model", "example-small-model")
	st, _ := state.Load(dir)
	if code != exitFailed || len(m.spawned) != 1 || st.ChildSuccessors.Intent == nil || !strings.Contains(errs, "lane (continued, ") {
		t.Fatal(code, errs, st.ChildSuccessors)
	}
	m.titles[st.ChildSuccessors.Intent.Title] = []string{"thr_found_lane"}
	m.spawnErr, m.unlisted = nil, false
	code, _, errs = runReplace(t, path, "--model", "example-small-model")
	st, _ = state.Load(dir)
	if code != exitOK || len(m.spawned) != 2 || st.ChildSuccessors.Replaced["thr_lane_00"].Thread != "thr_found_lane" || st.ChildSuccessorsCreated != 2 {
		t.Fatal(code, errs, st.ChildSuccessors)
	}
}

func TestTransferReplaceChildrenRefusals(t *testing.T) {
	m := newFakeMaker(1, 1)
	path, dir := replaceFixture(t, m)
	control.Update(dir, func(c *control.File) {
		c.PendingTransfer = &control.PendingBBTransfer{Version: 1, ID: "move_" + strings.Repeat("e", 32), From: "thr_source", To: "thr_destination",
			Before: strings.Repeat("1", 64), After: strings.Repeat("2", 64)}
	})
	if code, _, errs := runReplace(t, path, "--model", "m"); code != exitFailed || !strings.Contains(errs, "transfer is pending") || len(m.spawned) != 0 {
		t.Fatal(code, errs)
	}
	control.Update(dir, func(c *control.File) { c.PendingTransfer, c.SupersededBy = nil, "thr_destination" })
	if code, _, _ := runReplace(t, path, "--model", "m"); code != exitFailed || len(m.spawned) != 0 {
		t.Fatal(code)
	}
}

func TestDiscardPendingSuccessor(t *testing.T) {
	m := newFakeMaker(2, 2)
	path, dir := replaceFixture(t, m)
	if code, _, errs := runReplace(t, path, "--discard-pending-successor"); code != exitFailed || !strings.Contains(errs, "no successor creation is pending") {
		t.Fatal(code, errs)
	}
	m.spawnErr, m.unlisted = bb.ErrSpawnUncertain, true
	runReplace(t, path, "--model", "example-small-model")
	m.spawnErr, m.unlisted = nil, false
	if code, _, _ := runReplace(t, path, "--model", "example-small-model"); code != exitFailed {
		t.Fatal("not still pending")
	}
	code, out, _ := runReplace(t, path, "--discard-pending-successor")
	st, _ := state.Load(dir)
	if code != exitOK || st.ChildSuccessors.Intent != nil || st.ChildSuccessorsCreated != 1 || !strings.Contains(out, "stop or archive it now") {
		t.Fatal(code, out, st.ChildSuccessors)
	}
	if code, _, errs := runReplace(t, path, "--discard-pending-successor", "--model", "x"); code != exitUsage {
		t.Fatal(code, errs)
	}
	if code, _, _ := runReplace(t, path, "--model", "example-small-model"); code != exitOK || len(m.spawned) != 3 {
		t.Fatal(code, len(m.spawned))
	}
}

func TestTransferReplaceChildrenNamesWhatItDoesNotCount(t *testing.T) {
	m := newFakeMaker(3, 1)
	m.facts["thr_lane_02"] = decide.LaneFacts{Verified: true, Errored: true, InputKnown: true}
	path, _ := replaceFixture(t, m)
	code, out, _ := runReplace(t, path, "--dry-run")
	if code != exitOK || !strings.Contains(out, "Would create 1 successor thread(s): 1 child lane(s) are blocked on a usage limit of another provider; 1 could not be inspected") ||
		!strings.Contains(out, "Not counted, 2 child lane(s) on another provider or not inspected:\n  1 not in error\n  1 its log could not be read to the end\nPass --show-ids") {
		t.Fatal(code, out)
	}
	var buf, errs bytes.Buffer
	code = transferCommand(env{ctx: context.Background(), stdout: &buf, stderr: &errs}, []string{"replace-children", "-c", path, "--dry-run", "--show-ids"}, nil)
	if code != exitOK || !strings.Contains(buf.String(), "Eligible lanes (1): thr_lane_00\n") || !strings.Contains(buf.String(), "1 not in error: thr_lane_01\n") || !strings.Contains(buf.String(), "1 its log could not be read to the end: thr_lane_02\n") {
		t.Fatal(code, buf.String(), errs.String())
	}
	buf.Reset()
	errs.Reset()
	code = transferCommand(env{ctx: context.Background(), stdout: &buf, stderr: &errs}, []string{"replace-children", "-c", path, "--dry-run", "--show-ids", "--json"}, nil)
	var r struct {
		EligibleThreads []string     `json:"eligibleThreads"`
		NotCounted      []notCounted `json:"notCounted"`
	}
	if code != exitOK || json.Unmarshal(buf.Bytes(), &r) != nil || fmt.Sprint(r.EligibleThreads) != "[thr_lane_00]" || len(r.NotCounted) != 2 ||
		r.NotCounted[1].Reason != supervise.SkipLogUnread || fmt.Sprint(r.NotCounted[1].Threads) != "[thr_lane_02]" {
		t.Fatal(code, buf.String(), errs.String())
	}
}

func TestTransferReplaceChildrenLanesSelector(t *testing.T) {
	m := newFakeMaker(3, 3)
	path, dir := replaceFixture(t, m)
	var buf, errs bytes.Buffer
	code := transferCommand(env{ctx: context.Background(), stdout: &buf, stderr: &errs}, []string{"replace-children", "-c", path, "--dry-run", "--show-ids", "--lanes", "thr_lane_01"}, nil)
	if code != exitOK || !strings.Contains(buf.String(), "Would create 1 successor thread(s): 1 child lane(s)") || !strings.Contains(buf.String(), "Eligible lanes (1): thr_lane_01\n") || strings.Contains(buf.String(), "thr_lane_00") || strings.Contains(buf.String(), "thr_lane_02") {
		t.Fatal(code, buf.String(), errs.String())
	}
	code, out, errText := runReplace(t, path, "--model", "example-small-model", "--lanes", "thr_lane_01, thr_lane_02, thr_lane_01")
	if code != exitOK || len(m.spawned) != 2 || !strings.Contains(out, "Created 2 successor thread(s)") {
		t.Fatal(code, out, errText, len(m.spawned))
	}
	st, _ := state.Load(dir)
	if st.Replaced("thr_lane_00") || !st.Replaced("thr_lane_01") || !st.Replaced("thr_lane_02") {
		t.Fatalf("%+v", st.ChildSuccessors)
	}
	for _, bad := range [][]string{
		{"--dry-run", "--lanes", ""},
		{"--dry-run", "--lanes", "not-a-thread"},
		{"--dry-run", "--lanes", "thr_lane_00,"},
		{"--discard-pending-successor", "--lanes", "thr_lane_00"},
	} {
		var o, e bytes.Buffer
		if c := transferCommand(env{ctx: context.Background(), stdout: &o, stderr: &e}, append([]string{"replace-children", "-c", path}, bad...), nil); c != exitUsage {
			t.Fatalf("args %v: code=%d out=%s err=%s", bad, c, o.String(), e.String())
		}
	}
}

func TestTransferReplaceChildrenMakerReadsWholeLogs(t *testing.T) {
	dir := t.TempDir()
	a, ok := newSuccessorMaker("bb", "thr_source", dir).(*bb.Adapter)
	if !ok || a.InspectionPages() != bb.FullLanePages || a.LaneSummaryFile() != filepath.Join(dir, bb.SuccessorLanesName) {
		t.Fatalf("%T", a)
	}
}
