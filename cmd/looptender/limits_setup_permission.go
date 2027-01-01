package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
		return map[string]string{config.CodexWorkspaceWrite: limitsPermissionEdit, "danger-full-access": limitsPermissionFull}[limitsCodexSandbox(*a.Codex)]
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

func limitsLower(a, b string) string {
	if config.PermissionRank(b) >= 0 && config.PermissionRank(b) < config.PermissionRank(a) {
		return b
	}
	return a
}

func limitsSettingsOf(a, own config.Agent) bool {
	switch {
	case a.Claude != nil && own.Claude != nil:
		return claudePermissionMode(*a.Claude) == claudePermissionMode(*own.Claude)
	case a.Codex != nil && own.Codex != nil:
		return limitsCodexSandbox(*a.Codex) == limitsCodexSandbox(*own.Codex)
	}
	return false
}

type limitsHadPermission struct {
	step, lanes string
	unread      bool
}

func limitsHad(l config.Loop, list []config.Candidate) limitsHadPermission {
	had := limitsHadPermission{}
	for _, x := range list {
		if limitsKind(x.Agent, l.Agent) == limitsKindSame {
			continue
		}
		if word := limitsPermissionWord(x.Agent); word == "" {
			had.unread = had.unread || !limitsSettingsOf(x.Agent, l.Agent)
		} else if had.step == "" {
			had.step = word
		} else {
			had.step = limitsLower(had.step, word)
		}
		if x.BB != nil && x.BB.NewThread && x.BB.ReplacesChildren() {
			word := x.BB.SuccessorPermission()
			had.lanes = limitsLower(firstNonEmptyText(had.lanes, word), word)
		}
	}
	had.unread = had.unread && had.step != limitsPermissionEdit
	return had
}

func limitsOnlyReads(a config.Agent) bool {
	return a.Claude != nil && claudePermissionMode(*a.Claude) == "plan" || a.Codex != nil && limitsPermissionWord(a) == "" && limitsCodexSandbox(*a.Codex) == "read-only"
}

func limitsLeavesNarrower(left []config.Candidate, own config.Agent) string {
	for _, x := range left {
		if limitsOnlyReads(x.Agent) && !limitsSettingsOf(x.Agent, own) {
			return "a step that leaves the list may only read, so choose a permission for this step"
		}
	}
	for _, x := range left {
		if !limitsKeepsToolLimits(x.Agent, own) {
			return "a step that leaves the list may not use every tool, so choose a permission for this step"
		}
	}
	return ""
}

func limitsToolLimits(a config.Agent) (banned []string, only [][]string) {
	if a.Claude == nil {
		return nil, nil
	}
	for _, arg := range limitsReadArgs(a.Claude.ExtraArgs, true) {
		tools := []string{}
		for _, value := range arg.values {
			for _, tool := range strings.Split(value, ",") {
				if tool = strings.TrimSpace(tool); tool != "" {
					tools = append(tools, tool)
				}
			}
		}
		switch arg.name {
		case "--disallowedTools":
			banned = append(banned, tools...)
		case "--tools":
			only = append(only, tools)
		}
	}
	return banned, only
}

func limitsKeepsToolLimits(had, now config.Agent) bool {
	banned, only := limitsToolLimits(had)
	nowBanned, nowOnly := limitsToolLimits(now)
	if slices.ContainsFunc(banned, func(tool string) bool { return !slices.Contains(nowBanned, tool) }) {
		return false
	}
	return len(only) == 0 || len(nowOnly) > 0 && !slices.ContainsFunc(nowOnly[len(nowOnly)-1], func(tool string) bool { return !slices.Contains(only[len(only)-1], tool) })
}

func (c *limitsLoopChange) leaving(planned []limitsPlanned, kindOf func(limitsSetupStep) (string, error)) []config.Candidate {
	return slices.DeleteFunc(slices.Clone(c.candidates()), func(x config.Candidate) bool {
		return slices.ContainsFunc(planned, func(p limitsPlanned) bool {
			kind, err := kindOf(p.step)
			return p.from == x.ID || p.from == "" && err == nil && kind == limitsKind(x.Agent, c.cfg.Loop.Agent) && p.step.Provider == x.Provider && strings.EqualFold(p.step.Model, x.Model())
		})
	})
}

func (s *limitsSetup) picksMore(c *limitsLoopChange, step limitsSetupStep, kind string) bool {
	picked, own, notes := step.Permission, slices.Clone(c.own), slices.Clone(c.notes)
	step.Permission = ""
	most, _, err := s.stepPermission(c, 0, step, kind, nil, false)
	c.own, c.notes = own, notes
	return err != nil || config.PermissionRank(picked) > config.PermissionRank(most)
}

func (s *limitsSetup) stepPermission(c *limitsLoopChange, n int, step limitsSetupStep, kind string, old *config.Candidate, moved bool) (mode, lanes string, err error) {
	if old != nil && !moved && step.Permission == "" && kind != limitsKindSame {
		if mode = limitsPermissionWord(old.Agent); mode != "" {
			if now := s.permissionNow(c); config.PermissionRank(now) > config.PermissionRank(mode) {
				c.own = append(c.own, fmt.Sprintf("Step %d gets %s, as in the list it had. The coordinator has %s now.", n, limitsPermissionSaid[mode], limitsPermissionSaid[now]))
			}
			return mode, limitsLower(mode, limitsHad(c.cfg.Loop, []config.Candidate{*old}).lanes), nil
		}
	}
	if mode, err = s.usualPermission(c, step, kind); err != nil || kind == limitsKindSame {
		return mode, mode, err
	}
	if step.Permission != "" {
		lanes = mode
		if old != nil && limitsPermissionWord(old.Agent) == mode {
			lanes = limitsLower(mode, limitsHad(c.cfg.Loop, []config.Candidate{*old}).lanes)
		}
		return mode, lanes, nil
	}
	list := c.candidates()
	if old != nil {
		list = []config.Candidate{*old}
	}
	had := limitsHad(c.cfg.Loop, list)
	if old == nil {
		if why := limitsLeavesNarrower(c.left, c.cfg.Loop.Agent); why != "" {
			return "", "", errors.New(why)
		}
	}
	switch {
	case had.unread:
		return "", "", errors.New("the permission of the steps in its list could not be read, so choose one for this step")
	case mode == "" && had.step != "":
		return "", "", errors.New("the permission the coordinator has now could not be compared with the list it had, so choose one for this step")
	case mode == "":
		return "", "", nil
	}
	usual := mode
	mode = limitsLower(mode, had.step)
	if adapter, _ := bbProbeKind(step.Provider); mode == limitsPermissionAuto && kind == limitsKindHeadless && adapter == "codex" {
		mode = limitsPermissionEdit
	}
	if mode != usual {
		c.own = append(c.own, fmt.Sprintf("Step %d gets %s, as in the list it had. The coordinator has %s now.", n, limitsPermissionSaid[mode], limitsPermissionSaid[s.permissionNow(c)]))
	}
	return mode, limitsLower(mode, had.lanes), nil
}

func (s *limitsSetup) usualPermission(c *limitsLoopChange, step limitsSetupStep, kind string) (string, error) {
	if kind == limitsKindSame {
		if step.Permission != "" && step.Permission != s.permissionNow(c) {
			return "", errors.New("the same conversation keeps the permission it has now, so another one cannot be given to it. Leave the permission out, or start a new conversation for this step")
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
