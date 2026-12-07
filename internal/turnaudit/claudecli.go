package turnaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const callTimeout = 5 * time.Minute

type ClaudeCLI struct {
	Model string
}

type claudePrintResult struct {
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
}

func (j ClaudeCLI) Judge(ctx context.Context, system, prompt string, budgetUSD float64) (Reply, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return Reply{}, errors.New("claude is not on PATH")
	}
	work, err := os.MkdirTemp("", "looptender-turn-audit-")
	if err != nil {
		return Reply{}, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p",
		"--model", j.Model,
		"--output-format", "json",
		"--tools", "",
		"--no-session-persistence",
		"--setting-sources", "",
		"--strict-mcp-config",
		"--max-budget-usd", strconv.FormatFloat(budgetUSD, 'f', 4, 64),
		"--system-prompt", system,
	)
	cmd.Dir = work
	cmd.Env = subscriptionOnlyEnv(os.Environ())
	cmd.Stdin = strings.NewReader(prompt)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	runErr := cmd.Run()
	var res claudePrintResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		if runErr != nil {
			return Reply{}, errors.New("claude failed")
		}
		return Reply{}, errors.New("claude printed no JSON result")
	}
	reply := Reply{Text: res.Result, CostUSD: res.TotalCostUSD}
	if runErr != nil || res.IsError {
		return reply, errors.New("claude reported an error")
	}
	return reply, nil
}

func subscriptionOnlyEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX":
			continue
		}
		out = append(out, kv)
	}
	return out
}
