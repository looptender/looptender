package sessionpipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/winbatch"
)

const AckWindow = 3 * time.Second

const AskRecordFile = "sessionpipe-ask.json"

const askStale = 24 * time.Hour

const maxStderr = 4 << 10

const maxAskRecord = 64 << 10

const maxAnswerHead = 1 << 10

const (
	outcomeCopy         = "copy"
	outcomeCopyReleased = "copy_released"
)

var askDirLocks sync.Map

func askLock(dir string) *sync.Mutex {
	k := filepath.Clean(dir)
	if mu, ok := askDirLocks.Load(k); ok {
		return mu.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := askDirLocks.LoadOrStore(k, mu)
	return actual.(*sync.Mutex)
}

type askRecord struct {
	PID       int       `json:"pid,omitempty"`
	ProcStart string    `json:"procStart,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	Outcome   string    `json:"outcome"`
	Code      string    `json:"code,omitempty"`
	LimitAt   time.Time `json:"limitAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
}

var refusalCodes = map[string]bool{"ask_off": true, "folder": true, "harness": true, "permission": true, "start_limit": true,
	"copy_limit": true, "bad_fields": true, "loop": true, "busy": true, "unsupported": true, "depth": true}

var ownCodes = map[string]bool{"usage": true, CodeNoDaemon: true, CodeNotListening: true, CodeListeningUnknown: true, CodeSessionpipeTooOld: true}

var refusedRE = regexp.MustCompile(`sessionpipe ask: refused \(([a-z_]{1,32})\)`)

var askEnvNames = []string{"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
	"SESSIONPIPE_CONFIG", "SESSIONPIPE_STATE", "SESSIONPIPE_SOCKET", "SESSIONPIPE_DATA",
	"SYSTEMROOT", "SystemRoot", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"}

func askEnv(env []string) []string {
	keep := map[string]bool{}
	for _, n := range askEnvNames {
		keep[n] = true
	}
	var out []string
	for _, kv := range env {
		if name, _, ok := strings.Cut(kv, "="); ok && keep[name] {
			out = append(out, kv)
		}
	}
	return out
}

func PendingWake(dir string, now time.Time) (since time.Time, pending bool) {
	mu := askLock(dir)
	mu.Lock()
	defer mu.Unlock()
	a := &Adapter{dir: dir}
	r, ok := a.loadAsk()
	if !ok || r.Outcome != "delivering" || r.StartedAt.After(now) || now.Sub(r.StartedAt) >= askStale || !alive(r.PID) {
		return time.Time{}, false
	}
	if r.ProcStart != "" {
		if now := readProcStart(r.PID); now != "" && now != r.ProcStart {
			return time.Time{}, false
		}
	}
	return r.StartedAt, true
}

var readProcStart = procStart

const ReasonLimitUnconfirmed = "the saved limit record names a limit this check could not confirm, so this wake is not sent; the next check tries again"

func (a *Adapter) askPath() string { return filepath.Join(a.dir, AskRecordFile) }

func (a *Adapter) loadAsk() (askRecord, bool) {
	r, err := a.readAsk()
	return r, err == nil && r.Outcome != ""
}

func (a *Adapter) readAsk() (askRecord, error) {
	p := a.askPath()
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return askRecord{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxAskRecord {
		return askRecord{}, errors.New("cannot read the previous wake record")
	}
	b, err := snapshot.ReadFile(p)
	var r askRecord
	if err != nil || json.Unmarshal(b, &r) != nil || r.StartedAt.IsZero() {
		return askRecord{}, errors.New("cannot read the previous wake record")
	}
	switch r.Outcome {
	case "starting":
		if r.LimitAt.IsZero() {
			return askRecord{}, errors.New("the reset wake record is missing its limit time")
		}
		return r, nil
	case "delivering", "answered", "refused", "failed", "unknown", outcomeCopy, outcomeCopyReleased, WakeNotSent:
		return r, nil
	}
	return askRecord{}, errors.New("unrecognized wake outcome")
}

func (a *Adapter) saveAsk(r askRecord) error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(a.askPath(), b, 0o600, false)
}

const MaxPromptBytes = 20000

func (a *Adapter) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	if !a.wake {
		return adapter.ErrUnsupported{Op: "sending to an observed sessionpipe session"}
	}
	if mode == adapter.ModeQueue {
		return adapter.ErrUnsupported{Op: "queueing a message behind a sessionpipe turn"}
	}
	if strings.TrimSpace(prompt) == "" {
		return adapter.ErrNotStarted{Reason: "the wake text is empty"}
	}
	if len(prompt) > MaxPromptBytes {
		return adapter.ErrNotStarted{Reason: "the composed wake text exceeds looptender's 20,000-byte limit"}
	}
	if _, pending := PendingWake(a.dir, a.now()); pending {
		return adapter.ErrNotStarted{Reason: "the previous wake is still being delivered or answered"}
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return adapter.ErrNotStarted{Reason: "the target's state directory cannot be written"}
	}
	if text, heldBack := a.WakeHeldBack(ctx); heldBack {
		return adapter.ErrNotStarted{Reason: strings.TrimPrefix(text, nothingSent)}
	}
	cmd := exec.Command(a.cli, "ask", a.harness+":"+a.id, "--quiet", "--json", "--text", "-")
	cmd.Stdin = strings.NewReader(prompt)
	started := a.now()
	limitAt, undo, err := a.claimLimit(started)
	if err != nil {
		return adapter.ErrNotStarted{Reason: err.Error()}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		undo()
		return adapter.ErrNotStarted{Reason: "sessionpipe could not be run"}
	}
	env := askEnv(os.Environ())
	if a.extraEnv != nil {
		env = append(env, a.extraEnv...)
	}
	cmd.Env = env
	stderr, err := cmd.StderrPipe()
	if err != nil {
		undo()
		_ = stdout.Close()
		return adapter.ErrNotStarted{Reason: "sessionpipe could not be run"}
	}
	detach(cmd)
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		undo()
		return adapter.ErrNotStarted{Reason: "sessionpipe could not be run: " + pathless(err).Error()}
	}
	rec := askRecord{PID: cmd.Process.Pid, ProcStart: readProcStart(cmd.Process.Pid), StartedAt: started, Outcome: "delivering", LimitAt: limitAt}
	mu := askLock(a.dir)
	mu.Lock()
	saveErr := a.saveAsk(rec)
	mu.Unlock()
	if saveErr != nil {
		_ = cmd.Process.Kill()
		go func() { _, _ = io.Copy(io.Discard, stdout) }()
		_, _ = io.Copy(io.Discard, stderr)
		_ = cmd.Wait()
		return adapter.ErrNotStarted{Reason: "the wake's record cannot be saved"}
	}
	type result struct {
		err      error
		stderr   []byte
		answerer answerer
	}
	answered := make(chan answerer, 1)
	go func() {
		head, _ := io.ReadAll(io.LimitReader(stdout, maxAnswerHead))
		_, _ = io.Copy(io.Discard, stdout)
		answered <- answeredBy(a.harness, a.id, head)
	}()
	done := make(chan result, 1)
	go func() {
		head, _ := io.ReadAll(io.LimitReader(stderr, maxStderr))
		_, _ = io.Copy(io.Discard, stderr)
		by := <-answered
		done <- result{cmd.Wait(), head, by}
	}()
	window := a.ackWindow
	if window <= 0 {
		window = AckWindow
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case r := <-done:
		return a.ended(rec, r.err, r.stderr, r.answerer)
	case <-timer.C:
		go func() {
			r := <-done
			_ = a.ended(rec, r.err, r.stderr, r.answerer)
		}()
		return nil
	case <-ctx.Done():
		go func() {
			r := <-done
			_ = a.ended(rec, r.err, r.stderr, r.answerer)
		}()
		return nil
	}
}

