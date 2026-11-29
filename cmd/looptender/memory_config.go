package main

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/config"
)

// Per-call seams keep the selected spelling/options stable across cooperative
// captures. They grant no runtime identity and do not read WORK in Go.
type memoryConfigDeps struct {
	platform string
	capture  func(string, config.CaptureOptions) (config.CapturedConfig, error)
	bridge   func(context.Context, string, string, []string, int, time.Duration) ([]byte, error)
}

func memoryConfigDependencies() memoryConfigDeps {
	return memoryConfigDeps{runtime.GOOS, config.LoadCaptured, memoryBridge}
}

func memoryConfigUnavailable(e env, op, reason string, budget int) int {
	raw, _ := json.Marshal(map[string]any{"version": 1, "operation": op, "completion": "unavailable", "verdict": "cannot_assess", "autoAction": "none", "objectiveComplete": false, "reason": reason})
	if budget < 1 || budget > memoryMax || len(raw)+1 > budget {
		_, _ = io.WriteString(e.stderr, "memory evidence unavailable\n")
		return exitFailed
	}
	_, _ = e.stdout.Write(append(raw, '\n'))
	return exitFailed
}

func memoryConfigBinding(c config.CapturedConfig) *config.Memory {
	if !c.Complete || c.Config == nil {
		return nil
	}
	m := c.Config.Loop.Memory
	if m == nil || m.Validate() != nil || !filepath.IsAbs(m.WorkFile) || (m.PreviousFile != nil && !filepath.IsAbs(*m.PreviousFile)) {
		return nil
	}
	return m
}

func inspectMemoryConfig(e env, op, path, standard, source string, private bool, budget int, deps memoryConfigDeps) int {
	fail := func(code string) int { return memoryConfigUnavailable(e, op, code, budget) }
	// Pin the original absolute spelling once; never reselect the default or
	// follow a config alias into a new relative-resolution base after execution.
	path, err := filepath.Abs(path)
	if err != nil || !inventoryPath(path) || (standard != "" && !inventoryPath(standard)) {
		return fail("invalid_config_selection")
	}
	opts := config.CaptureOptions{MaxBytes: config.CaptureMaxBytes, StandardRoutesPath: standard, PrivateNoFollow: true}
	before, err := deps.capture(path, opts)
	if err != nil || before.Config == nil || !before.Complete {
		return fail("config_sources_unavailable")
	}
	if before.Config.Loop.Memory == nil {
		return fail("memory_mapping_missing")
	}
	m := memoryConfigBinding(before)
	if m == nil {
		return fail("memory_binding_invalid")
	}
	// Copy binding before calling an external seam, rather than retaining a
	// mutable pointer as the final comparison oracle.
	binding := *m
	if m.PreviousFile != nil {
		prev := *m.PreviousFile
		binding.PreviousFile = &prev
	}
	sources := append([]config.SourceCapture(nil), before.Sources...)
	argv := []string{op, "--max-bytes", strconv.Itoa(budget), "--work", binding.WorkFile, "--expect-work-id", binding.WorkID}
	if binding.PreviousFile != nil {
		argv = append(argv, "--previous", *binding.PreviousFile)
	}
	if private {
		argv = append(argv, "--private")
	}
	ctx := e.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	content, err := deps.bridge(ctx, source, op, argv, budget, 15*time.Second)
	if err != nil {
		return fail("memory_execution_unavailable")
	}
	after, err := deps.capture(path, opts)
	if err != nil || !after.Complete || !reflect.DeepEqual(sources, after.Sources) || !reflect.DeepEqual(&binding, memoryConfigBinding(after)) {
		return fail("config_sources_changed")
	}
	if len(content) == 0 || len(content) > budget {
		return fail("memory_execution_unavailable")
	}
	n, err := e.stdout.Write(content)
	if err != nil || n != len(content) {
		return exitFailed
	}
	return exitOK
}
