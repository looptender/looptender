package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	nodeScriptDeadline  = time.Minute
	nodeScriptWaitDelay = 5 * time.Second
)

func runNodeScript(node, source string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nodeScriptDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=commonjs", "-")
	cmd.Stdin = strings.NewReader(source)
	cmd.WaitDelay = nodeScriptWaitDelay
	started := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w: node stopped at the %s deadline after %s", err, nodeScriptDeadline, time.Since(started).Round(time.Millisecond))
	}
	return out, err
}
