package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	KindACP = "acp"

	acpProbeFrameLimit        = 1 << 20
	acpProbeNotificationLimit = 256
	acpProbePoolLimit         = 64
	acpProbeMeterLimit        = 256
	acpProbeAuthRequiredCode  = -32000
	acpProbeQuotaExceededCode = -32003
	acpProbeMethodNotFound    = -32601
	acpProbeResetHorizon      = 35 * 24 * time.Hour
	acpProbeExitGrace         = 200 * time.Millisecond
)

func runACP(ctx context.Context, c config.Candidate, res Result) Result {
	fail := func(class decide.ErrorClass, detail string) Result {
		res.ErrorClass, res.Detail = string(class), detail
		return res
	}
	if c.ACP == nil || len(c.ACP.Command) == 0 {
		return fail(decide.ErrUnknown, "not an ACP agent")
	}
	env := envvar.WithoutSupervisorSession(os.Environ())
	for k, v := range c.ProbeEnv() {
		env = append(env, k+"="+v)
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
	defer func() { res.LatencyMs = time.Since(start).Milliseconds() }()

	cmd := exec.Command(c.ACP.Command[0], c.ACP.Command[1:]...)
	configureACPProbeProcess(cmd)
	cmd.Dir, cmd.Env = workdir, env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(decide.ErrUnknown, "not runnable")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fail(decide.ErrUnknown, "not runnable")
	}
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fail(decide.ErrUnknown, "not runnable")
	}

	waited := make(chan error, 1)
	go func() {
		waited <- cmd.Wait()
	}()
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killACPProbeProcess(cmd)
			_ = stdin.Close()
		case <-done:
		}
	}()

	outcome := probeACPStream(ctx, stdout, stdin, time.Now().UTC())

	close(done)
	_ = stdin.Close()
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	exitTimer := time.NewTimer(acpProbeExitGrace)
	var waitErr error
	select {
	case waitErr = <-waited:
		exitTimer.Stop()
	case <-exitTimer.C:
		killACPProbeProcess(cmd)
		waitErr = <-waited
	}
	if waitErr == nil {
		res.ExitCode = 0
	} else {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		return fail(decide.ErrUnknown, "timeout")
	}
	res.OK = outcome.ok
	res.ErrorClass = string(outcome.class)
	res.Detail = outcome.detail
	res.ResetsAt = outcome.resetsAt
	return res
}

type acpProbeOutcome struct {
	ok       bool
	class    decide.ErrorClass
	detail   string
	resetsAt *time.Time
}

func probeACPStream(ctx context.Context, r io.Reader, w io.Writer, now time.Time) acpProbeOutcome {
	reader := bufio.NewReaderSize(r, 4096)

	initReply, err := acpProbeCall(ctx, reader, w, "keepgoing-init", "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]string{"name": "keepgoing", "version": "unreleased"},
	})
	if err != nil {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: " + err.Error()}
	}
	if initReply.rpcErr != nil {
		if code, ok := acpProbeErrorCode(initReply.rpcErr); ok && code == acpProbeAuthRequiredCode {
			return acpProbeOutcome{class: decide.ErrAuth, detail: "acp initialize: authentication required"}
		}
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: error"}
	}
	if _, err := acpProbeObject(initReply.result["agentCapabilities"]); err != nil {
		var version int
		if json.Unmarshal(initReply.result["protocolVersion"], &version) != nil || version != 1 {
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: unsupported protocolVersion"}
		}
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: missing agentCapabilities"}
	}
	caps, err := acpCapabilitiesFromInitialize(initReply.result)
	if err != nil || caps.ProtocolVersion != 1 {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: unsupported protocolVersion"}
	}
	if !caps.Resume && !caps.LoadSession {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: no session capability advertised"}
	}

	if caps.AuthStatus {
		authReply, err := acpProbeCall(ctx, reader, w, "keepgoing-auth-status", "auth/status", map[string]any{})
		if err != nil {
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp auth/status: " + err.Error()}
		}
		if authReply.rpcErr != nil {
			code, ok := acpProbeErrorCode(authReply.rpcErr)
			switch {
			case ok && code == acpProbeAuthRequiredCode:
				return acpProbeOutcome{class: decide.ErrAuth, detail: "acp auth/status: authentication required"}
			case ok && code == acpProbeMethodNotFound:
			default:
				return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp auth/status: error"}
			}
		} else if authOutcome, checked := acpProbeCheckAuthStatus(authReply.result); checked {
			return authOutcome
		}
	}

	if !caps.Quota {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp initialize: quota capability not advertised"}
	}

	quotaReply, err := acpProbeCall(ctx, reader, w, "keepgoing-quota-status", "quota/status", map[string]any{})
	if err != nil {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: " + err.Error()}
	}
	if quotaReply.rpcErr != nil {
		code, ok := acpProbeErrorCode(quotaReply.rpcErr)
		switch {
		case ok && code == acpProbeAuthRequiredCode:
			return acpProbeOutcome{class: decide.ErrAuth, detail: "acp quota/status: authentication required"}
		case ok && code == acpProbeQuotaExceededCode:
			out := acpProbeOutcome{class: decide.ErrRateLimit, detail: "acp quota/status: quota exceeded"}
			if at, ok := acpProbeErrorReset(quotaReply.rpcErr, now); ok {
				out.resetsAt = &at
			}
			return out
		default:
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: error"}
		}
	}
	return acpProbeEvaluateQuota(quotaReply.result, now)
}

