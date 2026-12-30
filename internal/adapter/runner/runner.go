package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/envvar"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/winbatch"
)

type Phase string

const (
	NeverRun Phase = "never_run"
	Running  Phase = "running"
	Finished Phase = "finished"
	Crashed  Phase = "crashed"
)

type Record struct {
	StopKey   string    `json:"stopKey,omitempty"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
	Argv0     string    `json:"argv0"`
	Liveness  string    `json:"liveness,omitempty"`
	Abandoned bool      `json:"abandoned,omitempty"`
}

const (
	livenessLock = "lock"
	turnLock     = "turn"
)

var wrapperStartTimeout = 10 * time.Second

const bootSlack = time.Minute

var machineStarted = bootTime

func errnoText(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf(" (errno %d)", int(errno))
	}
	return ""
}

func (d Dir) wrapperLive(rec Record) (bool, error) {
	if rec.Liveness != livenessLock {
		if !alive(rec.PID) {
			return false, nil
		}
		if boot, ok := machineStarted(); ok && !rec.StartedAt.IsZero() && rec.StartedAt.Before(boot.Add(-bootSlack)) {
			return false, nil
		}
		return true, nil
	}
	held, err := lock.AcquireNamedShared(string(d), turnLock)
	if err == nil {
		return false, held.Release()
	}
	if errors.Is(err, lock.ErrHeld) {
		return true, nil
	}
	return false, errors.New("runner: the turn lock could not be checked" + errnoText(err))
}

func acquireTurnLock(dir string) (*lock.Lock, error) {
	for deadline := time.Now().Add(wrapperStartTimeout); ; time.Sleep(5 * time.Millisecond) {
		held, err := lock.AcquireNamed(dir, turnLock)
		if err == nil {
			return held, nil
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return nil, errors.New("runner: the turn lock is not available" + errnoText(err))
		}
	}
}

const (
	startedName   = "turn.started"
	finishingName = "turn.finishing"
)

var finishingWait = 2 * time.Second

var errSuperseded = errors.New("runner: another start replaced this turn")

var errNoWrapper = errors.New("runner: the turn wrapper did not start")

func (d Dir) record() (Record, error) {
	var rec Record
	b, err := snapshot.ReadRecord(d.path("run.json"))
	if err != nil {
		return rec, err
	}
	return rec, json.Unmarshal(b, &rec)
}

func (d Dir) saveRecord(rec Record) error {
	b, _ := json.Marshal(rec)
	tmp := d.path("run.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := snapshot.Replace(tmp, d.path("run.json")); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (d Dir) wrapperStarted(key string) bool {
	if _, err := os.Stat(d.path("exit")); err == nil {
		return true
	}
	b, err := os.ReadFile(d.path(startedName))
	return err == nil && string(b) == key
}

func (d Dir) awaitWrapper(key string, limit time.Duration) error {
	for deadline := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		if d.wrapperStarted(key) {
			return nil
		}
		if rec, err := d.record(); err == nil && rec.StopKey != key {
			return errSuperseded
		}
		if time.Now().After(deadline) {
			return errNoWrapper
		}
	}
}

func (d Dir) abandon(key string) error {
	var held *lock.Lock
	for deadline := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
		var err error
		if held, err = lock.AcquireNamed(string(d), turnLock); err == nil {
			break
		}
		if d.wrapperStarted(key) {
			return nil
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return errors.New("runner: the turn wrapper did not start and the turn lock is not available" + errnoText(err))
		}
	}
	defer held.Release()
	if d.wrapperStarted(key) {
		return nil
	}
	rec, err := d.record()
	if err != nil || rec.StopKey != key {
		return errSuperseded
	}
	rec.Abandoned = true
	if err := d.saveRecord(rec); err != nil {
		return errors.New("runner: the turn wrapper did not start and its record could not be marked" + errnoText(err))
	}
	return notSpawned{errNoWrapper}
}

type Status struct {
	ExitCodeKnown bool
	Phase         Phase
	ExitCode      int
	Stdout        []byte
	Record        Record
	Incomplete    bool
}

type Dir string

func (d Dir) path(name string) string { return filepath.Join(string(d), name) }

func (d Dir) Status() (Status, error) { return d.statusWithOutputLimit(0) }

func (d Dir) FinishedAt() (time.Time, bool) {
	fi, err := os.Stat(d.path("exit"))
	if err != nil || !fi.Mode().IsRegular() {
		return time.Time{}, false
	}
	return fi.ModTime().UTC(), true
}

func (d Dir) completedAt() time.Time {
	at, _ := d.FinishedAt()
	return at
}

var afterStatusRecordRead, beforeStatusFinished func()

func (d Dir) statusWithOutputLimit(limit int64) (Status, error) {
	return d.sampleStatus(limit, nil)
}

func (d Dir) sampleStatus(limit int64, owned *lock.Lock) (Status, error) {
	return d.sampleStatusRetained(limit, owned, nil)
}

func (d Dir) sampleStatusRetained(limit int64, owned *lock.Lock, retained **lock.Lock) (Status, error) {
	var st Status
	b, err := snapshot.ReadRecord(d.path("run.json"))
	if errors.Is(err, os.ErrNotExist) {
		st.Phase = NeverRun
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st.Record); err != nil {
		return st, err
	}
	if afterStatusRecordRead != nil {
		afterStatusRecordRead()
	}
	if owned == nil {
		completedGuard, err := lock.AcquireNamedShared(string(d), turnLock)
		if errors.Is(err, lock.ErrHeld) {
			st.Phase = Running
			return st, nil
		}
		if err != nil {
			return st, errors.New("runner: the turn lock could not be checked" + errnoText(err))
		}
		if retained != nil {
			*retained = completedGuard
		} else {
			defer completedGuard.Release()
		}
	}
	b, err = snapshot.ReadRecord(d.path("run.json"))
	if err != nil {
		return Status{}, err
	}
	st = Status{}
	if err := json.Unmarshal(b, &st.Record); err != nil {
		return st, err
	}

	finished := func() (bool, error) {
		code, err := os.ReadFile(d.path("exit"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, errors.New("runner: the turn's exit status could not be read" + errnoText(err))
		}
		if beforeStatusFinished != nil {
			beforeStatusFinished()
		}
		st.Phase = Finished
		var parseErr error
		st.ExitCode, parseErr = strconv.Atoi(strings.TrimSpace(string(code)))
		st.ExitCodeKnown = parseErr == nil && st.ExitCode >= 0
		st.Stdout, err = d.readOutput(limit)
		return true, err
	}
	if done, err := finished(); done || err != nil {
		return st, err
	}
	crashed := func() (Status, error) {
		st.Phase = Crashed
		if _, err := os.Stat(d.aside("exit")); err == nil {
			st.Incomplete = true
		}
		var err error
		st.Stdout, err = d.readOutput(limit)
		return st, err
	}
	if st.Record.Abandoned {
		return crashed()
	}
	live := false
	if st.Record.Liveness != livenessLock {
		var err error
		live, err = d.wrapperLive(st.Record)
		if err != nil {
			return st, err
		}
	}
	if live {
		st.Phase = Running
		return st, nil
	}
	until := time.Now()
	if info, err := os.Stat(d.path(finishingName)); err == nil {
		if end := info.ModTime().Add(finishingWait); end.Before(until.Add(finishingWait)) {
			until = end
		} else {
			until = until.Add(finishingWait)
		}
	}
	for {
		if done, err := finished(); done || err != nil {
			return st, err
		}
		if !time.Now().Before(until) {
			return crashed()
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (d Dir) Session() string {
	b, _ := os.ReadFile(d.path("session"))
	return strings.TrimSpace(string(b))
}

func (d Dir) SaveSession(id string) error {
	if id == "" {
		return nil
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(d.path("session"), []byte(id+"\n"), 0o600, true)
}

func (d Dir) Start(argv []string, workdir, prompt string, env []string) error {
	_, err := d.start(argv, workdir, prompt, env, "")
	return err
}

var turnFiles = []string{"prompt", "exit.tmp", "stdout", "stderr", "stop-request.json", "stop-ack.json", startedName, finishingName, waitAdoptedFile, sessionResetFile, sessionResetFile + ".present", "exit"}

var renameFile = os.Rename

func (d Dir) aside(name string) string { return d.path(name + ".old") }

var agentHeld = map[string]bool{"prompt": true, "stdout": true, "stderr": true}

var fileInUse = openElsewhere

func (d Dir) setAside() ([]string, error) {
	var moved []string
	for _, name := range turnFiles {
		err := renameFile(d.path(name), d.aside(name))
		if err == nil {
			moved = append(moved, name)
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if agentHeld[name] && fileInUse(err) {
			continue
		}
		err = errors.New("runner: the previous turn's files could not be cleared" + errnoText(err))
		if back := d.putBack(moved); back != nil {
			err = fmt.Errorf("%v; %v", err, back)
		}
		return nil, err
	}
	return moved, nil
}

func (d Dir) putBack(moved []string) error {
	var lost []string
	for _, name := range moved {
		if name == "exit" && len(lost) > 0 {
			lost = append(lost, name)
			continue
		}
		if name == sessionResetFile {
			if err := removeResetFence(d.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				lost = append(lost, name+errnoText(err))
				continue
			}
		} else {
			os.Remove(d.path(name))
		}
		if err := renameFile(d.aside(name), d.path(name)); err != nil {
			lost = append(lost, name+errnoText(err))
		}
	}
	if len(lost) == 0 {
		return nil
	}
	return errors.New("runner: the previous turn's files could not all be put back (" + strings.Join(lost, ", ") + "), so its result is incomplete and it now reads as failed")
}

func (d Dir) discardAside() {
	for _, name := range turnFiles {
		os.Remove(d.aside(name))
	}
}

const (
	turnProtocol = "keepgoing-turn-wrapper 3"
	envTurnProbe = "KEEPGOING_RUN_TURN_PROBE"
)

const (
	ReasonWrapperDiffers = "the keepgoing binary on disk does not speak the turn-wrapper protocol of the running process: stop the daemon, then start it again"
	ReasonWrapperSilent  = "the keepgoing binary on disk could not be asked which turn wrapper it is (it did not run, or did not answer in time): check that it is in place and executable, then restart the daemon"
)

var wrapperAskTimeout = 10 * time.Second

var agreed struct {
	sync.Mutex
	info os.FileInfo
}

func wrapperAgrees(env []string) error {
	if os.Getenv(envTurnProbe) != "" {
		return errors.New("runner: this program does not answer as a turn wrapper; call MaybeRunTurn first in main")
	}
	self, err := os.Executable()
	if err != nil {
		return adapter.ErrNotStarted{Reason: ReasonWrapperSilent}
	}
	info, err := snapshot.Stat(self)
	if err != nil {
		return adapter.ErrNotStarted{Reason: ReasonWrapperSilent}
	}
	agreed.Lock()
	defer agreed.Unlock()
	if agreed.info != nil && os.SameFile(agreed.info, info) && agreed.info.Size() == info.Size() && agreed.info.ModTime().Equal(info.ModTime()) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), wrapperAskTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, self)
	cmd.Env = append(append(envvar.WithoutSupervisorSession(os.Environ()), env...), envTurnProbe+"=1")
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &out, left: 256}
	runErr := cmd.Run()
	var exited *exec.ExitError
	switch {
	case ctx.Err() != nil, runErr != nil && !errors.As(runErr, &exited):
		return adapter.ErrNotStarted{Reason: ReasonWrapperSilent}
	case runErr != nil, strings.TrimSpace(out.String()) != turnProtocol:
		return adapter.ErrNotStarted{Reason: ReasonWrapperDiffers}
	}
	agreed.info = info
	return nil
}

type limitedWriter struct {
	w    io.Writer
	left int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if n := min(len(p), l.left); n > 0 {
		l.w.Write(p[:n])
		l.left -= n
	}
	return len(p), nil
}

func unsafeStart(argv []string, workdir string, env []string) error {
	program := argv[0]
	if filepath.Base(program) == program {
		for _, kv := range env {
			if name, value, _ := strings.Cut(kv, "="); strings.EqualFold(name, "PATH") {
				if found, err := FindProgram(program, value); err == nil && found != "" {
					program = found
				}
			}
		}
	}
	cmd := exec.Command(program, argv[1:]...)
	cmd.Dir = workdir
	winbatch.Quote(cmd)
	if errors.Is(cmd.Err, winbatch.ErrUnsafe) {
		return adapter.ErrNotStarted{Reason: cmd.Err.Error()}
	}
	return nil
}

type notSpawned struct{ error }

func (e notSpawned) Unwrap() error { return e.error }

func (d Dir) start(argv []string, workdir, prompt string, env []string, acp string) (string, error) {
	return d.startTurnGuarded(argv, workdir, prompt, env, acp, false, nil, "")
}

func (d Dir) startWithKey(argv []string, workdir, prompt string, env []string, acp, key string) (string, error) {
	return d.startTurnGuarded(argv, workdir, prompt, env, acp, false, nil, key)
}

func (d Dir) StartWithPromptFile(argv []string, workdir, prompt string, env []string) error {
	_, err := d.startTurnGuarded(argv, workdir, prompt, env, "", true, nil, "")
	return err
}

func (d Dir) startTurn(argv []string, workdir, prompt string, env []string, acp string, emptyStdin bool) (string, error) {
	return d.startTurnGuarded(argv, workdir, prompt, env, acp, emptyStdin, nil, "")
}

func (d Dir) startTurnGuarded(argv []string, workdir, prompt string, env []string, acp string, emptyStdin bool, setup *lock.Lock, key string) (string, error) {
	if setup != nil {
		defer setup.Release()
	}
	kept := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, envTurnStdin) {
			kept = append(kept, kv)
		}
	}
	stdin := "prompt"
	if emptyStdin {
		stdin = "none"
	}
	env = append(kept, envTurnStdin+"="+stdin)
	if len(argv) == 0 {
		return "", notSpawned{errors.New("runner: empty command")}
	}
	if err := unsafeStart(argv, workdir, env); err != nil {
		return "", notSpawned{err}
	}
	if err := wrapperAgrees(env); err != nil {
		return "", notSpawned{err}
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return "", notSpawned{err}
	}
	if setup == nil {
		var err error
		setup, err = acquireTurnLock(string(d))
		if err != nil {
			return "", notSpawned{err}
		}
		defer setup.Release()
	}
	moved, err := d.setAside()
	if err != nil {
		return "", notSpawned{err}
	}
	fail := func(err error) (string, error) {
		if back := d.putBack(moved); back != nil {
			err = fmt.Errorf("%v; %v", err, back)
		}
		return "", notSpawned{err}
	}
	if err := snapshot.WriteFileAtomic(d.path("prompt"), []byte(prompt), 0o600, false); err != nil {
		return fail(errors.New("runner: the prompt could not be written" + errnoText(err)))
	}
	if key == "" {
		var err error
		key, err = randomStopID()
		if err != nil {
			return fail(err)
		}
	} else if !validStopID(key) {
		return fail(errors.New("runner: invalid stop key"))
	}
	pid, err := spawn(argv, workdir, string(d), append(env, envTurnKey+"="+key), acp)
	if err != nil {
		return fail(err)
	}
	rec := Record{StopKey: key, PID: pid, StartedAt: time.Now().UTC(), Argv0: filepath.Base(argv[0]), Liveness: livenessLock}
	if err := d.saveRecord(rec); err != nil {
		return fail(errors.New("runner: the turn record could not be saved" + errnoText(err)))
	}
	d.discardAside()
	_ = setup.Release()
	switch err := d.awaitWrapper(key, wrapperStartTimeout); err {
	case nil:
		return key, nil
	case errNoWrapper:
		if err := d.abandon(key); err != nil {
			return "", err
		}
		return key, nil
	default:
		return "", err
	}
}

func (d Dir) Stop() error {
	st, err := d.statusWithOutputLimit(skipOutput)
	if err != nil || st.Phase != Running {
		return err
	}
	return d.requestStop(st.Record.StopKey)
}

const notStoppableFile = "not-stoppable"

func (d Dir) noteStoppable(stoppable bool) error {
	if stoppable {
		if err := os.Remove(d.path(notStoppableFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("runner: the stop note could not be removed" + errnoText(err))
		}
		return nil
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(d.path(notStoppableFile), nil, 0o600, false)
}

func (d Dir) ownTurn() (string, bool, error) {
	if _, err := os.Lstat(d.path(notStoppableFile)); !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	st, err := d.statusWithOutputLimit(skipOutput)
	return st.Record.StopKey, err == nil && st.Phase == Running && validStopID(st.Record.StopKey), err
}

func (d Dir) OwnTurnRuns() bool {
	_, running, _ := d.ownTurn()
	return running
}

func (d Dir) StopOwnTurn() (bool, error) {
	key, running, err := d.ownTurn()
	if err != nil || !running {
		return false, err
	}
	err = d.requestStop(key)
	return err == nil, err
}

const waitAdoptedFile = "wait-adopted"

func waitKey(rec Record) string {
	return rec.StopKey + "|" + rec.StartedAt.UTC().Format(time.RFC3339Nano)
}

func (d Dir) waitAdopted(rec Record) bool {
	b, err := os.ReadFile(d.path(waitAdoptedFile))
	return err == nil && strings.TrimSpace(string(b)) == waitKey(rec)
}

func (d Dir) adoptWait(rec Record) error {
	return snapshot.WriteFileAtomic(d.path(waitAdoptedFile), []byte(waitKey(rec)+"\n"), 0o600, false)
}

var errOutputOverLimit = errors.New("runner: turn output exceeds the adapter limit")

func envList(env map[string]string) []string {
	entries := make([]string, 0, len(env))
	for k, v := range env {
		entries = append(entries, k+"="+v)
	}
	return entries
}

const skipOutput = -1

func (d Dir) readOutput(limit int64) ([]byte, error) {
	if limit == skipOutput {
		return nil, nil
	}
	if limit == 0 {
		b, _ := os.ReadFile(d.path("stdout"))
		return b, nil
	}
	info, err := os.Lstat(d.path("stdout"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("runner: turn output is not an accessible regular file")
	}
	f, err := os.Open(d.path("stdout"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("runner: turn output is unavailable")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, errors.New("runner: turn output could not be read")
	}
	if int64(len(b)) > limit {
		return nil, errOutputOverLimit
	}
	return b, nil
}
