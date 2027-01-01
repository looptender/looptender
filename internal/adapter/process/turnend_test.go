package process

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestStatusReportsHowLongAgoTheTurnEnded(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		json string
		ago  time.Duration
		ok   bool
	}{
		"idle":            {`{"state":"idle","endedSecondsAgo":42}`, 42 * time.Second, true},
		"just now":        {`{"state":"idle","endedSecondsAgo":0}`, 0, true},
		"failed":          {`{"state":"error","endedSecondsAgo":7}`, 7 * time.Second, true},
		"not reported":    {`{"state":"idle"}`, 0, false},
		"still running":   {`{"state":"active","endedSecondsAgo":42}`, 0, false},
		"in the future":   {`{"state":"idle","endedSecondsAgo":-1}`, 0, false},
		"over a year ago": {`{"state":"idle","endedSecondsAgo":99999999999}`, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			a := New(config.Process{StatusCommand: []string{script(t, "echo '"+tc.json+"'", "echo "+tc.json)}})
			a.now = func() time.Time { return now }
			if _, err := a.Observe(context.Background()); err != nil {
				t.Fatal(err)
			}
			if at, ok := a.LastTurnEndedAt(); ok != tc.ok || ok && !at.Equal(now.Add(-tc.ago)) {
				t.Fatalf("ended %v %v", at, ok)
			}
		})
	}
}

func TestAFailedReadForgetsTheTurnEnd(t *testing.T) {
	a := New(config.Process{StatusCommand: []string{script(t, "exit 1", "exit /b 1")}})
	a.turnEndedAt = time.Now()
	if obs, err := a.Observe(context.Background()); err == nil || obs.State != decide.Unknown {
		t.Fatalf("%+v %v", obs, err)
	}
	if at, ok := a.LastTurnEndedAt(); ok {
		t.Fatalf("kept %v", at)
	}
}

func TestPollTurnDoesNotWaitForACommandThatHangs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script with a child that keeps stdout open")
	}
	a := New(config.Process{StatusCommand: []string{script(t, "sleep 20; echo '{\"state\":\"idle\"}'", "")}})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if obs, err := a.PollTurn(ctx); err == nil || obs.State != decide.Unknown {
		t.Fatalf("%+v %v", obs, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("held the loop for %s", took)
	}
}