type acpProbeReply struct {
	result map[string]json.RawMessage
	rpcErr map[string]json.RawMessage
}

var (
	errACPWriteFailed     = errors.New("write failed")
	errACPIncompleteFrame = errors.New("incomplete frame")
)

type acpUnexpectedMessage string

func (m acpUnexpectedMessage) Error() string { return string(m) }

func acpProbeCall(ctx context.Context, reader *bufio.Reader, w io.Writer, id, method string, params any) (acpProbeReply, error) {
	frame, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil || len(frame)+1 > acpProbeFrameLimit {
		return acpProbeReply{}, errors.New("encode failed")
	}
	frame = append(frame, '\n')
	if ctx.Err() != nil {
		return acpProbeReply{}, errors.New("cancelled")
	}
	n, err := w.Write(frame)
	if err != nil || n != len(frame) {
		return acpProbeReply{}, errACPWriteFailed
	}

	notifications := 0
	for {
		if ctx.Err() != nil {
			return acpProbeReply{}, errors.New("cancelled")
		}
		raw, err := acpProbeReadFrame(ctx, reader, acpProbeFrameLimit)
		if err != nil {
			return acpProbeReply{}, err
		}
		if !utf8.Valid(raw) {
			return acpProbeReply{}, errors.New("invalid utf-8")
		}
		fields, err := acpProbeObject(raw)
		if err != nil || !acpProbeStringEquals(fields, "jsonrpc", "2.0") {
			return acpProbeReply{}, errors.New("malformed frame")
		}
		_, hasMethod := fields["method"]
		_, hasID := fields["id"]
		_, hasResult := fields["result"]
		_, hasError := fields["error"]
		_, hasParams := fields["params"]
		if hasMethod {
			var noteMethod string
			wellFormed := acpProbeString(fields, "method", &noteMethod) && noteMethod != "" && acpProbeNotificationParams(fields["params"]) && !hasResult && !hasError
			switch {
			case hasID && wellFormed:
				return acpProbeReply{}, acpUnexpectedMessage("unexpected request")
			case hasID || hasResult || hasError:
				return acpProbeReply{}, errors.New("unexpected request")
			case !wellFormed:
				return acpProbeReply{}, errors.New("malformed notification")
			}
			if noteMethod == "session/update" || noteMethod == "session/request_permission" {
				return acpProbeReply{}, acpUnexpectedMessage("unexpected notification")
			}
			if notifications >= acpProbeNotificationLimit {
				return acpProbeReply{}, acpUnexpectedMessage("too many notifications")
			}
			notifications++
			continue
		}
		if !hasID || hasResult == hasError || hasParams {
			return acpProbeReply{}, errors.New("malformed response")
		}
		var replyID string
		if json.Unmarshal(fields["id"], &replyID) != nil || replyID != id {
			return acpProbeReply{}, acpUnexpectedMessage("mismatched id")
		}
		if hasError {
			errObj, err := acpProbeObject(fields["error"])
			if err != nil {
				return acpProbeReply{}, errors.New("malformed error")
			}
			return acpProbeReply{rpcErr: errObj}, nil
		}
		resObj, err := acpProbeObject(fields["result"])
		if err != nil {
			return acpProbeReply{}, acpUnexpectedMessage("malformed result")
		}
		return acpProbeReply{result: resObj}, nil
	}
}

