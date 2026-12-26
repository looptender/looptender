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

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/proctree"
	"github.com/looptender/looptender/internal/winbatch"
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
	own, err := newCallFolder(system)
	if err != nil {
		return Reply{}, err
	}
	defer own.remove()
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
		"--system-prompt-file", own.instructions,
	)
	cmd.Dir = own.work
	cmd.Env = SubscriptionOnlyEnv(os.Environ())
	cmd.Stdin = strings.NewReader(prompt)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	winbatch.Quote(cmd)
	runErr := runTree(cmd)
	if errors.Is(runErr, winbatch.ErrUnsafe) {
		return Reply{}, runErr
	}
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

func runTree(cmd *exec.Cmd) error {
	tree, err := proctree.Start(cmd)
	if err != nil {
		return err
	}
	defer tree.Close()
	return cmd.Wait()
}

func SubscriptionOnlyEnv(environ []string) []string {
	return billingenv.WithoutBilling(billingenv.Claude, environ)
}
