package supervise

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// keyedChildHashes is what the child-error records hold for ids in the loop
// whose state directory is dir.
func keyedChildHashes(t *testing.T, dir string, ids []string) []string {
	t.Helper()
	key, err := state.ReadLaneKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[childErrorHash(key, id)] = true
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func coveredHashes(c []decide.CoveredChild) []string {
	out := make([]string, 0, len(c))
	for _, x := range c {
		out = append(out, x.Hash)
	}
	sort.Strings(out)
	return out
}

// The same errored child is recorded under a different name in each loop,
// and never under the unkeyed hash that would name it alike everywhere.
func TestChildErrorRecordsAreKeyedPerLoop(t *testing.T) {
	errored := children("thr_child_a", "thr_child_b")
	var got [][]string
	for i := 0; i < 2; i++ {
		w, p := childReportWorld(t)
		p.obs.ErroredChildren = errored
		runTick(t, w, t0)
		st, _ := state.Load(w.dir)
		if st.ChildErrorReport == nil || !st.ChildHashesKeyed {
			t.Fatalf("loop %d: no report record or not marked keyed: %+v", i, st)
		}
		want := keyedChildHashes(t, w.dir, errored)
		if a, r := coveredHashes(st.ChildErrorsAnnounced), coveredHashes(st.ChildErrorReport.Children); !reflect.DeepEqual(a, want) || !reflect.DeepEqual(r, want) {
			t.Fatalf("loop %d: announced %v, reported %v, want %v", i, a, r, want)
		}
		for _, h := range decide.ChildHashes(errored) {
			if want[0] == h || want[1] == h {
				t.Fatalf("loop %d: recorded the unkeyed hash %s", i, h)
			}
		}
		got = append(got, want)
	}
	if got[0][0] == got[1][0] || got[0][0] == got[1][1] || got[0][1] == got[1][0] || got[0][1] == got[1][1] {
		t.Fatalf("the same child has the same name in two loops: %v", got)
	}
}

// A record written before the hashes were keyed is rewritten under the key
// for every child the check observes, so nothing is announced or reported a
// second time. A hash for a child not observed is kept as it was and ages
// out by the ordinary rule. The rewrite happens once.
func TestUnkeyedChildRecordsAreRewrittenWithoutRepeating(t *testing.T) {
	w, p := childReportWorld(t)
	errored := children("thr_child_a", "thr_child_b")
	gone := decide.ChildHashes([]string{"thr_child_gone"})[0]
	unkeyed := append(decide.ChildHashes(errored), gone)
	sort.Strings(unkeyed)
	st, _ := state.Load(w.dir)
	st.ChildErrorsAnnounced = decide.CoverChildren(nil, unkeyed, t0.Add(-time.Minute), 200)
	st.ChildErrorReport = &state.ChildErrorReport{Children: decide.CoverChildren(nil, unkeyed, t0.Add(-time.Minute), 200), Reports: 1, Outcome: state.ChildReportRequested, DetectedAt: t0.Add(-time.Minute), Errored: 3, Complete: true}
	st.ChildErrorNoticeFor, st.ChildErrorNoticeAttempts = strings.Join(decide.ChildHashes(errored), ","), 1
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	p.obs.ErroredChildren = errored
	p.obs.ChildrenUnverified = true // an incomplete listing: the unobserved child is kept as it is
	runTick(t, w, t0)
	st, _ = state.Load(w.dir)
	keyed := keyedChildHashes(t, w.dir, errored)
	want := append(append([]string(nil), keyed...), gone)
	sort.Strings(want)
	if st.ChildHashesKeyed || !reflect.DeepEqual(coveredHashes(st.ChildErrorsAnnounced), want) || !reflect.DeepEqual(coveredHashes(st.ChildErrorReport.Children), want) {
		t.Fatalf("records not rewritten: keyed=%v announced=%v reported=%+v", st.ChildHashesKeyed, st.ChildErrorsAnnounced, st.ChildErrorReport)
	}
	if st.ChildErrorNoticeFor != strings.Join(keyed, ",") {
		t.Fatalf("pending notice key not rewritten: %q", st.ChildErrorNoticeFor)
	}
	if len(childReports(w)) != 0 || len(notes(p)) != 0 {
		t.Fatalf("told again after the rewrite: %d reports, notices %v", len(childReports(w)), notes(p))
	}
	// That listing was incomplete, so the rewrite is not finished. A child
	// the incomplete listing left out, still in error, is translated by the
	// next complete listing and not told about again.
	p.obs.ErroredChildren, p.obs.ChildrenUnverified = children("thr_child_a", "thr_child_b", "thr_child_gone"), false
	runTick(t, w, t0.Add(time.Minute))
	again, _ := state.Load(w.dir)
	all := keyedChildHashes(t, w.dir, p.obs.ErroredChildren)
	if !again.ChildHashesKeyed || !reflect.DeepEqual(coveredHashes(again.ChildErrorsAnnounced), all) || len(childReports(w)) != 0 || len(notes(p)) != 0 {
		t.Fatalf("complete listing: keyed=%v announced=%v reports=%d notices=%v", again.ChildHashesKeyed, again.ChildErrorsAnnounced, len(childReports(w)), notes(p))
	}
}

// Without a readable key nothing about errored children is compared, so the
// rejected-notice count is not reset.
func TestUnreadableKeyKeepsTheNoticeAttempts(t *testing.T) {
	w, p := childReportWorld(t)
	st, _ := state.Load(w.dir)
	st.ChildErrorNoticeFor, st.ChildErrorNoticeAttempts = "pending-example", 2
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.dir, state.LaneKeyName), []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.obs.ErroredChildren = children("thr_child_a")
	res := runTick(t, w, t0)
	st, _ = state.Load(w.dir)
	if st.ChildErrorNoticeFor != "pending-example" || st.ChildErrorNoticeAttempts != 2 || len(notes(p)) != 0 || !strings.Contains(strings.Join(res.Warnings, ";"), "lane key cannot be read") {
		t.Fatalf("for=%q attempts=%d notices=%v warnings=%v", st.ChildErrorNoticeFor, st.ChildErrorNoticeAttempts, notes(p), res.Warnings)
	}
}
