package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

type sessionStatus struct {
	PermissionHistory string `json:"permissionHistory,omitempty"`
	State             string `json:"state"`
	ID                string `json:"id,omitempty"`
	Source            string `json:"source"`
	LiveVerified      bool   `json:"liveVerified"`
	Message           string `json:"message"`
	Turn              string `json:"turn,omitempty"`
	PersonOpen        bool   `json:"personOpen,omitempty"`
}

func targetSessionOf(stateDir string, t openTarget, personOpen bool) *sessionStatus {
	if !t.known {
		return nil
	}
	adapter := t.agent.Adapter
	acp := adapter == "cursor" && t.agent.Cursor != nil && t.agent.Cursor.ACP()
	if acp {
		adapter = "antigravity"
	}
	s := savedSession(stateDir, t.id, adapter)
	if s == nil {
		return nil
	}
	if acp {
		s.Source = "grok_acp_session_file"
		if s.State == "saved" {
			s.Message = "Saved resume ID only; live session identity and resumability are not verified."
		}
	}
	if s.State == "saved" && t.agent.Adapter != "antigravity" && t.agent.Adapter != "acp" {
		s.Message += " looptender open shows how to open it."
	}
	s.Turn = string(openTurn(runner.Dir(filepath.Join(stateDir, "targets", t.id))))
	s.PersonOpen = personOpen
	return s
}

func savedSession(stateDir, target, adapter string) *sessionStatus {
	if adapter != "antigravity" && adapter != "acp" && !runner.KeepsSessionFile(adapter) {
		return nil
	}
	s := &sessionStatus{State: "missing", Source: "runner_session_file", Message: "No saved resume ID is recorded; this does not establish whether a turn is running."}
	dir := runner.Dir(filepath.Join(stateDir, "targets", target))
	var id string
	var err error
	switch adapter {
	case "antigravity":
		s.Source = "antigravity_acp_session_file"
		id, err = dir.InspectAntigravitySession()
	case "acp":
		s.Source = "acp_session_file"
		id, err = dir.InspectAntigravitySession()
	default:
		id, err = dir.InspectSession()
	}
	if err != nil {
		s.State, s.Message = "unavailable", "Saved resume metadata is inaccessible or unrecognized; its content is withheld."
	} else if id != "" {
		s.State, s.ID = "saved", id
		s.Message = "Saved resume ID only; live session identity and resumability are not verified."
		if adapter == "antigravity" {
			s.Message += " For manual continuation, use your configured Antigravity CLI with --conversation " + id + " and review any permission request there. This does not resume supervision or approve a cancelled request."
		}
	}
	return s
}

func permissionSource(cfg *config.Config) ([]string, bool) {
	var options config.CaptureOptions
	if cfg.Loop.FollowsStandard() {
		path, err := config.StandardRoutesPath()
		if err != nil {
			return nil, false
		}
		options.StandardRoutesPath = path
	}
	c, err := config.LoadCaptured(cfg.Path(), options)
	if err != nil || !c.Complete || c.Config.SourcesDigest() != cfg.SourcesDigest() || c.Config.Loop.Adapter != "antigravity" {
		return nil, false
	}
	runtime, err := canonicalFuturePath(c.Config.Loop.StateDir)
	if err != nil {
		return nil, false
	}
	target := filepath.Join(runtime, "targets", state.Primary)
	resolved, err := canonicalFuturePath(target)
	if err != nil || resolved != target {
		return nil, false
	}
	binding := []string{target}
	for _, source := range c.Sources {
		resolved, err := filepath.EvalSymlinks(source.Path)
		if err != nil {
			return nil, false
		}
		binding = append(binding, resolved, source.SHA256)
	}
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(runtime, state.FileName), config.CaptureMaxBytes)
	if !errors.Is(err, textfile.ErrNotExist) {
		var st state.File
		if err != nil || json.Unmarshal(raw, &st) != nil || st.Target() != state.Primary {
			return nil, false
		}
	}
	return binding, true
}

var inspectPermission = func(target, displayedSession string) (bool, error) {
	return runner.Dir(target).InspectAntigravityPermission(displayedSession)
}

func historicalPermission(cfg *config.Config, displayedSession string) string {
	before, ok := permissionSource(cfg)
	if !ok {
		return "unavailable"
	}
	var observed bool
	path := before[0]
	initial, err := snapshot.Lstat(path)
	if !os.IsNotExist(err) {
		if err != nil {
			return "unavailable"
		}
		observed, err = inspectPermission(path, displayedSession)
		if err != nil {
			return "unavailable"
		}
	}
	after, ok := permissionSource(cfg)
	if !ok || !slices.Equal(before, after) {
		return "unavailable"
	}
	final, err := snapshot.Lstat(path)
	if initial == nil {
		if !os.IsNotExist(err) {
			return "unavailable"
		}
	} else if err != nil || !os.SameFile(initial, final) {
		return "unavailable"
	}
	if observed {
		return "permission_observed"
	}
	return ""
}

func permissionHistoryText(history string) string {
	switch history {
	case "permission_observed":
		return "The runner saw a permission request or a question during this turn. No request is saved for a reply. Cancellation delivery and the turn result are unknown."
	case "unavailable":
		return "Permission history for this turn is unavailable."
	}
	return ""
}