func (a *Adapter) claimLimit(started time.Time) (limitAt time.Time, undo func(), err error) {
	undo = func() {}
	if a.limitsFile == "" {
		return time.Time{}, undo, nil
	}
	mu := askLock(a.dir)
	mu.Lock()
	defer mu.Unlock()
	s := a.loadLimits()
	limitAt = s.endedAtLimit()
	if a.observedLimit.IsZero() && !limitAt.IsZero() {
		return time.Time{}, undo, errors.New(ReasonLimitUnconfirmed)
	}
	if !limitAt.Equal(a.observedLimit) || !limitAt.IsZero() && !s.resetPassed(started) {
		return time.Time{}, undo, errors.New("the saved limit no longer confirms the observed reset")
	}
	if limitAt.IsZero() {
		return time.Time{}, undo, nil
	}
	previous, err := a.readAsk()
	if err != nil {
		return time.Time{}, undo, err
	}
	if previous.usedLimit().Equal(limitAt) {
		return time.Time{}, undo, errors.New("the wake for this limit is already used")
	}
	if err := a.saveAsk(askRecord{StartedAt: started, Outcome: "starting", LimitAt: limitAt}); err != nil {
		return time.Time{}, undo, errors.New("the wake's record cannot be saved")
	}
	return limitAt, func() {
		mu.Lock()
		defer mu.Unlock()
		cur, ok := a.loadAsk()
		if !ok || cur.Outcome != "starting" || !cur.StartedAt.Equal(started) || !cur.LimitAt.Equal(limitAt) {
			return
		}
		if previous.Outcome == "" {
			_ = os.Remove(a.askPath())
			return
		}
		_ = a.saveAsk(previous)
	}, nil
}

