package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
)

const limitsPermissionTime = 10 * time.Second

var limitsPermissionSaid = map[string]string{
	limitsPermissionEdit: "editing files only",
	limitsPermissionAuto: "auto",
	limitsPermissionFull: "full",
}

var limitsReadPermission = limitsThreadPermission

func limitsThreadPermission(cli, thread string) string {
	ctx, cancel := context.WithTimeout(context.Background(), limitsPermissionTime)
	defer cancel()
	o := bb.New(config.BB{CLI: cli, Thread: thread}).ThreadOptions(ctx)
	if !o.Read || !o.OptionsKnown || config.PermissionRank(o.Permission) < 0 {
		return ""
	}
	return o.Permission
}

func limitsPermissionWord(a config.Agent) string {
	switch {
	case a.BB != nil && a.BB.NewThread:
		return a.BB.NewThreadPermission()
	case a.Claude != nil:
		return map[string]string{"acceptEdits": limitsPermissionEdit, "auto": limitsPermissionAuto, "bypassPermissions": limitsPermissionFull}[claudePermissionMode(*a.Claude)]
	case a.Codex != nil:
		if slices.ContainsFunc(a.Codex.ExtraArgs, func(arg string) bool {
			return arg == "--dangerously-bypass-approvals-and-sandbox" || arg == "--yolo"
		}) {
			return limitsPermissionFull
		}
		return map[string]string{config.CodexWorkspaceWrite: limitsPermissionEdit, "danger-full-access": limitsPermissionFull}[a.Codex.Sandbox]
	}
	return ""
}

func (c *limitsLoopChange) thread() string {
	if c.active.BB.Thread == "" && c.active.BB.NewThread {
		return c.st.NewThreads[c.active.ID].Thread
	}
	return c.active.BB.Thread
}

func (s *limitsSetup) permissionNow(c *limitsLoopChange) string {
	if c.active.BB == nil {
		return limitsPermissionWord(c.active.Agent)
	}
	thread := c.thread()
	if word, ok := s.permissions[thread]; ok {
		return word
	}
	word := ""
	if cli, err := bbCLI(c.cfg, s.lookPath); err == nil && thread != "" {
		word = s.threadPermission(cli, thread)
	}
	if s.permissions == nil {
		s.permissions = map[string]string{}
	}
	s.permissions[thread] = word
	return word
}

func (s *limitsSetup) stepPermission(c *limitsLoopChange, step limitsSetupStep, kind string) (string, error) {
	if kind == limitsKindSame {
		if step.Permission != "" && step.Permission != s.permissionNow(c) {
			return "", errors.New("the same conversation keeps the permission it has now, so another one cannot be given to it")
		}
		return "", nil
	}
	if step.Permission != "" {
		return step.Permission, nil
	}
	word := s.permissionNow(c)
	adapter, _ := bbProbeKind(step.Provider)
	switch {
	case word == "" && kind == limitsKindHeadless && c.cfg.Loop.Adapter == adapter:
		return "", nil
	case word == "":
		return "", errors.New("the permission the coordinator has now could not be read, so choose one for this step")
	case word == limitsPermissionAuto && kind == limitsKindHeadless && adapter == "codex":
		c.notes = append(c.notes, fmt.Sprintf("%s: headless Codex has no auto permission, so it may only edit files in the project.", step.words()))
		return limitsPermissionEdit, nil
	}
	return word, nil
}

func (s *limitsSetup) readPermissions(loops []*limitsLoopChange) {
	type read struct{ thread, word string }
	threads := map[string]string{}
	for _, c := range loops {
		if c.active.BB == nil || c.thread() == "" {
			continue
		}
		if _, known := s.permissions[c.thread()]; known {
			continue
		}
		if cli, err := bbCLI(c.cfg, s.lookPath); err == nil {
			threads[c.thread()] = cli
		}
	}
	done, slots := make(chan read, len(threads)), make(chan struct{}, limitsCheckAtOnce)
	for thread, cli := range threads {
		go func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			done <- read{thread, s.threadPermission(cli, thread)}
		}()
	}
	if s.permissions == nil {
		s.permissions = map[string]string{}
	}
	for range threads {
		r := <-done
		s.permissions[r.thread] = r.word
	}
}
