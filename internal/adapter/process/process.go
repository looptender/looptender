package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	pollTimeout   = 5 * time.Second
	pollWaitDelay = time.Second
	maxEndedAgo   = 366 * 24 * 60 * 60
)

type Adapter struct {
	cfg         config.Process
	now         func() time.Time
	turnEndedAt time.Time
}

func New(cfg config.Process) *Adapter { return &Adapter{cfg: cfg, now: time.Now} }

func (a *Adapter) Name() string { return "process" }

type Status struct {
	State         string `json:"state"`
	ErrorClass    string `json:"errorClass,omitempty"`
	Queued        int    `json:"queued,omitempty"`
	Background    int    `json:"background,omitempty"`
	Gone          bool   `json:"gone,omitempty"`
	AwaitingInput bool   `json:"awaitingInput,omitempty"`
	EndedAgo      *int64 `json:"endedSecondsAgo,omitempty"`
}

func (a *Adapter) LastTurnEndedAt() (time.Time, bool) { return a.turnEndedAt, !a.turnEndedAt.IsZero() }

func (a *Adapter) TurnPollEvery() time.Duration { return a.cfg.TurnEndPollEvery() }

func (a *Adapter) PollTurn(ctx context.Context) (decide.Observation, error) {
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	return a.observe(ctx, pollWaitDelay)
}

func (a *Adapter) Observe(ctx context.Context) (decide.Observation, error) {
	return a.observe(ctx, 0)
}

func (a *Adapter) observe(ctx context.Context, waitDelay time.Duration) (decide.Observation, error) {
	a.turnEndedAt = time.Time{}
	out, code, err := a.run(ctx, a.cfg.StatusCommand, "", nil, waitDelay)
	if err != nil && code < 0 {
		return decide.Observation{State: decide.Unknown}, fmt.Errorf("status command: %w", err)
	}
	if code != 0 {
		class := decide.ErrUnknown
		if name, ok := a.cfg.ExitCodes[code]; ok {
			class = decide.ErrorClass(name)
		} else if !reportsError(out) {
			return decide.Observation{State: decide.Unknown}, fmt.Errorf("status command failed without reporting an agent error: %w", err)
		}
		return decide.Observation{State: decide.Error, ErrorClass: class, Evidence: evidence.Clean(evidence.Detail{Source: "process_exit", ExitCode: evidence.Number(code)})}, nil
	}
	var st Status
	if err := json.Unmarshal(bytes.TrimSpace(out), &st); err != nil {
		return decide.Observation{State: decide.Unknown}, errors.New("status command: stdout is not a JSON status object")
	}
	obs := decide.Observation{
		Evidence:      evidence.Clean(evidence.Detail{Source: "process_json", Code: st.ErrorClass, ExitCode: evidence.Number(code)}),
		State:         adapter.ParseState(st.State),
		ErrorClass:    decide.ErrNone,
		Queued:        st.Queued,
		Background:    st.Background,
		Gone:          st.Gone,
		AwaitingInput: st.AwaitingInput,
	}
	if ago := st.EndedAgo; ago != nil && *ago >= 0 && *ago <= maxEndedAgo && (obs.State == decide.Idle || obs.State == decide.Error) {
		a.turnEndedAt = a.now().Add(-time.Duration(*ago) * time.Second)
	}
	if obs.State == decide.Error {
		obs.ErrorClass = decide.ErrUnknown
		if st.ErrorClass != "" {
			if config.ValidErrorClass(st.ErrorClass) {
				obs.ErrorClass = decide.ErrorClass(st.ErrorClass)
			} else {
				obs.ErrorClass, obs.Unfamiliar = adapter.ClassifyCode(st.ErrorClass), adapter.Unfamiliar(nil, "", st.ErrorClass)
			}
		}
	}
	return obs, nil
}

func reportsError(out []byte) bool {
	var st Status
	return json.Unmarshal(bytes.TrimSpace(out), &st) == nil && adapter.ParseState(st.State) == decide.Error && !st.Gone && !st.AwaitingInput
}

func (a *Adapter) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	_, code, err := a.run(ctx, a.cfg.ResumeCommand, prompt, envvar.Mode.Both(nil, string(mode)), 0)
	if errors.Is(err, winbatch.ErrUnsafe) {
		return adapter.ErrNotStarted{Reason: err.Error()}
	}
	if err != nil {
		return fmt.Errorf("resume command (exit %d): %w", code, err)
	}
	return nil
}

func (a *Adapter) Stop(ctx context.Context) error {
	if len(a.cfg.StopCommand) == 0 {
		return adapter.ErrUnsupported{Op: "stop"}
	}
	_, code, err := a.run(ctx, a.cfg.StopCommand, "", nil, 0)
	if err != nil {
		return fmt.Errorf("stop command (exit %d): %w", code, err)
	}
	return nil
}

func (a *Adapter) run(ctx context.Context, argv []string, stdin string, extra map[string]string, waitDelay time.Duration) ([]byte, int, error) {
	timeout := a.cfg.Timeout.Duration
	if timeout <= 0 {
		timeout = config.DefaultProcessTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.WaitDelay = waitDelay
	winbatch.Quote(cmd)
	cmd.Env = envvar.WithoutSupervisorSession(os.Environ())
	for k, v := range a.cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	for k, v := range extra {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout boundedOutput
	cmd.Stdout = &stdout
	cmd.Stderr = nil
	err := cmd.Run()
	if stdout.over {
		return nil, -1, errors.New("command stdout exceeds 1 MiB limit; outcome unknown")
	}
	if err == nil {
		return stdout.Bytes(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ctx.Err() == context.DeadlineExceeded {
			return stdout.Bytes(), -1, fmt.Errorf("timed out after %s", timeout)
		}
		return stdout.Bytes(), exitErr.ExitCode(), err
	}
	return stdout.Bytes(), -1, err
}

const maxOutput = 1 << 20

type boundedOutput struct {
	buf  bytes.Buffer
	over bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	room := maxOutput - b.buf.Len()
	if n > room {
		b.over = true
		p = p[:room]
	}
	_, _ = b.buf.Write(p)
	return n, nil
}

func (b *boundedOutput) Bytes() []byte { return b.buf.Bytes() }
