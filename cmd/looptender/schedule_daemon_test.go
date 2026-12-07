package main

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/state"
)

func onePass(t *testing.T, s *daemoninfo.Server) {
	t.Helper()
	s.Update("checking", nil)
	time.Sleep(20 * time.Millisecond)
	next := time.Now().Add(time.Minute)
	s.Update("waiting", &next)
}

func TestDaemonStatusSaysWhenItsLastPassBegan(t *testing.T) {
	dir := t.TempDir()
	s, err := daemoninfo.Start(dir, version, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started := time.Now()
	onePass(t, s)
	d := inspectDaemon(context.Background(), dir, version, false)
	if d.State != "responsive" || d.LastPassStartedAt == nil || d.LastPassAt == nil || d.LastPassStartedAt.Before(started) || !d.LastPassAt.After(*d.LastPassStartedAt) {
		t.Fatalf("%+v", d)
	}
	loop := config.Loop{StateDir: dir}
	ctl := control.File{Enabled: true}
	gaps := []time.Duration{10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	own := state.File{CheckedAt: *d.LastPassStartedAt, CheckFinishedAt: d.LastPassStartedAt.Add(time.Millisecond), ScheduleGaps: gaps}
	if sch := describeSchedule(&loop, own, ctl, &d, time.Now().Add(4*time.Hour)); sch.NotRecorded || !sch.Slept {
		t.Fatalf("its own pass: %+v", sch)
	}
	earlier := state.File{CheckedAt: started.Add(-time.Hour), CheckFinishedAt: started.Add(-time.Hour), ScheduleGaps: gaps}
	if sch := describeSchedule(&loop, earlier, ctl, &d, time.Now().Add(4*time.Hour)); !sch.NotRecorded || sch.Slept || !sch.Overdue {
		t.Fatalf("a later pass: %+v", sch)
	}
}

func TestDaemonHandsItsPassesToItsChecks(t *testing.T) {
	dir := t.TempDir()
	s, err := daemoninfo.Start(dir, version, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	onePass(t, s)
	s.Update("checking", nil)
	e := env{ctx: daemonPassContext(context.Background(), s), stdout: io.Discard, stderr: io.Discard}
	opts := tickOptions(e, &config.Config{Loop: config.Loop{StateDir: dir}}, false)
	if opts.Daemon.StartedAt.IsZero() || opts.Daemon.LastPassStartedAt.IsZero() || !opts.Daemon.LastPassStartedAt.Equal(s.LastPassStartedAt()) || !opts.Daemon.LastPassAt.Equal(s.LastPassAt()) {
		t.Fatalf("%+v", opts.Daemon)
	}
	if outside := tickOptions(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, &config.Config{Loop: config.Loop{StateDir: dir}}, false); !outside.Daemon.StartedAt.IsZero() {
		t.Fatalf("outside a daemon: %+v", outside.Daemon)
	}
}

func TestAControlChangeDuringAPassEndsThePass(t *testing.T) {
	dir := t.TempDir()
	s, err := daemoninfo.Start(dir, version, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration, cfg.Loop.Daemon.ControlPoll.Duration = time.Hour, time.Hour
	s.Update("checking", nil)
	began := time.Now()
	if !waitForNextWithPoll(context.Background(), cfg, "a signature from before the change", s, func(context.Context) bool { return false }) {
		t.Fatal("the daemon was told to exit")
	}
	if at := s.LastPassAt(); at.Before(began) {
		t.Fatalf("the pass did not end: %v", at)
	}
}
