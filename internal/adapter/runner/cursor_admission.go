package runner

import (
	"context"
	"errors"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
)

var errCursorAdmissionBusy = errors.New("cursor: another sender or initializer owns admission")
var errCursorCleanup = errors.New("cursor: coordination cleanup could not be fully verified")
var errCursorTurnStarted = errors.New("cursor: turn started")
var errCursorStartUnknown = errors.New("cursor: launch outcome is unknown; no no-start claim can be made")

const cursorAdmissionBudget = time.Second

var cursorAdmissionLimit = cursorAdmissionBudget

func SetCursorAdmissionBudgetForTest(d time.Duration) { cursorAdmissionLimit = d }

type cursorCoordination struct {
	query            func(context.Context, string) (admission.State, error)
	acquire          func(context.Context, string) (*admission.Guard, error)
	release          func(*admission.Guard) admission.ReleaseResult
	operation        func() (*lock.Lock, error)
	releaseOperation func(*lock.Lock) error
	start            func([]string, string, string, []string) error
	now              func() time.Time
	budget           time.Duration
}

func (c *Cursor) coordinationIO() cursorCoordination {
	if c.coordination != nil {
		return *c.coordination
	}
	return cursorCoordination{query: admission.Query, acquire: admission.Acquire, release: (*admission.Guard).Release, operation: c.operation, releaseOperation: (*lock.Lock).Release, start: c.dir.Start, now: time.Now, budget: cursorAdmissionLimit}
}
func cursorContext(ctx context.Context, now time.Time, deadline time.Time) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if d, ok := ctx.Deadline(); ok && !now.Before(d) {
		return context.DeadlineExceeded
	}
	if !deadline.IsZero() && !now.Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
func cursorQueryResult(s admission.State, e error) error {
	if e != nil {
		return e
	}
	if s == admission.Free {
		return nil
	}
	if s == admission.Pending {
		return errCursorOperationBusy
	}
	return admission.ErrUnknown
}
func (c *Cursor) observeAdmission(ctx context.Context, io cursorCoordination) error {
	s, e := io.query(ctx, string(c.dir))
	if canceled := cursorContext(ctx, io.now(), time.Time{}); canceled != nil {
		return errors.Join(e, canceled)
	}
	if e == admission.ErrIncomplete && cursorContext(ctx, io.now(), time.Time{}) == nil {
		a, err := io.acquire(ctx, string(c.dir))
		if err != nil {
			return err
		}
		if a == nil {
			return admission.ErrUnknown
		}
		c.operationPoint("initialization-owned", Status{})
		canceled := cursorContext(ctx, io.now(), time.Time{})
		cleanup := io.release(a).Err()
		if canceled != nil || cleanup != nil {
			return errors.Join(canceled, cleanup)
		}
		s, e = io.query(ctx, string(c.dir))
	}
	return cursorQueryResult(s, e)
}
func (c *Cursor) observeCoordinated(ctx context.Context) (obs decide.Observation, ret error) {
	io := c.coordinationIO()
	unknown := func(e error) (decide.Observation, error) {
		return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown}, e
	}
	if e := c.observeAdmission(ctx, io); e != nil {
		return unknown(e)
	}
	c.operationPoint("admission-clear", Status{})
	o, e := io.operation()
	if e != nil {
		return unknown(e)
	}
	defer func() {
		if io.releaseOperation(o) != nil {
			obs.State, obs.ErrorClass = decide.Unknown, decide.ErrUnknown
			ret = errors.Join(ret, errCursorCleanup)
		}
	}()
	s, e := io.query(ctx, string(c.dir))
	if canceled := cursorContext(ctx, io.now(), time.Time{}); canceled != nil {
		e = errors.Join(e, canceled)
	}
	if e = cursorQueryResult(s, e); e != nil {
		return unknown(e)
	}
	c.operationPoint("admission-reader", Status{})
	return c.observeOwned(ctx)
}

func (c *Cursor) ResetSession() (bool, error) {
	return c.resetCoordinated(context.Background())
}

func (c *Cursor) resetCoordinated(ctx context.Context) (had bool, ret error) {
	io := c.coordinationIO()
	busy := func(e error) (bool, error) {
		if e == errCursorOperationBusy || e == admission.ErrBusy {
			return false, ErrTurnRunning
		}
		return false, e
	}
	if e := c.observeAdmission(ctx, io); e != nil {
		return busy(e)
	}
	o, e := io.operation()
	if e != nil {
		return busy(e)
	}
	defer func() {
		if io.releaseOperation(o) != nil {
			ret = errors.Join(ret, errCursorCleanup)
		}
	}()
	s, e := io.query(ctx, string(c.dir))
	if canceled := cursorContext(ctx, io.now(), time.Time{}); canceled != nil {
		e = errors.Join(e, canceled)
	}
	if e = cursorQueryResult(s, e); e != nil {
		return busy(e)
	}
	return c.resetOwned()
}

func (c *Cursor) sendCoordinated(ctx context.Context, prompt string, mode adapter.Mode) (ret error) {
	io := c.coordinationIO()
	deadline := io.now().Add(io.budget)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	admissionCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	noStart := func(e error) error {
		return errors.Join(adapter.ErrNotStarted{Reason: "cursor: sender admission did not complete"}, e)
	}
	if e := cursorContext(admissionCtx, io.now(), deadline); e != nil {
		return noStart(e)
	}
	a, e := io.acquire(admissionCtx, string(c.dir))
	if e != nil {
		if e == admission.ErrBusy {
			return adapter.ErrNotStarted{Reason: errCursorAdmissionBusy.Error()}
		}
		return noStart(e)
	}
	if a == nil {
		return noStart(admission.ErrUnknown)
	}
	var o *lock.Lock
	started := false
	defer func() {
		var cleanup error
		if o != nil && io.releaseOperation(o) != nil {
			cleanup = errCursorCleanup
		}
		if io.release(a).Err() != nil {
			cleanup = errors.Join(cleanup, admission.ErrCleanup)
		}
		if cleanup != nil {
			if started {
				cleanup = errors.Join(errCursorTurnStarted, cleanup)
			}
			ret = errors.Join(ret, cleanup)
		}
	}()
	c.operationPoint("admission-owned", Status{})
	for {
		if e := cursorContext(admissionCtx, io.now(), deadline); e != nil {
			return noStart(e)
		}
		o, e = io.operation()
		if e != nil && o != nil {
			return noStart(admission.ErrUnknown)
		}
		if e == nil {
			break
		}
		if e != errCursorOperationBusy {
			return noStart(e)
		}
		c.operationPoint("operation-wait", Status{})
		if e := cursorContext(admissionCtx, io.now(), deadline); e != nil {
			return noStart(e)
		}
		left := deadline.Sub(io.now())
		if left > 5*time.Millisecond {
			left = 5 * time.Millisecond
		}
		timer := time.NewTimer(left)
		select {
		case <-admissionCtx.Done():
			timer.Stop()
			return noStart(admissionCtx.Err())
		case <-timer.C:
		}
	}
	c.operationPoint("operation-acquired", Status{})
	if e := cursorContext(admissionCtx, io.now(), deadline); e != nil {
		return noStart(e)
	}
	c.operationPoint("work-admitted", Status{})
	start := func(args []string, workdir, prompt string, env []string) error {
		err := io.start(args, workdir, prompt, env)
		started = err == nil
		return err
	}
	return c.sendOwned(ctx, prompt, mode, start)
}
