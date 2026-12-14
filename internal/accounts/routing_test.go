package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestValidReservePercent(t *testing.T) {
	for _, ok := range []int{0, 5, 10, 15, 25, 50} {
		if !ValidReservePercent(ok) {
			t.Fatalf("ValidReservePercent(%d) = false, want true", ok)
		}
	}
	for _, bad := range []int{-5, -1, 1, 3, 12, 55, 100} {
		if ValidReservePercent(bad) {
			t.Fatalf("ValidReservePercent(%d) = true, want false", bad)
		}
	}
}

func TestAccountReservesLifecycleAndGuards(t *testing.T) {
	dir, ids := orderFixture(t, 1)
	accountID := ids[0]
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	rf, err := LoadReserves(dir)
	if err != nil || rf.SchemaVersion != 1 || len(rf.Reserves) != 0 {
		t.Fatalf("LoadReserves empty: %+v, %v", rf, err)
	}
	person := ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	agent := ReserveChanger{By: "thread thr_example", Caller: "bb_thread", Via: "panel"}

	before, after, err := SetReserve(dir, accountID, 20, false, agent, now)
	if err != nil || before != 0 || after != 20 {
		t.Fatalf("raise by agent: got %d->%d err=%v", before, after, err)
	}

	if _, _, err := SetReserve(dir, accountID, 10, false, agent, now.Add(time.Minute)); !errors.Is(err, ErrPersonRequired) {
		t.Fatalf("lowering by non-person: got %v, want ErrPersonRequired", err)
	}

	before, after, err = SetReserve(dir, accountID, 10, true, person, now.Add(2*time.Minute))
	if err != nil || before != 20 || after != 10 {
		t.Fatalf("lower by person: got %d->%d err=%v", before, after, err)
	}

	before, after, err = SetReserve(dir, accountID, 0, true, person, now.Add(3*time.Minute))
	if err != nil || before != 10 || after != 0 {
		t.Fatalf("clear by person: got %d->%d err=%v", before, after, err)
	}

	rf, err = LoadReserves(dir)
	if err != nil {
		t.Fatalf("LoadReserves after: %v", err)
	}
	if _, exists := rf.Reserves[accountID]; exists {
		t.Fatalf("zero reserve should be omitted from map: %+v", rf.Reserves)
	}
	if len(rf.History) != 3 {
		t.Fatalf("history len = %d, want 3", len(rf.History))
	}

	if _, _, err := SetReserve(dir, "0123456789abcdef0123456789abcdef", 15, true, person, now); !errors.Is(err, ErrChanged) {
		t.Fatalf("unknown account: got %v, want ErrChanged", err)
	}
	if _, _, err := SetReserve(dir, accountID, 17, true, person, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-step percent: got %v, want ErrInvalid", err)
	}
	if _, _, err := SetReserve(dir, accountID, 55, true, person, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over-max percent: got %v, want ErrInvalid", err)
	}
}

func TestSetReserveFromRefusesAMovedReserve(t *testing.T) {
	dir, ids := orderFixture(t, 1)
	accountID := ids[0]
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	person := ReserveChanger{By: "person", Caller: "person", Via: "panel"}

	if _, _, err := SetReserveFrom(dir, accountID, 0, 20, true, person, now); err != nil {
		t.Fatalf("from 0 to 20: %v", err)
	}
	before, after, err := SetReserveFrom(dir, accountID, 0, 30, true, person, now.Add(time.Minute))
	if !errors.Is(err, ErrReserveMoved) || before != 20 || after != 20 {
		t.Fatalf("stale from 0: got %d->%d err=%v, want ErrReserveMoved at 20", before, after, err)
	}
	if _, _, err := SetReserveFrom(dir, accountID, 3, 30, true, person, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid from: got %v, want ErrInvalid", err)
	}
	before, after, err = SetReserveFrom(dir, accountID, 20, 30, true, person, now.Add(2*time.Minute))
	if err != nil || before != 20 || after != 30 {
		t.Fatalf("from 20 to 30: got %d->%d err=%v", before, after, err)
	}
	rf, err := LoadReserves(dir)
	if err != nil || rf.Reserves[accountID] != 30 || len(rf.History) != 2 {
		t.Fatalf("after: %+v err=%v", rf, err)
	}
}

