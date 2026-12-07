package schedule

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

// Job is one attempt for an executor to run.
type Job struct {
	Occurrence string
	Route      Route
	Workdir    string
	Prompt     []byte
	Timeout    time.Duration
}

// Result is what an executor observed. Only structured facts: the exit
// code, the timeout, and the provider's structured result.
type Result struct {
	// Started: the process was started.
	Started  bool
	ExitCode *int
	TimedOut bool
	// Stopped: the executor itself was told to stop and ended the process.
	Stopped bool
	// Completed: the provider's structured result reports a completed turn
	// and the exit code agrees.
	Completed bool
	// Class is the provider's structured error class, if any.
	Class string
	// Declined: the provider refused or the account is restricted.
	Declined bool
}

// Executor runs one job. started is called with the process ID once the
// process runs; if it returns an error the executor ends the process.
type Executor interface {
	Run(ctx context.Context, job Job, started func(pid int) error) Result
}

// Clock returns the current time.
type Clock func() time.Time

// PassReport says what one pass did.
type PassReport struct {
	// Busy: another executor holds the lock; this pass did nothing.
	Busy bool
	// Ran are the occurrences attempted, in order, with their final state.
	Ran []Occurrence
	// Unknown are occurrences found without an executor and marked unknown.
	Unknown []string
}

// maxRunsPerPass bounds how many attempts one pass makes.
const maxRunsPerPass = 20

// Pass runs one evaluation: it marks occurrences left by an executor that
// is gone as unknown, then admits and runs due occurrences one at a time
// until none is due. Only one executor runs per directory.
func Pass(ctx context.Context, st Store, now Clock, exec Executor, routes RouteLookup) (PassReport, error) {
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

	for i := 0; i < maxRunsPerPass && ctx.Err() == nil; i++ {
		var job *Job
		if err := st.Update(func(f *File) error {
			job = admitNext(f, now().UTC(), routes)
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

// settle records an executor's result on its occurrence.
func settle(o *Occurrence, res Result, now time.Time) {
	o.Ended, o.ExitCode, o.Class = now, res.ExitCode, res.Class
	if o.Started.IsZero() && res.Started {
		o.Started = now
	}
	switch {
	case !res.Started:
		o.State, o.Reason = StateFailed, "start_failed"
	case res.TimedOut:
		o.State, o.Reason = StateFailed, "timeout"
	case res.Stopped:
		o.State, o.Reason = StateFailed, "stopped_by_executor"
	case res.Declined:
		o.State, o.Reason = StateHeld, res.Class
	case res.Completed:
		o.State, o.Reason = StateSucceeded, ""
	case res.ExitCode != nil && *res.ExitCode != 0:
		o.State, o.Reason = StateFailed, "exit_nonzero"
	default:
		o.State, o.Reason = StateFailed, "unclassified_result"
	}
}

// holdReason returns why a schedule is held, or "".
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
		// An attempt with no end counts only while it is running; an
		// unknown one holds the schedule instead.
		if o.Schedule == id && !o.Started.IsZero() && (!o.Ended.IsZero() || o.State == StateRunning) {
			out = append(out, span{o.Started, o.Ended})
		}
	}
	return out
}

// admitNext picks the next occurrence to run, records it admitted, and
// returns its job; or records what it judged and returns nil.
func admitNext(f *File, now time.Time, routes RouteLookup) *Job {
	// Requested manual runs first, oldest first.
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
		if r := holdReason(f, s.ID); r != "" {
			o.State, o.Reason = StateSkipped, r
			continue
		}
		if last := lastStart(f, s.ID); !last.IsZero() && now.Sub(last) < MinSpacing {
			continue // waits until spacing allows
		}
		if job := admit(s, o, now, routes); job != nil {
			return job
		}
	}
	for i := range f.Schedules {
		s := &f.Schedules[i]
		if !s.Enabled() {
			continue
		}
		rev, err := s.CurrentRevision(routes)
		in := planInput{
			s: *s, now: now, hold: holdReason(f, s.ID),
			revisionChanged: err != nil || rev != s.EnabledRevision,
			exists:          func(id string) bool { _, ok := f.Occurrence(id); return ok },
			lastStart:       lastStart(f, s.ID), busy: busySpans(f, s.ID),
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

// admit checks an occurrence against the schedule's current definition and,
// when it still matches, records it admitted and returns its job.
func admit(s *Schedule, o *Occurrence, now time.Time, routes RouteLookup) *Job {
	rev, err := s.CurrentRevision(routes)
	if err != nil || rev != o.Revision {
		o.State, o.Reason = StateSkipped, ReasonRevisionChanged
		return nil
	}
	// The prompt sent is the one the revision was computed from.
	prompt, digest, err := ReadPrompt(s.PromptFile)
	r, rerr := routes(s.Route)
	timeout, terr := ParseTimeout(s.Timeout)
	if err != nil || rerr != nil || terr != nil || digest != s.PromptSHA256 {
		o.State, o.Reason = StateSkipped, ReasonRevisionChanged
		return nil
	}
	o.State, o.Recorded = StateAdmitted, now
	if o.Attempt == "" {
		o.Attempt = o.ID + "#1"
	}
	return &Job{Occurrence: o.ID, Route: r, Workdir: s.Workdir, Prompt: prompt, Timeout: timeout}
}
