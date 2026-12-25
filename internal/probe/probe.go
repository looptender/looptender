package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

type Tier string

const (
	Scheduled Tier = "scheduled"
	Exact     Tier = "exact"
	Manual    Tier = "manual"
)

const Prompt = "Reply with exactly: OK"

type Result struct {
	TimedOut            bool               `json:"timedOut,omitempty"`
	At                  time.Time          `json:"at"`
	Tier                Tier               `json:"tier"`
	Kind                string             `json:"kind"`
	Model               string             `json:"model,omitempty"`
	OK                  bool               `json:"ok"`
	LatencyMs           int64              `json:"latencyMs"`
	ExitCode            int                `json:"exitCode"`
	ErrorClass          string             `json:"errorClass,omitempty"`
	Detail              string             `json:"detail,omitempty"`
	CredentialExpiresAt *time.Time         `json:"credentialExpiresAt,omitempty"`
	ResetsAt            *time.Time         `json:"resetsAt,omitempty"`
	Tokens              *adapter.TurnUsage `json:"-"`
	CostUSD             *float64           `json:"-"`
	Usage               *Usage             `json:"-"`
	UsageIdentity       string             `json:"-"`
	Raw                 []byte             `json:"-"`
}

const rawCap = 64 << 10

func capture(kind string, stdout []byte) []byte {
	if spec, ok := runner.SpecFor(kind); ok && spec.Probe.Trim != nil {
		stdout = spec.Probe.Trim(stdout)
	}
	if len(stdout) > rawCap {
		stdout = stdout[len(stdout)-rawCap:]
	}
	return stdout
}

func Run(ctx context.Context, c config.Candidate, tier Tier, timeout time.Duration) Result {
	model := c.ProbeModel(tier == Exact)
	res := Result{At: time.Now().UTC(), Tier: tier, Kind: c.Probe.Kind, Model: model, UsageIdentity: UsageIdentity(c)}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if c.Probe.Kind == KindAntigravity {
		return runAntigravity(ctx, c, res)
	}
	if c.Probe.Kind == KindGrok {
		return runGrok(ctx, c, res)
	}
	if c.Probe.Kind == KindACP {
		return runACP(ctx, c, res)
	}
	var argv []string
	env := append(append(envvar.ProbeTier.Pairs(string(tier)), envvar.ProbeModel.Pairs(model)...), envvar.Candidate.Pairs(c.ID)...)
	for k, v := range c.ProbeEnv() {
		env = append(env, k+"="+v)
	}
	spec, known := probeSpec(c)
	cli, stdin := probeCLI(c, spec), ""
	switch {
	case known:
		req := runner.ProbeRequest{CLI: cli, Model: model, Prompt: Prompt}
		if spec.Prompt == runner.PromptFile {
			dir, err := os.MkdirTemp("", "keepgoing-probe-prompt-*")
			if err != nil {
				res.ErrorClass, res.Detail = string(decide.ErrUnknown), "not runnable"
				return res
			}
			defer os.RemoveAll(dir)
			req.PromptFile = filepath.Join(dir, "prompt")
			if err := os.WriteFile(req.PromptFile, []byte(Prompt), 0o600); err != nil {
				res.ErrorClass, res.Detail = string(decide.ErrUnknown), "not runnable"
				return res
			}
		}
		argv, stdin = spec.Probe.Command(req)
	case c.Probe.Kind == "command":
		argv = c.Probe.Command
	default:
		res.ErrorClass, res.Detail = string(decide.ErrUnknown), "unknown probe kind"
		return res
	}
	workdir := c.ProbeWorkdir()
	if workdir == "" {
		dir, err := os.MkdirTemp("", "keepgoing-probe-*")
		if err == nil {
			defer os.RemoveAll(dir)
			workdir = dir
		}
	}
	start := time.Now()
	var limit int64
	if known {
		limit = spec.MaxOutput
	}
	var unset []string
	if (known && spec.Name == "claude") || c.Provider == "claude-code" {
		unset = runner.ClaudeInheritedBilling()
	}
	stdout, code, err := run(ctx, argv, workdir, env, unset, stdin, limit)
	res.Raw = capture(c.Probe.Kind, stdout)
	res.LatencyMs = time.Since(start).Milliseconds()
	res.ExitCode = code
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.ErrorClass, res.Detail, res.TimedOut = string(decide.ErrUnknown), "timeout", true
		return res
	case errors.Is(err, winbatch.ErrUnsafe):
		res.ErrorClass, res.Detail = string(decide.ErrUnknown), "not runnable: "+err.Error()
		return res
	case errors.Is(err, exec.ErrNotFound) || code == -1:
		res.ErrorClass, res.Detail = string(decide.ErrUnknown), "not runnable"
		return res
	}
	if !known {
		judgeCommand(&res, stdout, code, c.Probe.ExitCodes)
		return res
	}
	v := spec.Probe.Judge(stdout, code)
	res.OK, res.Detail, res.CredentialExpiresAt = v.OK, v.Detail, v.CredentialExpiresAt
	if !v.OK {
		res.ErrorClass = string(v.Class)
		if v.Class == decide.ErrRateLimit && v.ResetsAt != nil && !v.ResetsAt.IsZero() {
			t := v.ResetsAt.UTC()
			res.ResetsAt = &t
		}
	}
	res.Tokens, res.CostUSD = extractProbeUsage(spec, c.Probe.Kind, res.Raw)
	if spec.Probe.Usage != nil {
		res.Usage = newUsage(res.At, spec.Probe.UsageSource, res.UsageIdentity, usageWindows(spec.Probe.Usage(stdout)))
	}
	if l := spec.Limits; l != nil && ((!res.OK && res.ErrorClass == string(decide.ErrUnknown)) || (res.OK && l.UsageSource != "")) {
		limits, err := l.Read(ctx, cli, env)
		if err == nil && l.UsageSource != "" {
			res.Usage = newUsage(res.At, l.UsageSource, res.UsageIdentity, CodexUsage(limits))
		}
		if err == nil && !res.OK && limits.Blocked {
			res.ErrorClass = string(decide.ErrRateLimit)
			res.Detail = l.ProbeDetail + limits.ReachedType
			if !limits.ResetsAt.IsZero() {
				t := limits.ResetsAt
				res.ResetsAt = &t
			}
		}
	}
	return res
}

