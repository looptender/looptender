package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/envvar"
)

const accountClaudeSignInVersion = "2.1.326"

const accountClaudeSignInDigest = "e214ad76dcc0e846b03be28ed1c2734aacd4e27acb527cb7f8a9e2bed644e837"

var accountClaudeQuotaBuilds = map[string]string{
	"e214ad76dcc0e846b03be28ed1c2734aacd4e27acb527cb7f8a9e2bed644e837": "2.1.326",
	"99400f510692e6ff7ce1a5b816c2e88ad5ac8f67e4aac6dfca57d3ac6f6a127d": "2.1.334",
	"75b51a9f6ec341865954479a8ea2096e4831222816712b51bb32ace1ee45657f": "2.1.337",
	"d8764aa714ef64a5b11dfc56015586a1c93f9d013444c721a86d9bc8b1fbebcd": "2.1.341",
}

var accountClaudeQuotaArgs = []string{
	"--print", "--input-format", "stream-json", "--output-format", "stream-json",
	"--verbose", "--await-claim", "--safe-mode", "--no-session-persistence",
	"--setting-sources", "", "--settings", `{"disableAllHooks":true}`,
	"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
	"--tools", "", "--disable-slash-commands",
}

func accountQuotaExecutionEnvironment(e accounts.Entry, env []string) []string {
	out := accounts.ExecutionEnvironment(e, env)
	if e.Provider == "claude-code" {
		for _, pair := range env {
			key, _, _ := strings.Cut(pair, "=")
			if envvar.IsSupervisorSession(key) {
				out = append(out, pair)
			}
		}
	}
	return out
}

func accountClaudeQuotaRead(ctx context.Context, cli string, env []string, workdir string) (raw []byte, resultErr error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			raw, resultErr = nil, ctx.Err()
		}
	}()
	if !accountClaudeQuotaEnvironment(env) {
		return nil, errors.New("isolation_unavailable")
	}
	image, digest, cleanup, err := accountClaudeQuotaAdmit(ctx, cli, func(digest string) bool { return accountClaudeQuotaBuilds[digest] != "" })
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return accountClaudeQuotaProcess(ctx, image, accountClaudeQuotaBuilds[digest], env, workdir)
}

func accountClaudeQuotaEnvironment(env []string) bool {
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if key == "NODE_OPTIONS" || key == "NODE_PATH" || key == "BUN_OPTIONS" || key == "BUN_INSPECT" || strings.HasPrefix(key, "DYLD_") || strings.HasPrefix(key, "LD_") {
			return false
		}
	}
	return true
}

func accountClaudeQuotaStage(ctx context.Context, path, digest string) (string, func(), error) {
	image, _, cleanup, err := accountClaudeQuotaAdmit(ctx, path, func(got string) bool { return got == digest })
	return image, cleanup, err
}

func accountClaudeQuotaAdmit(ctx context.Context, path string, vetted func(digest string) bool) (image, digest string, cleanup func(), resultErr error) {
	unavailable := errors.New("unverified_cli")
	if err := ctx.Err(); err != nil {
		return "", "", nil, err
	}
	f, err := accountClaudeQuotaOpen(path)
	if err != nil {
		return "", "", nil, unavailable
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 512<<20 {
		return "", "", nil, unavailable
	}
	dir, err := os.MkdirTemp("", "looptender-claude-quota-")
	if err != nil {
		return "", "", nil, unavailable
	}
	cleanup = func() { os.RemoveAll(dir) }
	defer func() {
		if resultErr != nil {
			cleanup()
		}
	}()
	image = filepath.Join(dir, "claude")
	staged, err := os.OpenFile(image, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", "", cleanup, unavailable
	}
	defer staged.Close()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", "", cleanup, err
		}
		n, readErr := f.Read(buf)
		total += int64(n)
		if total > 512<<20 {
			return "", "", cleanup, unavailable
		}
		if n > 0 {
			if _, err := staged.Write(buf[:n]); err != nil {
				return "", "", cleanup, unavailable
			}
			h.Write(buf[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", "", cleanup, unavailable
		}
	}
	digest = hex.EncodeToString(h.Sum(nil))
	if !vetted(digest) {
		return "", "", cleanup, unavailable
	}
	if err := staged.Close(); err != nil {
		return "", "", cleanup, unavailable
	}
	if err := os.Chmod(image, 0500); err != nil {
		return "", "", cleanup, unavailable
	}
	if err := ctx.Err(); err != nil {
		return "", "", cleanup, err
	}
	return image, digest, cleanup, nil
}

func accountClaudeQuotaProcess(ctx context.Context, cli, version string, env []string, workdir string) (raw []byte, resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			raw, resultErr = nil, ctx.Err()
		}
	}()
	cmd := exec.CommandContext(ctx, cli, accountClaudeQuotaArgs...)
	cmd.Env, cmd.Dir, cmd.Stderr = env, workdir, io.Discard
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { cmd.Process.Kill(); out.Close(); cmd.Wait() }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			out.Close()
		case <-done:
		}
	}()
	return accountClaudeQuotaExchange(out, in, version)
}