func (a *Adapter) ended(rec askRecord, waitErr error, stderr []byte, by answerer) error {
	code := 0
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
	case errors.As(waitErr, &exit):
		code = exit.ExitCode()
	default:
		code = -1
	}
	var result error
	switch code {
	case 0:
		rec.Outcome = "answered"
		if by == answeredByAnother {
			rec.Outcome, rec.EndedAt = outcomeCopy, a.now().UTC()
		}
	case 1:
		if c := refusal(stderr); c != "" {
			rec.Outcome, rec.Code = "refused", c
			result = adapter.ErrNotStarted{Reason: "sessionpipe refused the wake (" + c + ")"}
		} else {
			rec.Outcome = "failed"
			result = errors.New("sessionpipe ask failed; whether the wake reached the session is unknown")
		}
	case 2:
		rec.Outcome = "refused"
		rec.Code = "usage"
		result = adapter.ErrNotStarted{Reason: "sessionpipe did not accept the ask command"}
	default:
		rec.Outcome = "unknown"
		result = fmt.Errorf("sessionpipe ask ended with code %d; whether the wake reached the session is unknown", code)
	}
	mu := askLock(a.dir)
	mu.Lock()
	defer mu.Unlock()
	cur, ok := a.loadAsk()
	if ok && cur.PID == rec.PID && cur.StartedAt.Equal(rec.StartedAt) && cur.Outcome == "delivering" {
		rec.PID, rec.ProcStart = 0, ""
		_ = a.saveAsk(rec)
	}
	return result
}

func refusal(b []byte) string {
	if bytes.Contains(b, []byte("no control daemon is answering")) {
		return "no_daemon"
	}
	m := refusedRE.FindSubmatch(b)
	if m == nil {
		return ""
	}
	if c := string(m[1]); refusalCodes[c] {
		return c
	}
	return "other"
}

func KnownWakeCode(code string) string {
	if code == "" || ownCodes[code] || refusalCodes[code] {
		return code
	}
	return "other"
}

func WakeHold(dir string, target config.Sessionpipe, now time.Time, interval time.Duration) (held bool, outcome, code string, until time.Time) {
	mu := askLock(dir)
	mu.Lock()
	a := &Adapter{dir: dir}
	r, ok := a.loadAsk()
	mu.Unlock()
	if !ok {
		return false, "", "", time.Time{}
	}
	since := r.StartedAt
	switch r.Outcome {
	case outcomeCopy:
		if r.EndedAt.After(since) {
			since = r.EndedAt
		}
		if r.StartedAt.After(now) {
			return false, "", "", time.Time{}
		}
	case "refused", "failed", "unknown":
		until = r.StartedAt.Add(interval)
		if r.StartedAt.After(now) || !now.Before(until) {
			return false, "", "", time.Time{}
		}
	default:
		return false, "", "", time.Time{}
	}
	if turnedSince(dir, target, now, since) {
		return false, "", "", time.Time{}
	}
	return true, r.Outcome, r.Code, until
}

func turnedSince(dir string, target config.Sessionpipe, now, since time.Time) bool {
	if _, _, valid := config.SplitSessionpipeRef(target.Session); !valid {
		return false
	}
	reader := New(target, dir)
	reader.CheckAt(now)
	s := reader.load()
	o := reader.observation(s, s.Offset == s.Size && !s.Skipping)
	return o.State == decide.Idle && !o.Gone && s.LastTurnAt.After(since) && !s.LastTurnAt.After(now)
}

const WakeAnsweredByCopy = outcomeCopy

func ReleaseCopyHold(dir string) error {
	mu := askLock(dir)
	mu.Lock()
	defer mu.Unlock()
	a := &Adapter{dir: dir}
	r, ok := a.loadAsk()
	if !ok || r.Outcome != outcomeCopy {
		return nil
	}
	r.Outcome = outcomeCopyReleased
	return a.saveAsk(r)
}
