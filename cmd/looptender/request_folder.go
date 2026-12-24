package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

const (
	requestFolderReady    = "ready"
	requestFolderPending  = "pending"
	requestFolderWithheld = "withheld"
)

type requestFolderView struct {
	State          string   `json:"state"`
	Path           string   `json:"path"`
	LaneRequests   bool     `json:"laneRequests"`
	ReadOnlyRoutes []string `json:"readOnlyRoutes,omitempty"`
	Text           string   `json:"text"`
}

func codexRoutes(primary config.Agent, fb *config.Fallbacks) (ids, readOnly []string) {
	add := func(id string, a config.Agent) {
		if a.Adapter != "codex" || a.Codex == nil {
			return
		}
		ids = append(ids, id)
		if a.Codex.Sandbox == "read-only" {
			readOnly = append(readOnly, id)
		}
	}
	add(state.Primary, primary)
	if fb != nil {
		for _, c := range fb.Candidates {
			if !c.Disabled {
				add(c.ID, c.Agent)
			}
		}
	}
	return ids, readOnly
}

func requestFolderOf(stateDir string, primary config.Agent, fb *config.Fallbacks) *requestFolderView {
	ids, readOnly := codexRoutes(primary, fb)
	if len(ids) == 0 {
		return nil
	}
	f, _, _ := nativelane.Load(stateDir)
	v := &requestFolderView{State: requestFolderReady, Path: nativelane.RequestsDir(stateDir), LaneRequests: f.Enabled, ReadOnlyRoutes: readOnly}
	err := nativelane.CheckRequestFolder(stateDir)
	switch {
	case errors.Is(err, nativelane.ErrNoRequestFolder):
		v.State = requestFolderPending
		v.Text = v.Path + " is not there yet; the next check that opens a Codex route creates it, and new Codex sessions from then on may write it"
	case err != nil:
		v.State = requestFolderWithheld
		v.Text = v.Path + " is not given to new Codex sessions: " + err.Error() + ". A Codex session kept out of the state folder cannot ask for a person or say the loop is finished"
		return v
	default:
		v.Text = v.Path + " may be written by this loop's new Codex sessions; one that began without it gets it only when a new session starts"
	}
	v.Text += ". It takes requests to wait for a person or to mark the loop complete"
	if v.LaneRequests {
		v.Text += ", and lane requests while lanes are enabled"
	} else {
		v.Text += "; a lane request there is refused, because lanes are not enabled"
	}
	if len(readOnly) > 0 {
		v.Text += ". Codex's read-only sandbox still refuses it on: " + strings.Join(readOnly, ", ")
	}
	return v
}

func requestFolderSetupText(cfg *config.Config) string {
	if ids, _ := codexRoutes(cfg.Loop.Agent, cfg.FallbackSet); len(ids) == 0 {
		return ""
	}
	return "Request folder: this loop's new Codex sessions may also write " + nativelane.RequestsDir(cfg.Loop.StateDir) +
		", to ask for a person with await-user or to say the loop is finished with complete; a lane request there is refused unless you enable lanes. The rest of the state folder is not made writable. Codex's read-only sandbox, its default when neither the route nor your Codex configuration names one, still refuses it."
}

func printRequestFolderSetup(w io.Writer, cfg *config.Config) {
	if text := requestFolderSetupText(cfg); text != "" {
		fmt.Fprintln(w, text)
	}
}

func doctorRequestFolder(r *doctorReport, id string, a config.Agent, stateDir string) {
	v := requestFolderOf(stateDir, a, nil)
	if v == nil {
		return
	}
	check := "agent." + id + ".request_folder"
	switch {
	case v.State == requestFolderWithheld:
		r.add(check, "warning", "Request folder: "+v.Text+".", "Look at the folder and move aside anything Looptender did not put there; the next check looks again. Never grant write access to the state folder.")
	case len(v.ReadOnlyRoutes) > 0:
		r.add(check, "warning", "This route sets Codex's read-only sandbox, which refuses the loop's request folder "+v.Path+", so its session cannot ask for a person or say the loop is finished.", "To allow it, a person sets codex.sandbox to workspace-write for the route. Looptender changes no sandbox.")
	case a.Codex.Sandbox == "":
		r.add(check, "ok", "Request folder: "+v.Text+". This route names no sandbox: if your Codex configuration does not either, Codex runs read-only and refuses the folder.", "")
	default:
		r.add(check, "ok", "Request folder: "+v.Text+".", "")
	}
}
