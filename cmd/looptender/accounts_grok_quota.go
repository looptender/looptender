package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

var accountGrokQuotaArgs = []string{"usage", "--json"}

const grokShellRouteText = "can't show your plan's usage here yet"

var (
	errGrokShellRoute    = errors.New("shell_route")
	errGrokProgramAbsent = errors.New("grok_missing")
	grokVersionPattern   = regexp.MustCompile(`^grok [0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(?: \([0-9A-Za-z.,: -]{1,80}\))?(?: \[[a-z]{1,16}\])?$`)
	grokResetPattern     = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|[+-][0-9]{2}:[0-9]{2})$`)
)

var accountGrokLookPath = func(env []string) (string, error) {
	windows := runtime.GOOS == "windows"
	names := []string{"grok"}
	if windows {
		names = []string{"grok.exe"}
	}
	return accountLookPathForOS(env, windows, names)
}

func accountGrokWorkdir(workdir string) string {
	if workdir != "" {
		return workdir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return os.TempDir()
}

func runBoundedGrokCmd(ctx context.Context, cli string, args, env []string, workdir string) (stdout, stderr []byte, err error) {
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Env, cmd.Dir = env, accountGrokWorkdir(workdir)
	cmd.Stdin = bytes.NewReader(nil)
	cmd.WaitDelay = time.Second
	out := &doctorBuffer{remaining: 64 * 1024}
	errOut := &doctorBuffer{remaining: 16 * 1024}
	cmd.Stdout, cmd.Stderr = out, errOut
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if out.exceeded || errOut.exceeded {
		return nil, nil, errAntigravityQuotaOutputLimit
	}
	return bytes.Clone(out.Bytes()), bytes.Clone(errOut.Bytes()), err
}

func accountGrokQuotaRead(ctx context.Context, cli string, env []string, workdir string) (raw []byte, resultErr error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			raw, resultErr = nil, ctx.Err()
		}
	}()
	if cli == "" {
		return nil, errGrokProgramAbsent
	}
	version, _, err := runBoundedGrokCmd(ctx, cli, []string{"--version"}, env, workdir)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errAntigravityUnverifiedCLI
	}
	if !grokVersionPattern.MatchString(strings.TrimSpace(string(version))) {
		return nil, errAntigravityUnverifiedCLI
	}
	stdout, stderr, err := runBoundedGrokCmd(ctx, cli, accountGrokQuotaArgs, env, workdir)
	if errors.Is(err, errAntigravityQuotaOutputLimit) || ctx.Err() != nil {
		return nil, err
	}
	if bytes.Contains(stdout, []byte(grokShellRouteText)) || bytes.Contains(stderr, []byte(grokShellRouteText)) {
		return nil, errGrokShellRoute
	}
	if err != nil {
		return nil, err
	}
	return stdout, nil
}

func accountGrokQuotaParse(raw []byte, err error) (*accounts.QuotaDetails, string) {
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return nil, "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			return nil, "timeout"
		case errors.Is(err, errGrokShellRoute):
			return nil, "shell_route"
		case errors.Is(err, errAntigravityQuotaOutputLimit):
			return nil, "schema_unavailable"
		case errors.Is(err, errAntigravityUnverifiedCLI), errors.Is(err, errGrokProgramAbsent):
			return nil, "unverified_cli"
		case errors.As(err, new(*exec.ExitError)):
			return nil, "quota_unavailable"
		default:
			return nil, "status_unavailable"
		}
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !accounts.QuotaJSONUnique(raw) {
		return nil, "schema_unavailable"
	}
	var fields map[string]json.RawMessage
	d := json.NewDecoder(bytes.NewReader(raw))
	if d.Decode(&fields) != nil || d.Decode(new(any)) != io.EOF || fields == nil {
		return nil, "schema_unavailable"
	}
	for k := range fields {
		switch k {
		case "status", "plan", "period", "usedPercent", "resetsAt", "payAsYouGo", "partialFailure":
		default:
			return nil, "schema_unavailable"
		}
	}
	var status string
	if json.Unmarshal(fields["status"], &status) != nil {
		return nil, "schema_unavailable"
	}
	switch status {
	case "ok":
	case "apiKey":
		return nil, "api_key"
	case "managedByTeam", "selfMetered", "modelEndpoint":
		return nil, "account_type"
	case "noBillingData":
		return nil, "no_windows"
	default:
		return nil, "schema_unavailable"
	}
	if p, ok := fields["partialFailure"]; ok && string(p) != "null" {
		return nil, "partial_reading"
	}
	if p, ok := fields["plan"]; ok && string(p) != "null" {
		var plan string
		if json.Unmarshal(p, &plan) != nil {
			return nil, "schema_unavailable"
		}
	}
	if p, ok := fields["payAsYouGo"]; ok && string(p) != "null" {
		var pay struct {
			Mode       *string  `json:"mode"`
			UsedCents  *float64 `json:"usedCents"`
			LimitCents *float64 `json:"limitCents"`
		}
		pd := json.NewDecoder(bytes.NewReader(p))
		pd.DisallowUnknownFields()
		if pd.Decode(&pay) != nil || pay.Mode == nil {
			return nil, "schema_unavailable"
		}
	}
	var period string
	if json.Unmarshal(fields["period"], &period) != nil {
		return nil, "schema_unavailable"
	}
	key, minutes := "", (*int64)(nil)
	switch period {
	case "weekly":
		week := int64(10080)
		key, minutes = accounts.GrokWeeklyBucket, &week
	case "monthly":
		key = accounts.GrokMonthlyBucket
	default:
		return nil, "schema_unavailable"
	}
	var used *float64
	if json.Unmarshal(fields["usedPercent"], &used) != nil || used == nil || math.IsNaN(*used) || math.IsInf(*used, 0) || *used < 0 {
		return nil, "schema_unavailable"
	}
	var reset *time.Time
	if r, ok := fields["resetsAt"]; ok && string(r) != "null" {
		var text string
		if json.Unmarshal(r, &text) != nil || !grokResetPattern.MatchString(text) {
			return nil, "schema_unavailable"
		}
		t, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return nil, "schema_unavailable"
		}
		u := t.UTC()
		if u.Year() < 2000 || u.Year() > 9999 {
			return nil, "schema_unavailable"
		}
		reset = &u
	}
	percent := math.Min(math.Round(*used*10)/10, 100)
	details := &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{
		Key:     key,
		Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: percent, DurationMinutes: minutes, ResetsAt: reset}},
	}}}
	if !accounts.ValidQuotaDetails(details) {
		return nil, "schema_unavailable"
	}
	return details, ""
}
