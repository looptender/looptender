package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/sharedpaths"
)

// This hidden diagnostic precedes ordinary runner/config dispatch. Supplied
// host IDs are bindings, not enrollment. It does not consult ambient selection.
func sharedPathsCommand(args []string, input io.Reader, output io.Writer) int {
	started := time.Now()
	write := func(raw []byte) int {
		n, e := output.Write(raw)
		if e != nil || n != len(raw) {
			return 1
		}
		return 0
	}
	unavailable := func(code string) int {
		return write([]byte(`{"version":1,"outcome":"unavailable","code":"` + code + `"}`))
	}
	if len(args) != 3 || (args[0] != "describe" && args[0] != "validate" && args[0] != "collect") || args[1] != "--request-stdin" || args[2] != "--json" {
		return unavailable("invalid_request")
	}
	if runtime.GOOS != "darwin" {
		return unavailable("unsupported_platform")
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithDeadline(signalCtx, started.Add(20*time.Second))
	defer cancel()
	type readResult struct {
		raw []byte
		err error
	}
	ch := make(chan readResult, 1)
	// A blocked transport cannot extend admission. The executable exits on refusal;
	// this does not claim interruption of an arbitrary Reader or remote settlement.
	go func() { raw, e := io.ReadAll(io.LimitReader(input, (256<<10)+1)); ch <- readResult{raw, e} }()
	select {
	case <-ctx.Done():
		if signalCtx.Err() != nil {
			return unavailable("cancelled")
		}
		return unavailable("deadline")
	case result := <-ch:
		if result.err != nil {
			return unavailable("invalid_request")
		}
		if len(result.raw) > 256<<10 {
			return unavailable("resource_limit")
		}
		return write(sharedpaths.PrepareOperation(ctx, args[0], result.raw, started))
	}
}
