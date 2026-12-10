package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type admissionReport struct {
	Admitted bool    `json:"admitted"`
	Unknown  bool    `json:"unknown,omitempty"`
	DeferAt  string  `json:"deferAt"`
	Source   string  `json:"source"`
	Level    string  `json:"level"`
	Load1    float64 `json:"load1"`
	Cores    int     `json:"cores"`
	PerCore  float64 `json:"perCore"`
	Reason   string  `json:"reason"`
	Warning  string  `json:"warning,omitempty"`
	Fixed    string  `json:"fixed,omitempty"`
}

func admissionCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "check" {
		e.errf("usage: looptender admission check [--json]")
		return exitUsage
	}
	fs := flag.NewFlagSet("admission check", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	asJSON := fs.Bool("json", false, "print the reading and the rule's answer")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		e.errf("usage: looptender admission check [--json]")
		return exitUsage
	}
	s, serr := admission.Load()
	l := supervise.ReadLoad(nil)
	a := decide.Admit(s.DeferAt, l)
	r := admissionReport{Admitted: !a.Defer, Unknown: a.Unknown, DeferAt: a.DeferAt, Source: s.Source, Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, Reason: a.Reason}
	if serr != nil {
		r.Warning = serr.Error()
	}
	if hostFixedByEnv() {
		r.Fixed = hostcheck.FixedMessage
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(r) != nil {
			return exitFailed
		}
	} else {
		if r.Warning != "" {
			fmt.Fprintf(e.stderr, "warning: %s\n", r.Warning)
		}
		line := "admitted: " + a.Reason
		if a.Defer {
			line = strings.TrimPrefix(a.Reason, "deferred: ")
			line = "deferred: " + line + "; wait before starting new work"
		}
		if _, err := fmt.Fprintln(e.stdout, line); err != nil {
			return exitFailed
		}
	}
	if a.Defer {
		return exitSkipped
	}
	return exitOK
}

func admissionLine(d *state.Deferral) string {
	if d == nil {
		return ""
	}
	return fmt.Sprintf("deferring new work since %s (last check %s): %s%s",
		d.Since.Local().Format("15:04"), d.CheckedAt.Local().Format("15:04"), strings.TrimPrefix(d.Reason, "deferred: "), decide.AdmissionSuffix)
}

func loopDeferral(stateDir string, ctl control.File) *state.Deferral {
	if !ctl.Enabled || ctl.Paused || ctl.Stop || ctl.AwaitingUser || ctl.Completed || ctl.SupersededBy != "" {
		return nil
	}
	d, err := state.LoadDeferral(stateDir)
	if err != nil {
		return nil
	}
	return d
}
