package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/snapshot"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/winbatch"
)

type Cursor struct {
	cfg           config.Cursor
	dir           Dir
	spec          Spec
	operationTest func(string, Status)
	coordination  *cursorCoordination
	turnEndedNano int64
}

func NewCursor(cfg config.Cursor, dir string) *Cursor {
	c := &Cursor{cfg: cfg, dir: Dir(dir), spec: *cursorTurnSpec}
	c.spec.missingSession = c.freshStartAllowed
	return c
}
func (c *Cursor) Name() string { return "cursor" }

type CursorOutcome struct {
	SessionID      string
	Success        bool
	UnsafeSession  bool
	ConnectionLost bool
}

const cursorMaxOutput = 8 << 20
const cursorMaxEvent = 2 << 20

func ParseCursorEvents(stdout []byte) CursorOutcome {
	var out CursorOutcome
	if len(stdout) > cursorMaxOutput {
		return CursorOutcome{UnsafeSession: true}
	}
	initialized, terminal, malformed := false, false, false
	for _, line := range bytes.Split(bytes.TrimSpace(stdout), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(line) > cursorMaxEvent {
			return CursorOutcome{UnsafeSession: true}
		}
		fields, err := cursorObject(line)
		if err != nil {
			malformed = true
			out.UnsafeSession = true
			continue
		}
		var typ, subtype, session string
		if !cursorString(fields, "type", &typ) {
			malformed = true
			continue
		}
		if terminal {
			malformed = true
		}
		lifecycle := typ == "result"
		if typ == "system" {
			lifecycle = cursorString(fields, "subtype", &subtype) && subtype == "init"
		}
		documented := lifecycle || typ == "user" || typ == "assistant" || typ == "tool_call"
		if !documented {
			if typ == "connection" && initialized && cursorString(fields, "session_id", &session) && session == out.SessionID && cursorString(fields, "subtype", &subtype) {
				switch subtype {
				case "reconnecting":
					out.ConnectionLost = true
				case "reconnected":
					out.ConnectionLost = false
				}
			}
			continue
		}
		if !cursorString(fields, "session_id", &session) || !sessionIDPattern.MatchString(session) || (initialized && out.SessionID != session) {
			out.UnsafeSession = true
			malformed = true
			continue
		}
		if typ == "system" {
			if initialized || terminal {
				malformed = true
				out.UnsafeSession = true
				continue
			}
			out.SessionID = session
			initialized = true
		} else {
			if !initialized {
				malformed = true
				out.UnsafeSession = true
				continue
			}
			if typ == "result" {
				var isError *bool
				booleanOK := json.Unmarshal(fields["is_error"], &isError) == nil && isError != nil
				out.Success = !terminal && cursorString(fields, "subtype", &subtype) && subtype == "success" && booleanOK && !*isError
				terminal = true
			}
		}
	}
	out.Success = out.Success && !malformed && !out.UnsafeSession
	if out.UnsafeSession {
		out.SessionID = ""
		out.ConnectionLost = false
	}
	return out
}

func cursorObject(line []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(line))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid event")
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		token, err = d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid event key")
		}
		if _, exists := fields[key]; exists {
			return nil, errors.New("duplicate event key")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err = d.Token(); err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("trailing event data")
	}
	return fields, nil
}

func cursorString(fields map[string]json.RawMessage, key string, value *string) bool {
	raw, ok := fields[key]
	return ok && len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, value) == nil
}

var cursorTurnSpec = &Spec{
	Name:        "cursor",
	MaxOutput:   cursorMaxOutput,
	ReadCrashed: true,
	Read:        cursorReading,
	identity: &identityPolicy{
		inspect: func(dir Dir) (string, error) {
			saved, err := dir.InspectSession()
			if err != nil {
				return "", errors.New("cursor: saved session identity is unavailable")
			}
			return saved, nil
		},
		admit: func(saved string, r Reading) (string, error) {
			if r.Session == "" {
				return saved, nil
			}
			if saved != "" && saved != r.Session {
				return "", errors.New("cursor: returned session differs from the saved session")
			}
			return r.Session, nil
		},
	},
}

func cursorReading(st Status) Reading {
	out := ParseCursorEvents(st.Stdout)
	detail := runnerEvidence(st)
	detail.Source = "cursor_events"
	completed := st.Phase == Finished && st.ExitCodeKnown && st.ExitCode == 0 && out.Success
	if !completed && out.ConnectionLost {
		detail.Category = "connection_error"
	}
	return Reading{Session: out.SessionID, UnsafeSession: out.UnsafeSession,
		Completed: completed, Class: decide.ErrUnknown, Evidence: evidence.Clean(detail)}
}

