package nativelane

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestClaudeLaneScopeRequiresSameFailureAtReservationAndStart(t *testing.T) {
	for _, change := range []string{"none", "before reservation", "before start", "expired", "another turn", "crash"} {
		t.Run(change, func(t *testing.T) {
			f, l, a, r, now := moveFixture(t)
			a.Claude.Model = "claude-opus-4"
			old, err := LaneAgentWith(a, l.Worktree, HandoffPath(r.StateDir, l.ID), l.ID, r.OwnFolders)
			if err != nil {
				t.Fatal(err)
			}
			l.MoveSettings = moveSettings(old)
			l.State, l.ErrorClass, l.Limit, l.SettledAt, l.SessionID = Running, "", nil, nil, ""
			f.Lanes[0] = l
			if err := save(r.StateDir, f); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
			weekly := weeklyClaudeTurn(t)
			write := func(body string) {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(strings.Split(weekly, "\n")[2])
			if _, err := Settle(t.Context(), r.StateDir, func(string) (config.Agent, bool) { return a, true }, now, true); err != nil {
				t.Fatal(err)
			}
			reload := func() Lane {
				got, _, err := Load(r.StateDir)
				if err != nil || got.Version != VersionWithClaudeScope {
					t.Fatal("scope not saved", err)
				}
				return got.Lanes[0]
			}
			lanes := []Lane{reload()}
			if err := ClaimClaudeScope(r.StateDir, lanes); err != nil {
				t.Fatal(err)
			}
			if change == "crash" {
				snapshot := filepath.Join(t.TempDir(), "saved")
				if err := os.Rename(r.StateDir, snapshot); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(r.StateDir, os.DirFS(snapshot)); err != nil {
					t.Fatal(err)
				}
				lanes[0] = reload()
				if err := ClaimClaudeScope(r.StateDir, lanes); err != nil {
					t.Fatal(err)
				}
				if err := ClaimClaudeScope(r.StateDir, lanes); err == nil {
					t.Fatal("third read")
				}
				return
			}
			l = lanes[0]
			r.ClaudeScope = &ClaudeScope{Lane: l, Families: []string{"opus"}, Until: now.Add(time.Hour), Current: func() bool { return true }}
			switch change {
			case "before reservation":
				write(weekly)
			case "expired":
				r.ClaudeScope.Until = now
			case "another turn":
				prior := *l.Limit
				prior.Turn = prior.Turn.Add(-time.Second)
				r.ClaudeScope.Lane.Limit = &prior
			}
			plan, err := ReserveMove(l, a, r, config.LanesSame, now, 0)
			if change != "none" && change != "before start" {
				if err == nil {
					t.Fatal("reserved with stale evidence")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if change == "before start" {
				write(weekly)
			}
			plan.Agent.Claude.CLI = filepath.Join(t.TempDir(), "example")
			called := false
			err = ResumeHeadless(t.Context(), plan, r.StateDir, func() bool { called = true; return false })
			if err == nil || called != (change == "none") {
				t.Fatal("unexpected start guard", called, err)
			}
		})
	}
}