func accountClaudeQuotaExchange(out io.Reader, in io.Writer, version string) ([]byte, error) {
	lines := bufio.NewScanner(io.LimitReader(out, 64<<10))
	lines.Buffer(make([]byte, 4096), 64<<10)
	schema := errors.New("schema_unavailable")
	request := func(id, subtype string, fields map[string]any) (map[string]json.RawMessage, error) {
		fields["subtype"] = subtype
		if err := json.NewEncoder(in).Encode(map[string]any{"type": "control_request", "request_id": id, "request": fields}); err != nil {
			return nil, errors.New("status_unavailable")
		}
		var frame map[string]json.RawMessage
		for {
			if !lines.Scan() {
				return nil, errors.New("status_unavailable")
			}
			var ok bool
			frame, ok = accountClaudeObject(lines.Bytes())
			if !ok || !accountClaudeCanonical(frame, "type", "subtype", "response") {
				return nil, schema
			}
			if string(frame["type"]) == `"system"` && string(frame["subtype"]) == `"ui_invalidate"` {
				continue
			}
			if string(frame["type"]) != `"control_response"` {
				return nil, schema
			}
			break
		}
		response, ok := accountClaudeObject(frame["response"])
		if !ok || !accountClaudeCanonical(response, "request_id", "subtype", "response", "error") || string(response["request_id"]) != `"`+id+`"` {
			return nil, schema
		}
		if string(response["subtype"]) == `"error"` {
			return nil, errors.New("status_unavailable")
		}
		if string(response["subtype"]) != `"success"` {
			return nil, schema
		}
		data, ok := accountClaudeObject(response["response"])
		if !ok {
			return nil, schema
		}
		return data, nil
	}
	init, err := request("quota-init", "initialize", map[string]any{"hooks": map[string]any{}, "mcpServers": map[string]any{}})
	if err != nil {
		return nil, err
	}
	if !accountClaudeCanonical(init, "claude_code_version", "hooks_applied", "session_state") || version == "" || string(init["claude_code_version"]) != `"`+version+`"` || string(init["hooks_applied"]) != "true" || string(init["session_state"]) != `"idle"` {
		return nil, errors.New("isolation_unavailable")
	}
	hooks, err := request("quota-hooks", "get_hooks_listing", map[string]any{})
	if err != nil {
		return nil, err
	}
	policy, ok := accountClaudeObject(hooks["policy"])
	if !ok || !accountClaudeCanonical(hooks, "policy") || !accountClaudeCanonical(policy, "allDisabled", "policyHookCount", "policyUnreadable") || string(policy["allDisabled"]) != "true" || string(policy["policyHookCount"]) != "0" ||
		(string(policy["policyUnreadable"]) != "" && string(policy["policyUnreadable"]) != "false") {
		return nil, errors.New("isolation_unavailable")
	}
	usage, err := request("quota-usage", "get_usage", map[string]any{"skip_behaviors": true})
	if err != nil {
		return nil, err
	}
	if !accountClaudeCanonical(usage, "behaviors", "rate_limits", "rate_limits_available") || string(usage["behaviors"]) != "null" {
		return nil, errors.New("isolation_unavailable")
	}
	return json.Marshal(map[string]json.RawMessage{
		"rate_limits_available": usage["rate_limits_available"], "rate_limits": usage["rate_limits"],
	})
}