func (c *Cursor) remember(r Reading) (string, error) {
	id, err := admitTurnIdentity(&c.spec, c.dir, r)
	if errors.Is(err, errUnsafeSession) {
		return "", errors.New("cursor: conflicting or invalid session identity; inspect the private turn records")
	}
	if err != nil {
		return "", err
	}
	if id.saved == "" && id.session != "" {
		if err := saveCursorSession(c.dir, id.session); err != nil {
			return "", errors.New("cursor: could not save session identity")
		}
	}
	return id.session, nil
}

var errCursorOperationBusy = errors.New("cursor: another operation is in progress")

func (c *Cursor) operation() (*lock.Lock, error) {
	guard, err := lock.AcquireNamed(string(c.dir), lock.CursorOperation)
	if err == lock.ErrHeld {
		return nil, errCursorOperationBusy
	}
	if err != nil {
		return nil, errors.New("cursor: operation ownership is unavailable")
	}
	return guard, nil
}

func (c *Cursor) operationPoint(stage string, st Status) {
	if c.operationTest != nil {
		c.operationTest(stage, st)
	}
}

var saveCursorSession = func(dir Dir, id string) error { return dir.SaveSession(id) }
var removeCursorVersion = os.Remove
var publishCursorVersion = func(path string, b []byte) error {
	return snapshot.WriteFileAtomic(path, b, 0o600, false)
}

var errCursorResetIncomplete = errors.New("cursor: a session reset on this target did not finish, so its saved conversation is still there; run looptender session reset again")

func (c *Cursor) resetOwned() (bool, error) {
	st, err := c.dir.statusWithOutputLimit(c.spec.MaxOutput)
	if err != nil {
		return false, err
	}
	if err := c.dir.sameGeneration(st); err != nil {
		return false, ErrTurnRunning
	}
	if st.Phase == Running {
		return false, ErrTurnRunning
	}
	return c.dir.resetSession(st)
}

func (c *Cursor) sessionReset(st Status) (bool, error) {
	if st.Phase == NeverRun || st.Phase == Running {
		return false, nil
	}
	reset, err := c.dir.sessionWasReset(st.Record)
	if err != nil || !reset {
		return false, err
	}
	if _, err := os.Lstat(c.dir.path("session")); !errors.Is(err, os.ErrNotExist) {
		return false, errCursorResetIncomplete
	}
	return true, nil
}

func (c *Cursor) Observe(ctx context.Context) (decide.Observation, error) {
	c.setTurnEndedAt(time.Time{})
	return c.observeCoordinated(ctx)
}
func (c *Cursor) observeOwned(ctx context.Context) (decide.Observation, error) {
	st, err := c.dir.statusWithOutputLimit(c.spec.MaxOutput)
	if err != nil {
		return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: runnerEvidence(st)}, err
	}
	detail := runnerEvidence(st)
	c.operationPoint("sampled", st)
	if err := c.dir.sameGeneration(st); err != nil {
		return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: detail}, err
	}
	switch st.Phase {
	case NeverRun:
		return decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone, Evidence: detail}, nil
	case Running:
		return decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone, Evidence: detail}, nil
	}
	r, _ := readStoppedTurn(&c.spec, st)
	c.operationPoint("remember", st)
	if err := c.dir.sameGeneration(st); err != nil {
		return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: detail}, err
	}
	reset, err := c.sessionReset(st)
	if err != nil {
		return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: detail}, err
	}
	if !reset {
		if _, err := c.remember(r); err != nil {
			return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: detail}, err
		}
	}
	if st.Phase == Finished && st.ExitCodeKnown && !st.Incomplete && !st.Record.Abandoned && !st.Record.StartedAt.IsZero() {
		if at, ok := c.dir.FinishedAt(); ok && !at.IsZero() {
			c.setTurnEndedAt(at)
		}
	}
	if r.Completed {
		return decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone, Evidence: r.Evidence}, nil
	}
	return decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: r.Evidence}, nil
}

func (c *Cursor) args(session string) []string {
	argv := []string{c.cfg.CLI, "-p", "--output-format", "stream-json"}
	if c.cfg.Model != "" {
		argv = append(argv, "--model", c.cfg.Model)
	}
	if session != "" {
		argv = append(argv, "--resume="+session)
	}
	return argv
}

