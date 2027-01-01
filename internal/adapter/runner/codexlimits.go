package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
	"os"
	"os/exec"
	"time"
)

type CodexLimits = Limits

type CodexWindow = LimitWindow

var ReadCodexLimits = readCodexLimits

type rpcMessage struct {
	ID     *int            `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type rateLimitWindow struct {
	UsedPercent *int   `json:"usedPercent"`
	ResetsAt    *int64 `json:"resetsAt"`
}

type rateLimitsResponse struct {
	OrdinaryUsageAllowed *bool `json:"ordinaryUsageAllowed"`
	RateLimits           *struct {
		RateLimitReachedType *string          `json:"rateLimitReachedType"`
		Primary              *rateLimitWindow `json:"primary"`
		Secondary            *rateLimitWindow `json:"secondary"`
	} `json:"rateLimits"`
}

func readCodexLimits(ctx context.Context, cli string, env []string) (CodexLimits, error) {
	var r rateLimitsResponse
	if err := askCodexServer(ctx, cli, env, "account/rateLimits/read", map[string]any{"excludeResetCreditDetails": true}, &r); err != nil {
		if errors.Is(err, errCodexReply) {
			err = errors.New("codex app-server: unexpected rate-limit JSON")
		}
		return CodexLimits{}, err
	}
	return limitsFrom(r), nil
}

type CodexModel struct {
	Model   string
	Name    string
	Efforts []string
}

var ReadCodexModels = readCodexModels

func readCodexModels(ctx context.Context, cli string, env []string) ([]CodexModel, error) {
	var r struct {
		Data []struct {
			Model       string `json:"model"`
			DisplayName string `json:"displayName"`
			Hidden      bool   `json:"hidden"`
			Efforts     []struct {
				Level string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if err := askCodexServer(ctx, cli, env, "model/list", map[string]any{"limit": 100}, &r); err != nil {
		if errors.Is(err, errCodexReply) {
			err = errors.New("codex app-server: unexpected model JSON")
		}
		return nil, err
	}
	var out []CodexModel
	for _, m := range r.Data {
		if m.Hidden || m.Model == "" {
			continue
		}
		next := CodexModel{Model: m.Model, Name: m.DisplayName}
		for _, e := range m.Efforts {
			next.Efforts = append(next.Efforts, e.Level)
		}
		out = append(out, next)
	}
	return out, nil
}

var errCodexReply = errors.New("codex app-server: unexpected JSON")

func askCodexServer(ctx context.Context, cli string, env []string, method string, params map[string]any, reply any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "app-server")
	cmd.Env = append(envvar.WithoutSupervisorSession(os.Environ()), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	send := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = stdin.Write(append(b, '\n'))
		return err
	}
	await := func(id int) (rpcMessage, error) {
		for lines.Scan() {
			var m rpcMessage
			if json.Unmarshal(lines.Bytes(), &m) == nil && m.ID != nil && *m.ID == id {
				if len(m.Error) > 0 && string(m.Error) != "null" {
					return m, errors.New("codex app-server returned an error")
				}
				return m, nil
			}
		}
		if ctx.Err() != nil {
			return rpcMessage{}, ctx.Err()
		}
		return rpcMessage{}, errors.New("codex app-server closed before replying")
	}
	if err := send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "keepgoing", "version": "1"}}}); err != nil {
		return err
	}
	if _, err := await(1); err != nil {
		return err
	}
	if err := send(map[string]any{"method": "initialized"}); err != nil {
		return err
	}
	if err := send(map[string]any{"id": 2, "method": method, "params": params}); err != nil {
		return err
	}
	m, err := await(2)
	if err != nil {
		return err
	}
	if json.Unmarshal(m.Result, reply) != nil {
		return errCodexReply
	}
	return nil
}

func limitsFrom(r rateLimitsResponse) CodexLimits {
	var l CodexLimits
	if r.OrdinaryUsageAllowed != nil && !*r.OrdinaryUsageAllowed {
		l.Blocked = true
	}
	if r.RateLimits == nil {
		return l
	}
	if t := r.RateLimits.RateLimitReachedType; t != nil && *t != "" {
		l.Blocked, l.ReachedType = true, *t
	}
	for _, named := range []struct {
		name string
		w    *rateLimitWindow
	}{{"primary", r.RateLimits.Primary}, {"secondary", r.RateLimits.Secondary}} {
		if named.w == nil || named.w.UsedPercent == nil {
			continue
		}
		cw := CodexWindow{Name: named.name, UsedPercent: *named.w.UsedPercent}
		if named.w.ResetsAt != nil && *named.w.ResetsAt > 0 {
			cw.ResetsAt = time.Unix(*named.w.ResetsAt, 0).UTC()
		}
		l.Windows = append(l.Windows, cw)
	}
	if !l.Blocked {
		return l
	}
	var full, any time.Time
	for _, w := range []*rateLimitWindow{r.RateLimits.Primary, r.RateLimits.Secondary} {
		if w == nil || w.ResetsAt == nil || *w.ResetsAt <= 0 {
			continue
		}
		t := time.Unix(*w.ResetsAt, 0).UTC()
		if t.After(any) {
			any = t
		}
		if w.UsedPercent != nil && *w.UsedPercent >= 100 && t.After(full) {
			full = t
		}
	}
	l.ResetsAt = full
	if l.ResetsAt.IsZero() {
		l.ResetsAt = any
	}
	return l
}
