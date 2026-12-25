package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/winbatch"
)

var antigravityUsageArgs = []string{
	"--print", "/usage", "--mode", "plan", "--output-format", "json",
}

var (
	ErrAntigravityUsageOutputLimit = errors.New("output_limit")
	ErrAntigravityUnverifiedCLI    = errors.New("unverified_cli")
	antigravityVersionPattern      = regexp.MustCompile(`^(?:agy )?v?([0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(?:-[0-9A-Za-z][0-9A-Za-z.-]{0,31})?(?:\+[0-9A-Za-z][0-9A-Za-z.-]{0,31})?)$`)
	antigravityHelpFlags           = []*regexp.Regexp{
		regexp.MustCompile(`(?m)(?:^|\s)--disable-slash-commands(?:\s|$|,)`),
		regexp.MustCompile(`(?m)(?:^|\s)--print(?:\s|$|,)`),
		regexp.MustCompile(`(?m)(?:^|\s)--mode(?:\s|$|,)`),
		regexp.MustCompile(`(?m)(?:^|\s)--output-format(?:\s|$|,)`),
	}
)

const AntigravityPreflightFor = time.Hour

type antigravityPreflight struct {
	identity string
	at       time.Time
}

type AntigravityPreflightCache struct {
	mu     sync.Mutex
	passes map[string]antigravityPreflight
}

var AntigravityPreflights = &AntigravityPreflightCache{}

func (c *AntigravityPreflightCache) Identity(cli string) (string, bool) {
	return ProgramIdentity(cli)
}

func (c *AntigravityPreflightCache) Passed(cli string, identity string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.passes[cli]
	return ok && p.identity == identity && !now.Before(p.at) && now.Sub(p.at) < AntigravityPreflightFor
}

func (c *AntigravityPreflightCache) Pass(cli string, identity string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.passes == nil {
		c.passes = map[string]antigravityPreflight{}
	}
	c.passes[cli] = antigravityPreflight{identity: identity, at: now}
}

func (c *AntigravityPreflightCache) Forget(cli string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.passes, cli)
}

func runBoundedAntigravityCmd(ctx context.Context, cli string, args, env []string, workdir string, captureStderr bool) ([]byte, error) {
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Env, cmd.Dir = env, workdir
	cmd.Stdin = bytes.NewReader(nil)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	out := &antigravityUsageBuffer{remaining: 64 * 1024}
	cmd.Stdout = out
	if captureStderr {
		cmd.Stderr = out
	}
	winbatch.Quote(cmd)
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if out.exceeded {
		return nil, ErrAntigravityUsageOutputLimit
	}
	if err != nil {
		return nil, err
	}
	return bytes.Clone(out.Bytes()), nil
}

func antigravityHelpSupported(helpText string) bool {
	for _, pat := range antigravityHelpFlags {
		if !pat.MatchString(helpText) {
			return false
		}
	}
	return true
}

func ReadAntigravityUsage(ctx context.Context, cli string, env []string, workdir string) (raw []byte, resultErr error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			raw, resultErr = nil, ctx.Err()
		}
	}()
	identity, known := AntigravityPreflights.Identity(cli)
	if known && AntigravityPreflights.Passed(cli, identity, time.Now()) {
		raw, err := runBoundedAntigravityCmd(ctx, cli, antigravityUsageArgs, env, workdir, false)
		if err != nil {
			AntigravityPreflights.Forget(cli)
		}
		return raw, err
	}
	verOut, err := runBoundedAntigravityCmd(ctx, cli, []string{"--version"}, env, workdir, false)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrAntigravityUnverifiedCLI
	}
	if !antigravityVersionPattern.MatchString(strings.TrimSpace(string(verOut))) {
		return nil, ErrAntigravityUnverifiedCLI
	}
	helpOut, err := runBoundedAntigravityCmd(ctx, cli, []string{"--help"}, env, workdir, true)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrAntigravityUnverifiedCLI
	}
	if !antigravityHelpSupported(string(helpOut)) {
		return nil, ErrAntigravityUnverifiedCLI
	}
	raw, err = runBoundedAntigravityCmd(ctx, cli, antigravityUsageArgs, env, workdir, false)
	if after, same := AntigravityPreflights.Identity(cli); err == nil && known && same && after == identity {
		AntigravityPreflights.Pass(cli, identity, time.Now())
	}
	return raw, err
}