func accountClaudeObject(raw []byte) (map[string]json.RawMessage, bool) {
	if !accounts.QuotaJSONUnique(raw) {
		return nil, false
	}
	var m map[string]json.RawMessage
	err := json.Unmarshal(raw, &m)
	return m, err == nil && m != nil
}

func accountClaudeCanonical(m map[string]json.RawMessage, keys ...string) bool {
	for key := range m {
		for _, canonical := range keys {
			if key != canonical && strings.EqualFold(key, canonical) {
				return false
			}
		}
	}
	return true
}

func accountClaudeQuotaParse(raw []byte, err error) (*accounts.QuotaDetails, string) {
	if err != nil {
		if err.Error() == "isolation_unavailable" || err.Error() == "unverified_cli" {
			return nil, err.Error()
		}
		_, reason := accountCodexPlan(nil, err)
		return nil, reason
	}
	if len(raw) > 64<<10 {
		return nil, "schema_unavailable"
	}
	top, ok := accountClaudeObject(raw)
	if !ok || !accountClaudeCanonical(top, "rate_limits_available", "rate_limits") {
		return nil, "schema_unavailable"
	}
	if string(top["rate_limits_available"]) == "false" {
		return nil, "quota_unavailable"
	}
	if string(top["rate_limits_available"]) != "true" {
		return nil, "schema_unavailable"
	}
	if string(top["rate_limits"]) == "null" {
		return nil, "no_windows"
	}
	limits, ok := accountClaudeObject(top["rate_limits"])
	if !ok {
		return nil, "schema_unavailable"
	}
	d := &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{}}
	scopes := []struct {
		key     string
		minutes int64
	}{{"five_hour", 300}, {"seven_day", 10080}, {"seven_day_oauth_apps", 10080}, {"seven_day_opus", 10080}, {"seven_day_sonnet", 10080}}
	known := map[string]bool{}
	for _, scope := range scopes {
		known[scope.key] = true
		if !accountClaudeCanonical(limits, scope.key) {
			return nil, "schema_unavailable"
		}
		value, exists := limits[scope.key]
		if !exists || string(value) == "null" {
			continue
		}
		window, ok := accountClaudeObject(value)
		if !ok || !accountClaudeCanonical(window, "utilization", "resets_at") {
			return nil, "schema_unavailable"
		}
		var percent *float64
		if json.Unmarshal(window["utilization"], &percent) != nil || percent == nil || math.IsNaN(*percent) || math.IsInf(*percent, 0) || *percent < 0 || *percent > 100 {
			return nil, "schema_unavailable"
		}
		var reset *time.Time
		if value, exists := window["resets_at"]; exists && string(value) != "null" {
			var text string
			if json.Unmarshal(value, &text) != nil {
				return nil, "schema_unavailable"
			}
			t, err := time.Parse(time.RFC3339Nano, text)
			if err != nil || t.Year() < 2000 || t.Year() > 9999 {
				return nil, "schema_unavailable"
			}
			u := t.UTC()
			reset = &u
		}
		for key := range window {
			if key != "utilization" && key != "resets_at" {
				d.Partial = true
			}
		}
		minutes := scope.minutes
		d.Buckets = append(d.Buckets, accounts.QuotaBucket{Key: scope.key, Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: *percent, DurationMinutes: &minutes, ResetsAt: reset}}})
	}
	for key, value := range limits {
		if !known[key] && string(value) != "null" {
			d.Partial = true
		}
	}
	if len(d.Buckets) == 0 {
		return nil, "no_windows"
	}
	return d, ""
}
