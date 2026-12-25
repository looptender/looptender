package schedule

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

type Job struct {
	Occurrence string
	Route      Route
	Workdir    string
	Prompt     []byte
	Command    []string
	Timeout    time.Duration
}

type Result struct {
	Started   bool
	Unsafe    bool
	ExitCode  *int
	TimedOut  bool
	Stopped   bool
	Completed bool
	Class     string
	Declined  bool
	Partial   bool
}

type Executor interface {
	Run(ctx context.Context, job Job, started func(pid int) error) Result
}

type Clock func() time.Time

type PassReport struct {
	Busy    bool
	Waiting []string
	Ran     []Occurrence
	Unknown []string
	Orphans []string
}

func liveOrphans(f *File) []string {
	var out []string
	for _, o := range f.Occurrences {
		if o.State == StateUnknown && o.PID > 0 && processAlive(o.PID) {
			out = append(out, o.ID)
		}
	}
	return out
}

const maxRunsPerPass = 20

type PassOptions struct {
	SkipCommands bool
}

func Pass(ctx context.Context, st Store, now Clock, exec Executor, routes RouteLookup) (PassReport, error) {
	return PassWith(ctx, st, now, exec, routes, PassOptions{})
}

func PassWith(ctx context.Context, st Store, now Clock, exec Executor, routes RouteLookup, opt PassOptions) (PassReport, error) {
	var rep PassReport
	if err := os.MkdirAll(st.Dir, 0o700); err != nil {
		return rep, err
	}
	l, err := lock.AcquireNamed(st.Dir, executorLock)
	if errors.Is(err, lock.ErrHeld) {
		rep.Busy = true
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	defer l.Release()

	if err := st.Update(func(f *File) error {
		for i := range f.Occurrences {
			o := &f.Occurrences[i]
			if o.State == StateAdmitted || o.State == StateRunning {
				o.PriorState, o.State, o.Reason = o.State, StateUnknown, ReasonExecutorGone
				rep.Unknown = append(rep.Unknown, o.ID)
			}
		}
		f.LastPass = now().UTC()
		return nil
	}); err != nil {
		return rep, err
	}

	if f, err := st.Load(); err != nil {
		return rep, err
	} else {
		if opt.SkipCommands {
			rep.Waiting = waitingCommands(f)
		}
		if rep.Orphans = liveOrphans(f); len(rep.Orphans) > 0 {
			return rep, nil
		}
	}

	for i := 0; i < maxRunsPerPass && ctx.Err() == nil; i++ {
		var job *Job
		if err := st.Update(func(f *File) error {
			job = admitNext(f, now().UTC(), routes, opt.SkipCommands)
			f.LastPass = now().UTC()
			return nil
		}); err != nil {
			return rep, err
		}
		if job == nil {
			break
		}
		res := exec.Run(ctx, *job, func(pid int) error {
			return st.Update(func(f *File) error {
				o, ok := f.Occurrence(job.Occurrence)
				if !ok || o.State != StateAdmitted {
					return errors.New("occurrence is no longer admitted")
				}
				o.State, o.PID, o.Started = StateRunning, pid, now().UTC()
				return nil
			})
		})
		var final Occurrence
		if err := st.Update(func(f *File) error {
			o, ok := f.Occurrence(job.Occurrence)
			if !ok {
				return nil
			}
			settle(o, res, now().UTC())
			final = *o
			return nil
		}); err != nil {
			return rep, err
		}
		rep.Ran = append(rep.Ran, final)
	}
	return rep, nil
}

func settle(o *Occurrence, res Result, now time.Time) {
	o.Ended, o.ExitCode, o.Class = now, res.ExitCode, res.Class
	if o.Started.IsZero() && res.Started {
		o.Started = now
	}
	switch {
	case !res.Started && res.Unsafe:
		o.State, o.Reason = StateFailed, "unsafe_start_refused"
	case !res.Started:
		o.State, o.Reason = StateFailed, "start_failed"
	case res.TimedOut:
		o.State, o.Reason = StateFailed, "timeout"
	case res.Stopped:
		o.State, o.Reason = StateUnknown, ReasonStoppedByExecutor
	case res.Declined:
		o.State, o.Reason = StateHeld, res.Class
	case res.Completed && res.Partial:
		o.State, o.Reason = StateSucceeded, ReasonStoppedAtCostCap
	case res.Completed:
		o.State, o.Reason = StateSucceeded, ""
	case res.ExitCode != nil && *res.ExitCode != 0:
		o.State, o.Reason = StateFailed, "exit_nonzero"
	default:
		o.State, o.Reason = StateFailed, "unclassified_result"
	}
}

func holdReason(f *File, id string) string {
	if h, ok := f.Hold(id); ok {
		if h.State == StateUnknown {
			return ReasonUnknownOutcome
		}
		return ReasonHeld
	}
	return ""
}

func lastStart(f *File, id string) time.Time {
	var t time.Time
	for _, o := range f.Occurrences {
		if o.Schedule == id && o.Started.After(t) {
			t = o.Started
		}
	}
	return t
}

func busySpans(f *File, id string) []span {
	var out []span
	for _, o := range f.Occurrences {
		if o.Schedule == id && !o.Started.IsZero() && (!o.Ended.IsZero() || o.State == StateRunning) {
			out = append(out, span{o.Started, o.Ended})
		}
	}
	return out
}

func waitingCommands(f *File) []string {
	var out []string
	for _, s := range f.Schedules {
		if s.IsCommand() {
			if _, ok := f.ActiveFor(s.ID); ok || s.Enabled() {
				out = append(out, s.ID)
			}
		}
	}
	return out
}

func admitNext(f *File, now time.Time, routes RouteLookup, skipCommands bool) *Job {
	for i := range f.Occurrences {
		o := &f.Occurrences[i]
		if o.State != StateRequested {
			continue
		}
		s, ok := f.Find(o.Schedule)
		if !ok {
			o.State, o.Reason = StateSkipped, ReasonScheduleRemoved
			continue
		}
		if skipCommands && s.IsCommand() {
			continue
		}
		if r := holdReason(f, s.ID); r != "" {
			o.State, o.Reason = StateSkipped, r
			continue
		}
		if last := lastStart(f, s.ID); !last.IsZero() && now.Sub(last) < MinSpacing {
			continue
		}
		if job := admit(s, o, now, routes); job != nil {
			return job
		}
	}
	for i := range f.Schedules {
		s := &f.Schedules[i]
		if !s.Enabled() || skipCommands && s.IsCommand() {
			continue
		}
		rev, err := s.CurrentRevision(routes)
		in := planInput{
			s: *s, now: now, hold: holdReason(f, s.ID),
			routeRefused: routeRefusedReason(err), revisionChanged: err != nil || rev != s.EnabledRevision,
			exists:    func(id string) bool { _, ok := f.Occurrence(id); return ok },
			lastStart: lastStart(f, s.ID), busy: busySpans(f, s.ID),
		}
		records, fire, through := plan(in)
		for _, r := range records {
			f.record(r)
		}
		s.EvaluatedThrough = through
		if fire == nil {
			continue
		}
		f.record(*fire)
		o, _ := f.Occurrence(fire.ID)
		if job := admit(s, o, now, routes); job != nil {
			return job
		}
	}
	return nil
}

func routeRefusedReason(err error) string {
	if refused, ok := RefusedRoute(err); ok {
		return refused.Reason
	}
	return ""
}

func admit(s *Schedule, o *Occurrence, now time.Time, routes RouteLookup) *Job {
	res, err := s.Resolve(routes)
	timeout, terr := ParseTimeout(s.Timeout)
	if err != nil || terr != nil || res.Revision != o.Revision {
		o.State, o.Reason, o.Attempt = StateSkipped, ReasonRevisionChanged, ""
		if reason := routeRefusedReason(err); reason != "" {
			o.Reason = reason
		}
		return nil
	}
	o.State, o.Recorded = StateAdmitted, now
	if o.Attempt == "" {
		o.Attempt = o.ID + "#1"
	}
	return &Job{Occurrence: o.ID, Route: res.Route, Workdir: s.Workdir, Prompt: res.Prompt, Command: res.Command, Timeout: timeout}
}