func probeSpec(c config.Candidate) (*runner.Spec, bool) {
	if c.Probe.Kind == config.CustomAdapter {
		spec, _, ok := runner.Resolve(c.Agent)
		return spec, ok && spec.Probe.Command != nil
	}
	return runner.SpecFor(c.Probe.Kind)
}

func extractProbeUsage(spec *runner.Spec, kind string, raw []byte) (*adapter.TurnUsage, *float64) {
	if len(raw) == 0 {
		return nil, nil
	}
	name := kind
	if spec != nil && spec.Name != "" {
		name = spec.Name
	}
	switch name {
	case "claude":
		r, ok := runner.ParseClaudeResult(raw)
		if !ok {
			return nil, nil
		}
		u := r.TurnUsage()
		if u == nil {
			return nil, nil
		}
		return probeTokensOnly(u), u.CostUSD
	case "codex":
		o := runner.ParseCodexEvents(raw)
		if o.Usage == nil {
			return nil, nil
		}
		return probeTokensOnly(o.Usage), nil
	default:
		return nil, nil
	}
}

func probeTokensOnly(u *adapter.TurnUsage) *adapter.TurnUsage {
	if u == nil {
		return nil
	}
	if u.Input == nil && u.CachedInput == nil && u.CacheWriteInput == nil && u.Output == nil && u.ReasoningOutput == nil {
		return nil
	}
	return &adapter.TurnUsage{
		Input:           u.Input,
		CachedInput:     u.CachedInput,
		CacheWriteInput: u.CacheWriteInput,
		Output:          u.Output,
		ReasoningOutput: u.ReasoningOutput,
	}
}

func probeCLI(c config.Candidate, spec *runner.Spec) string {
	if cli := c.ProbeCLI(); cli != "" || spec == nil {
		return cli
	}
	return spec.DefaultCLI
}

func judgeCommand(res *Result, stdout []byte, code int, codes map[int]string) {
	var s struct {
		OK         *bool  `json:"ok"`
		ErrorClass string `json:"errorClass"`
	}
	parsed := json.Unmarshal(bytes.TrimSpace(stdout), &s) == nil
	if code == 0 && (!parsed || s.OK == nil || *s.OK) {
		res.OK, res.Detail = true, "exit 0"
		return
	}
	res.Detail = fmt.Sprintf("exit %d", code)
	res.ErrorClass = string(decide.ErrUnknown)
	if class, ok := codes[code]; ok && code != 0 {
		res.ErrorClass = class
	} else if parsed && s.ErrorClass != "" {
		if config.ValidErrorClass(s.ErrorClass) {
			res.ErrorClass = s.ErrorClass
		} else {
			res.ErrorClass = string(adapter.ClassifyCode(s.ErrorClass))
		}
	}
}

func withoutNames(environ, names []string) []string {
	if len(names) == 0 {
		return environ
	}
	drop := map[string]bool{}
	for _, n := range names {
		drop[strings.ToUpper(n)] = true
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); !drop[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	return out
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int64
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	if room := b.limit + 1 - int64(b.buf.Len()); room > 0 {
		b.buf.Write(p[:min(int64(len(p)), room)])
	}
	return len(p), nil
}

func run(ctx context.Context, argv []string, dir string, env, unset []string, stdin string, limit int64) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(withoutNames(envvar.WithoutSupervisorSession(os.Environ()), unset), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out := &limitedBuffer{limit: limit}
	stdout := &out.buf
	cmd.Stdout = out
	cmd.WaitDelay = 2 * time.Second
	winbatch.Quote(cmd)
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.Bytes(), ee.ExitCode(), err
	}
	return stdout.Bytes(), -1, err
}
