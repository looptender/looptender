package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/winbatch"
)

func accountCodexRead(ctx context.Context, cli string, env []string, workdir string) (raw []byte, resultErr error) {
	return accountCodexRPC(ctx, cli, env, workdir, "account/read", map[string]bool{"refreshToken": false})
}

func accountCodexRPC(ctx context.Context, cli string, env []string, workdir, method string, params any) (raw []byte, resultErr error) {
	timeout := 5 * time.Second
	if method == "account/rateLimits/read" {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			raw, resultErr = nil, ctx.Err()
		}
	}()
	cmd := exec.CommandContext(ctx, cli, "app-server")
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
	winbatch.Quote(cmd)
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
	lines := bufio.NewScanner(io.LimitReader(out, 64*1024))
	lines.Buffer(make([]byte, 4096), 64*1024)
	send := func(v any) error { return json.NewEncoder(in).Encode(v) }
	await := func(id int) ([]byte, error) {
		for lines.Scan() {
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if !accounts.QuotaJSONUnique(lines.Bytes()) || json.Unmarshal(lines.Bytes(), &m) != nil {
				return nil, errors.New("schema_unavailable")
			}
			if len(m.ID) == 0 && m.Method != "" {
				continue
			}
			if string(m.ID) != strconv.Itoa(id) || m.Method != "" {
				return nil, errors.New("schema_unavailable")
			}
			if m.Error != nil {
				if m.Error.Code == -32601 {
					return nil, errors.New("unsupported")
				}
				return nil, errors.New("status_unavailable")
			}
			if len(m.Result) == 0 || string(m.Result) == "null" {
				return nil, errors.New("schema_unavailable")
			}
			return m.Result, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("status_unavailable")
	}
	if err = send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "looptender", "version": "1"}}}); err != nil {
		return nil, err
	}
	if _, err = await(1); err != nil {
		return nil, err
	}
	if err = send(map[string]any{"method": "initialized"}); err != nil {
		return nil, err
	}
	ticket := beginQuotaRequest(ctx, cli, env, workdir, method, params)
	if err = send(map[string]any{"id": 2, "method": method, "params": params}); err != nil {
		return nil, err
	}
	ticket.wrote()
	raw, err = await(2)
	if err == nil {
		ticket.received(raw)
	}
	return raw, err
}

func accountCodexPlan(raw []byte, err error) (string, string) {
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return "", "timeout"
		case errors.Is(err, context.Canceled):
			return "", "cancelled"
		}
		switch err.Error() {
		case "unsupported", "schema_unavailable":
			return "", err.Error()
		}
		return "", "status_unavailable"
	}
	var r struct {
		Account json.RawMessage `json:"account"`
	}
	if json.Unmarshal(raw, &r) != nil || len(r.Account) == 0 {
		return "", "schema_unavailable"
	}
	if string(r.Account) == "null" {
		return "", "no_account"
	}
	var a struct {
		Type string `json:"type"`
		Plan string `json:"planType"`
	}
	if json.Unmarshal(r.Account, &a) != nil || a.Type == "" {
		return "", "schema_unavailable"
	}
	if a.Type == "apiKey" {
		return "", "api_key"
	}
	if a.Type != "chatgpt" {
		return "", "account_type"
	}
	switch a.Plan {
	case "free", "go", "plus", "pro", "prolite", "promax", "team", "self_serve_business_prolite", "self_serve_business_usage_based", "business", "ent26", "enterprise_cbp_automation", "enterprise_cbp_usage_based", "enterprise", "edu", "edu_plus", "edu_pro":
		return a.Plan, ""
	}
	return "", "not_recognized"
}