func (c *Cursor) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	return c.sendCoordinated(ctx, prompt, mode)
}
func (c *Cursor) sendOwned(ctx context.Context, prompt string, mode adapter.Mode, start func([]string, string, string, []string) error) error {
	st, err := c.dir.statusWithOutputLimit(c.spec.MaxOutput)
	if err != nil {
		return err
	}
	c.operationPoint("sampled", st)
	if err := c.dir.sameGeneration(st); err != nil {
		return notSpawned{err}
	}
	if st.Phase == Running {
		return adapter.ErrUnsupported{Op: fmt.Sprintf("sending to a running headless turn (%s mode)", mode)}
	}
	r, _ := readStoppedTurn(&c.spec, st)
	c.operationPoint("remember", st)
	if err := c.dir.sameGeneration(st); err != nil {
		return notSpawned{err}
	}
	reset, err := c.sessionReset(st)
	if errors.Is(err, errCursorResetIncomplete) {
		return adapter.ErrNotStarted{Reason: err.Error()}
	}
	if err != nil {
		return err
	}
	session := ""
	if !reset {
		if session, err = c.remember(r); err != nil {
			return err
		}
		if err := admitSendIdentity(&c.spec, st, sendIdentity{session: session}); err != nil {
			return err
		}
	}
	version := c.version(ctx)
	c.operationPoint("version", st)
	if err := c.dir.sameGeneration(st); err != nil {
		return notSpawned{err}
	}
	if err := removeCursorVersion(c.dir.path(cursorTurnVersionName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return adapter.ErrNotStarted{Reason: "cursor: previous launch version could not be cleared"}
	}
	c.dir.recordSessionHome("GROK_HOME", c.cfg.Env)
	if err := start(c.args(session), c.cfg.Workdir, prompt, envList(c.cfg.Env)); err != nil {
		var absent notSpawned
		var none adapter.ErrNotStarted
		if !errors.As(err, &absent) && errors.As(err, &none) {
			return errCursorStartUnknown
		}
		return err
	}
	c.operationPoint("started", st)
	if version != "" {
		_ = publishCursorVersion(c.dir.path(cursorTurnVersionName), []byte(version+"\n"))
	}
	return nil
}

const cursorTurnVersionName = "cursor-version"

func (c *Cursor) turnVersion() string {
	info, err := os.Lstat(c.dir.path(cursorTurnVersionName))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return ""
	}
	b, err := snapshot.ReadFile(c.dir.path(cursorTurnVersionName))
	if err != nil {
		return ""
	}
	v := strings.TrimSuffix(string(b), "\n")
	if !config.ValidCursorTurnVersion(v) {
		return ""
	}
	return v
}

var CursorInspectedVersions = map[string]bool{"2026.09.18-9a7762b": true}

var cursorStartOrderObserved = map[string]bool{"grok 1.0.116 (d45bc0d81417)": true}

func CursorFreshStartVersion(version string, listed []string) bool {
	if version == "" {
		return false
	}
	if CursorInspectedVersions[version] || cursorStartOrderObserved[version] {
		return true
	}
	for _, v := range listed {
		if v == version {
			return true
		}
	}
	return false
}

var errCursorNoSession = errors.New("cursor: previous turn has no verified session identity; refusing to start a new conversation")

func (c *Cursor) freshStartAllowed(st Status) error {
	if st.Record.Abandoned {
		return nil
	}
	if st.Phase != Finished || !st.ExitCodeKnown || st.ExitCode != 1 || len(st.Stdout) != 0 {
		return errCursorNoSession
	}
	if info, err := os.Lstat(c.dir.path("stdout")); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return errCursorNoSession
	}
	if CursorFreshStartVersion(c.turnVersion(), c.cfg.FreshStartVersions) {
		return nil
	}
	return errors.New("cursor: the previous turn exited with an error before writing any output, but the CLI version that ran it was not recorded or is not a version whose start order has been verified, so a new conversation is refused; see docs/cursor.md before listing the version in cursor.fresh_start_versions")
}

func (c *Cursor) version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.cfg.CLI, "--version")
	cmd.Dir = c.cfg.Workdir
	cmd.Env = append(envvar.WithoutSupervisorSession(os.Environ()), envList(c.cfg.Env)...)
	cmd.WaitDelay = time.Second
	out := &boundedBuffer{limit: 128}
	cmd.Stdout = out
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil || out.over {
		return ""
	}
	return config.CursorTurnVersion(strings.TrimSpace(out.buf.String()))
}

func (c *Cursor) setTurnEndedAt(at time.Time) {
	if at.IsZero() {
		atomic.StoreInt64(&c.turnEndedNano, 0)
		return
	}
	if ns := at.UTC().UnixNano(); ns > 0 {
		atomic.StoreInt64(&c.turnEndedNano, ns)
		return
	}
	atomic.StoreInt64(&c.turnEndedNano, 0)
}

func (c *Cursor) LastTurnEndedAt() (time.Time, bool) {
	ns := atomic.LoadInt64(&c.turnEndedNano)
	if ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns).UTC(), true
}

func (c *Cursor) Stop(ctx context.Context) error {
	st, err := c.dir.statusWithOutputLimit(cursorMaxOutput)
	if err != nil || st.Phase != Running {
		return err
	}
	return c.dir.requestStop(st.Record.StopKey)
}