func ParseAntigravityUsage(raw []byte, err error) (*QuotaDetails, string) {
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return nil, "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			return nil, "timeout"
		case errors.Is(err, ErrAntigravityUsageOutputLimit):
			return nil, "schema_unavailable"
		case errors.Is(err, ErrAntigravityUnverifiedCLI) || err.Error() == "unverified_cli":
			return nil, "unverified_cli"
		case errors.As(err, new(*exec.ExitError)):
			return nil, "quota_unavailable"
		default:
			return nil, "status_unavailable"
		}
	}
	if !QuotaJSONUnique(raw) {
		return nil, "schema_unavailable"
	}
	var response struct {
		Command *struct {
			Name string          `json:"name"`
			Data json.RawMessage `json:"data"`
		} `json:"command"`
		Status   string `json:"status"`
		NumTurns *int   `json:"num_turns"`
	}
	if json.Unmarshal(raw, &response) != nil ||
		response.Status != "SUCCESS" ||
		response.NumTurns == nil || *response.NumTurns != 0 ||
		response.Command == nil || response.Command.Name != "usage" || len(response.Command.Data) == 0 {
		return nil, "schema_unavailable"
	}
	var data struct {
		Groups []struct {
			Buckets []struct {
				ID                string   `json:"id"`
				Window            string   `json:"window"`
				RemainingFraction *float64 `json:"remaining_fraction"`
				ResetTime         string   `json:"reset_time"`
			} `json:"buckets"`
		} `json:"groups"`
	}
	if json.Unmarshal(response.Command.Data, &data) != nil || len(data.Groups) == 0 {
		return nil, "schema_unavailable"
	}
	details := &QuotaDetails{Buckets: []QuotaBucket{}}
	seen := map[string]bool{}
	for _, g := range data.Groups {
		for _, b := range g.Buckets {
			minutes := int64(0)
			switch b.ID {
			case "gemini-weekly", "3p-weekly":
				if b.Window != "weekly" {
					return nil, "schema_unavailable"
				}
				minutes = 10080
			case "gemini-5h", "3p-5h":
				if b.Window != "5h" {
					return nil, "schema_unavailable"
				}
				minutes = 300
			default:
				if details.Omitted >= 256 {
					return nil, "schema_unavailable"
				}
				details.Partial = true
				details.Omitted++
				continue
			}
			if seen[b.ID] || b.RemainingFraction == nil {
				return nil, "schema_unavailable"
			}
			frac := *b.RemainingFraction
			if math.IsNaN(frac) || math.IsInf(frac, 0) || frac < 0 || frac > 1 {
				return nil, "schema_unavailable"
			}
			var reset *time.Time
			if b.ResetTime == "" {
				if frac != 1 {
					return nil, "schema_unavailable"
				}
			} else {
				t, err := time.Parse(time.RFC3339, b.ResetTime)
				if err != nil {
					return nil, "schema_unavailable"
				}
				if !(t.Equal(time.Unix(0, 0)) && frac == 1) {
					u := t.UTC()
					if u.Year() < 2000 || u.Year() > 9999 {
						return nil, "schema_unavailable"
					}
					reset = &u
				}
			}
			used := math.Round((1-frac)*1000) / 10
			if used < 0 {
				used = 0
			}
			if used > 100 {
				used = 100
			}
			seen[b.ID] = true
			details.Buckets = append(details.Buckets, QuotaBucket{
				Key: b.ID,
				Windows: []QuotaMeter{{
					Name:            "primary",
					UsedPercent:     used,
					DurationMinutes: &minutes,
					ResetsAt:        reset,
				}},
			})
		}
	}
	if len(details.Buckets) == 0 {
		return nil, "no_windows"
	}
	if len(details.Buckets) > 4 {
		return nil, "schema_unavailable"
	}
	if !ValidQuotaDetails(details) {
		return nil, "schema_unavailable"
	}
	return details, ""
}

type antigravityUsageBuffer struct {
	buffer    bytes.Buffer
	remaining int
	exceeded  bool
}

func (b *antigravityUsageBuffer) Write(p []byte) (int, error) {
	if len(p) > b.remaining {
		b.exceeded = true
		return 0, errors.New("usage output limit exceeded")
	}
	b.remaining -= len(p)
	return b.buffer.Write(p)
}

func (b *antigravityUsageBuffer) Bytes() []byte { return b.buffer.Bytes() }

type AntigravityRemaining struct {
	ID        string
	Remaining float64
	ResetsAt  time.Time
}

func AntigravityUsageRemaining(raw []byte) ([]AntigravityRemaining, bool) {
	details, reason := ParseAntigravityUsage(raw, nil)
	if details == nil || reason != "" || details.Partial {
		return nil, false
	}
	var response struct {
		Command struct {
			Data struct {
				Groups []struct {
					Buckets []struct {
						ID                string   `json:"id"`
						RemainingFraction *float64 `json:"remaining_fraction"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return nil, false
	}
	remaining := map[string]float64{}
	for _, g := range response.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.RemainingFraction != nil {
				remaining[b.ID] = *b.RemainingFraction
			}
		}
	}
	out := make([]AntigravityRemaining, 0, len(details.Buckets))
	for _, b := range details.Buckets {
		r := AntigravityRemaining{ID: b.Key, Remaining: remaining[b.Key]}
		if len(b.Windows) == 1 && b.Windows[0].ResetsAt != nil {
			r.ResetsAt = *b.Windows[0].ResetsAt
		}
		out = append(out, r)
	}
	return out, true
}