func TestAccountReservesCorruptAndHistoryCap(t *testing.T) {
	dir, ids := orderFixture(t, 1)
	accountID := ids[0]
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	person := ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	for i := 0; i < 25; i++ {
		pct := 5
		if i%2 == 1 {
			pct = 10
		}
		if _, _, err := SetReserve(dir, accountID, pct, true, person, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("SetReserve %d: %v", i, err)
		}
	}
	rf, err := LoadReserves(dir)
	if err != nil {
		t.Fatalf("LoadReserves: %v", err)
	}
	if len(rf.History) != ReserveHistoryLimit {
		t.Fatalf("history len = %d, want %d", len(rf.History), ReserveHistoryLimit)
	}
	if err := os.WriteFile(filepath.Join(dir, ReservesFileName), []byte(`{"schemaVersion":1,"reserves":{},"extra":1}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := LoadReserves(dir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown field should fail: got %v", err)
	}
}

func TestAccountRoutingToggle(t *testing.T) {
	dir, _ := orderFixture(t, 1)
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	rf, err := LoadRouting(dir)
	if err != nil || rf.DefaultRouteOrder {
		t.Fatalf("default LoadRouting: %+v, %v", rf, err)
	}
	person := ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	agent := ReserveChanger{By: "thread thr_example", Caller: "bb_thread", Via: "panel"}
	if _, _, err := SetDefaultRouteOrder(dir, true, agent, now); !errors.Is(err, ErrPersonRequired) {
		t.Fatalf("non-person toggle: got %v, want ErrPersonRequired", err)
	}
	before, after, err := SetDefaultRouteOrder(dir, true, person, now)
	if err != nil || before || !after {
		t.Fatalf("enable: %v->%v err=%v", before, after, err)
	}
	rf, err = LoadRouting(dir)
	if err != nil || !rf.DefaultRouteOrder || rf.Caller != "person" {
		t.Fatalf("loaded after enable: %+v, %v", rf, err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, RoutingFileName))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("routing file mode = %v err=%v, want 0600", st, err)
		}
		if err := os.Chmod(filepath.Join(dir, RoutingFileName), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadRouting(dir); !errors.Is(err, ErrInvalid) {
			t.Fatalf("world-readable routing file should fail: got %v", err)
		}
		if err := os.Chmod(filepath.Join(dir, RoutingFileName), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before, after, err = SetDefaultRouteOrder(dir, false, person, now.Add(time.Minute))
	if err != nil || !before || after {
		t.Fatalf("disable: %v->%v err=%v", before, after, err)
	}
	target := filepath.Join(dir, "other.json")
	if err := os.WriteFile(target, []byte(`{"schemaVersion":1,"reserves":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, ReservesFileName)); err == nil {
		if _, err := LoadReserves(dir); !errors.Is(err, ErrInvalid) {
			t.Fatalf("symlinked reserves file should fail: got %v", err)
		}
	}
}

func TestProjectRouteOrder(t *testing.T) {
	acctA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	acctB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	acctC := "cccccccccccccccccccccccccccccccc"
	routes := []config.Route{
		{ID: "a-large", Account: acctA},
		{ID: "unbound-1"},
		{ID: "a-small", Account: acctA},
		{ID: "b-main", Account: acctB},
		{ID: "c-main", Account: acctC},
		{ID: "unbound-2"},
	}
	got := ProjectRouteOrder([]string{acctC, acctB, acctA}, routes)
	want := []string{"c-main", "unbound-1", "b-main", "a-large", "a-small", "unbound-2"}
	if !slices.Equal(got, want) {
		t.Fatalf("ProjectRouteOrder = %v, want %v", got, want)
	}
	if got := ProjectRouteOrder([]string{acctA}, nil); got != nil {
		t.Fatalf("empty routes = %v, want nil", got)
	}
}

func TestProjectRouteOrderKeepsEachProviderInItsPlaces(t *testing.T) {
	claudeA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	claudeB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	codexA := "cccccccccccccccccccccccccccccccc"
	codexB := "dddddddddddddddddddddddddddddddd"
	routes := []config.Route{
		{ID: "claude-a", Provider: "claude-code", Account: claudeA},
		{ID: "codex-a", Provider: "codex", Account: codexA},
		{ID: "claude-b", Provider: "claude-code", Account: claudeB},
		{ID: "unbound", Provider: "codex"},
		{ID: "codex-b", Provider: "codex", Account: codexB},
	}
	cases := []struct {
		name  string
		order []string
		want  []string
	}{
		{"unchanged", []string{claudeA, codexA, claudeB, codexB}, []string{"claude-a", "codex-a", "claude-b", "unbound", "codex-b"}},
		{"swap within Claude Code", []string{claudeB, claudeA, codexA, codexB}, []string{"claude-b", "codex-a", "claude-a", "unbound", "codex-b"}},
		{"swap within Codex", []string{claudeA, claudeB, codexB, codexA}, []string{"claude-a", "codex-b", "claude-b", "unbound", "codex-a"}},
		{"every Codex account first moves no route across providers", []string{codexA, codexB, claudeA, claudeB}, []string{"claude-a", "codex-a", "claude-b", "unbound", "codex-b"}},
		{"accounts interleaved the other way", []string{codexB, claudeB, codexA, claudeA}, []string{"claude-b", "codex-b", "claude-a", "unbound", "codex-a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProjectRouteOrder(tc.order, routes); !slices.Equal(got, tc.want) {
				t.Fatalf("ProjectRouteOrder = %v, want %v", got, tc.want)
			}
		})
	}
}