func acpProbeNotificationParams(raw json.RawMessage) bool {
	return len(raw) == 0 || raw[0] == '{' || raw[0] == '[' || string(raw) == "null"
}

func acpProbeReadFrame(ctx context.Context, r *bufio.Reader, limit int) ([]byte, error) {
	var frame []byte
	for {
		if ctx.Err() != nil {
			return nil, errors.New("cancelled")
		}
		part, err := r.ReadSlice('\n')
		if len(part) > limit-len(frame) {
			return nil, errors.New("frame exceeds limit")
		}
		frame = append(frame, part...)
		if err == nil {
			return bytes.TrimSpace(frame), nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, errACPIncompleteFrame
		}
	}
}

func acpProbeCheckAuthStatus(result map[string]json.RawMessage) (acpProbeOutcome, bool) {
	var status string
	if acpProbeString(result, "status", &status) || acpProbeString(result, "state", &status) {
		switch status {
		case "authenticated", "not_required":
			return acpProbeOutcome{}, false
		case "unauthenticated", "expired", "login_required", "auth_required":
			return acpProbeOutcome{class: decide.ErrAuth, detail: "acp auth/status: " + status}, true
		default:
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp auth/status: unknown status"}, true
		}
	}
	if raw, ok := result["authenticated"]; ok {
		var authed bool
		if json.Unmarshal(raw, &authed) != nil {
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp auth/status: invalid authenticated field"}, true
		}
		if !authed {
			return acpProbeOutcome{class: decide.ErrAuth, detail: "acp auth/status: unauthenticated"}, true
		}
		return acpProbeOutcome{}, false
	}
	return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp auth/status: missing status"}, true
}

func acpProbeEvaluateQuota(result map[string]json.RawMessage, now time.Time) acpProbeOutcome {
	var exhausted bool
	var earliestReset time.Time
	var hasHeadroom bool
	meterCount := 0

	recordReset := func(raw json.RawMessage) {
		if at, ok := acpProbeFutureReset(raw, now); ok {
			if earliestReset.IsZero() || at.Before(earliestReset) {
				earliestReset = at
			}
		}
	}

	inspectMeter := func(raw json.RawMessage, poolReset json.RawMessage) bool {
		meter, err := acpProbeObject(raw)
		if err != nil {
			return false
		}
		meterExhausted := false
		meterHeadroom := false

		var status string
		if _, present := meter["status"]; present {
			if !acpProbeString(meter, "status", &status) {
				return false
			}
			switch status {
			case "exhausted", "exceeded", "depleted":
				meterExhausted = true
			case "ok", "available", "healthy", "warning", "low":
				meterHeadroom = true
			default:
				return false
			}
		}
		if rem, present, ok := acpProbeNumber(meter, "remaining"); present {
			if !ok {
				return false
			}
			if rem <= 0 {
				meterExhausted = true
			} else {
				meterHeadroom = true
			}
		}
		if pct, present, ok := acpProbeNumber(meter, "usedPercent"); present {
			if !ok || pct < 0 {
				return false
			}
			if pct >= 100 {
				meterExhausted = true
			} else {
				meterHeadroom = true
			}
		}
		if pct, present, ok := acpProbeNumber(meter, "percentUsed"); present {
			if !ok || pct < 0 {
				return false
			}
			if pct >= 100 {
				meterExhausted = true
			} else {
				meterHeadroom = true
			}
		}
		used, hasUsed, okUsed := acpProbeNumber(meter, "used")
		limit, hasLimit, okLimit := acpProbeNumber(meter, "limit")
		if hasUsed && !okUsed || hasLimit && !okLimit {
			return false
		}
		if hasUsed && hasLimit && limit > 0 {
			if used >= limit {
				meterExhausted = true
			} else {
				meterHeadroom = true
			}
		}

		if meterExhausted {
			exhausted = true
			if rawReset, ok := meter["resetsAt"]; ok {
				recordReset(rawReset)
			} else if len(poolReset) > 0 {
				recordReset(poolReset)
			}
		} else if meterHeadroom {
			hasHeadroom = true
		} else {
			return false
		}
		return true
	}

	if rawPools, ok := result["pools"]; ok {
		var pools []json.RawMessage
		if json.Unmarshal(rawPools, &pools) != nil || len(pools) > acpProbePoolLimit {
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid pools"}
		}
		for _, rawPool := range pools {
			pool, err := acpProbeObject(rawPool)
			if err != nil {
				return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid pool"}
			}
			poolReset := pool["resetsAt"]
			var poolStatus string
			if _, present := pool["status"]; present {
				if !acpProbeString(pool, "status", &poolStatus) {
					return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid pool status"}
				}
				if poolStatus == "exhausted" || poolStatus == "exceeded" || poolStatus == "depleted" {
					exhausted = true
					recordReset(poolReset)
				}
			}
			if rawMeters, hasMeters := pool["meters"]; hasMeters {
				var meters []json.RawMessage
				if json.Unmarshal(rawMeters, &meters) != nil || meterCount+len(meters) > acpProbeMeterLimit {
					return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid meters"}
				}
				for _, m := range meters {
					meterCount++
					if !inspectMeter(m, poolReset) {
						return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid meter"}
					}
				}
			}
		}
	}

	if rawMeters, ok := result["meters"]; ok {
		var meters []json.RawMessage
		if json.Unmarshal(rawMeters, &meters) != nil || meterCount+len(meters) > acpProbeMeterLimit {
			return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid meters"}
		}
		for _, m := range meters {
			meterCount++
			if !inspectMeter(m, nil) {
				return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: invalid meter"}
			}
		}
	}

	if exhausted {
		out := acpProbeOutcome{class: decide.ErrRateLimit, detail: "acp quota/status: meter exhausted"}
		if !earliestReset.IsZero() {
			t := earliestReset
			out.resetsAt = &t
		}
		return out
	}
	if !hasHeadroom {
		return acpProbeOutcome{class: decide.ErrUnknown, detail: "acp quota/status: no quota meters reported"}
	}
	return acpProbeOutcome{ok: true, detail: "acp quota/status: quota available"}
}

func acpProbeObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("not an object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return nil, errors.New("not an object")
	}
	return fields, nil
}

func acpProbeString(fields map[string]json.RawMessage, key string, out *string) bool {
	raw, ok := fields[key]
	if !ok || len(raw) == 0 || raw[0] != '"' {
		return false
	}
	return json.Unmarshal(raw, out) == nil
}

func acpProbeStringEquals(fields map[string]json.RawMessage, key, want string) bool {
	var s string
	return acpProbeString(fields, key, &s) && s == want
}

func acpProbeNumber(fields map[string]json.RawMessage, key string) (float64, bool, bool) {
	raw, ok := fields[key]
	if !ok {
		return 0, false, true
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, true, false
	}
	return v, true, true
}

func acpProbeErrorCode(errObj map[string]json.RawMessage) (int, bool) {
	raw, ok := errObj["code"]
	if !ok {
		return 0, false
	}
	code, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 32)
	if err != nil {
		return 0, false
	}
	return int(code), true
}

func acpProbeErrorReset(errObj map[string]json.RawMessage, now time.Time) (time.Time, bool) {
	data, err := acpProbeObject(errObj["data"])
	if err != nil {
		return time.Time{}, false
	}
	raw, ok := data["resetsAt"]
	if !ok {
		return time.Time{}, false
	}
	return acpProbeFutureReset(raw, now)
}

func acpProbeFutureReset(raw json.RawMessage, now time.Time) (time.Time, bool) {
	var text string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &text) != nil || len(text) > 64 {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil || at.Year() < 2000 || at.Year() > 9999 {
		return time.Time{}, false
	}
	at = at.UTC()
	if !at.After(now) || at.Sub(now) > acpProbeResetHorizon {
		return time.Time{}, false
	}
	return at, true
}
